package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStackUnknownOpNoUsage(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	out, code := runTBCapture(t, tbBin, "", "stack", "nope")
	if code == 0 {
		t.Fatalf("op desconhecida deveria sair ≠ 0\n%s", out)
	}
	if !strings.Contains(out, "unknown operation") {
		t.Fatalf("output: %s", out)
	}
	if strings.Contains(out, "Usage:") {
		t.Fatalf("não deve dumpar Usage:\n%s", out)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("saída deveria ser JSON com error no step: %v\n%s", err, out)
	}
	steps, _ := payload["steps"].([]any)
	if len(steps) == 0 {
		t.Fatalf("steps vazios: %s", out)
	}
	first, _ := steps[0].(map[string]any)
	if first["error"] == nil {
		t.Fatalf("error ausente no step: %s", out)
	}
}

func TestStackNoOpsShortErrorNoUsage(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	stderr, code := runTBCapture(t, tbBin, "", "stack")
	if code == 0 {
		t.Fatalf("stack sem ops deveria sair ≠ 0\n%s", stderr)
	}
	for _, op := range []string{"verify", "review", "drift", "guard"} {
		if !strings.Contains(stderr, op) {
			t.Fatalf("stderr deveria listar op %q:\n%s", op, stderr)
		}
	}
	if strings.Contains(stderr, "Usage:") {
		t.Fatalf("não deve dumpar Usage:\n%s", stderr)
	}
}

func TestStackHelpClarifiesNotBranchStack(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	out, code := runTBCapture(t, tbBin, "", "stack", "--help")
	if code != 0 {
		t.Fatalf("stack --help deveria sair 0\n%s", out)
	}
	lower := strings.ToLower(out)
	if !strings.Contains(lower, "verificação") && !strings.Contains(lower, "verify") {
		t.Fatalf("help deveria deixar claro que empilha verificação:\n%s", out)
	}
	if !strings.Contains(lower, "branch") && !strings.Contains(lower, "graphite") && !strings.Contains(lower, "git-stack") {
		t.Fatalf("help deveria esclarecer que não é stack de branches:\n%s", out)
	}
}

func TestStackCLIAggregateJSON(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "t@t")
	git("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nfunc X() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rd.md"), []byte("---\ntitle: t\nscope:\n  - a.go\n  - rd.md\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "head")

	cmd := exec.Command(tbBin, "stack", "guard", "drift", "--ticket", "rd.md", "--base", "HEAD~1", "--head", "HEAD")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("stack: %v\n%s", err, out)
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if payload["ok"] != true {
		t.Fatalf("ok=%v\n%s", payload["ok"], out)
	}
	steps, _ := payload["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("steps=%d\n%s", len(steps), out)
	}
}

func TestStackCLINoBuildWithTestCmdOverride(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "t@t")
	git("config", "user.name", "t")
	cfgDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	buildLog := filepath.Join(dir, "stack-cli-build.log")
	cfg := "verify:\n  test_cmd: \"false\"\n  build_cmd: \"echo BUILD >> " + buildLog + "\"\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "head")

	cmd := exec.Command(tbBin, "stack", "verify", "--test-cmd", "true", "--no-build", "--no-lint", "--max-iter", "1", "--base", "HEAD~1", "--head", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output() // stderr carries the text-mode verify warnings
	if err != nil {
		t.Fatalf("stack: %v\n%s", err, out)
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if payload["ok"] != true {
		t.Fatalf("ok=%v\n%s", payload["ok"], out)
	}
	if _, statErr := os.Stat(buildLog); !os.IsNotExist(statErr) {
		t.Fatal("stack --test-cmd + --no-build não deve rodar build do config")
	}
}

func TestStackCLIWorktreeMode(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "t@t")
	git("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "base")

	// Uncommitted edits (modified + untracked) evaluated with --worktree.
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nfunc X() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package a\nfunc Y() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ticket := filepath.Join(t.TempDir(), "rd.md")
	if err := os.WriteFile(ticket, []byte("---\ntitle: t\nscope:\n  - a.go\n  - b.go\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(tbBin, "stack", "guard", "drift", "--worktree", "--ticket", ticket)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("stack --worktree: %v\n%s", err, out)
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if payload["ok"] != true || payload["worktree"] != true || payload["base_source"] != "head" {
		t.Fatalf("unexpected stack --worktree payload: %s", out)
	}

	// Conflicting --worktree + --head -> exit 2.
	out2, code := runTBCapture(t, tbBin, dir, "stack", "guard", "--worktree", "--head", "HEAD")
	if code != 2 {
		t.Fatalf("--worktree + --head must exit 2, got %d\n%s", code, out2)
	}
}
