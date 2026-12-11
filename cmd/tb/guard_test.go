package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/guard"
)

func TestHasStrictError(t *testing.T) {
	if hasStrictError(nil) {
		t.Fatal("nil não deve falhar")
	}
	if hasStrictError([]guard.Violation{{Severity: guard.SeverityWarning}}) {
		t.Fatal("warning não deve falhar")
	}
	if !hasStrictError([]guard.Violation{{Severity: guard.SeverityError}}) {
		t.Fatal("error deve falhar")
	}
}

func TestGuardDefaultExitOnError(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir, base, head := setupProtectedDiff(t)
	rangeArg := base + ".." + head

	out, err := runGuardErr(tbBin, dir, rangeArg, "--strict")
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 2 || !strings.Contains(string(out), "unknown flag: --strict") {
		t.Fatalf("--strict was removed in 1.0 and must be a usage error (exit 2): %v\n%s", err, out)
	}

	out, err = runGuardErr(tbBin, dir, rangeArg)
	if err == nil {
		t.Fatalf("default com SeverityError deveria sair ≠ 0\n%s", out)
	}
	if _, ok := err.(*exec.ExitError); !ok {
		t.Fatalf("exit code inesperado: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "protected_path") {
		t.Fatalf("esperava violação no stdout:\n%s", out)
	}

	out, err = runGuardErr(tbBin, dir, rangeArg, "--json")
	if err == nil {
		t.Fatalf("default --json com SeverityError deveria sair ≠ 0\n%s", out)
	}
	assertGuardJSON(t, out, true)

	out, err = runGuardErr(tbBin, dir, rangeArg, "--warn-only")
	if err != nil {
		t.Fatalf("--warn-only deveria sair 0: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "protected_path") {
		t.Fatalf("--warn-only deveria ainda listar violações:\n%s", out)
	}

	out, err = runGuardErr(tbBin, dir, rangeArg, "--warn-only", "--json")
	if err != nil {
		t.Fatalf("--warn-only --json deveria sair 0: %v\n%s", err, out)
	}
	assertGuardJSON(t, out, true)

	out, err = runGuardErr(tbBin, dir, rangeArg, "--json")
	if err == nil {
		t.Fatalf("--json com SeverityError deveria sair ≠ 0\n%s", out)
	}
	assertGuardJSON(t, out, true)
}

func TestGuardTextOKLine(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(dir, "ok.go"), []byte("package ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "ok.go")
	git("commit", "-m", "base")
	base := gitRev(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "ok.go"), []byte("package ok\nfunc X() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "ok.go")
	git("commit", "-m", "change")
	head := gitRev(t, dir)

	out := runGuard(t, tbBin, dir, base+".."+head)
	got := strings.TrimSpace(string(out))
	if !strings.HasPrefix(got, "guard: ok (") || !strings.Contains(got, "0 violations") {
		t.Fatalf("esperava linha OK no modo texto, got: %q", got)
	}
	if strings.Contains(got, "error ") || strings.Contains(got, "warning ") {
		t.Fatalf("não esperava violações: %q", got)
	}
}

func TestGuardCheckBaseHeadFlags(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir, base, head := setupProtectedDiff(t)

	out, err := runGuardFlags(tbBin, dir, "--base", base, "--head", head, "--json")
	if err == nil {
		t.Fatalf("--base/--head com SeverityError deveria sair ≠ 0\n%s", out)
	}
	assertGuardJSON(t, out, true)

	out, err = runGuardFlags(tbBin, dir, "--base", base, "--head", head, "--warn-only", "--json")
	if err != nil {
		t.Fatalf("--base/--head --warn-only --json deveria sair 0: %v\n%s", err, out)
	}
	assertGuardJSON(t, out, true)

	out, err = runGuardFlags(tbBin, dir, "--base", base, "--head", head, "--json")
	if err == nil {
		t.Fatalf("--base/--head --json deveria sair ≠ 0\n%s", out)
	}
	assertGuardJSON(t, out, true)
}

func TestResolveGuardRange(t *testing.T) {
	cmd := guardCheckCmd
	_ = cmd.Flags().Set("base", "HEAD~1")
	_ = cmd.Flags().Set("head", "HEAD")

	base, head, err := resolveGuardRange(cmd, []string{"abc..def"})
	if err != nil || base != "abc" || head != "def" {
		t.Fatalf("range A..B: got %q %q err=%v", base, head, err)
	}

	base, head, err = resolveGuardRange(cmd, []string{"main...HEAD"})
	if err != nil || base != "main" || head != "HEAD" {
		t.Fatalf("range A...B: got %q %q err=%v", base, head, err)
	}

	_ = cmd.Flags().Set("base", "b1")
	_ = cmd.Flags().Set("head", "h1")
	base, head, err = resolveGuardRange(cmd, nil)
	if err != nil || base != "b1" || head != "h1" {
		t.Fatalf("flags: got %q %q err=%v", base, head, err)
	}

	for _, bad := range []string{"sem-range", "a....b", "...HEAD", "main..."} {
		if _, _, err := resolveGuardRange(cmd, []string{bad}); err == nil {
			t.Fatalf("invalid range %q should fail", bad)
		}
	}
}

func setupDivergedGuardRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "t@t")
	run("config", "user.name", "t")
	write("a.go", "package a\n")
	write("a_test.go", "package a\n")
	run("add", "-A")
	run("commit", "-m", "base")

	run("checkout", "-b", "feature")
	if err := os.Remove(filepath.Join(dir, "a_test.go")); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-m", "remove test in commit 1")
	write("a.go", "package a\nfunc X() {}\n")
	run("add", "-A")
	run("commit", "-m", "safe edit in commit 2")

	run("checkout", "main")
	write("tests/hidden/sentinel.txt", "main-only\n")
	run("add", "-A")
	run("commit", "-m", "main post-fork commit")
	run("checkout", "feature")
	return dir
}

func decodeGuardJSON(t *testing.T, out []byte) guard.CheckResult {
	t.Helper()
	var res guard.CheckResult
	if err := json.Unmarshal(extractJSONObject(out), &res); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	return res
}

func TestGuardCheckThreeDotAndDefaultMergeBase(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir := setupDivergedGuardRepo(t)

	out, err := runGuardFlags(tbBin, dir, "--json")
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("default guard check must catch commit-1 test_deletion via merge-base, got %v\n%s", err, out)
	}
	res := decodeGuardJSON(t, out)
	if len(res.Violations) != 1 || res.Violations[0].Type != guard.ViolationTestDeletion {
		t.Fatalf("want only test_deletion (not main's protected path), got %+v", res.Violations)
	}

	out3, err3 := runGuardErr(tbBin, dir, "main...HEAD", "--json")
	if ee, ok := err3.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("three-dot main...HEAD must exit 1, got %v\n%s", err3, out3)
	}
	res3 := decodeGuardJSON(t, out3)
	if res3.BaseRef != res.BaseRef || len(res3.Violations) != 1 || res3.Violations[0].Type != guard.ViolationTestDeletion {
		t.Fatalf("three-dot result mismatch: got %+v want base=%s", res3, res.BaseRef)
	}
}

func TestGuardCheckWorktreeCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir, _, _ := setupProtectedDiff(t)

	// Clean worktree against HEAD -> exit 0, head_ref=WORKTREE, 0 violations.
	out, err := runGuardFlags(tbBin, dir, "--worktree", "--json")
	if err != nil {
		t.Fatalf("clean worktree should exit 0: %v\n%s", err, out)
	}
	var res guard.CheckResult
	if err := json.Unmarshal(extractJSONObject(out), &res); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if res.HeadRef != guard.WorktreeRef || len(res.Violations) != 0 {
		t.Fatalf("clean worktree: got %+v", res)
	}

	// Uncommitted edit to protected path -> exit 1 with protected_path.
	if err := os.WriteFile(filepath.Join(dir, "tests", "hidden", "sentinel.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = runGuardFlags(tbBin, dir, "--worktree", "--json")
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("protected uncommitted edit must exit 1, got %v\n%s", err, out)
	}
	assertGuardJSON(t, out, true)

	// Conflicting flags -> exit 2 (usage error).
	out, err = runGuardFlags(tbBin, dir, "--worktree", "--head", "HEAD")
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 2 {
		t.Fatalf("--worktree + --head must exit 2, got %v\n%s", err, out)
	}
	out, err = runGuardErr(tbBin, dir, "HEAD~1..HEAD", "--worktree")
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 2 {
		t.Fatalf("--worktree + positional range must exit 2, got %v\n%s", err, out)
	}
}

func buildTB(t *testing.T) string {
	t.Helper()
	return buildTBArgs(t)
}

func buildTBArgs(t *testing.T, extra ...string) string {
	t.Helper()
	root := findModuleRoot(t)
	tbBin := filepath.Join(t.TempDir(), "tb")
	args := append([]string{"build", "-o", tbBin}, extra...)
	args = append(args, "./cmd/tb")
	build := exec.Command("go", args...)
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build tb: %v\n%s", err, out)
	}
	return tbBin
}

func setupProtectedDiff(t *testing.T) (dir, base, head string) {
	t.Helper()
	dir = t.TempDir()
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

	hidden := filepath.Join(dir, "tests", "hidden")
	if err := os.MkdirAll(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "sentinel.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "tests/hidden/sentinel.txt")
	git("commit", "-m", "base")
	base = gitRev(t, dir)

	if err := os.WriteFile(filepath.Join(hidden, "sentinel.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "tests/hidden/sentinel.txt")
	git("commit", "-m", "touch protected")
	head = gitRev(t, dir)
	return dir, base, head
}

func gitRev(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out[:len(out)-1])
}

func runGuard(t *testing.T, tbBin, dir, rangeArg string, flags ...string) []byte {
	t.Helper()
	out, err := runGuardErr(tbBin, dir, rangeArg, flags...)
	if err != nil {
		t.Fatalf("guard %v: %v\n%s", flags, err, out)
	}
	return out
}

func runGuardErr(tbBin, dir, rangeArg string, flags ...string) ([]byte, error) {
	args := append([]string{"guard", "check", rangeArg}, flags...)
	cmd := exec.Command(tbBin, args...)
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

func runGuardFlags(tbBin, dir string, flags ...string) ([]byte, error) {
	args := append([]string{"guard", "check"}, flags...)
	cmd := exec.Command(tbBin, args...)
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

func assertGuardJSON(t *testing.T, out []byte, wantViolations bool) {
	t.Helper()
	raw := extractJSONObject(out)
	var res guard.CheckResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("JSON inválido: %v\n%s", err, out)
	}
	if wantViolations && len(res.Violations) == 0 {
		t.Fatal("esperava violações no JSON")
	}
	if res.RulesChecked <= 0 {
		t.Fatal("esperava rules_checked > 0")
	}
}

func extractJSONObject(out []byte) []byte {
	s := string(out)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end < start {
		return out
	}
	return []byte(s[start : end+1])
}

func findModuleRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod não encontrado")
		}
		dir = parent
	}
}
