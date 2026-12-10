package mem

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractAgentRulesHeadingsImperativesAndFences(t *testing.T) {
	doc := `---
title: Agent Guide
---
# Project Guide

## Overview
- Uses Go 1.24 for the CLI binary
- NEVER push directly to main without review
- Do not bypass the Landlock sandbox
- NÃO modifique arquivos em tests/hidden/

## Rules
- Keep commits small and focused on one slice
- Always run go test before opening a PR

` + "```bash\n- NEVER run this inside a code fence\n```" + `

## Constraints
1. All commands stay 100% local
`
	rules := ExtractAgentRules("AGENTS.md", doc)
	if len(rules) != 6 {
		t.Fatalf("ExtractAgentRules returned %d rules, want 6: %+v", len(rules), rules)
	}
	for _, r := range rules {
		if strings.Contains(r.Rule, "code fence") {
			t.Fatalf("code fence content was imported: %+v", r)
		}
		if strings.Contains(r.Rule, "Uses Go 1.24") {
			t.Fatalf("descriptive non-imperative bullet was imported: %+v", r)
		}
	}
	// Check category classification.
	cats := map[string]string{}
	for _, r := range rules {
		cats[r.Rule] = r.Category
	}
	if cats["Do not bypass the Landlock sandbox"] != "security" {
		t.Errorf("expected security category for sandbox rule, got %q", cats["Do not bypass the Landlock sandbox"])
	}
	if cats["NÃO modifique arquivos em tests/hidden/"] != "anti_cheat" {
		t.Errorf("expected anti_cheat category for tests/hidden rule, got %q", cats["NÃO modifique arquivos em tests/hidden/"])
	}
	if cats["Keep commits small and focused on one slice"] != "mandate" {
		t.Errorf("expected mandate category for general rule, got %q", cats["Keep commits small and focused on one slice"])
	}
}

func TestImportAgentRulesRedactsDeduplicatesAndIsIdempotent(t *testing.T) {
	repo := t.TempDir()
	tbDir := filepath.Join(repo, ".toolbelt")

	// Pre-populate one existing invariant so deduplication is tested against it.
	store := NewStore(tbDir)
	if _, err := store.Add("mandate", "NEVER push directly to main", "", false); err != nil {
		t.Fatal(err)
	}

	secretTok := "ghp_1234567890abcdefghij1234567890abcd"
	writeAgentDocFixtures(t, repo, map[string]string{
		"AGENTS.md":    "# AGENTS\n\n## Rules\n- NEVER push directly to main.\n- MUST keep API key " + secretTok + " out of logs\n",
		"CLAUDE.md":    "# CLAUDE\n\n## Invariants\n- MUST keep API key " + secretTok + " out of logs\n- Do not edit generated vendor code\n",
		"AI_POLICY.md": "# AI Policy\n\n- NUNCA envie dados privados para fora do repositório\n",
	})

	res, err := ImportAgentRules(repo, tbDir)
	if err != nil {
		t.Fatalf("ImportAgentRules: %v", err)
	}
	assertImportCounts(t, res, 3, 3, 2)
	assertNoSecretInStore(t, store, 4, secretTok)

	// Second run must be completely idempotent: 0 added, all skipped.
	res2, err := ImportAgentRules(repo, tbDir)
	if err != nil {
		t.Fatalf("second ImportAgentRules: %v", err)
	}
	assertImportCounts(t, res2, 3, 0, 5)
}

func writeAgentDocFixtures(t *testing.T, repo string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func assertImportCounts(t *testing.T, res *ImportAgentsResult, wantSources, wantAdded, wantSkipped int) {
	t.Helper()
	if len(res.Sources) != wantSources || res.Added != wantAdded || res.Skipped != wantSkipped {
		t.Fatalf("got sources=%d added=%d skipped=%d, want %d/%d/%d (rules=%+v)",
			len(res.Sources), res.Added, res.Skipped, wantSources, wantAdded, wantSkipped, res.Rules)
	}
}

func assertNoSecretInStore(t *testing.T, store *Store, wantCount int, secretTok string) {
	t.Helper()
	invs, err := store.List("", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(invs) != wantCount {
		t.Fatalf("total invariants = %d, want %d", len(invs), wantCount)
	}
	for _, inv := range invs {
		if strings.Contains(inv.Rule, secretTok) || strings.Contains(inv.Rule, "ghp_") {
			t.Fatalf("secret leaked into invariants.yaml: %q", inv.Rule)
		}
	}
}

func TestImportAgentRulesRefusesSymlinks(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "policy.md"), []byte("## Rules\n- NEVER leak outside file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "policy.md"), filepath.Join(repo, "AI_POLICY.md")); err != nil {
		t.Skip("symlink unsupported:", err)
	}
	res, err := ImportAgentRules(repo, filepath.Join(repo, ".toolbelt"))
	if err != nil {
		t.Fatalf("ImportAgentRules: %v", err)
	}
	if res.Added != 0 || len(res.Sources) != 0 {
		t.Fatalf("symlinked AI_POLICY.md should be ignored, got %+v", res)
	}
}
