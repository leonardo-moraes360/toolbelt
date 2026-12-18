package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/leonardo-moraes360/toolbelt/internal/registry"
	"github.com/leonardo-moraes360/toolbelt/internal/version"
)

// ProtocolVersion is the latest MCP revision this server implements.
const ProtocolVersion = "2026-07-28"

// LegacyProtocolVersion is the latest initialize-handshake MCP revision
// negotiated when a client uses the pre-2026-07-28 initialize lifecycle.
const LegacyProtocolVersion = "2025-11-25"

// SupportedProtocolVersions lists every MCP specification revision supported
// by this server, newest first.
var SupportedProtocolVersions = sdkmcp.SupportedProtocolVersions()

// EnvDefer enables deferred tool discovery in tools/list when set to a truthy
// value (1, true, on, yes, enabled).
const EnvDefer = "TB_MCP_DEFER"

// DefaultCoreTools is the compact bootstrap set exposed by tools/list when
// deferred tool discovery (--defer / TB_MCP_DEFER) is enabled. All registered
// tools remain callable via tools/call after discovery with tb_tools_search.
var DefaultCoreTools = []string{
	"tb_guard_check",
	"tb_mem_list",
	"tb_stack",
	"tb_tools_search",
	"tb_verify_run",
	"tb_version",
}

// ServerOptions configures optional MCP server behavior.
type ServerOptions struct {
	Defer     bool
	CoreTools []string
}

// DeferEnabledFromEnv reports whether TB_MCP_DEFER requests deferred mode.
func DeferEnabledFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvDefer))) {
	case "1", "true", "on", "yes", "enabled":
		return true
	default:
		return false
	}
}

type Server struct {
	reg       *registry.Registry
	input     io.Reader
	output    io.Writer
	mu        sync.Mutex
	deferMode bool
	coreTools map[string]bool
	// negotiated is the version agreed in initialize, server/discover, or
	// per-request 2026-07-28 metadata ("" before any request).
	negotiated string
}

// NegotiatedVersion returns the protocol version agreed for the session, or ""
// if no version has been negotiated yet.
func (s *Server) NegotiatedVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.negotiated
}

func (s *Server) setNegotiated(v string) {
	if v == "" {
		return
	}
	s.mu.Lock()
	s.negotiated = v
	s.mu.Unlock()
}

