package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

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
		// Supported legacy revisions: the server MUST answer with the same version.
		{"latest legacy", `{"protocolVersion":"2025-11-25"}`, "2025-11-25"},
		{"2025-06-18", `{"protocolVersion":"2025-06-18"}`, "2025-06-18"},
		{"2025-03-26", `{"protocolVersion":"2025-03-26"}`, "2025-03-26"},
		{"oldest", `{"protocolVersion":"2024-11-05"}`, "2024-11-05"},
		// Unsupported or post-handshake revisions: initialize caps at LegacyProtocolVersion.
		{"stateless revision via initialize", `{"protocolVersion":"2026-07-28"}`, LegacyProtocolVersion},
		{"garbage", `{"protocolVersion":"1.0.0"}`, LegacyProtocolVersion},
		{"missing", `{}`, LegacyProtocolVersion},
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

	t.Run("wrong type rejected", func(t *testing.T) {
		srv := NewServer(registry.New())
		in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":42}}` + "\n"
		out := &bytes.Buffer{}
		_ = srv.Run(context.Background(), strings.NewReader(in), out)
		var resp Response
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v (%s)", err, out.String())
		}
		if resp.Error == nil {
			t.Fatalf("expected JSON-RPC error for non-string protocolVersion, got %s", out.String())
		}
	})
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

	// Responses may arrive concurrently out of order; correlate by JSON-RPC id.
	byID := make(map[int]string, 3)
	for _, line := range lines {
		var hdr struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &hdr); err != nil {
			t.Fatalf("unmarshal id: %v (%s)", err, line)
		}
		byID[hdr.ID] = line
	}

	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID[1]), &listResp); err != nil {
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
	if !strings.Contains(byID[2], "tb_graph_impact") || !strings.Contains(byID[2], "input_schema") {
		t.Fatalf("tb_tools_search did not discover tb_graph_impact: %s", byID[2])
	}

	// Third response: non-core tool tb_drift is still callable (not tool_not_found!).
	if strings.Contains(byID[3], "tool_not_found") || strings.Contains(byID[3], "unknown tool") {
		t.Fatalf("non-core tool was blocked under defer mode: %s", byID[3])
	}
}

func TestStatelessDiscover20260728(t *testing.T) {
	srv := NewServer(registry.Default())
	in := `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}` + "\n"
	out := &bytes.Buffer{}
	if err := srv.Run(context.Background(), strings.NewReader(in), out); err != nil {
		t.Fatalf("srv.Run: %v", err)
	}
	var resp struct {
		Result struct {
			SupportedVersions []string `json:"supportedVersions"`
			Capabilities      struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
		} `json:"result"`
		Error *Error `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, out.String())
	}
	if resp.Error != nil {
		t.Fatalf("server/discover error: %+v", resp.Error)
	}
	if len(resp.Result.SupportedVersions) == 0 || resp.Result.SupportedVersions[0] != "2026-07-28" {
		t.Fatalf("supportedVersions = %v, want 2026-07-28 first", resp.Result.SupportedVersions)
	}
	if resp.Result.Capabilities.Tools == nil {
		t.Fatalf("expected tools capability in discover result: %s", out.String())
	}
	if srv.NegotiatedVersion() != "2026-07-28" {
		t.Fatalf("NegotiatedVersion = %q, want 2026-07-28", srv.NegotiatedVersion())
	}
}

func TestConcurrentCallsAndCancellation(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})

	reg := registry.New()
	reg.Register(&registry.Tool{
		Name: "tb_slow",
		Handler: func(ctx context.Context, args map[string]any) (any, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		},
	})
	reg.Register(&registry.Tool{
		Name: "tb_fast",
		Handler: func(ctx context.Context, args map[string]any) (any, error) {
			return "fast-ok", nil
		},
	})

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	srv := NewServer(reg)
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx, inR, outW)
		_ = outW.Close()
	}()

	dec := json.NewDecoder(outR)

	// Start slow tool call (id 1).
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tb_slow","arguments":{}}}`+"\n")
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("tb_slow did not start")
	}

	// While tb_slow is blocked, tb_fast (id 2) must complete concurrently.
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tb_fast","arguments":{}}}`+"\n")
	var fastResp struct {
		ID     int `json:"id"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := dec.Decode(&fastResp); err != nil {
		t.Fatalf("reading fast response: %v", err)
	}
	if fastResp.ID != 2 || len(fastResp.Result.Content) == 0 || fastResp.Result.Content[0].Text != "fast-ok" {
		t.Fatalf("unexpected fast response: %+v", fastResp)
	}

	// Cancel tb_slow via the MCP cancellation notification and verify handler ctx cancels.
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","method":"`+methodNotifyCancel+`","params":{"requestId":1,"reason":"test cancel"}}`+"\n")
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("tb_slow context was not canceled by cancellation notification")
	}

	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("srv.Run returned error: %v", err)
	}
}

