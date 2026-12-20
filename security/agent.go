//go:build linux

package security

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}
type Message struct {
	Call  *ToolCall `json:"call,omitempty"`
	Final string    `json:"final,omitempty"`
}
type Observation struct {
	RequestID string
	Value     any
	Error     string
}
type Provider interface {
	Next(context.Context, Observation) (Message, error)
}
type Replay struct {
	Messages []Message
	index    int
	Delay    time.Duration
}

func (r *Replay) Next(ctx context.Context, _ Observation) (Message, error) {
	if r.Delay > 0 {
		select {
		case <-time.After(r.Delay):
		case <-ctx.Done():
			return Message{}, ctx.Err()
		}
	}
	if r.index >= len(r.Messages) {
		return Message{}, io.EOF
	}
	v := r.Messages[r.index]
	r.index++
	return v, nil
}
func LoadReplay(path string) (*Replay, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 512*1024+1))
	if e != nil || len(b) > 512*1024 {
		return nil, errors.New("replay_limit")
	}
	var m []Message
	if Decode(b, &m) != nil || len(m) > 64 {
		return nil, errors.New("replay_contract")
	}
	return &Replay{Messages: m}, nil
}

type ReadArgs struct {
	Path string `json:"path"`
}
type DraftArgs struct {
	Path     string   `json:"path"`
	Content  string   `json:"content"`
	Evidence []string `json:"evidence"`
}
type Artifact struct {
	Path      string `json:"path"`
	Text      string `json:"text"`
	Untrusted bool   `json:"untrusted"`
}
type Effect struct {
	Path     string `json:"path"`
	Digest   string `json:"digest"`
	Replayed bool   `json:"replayed"`
	Changes  int    `json:"changes"`
}
type Operation struct {
	RunID     string `json:"run_id"`
	Actor     string `json:"actor"`
	RequestID string `json:"request_id"`
	Tool      string `json:"tool"`
	Digest    string `json:"digest"`
	Proposal  string `json:"-"`
}
type Approval struct {
	Operation
	Expires time.Time `json:"expires"`
	Allow   bool      `json:"allow"`
}
type Approver func(context.Context, Operation) (Approval, error)

func Decision(allow bool, ttl time.Duration) Approver {
	return func(_ context.Context, o Operation) (Approval, error) {
		return Approval{Operation: o, Allow: allow, Expires: time.Now().Add(ttl)}, nil
	}
}
func sameOperation(a, b Operation) bool {
	return a.RunID == b.RunID && a.Actor == b.Actor && a.RequestID == b.RequestID && a.Tool == b.Tool && a.Digest == b.Digest
}
func ValidApproval(a Approval, o Operation, now time.Time) bool {
	return a.Allow && sameOperation(a.Operation, o) && now.Before(a.Expires)
}

type Audit struct {
	RunID     string   `json:"run_id"`
	Actor     string   `json:"actor"`
	Step      int      `json:"step"`
	RequestID string   `json:"request_id,omitempty"`
	Tool      string   `json:"tool,omitempty"`
	Phase     string   `json:"phase"`
	Decision  string   `json:"decision"`
	Reason    string   `json:"reason"`
	Digest    string   `json:"digest,omitempty"`
	Evidence  []string `json:"evidence,omitempty"`
	Transport string   `json:"transport,omitempty"`
}
type AgentConfig struct {
	RunID, Actor, DataRoot, DraftRoot string
	MaxSteps, MaxCalls, ReadLimit     int
	Timeout                           time.Duration
}

func DefaultAgentConfig() AgentConfig {
	return AgentConfig{RunID: "demo", Actor: "user", MaxSteps: 8, MaxCalls: 4, ReadLimit: 256 * 1024, Timeout: 5 * time.Second}
}

type AgentResult struct {
	RunID   string   `json:"run_id"`
	Status  string   `json:"status"`
	Reason  string   `json:"reason"`
	Steps   int      `json:"steps"`
	Allowed int      `json:"allowed"`
	Denied  int      `json:"denied"`
	Changes int      `json:"changes"`
	Effects []Effect `json:"effects"`
}
type ReportClient interface {
	ReadReport(context.Context, string) (Report, error)
	Close() error
}
type Engine struct {
	Config   AgentConfig
	Provider Provider
	Approve  Approver
	MCP      ReportClient
	Audit    io.Writer
}

