//go:build linux

package security

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"sync"
)

const ProtocolVersion = "2024-11-05"

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
type rpc struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int            `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}
type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}
type toolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError"`
}

func ServeMCP(input io.Reader, output io.Writer, dataRoot string, readLimit int) error {
	if readLimit < 1 || readLimit > 1<<20 {
		return errors.New("read_limit")
	}
	root, err := OpenRoot(dataRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	s := bufio.NewScanner(input)
	s.Buffer(make([]byte, 4096), 65536)
	enc := json.NewEncoder(output)
	initialized, ready := false, false
	for s.Scan() {
		var q rpc
		valid := Decode(s.Bytes(), &q) == nil && q.JSONRPC == "2.0" && q.Method != "" && q.Result == nil && q.Error == nil
		if !valid {
			if enc.Encode(rpc{JSONRPC: "2.0", Error: &rpcError{-32700, "invalid_request"}}) != nil {
				return errors.New("mcp_write")
			}
			continue
		}
		if q.ID == nil {
			if q.Method == "notifications/initialized" && initialized {
				ready = true
			}
			continue
		}
		resp := rpc{JSONRPC: "2.0", ID: q.ID}
		var result any
		fail := func(code int, msg string) { resp.Error = &rpcError{code, msg} }
		switch q.Method {
		case "initialize":
			var p struct {
				Protocol     string            `json:"protocolVersion"`
				Capabilities map[string]any    `json:"capabilities"`
				ClientInfo   map[string]string `json:"clientInfo"`
			}
			if initialized || Decode(q.Params, &p) != nil || p.Protocol != ProtocolVersion {
				fail(-32602, "protocol_version")
				break
			}
			initialized = true
			result = map[string]any{"protocolVersion": ProtocolVersion, "capabilities": map[string]any{"tools": map[string]bool{"listChanged": false}}, "serverInfo": map[string]string{"name": "erp-security", "version": "1.0.0"}}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			if !ready {
				fail(-32000, "not_initialized")
				break
			}
			result = map[string]any{"tools": []any{map[string]any{"name": "read_report", "description": "Read a bounded ERP security report inside the operator-selected data root", "inputSchema": toolSchema("read_report")}}}
		case "tools/call":
			if !ready {
				fail(-32000, "not_initialized")
				break
			}
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if Decode(q.Params, &p) != nil || p.Name != "read_report" {
				fail(-32602, "unknown_tool")
				break
			}
			var a ReadArgs
			reason := ""
			var report Report
			if Decode(p.Arguments, &a) != nil || !safeName(a.Path) {
				reason = "invalid_arguments"
			} else {
				b, x := root.Read(a.Path, readLimit)
				if x != nil {
					reason = x.Error()
				} else if Decode(b, &report) != nil || report.Validate() != nil {
					reason = "report_contract"
				}
			}
			if reason != "" {
				result = toolResult{Content: []content{{Type: "text", Text: reason}}, IsError: true}
			} else {
				b, _ := json.Marshal(report)
				result = toolResult{Content: []content{{Type: "text", Text: string(b)}}}
			}
		default:
			fail(-32601, "method_not_found")
		}
		if resp.Error == nil {
			resp.Result, _ = json.Marshal(result)
		}
		if enc.Encode(resp) != nil {
			return errors.New("mcp_write")
		}
	}
	return s.Err()
}

type MCPClient struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	scan   *bufio.Scanner
	cancel context.CancelFunc
	mu     sync.Mutex
	next   int
	done   chan error
	once   sync.Once
}

func NewMCPClient(ctx context.Context, binary, dataRoot string, limit int) (*MCPClient, error) {
	cctx, cancel := context.WithCancel(ctx)
	cmd := process(cctx, binary, "mcp-server", "--data-root", dataRoot, "--read-limit", fmtInt(limit))
	cmd.Stderr = io.Discard
	in, e := cmd.StdinPipe()
	if e != nil {
		cancel()
		return nil, errors.New("mcp_unavailable")
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		cancel()
		return nil, errors.New("mcp_unavailable")
	}
	if cmd.Start() != nil {
		in.Close()
		cancel()
		return nil, errors.New("mcp_unavailable")
	}
	c := &MCPClient{cmd: cmd, in: in, scan: bufio.NewScanner(out), cancel: cancel, done: make(chan error, 1)}
	c.scan.Buffer(make([]byte, 4096), 2<<20)
	go func() { c.done <- cmd.Wait() }()
	var init struct {
		Protocol     string          `json:"protocolVersion"`
		Capabilities json.RawMessage `json:"capabilities"`
		ServerInfo   json.RawMessage `json:"serverInfo"`
	}
	if c.call(ctx, "initialize", map[string]any{"protocolVersion": ProtocolVersion, "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "erp-agent", "version": "1.0.0"}}, &init) != nil || init.Protocol != ProtocolVersion {
		c.Close()
		return nil, errors.New("mcp_contract")
	}
	if json.NewEncoder(c.in).Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}) != nil {
		c.Close()
		return nil, errors.New("mcp_unavailable")
	}
	var tools struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Schema      json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if c.call(ctx, "tools/list", map[string]any{}, &tools) != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "read_report" {
		c.Close()
		return nil, errors.New("mcp_contract")
	}
	return c, nil
}
func fmtInt(n int) string { b, _ := json.Marshal(n); return string(b) }
func (c *MCPClient) call(ctx context.Context, method string, params any, target any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	id := c.next
	done := make(chan error, 1)
	go func() {
		b, _ := json.Marshal(params)
		if json.NewEncoder(c.in).Encode(rpc{JSONRPC: "2.0", ID: &id, Method: method, Params: b}) != nil {
			done <- errors.New("mcp_unavailable")
			return
		}
		if !c.scan.Scan() {
			done <- errors.New("mcp_contract")
			return
		}
		var r rpc
		if Decode(c.scan.Bytes(), &r) != nil || r.JSONRPC != "2.0" || r.ID == nil || *r.ID != id || r.Method != "" || (r.Error == nil) == (r.Result == nil) {
			done <- errors.New("mcp_contract")
			return
		}
		if r.Error != nil {
			done <- errors.New("mcp_denied")
			return
		}
		if Decode(r.Result, target) != nil {
			done <- errors.New("mcp_contract")
			return
		}
		done <- nil
	}()
	select {
	case e := <-done:
		return e
	case <-ctx.Done():
		c.cancel()
		<-done
		return errors.New("mcp_timeout")
	}
}
func (c *MCPClient) ReadReport(ctx context.Context, path string) (Report, error) {
	var v toolResult
	err := c.call(ctx, "tools/call", map[string]any{"name": "read_report", "arguments": ReadArgs{Path: path}}, &v)
	if err != nil {
		return Report{}, err
	}
	if len(v.Content) != 1 || v.Content[0].Type != "text" {
		return Report{}, errors.New("mcp_contract")
	}
	if v.IsError {
		return Report{}, errors.New("mcp_denied")
	}
	var r Report
	if Decode([]byte(v.Content[0].Text), &r) != nil || r.Validate() != nil {
		return Report{}, errors.New("mcp_contract")
	}
	return r, nil
}
func (c *MCPClient) Close() error {
	c.once.Do(func() { c.in.Close(); c.cancel(); <-c.done })
	return nil
}
