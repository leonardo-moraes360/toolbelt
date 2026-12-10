package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/registry"
)

func TestInitialize(t *testing.T) {
	reg := registry.New()
	reg.Register(&registry.Tool{
		Name:    "tb_echo",
		Handler: func(ctx context.Context, args map[string]any) (any, error) { return nil, nil },
	})
	srv := NewServer(reg)

	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"
	out := &bytes.Buffer{}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	_ = srv.Run(ctx, strings.NewReader(in), out)

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		t.Fatalf("erro: %+v", resp.Error)
	}
}

func TestToolsCall(t *testing.T) {
	reg := registry.New()
	reg.Register(&registry.Tool{
		Name: "tb_echo",
		Handler: func(ctx context.Context, args map[string]any) (any, error) {
			return args["message"], nil
		},
	})
	srv := NewServer(reg)

	in := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tb_echo","arguments":{"message":"ok"}}}` + "\n"
	out := &bytes.Buffer{}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	_ = srv.Run(ctx, strings.NewReader(in), out)

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		t.Fatalf("erro: %+v", resp.Error)
	}
}

func TestDefaultToolsListHasParity(t *testing.T) {
	srv := NewServer(registry.Default())
	in := `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}` + "\n"
	out := &bytes.Buffer{}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	_ = srv.Run(ctx, strings.NewReader(in), out)

	raw := out.String()
	for _, name := range []string{
		"tb_mem_list", "tb_mem_show", "tb_mem_edit", "tb_mem_retire", "tb_mem_search",
		"tb_verify_run", "tb_review", "tb_drift", "tb_guard_check", "tb_stack",
		"tb_graph_impact",
	} {
		if !strings.Contains(raw, name) {
			t.Errorf("tools/list sem %s: %s", name, raw)
		}
	}
}

func TestToolsListSchemaTypes(t *testing.T) {
	srv := NewServer(registry.Default())
	in := `{"jsonrpc":"2.0","id":4,"method":"tools/list","params":{}}` + "\n"
	out := &bytes.Buffer{}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	_ = srv.Run(ctx, strings.NewReader(in), out)

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		t.Fatalf("erro: %+v", resp.Error)
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("result tipo %T", resp.Result)
	}
	tools, ok := result["tools"].([]any)
	if !ok {
		t.Fatalf("tools tipo %T", result["tools"])
	}
	byName := map[string]map[string]any{}
	for _, raw := range tools {
		tool, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name, _ := tool["name"].(string)
		byName[name] = tool
	}
	impact, ok := byName["tb_graph_impact"]
	if !ok {
		t.Fatal("tools/list sem tb_graph_impact")
	}
	want := map[string]map[string]string{
		"tb_graph_impact":  {"depth": "integer"},
		"tb_graph_callers": {"depth": "integer"},
		"tb_graph_search":  {"limit": "integer"},
		"tb_graph_deps":    {"transitive": "boolean"},
		"tb_graph_explain": {"limit": "integer"},
		"tb_graph_path":    {"max_depth": "integer"},
		"tb_guard_check":   {"warn_only": "boolean"},
		"tb_review":        {"reviewers": "integer", "standards": "array"},
	}
	for toolName, props := range want {
		tool := byName[toolName]
		if tool == nil {
			t.Errorf("missing %s", toolName)
			continue
		}
		schema, _ := tool["inputSchema"].(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		for prop, typ := range props {
			p, _ := properties[prop].(map[string]any)
			if p["type"] != typ {
				t.Errorf("%s.%s type=%v want %s", toolName, prop, p["type"], typ)
			}
		}
	}
	_ = impact
}

