package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecurityEventSchemaAndRedaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if e := writeSecurityEvent(path, "login_failed", " Alice ", 0, 0); e != nil {
		t.Fatal(e)
	}
	if e := writeSecurityEvent(path, "stock_writeoff", "alice", 3, 10); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatal(string(b))
	}
	for _, line := range lines {
		var v map[string]any
		if json.Unmarshal([]byte(line), &v) != nil || v["key"] != "alice" || v["id"] == "" || v["time"] == "" {
			t.Fatal(line)
		}
		for _, key := range []string{"password", "token", "cookie", "DATABASE_URL"} {
			if _, ok := v[key]; ok {
				t.Fatal("sensitive field", key)
			}
		}
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
}
