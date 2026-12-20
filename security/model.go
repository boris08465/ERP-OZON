// Package security implements the ERP training analyzer and incident-draft agent.
package security

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:@-]{0,119}$`)

func Decode(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return errors.New("invalid_json")
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("invalid_json")
	}
	return nil
}

type Event struct {
	Source   string    `json:"source"`
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Type     string    `json:"type"`
	Key      string    `json:"key"`
	Company  string    `json:"company,omitempty"`
	Document string    `json:"document,omitempty"`
	Artifact string    `json:"artifact,omitempty"`
}

func (e Event) Ref() string { return e.Source + ":" + e.ID }
func (e Event) Validate() string {
	if !identifier.MatchString(e.ID) || !identifier.MatchString(e.Key) || e.Time.IsZero() || len(e.Artifact) > 240 || len(e.Company) > 120 || len(e.Document) > 120 {
		return "invalid_schema"
	}
	if e.Source != "erp_auth" && e.Source != "erp_audit" && e.Source != "gateway" {
		return "invalid_source"
	}
	if e.Type != "login_failed" && e.Type != "stock_writeoff" && e.Type != "heartbeat" {
		return "invalid_type"
	}
	if e.Type == "stock_writeoff" && (e.Source != "erp_audit" || !identifier.MatchString(e.Company) || !identifier.MatchString(e.Document)) {
		return "invalid_schema"
	}
	if e.Type == "login_failed" && e.Source == "erp_audit" {
		return "invalid_schema"
	}
	return ""
}

type Finding struct {
	ID       string    `json:"id"`
	Rule     string    `json:"rule"`
	Key      string    `json:"key"`
	Company  string    `json:"company"`
	Time     time.Time `json:"time"`
	Evidence []string  `json:"evidence"`
}
type Counters struct {
	Read      int            `json:"read"`
	Accepted  int            `json:"accepted"`
	Rejected  map[string]int `json:"rejected"`
	PeakState int            `json:"peak_state"`
}
type Report struct {
	Version  int       `json:"version"`
	Status   string    `json:"status"`
	Reason   string    `json:"reason,omitempty"`
	Counters Counters  `json:"counters"`
	Findings []Finding `json:"findings"`
}

func (r Report) Validate() error {
	bad := errors.New("report_contract")
	if r.Version != 1 || (r.Status != "complete" && r.Status != "partial") || r.Findings == nil || r.Counters.Rejected == nil || r.Counters.Read < 0 || r.Counters.Accepted < 0 || r.Counters.PeakState < 0 || len(r.Findings) > 100000 {
		return bad
	}
	if (r.Status == "partial") != (r.Reason != "") {
		return bad
	}
	total := r.Counters.Accepted
	for _, n := range r.Counters.Rejected {
		if n < 0 {
			return bad
		}
		total += n
	}
	if total != r.Counters.Read {
		return bad
	}
	ids := map[string]bool{}
	for _, f := range r.Findings {
		if !identifier.MatchString(f.Key) || !identifier.MatchString(f.Company) || f.Time.IsZero() || ids[f.ID] || !strings.HasPrefix(f.ID, f.Rule+":") {
			return bad
		}
		ids[f.ID] = true
		want := 2
		if f.Rule == "failed_logins_then_writeoff" {
			want = 4
		} else if f.Rule != "repeated_writeoffs" {
			return bad
		}
		if len(f.Evidence) != want {
			return bad
		}
		refs := map[string]bool{}
		for _, ref := range f.Evidence {
			source, id, ok := strings.Cut(ref, ":")
			if !ok || !identifier.MatchString(id) || (source != "erp_auth" && source != "erp_audit" && source != "gateway") || refs[ref] {
				return bad
			}
			refs[ref] = true
		}
	}
	return nil
}
