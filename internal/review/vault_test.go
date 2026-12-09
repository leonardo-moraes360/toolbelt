package review

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupReviewGitRepo(t *testing.T, baseFiles, headFiles map[string]string, ticketBody string) (repo, ticketPath string) {
	t.Helper()
	repo = t.TempDir()
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	writeAll := func(files map[string]string) {
		for rel, content := range files {
			p := filepath.Join(repo, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	gitRun("init", "-b", "main")
	gitRun("config", "user.email", "t@example.com")
	gitRun("config", "user.name", "t")
	writeAll(baseFiles)
	gitRun("add", "-A")
	gitRun("commit", "-qm", "base")
	writeAll(headFiles)
	gitRun("add", "-A")
	gitRun("commit", "-qm", "head")
	ticketPath = filepath.Join(repo, "rd.md")
	if err := os.WriteFile(ticketPath, []byte(ticketBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, ticketPath
}

func TestReviewAndDriftVaultDecisionAwareness(t *testing.T) {
	ticket := "---\ntitle: vault change\nscope:\n  - internal/pkg/foo.go\n---\n"
	repo, ticketPath := setupReviewGitRepo(t,
		map[string]string{
			"internal/pkg/foo.go":               "package pkg\nfunc A() int { return 1 }\n",
			".toolbelt/vault/dec-active.md":     "---\ntitle: Keep Pkg Local\ntype: decision\nstatus: accepted\ntags: [arch]\nrefs:\n  - internal/pkg/\n---\n",
			".toolbelt/vault/dec-superseded.md": "---\ntitle: Old Decision\ntype: decision\nstatus: superseded\nrefs:\n  - internal/pkg/foo.go\n---\n",
			".toolbelt/vault/fact-note.md":      "---\ntitle: Just a Fact\ntype: fact\nrefs:\n  - internal/pkg/foo.go\n---\n",
			".toolbelt/vault/dec-other.md":      "---\ntitle: Other Area\ntype: decision\nrefs:\n  - cmd/other/\n---\n",
		},
		map[string]string{
			"internal/pkg/foo.go": "package pkg\nfunc A() int { return 2 }\n",
		},
		ticket,
	)

	cfg := DefaultConfig(repo)
	cfg.TicketPath = ticketPath
	rep, err := Run(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.VaultDecisions) != 1 || rep.VaultDecisions[0].Path != "dec-active" || rep.VaultDecisions[0].Title != "Keep Pkg Local" {
		t.Fatalf("report vault_decisions = %+v", rep.VaultDecisions)
	}
	if rep.Drift == nil || len(rep.Drift.VaultDecisions) != 1 || rep.Drift.VaultDecisions[0].Path != "dec-active" {
		t.Fatalf("drift vault_decisions = %+v", rep.Drift)
	}
	if strings.Join(rep.VaultDecisions[0].MatchedRefs, ",") != "internal/pkg" {
		t.Fatalf("matched_refs = %v", rep.VaultDecisions[0].MatchedRefs)
	}
	for _, f := range rep.Findings {
		if f.Severity == SeverityCritical || f.Severity == SeverityError {
			t.Fatalf("vault decisions must not create blocking findings: %+v", f)
		}
	}
}

func TestReviewWithoutVaultIsNoOp(t *testing.T) {
	ticket := "---\ntitle: no vault\nscope:\n  - a.go\n---\n"
	repo, ticketPath := setupReviewGitRepo(t,
		map[string]string{"a.go": "package a\n"},
		map[string]string{"a.go": "package a\n// change\n"},
		ticket,
	)
	cfg := DefaultConfig(repo)
	cfg.TicketPath = ticketPath
	rep, err := Run(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.VaultDecisions) != 0 || (rep.Drift != nil && len(rep.Drift.VaultDecisions) != 0) {
		t.Fatalf("expected empty vault decisions: %+v", rep)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), "vault_decisions") {
		t.Fatalf("vault_decisions should be omitted when absent: %s", raw)
	}
}

func TestReviewNestedRepoDoesNotLeakParentVault(t *testing.T) {
	parent := t.TempDir()
	parentVault := filepath.Join(parent, ".toolbelt", "vault")
	if err := os.MkdirAll(parentVault, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentVault, "dec.md"), []byte("---\ntitle: Parent\ntype: decision\nrefs: [a.go]\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(parent, "child")
	if err := os.MkdirAll(filepath.Join(nested, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveVaultDecisions(nested, []string{"a.go"}); len(got) != 0 {
		t.Fatalf("nested repo leaked parent vault decisions: %+v", got)
	}
}
