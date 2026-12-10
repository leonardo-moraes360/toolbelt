package graph

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

func TestNodeStructStaysCompact(t *testing.T) {
	if sz := unsafe.Sizeof(Node{}); sz > 128 {
		t.Fatalf("sizeof(Node) = %d bytes, want <= 128 (avoid gocritic rangeValCopy)", sz)
	}
}

func TestIndexSkillsDiscoverySearchAndEdgeLint(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, ".agents", "skills", "locate-go-handler", "SKILL.md"), `---
name: locate-go-handler
description: Locates HTTP handlers and chi routes in Go services
---
# Locate Go Handler

Check `+"`HandleLogin`"+` in `+"`api/handler.go`"+`.
`)
	mustWrite(t, filepath.Join(root, ".claude", "skills", "release-check", "SKILL.md"), `---
name: release-check
description: Validates changelog and checksums before tagging a release
---
# Release Check

See [AGENTS.md](../../../AGENTS.md).
`)
	mustWrite(t, filepath.Join(root, "AGENTS.md"), "# AGENTS\n\n## Rules\n- Always run tests.\n")
	mustWrite(t, filepath.Join(root, "CLAUDE.md"), "# CLAUDE\n\nProject instructions.\n")
	mustWrite(t, filepath.Join(root, "AI_POLICY.md"), "# AI Policy\n\nNo external uploads.\n")
	mustWrite(t, filepath.Join(root, "api", "handler.go"), "package api\nfunc HandleLogin() {}\n")

	idx, err := BuildFromRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if issues := LintEdges(idx); len(issues) != 0 {
		t.Fatalf("LintEdges produced %d issues on repo with skills: %+v", len(issues), issues)
	}

	wantSkills := map[string]string{
		"skill:.agents/skills/locate-go-handler/SKILL.md": "locate-go-handler",
		"skill:.claude/skills/release-check/SKILL.md":     "release-check",
		"skill:AGENTS.md":    "AGENTS.md",
		"skill:CLAUDE.md":    "CLAUDE.md",
		"skill:AI_POLICY.md": "AI_POLICY.md",
	}
	gotSkills := map[string]*Node{}
	for i := range idx.Nodes {
		if idx.Nodes[i].Type == NodeSkill {
			gotSkills[idx.Nodes[i].ID] = &idx.Nodes[i]
		}
	}
	for id, wantTitle := range wantSkills {
		n, ok := gotSkills[id]
		if !ok {
			t.Fatalf("missing skill node %q (got=%v)", id, gotSkills)
		}
		if n.Title != wantTitle {
			t.Errorf("%s title = %q, want %q", id, n.Title, wantTitle)
		}
	}
	if desc := gotSkills["skill:.agents/skills/locate-go-handler/SKILL.md"].NodeDescription(); !strings.Contains(desc, "chi routes") {
		t.Fatalf("unexpected skill description: %q", desc)
	}

	s := NewStore(filepath.Join(root, ".toolbelt", "graph.json"))
	s.index = idx
	hits := s.Search("chi routes HTTP handlers", 5)
	if len(hits) == 0 || hits[0].ID != "skill:.agents/skills/locate-go-handler/SKILL.md" {
		t.Fatalf("expected locate-go-handler skill first for description query, got %+v", hits)
	}
	nameHits := s.Search("release-check", 5)
	if len(nameHits) == 0 || nameHits[0].ID != "skill:.claude/skills/release-check/SKILL.md" {
		t.Fatalf("expected release-check skill first for name query, got %+v", nameHits)
	}
	if stats := s.Stats(); stats["nodes_skill"] != 5 {
		t.Fatalf("Stats()[nodes_skill] = %d, want 5", stats["nodes_skill"])
	}
}

func TestIndexSkillsRespectsGitignoreSymlinksAndRedactsSecrets(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "SKILL.md"), "---\nname: escaped-skill\ndescription: outside repo\n---\n")
	mustWrite(t, filepath.Join(root, ".gitignore"), ".claude/skills/private/\nAI_POLICY.md\n")
	mustWrite(t, filepath.Join(root, ".claude", "skills", "private", "SKILL.md"), "---\nname: private-skill\ndescription: secret internal workflow\n---\n")
	mustWrite(t, filepath.Join(root, "AI_POLICY.md"), "# Secret Policy\n")
	secretTok := "ghp_1234567890abcdefghij1234567890abcd"
	mustWrite(t, filepath.Join(root, ".agents", "skills", "ops", "SKILL.md"), "---\nname: ops-helper\ndescription: Uses token "+secretTok+" for checks\n---\n")

	// Symlinked skill directory and symlinked SKILL.md pointing outside repo root.
	if err := os.MkdirAll(filepath.Join(root, ".agents", "skills", "linked"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "SKILL.md"), filepath.Join(root, ".agents", "skills", "linked", "SKILL.md")); err != nil {
		t.Skip("symlink unsupported:", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".claude", "skills", "evil-dir")); err != nil {
		t.Skip("symlink unsupported:", err)
	}

	idx, err := BuildFromRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	assertSkillSafety(t, idx, secretTok)
}

func assertSkillSafety(t *testing.T, idx *Index, secretTok string) {
	t.Helper()
	foundOps := false
	for i := range idx.Nodes {
		n := &idx.Nodes[i]
		if strings.Contains(n.Path, "private") || n.Path == "AI_POLICY.md" {
			t.Errorf("gitignored skill/policy was indexed: %+v", n)
		}
		if strings.Contains(n.Path, "linked") || strings.Contains(n.Path, "evil-dir") || n.Title == "escaped-skill" {
			t.Errorf("symlinked skill outside root was indexed: %+v", n)
		}
		if strings.Contains(n.Title, secretTok) || strings.Contains(n.NodeDescription(), secretTok) {
			t.Errorf("secret leaked into indexed skill node: %+v", n)
		}
		if n.ID == "skill:.agents/skills/ops/SKILL.md" {
			foundOps = true
			if !strings.Contains(n.NodeDescription(), "[REDACTED]") {
				t.Errorf("expected [REDACTED] in ops skill description, got %q", n.NodeDescription())
			}
		}
	}
	if !foundOps {
		t.Fatal("expected non-ignored ops skill to be indexed")
	}
}
