// Package mcp implements a Model Context Protocol client: stdio and
// streamable-HTTP servers, initialize handshake, tools/list and tools/call.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// protocolVersion is the MCP revision we speak.
const protocolVersion = "2025-03-26"

// rpcRequest is a JSON-RPC 2.0 call.
type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// transport sends one request and returns one result.
type transport interface {
	Request(ctx context.Context, method string, params any) (json.RawMessage, error)
	Notify(ctx context.Context, method string, params any) error
	Close() error
}

// ---- stdio transport ----

type stdioTransport struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	mu     sync.Mutex
	next   int64
	lines  chan string
	err    error
	cancel context.CancelFunc
	errBuf *tailBuf
}

// tailBuf keeps the last few kilobytes of a server's stderr so a crash
// reason can be surfaced instead of vanishing.
type tailBuf struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *tailBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = b.buf[len(b.buf)-b.max:]
	}
	return len(p), nil
}

func (b *tailBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := strings.TrimSpace(string(b.buf))
	s = strings.ReplaceAll(s, "\n", " · ")
	if len(s) > 240 {
		s = s[len(s)-240:]
	}
	return s
}

func newStdio(ctx context.Context, command string, args []string, env map[string]string) (*stdioTransport, error) {
	path := command
	if !strings.Contains(command, "/") {
		if p, err := exec.LookPath(command); err == nil {
			path = p
		} else {
			return nil, fmt.Errorf("mcp command %q not found in PATH", command)
		}
	}
	// The server process must outlive the tool call that started it (the
	// caller's ctx only bounds the handshake), so the command runs under a
	// background context and is killed by Close.
	cctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(cctx, path, args...)
	cmd.Env = os.Environ()
	for k, v := range env {
		if strings.HasPrefix(v, "$") {
			v = os.Getenv(v[1:])
		}
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Stderr = nil // replaced below; a chatty server must not wedge us
	errBuf := &tailBuf{max: 4096}
	cmd.Stderr = errBuf
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start mcp server %q: %w", command, err)
	}
	t := &stdioTransport{cmd: cmd, stdin: stdin, lines: make(chan string, 64), cancel: cancel, errBuf: errBuf}
	go func() {
		defer close(t.lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line != "" {
				t.lines <- line
			}
		}
	}()
	return t, nil
}

func (t *stdioTransport) write(v any) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = t.stdin.Write(append(data, '\n'))
	return err
}

func (t *stdioTransport) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	t.next++
	id := t.next
	if err := t.write(&rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		return nil, err
	}
	deadline := time.After(120 * time.Second)
	for {
		select {
		case line, ok := <-t.lines:
			if !ok {
				if tail := t.errBuf.String(); tail != "" {
					return nil, fmt.Errorf("mcp server exited: %s", tail)
				}
				return nil, fmt.Errorf("mcp server exited (no output on stderr)")
			}
			var resp rpcResponse
			if err := json.Unmarshal([]byte(line), &resp); err != nil {
				continue // notification or log line
			}
			if resp.ID != id {
				continue // response for another (or stale) request
			}
			if resp.Error != nil {
				return nil, fmt.Errorf("mcp error %d: %s", resp.Error.Code, resp.Error.Message)
			}
			return resp.Result, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline:
			return nil, fmt.Errorf("mcp server did not answer %q within 120s", method)
		}
	}
}

func (t *stdioTransport) Notify(ctx context.Context, method string, params any) error {
	return t.write(&rpcRequest{JSONRPC: "2.0", Method: method, Params: params})
}

func (t *stdioTransport) Close() error {
	t.stdin.Close()
	err := t.cmd.Wait()
	t.cancel()
	return err
}

// ---- HTTP (streamable) transport ----

type httpTransport struct {
	url       string
	headers   map[string]string
	client    *http.Client
	mu        sync.Mutex
	sessionID string
	next      int64
}

func newHTTP(url string, headers map[string]string) *httpTransport {
	return &httpTransport{
		url:     url,
		headers: headers,
		client:  &http.Client{Timeout: 5 * time.Minute},
	}
}

