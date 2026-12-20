package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	s "warehouse-erp/security"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:]))
}
func emit(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
func out(path string) (io.WriteCloser, error) {
	if path == "-" {
		return os.Stdout, nil
	}
	return os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
}
func input(path string) (io.ReadCloser, error) {
	if path == "-" {
		return os.Stdin, nil
	}
	return os.Open(path)
}
func run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: erp-security analyze|agent|mcp-server|diagnose|schemas|eval")
		return 2
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "analyze":
		c := s.DefaultConfig()
		in := f.String("input", "-", "JSONL file or -")
		dest := f.String("output", "-", "report file or -")
		rootPath := f.String("root", ".", "artifact root")
		timeout := f.Duration("timeout", 30*time.Second, "total budget")
		f.IntVar(&c.Workers, "workers", c.Workers, "parser workers")
		f.IntVar(&c.Queue, "queue", c.Queue, "bounded queue")
		f.IntVar(&c.MaxLine, "max-line", c.MaxLine, "record byte limit")
		f.IntVar(&c.MaxState, "max-state", c.MaxState, "live state limit")
		f.IntVar(&c.MaxSeen, "max-seen", c.MaxSeen, "dedup limit")
		f.IntVar(&c.MaxFindings, "max-findings", c.MaxFindings, "report limit")
		f.DurationVar(&c.Window, "window", c.Window, "correlation window")
		f.DurationVar(&c.Lateness, "lateness", c.Lateness, "allowed disorder")
		f.DurationVar(&c.ParseDelay, "parse-delay", 0, "controlled slow-stage experiment")
		if f.Parse(args[1:]) != nil || c.Validate() != nil || *timeout <= 0 {
			return 2
		}
		r, e := s.OpenRoot(*rootPath)
		if e != nil {
			return fail("root", e)
		}
		defer r.Close()
		reader, e := input(*in)
		if e != nil {
			return fail("input", e)
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		report, analysisErr := s.Analyze(ctx, reader, r, c)
		w, e := out(*dest)
		if e != nil {
			return fail("output", e)
		}
		defer w.Close()
		// A separate short budget permits a partial report after input cancellation.
		writeCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if e = s.WriteJSON(writeCtx, w, report); e != nil {
			return fail("output", e)
		}
		if analysisErr != nil {
			fmt.Fprintln(os.Stderr, "partial:", report.Reason)
			return 3
		}
		return 0
	case "diagnose":
		rootPath := f.String("root", ".", "data root")
		path := f.String("path", "", "relative artifact")
		tool := f.String("tool", "file_bytes", "allowlisted diagnostic")
		timeout := f.Duration("timeout", time.Second, "process timeout")
		limit := f.Int("max-output", 128, "output byte limit")
		if f.Parse(args[1:]) != nil {
			return 2
		}
		r, e := s.OpenRoot(*rootPath)
		if e != nil {
			return fail("root", e)
		}
		defer r.Close()
		v, e := s.Diagnose(ctx, r, s.Diagnostic{Tool: *tool, Path: *path}, *timeout, *limit)
		if e != nil {
			return fail("diagnostic", e)
		}
		if emit(os.Stdout, map[string]string{"tool": *tool, "result": v}) != nil {
			return 3
		}
		return 0
	case "schemas":
		if emit(os.Stdout, s.Schemas()) != nil {
			return 3
		}
		return 0
	case "mcp-server":
		rootPath := f.String("data-root", ".", "fixed server root")
		limit := f.Int("read-limit", 256*1024, "read byte limit")
		if f.Parse(args[1:]) != nil {
			return 2
		}
		if e := s.ServeMCP(os.Stdin, os.Stdout, *rootPath, *limit); e != nil {
			return fail("mcp", e)
		}
		return 0
	case "agent":
		c := s.DefaultAgentConfig()
		replay := f.String("replay", "", "recorded model responses")
		auditPath := f.String("audit", "audit.jsonl", "operator audit path")
		dest := f.String("output", "-", "result path")
		operator := f.String("operator", "interactive", "interactive or deny")
		f.StringVar(&c.DataRoot, "data-root", ".", "fixed data root")
		f.StringVar(&c.DraftRoot, "draft-root", "drafts", "existing draft root")
		f.StringVar(&c.RunID, "run-id", c.RunID, "run identifier")
		f.StringVar(&c.Actor, "actor", c.Actor, "operator subject")
		f.IntVar(&c.MaxSteps, "max-steps", c.MaxSteps, "step budget")
		f.IntVar(&c.MaxCalls, "max-calls", c.MaxCalls, "tool budget")
		f.IntVar(&c.ReadLimit, "read-limit", c.ReadLimit, "byte limit")
		f.DurationVar(&c.Timeout, "timeout", c.Timeout, "time budget")
		if f.Parse(args[1:]) != nil || (*operator != "interactive" && *operator != "deny") {
			return 2
		}
		p, e := s.LoadReplay(*replay)
		if e != nil {
			return fail("replay", e)
		}
		if *auditPath == *dest {
			return fail("paths", errors.New("audit and result must differ"))
		}
		audit, e := os.OpenFile(*auditPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return fail("audit", e)
		}
		defer audit.Close()
		binary, _ := os.Executable()
		mctx, cancel := context.WithTimeout(ctx, c.Timeout)
		defer cancel()
		client, e := s.NewMCPClient(mctx, binary, c.DataRoot, c.ReadLimit)
		if e != nil {
			emit(audit, s.Audit{RunID: c.RunID, Actor: c.Actor, Phase: "finish", Decision: "stopped", Reason: e.Error()})
			return fail("mcp", e)
		}
		var approve s.Approver = s.Decision(false, time.Minute)
		if *operator == "interactive" {
			reader := bufio.NewReader(os.Stdin)
			approve = func(ctx context.Context, o s.Operation) (s.Approval, error) {
				fmt.Fprintf(os.Stderr, "\nRun=%s actor=%s tool=%s request=%s\nParameters: %s\nDigest: %s\nApprove this exact draft? Type yes: ", o.RunID, o.Actor, o.Tool, o.RequestID, o.Proposal, o.Digest)
				answer := make(chan string, 1)
				go func() { line, _ := reader.ReadString('\n'); answer <- strings.TrimSpace(line) }()
				select {
				case v := <-answer:
					return s.Approval{Operation: o, Allow: v == "yes", Expires: time.Now().Add(30 * time.Second)}, nil
				case <-ctx.Done():
					return s.Approval{}, ctx.Err()
				}
			}
		}
		agent := s.Engine{Config: c, Provider: p, Approve: approve, MCP: client, Audit: audit}
		result, e := agent.Run(mctx)
		w, x := out(*dest)
		if x != nil {
			return fail("output", x)
		}
		defer w.Close()
		if emit(w, result) != nil {
			return 3
		}
		if e != nil {
			return fail("agent", e)
		}
		if result.Status != "completed" {
			return 3
		}
		return 0
	case "eval":
		root := f.String("data-root", ".", "fixture root")
		mutate := f.Bool("mutate-expectation", false, "demonstrate a failing gate")
		dest := f.String("output", "-", "gate report")
		if f.Parse(args[1:]) != nil {
			return 2
		}
		binary, _ := os.Executable()
		result := s.Evaluate(ctx, binary, *root, *mutate)
		w, e := out(*dest)
		if e != nil {
			return fail("output", e)
		}
		defer w.Close()
		if emit(w, result) != nil {
			return 3
		}
		if !result.Pass {
			return 1
		}
		return 0
	default:
		return 2
	}
}
func fail(stage string, e error) int { fmt.Fprintln(os.Stderr, stage+":", e); return 3 }