func TestToolsListEmitsAnnotationsInOrder(t *testing.T) {
	srv := NewServer(registry.Default())
	in := `{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{}}` + "\n"
	out := &bytes.Buffer{}
	_ = srv.Run(context.Background(), strings.NewReader(in), out)

	var resp struct {
		Result struct {
			Tools []struct {
				Name        string                     `json:"name"`
				Annotations map[string]json.RawMessage `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	prev := ""
	for _, tool := range resp.Result.Tools {
		if tool.Name < prev {
			t.Errorf("tools/list out of order: %s after %s", tool.Name, prev)
		}
		prev = tool.Name
		// All four hints must be explicit: the spec defaults are pessimistic.
		for _, k := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"} {
			if _, ok := tool.Annotations[k]; !ok {
				t.Errorf("%s: annotations missing %s", tool.Name, k)
			}
		}
	}
	if len(resp.Result.Tools) == 0 {
		t.Fatal("tools/list returned no tools")
	}
}

func initializeWith(t *testing.T, params string) (string, *Server) {
	t.Helper()
	srv := NewServer(registry.New())
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` + params + `}` + "\n"
	out := &bytes.Buffer{}
	_ = srv.Run(context.Background(), strings.NewReader(in), out)

	var resp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
		Error *Error `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("%s: %v (%s)", params, err, out.String())
	}
	if resp.Error != nil {
		t.Fatalf("%s: initialize error %+v", params, resp.Error)
	}
	return resp.Result.ProtocolVersion, srv
}

func TestInitializeNegotiatesProtocolVersion(t *testing.T) {
	cases := []struct {
		name, params, want string
	}{
		// Supported: the server MUST answer with the same version.
		{"latest", `{"protocolVersion":"2025-11-25"}`, "2025-11-25"},
		{"2025-06-18", `{"protocolVersion":"2025-06-18"}`, "2025-06-18"},
		{"oldest", `{"protocolVersion":"2024-11-05"}`, "2024-11-05"},
		// Unsupported: answer with the latest supported version.
		{"batching revision", `{"protocolVersion":"2025-03-26"}`, ProtocolVersion},
		{"stateless revision", `{"protocolVersion":"2026-07-28"}`, ProtocolVersion},
		{"garbage", `{"protocolVersion":"1.0.0"}`, ProtocolVersion},
		{"missing", `{}`, ProtocolVersion},
		{"wrong type", `{"protocolVersion":42}`, ProtocolVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, srv := initializeWith(t, tc.params)
			if got != tc.want {
				t.Fatalf("protocolVersion = %q, want %q", got, tc.want)
			}
			if srv.NegotiatedVersion() != tc.want {
				t.Fatalf("NegotiatedVersion = %q, want %q", srv.NegotiatedVersion(), tc.want)
			}
		})
	}
}

func TestSupportedProtocolVersionsNewestFirst(t *testing.T) {
	if SupportedProtocolVersions[0] != ProtocolVersion {
		t.Fatalf("ProtocolVersion %q must be the first supported version, got %v", ProtocolVersion, SupportedProtocolVersions)
	}
	for i := 1; i < len(SupportedProtocolVersions); i++ {
		if SupportedProtocolVersions[i] >= SupportedProtocolVersions[i-1] {
			t.Fatalf("SupportedProtocolVersions not newest first: %v", SupportedProtocolVersions)
		}
	}
}

func TestToolsListDeferModeAndCallAfterDiscovery(t *testing.T) {
	srv := NewServerWithOptions(registry.Default(), ServerOptions{Defer: true})
	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tb_tools_search","arguments":{"query":"graph impact","limit":3}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"tb_drift","arguments":{"ticket":"nonexistent-rd.md"}}}`,
	}, "\n") + "\n"
	out := &bytes.Buffer{}
	if err := srv.Run(context.Background(), strings.NewReader(reqs), out); err != nil {
		t.Fatalf("srv.Run: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Result.Tools) != len(DefaultCoreTools) {
		t.Fatalf("deferred tools/list count = %d, want %d (%+v)", len(listResp.Result.Tools), len(DefaultCoreTools), listResp.Result.Tools)
	}
	for i, want := range DefaultCoreTools {
		if listResp.Result.Tools[i].Name != want {
			t.Errorf("deferred tools[%d] = %q, want %q", i, listResp.Result.Tools[i].Name, want)
		}
	}

	// Second response: tb_tools_search finds non-core tool tb_graph_impact with schema.
	if !strings.Contains(lines[1], "tb_graph_impact") || !strings.Contains(lines[1], "input_schema") {
		t.Fatalf("tb_tools_search did not discover tb_graph_impact: %s", lines[1])
	}

	// Third response: non-core tool tb_drift is still callable (not tool_not_found!).
	if strings.Contains(lines[2], "tool_not_found") {
		t.Fatalf("non-core tool was blocked under defer mode: %s", lines[2])
	}
}

func TestDeferEnabledFromEnv(t *testing.T) {
	for val, want := range map[string]bool{
		"":        false,
		"0":       false,
		"false":   false,
		"off":     false,
		"1":       true,
		"true":    true,
		"ON":      true,
		"yes":     true,
		"enabled": true,
	} {
		t.Setenv(EnvDefer, val)
		if got := DeferEnabledFromEnv(); got != want {
			t.Errorf("TB_MCP_DEFER=%q -> %v, want %v", val, got, want)
		}
	}
}