type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Result  any    `json:"result,omitempty"`
	Error   *Error `json:"error,omitempty"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

const (
	ErrCodeParse          = -32700
	ErrCodeInvalidRequest = -32600
	ErrCodeMethodNotFound = -32601
	ErrCodeInvalidParams  = -32602
	ErrCodeInternal       = -32603
)

func NewServer(reg *registry.Registry) *Server {
	return NewServerWithOptions(reg, ServerOptions{})
}

func NewServerWithOptions(reg *registry.Registry, opts ServerOptions) *Server {
	var core map[string]bool
	if opts.Defer {
		names := opts.CoreTools
		if len(names) == 0 {
			names = DefaultCoreTools
		}
		core = make(map[string]bool, len(names))
		for _, n := range names {
			core[n] = true
		}
	}
	return &Server{
		reg:       reg,
		deferMode: opts.Defer,
		coreTools: core,
	}
}

func (s *Server) SetIO(input io.Reader, output io.Writer) {
	s.input = input
	s.output = output
}

func (s *Server) Run(ctx context.Context, input io.Reader, output io.Writer) error {
	if input != nil {
		s.input = input
	}
	if output != nil {
		s.output = output
	}

	tracker := newInFlightTracker()
	sdkSrv := s.buildSDKServer()
	transport := &sdkmcp.IOTransport{
		Reader: newCompatReader(ctx, s.input, tracker),
		Writer: newCompatWriter(s.output, tracker),
	}
	return sdkSrv.Run(ctx, transport)
}

func (s *Server) buildSDKServer() *sdkmcp.Server {
	sdkSrv := sdkmcp.NewServer(
		&sdkmcp.Implementation{
			Name:    "toolbelt",
			Version: version.Version,
		},
		&sdkmcp.ServerOptions{
			Capabilities: &sdkmcp.ServerCapabilities{
				Tools: &sdkmcp.ToolCapabilities{},
			},
		},
	)

	for _, t := range s.reg.List() {
		sdkTool := &sdkmcp.Tool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: toolInputSchema(t.InputSchema),
			Annotations: toSDKAnnotations(t.Annotations),
		}
		sdkSrv.AddTool(sdkTool, s.toolHandler(t.Name))
	}

	sdkSrv.AddReceivingMiddleware(s.receivingMiddleware)
	return sdkSrv
}

func (s *Server) toolHandler(name string) sdkmcp.ToolHandler {
	return func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		var args map[string]any
		if req.Params != nil && len(req.Params.Arguments) > 0 && string(bytes.TrimSpace(req.Params.Arguments)) != "null" {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
		}

		res, err := s.reg.Call(ctx, name, args)
		if err != nil {
			return nil, err
		}
		return toSDKCallToolResult(res), nil
	}
}

func (s *Server) receivingMiddleware(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
	return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return nil, err
		}

		switch method {
		case "initialize":
			if initRes, ok := res.(*sdkmcp.InitializeResult); ok {
				s.setNegotiated(initRes.ProtocolVersion)
			}
		case "server/discover":
			if ss, ok := req.GetSession().(*sdkmcp.ServerSession); ok {
				if ip := ss.InitializeParams(); ip != nil {
					s.setNegotiated(ip.ProtocolVersion)
				}
			}
		case "tools/list":
			if s.deferMode {
				if listRes, ok := res.(*sdkmcp.ListToolsResult); ok {
					filtered := make([]*sdkmcp.Tool, 0, len(s.coreTools))
					for _, tool := range listRes.Tools {
						if s.coreTools[tool.Name] {
							filtered = append(filtered, tool)
						}
					}
					listRes.Tools = filtered
				}
			}
		}

		if s.NegotiatedVersion() == "" {
			if ss, ok := req.GetSession().(*sdkmcp.ServerSession); ok {
				if ip := ss.InitializeParams(); ip != nil {
					s.setNegotiated(ip.ProtocolVersion)
				}
			}
		}

		return res, nil
	}
}

func toolInputSchema(schema *registry.InputSchema) any {
	if schema != nil {
		return schema
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func toSDKAnnotations(a *registry.ToolAnnotations) *sdkmcp.ToolAnnotations {
	if a == nil {
		return nil
	}
	destructive := a.DestructiveHint
	openWorld := a.OpenWorldHint
	return &sdkmcp.ToolAnnotations{
		ReadOnlyHint:    a.ReadOnlyHint,
		DestructiveHint: &destructive,
		IdempotentHint:  a.IdempotentHint,
		OpenWorldHint:   &openWorld,
	}
}

func toSDKCallToolResult(r *registry.ToolResult) *sdkmcp.CallToolResult {
	if r == nil {
		return &sdkmcp.CallToolResult{}
	}
	content := make([]sdkmcp.Content, 0, len(r.Content))
	for _, block := range r.Content {
		content = append(content, &sdkmcp.TextContent{Text: block.Text})
	}
	return &sdkmcp.CallToolResult{
		Content: content,
		IsError: r.IsError,
	}
}

const (
	metaProtocolVersionKey    = "io.modelcontextprotocol/protocolVersion"
	metaClientCapabilitiesKey = "io.modelcontextprotocol/clientCapabilities"
)

// inFlightTracker tracks JSON-RPC call IDs that have been read from stdin and
// have not yet had a response written to stdout. On half-closed pipes
// (e.g. `echo ... | tb mcp`), go-sdk's jsonrpc2 layer cancels all in-flight
// handlers as soon as stdin reports io.EOF; holding EOF until pending calls
// write their responses preserves clean one-shot / piped stdin behavior.
type inFlightTracker struct {
	mu      sync.Mutex
	pending map[string]struct{}
	idleCh  chan struct{}
}

func newInFlightTracker() *inFlightTracker {
	ch := make(chan struct{})
	close(ch)
	return &inFlightTracker{
		pending: make(map[string]struct{}),
		idleCh:  ch,
	}
}

func canonicalID(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false
	}
	return string(trimmed), true
}

func (t *inFlightTracker) add(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.pending) == 0 {
		t.idleCh = make(chan struct{})
	}
	t.pending[id] = struct{}{}
}

func (t *inFlightTracker) done(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.pending[id]; !ok {
		return
	}
	delete(t.pending, id)
	if len(t.pending) == 0 {
		close(t.idleCh)
	}
}

func (t *inFlightTracker) waitIdle(ctx context.Context) {
	t.mu.Lock()
	ch := t.idleCh
	t.mu.Unlock()
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

type compatWriter struct {
	w       io.Writer
	tracker *inFlightTracker
	mu      sync.Mutex
	buf     []byte
}

func newCompatWriter(w io.Writer, tracker *inFlightTracker) io.WriteCloser {
	return &compatWriter{w: w, tracker: tracker}
}

func (cw *compatWriter) Close() error { return nil }

func (cw *compatWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	if n > 0 {
		cw.mu.Lock()
		cw.buf = append(cw.buf, p[:n]...)
		for {
			idx := bytes.IndexByte(cw.buf, '\n')
			if idx < 0 {
				break
			}
			line := cw.buf[:idx]
			cw.observeResponse(line)
			cw.buf = cw.buf[idx+1:]
		}
		cw.mu.Unlock()
	}
	return n, err
}

func (cw *compatWriter) observeResponse(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return
	}
	if trimmed[0] == '[' {
		var batch []struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(trimmed, &batch); err == nil {
			for _, item := range batch {
				if id, ok := canonicalID(item.ID); ok {
					cw.tracker.done(id)
				}
			}
		}
		return
	}
	var resp struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(trimmed, &resp); err == nil {
		if id, ok := canonicalID(resp.ID); ok {
			cw.tracker.done(id)
		}
	}
}

// compatReader wraps a newline-delimited JSON-RPC input stream so callers from
// toolbelt v1.0 that invoke tools/list or tools/call directly without an
// initialize handshake (or that send the legacy "initialized" notification
// name) stay compatible with go-sdk's strict session initialization check.
//
// Standard MCP clients that start with initialize, server/discover, or explicit
// 2026-07-28 _meta headers pass through unmodified.
type compatReader struct {
	ctx          context.Context
	br           *bufio.Reader
	tracker      *inFlightTracker
	pending      []byte
	sawHandshake bool
	eof          bool
}

func newCompatReader(ctx context.Context, r io.Reader, tracker *inFlightTracker) io.ReadCloser {
	return &compatReader{ctx: ctx, br: bufio.NewReader(r), tracker: tracker}
}

func (c *compatReader) Close() error { return nil }

func (c *compatReader) Read(p []byte) (int, error) {
	for len(c.pending) == 0 {
		if c.eof {
			c.tracker.waitIdle(c.ctx)
			return 0, io.EOF
		}
		line, err := c.br.ReadBytes('\n')
		if err != nil {
			if err == io.EOF {
				c.eof = true
				if len(line) == 0 {
					c.tracker.waitIdle(c.ctx)
					return 0, io.EOF
				}
			} else {
				return 0, err
			}
		}
		c.pending = c.transformLine(line)
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *compatReader) transformLine(line []byte) []byte {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return line
	}

	// Track JSON-RPC batch call IDs without modifying the batch payload.
	if trimmed[0] == '[' {
		var batch []struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(trimmed, &batch); err == nil {
			for _, item := range batch {
				if id, ok := canonicalID(item.ID); ok {
					c.tracker.add(id)
				}
			}
		}
		return line
	}

	if trimmed[0] != '{' {
		return line
	}

	var msg map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &msg); err != nil {
		return line
	}

	var method string
	if rawMethod, ok := msg["method"]; ok {
		_ = json.Unmarshal(rawMethod, &method)
	}

	// Track in-flight call IDs (and retire cancelled IDs so EOF wait never hangs).
	id, isCall := canonicalID(msg["id"])
	if isCall && method != "" {
		c.tracker.add(id)
	} else if method == "notifications/cancelled" {
		var cancelParams struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if rawParams, ok := msg["params"]; ok && json.Unmarshal(rawParams, &cancelParams) == nil {
			if cid, ok := canonicalID(cancelParams.RequestID); ok {
				c.tracker.done(cid)
			}
		}
	}

	switch method {
	case "initialize", "server/discover":
		c.sawHandshake = true
		return line
	case "initialized":
		msg["method"] = json.RawMessage(`"notifications/initialized"`)
		if out, err := json.Marshal(msg); err == nil {
			return append(out, '\n')
		}
		return line
	}

	if c.sawHandshake || !isCall || method == "" || method == "ping" {
		return line
	}

	params := map[string]json.RawMessage{}
	if rawParams, ok := msg["params"]; ok && len(bytes.TrimSpace(rawParams)) > 0 {
		if err := json.Unmarshal(rawParams, &params); err != nil {
			return line
		}
		if params == nil {
			params = map[string]json.RawMessage{}
		}
	}

	meta := map[string]json.RawMessage{}
	if rawMeta, ok := params["_meta"]; ok && len(bytes.TrimSpace(rawMeta)) > 0 {
		if err := json.Unmarshal(rawMeta, &meta); err == nil && meta != nil {
			if _, hasProto := meta[metaProtocolVersionKey]; hasProto {
				c.sawHandshake = true
				return line
			}
		} else {
			meta = map[string]json.RawMessage{}
		}
	}

	verJSON, _ := json.Marshal(ProtocolVersion)
	meta[metaProtocolVersionKey] = verJSON
	if _, hasCaps := meta[metaClientCapabilitiesKey]; !hasCaps {
		meta[metaClientCapabilitiesKey] = json.RawMessage(`{}`)
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return line
	}
	params["_meta"] = metaBytes
	paramsBytes, err := json.Marshal(params)
	if err != nil {
		return line
	}
	msg["params"] = paramsBytes
	out, err := json.Marshal(msg)
	if err != nil {
		return line
	}
	return append(out, '\n')
}
