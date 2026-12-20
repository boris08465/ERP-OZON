package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var securitySinkMu sync.Mutex
var securityKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:@-]{0,119}$`)

// SECURITY_EVENTS_FILE is an operator-selected JSONL sink. It never contains
// passwords, session cookies, request bodies, or SQL connection strings.
func securityEvent(kind, login string, company, document int64) {
	path := os.Getenv("SECURITY_EVENTS_FILE")
	if path == "" {
		return
	}
	if err := writeSecurityEvent(path, kind, login, company, document); err != nil {
		log.Print("security event sink unavailable")
	}
}
func writeSecurityEvent(path, kind, login string, company, document int64) error {
	key := strings.ToLower(strings.TrimSpace(login))
	if !securityKeyPattern.MatchString(key) {
		key = "invalid-login"
	}
	source := "erp_auth"
	id := ""
	if kind == "stock_writeoff" {
		source = "erp_audit"
		id = "document-" + strconv.FormatInt(document, 10)
	} else {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		id = hex.EncodeToString(b[:])
	}
	e := map[string]any{"source": source, "id": id, "time": time.Now().UTC(), "type": kind, "key": key}
	if company > 0 {
		e["company"] = "company" + strconv.FormatInt(company, 10)
	}
	if document > 0 {
		e["document"] = strconv.FormatInt(document, 10)
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	securitySinkMu.Lock()
	defer securitySinkMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(b)
	return err
}
