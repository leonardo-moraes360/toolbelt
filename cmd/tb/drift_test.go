package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/review"
)

func TestDriftCLIExplicitBaseAndThreeDot(t *testing.T) {
	tbBin := buildTB(t)
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("root.txt", "root\n")
	run("add", ".")
	run("commit", "-m", "root")
	write("base.txt", "base\n")
	run("add", ".")
	run("commit", "-m", "base")
	fork := gitRevParseCLI(t, repo, "HEAD")

	run("checkout", "-b", "feature")
	write("pr.txt", "pr\n")
	run("add", ".")
	run("commit", "-m", "pr")

	run("checkout", "main")
	for _, n := range []string{"squash1.txt", "squash2.txt", "squash3.txt"} {
		write(n, "sq\n")
	}
	run("add", ".")
	run("commit", "-m", "squash")

	run("checkout", "feature")
	rd := "---\ntitle: pr\nbase_commit: " + fork + "\nscope:\n  - pr.txt\n  - rd.md\n---\n"
	write("rd.md", rd)
	run("add", ".")
	run("commit", "-m", "ticket")

	cmd := exec.Command(tbBin, "--json", "drift", "--ticket", "rd.md", "--base", "main", "--head", "HEAD")
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tb drift: %v\n%s", err, out)
	}
	var drift review.DriftReport
	if err := json.Unmarshal(out, &drift); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	for _, f := range drift.OutOfScope {
		if strings.HasPrefix(f, "squash") {
			t.Fatalf("CLI --base main three-dot não deve listar squash: %v", drift.OutOfScope)
		}
	}
	if drift.BaseMismatch {
		t.Fatal("main ancestral não deve mismatch")
	}
	if drift.ActualBase == "" || drift.MergeBase == "" {
		t.Fatalf("actual_base/merge_base vazios: %#v", drift)
	}
	mainTip := gitRevParseCLI(t, repo, "main")
	if drift.ActualBase != mainTip {
		t.Fatalf("actual_base=%q want main %q ( --base deve prevalecer sobre ticket)", drift.ActualBase, mainTip)
	}
}

func gitRevParseCLI(t *testing.T, repo, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", ref)
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func setupWorktreeDriftRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	write("a.go", "package a\n")
	run("add", ".")
	run("commit", "-m", "base")
	write("a.go", "package a\nfunc A() {}\n")
	write("b.go", "package a\nfunc B() {}\n")
	return repo
}

func writeTempTicket(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rd.md")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func runTBInRepo(tbBin, repo string, args ...string) ([]byte, error) {
	cmd := exec.Command(tbBin, args...)
	cmd.Dir = repo
	return cmd.CombinedOutput()
}

func TestDriftWorktreeCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	repo := setupWorktreeDriftRepo(t)
	ticket := writeTempTicket(t, "## Escopo (arquivos)\n\n- `a.go` — ok\n")

	out, err := runTBInRepo(tbBin, repo, "--json", "drift", "--worktree", "--ticket", ticket)
	if err == nil {
		t.Fatalf("expected drift failure for out-of-scope b.go\n%s", out)
	}
	var dr review.DriftReport
	if jerr := json.Unmarshal(extractJSONObject(out), &dr); jerr != nil {
		t.Fatalf("invalid drift json: %v\n%s", jerr, out)
	}
	if len(dr.DeclaredScope) != 1 || dr.DeclaredScope[0] != "a.go" || len(dr.OutOfScope) != 1 || dr.OutOfScope[0] != "b.go" {
		t.Fatalf("unexpected drift --worktree report: %+v", dr)
	}

	emptyTicket := writeTempTicket(t, "# Just notes\n\nNo scope here.\n")
	out, err = runTBInRepo(tbBin, repo, "--json", "drift", "--worktree", "--ticket", emptyTicket)
	if err != nil {
		t.Fatalf("drift with empty scope should warn, not fail: %v\n%s", err, out)
	}
	var emptyDR review.DriftReport
	if jerr := json.Unmarshal(extractJSONObject(out), &emptyDR); jerr != nil {
		t.Fatalf("invalid json: %v\n%s", jerr, out)
	}
	if len(emptyDR.Warnings) == 0 || !strings.Contains(emptyDR.Warnings[0], "empty_declared_scope") {
		t.Fatalf("expected empty_declared_scope warning, got %+v", emptyDR)
	}
}

func TestReviewWorktreeCLIAndConflicts(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	repo := setupWorktreeDriftRepo(t)
	ticket := writeTempTicket(t, "## Escopo (arquivos)\n\n- `a.go`\n- `b.go`\n")

	out, err := runTBInRepo(tbBin, repo, "--json", "review", "--worktree", "--ticket", ticket)
	if err != nil {
		t.Fatalf("review --worktree should pass: %v\n%s", err, out)
	}
	var rep review.Report
	if jerr := json.Unmarshal(extractJSONObject(out), &rep); jerr != nil {
		t.Fatalf("invalid review json: %v\n%s", jerr, out)
	}
	if rep.HeadRef != "WORKTREE" || len(rep.DeclaredScope) != 2 {
		t.Fatalf("unexpected review --worktree report: %+v", rep)
	}

	for _, sub := range []string{"drift", "review"} {
		out, err = runTBInRepo(tbBin, repo, sub, "--worktree", "--head", "HEAD", "--ticket", ticket)
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 2 {
			t.Fatalf("%s --worktree --head must exit 2, got %v\n%s", sub, err, out)
		}
	}
}
