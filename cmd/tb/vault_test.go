package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/review"
	"github.com/leonardo-moraes360/toolbelt/internal/vault"
)

func TestVaultTextEscapes(t *testing.T) {
	if got := one("evil\ninjected: error"); got != `"evil\ninjected: error"` {
		t.Fatalf("one: %s", got)
	}
	if got := one("plain"); got != "plain" {
		t.Fatalf("one plain: %s", got)
	}
	if got := block("a\n\x1b[31mred\tok\x07"); got != "a\n[31mred\tok" {
		t.Fatalf("block: %q", got)
	}
}

func TestVaultRefsCLI(t *testing.T) {
	tbBin := buildTB(t)
	root := t.TempDir()
	vdir := filepath.Join(root, ".toolbelt", "vault")
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		t.Fatal(err)
	}
	note := "---\ntitle: Storage Decision\ntype: decision\nrefs:\n  - internal/vault/\n---\n"
	if err := os.WriteFile(filepath.Join(vdir, "storage.md"), []byte(note), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(tbBin, "--json", "vault", "refs", "--type", "decision", "internal/vault/check.go")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tb vault refs: %v\n%s", err, out)
	}
	var res vault.RefsResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(res.Matches) != 1 || res.Matches[0].Note.Path != "storage" {
		t.Fatalf("matches = %+v", res.Matches)
	}
}

func TestPrintVaultDecisions(t *testing.T) {
	out := captureStdout(t, func() {
		printVaultDecisions([]review.VaultDecision{{
			Path:        "dec-1",
			Title:       "Keep Local",
			MatchedRefs: []string{"internal/vault"},
		}})
	})
	if !strings.Contains(out, "VAULT DECISIONS (1):") || !strings.Contains(out, "dec-1: Keep Local (refs: internal/vault)") {
		t.Fatalf("output:\n%s", out)
	}
}
