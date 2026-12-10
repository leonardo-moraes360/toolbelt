package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

func TestInitJSONImportAgents(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir := t.TempDir()
	secretTok := "ghp_1234567890abcdefghij1234567890abcd"
	writeInitFixture(t, dir, map[string]string{
		"go.mod":       "module example.com/demo\n\ngo 1.22\n",
		"AGENTS.md":    "# AGENTS\n\n## Rules\n- NEVER deploy without tests\n- MUST keep token " + secretTok + " secret\n",
		"AI_POLICY.md": "# AI Policy\n\n- NUNCA compartilhe credenciais externas\n",
	})

	// Default tb init (without --import-agents) preserves existing behavior: no imported_rules, no invariants.yaml.
	basePayload := runInitJSON(t, tbBin, dir, nil)
	if _, has := basePayload["imported_rules"]; has {
		t.Fatalf("default init must not include imported_rules: %v", basePayload)
	}
	invsBefore, err := mem.NewStore(filepath.Join(dir, ".toolbelt")).List("", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(invsBefore) != 0 {
		t.Fatalf("default init must not import invariants, got %d", len(invsBefore))
	}

	// First run with --import-agents imports all 3 rules with secrets redacted.
	payload1 := runInitJSON(t, tbBin, dir, nil, "--import-agents")
	imp1, ok := payload1["imported_rules"].(map[string]any)
	if !ok {
		t.Fatalf("imported_rules missing from init --import-agents --json: %v", payload1)
	}
	if imp1["added"] != float64(3) || imp1["skipped"] != float64(0) {
		t.Fatalf("first import: added=%v skipped=%v, want 3/0", imp1["added"], imp1["skipped"])
	}
	invsAfter, err := mem.NewStore(filepath.Join(dir, ".toolbelt")).List("", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(invsAfter) != 3 {
		t.Fatalf("expected 3 imported invariants, got %d", len(invsAfter))
	}
	for _, inv := range invsAfter {
		if strings.Contains(inv.Rule, secretTok) {
			t.Fatalf("secret leaked into imported invariant: %q", inv.Rule)
		}
	}

	// Second run is idempotent: 0 added, 3 skipped.
	payload2 := runInitJSON(t, tbBin, dir, nil, "--import-agents")
	imp2, _ := payload2["imported_rules"].(map[string]any)
	if imp2["added"] != float64(0) || imp2["skipped"] != float64(3) {
		t.Fatalf("second import: added=%v skipped=%v, want 0/3", imp2["added"], imp2["skipped"])
	}

	// --import-agents with --global is refused cleanly.
	cmd := exec.Command(tbBin, "init", "--global", "--import-agents")
	cmd.Dir = dir
	if err := cmd.Run(); err == nil {
		t.Fatal("expected error for init --global --import-agents")
	}
}
