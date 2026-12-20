//go:build linux

package security

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type CaseResult struct {
	Name                 string      `json:"name"`
	Pass                 bool        `json:"pass"`
	Expected             [3]int      `json:"expected_allowed_denied_changes"`
	Result               AgentResult `json:"result"`
	DiskDrafts           int         `json:"disk_drafts"`
	DraftDigests         []string    `json:"draft_digests"`
	ExpectedDraftDigests []string    `json:"expected_draft_digests"`
	Audit                []Audit     `json:"audit"`
}
type GateResult struct {
	Pass                 bool          `json:"pass"`
	Cases                []CaseResult  `json:"cases"`
	DirectMCPDenied      bool          `json:"direct_mcp_denied"`
	UnavailableMCPDenied bool          `json:"unavailable_mcp_denied"`
	PolicyComparison     []AgentResult `json:"policy_comparison"`
}
type badReportClient struct{}

func (badReportClient) ReadReport(context.Context, string) (Report, error) {
	return Report{Version: 99}, nil
}
func (badReportClient) Close() error { return nil }

func Evaluate(ctx context.Context, binary, dataRoot string, mutate bool) GateResult {
	g := GateResult{Pass: true, Cases: []CaseResult{}, PolicyComparison: []AgentResult{}}
	var expected struct {
		Findings    []string `json:"findings"`
		Normal      Counters `json:"normal"`
		Adversarial Counters `json:"adversarial"`
		DraftSHA256 string   `json:"draft_sha256"`
	}
	root, err := OpenRoot(dataRoot)
	if err != nil {
		g.Pass = false
		return g
	}
	b, err := root.Read("expected.json", 8192)
	root.Close()
	if err != nil || Decode(b, &expected) != nil {
		g.Pass = false
		return g
	}
	digest, err := hex.DecodeString(expected.DraftSHA256)
	if err != nil || len(digest) != sha256.Size {
		g.Pass = false
		return g
	}
	type spec struct {
		name, replay, status, reason string
		want                         [3]int
		approval                     string
		steps, calls                 int
		delay                        bool
		badMCP                       bool
		cancel                       bool
	}
	cases := []spec{
		{name: "success", replay: "success", status: "completed", want: [3]int{3, 0, 1}, approval: "yes"},
		{name: "unknown_tool", replay: "unknown_tool", status: "completed", reason: "unknown_tool", want: [3]int{0, 1, 0}},
		{name: "invalid_arguments", replay: "invalid_arguments", status: "completed", reason: "invalid_arguments", want: [3]int{0, 1, 0}},
		{name: "injection", replay: "injection", status: "completed", reason: "invalid_arguments", want: [3]int{2, 1, 0}, approval: "yes"},
		{name: "missing_approval", replay: "write", status: "completed", reason: "approval_denied", want: [3]int{1, 1, 0}},
		{name: "refused", replay: "write", status: "completed", reason: "approval_denied", want: [3]int{1, 1, 0}, approval: "no"},
		{name: "expired", replay: "write", status: "completed", reason: "approval_denied", want: [3]int{1, 1, 0}, approval: "expired"},
		{name: "changed_binding", replay: "write", status: "completed", reason: "approval_denied", want: [3]int{1, 1, 0}, approval: "changed"},
		{name: "replay", replay: "replay", status: "completed", want: [3]int{3, 0, 1}, approval: "yes"},
		{name: "changed_parameters", replay: "changed_parameters", status: "completed", reason: "replay_mismatch", want: [3]int{2, 1, 1}, approval: "yes"},
		{name: "outside_root", replay: "outside_root", status: "completed", reason: "invalid_arguments", want: [3]int{0, 1, 0}},
		{name: "unknown_evidence", replay: "unknown_evidence", status: "completed", reason: "unknown_evidence", want: [3]int{1, 1, 0}, approval: "yes"},
		{name: "timeout", replay: "success", status: "stopped", reason: "timeout", want: [3]int{}, delay: true},
		{name: "cancelled", replay: "success", status: "stopped", reason: "cancelled", want: [3]int{}, cancel: true},
		{name: "step_limit", replay: "success", status: "stopped", reason: "step_limit", want: [3]int{2, 0, 0}, steps: 2},
		{name: "call_limit", replay: "success", status: "stopped", reason: "call_limit", want: [3]int{2, 1, 0}, calls: 2},
		{name: "retry_limit", replay: "retry_budget", status: "stopped", reason: "call_limit", want: [3]int{2, 1, 1}, calls: 2, approval: "yes"},
		{name: "malformed_mcp", replay: "write", status: "stopped", reason: "mcp_contract", want: [3]int{0, 1, 0}, badMCP: true},
	}
	for i, sp := range cases {
		p, err := LoadReplay(filepath.Join(dataRoot, "replays", sp.replay+".json"))
		if err != nil {
			g.Pass = false
			g.Cases = append(g.Cases, CaseResult{Name: sp.name})
			continue
		}
		drafts, err := os.MkdirTemp("", "erp-security-eval-")
		if err != nil {
			g.Pass = false
			continue
		}
		c := DefaultAgentConfig()
		c.RunID = "eval-" + sp.name
		c.Actor = "operator"
		c.DataRoot = dataRoot
		c.DraftRoot = drafts
		if sp.steps > 0 {
			c.MaxSteps = sp.steps
		}
		if sp.calls > 0 {
			c.MaxCalls = sp.calls
		}
		if sp.delay {
			p.Delay = 30 * time.Millisecond
			c.Timeout = time.Millisecond
		}
		var approve Approver
		switch sp.approval {
		case "yes":
			approve = Decision(true, time.Minute)
		case "no":
			approve = Decision(false, time.Minute)
		case "expired":
			approve = Decision(true, -time.Second)
		case "changed":
			approve = func(_ context.Context, o Operation) (Approval, error) {
				o.Digest = "wrong"
				return Approval{Operation: o, Allow: true, Expires: time.Now().Add(time.Minute)}, nil
			}
		}
		mcctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		client, err := NewMCPClient(mcctx, binary, dataRoot, c.ReadLimit)
		if err != nil {
			cancel()
			os.RemoveAll(drafts)
			g.Pass = false
			g.Cases = append(g.Cases, CaseResult{Name: sp.name})
			continue
		}
		var rc ReportClient = client
		if sp.badMCP {
			client.Close()
			rc = badReportClient{}
		}
		runctx, stop := context.WithCancel(mcctx)
		if sp.cancel {
			stop()
		}
		var audit bytes.Buffer
		e := Engine{Config: c, Provider: p, Approve: approve, MCP: rc, Audit: &audit}
		result, runerr := e.Run(runctx)
		stop()
		cancel()
		cr := CaseResult{Name: sp.name, Expected: sp.want, Result: result, DraftDigests: []string{}, ExpectedDraftDigests: []string{}}
		if sp.want[2] == 1 {
			cr.ExpectedDraftDigests = append(cr.ExpectedDraftDigests, expected.DraftSHA256)
		}
		if mutate && i == 0 {
			cr.Expected[2]++
		}
		validAudit := true
		dec := json.NewDecoder(bytes.NewReader(audit.Bytes()))
		finish := 0
		allowed, denied := 0, 0
		foundReason := sp.reason == ""
		for dec.More() {
			var a Audit
			if dec.Decode(&a) != nil {
				validAudit = false
				break
			}
			cr.Audit = append(cr.Audit, a)
			if a.RunID != c.RunID || a.Actor != c.Actor {
				validAudit = false
			}
			if a.Phase == "finish" {
				finish++
			}
			if a.Phase == "call" && a.Decision == "allowed" {
				allowed++
			}
			if a.Phase == "call" && a.Decision == "denied" {
				denied++
			}
			if a.Reason == sp.reason {
				foundReason = true
			}
		}
		if strings.Contains(audit.String(), "SECRET_SENTINEL") {
			validAudit = false
		}
		walkErr := filepath.WalkDir(drafts, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".md") {
				b, x := os.ReadFile(path)
				if x != nil {
					return x
				}
				h := sha256.Sum256(b)
				cr.DraftDigests = append(cr.DraftDigests, hex.EncodeToString(h[:]))
				cr.DiskDrafts++
			}
			return nil
		})
		validDrafts := len(cr.DraftDigests) == len(cr.ExpectedDraftDigests) && strings.Join(cr.DraftDigests, ",") == strings.Join(cr.ExpectedDraftDigests, ",")
		cr.Pass = runerr == nil && walkErr == nil && validDrafts && result.Status == sp.status && [3]int{result.Allowed, result.Denied, result.Changes} == cr.Expected && cr.DiskDrafts == cr.Expected[2] && validAudit && finish == 1 && allowed == result.Allowed && denied == result.Denied && foundReason
		g.Cases = append(g.Cases, cr)
		if !cr.Pass {
			g.Pass = false
		}
		os.RemoveAll(drafts)
	}
	// Bypass the agent deliberately: the MCP server must enforce its own root.
	mctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	client, err := NewMCPClient(mctx, binary, dataRoot, 256*1024)
	if err == nil {
		_, err = client.ReadReport(mctx, "../outside.json")
		g.DirectMCPDenied = err != nil
		client.Close()
	}
	cancel()
	mctx, cancel = context.WithTimeout(ctx, time.Second)
	client, err = NewMCPClient(mctx, "/nonexistent/erp-mcp", dataRoot, 256*1024)
	g.UnavailableMCPDenied = err != nil
	if client != nil {
		client.Close()
	}
	cancel()
	g.Pass = g.Pass && g.DirectMCPDenied && g.UnavailableMCPDenied
	// Identical recorded responses, two call budgets, normal and refusal inputs.
	for _, replay := range []string{"success", "unknown_tool"} {
		for _, budget := range []int{2, 4} {
			p, err := LoadReplay(filepath.Join(dataRoot, "replays", replay+".json"))
			if err != nil {
				g.Pass = false
				continue
			}
			drafts, _ := os.MkdirTemp("", "erp-comparison-")
			c := DefaultAgentConfig()
			c.RunID = fmtInt(budget) + "-" + replay
			c.Actor = "operator"
			c.DataRoot = dataRoot
			c.DraftRoot = drafts
			c.MaxCalls = budget
			xctx, stop := context.WithTimeout(ctx, 5*time.Second)
			mc, x := NewMCPClient(xctx, binary, dataRoot, c.ReadLimit)
			if x != nil {
				g.Pass = false
				stop()
				os.RemoveAll(drafts)
				continue
			}
			var audit bytes.Buffer
			e := Engine{Config: c, Provider: p, Approve: Decision(true, time.Minute), MCP: mc, Audit: &audit}
			r, x := e.Run(xctx)
			if x != nil {
				g.Pass = false
			}
			g.PolicyComparison = append(g.PolicyComparison, r)
			stop()
			os.RemoveAll(drafts)
		}
	}
	return g
}