func TestOfficialSDKClientInterop(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	srv := NewServerWithOptions(registry.Default(), ServerOptions{Defer: true})
	srvDone := make(chan error, 1)
	go func() {
		srvDone <- srv.Run(ctx, c2sR, s2cW)
		_ = s2cW.Close()
	}()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &sdkmcp.IOTransport{Reader: s2cR, Writer: c2sW}, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}

	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(listed.Tools) != len(DefaultCoreTools) {
		t.Fatalf("deferred ListTools count = %d, want %d", len(listed.Tools), len(DefaultCoreTools))
	}

	// Call a core tool and a deferred non-core tool via official SDK client.
	res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "tb_version"})
	if err != nil || res.IsError || len(res.Content) == 0 {
		t.Fatalf("CallTool(tb_version) = (%+v, %v)", res, err)
	}
	searchRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "tb_tools_search",
		Arguments: map[string]any{"query": "graph impact", "limit": 2},
	})
	if err != nil || searchRes.IsError {
		t.Fatalf("CallTool(tb_tools_search) = (%+v, %v)", searchRes, err)
	}

	_ = session.Close()
	if err := <-srvDone; err != nil {
		t.Fatalf("srv.Run: %v", err)
	}
}

func TestUnknownToolReturnsInvalidParams(t *testing.T) {
	srv := NewServer(registry.New())
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tb_does_not_exist","arguments":{}}}` + "\n"
	out := &bytes.Buffer{}
	if err := srv.Run(context.Background(), strings.NewReader(in), out); err != nil {
		t.Fatalf("srv.Run: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, out.String())
	}
	if resp.Error == nil || resp.Error.Code != ErrCodeInvalidParams {
		t.Fatalf("got error %+v, want code %d (%s)", resp.Error, ErrCodeInvalidParams, out.String())
	}
}

func TestLegacyInitializedAliasAndHandshakeFlow(t *testing.T) {
	reg := registry.New()
	reg.Register(&registry.Tool{
		Name:    "tb_ping",
		Handler: func(ctx context.Context, args map[string]any) (any, error) { return "pong", nil },
	})
	srv := NewServer(reg)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"legacy","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tb_ping","arguments":{}}}`,
	}, "\n") + "\n"
	out := &bytes.Buffer{}
	if err := srv.Run(context.Background(), strings.NewReader(in), out); err != nil {
		t.Fatalf("srv.Run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(out.String(), `"pong"`) {
		t.Fatalf("expected pong in response:\n%s", out.String())
	}
}

func TestBatching20250326(t *testing.T) {
	reg := registry.New()
	reg.Register(&registry.Tool{
		Name:    "tb_echo",
		Handler: func(ctx context.Context, args map[string]any) (any, error) { return args["v"], nil },
	})
	srv := NewServer(reg)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"batch","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`[{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tb_echo","arguments":{"v":"a"}}},{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"tb_echo","arguments":{"v":"b"}}}]`,
	}, "\n") + "\n"
	out := &bytes.Buffer{}
	if err := srv.Run(context.Background(), strings.NewReader(in), out); err != nil {
		t.Fatalf("srv.Run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 output lines (init + batch array), got %d:\n%s", len(lines), out.String())
	}
	var batchResp []Response
	if err := json.Unmarshal([]byte(lines[1]), &batchResp); err != nil {
		t.Fatalf("batch response is not a JSON array: %v (%s)", err, lines[1])
	}
	if len(batchResp) != 2 {
		t.Fatalf("batch response length = %d, want 2: %s", len(batchResp), lines[1])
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
