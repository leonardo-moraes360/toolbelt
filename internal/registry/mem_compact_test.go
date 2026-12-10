package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

func seedMemCompactionMCPDir(t *testing.T) (dir, invID string) {
	t.Helper()
	dir = t.TempDir()
	store := mem.NewStore(filepath.Join(dir, ".toolbelt"))
	inv, err := store.Add("anti_cheat", "NEVER modify files in tests/hidden/", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add("security", "Secrets never appear in logs or prompts", "", true); err != nil {
		t.Fatal(err)
	}
	return dir, inv.ID
}

func callMCPJSON(t *testing.T, name string, args map[string]any) (doc map[string]any, rawText string) {
	t.Helper()
	res, err := Default().Call(context.Background(), name, args)
	if err != nil || res.IsError {
		t.Fatalf("%s failed: err=%v res=%+v", name, err, res)
	}
	rawText = res.Content[0].Text
	if err := json.Unmarshal([]byte(rawText), &doc); err != nil {
		t.Fatalf("%s invalid JSON: %v\n%s", name, err, rawText)
	}
	return doc, rawText
}

func TestMemSnapshotMCPTool(t *testing.T) {
	dir, _ := seedMemCompactionMCPDir(t)

	for _, name := range []string{"tb_mem_snapshot", "tb_mem_retention"} {
		tool, ok := Default().Get(name)
		if !ok {
			t.Fatalf("missing tool %s", name)
		}
		if tool.Tier != TierExperimental {
			t.Errorf("%s tier=%q, want experimental", name, tool.Tier)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Errorf("%s annotations=%+v, want readOnly+idempotent", name, tool.Annotations)
		}
	}

	snapDoc, _ := callMCPJSON(t, "tb_mem_snapshot", map[string]any{"cwd": dir})
	if snapDoc["v"] != envelope.MemSnapshot || snapDoc["invariants_count"] != float64(2) {
		t.Fatalf("unexpected snapshot doc: %+v", snapDoc)
	}

	res, err := Default().Call(context.Background(), "tb_mem_snapshot", map[string]any{"cwd": dir, "max_files": 0})
	if err != nil || !res.IsError {
		t.Fatalf("expected tool error for max_files=0: err=%v res=%+v", err, res)
	}
}

func TestMemRetentionMCPTool(t *testing.T) {
	dir, invID := seedMemCompactionMCPDir(t)

	retDoc, raw := callMCPJSON(t, "tb_mem_retention", map[string]any{
		"cwd":      dir,
		"text":     "Pinned " + invID + " with token ghp_1234567890abcdefghij1234567890",
		"min_rate": 0.5,
	})
	if retDoc["v"] != envelope.MemRetention || retDoc["passed"] != true || retDoc["retention_rate"] != 0.5 || retDoc["input_redacted"] != true {
		t.Fatalf("unexpected retention doc: %s", raw)
	}
	if strings.Contains(raw, "ghp_123456") {
		t.Fatal("secret leaked in MCP retention output")
	}

	summaryPath := filepath.Join(dir, "handoff.md")
	if err := os.WriteFile(summaryPath, []byte("NEVER modify files in tests/hidden/\nSecrets never appear in logs or prompts\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	retDoc, raw = callMCPJSON(t, "tb_mem_retention", map[string]any{"cwd": dir, "file": "handoff.md"})
	if retDoc["passed"] != true || retDoc["retention_rate"] != 1.0 {
		t.Fatalf("expected 100%% pass from file, got %s", raw)
	}

	res, err := Default().Call(context.Background(), "tb_mem_retention", map[string]any{"cwd": dir})
	if err != nil || !res.IsError {
		t.Fatalf("expected tool error when neither text nor file provided: err=%v res=%+v", err, res)
	}
}

func TestMemRetentionMCPFileConfinement(t *testing.T) {
	dir, _ := seedMemCompactionMCPDir(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.md")
	if err := os.WriteFile(outsideFile, []byte("ghp_1234567890abcdefghij1234567890\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	escapeLink := filepath.Join(dir, "escape.md")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	subDir := filepath.Join(dir, "subdir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		file string
	}{
		{"relative_traversal", "../outside.md"},
		{"absolute_outside", outsideFile},
		{"symlink_escape", "escape.md"},
		{"directory_non_regular", "subdir"},
	}
	for _, tc := range cases {
		res, err := Default().Call(context.Background(), "tb_mem_retention", map[string]any{
			"cwd":  dir,
			"file": tc.file,
		})
		if err != nil || !res.IsError {
			t.Fatalf("%s (%s): expected error result, got err=%v res=%+v", tc.name, tc.file, err, res)
		}
		if !strings.Contains(res.Content[0].Text, `"reason": "invalid_path"`) {
			t.Errorf("%s: expected reason invalid_path, got %s", tc.name, res.Content[0].Text)
		}
	}
}
