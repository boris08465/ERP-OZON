package security

import (
	"bufio"
	"bytes"
	"container/heap"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
	"time"
)

type Config struct {
	Workers     int           `json:"workers"`
	Queue       int           `json:"queue"`
	MaxLine     int           `json:"max_line"`
	MaxState    int           `json:"max_state"`
	MaxSeen     int           `json:"max_seen"`
	MaxFindings int           `json:"max_findings"`
	Window      time.Duration `json:"window"`
	Lateness    time.Duration `json:"lateness"`
	ParseDelay  time.Duration `json:"parse_delay"`
}

func DefaultConfig() Config {
	return Config{Workers: 4, Queue: 32, MaxLine: 65536, MaxState: 4096, MaxSeen: 200000, MaxFindings: 4096, Window: 5 * time.Minute, Lateness: 30 * time.Second}
}
func (c Config) Validate() error {
	if c.Workers < 1 || c.Workers > 64 || c.Queue < 1 || c.Queue > 4096 || c.MaxLine < 128 || c.MaxLine > 1<<20 || c.MaxState < 1 || c.MaxState > 100000 || c.MaxSeen < 1 || c.MaxSeen > 1000000 || c.MaxFindings < 1 || c.MaxFindings > 100000 || c.Window <= 0 || c.Window > time.Hour || c.Lateness < 0 || c.Lateness > time.Hour || c.ParseDelay < 0 || c.ParseDelay > time.Second {
		return errors.New("invalid_config")
	}
	return nil
}
func jsonEncode(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

type row struct {
	seq    int
	data   []byte
	reason string
}
type parsed struct {
	seq    int
	event  Event
	reason string
}
type events []Event

func (h events) Len() int { return len(h) }
func (h events) Less(i, j int) bool {
	if h[i].Time.Equal(h[j].Time) {
		return h[i].Ref() < h[j].Ref()
	}
	return h[i].Time.Before(h[j].Time)
}
func (h events) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *events) Push(x any)   { *h = append(*h, x.(Event)) }
func (h *events) Pop() any     { a := *h; x := a[len(a)-1]; *h = a[:len(a)-1]; return x }