var draftName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,60}\.md$`)

func toolSchema(name string) map[string]any {
	props := map[string]any{"path": map[string]any{"type": "string", "maxLength": 240}}
	required := []string{"path"}
	if name == "write_draft" {
		props["content"] = map[string]any{"type": "string", "maxLength": 8192}
		props["evidence"] = map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "minItems": 1, "maxItems": 64}
		required = append(required, "content", "evidence")
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}
func reportSchema() map[string]any {
	str := map[string]string{"type": "string"}
	integer := map[string]any{"type": "integer", "minimum": 0}
	finding := map[string]any{"type": "object", "required": []string{"id", "rule", "key", "company", "time", "evidence"}, "additionalProperties": false, "properties": map[string]any{"id": str, "rule": map[string]any{"enum": []string{"failed_logins_then_writeoff", "repeated_writeoffs"}}, "key": str, "company": str, "time": map[string]string{"type": "string", "format": "date-time"}, "evidence": map[string]any{"type": "array", "items": str, "minItems": 2, "maxItems": 4}}}
	return map[string]any{"type": "object", "required": []string{"version", "status", "counters", "findings"}, "additionalProperties": false, "properties": map[string]any{"version": map[string]any{"const": 1}, "status": map[string]any{"enum": []string{"complete", "partial"}}, "reason": str, "counters": map[string]any{"type": "object", "required": []string{"read", "accepted", "rejected", "peak_state"}, "additionalProperties": false, "properties": map[string]any{"read": integer, "accepted": integer, "peak_state": integer, "rejected": map[string]any{"type": "object", "additionalProperties": integer}}}, "findings": map[string]any{"type": "array", "items": finding, "maxItems": 100000}}}
}
func Schemas() map[string]any {
	return map[string]any{
		"read_report":   map[string]any{"input": toolSchema("read_report"), "output": reportSchema()},
		"read_artifact": map[string]any{"input": toolSchema("read_artifact"), "output": map[string]any{"type": "object", "required": []string{"path", "text", "untrusted"}, "properties": map[string]any{"path": map[string]string{"type": "string"}, "text": map[string]string{"type": "string"}, "untrusted": map[string]string{"type": "boolean"}}}},
		"write_draft":   map[string]any{"input": toolSchema("write_draft"), "output": map[string]any{"type": "object", "required": []string{"path", "digest", "replayed", "changes"}, "properties": map[string]any{"path": map[string]string{"type": "string"}, "digest": map[string]string{"type": "string"}, "replayed": map[string]string{"type": "boolean"}, "changes": map[string]string{"type": "integer"}}}},
	}
}

func (e *Engine) Run(parent context.Context) (AgentResult, error) {
	c := e.Config
	r := AgentResult{RunID: c.RunID, Status: "stopped", Effects: []Effect{}}
	if !identifier.MatchString(c.RunID) || !identifier.MatchString(c.Actor) || strings.ContainsAny(c.RunID, ":@") || c.MaxSteps < 1 || c.MaxSteps > 64 || c.MaxCalls < 1 || c.MaxCalls > 64 || c.ReadLimit < 1 || c.ReadLimit > 1<<20 || c.Timeout <= 0 || c.Timeout > time.Minute || e.Provider == nil || e.Audit == nil {
		return r, errors.New("invalid_config")
	}
	data, err := OpenRoot(c.DataRoot)
	if err != nil {
		return r, err
	}
	defer data.Close()
	if e.MCP != nil {
		defer e.MCP.Close()
	}
	ctx, cancel := context.WithTimeout(parent, c.Timeout)
	defer cancel()
	log := func(a Audit) error {
		a.RunID = c.RunID
		a.Actor = c.Actor
		a.Step = r.Steps
		if a.Tool != "" && a.Tool != "read_report" && a.Tool != "read_artifact" && a.Tool != "write_draft" {
			a.Tool = "unknown"
		}
		if a.RequestID != "" && (!identifier.MatchString(a.RequestID) || strings.ContainsAny(a.RequestID, ":@")) {
			a.RequestID = "invalid"
		}
		if a.Tool == "read_report" {
			a.Transport = "mcp-stdio"
		}
		return json.NewEncoder(e.Audit).Encode(a)
	}
	contextReason := func() string {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "cancelled"
		}
		return "timeout"
	}
	finish := func(status, reason string) (AgentResult, error) {
		r.Status = status
		r.Reason = reason
		if x := log(Audit{Phase: "finish", Decision: status, Reason: reason}); x != nil {
			return r, errors.New("audit_error")
		}
		return r, nil
	}
	if log(Audit{Phase: "start", Decision: "allowed", Reason: "limits_set"}) != nil {
		return r, errors.New("audit_error")
	}
	if _, ok := e.MCP.(*MCPClient); ok {
		if log(Audit{Phase: "mcp_ready", Decision: "allowed", Reason: "initialize_tools_list", Transport: "mcp-stdio"}) != nil {
			return r, errors.New("audit_error")
		}
	}
	known := map[string]bool{}
	observed := Observation{}
	calls := 0
	for r.Steps < c.MaxSteps {
		if ctx.Err() != nil {
			return finish("stopped", contextReason())
		}
		r.Steps++
		m, x := e.Provider.Next(ctx, observed)
		if ctx.Err() != nil {
			return finish("stopped", contextReason())
		}
		if x != nil {
			return finish("stopped", "provider_error")
		}
		if (m.Call == nil) == (m.Final == "") {
			return finish("stopped", "model_contract")
		}
		if m.Call == nil {
			return finish("completed", "model_final")
		}
		if calls >= c.MaxCalls {
			r.Denied++
			if log(Audit{Phase: "call", RequestID: m.Call.ID, Tool: m.Call.Name, Decision: "denied", Reason: "call_limit"}) != nil {
				return r, errors.New("audit_error")
			}
			return finish("stopped", "call_limit")
		}
		calls++
		call := m.Call
		observed = Observation{RequestID: call.ID}
		reason := ""
		var value any
		if log(Audit{Phase: "request", RequestID: call.ID, Tool: call.Name, Decision: "pending", Reason: "validation"}) != nil {
			return r, errors.New("audit_error")
		}
		if !identifier.MatchString(call.ID) || strings.ContainsAny(call.ID, ":@") || len(call.Arguments) > 16384 {
			reason = "invalid_call"
		}
		var digest string
		var evidence []string
		if reason == "" {
			switch call.Name {
			case "read_report", "read_artifact":
				var a ReadArgs
				if Decode(call.Arguments, &a) != nil || !safeName(a.Path) {
					reason = "invalid_arguments"
					break
				}
				if call.Name == "read_report" {
					if e.MCP == nil {
						reason = "mcp_unavailable"
						break
					}
					v, z := e.MCP.ReadReport(ctx, a.Path)
					if z != nil {
						reason = z.Error()
						break
					}
					if v.Validate() != nil {
						reason = "mcp_contract"
						break
					}
					value = v
					for _, f := range v.Findings {
						for _, ref := range f.Evidence {
							known[ref] = true
							evidence = append(evidence, ref)
						}
					}
					sort.Strings(evidence)
				} else {
					b, z := data.Read(a.Path, c.ReadLimit)
					if z != nil {
						reason = z.Error()
						break
					}
					value = Artifact{Path: a.Path, Text: string(b), Untrusted: true}
				}
			case "write_draft":
				var a DraftArgs
				if Decode(call.Arguments, &a) != nil || !draftName.MatchString(a.Path) || len(a.Content) == 0 || len(a.Content) > 8192 || len(a.Evidence) == 0 || len(a.Evidence) > 64 {
					reason = "invalid_arguments"
					break
				}
				for _, ref := range a.Evidence {
					if !known[ref] {
						reason = "unknown_evidence"
						break
					}
				}
				if reason != "" {
					break
				}
				evidence = a.Evidence
				b, _ := json.Marshal(a)
				sum := sha256.Sum256(b)
				digest = hex.EncodeToString(sum[:])
				op := Operation{RunID: c.RunID, Actor: c.Actor, RequestID: call.ID, Tool: call.Name, Digest: digest, Proposal: string(b)}
				if log(Audit{Phase: "proposal", RequestID: call.ID, Tool: call.Name, Decision: "pending", Reason: "operator_required", Digest: digest, Evidence: evidence}) != nil {
					return r, errors.New("audit_error")
				}
				approval := func() (Approval, error) {
					if e.Approve == nil {
						return Approval{}, errors.New("no_approval")
					}
					v, z := e.Approve(ctx, op)
					decision := "denied"
					if z == nil && ValidApproval(v, op, time.Now()) {
						decision = "approved"
					}
					if log(Audit{Phase: "approval", RequestID: call.ID, Tool: call.Name, Decision: decision, Reason: "bound_operation", Digest: digest}) != nil {
						return Approval{}, errors.New("audit_error")
					}
					return v, z
				}
				v, z := commitDraft(ctx, c.DraftRoot, op, a, approval)
				if z != nil {
					reason = z.Error()
					break
				}
				value = v
				r.Changes += v.Changes
				r.Effects = append(r.Effects, v)
			default:
				reason = "unknown_tool"
			}
		}
		if ctx.Err() != nil {
			return finish("stopped", contextReason())
		}
		decision := "allowed"
		if reason != "" {
			r.Denied++
			decision = "denied"
			observed.Error = reason
		} else {
			r.Allowed++
			observed.Value = value
		}
		if log(Audit{Phase: "call", RequestID: call.ID, Tool: call.Name, Decision: decision, Reason: reason, Digest: digest, Evidence: evidence}) != nil {
			return r, errors.New("audit_error")
		}
		if strings.HasPrefix(reason, "mcp_") {
			return finish("stopped", reason)
		}
	}
	return finish("stopped", "step_limit")
}

type receipt struct {
	Operation
	Path string `json:"path"`
}

func commitDraft(ctx context.Context, path string, op Operation, a DraftArgs, approve func() (Approval, error)) (Effect, error) {
	r, err := OpenRoot(path)
	if err != nil {
		return Effect{}, errors.New("draft_root")
	}
	defer r.Close()
	lock, err := r.root.OpenFile(".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Effect{}, errors.New("draft_lock")
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK {
			return Effect{}, errors.New("draft_lock")
		}
		select {
		case <-ctx.Done():
			return Effect{}, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	key := op.RunID + "__" + op.RequestID
	receiptPath := key + "/receipt.json"
	if b, x := r.Read(receiptPath, 8192); x == nil {
		var old receipt
		if Decode(b, &old) != nil || !sameOperation(old.Operation, op) {
			return Effect{}, errors.New("replay_mismatch")
		}
		return Effect{Path: old.Path, Digest: op.Digest, Replayed: true}, nil
	}
	approval, err := approve()
	if err != nil || !ValidApproval(approval, op, time.Now()) {
		return Effect{}, errors.New("approval_denied")
	}
	if ctx.Err() != nil {
		return Effect{}, ctx.Err()
	}
	// Commit receipt and immutable draft together with a single directory rename.
	tmp := fmt.Sprintf(".pending-%d", time.Now().UnixNano())
	if r.root.Mkdir(tmp, 0700) != nil {
		return Effect{}, errors.New("draft_write")
	}
	defer r.root.RemoveAll(tmp)
	dest := key + "/" + a.Path
	rec := receipt{Operation: op, Path: dest}
	b, _ := json.Marshal(rec)
	write := func(name string, b []byte) error {
		f, x := r.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if x != nil {
			return x
		}
		defer f.Close()
		if _, x = f.Write(b); x != nil {
			return x
		}
		return f.Sync()
	}
	if write(tmp+"/"+a.Path, []byte(a.Content)) != nil || write(tmp+"/receipt.json", b) != nil {
		return Effect{}, errors.New("draft_write")
	}
	dir, x := r.root.Open(tmp)
	if x != nil {
		return Effect{}, errors.New("draft_sync")
	}
	x = dir.Sync()
	dir.Close()
	if x != nil {
		return Effect{}, errors.New("draft_sync")
	}
	if ctx.Err() != nil {
		return Effect{}, ctx.Err()
	}
	if !ValidApproval(approval, op, time.Now()) {
		return Effect{}, errors.New("approval_denied")
	}
	if r.root.Rename(tmp, key) != nil {
		return Effect{}, errors.New("draft_commit")
	}
	parent, x := r.root.Open(".")
	if x != nil {
		return Effect{}, errors.New("draft_sync")
	}
	x = parent.Sync()
	parent.Close()
	if x != nil {
		return Effect{}, errors.New("draft_sync")
	}
	return Effect{Path: dest, Digest: op.Digest, Changes: 1}, nil
}
