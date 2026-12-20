//go:build linux

package security

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func makeFIFO(path string) error { return syscall.Mkfifo(path, 0600) }
func TestApprovalBindsAllFieldsAndExpiry(t *testing.T) {
	o := Operation{RunID: "run1", Actor: "alice", RequestID: "q1", Tool: "write_draft", Digest: "abc"}
	a := Approval{Operation: o, Allow: true, Expires: time.Now().Add(time.Minute)}
	if !ValidApproval(a, o, time.Now()) {
		t.Fatal("valid approval rejected")
	}
	for _, field := range []string{"run", "actor", "request", "tool", "digest", "expired", "deny"} {
		b := a
		switch field {
		case "run":
			b.RunID = "other"
		case "actor":
			b.Actor = "bob"
		case "request":
			b.RequestID = "q2"
		case "tool":
			b.Tool = "read_artifact"
		case "digest":
			b.Digest = "def"
		case "expired":
			b.Expires = time.Now().Add(-time.Second)
		case "deny":
			b.Allow = false
		}
		if ValidApproval(b, o, time.Now()) {
			t.Fatal("binding failed", field)
		}
	}
}
func TestConcurrentRetryCommitsOneEffect(t *testing.T) {
	dir := t.TempDir()
	o := Operation{RunID: "run1", Actor: "alice", RequestID: "q1", Tool: "write_draft", Digest: "abc"}
	a := DraftArgs{Path: "incident.md", Content: "one draft", Evidence: []string{"s:e1"}}
	var wg sync.WaitGroup
	var changes, approvals, failures atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, x := commitDraft(context.Background(), dir, o, a, func() (Approval, error) {
				approvals.Add(1)
				return Approval{Operation: o, Allow: true, Expires: time.Now().Add(time.Minute)}, nil
			})
			if x != nil {
				failures.Add(1)
			}
			changes.Add(int64(e.Changes))
		}()
	}
	wg.Wait()
	if failures.Load() != 0 || changes.Load() != 1 || approvals.Load() != 1 {
		t.Fatal(failures.Load(), changes.Load(), approvals.Load())
	}
	content, e := os.ReadFile(filepath.Join(dir, "run1__q1", "incident.md"))
	if e != nil || string(content) != "one draft" {
		t.Fatal(e)
	}
	other := o
	other.Digest = "changed"
	if _, e := commitDraft(context.Background(), dir, other, a, nil); e == nil || e.Error() != "replay_mismatch" {
		t.Fatal(e)
	}
}
func TestMCPServerRequiresInitializationAndEnforcesRoot(t *testing.T) {
	dir := t.TempDir()
	r, err := analyzeTest(t, encodeEvents(sampleEvents()), DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	os.WriteFile(filepath.Join(dir, "report.json"), b, 0600)
	requests := []string{`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_report","arguments":{"path":"report.json"}}}`, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"read_report","arguments":{"path":"../outside"}}}`}
	var output bytes.Buffer
	if e := ServeMCP(strings.NewReader(strings.Join(requests, "\n")+"\n"), &output, dir, 256*1024); e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 5 {
		t.Fatal(output.String())
	}
	var first, last rpc
	Decode([]byte(lines[0]), &first)
	Decode([]byte(lines[4]), &last)
	if first.Error == nil {
		t.Fatal("pre-initialize request allowed")
	}
	var v toolResult
	if Decode(last.Result, &v) != nil || !v.IsError {
		t.Fatal("direct MCP root bypass", last)
	}
}
func TestMCPClientRejectsMalformedReplyAndStopsProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad-server")
	os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' '{\"jsonrpc\":\"2.0\",\"id\":99,\"result\":{}}'\nsleep 30\n"), 0700)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	c, e := NewMCPClient(ctx, path, t.TempDir(), 100)
	if c != nil {
		c.Close()
	}
	if e == nil || time.Since(start) > time.Second {
		t.Fatal("malformed reply accepted or process remained", e)
	}
}
func TestProcessTimeoutKillsChildGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	c := process(ctx, "/bin/sh", "-c", "sleep 30 & wait")
	start := time.Now()
	if e := c.Run(); e == nil || time.Since(start) > time.Second {
		t.Fatal(e)
	}
	if c.ProcessState == nil || !c.ProcessState.Exited() && c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("child not reaped")
	}
}