// readLine drains an oversized record without allocating its full contents.
func readLine(r *bufio.Reader, limit int) ([]byte, bool, error) {
	var b []byte
	oversize := false
	for {
		p, e := r.ReadSlice('\n')
		if !oversize {
			if len(b)+len(p) > limit {
				oversize = true
				b = nil
			} else {
				b = append(b, p...)
			}
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		return bytes.TrimSpace(b), oversize, e
	}
}
func Analyze(parent context.Context, input io.ReadCloser, root *Root, c Config) (Report, error) {
	report := Report{Version: 1, Status: "complete", Counters: Counters{Rejected: map[string]int{}}, Findings: []Finding{}}
	if e := c.Validate(); e != nil {
		return report, e
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer input.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			input.Close()
		case <-done:
		}
	}()
	jobs := make(chan row, c.Queue)
	out := make(chan parsed, c.Queue)
	// Credits bound both queues plus results waiting for an earlier sequence.
	credits := make(chan struct{}, c.Queue+c.Workers)
	readErr := make(chan error, 1)
	go func() {
		defer close(jobs)
		r := bufio.NewReaderSize(input, 4096)
		seq := 0
		for {
			select {
			case credits <- struct{}{}:
			case <-ctx.Done():
				readErr <- ctx.Err()
				return
			}
			b, large, e := readLine(r, c.MaxLine)
			if e != nil && e != io.EOF {
				<-credits
				readErr <- errors.New("source_error")
				return
			}
			if e == io.EOF && len(b) == 0 && !large {
				<-credits
				readErr <- nil
				return
			}
			x := row{seq: seq, data: b}
			if large {
				x.reason = "line_limit"
			}
			seq++
			select {
			case jobs <- x:
			case <-ctx.Done():
				readErr <- ctx.Err()
				return
			}
			if e == io.EOF {
				readErr <- nil
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for i := 0; i < c.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for x := range jobs {
				if c.ParseDelay > 0 {
					select {
					case <-time.After(c.ParseDelay):
					case <-ctx.Done():
						return
					}
				}
				p := parsed{seq: x.seq, reason: x.reason}
				if p.reason == "" {
					if Decode(x.data, &p.event) != nil {
						p.reason = "invalid_json"
					} else {
						p.reason = p.event.Validate()
					}
				}
				if p.reason == "" && p.event.Artifact != "" {
					f, e := root.Open(p.event.Artifact)
					if e != nil {
						p.reason = "artifact_denied"
					} else {
						f.Close()
					}
				}
				select {
				case out <- p:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() { wg.Wait(); close(out) }()
	seen := map[string]Event{}
	pending := map[int]parsed{}
	next := 0
	h := &events{}
	heap.Init(h)
	history := []Event{}
	var maximum time.Time
	fatal := ""
	processEvent := func(e Event) {
		cut := e.Time.Add(-c.Window)
		idx := sort.Search(len(history), func(i int) bool { return !history[i].Time.Before(cut) })
		history = append(history[:0], history[idx:]...)
		if e.Type == "stock_writeoff" {
			failed := []string{}
			written := []string{}
			for _, p := range history {
				if p.Key != e.Key {
					continue
				}
				if p.Type == "login_failed" && p.Source != e.Source {
					failed = append(failed, p.Ref())
				}
				if p.Type == "stock_writeoff" && p.Company == e.Company {
					written = append(written, p.Ref())
				}
			}
			add := func(rule string, ev []string) {
				if len(report.Findings) >= c.MaxFindings {
					fatal = "findings_limit"
					return
				}
				ev = append(ev, e.Ref())
				sort.Strings(ev)
				report.Findings = append(report.Findings, Finding{ID: rule + ":" + e.Ref(), Rule: rule, Key: e.Key, Company: e.Company, Time: e.Time, Evidence: ev})
			}
			if len(failed) >= 3 {
				add("failed_logins_then_writeoff", failed[len(failed)-3:])
			}
			if len(written) >= 1 {
				add("repeated_writeoffs", written[len(written)-1:])
			}
		}
		if e.Type != "heartbeat" {
			history = append(history, e)
		}
	}
	accept := func(p parsed) {
		report.Counters.Read++
		reject := func(s string) { report.Counters.Rejected[s]++ }
		if p.reason != "" {
			reject(p.reason)
			return
		}
		e := p.event
		if old, ok := seen[e.Ref()]; ok {
			if old == e {
				reject("duplicate")
			} else {
				reject("conflicting_duplicate")
			}
			return
		}
		if !maximum.IsZero() && e.Time.Before(maximum.Add(-c.Lateness)) {
			reject("late")
			return
		}
		if len(seen) >= c.MaxSeen {
			reject("seen_limit")
			fatal = "seen_limit"
			return
		}
		if e.Time.After(maximum) {
			maximum = e.Time
		}
		watermark := maximum.Add(-c.Lateness)
		for h.Len() > 0 && !(*h)[0].Time.After(watermark) && fatal == "" {
			processEvent(heap.Pop(h).(Event))
		}
		cut := watermark.Add(-c.Window)
		idx := sort.Search(len(history), func(i int) bool { return !history[i].Time.Before(cut) })
		history = append(history[:0], history[idx:]...)
		if fatal != "" {
			reject(fatal)
			return
		}
		if len(history)+h.Len() >= c.MaxState {
			reject("state_limit")
			fatal = "state_limit"
			return
		}
		seen[e.Ref()] = e
		report.Counters.Accepted++
		heap.Push(h, e)
		for h.Len() > 0 && !(*h)[0].Time.After(watermark) && fatal == "" {
			processEvent(heap.Pop(h).(Event))
		}
		if n := len(history) + h.Len(); n > report.Counters.PeakState {
			report.Counters.PeakState = n
		}
	}
	for p := range out {
		if fatal != "" {
			continue
		}
		pending[p.seq] = p
		for {
			v, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			next++
			<-credits
			accept(v)
			if fatal != "" {
				cancel()
				break
			}
		}
	}
	e := <-readErr
	if parent.Err() != nil {
		fatal = "cancelled"
	} else if fatal == "" && e != nil {
		fatal = "source_error"
	}
	if fatal == "" {
		for h.Len() > 0 && fatal == "" {
			processEvent(heap.Pop(h).(Event))
		}
	}
	sort.Slice(report.Findings, func(i, j int) bool { return report.Findings[i].ID < report.Findings[j].ID })
	if fatal != "" {
		report.Status = "partial"
		report.Reason = fatal
		return report, errors.New(fatal)
	}
	return report, nil
}
