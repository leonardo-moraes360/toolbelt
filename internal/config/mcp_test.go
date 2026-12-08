package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegisterMCP_CreatesAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()

	res, err := RegisterMCP(dir)
	if err != nil {
		t.Fatalf("RegisterMCP create: %v", err)
	}
	if res.Status != MCPStatusCreated || res.Server != MCPServerName {
		t.Fatalf("got status=%q server=%q, want %q/%q", res.Status, res.Server, MCPStatusCreated, MCPServerName)
	}

	raw := assertDefaultToolbeltMCP(t, filepath.Join(dir, MCPConfigFile))

	// Second run is idempotent and keeps the file unchanged.
	res2, err := RegisterMCP(dir)
	if err != nil {
		t.Fatalf("RegisterMCP repeat: %v", err)
	}
	if res2.Status != MCPStatusKept {
		t.Fatalf("repeat status = %q, want %q", res2.Status, MCPStatusKept)
	}
	raw2, err := os.ReadFile(filepath.Join(dir, MCPConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw2, raw) {
		t.Fatalf("repeat run changed .mcp.json:\nbefore:\n%s\nafter:\n%s", raw, raw2)
	}
}

func assertDefaultToolbeltMCP(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "TB_GRAPH") {
		t.Fatalf("created .mcp.json must not force TB_GRAPH=on:\n%s", raw)
	}
	var doc struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, raw)
	}
	tb, ok := doc.MCPServers["toolbelt"]
	if !ok {
		t.Fatalf("missing toolbelt entry:\n%s", raw)
	}
	if tb.Command != "tb" || len(tb.Args) != 1 || tb.Args[0] != "mcp" || len(tb.Env) != 0 {
		t.Fatalf("unexpected toolbelt entry: %+v", tb)
	}
	return raw
}

func TestRegisterMCP_PreservesExistingKeysAndOtherServers(t *testing.T) {
	dir := t.TempDir()
	initial := `{
  "extraKey": {"nested": [1, 2, 3]},
  "mcpServers": {
    "other": {
      "command": "npx",
      "args": ["-y", "some-mcp"],
      "env": {"FOO": "bar"}
    }
  }
}
`
	p := filepath.Join(dir, MCPConfigFile)
	if err := os.WriteFile(p, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := RegisterMCP(dir)
	if err != nil {
		t.Fatalf("RegisterMCP update: %v", err)
	}
	if res.Status != MCPStatusUpdated {
		t.Fatalf("status = %q, want %q", res.Status, MCPStatusUpdated)
	}

	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, raw)
	}
	if _, ok := doc["extraKey"]; !ok {
		t.Fatalf("extraKey lost:\n%s", raw)
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	if _, ok := servers["other"]; !ok {
		t.Fatalf("other server lost:\n%s", raw)
	}
	if _, ok := servers["toolbelt"]; !ok {
		t.Fatalf("toolbelt server not added:\n%s", raw)
	}
	if strings.Contains(string(raw), "TB_GRAPH") {
		t.Fatalf("updated .mcp.json must not force TB_GRAPH=on:\n%s", raw)
	}
	// File permission preserved.
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %o, want 0600", st.Mode().Perm())
	}
}

func TestRegisterMCP_KeepsCustomToolbeltEntry(t *testing.T) {
	dir := t.TempDir()
	initial := `{
  "mcpServers": {
    "toolbelt": {
      "command": "/custom/tb",
      "args": ["mcp", "--bus-as", "ch/worker"],
      "env": {
        "TB_GRAPH": "on"
      }
    }
  }
}
`
	p := filepath.Join(dir, MCPConfigFile)
	if err := os.WriteFile(p, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := RegisterMCP(dir)
	if err != nil {
		t.Fatalf("RegisterMCP: %v", err)
	}
	if res.Status != MCPStatusKept {
		t.Fatalf("status = %q, want %q", res.Status, MCPStatusKept)
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != initial {
		t.Fatalf("custom toolbelt entry was modified:\n%s", after)
	}
}

func TestRegisterMCP_ErrorsOnInvalidOrSymlink(t *testing.T) {
	t.Run("invalid json", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, MCPConfigFile), []byte("{bad"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := RegisterMCP(dir); err == nil {
			t.Fatal("expected error for invalid JSON")
		}
	})

	t.Run("non-object mcpServers", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, MCPConfigFile), []byte(`{"mcpServers": []}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := RegisterMCP(dir); err == nil {
			t.Fatal("expected error for non-object mcpServers")
		}
	})

	t.Run("symlink refused", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.json")
		if err := os.WriteFile(target, []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, MCPConfigFile)); err != nil {
			t.Skip("symlink unavailable")
		}
		if _, err := RegisterMCP(dir); err == nil {
			t.Fatal("expected error for symlinked .mcp.json")
		}
	})
}
