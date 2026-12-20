//go:build linux

package security

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sampleEvents() []Event {
	t := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	out := []Event{}
	for i, id := range []string{"a1", "a2", "a3"} {
		out = append(out, Event{Source: "erp_auth", ID: id, Time: t.Add(time.Duration(i) * time.Second), Type: "login_failed", Key: "alice"})
	}
	for i, id := range []string{"w1", "w2"} {
		out = append(out, Event{Source: "erp_audit", ID: id, Time: t.Add(time.Duration(i+3) * time.Second), Type: "stock_writeoff", Key: "alice", Company: "c1", Document: id})
	}
	return out
}
func encodeEvents(e []Event) []byte {
	var b bytes.Buffer
	for _, v := range e {
		json.NewEncoder(&b).Encode(v)
	}
	return b.Bytes()
}
func analyzeTest(t *testing.T, b []byte, c Config) (Report, error) {
	t.Helper()
	r, e := OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	return Analyze(context.Background(), io.NopCloser(bytes.NewReader(b)), r, c)
}

func TestCorrelationEvidenceAndWorkers(t *testing.T) {
	e := sampleEvents()
	e = append(e, Event{Source: "erp_audit", ID: "other", Time: e[4].Time, Type: "stock_writeoff", Key: "bob", Company: "c2", Document: "9"})
	c := DefaultConfig()
	c.Workers = 1
	a, x := analyzeTest(t, encodeEvents(e), c)
	if x != nil {
		t.Fatal(x)
	}
	c.Workers = 8
	b, x := analyzeTest(t, encodeEvents(e), c)
	if x != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("nondeterministic report", x)
	}
	if len(a.Findings) != 3 {
		t.Fatal(a.Findings)
	}
	for _, f := range a.Findings {
		if f.Key != "alice" {
			t.Fatal("unrelated actor triggered")
		}
		if f.Rule == "failed_logins_then_writeoff" && len(f.Evidence) != 4 {
			t.Fatal(f.Evidence)
		}
	}
}
func TestDuplicateAndConflictingID(t *testing.T) {
	e := sampleEvents()
	changed := e[0]
	changed.Key = "mallory"
	e = append(e, e[0], changed)
	r, x := analyzeTest(t, encodeEvents(e), DefaultConfig())
	if x != nil || r.Counters.Accepted != 5 || r.Counters.Rejected["duplicate"] != 1 || r.Counters.Rejected["conflicting_duplicate"] != 1 || len(r.Findings) != 3 {
		t.Fatal(r, x)
	}
}
func TestEventTimeWindowBoundary(t *testing.T) {
	e := sampleEvents()
	e[3].Time = e[0].Time.Add(5 * time.Minute)
	e[4].Time = e[0].Time.Add(5*time.Minute + time.Second)
	c := DefaultConfig()
	c.Lateness = 10 * time.Minute
	r, x := analyzeTest(t, encodeEvents(e), c)
	if x != nil || len(r.Findings) != 2 {
		t.Fatal(r, x)
	}
	if r.Findings[0].ID != "failed_logins_then_writeoff:erp_audit:w1" {
		t.Fatal(r.Findings)
	}
}
func TestLatenessRecoveryAndOversizedRecord(t *testing.T) {
	e := sampleEvents()
	tick := Event{Source: "gateway", ID: "tick", Time: e[0].Time.Add(time.Minute), Type: "heartbeat", Key: "clock"}
	late := e[0]
	late.ID = "late"
	recent := late
	recent.ID = "recent"
	recent.Time = e[0].Time.Add(35 * time.Second)
	b := encodeEvents(append(e, tick, late, recent))
	b = append(b, []byte("{broken\n"+strings.Repeat("x", 70000)+"\n")...)
	r, x := analyzeTest(t, b, DefaultConfig())
	if x != nil || r.Counters.Read != 10 || r.Counters.Accepted != 7 || r.Counters.Rejected["late"] != 1 || r.Counters.Rejected["invalid_json"] != 1 || r.Counters.Rejected["line_limit"] != 1 {
		t.Fatal(r, x)
	}
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("synthetic source failure") }
func TestSourceFailureIsPartial(t *testing.T) {
	root, _ := OpenRoot(t.TempDir())
	defer root.Close()
	r, e := Analyze(context.Background(), io.NopCloser(io.MultiReader(bytes.NewReader(encodeEvents(sampleEvents())), brokenReader{})), root, DefaultConfig())
	if e == nil || r.Status != "partial" || r.Reason != "source_error" {
		t.Fatal(r, e)
	}
}
func TestStateAndDedupAndFindingLimits(t *testing.T) {
	for _, kind := range []string{"state", "seen", "findings"} {
		t.Run(kind, func(t *testing.T) {
			c := DefaultConfig()
			reason := ""
			switch kind {
			case "state":
				c.MaxState = 1
				reason = "state_limit"
			case "seen":
				c.MaxSeen = 1
				reason = "seen_limit"
			case "findings":
				c.MaxFindings = 1
				reason = "findings_limit"
			}
			r, e := analyzeTest(t, encodeEvents(sampleEvents()), c)
			if e == nil || r.Status != "partial" || r.Reason != reason || len(r.Findings) > c.MaxFindings {
				t.Fatal(r, e)
			}
		})
	}
}
func TestExpiredStateFreedBeforeAdmission(t *testing.T) {
	e := sampleEvents()
	e = append(e[:3], e[3])
	e[3].Time = e[0].Time.Add(time.Hour)
	c := DefaultConfig()
	c.Lateness = 0
	c.MaxState = 3
	r, x := analyzeTest(t, encodeEvents(e), c)
	if x != nil || r.Counters.Accepted != 4 || len(r.Findings) != 0 {
		t.Fatal(r, x)
	}
}
func TestCancelBlockedInputAndWriter(t *testing.T) {
	root, _ := OpenRoot(t.TempDir())
	defer root.Close()
	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	r, e := Analyze(ctx, reader, root, DefaultConfig())
	if e == nil || r.Reason != "cancelled" || time.Since(start) > time.Second {
		t.Fatal(r, e)
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	ctx2, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if e = WriteJSON(ctx2, pw, r); e == nil {
		t.Fatal("blocked output did not cancel")
	}
}

type countingInput struct {
	*bytes.Reader
	count atomic.Int64
}

func (c *countingInput) Read(p []byte) (int, error) {
	n, e := c.Reader.Read(p)
	c.count.Add(int64(n))
	return n, e
}
func (c *countingInput) Close() error { return nil }
func TestSlowParserBackpressureAndCancel(t *testing.T) {
	data := bytes.Repeat(encodeEvents(sampleEvents()[:1]), 10000)
	input := &countingInput{Reader: bytes.NewReader(data)}
	root, _ := OpenRoot(t.TempDir())
	defer root.Close()
	c := DefaultConfig()
	c.Workers = 1
	c.Queue = 1
	c.ParseDelay = time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	r, e := Analyze(ctx, input, root, c)
	if e == nil || r.Reason != "cancelled" || input.count.Load() > 8192 {
		t.Fatal("queue did not apply backpressure", r, e, input.count.Load())
	}
}
func TestSandboxAndDiagnostic(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private")
	os.WriteFile(outside, []byte("outside"), 0600)
	os.WriteFile(filepath.Join(dir, "inside"), []byte("abc"), 0600)
	os.Symlink(outside, filepath.Join(dir, "escape"))
	root, _ := OpenRoot(dir)
	defer root.Close()
	if b, e := root.Read("inside", 10); e != nil || string(b) != "abc" {
		t.Fatal(e)
	}
	for _, p := range []string{"../private", outside, "escape"} {
		if _, e := root.Read(p, 100); e == nil {
			t.Fatal("escaped root", p)
		}
	}
	if _, e := root.Read("inside", 2); e == nil {
		t.Fatal("read limit")
	}
	v, e := Diagnose(context.Background(), root, Diagnostic{Tool: "file_bytes", Path: "inside"}, time.Second, 100)
	if e != nil || v != "3" {
		t.Fatal(v, e)
	}
	for _, d := range []Diagnostic{{Tool: "/bin/sh", Path: "inside"}, {Tool: "file_bytes", Path: "../private"}} {
		if _, e := Diagnose(context.Background(), root, d, time.Second, 100); e == nil {
			t.Fatal("diagnostic policy")
		}
	}
	if _, e = Diagnose(context.Background(), root, Diagnostic{Tool: "file_bytes", Path: "inside"}, time.Second, 1); e == nil || e.Error() != "output_limit" {
		t.Fatal(e)
	}
	if _, e = Diagnose(context.Background(), root, Diagnostic{Tool: "file_bytes", Path: "inside"}, time.Nanosecond, 100); e == nil || e.Error() != "diagnostic_timeout" {
		t.Fatal(e)
	}
}
func TestSymlinkReplacementCannotReadOutside(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("outside"), 0600)
	os.WriteFile(filepath.Join(dir, "inside"), []byte("inside"), 0600)
	root, _ := OpenRoot(dir)
	defer root.Close()
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			select {
			case <-done:
				return
			default:
			}
			os.Remove(filepath.Join(dir, "link"))
			os.Symlink(outside, filepath.Join(dir, "link"))
			os.Remove(filepath.Join(dir, "link"))
			os.Symlink("inside", filepath.Join(dir, "link"))
		}
	}()
	for i := 0; i < 200; i++ {
		b, e := root.Read("link", 100)
		if e == nil && string(b) != "inside" {
			close(done)
			<-finished
			t.Fatal("read outside root")
		}
	}
	close(done)
	<-finished
}
func TestFIFOArtifactCannotHang(t *testing.T) {
	dir := t.TempDir()
	if e := makeFIFO(filepath.Join(dir, "fifo")); e != nil {
		t.Fatal(e)
	}
	root, _ := OpenRoot(dir)
	defer root.Close()
	if _, e := root.Read("fifo", 100); e == nil {
		t.Fatal("FIFO accepted")
	}
}