func (t *httpTransport) post(ctx context.Context, body any, expectID int64) (json.RawMessage, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	t.mu.Lock()
	if t.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", t.sessionID)
	}
	for k, v := range t.headers {
		if strings.HasPrefix(v, "$") {
			v = os.Getenv(v[1:])
		}
		req.Header.Set(k, v)
	}
	t.mu.Unlock()

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp http post %s: %w", t.url, err)
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		t.mu.Lock()
		t.sessionID = sid
		t.mu.Unlock()
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("mcp http %s: HTTP %d: %s", t.url, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if resp.StatusCode == http.StatusAccepted { // notification
		return nil, nil
	}
	ct := resp.Header.Get("Content-Type")
	if strings.Contains(ct, "text/event-stream") {
		return t.readSSE(resp.Body, expectID)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	var rr rpcResponse
	if err := json.Unmarshal(raw, &rr); err != nil {
		return nil, fmt.Errorf("mcp http bad json: %w", err)
	}
	if rr.Error != nil {
		return nil, fmt.Errorf("mcp error %d: %s", rr.Error.Code, rr.Error.Message)
	}
	return rr.Result, nil
}

func (t *httpTransport) readSSE(r io.Reader, wantID int64) (json.RawMessage, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	var data string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			var rr rpcResponse
			if err := json.Unmarshal([]byte(data), &rr); err != nil {
				continue
			}
			if rr.ID != wantID && wantID != 0 {
				continue
			}
			if rr.Error != nil {
				return nil, fmt.Errorf("mcp error %d: %s", rr.Error.Code, rr.Error.Message)
			}
			return rr.Result, nil
		}
	}
	return nil, fmt.Errorf("mcp http: no response in SSE stream")
}

func (t *httpTransport) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	t.next++
	return t.post(ctx, &rpcRequest{JSONRPC: "2.0", ID: t.next, Method: method, Params: params}, t.next)
}

func (t *httpTransport) Notify(ctx context.Context, method string, params any) error {
	_, err := t.post(ctx, &rpcRequest{JSONRPC: "2.0", Method: method, Params: params}, 0)
	return err
}

func (t *httpTransport) Close() error { return nil }

// ---- Client: initialize + tools ----

// ToolDef is one advertised MCP tool.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Client is one connected MCP server.
type Client struct {
	tr    transport
	Name  string
	Info  string
	Tools []ToolDef
}

// Connect establishes the transport, performs the initialize handshake and
// lists tools.
func Connect(ctx context.Context, name, kind, command string, args []string, env map[string]string, url string, headers map[string]string) (*Client, error) {
	var tr transport
	var err error
	switch kind {
	case "", "stdio":
		tr, err = newStdio(ctx, command, args, env)
	case "http":
		tr = newHTTP(url, headers)
	default:
		return nil, fmt.Errorf("mcp server %q: unknown type %q", name, kind)
	}
	if err != nil {
		return nil, fmt.Errorf("mcp %s: %w", name, err)
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := tr.Request(cctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "axolcode", "version": "0.1.0"},
	})
	if err != nil {
		tr.Close()
		return nil, fmt.Errorf("mcp %s initialize: %w", name, err)
	}
	var info struct {
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	_ = json.Unmarshal(res, &info)
	_ = tr.Notify(cctx, "notifications/initialized", map[string]any{})

	c := &Client{tr: tr, Name: name, Info: fmt.Sprintf("%s %s", info.ServerInfo.Name, info.ServerInfo.Version)}
	if tres, err := tr.Request(cctx, "tools/list", map[string]any{}); err == nil {
		var payload struct {
			Tools []ToolDef `json:"tools"`
		}
		if json.Unmarshal(tres, &payload) == nil {
			c.Tools = payload.Tools
		}
	}
	return c, nil
}

// CallTool invokes one tool and flattens text content.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (string, bool, error) {
	res, err := c.tr.Request(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", false, err
	}
	var payload struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(res, &payload); err != nil {
		return string(res), false, nil
	}
	var sb strings.Builder
	for _, item := range payload.Content {
		if item.Type == "text" {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(item.Text)
		} else {
			fmt.Fprintf(&sb, "[%s content omitted]\n", item.Type)
		}
	}
	return sb.String(), payload.IsError, nil
}

func (c *Client) Close() error { return c.tr.Close() }
