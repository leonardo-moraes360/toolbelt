package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/mcp"
	"github.com/leonardo-moraes360/toolbelt/internal/registry"
)

func TestToolsSearchCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)
	dir := t.TempDir()

	// JSON output with envelope and tier filter.
	out, code := runTBJSON(t, bin, dir, nil, "--json", "tools", "search", "graph", "--tier", "stable", "--limit", "3")
	if code != 0 {
		t.Fatalf("tb tools search exit %d:\n%s", code, out)
	}
	var doc struct {
		V string `json:"v"`
		registry.ToolSearchResult
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if doc.V != envelope.ToolsSearch {
		t.Errorf("v = %q, want %q", doc.V, envelope.ToolsSearch)
	}
	if doc.Tier != registry.TierStable || len(doc.Matches) == 0 || len(doc.Matches) > 3 {
		t.Errorf("unexpected result: %+v", doc.ToolSearchResult)
	}
	for _, m := range doc.Matches {
		if m.Tier != registry.TierStable {
			t.Errorf("expected stable match, got %s (%s)", m.Name, m.Tier)
		}
		if m.InputSchema == nil {
			t.Errorf("match %s missing input_schema", m.Name)
		}
	}

	// Text output.
	textOut, code := runTBJSON(t, bin, dir, nil, "tools", "search", "verify", "--limit", "2")
	if code != 0 {
		t.Fatalf("text search exit %d:\n%s", code, textOut)
	}
	if !strings.Contains(string(textOut), "tb_verify_run") {
		t.Errorf("expected tb_verify_run in text output:\n%s", textOut)
	}
}

func TestToolsSearchCLIUsageErrors(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)
	dir := t.TempDir()

	for _, args := range [][]string{
		{"--json", "tools", "search", "graph", "--tier", "bogus"},
		{"--json", "tools", "search", "graph", "--limit", "-1"},
		{"--json", "tools", "search", "   "},
	} {
		errOut, errCode := runTBJSON(t, bin, dir, nil, args...)
		if errCode != exitUsage {
			t.Errorf("tb %v exit %d, want %d\n%s", args, errCode, exitUsage, errOut)
		}
		var body envelope.ErrorBody
		if err := json.Unmarshal(errOut, &body); err != nil {
			t.Errorf("tb %v invalid error JSON: %v\n%s", args, err, errOut)
			continue
		}
		if body.V != envelope.Error || body.Reason != "usage" || body.ExitCode != exitUsage {
			t.Errorf("tb %v error body = %+v", args, body)
		}
	}
}

func runMCPToolsListCount(t *testing.T, bin string, env []string, extraArgs ...string) []string {
	t.Helper()
	args := append([]string{"mcp"}, extraArgs...)
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}` + "\n")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("tb %v failed: %v\n%s", args, err, out.String())
	}
	var resp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal tools/list: %v\n%s", err, out.String())
	}
	names := make([]string, len(resp.Result.Tools))
	for i, tool := range resp.Result.Tools {
		names[i] = tool.Name
	}
	return names
}

func TestMCPDeferFlagAndEnv(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)

	full := runMCPToolsListCount(t, bin, []string{"TB_MCP_DEFER="})
	if len(full) <= len(mcp.DefaultCoreTools) {
		t.Fatalf("default tools/list too small: %d", len(full))
	}

	viaFlag := runMCPToolsListCount(t, bin, []string{"TB_MCP_DEFER="}, "--defer")
	if len(viaFlag) != len(mcp.DefaultCoreTools) {
		t.Fatalf("--defer returned %d tools, want %d: %v", len(viaFlag), len(mcp.DefaultCoreTools), viaFlag)
	}

	viaEnv := runMCPToolsListCount(t, bin, []string{"TB_MCP_DEFER=1"})
	if len(viaEnv) != len(mcp.DefaultCoreTools) {
		t.Fatalf("TB_MCP_DEFER=1 returned %d tools, want %d: %v", len(viaEnv), len(mcp.DefaultCoreTools), viaEnv)
	}

	override := runMCPToolsListCount(t, bin, []string{"TB_MCP_DEFER=1"}, "--defer=false")
	if len(override) != len(full) {
		t.Fatalf("--defer=false should override TB_MCP_DEFER=1: got %d, want %d", len(override), len(full))
	}
}
