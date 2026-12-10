package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/leonardo-moraes360/toolbelt/internal/registry"
	"github.com/leonardo-moraes360/toolbelt/internal/version"
)

// ProtocolVersion is the latest MCP revision this server implements. It is
// what initialize answers when the client asks for a version not listed in
// SupportedProtocolVersions.
const ProtocolVersion = "2025-11-25"

// SupportedProtocolVersions are the initialize-based revisions whose
// requirements this stdio, tools-only server meets, newest first.
//
// 2025-03-26 is left out on purpose: it requires JSON-RPC batching, which this
// server does not implement (2025-06-18 removed batching again). 2026-07-28
// drops initialize for server/discover and per-request _meta, a different
// lifecycle that is not implemented yet.
var SupportedProtocolVersions = []string{"2025-11-25", "2025-06-18", "2024-11-05"}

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
	// negotiated is the version agreed in initialize ("" before it).
	negotiated string
}

// negotiateVersion applies the spec's rule: if the server supports the
// requested version it MUST answer with the same one; otherwise it answers
// with the latest version it supports, and the client decides whether to
// disconnect.
func negotiateVersion(requested string) string {
	for _, v := range SupportedProtocolVersions {
		if v == requested {
			return v
		}
	}
	return ProtocolVersion
}

// NegotiatedVersion returns the protocol version agreed in initialize, or ""
// if initialize has not run yet.
func (s *Server) NegotiatedVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.negotiated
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

	scanner := bufio.NewScanner(s.input)
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = s.sendError(nil, ErrCodeParse, "failed to parse JSON", err.Error())
			continue
		}

		if req.JSONRPC != "2.0" {
			_ = s.sendError(req.ID, ErrCodeInvalidRequest, "invalid JSON-RPC version", nil)
			continue
		}

		if err := s.dispatch(ctx, &req); err != nil {
			slog.Error("failed to process MCP request", "method", req.Method, "error", err)
		}
	}

	return scanner.Err()
}

func (s *Server) dispatch(ctx context.Context, req *Request) error {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "initialized", "notifications/initialized":
		return nil
	case "ping":
		return s.handlePing(req)
	case "tools/list":
		return s.handleToolsList(req)
	case "tools/call":
		return s.handleToolsCall(ctx, req)
	default:
		_ = s.sendError(req.ID, ErrCodeMethodNotFound, fmt.Sprintf("method not found: %s", req.Method), nil)
		return nil
	}
}

func (s *Server) handleInitialize(req *Request) error {
	// Lenient on purpose: a missing or malformed protocolVersion gets the
	// latest supported version, and the client decides whether to disconnect.
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	agreed := negotiateVersion(params.ProtocolVersion)
	s.mu.Lock()
	s.negotiated = agreed
	s.mu.Unlock()

	result := map[string]any{
		"protocolVersion": agreed,
		"serverInfo": map[string]any{
			"name":    "toolbelt",
			"version": version.Version,
		},
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
	}
	return s.sendResult(req.ID, result)
}

func (s *Server) handlePing(req *Request) error {
	return s.sendResult(req.ID, map[string]any{})
}

func (s *Server) handleToolsList(req *Request) error {
	tools := s.reg.List()
	list := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		if s.deferMode && !s.coreTools[t.Name] {
			continue
		}
		item := map[string]any{
			"name":        t.Name,
			"description": t.Description,
		}
		if t.InputSchema != nil {
			item["inputSchema"] = t.InputSchema
		} else {
			item["inputSchema"] = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		if t.Annotations != nil {
			item["annotations"] = t.Annotations
		}
		list = append(list, item)
	}
	return s.sendResult(req.ID, map[string]any{"tools": list})
}

func (s *Server) handleToolsCall(ctx context.Context, req *Request) error {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		_ = s.sendError(req.ID, ErrCodeInvalidParams, "invalid params", err.Error())
		return nil
	}

	result, err := s.reg.Call(ctx, params.Name, params.Arguments)
	if err != nil {
		_ = s.sendError(req.ID, ErrCodeInternal, "internal error", err.Error())
		return nil
	}

	return s.sendResult(req.ID, result)
}

func (s *Server) sendResult(id, result any) error {
	return s.send(&Response{JSONRPC: "2.0", ID: id, Result: result})
}

func (s *Server) sendError(id any, code int, message string, data any) error {
	return s.send(&Response{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &Error{Code: code, Message: message, Data: data},
	})
}

func (s *Server) send(v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(s.output, "%s\n", data)
	return err
}
