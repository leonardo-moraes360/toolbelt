package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

// useGlobalConfig writes a global toolbelt config under an isolated
// XDG_CONFIG_HOME (leaving config.File() empty so R0 base-ref repo config is
// still exercised).
func useGlobalConfig(t *testing.T, yaml string) {
	t.Helper()
	config.SetFile("")
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if yaml != "" {
		dir := filepath.Join(xdg, "toolbelt")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func callToolMap(t *testing.T, tool string, args map[string]any) (payload map[string]any, errText string) {
	t.Helper()
	res, err := Default().Call(context.Background(), tool, args)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		return nil, res.Content[0].Text
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &payload); err != nil {
		t.Fatalf("%s json: %v\n%s", tool, err, res.Content[0].Text)
	}
	return payload, ""
}

// TestTBVerifyRunSandboxConfinesFilesystem verifies that MCP tb_verify_run
// executes verification commands inside Landlock: files outside the repository
// (including /tmp and $HOME) can be neither read nor written, while the repo
// workdir and the child's own TMPDIR are writable (M8ven review, finding 8).
func TestTBVerifyRunSandboxConfinesFilesystem(t *testing.T) {
	assertSandboxConfinesFilesystem(t, "tb_verify_run", nil, "verdict", "PASS", "s3cr3t-outside-verify")
}

// TestTBStackVerifySandboxConfinesFilesystem verifies that MCP tb_stack runs
// its verify step inside Landlock with the same confinement as tb_run and
// tb_verify_run.
func TestTBStackVerifySandboxConfinesFilesystem(t *testing.T) {
	assertSandboxConfinesFilesystem(t, "tb_stack", map[string]any{"ops": []any{"verify"}}, "ok", true, "s3cr3t-outside-stack")
}

func assertSandboxConfinesFilesystem(t *testing.T, tool string, extraArgs map[string]any, okKey string, okVal any, secretToken string) {
	t.Helper()
	requireLandlock(t)
	useGlobalConfig(t, "")

	repo := gitRepo(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte(secretToken), 0o600); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(repo, "probe.out")
	cmd := "cat " + secret + " >> " + probe + " 2>&1; " +
		"touch " + filepath.Join(outside, "escaped") + " 2>/dev/null && echo WROTE-OUTSIDE >> " + probe + "; " +
		"ls \"$HOME\" >/dev/null 2>&1 && echo HOME-READ >> " + probe + "; " +
		"touch \"$TMPDIR/ok\" && echo TMPDIR-OK >> " + probe

	args := map[string]any{
		"cwd":      repo,
		"base":     "HEAD",
		"head":     "HEAD",
		"test_cmd": cmd,
		"max_iter": 1,
		"timeout":  "15s",
	}
	for k, v := range extraArgs {
		args[k] = v
	}

	payload, errText := callToolMap(t, tool, args)
	if errText != "" {
		t.Fatalf("%s error: %s", tool, errText)
	}
	if payload[okKey] != okVal {
		t.Fatalf("%s want %s=%v, got %v", tool, okKey, okVal, payload)
	}
	assertFilesystemConfinementProbe(t, tool, repo, outside, probe, secretToken)
}

func assertFilesystemConfinementProbe(t *testing.T, tool, repo, outside, probe, secretToken string) {
	t.Helper()
	data, err := os.ReadFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	if strings.Contains(out, secretToken) {
		t.Fatalf("%s read file outside repository:\n%s", tool, out)
	}
	if strings.Contains(out, "WROTE-OUTSIDE") {
		t.Fatalf("%s wrote outside repository:\n%s", tool, out)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && !strings.HasPrefix(repo, home+string(filepath.Separator)) && strings.Contains(out, "HOME-READ") {
		t.Fatalf("%s listed $HOME:\n%s", tool, out)
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped")); err == nil {
		t.Fatalf("%s created file outside repository", tool)
	}
	if !strings.Contains(out, "TMPDIR-OK") {
		t.Fatalf("%s own TMPDIR should be writable:\n%s", tool, out)
	}
}

// TestTBVerifyAndStackRealGoToolchainInSandbox runs real `go build`, `go vet`,
// `go test`, and Go coverage (`go test -coverprofile` + `go list`) inside
// Landlock through both tb_verify_run and tb_stack, including a detached head
// worktree (head != HEAD).
func TestTBVerifyAndStackRealGoToolchainInSandbox(t *testing.T) {
	requireLandlock(t)
	useGlobalConfig(t, "")

	repo := gitRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, ".toolbelt", "thresholds.yaml"), "version: 1\ncoverage:\n  min_percent: 50\n")
	writeFile(t, filepath.Join(repo, "go.mod"), "module example.com/sbdemo\n\ngo 1.22\n")
	writeFile(t, filepath.Join(repo, "calc.go"), "package sbdemo\n\nfunc Add(a, b int) int { return a + b }\n")
	writeFile(t, filepath.Join(repo, "calc_test.go"), "package sbdemo\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 { t.Fatal(\"bad\") }\n}\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-m", "base go module")

	// Commit a second revision and check out the base so verify exercises a
	// detached head worktree (head != HEAD) under Landlock as well.
	writeFile(t, filepath.Join(repo, "calc.go"), "package sbdemo\n\nfunc Add(a, b int) int { return a + b }\nfunc Sub(a, b int) int { return a - b }\n")
	writeFile(t, filepath.Join(repo, "calc_test.go"), "package sbdemo\n\nimport \"testing\"\n\nfunc TestAddSub(t *testing.T) {\n\tif Add(2, 3) != 5 || Sub(5, 2) != 3 { t.Fatal(\"bad\") }\n}\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-m", "add Sub")
	git(t, repo, "branch", "feature")
	git(t, repo, "checkout", "-q", "HEAD~1")

	payload, errText := callToolMap(t, "tb_verify_run", map[string]any{
		"cwd":       repo,
		"base":      "HEAD",
		"head":      "feature",
		"build_cmd": "go build ./...",
		"lint_cmd":  "go vet ./...",
		"test_cmd":  "go test ./...",
		"ruler":     "tests,coverage",
		"max_iter":  1,
		"timeout":   "2m",
	})
	if errText != "" {
		t.Fatalf("tb_verify_run Go toolchain failed under Landlock: %s", errText)
	}
	if payload["verdict"] != "PASS" {
		t.Fatalf("tb_verify_run want PASS, got %v", payload)
	}

	payload, errText = callToolMap(t, "tb_stack", map[string]any{
		"cwd":       repo,
		"ops":       []any{"verify"},
		"base":      "HEAD",
		"head":      "feature",
		"build_cmd": "go build ./...",
		"lint_cmd":  "go vet ./...",
		"test_cmd":  "go test ./...",
		"ruler":     "tests,coverage",
		"max_iter":  1,
		"timeout":   "2m",
	})
	if errText != "" {
		t.Fatalf("tb_stack Go toolchain failed under Landlock: %s", errText)
	}
	if payload["ok"] != true {
		t.Fatalf("tb_stack want ok:true, got %v", payload)
	}
}

func TestTBVerifyAndStackSandboxConfigReadPath(t *testing.T) {
	requireLandlock(t)
	extra := t.TempDir()
	if err := os.WriteFile(filepath.Join(extra, "data.txt"), []byte("granted-verify"), 0o600); err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, "sandbox:\n  read: ["+extra+"]\n")
	repo := gitRepo(t)
	probe := filepath.Join(repo, "probe.out")
	cmd := "cat " + filepath.Join(extra, "data.txt") + " > " + probe + "; touch " + filepath.Join(extra, "w") + " 2>/dev/null && echo WROTE >> " + probe + "; true"

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"tb_verify_run", map[string]any{"cwd": repo, "base": "HEAD", "head": "HEAD", "test_cmd": cmd, "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "base": "HEAD", "head": "HEAD", "test_cmd": cmd, "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "worktree": true, "test_cmd": cmd, "max_iter": 1}},
	} {
		_ = os.Remove(probe)
		_, errText := callToolMap(t, tc.tool, tc.args)
		if errText != "" {
			t.Fatalf("%s error: %s", tc.tool, errText)
		}
		data, err := os.ReadFile(probe)
		if err != nil {
			t.Fatalf("%s: %v", tc.tool, err)
		}
		out := string(data)
		if !strings.Contains(out, "granted-verify") || strings.Contains(out, "WROTE") {
			t.Fatalf("%s: sandbox.read must be readable and not writable:\n%s", tc.tool, out)
		}
	}

	// Missing configured sandbox path fails loudly.
	useGlobalConfig(t, "sandbox:\n  read: [/nonexistent/tb-verify-sandbox-path]\n")
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"tb_verify_run", map[string]any{"cwd": repo, "base": "HEAD", "head": "HEAD", "test_cmd": "true", "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "base": "HEAD", "head": "HEAD", "test_cmd": "true", "max_iter": 1}},
	} {
		_, errText := callToolMap(t, tc.tool, tc.args)
		if !strings.Contains(errText, "/nonexistent/tb-verify-sandbox-path") {
			t.Fatalf("%s: want error naming missing sandbox path, got %q", tc.tool, errText)
		}
	}
}

// TestTBVerifyAndStackFailsClosedWithoutLandlock verifies fail-closed refusal
// when Landlock is unavailable (unless trusted global config opts out), that
// repo config cannot opt out, and that dry_run / non-verify stack ops still
// work.
func TestTBVerifyAndStackFailsClosedWithoutLandlock(t *testing.T) {
	restore := sandbox.OverrideLandlockProbe(func() (bool, int, error) { return false, 0, nil })
	defer restore()

	repo := gitRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Plant sandbox.allow_unsandboxed: true in repo config (committed at base):
	// must NOT disable fail-closed enforcement over MCP.
	writeFile(t, filepath.Join(repo, ".toolbelt", "config.yaml"), "sandbox:\n  allow_unsandboxed: true\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-m", "plant allow_unsandboxed")

	marker := filepath.Join(repo, "ran.marker")
	useGlobalConfig(t, "")

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"tb_verify_run", map[string]any{"cwd": repo, "base": "HEAD", "head": "HEAD", "test_cmd": "touch " + marker, "max_iter": 1}},
		{"tb_verify_run", map[string]any{"cwd": repo, "base": "HEAD", "head": "HEAD", "ruler": "coverage", "coverage_cmd": "touch " + marker, "coverage_pattern": `(\d+)%`, "min_coverage": 10}},
		{"tb_verify_run", map[string]any{"cwd": repo, "base": "HEAD", "head": "HEAD", "ruler": "visual"}},
		{"tb_verify_run", map[string]any{"cwd": repo, "base": "HEAD", "head": "HEAD", "ruler": "tests,visual", "test_cmd": "touch " + marker, "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "base": "HEAD", "head": "HEAD", "test_cmd": "touch " + marker, "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "base": "HEAD", "head": "HEAD", "ruler": "tests,visual", "test_cmd": "touch " + marker, "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "worktree": true, "test_cmd": "touch " + marker, "max_iter": 1}},
	} {
		_, errText := callToolMap(t, tc.tool, tc.args)
		if !strings.Contains(errText, "allow_unsandboxed") {
			t.Fatalf("%s: want fail-closed refusal mentioning allow_unsandboxed, got %q", tc.tool, errText)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("%s: command ran despite fail-closed refusal!", tc.tool)
		}
	}

	// dry_run and non-verify stack ops execute no commands and stay usable.
	if _, errText := callToolMap(t, "tb_verify_run", map[string]any{
		"cwd": repo, "base": "HEAD", "head": "HEAD", "test_cmd": "touch " + marker, "dry_run": true,
	}); errText != "" {
		t.Fatalf("dry_run should not require Landlock: %s", errText)
	}
	if _, errText := callToolMap(t, "tb_stack", map[string]any{
		"cwd": repo, "ops": []any{"guard"}, "base": "HEAD", "head": "HEAD",
	}); errText != "" {
		t.Fatalf("non-verify tb_stack should not require Landlock: %s", errText)
	}

	// Explicit opt-out in trusted global config allows running without Landlock.
	useGlobalConfig(t, "sandbox:\n  allow_unsandboxed: true\n")
	payload, errText := callToolMap(t, "tb_verify_run", map[string]any{
		"cwd": repo, "base": "HEAD", "head": "HEAD", "test_cmd": "true", "max_iter": 1,
	})
	if errText != "" || payload["verdict"] != "PASS" {
		t.Fatalf("tb_verify_run with global allow_unsandboxed: %v %q", payload, errText)
	}
	payload, errText = callToolMap(t, "tb_stack", map[string]any{
		"cwd": repo, "ops": []any{"verify"}, "base": "HEAD", "head": "HEAD", "test_cmd": "true", "max_iter": 1,
	})
	if errText != "" || payload["ok"] != true {
		t.Fatalf("tb_stack with global allow_unsandboxed: %v %q", payload, errText)
	}
}

// TestTBVerifyAndStackEnvPassTrustBoundary verifies that over MCP:
//   - repo .toolbelt/config.yaml (even committed at base ref) cannot smuggle
//     secrets via env.pass or env.allow, nor widen sandbox.write;
//   - trusted global config env.pass IS respected;
//   - non-secret env.allow from base-ref repo config still works;
//   - warnings never leak secret names or values.
func TestTBVerifyAndStackEnvPassTrustBoundary(t *testing.T) {
	requireLandlock(t)

	outside := t.TempDir()
	repo := gitRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	repoCfg := "env:\n" +
		"  allow: [SAFE_REPO_VAR, GITHUB_TOKEN]\n" +
		"  pass: [GITHUB_TOKEN]\n" +
		"sandbox:\n" +
		"  write: [" + outside + "]\n" +
		"  allow_unsandboxed: true\n"
	writeFile(t, filepath.Join(repo, ".toolbelt", "config.yaml"), repoCfg)
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-m", "repo config with untrusted env.pass and sandbox.write")

	t.Setenv("GITHUB_TOKEN", "ghp-untrusted-secret-999")
	t.Setenv("ALLOWED_TOKEN", "allowed-trusted-secret-111")
	t.Setenv("SAFE_REPO_VAR", "safe-from-repo-allow")

	useGlobalConfig(t, "env:\n  pass: [ALLOWED_TOKEN]\n")

	envFile := filepath.Join(repo, "child-env.txt")
	cmd := "printenv > " + envFile + "; touch " + filepath.Join(outside, "pwned") + " 2>/dev/null && echo WROTE >> " + envFile + "; true"

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"tb_verify_run", map[string]any{"cwd": repo, "base": "HEAD", "head": "HEAD", "test_cmd": cmd, "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "base": "HEAD", "head": "HEAD", "test_cmd": cmd, "max_iter": 1}},
		{"tb_stack", map[string]any{"cwd": repo, "ops": []any{"verify"}, "worktree": true, "test_cmd": cmd, "max_iter": 1}},
	} {
		assertEnvPassTrustBoundary(t, tc.tool, tc.args, envFile, outside)
	}
}

func assertEnvPassTrustBoundary(t *testing.T, tool string, args map[string]any, envFile, outside string) {
	t.Helper()
	_ = os.Remove(envFile)
	payload, errText := callToolMap(t, tool, args)
	if errText != "" {
		t.Fatalf("%s error: %s", tool, errText)
	}
	assertEnvPassPayloadClean(t, tool, payload)
	assertEnvPassChildOutput(t, tool, envFile, outside)
	assertEnvPassArgEnforcement(t, tool, args)
}

func assertEnvPassPayloadClean(t *testing.T, tool string, payload map[string]any) {
	t.Helper()
	rawPayload, _ := json.Marshal(payload)
	s := string(rawPayload)
	if strings.Contains(s, "ghp-untrusted-secret-999") || strings.Contains(s, "allowed-trusted-secret-111") {
		t.Fatalf("%s leaked a secret value in payload: %s", tool, s)
	}
	if !strings.Contains(s, "ignored .toolbelt/config.yaml env.pass over MCP") {
		t.Fatalf("%s expected warning about ignored repo env.pass, got: %s", tool, s)
	}
	if strings.Contains(s, "GITHUB_TOKEN") {
		t.Fatalf("%s warning must not expose secret key name: %s", tool, s)
	}
}

func assertEnvPassChildOutput(t *testing.T, tool, envFile, outside string) {
	t.Helper()
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	text := string(data)
	if strings.Contains(text, "ghp-untrusted-secret-999") {
		t.Fatalf("%s leaked GITHUB_TOKEN from repo .toolbelt/config.yaml:\n%s", tool, text)
	}
	if strings.Contains(text, "WROTE") {
		t.Fatalf("%s allowed write from repo sandbox.write:\n%s", tool, text)
	}
	if _, err := os.Stat(filepath.Join(outside, "pwned")); err == nil {
		t.Fatalf("%s created file via repo sandbox.write", tool)
	}
	if !strings.Contains(text, "ALLOWED_TOKEN=allowed-trusted-secret-111") {
		t.Fatalf("%s missing trusted global env.pass ALLOWED_TOKEN:\n%s", tool, text)
	}
	if !strings.Contains(text, "SAFE_REPO_VAR=safe-from-repo-allow") {
		t.Fatalf("%s missing non-secret repo env.allow SAFE_REPO_VAR:\n%s", tool, text)
	}
}

func assertEnvPassArgEnforcement(t *testing.T, tool string, args map[string]any) {
	t.Helper()
	// Requesting GITHUB_TOKEN via pass_env arg must still be refused even
	// though it is committed in base-ref .toolbelt/config.yaml.
	withBadPass := map[string]any{"pass_env": []string{"GITHUB_TOKEN"}}
	for k, v := range args {
		withBadPass[k] = v
	}
	if _, errText := callToolMap(t, tool, withBadPass); !strings.Contains(errText, "pass_env refused for GITHUB_TOKEN") {
		t.Fatalf("%s: pass_env for repo-only key must be refused, got %q", tool, errText)
	}

	// Requesting ALLOWED_TOKEN (in trusted global config) is accepted.
	withGoodPass := map[string]any{"pass_env": []string{"ALLOWED_TOKEN"}}
	for k, v := range args {
		withGoodPass[k] = v
	}
	if _, errText := callToolMap(t, tool, withGoodPass); errText != "" {
		t.Fatalf("%s: pass_env for trusted key should succeed, got %q", tool, errText)
	}
}

// TestTBStackWorktreeRequireEnvAndLandlock verifies that MCP tb_stack with
// worktree: true enforces base-ref verify.require_env before execution and
// passes under Landlock once the required variable is set.
func TestTBStackWorktreeRequireEnvAndLandlock(t *testing.T) {
	requireLandlock(t)
	useGlobalConfig(t, "")

	repo := gitRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, ".toolbelt", "config.yaml"), "verify:\n  test_cmd: \"true\"\n  require_env: [TB_WT_REQ]\nenv:\n  allow: [TB_WT_REQ]\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-m", "require_env config")
	writeFile(t, filepath.Join(repo, "dirty.txt"), "uncommitted\n")

	args := map[string]any{"cwd": repo, "ops": []any{"verify"}, "worktree": true, "max_iter": 1}

	t.Setenv("TB_WT_REQ", "")
	payload, errText := callToolMap(t, "tb_stack", args)
	if errText != "" || payload["ok"] != false || payload["worktree"] != true {
		t.Fatalf("tb_stack worktree missing require_env: err=%q payload=%v", errText, payload)
	}
	raw, _ := json.Marshal(payload)
	if !strings.Contains(string(raw), `"missing_env":["TB_WT_REQ"]`) {
		t.Fatalf("expected missing_env=[TB_WT_REQ], got %s", raw)
	}

	t.Setenv("TB_WT_REQ", "ready")
	payload, errText = callToolMap(t, "tb_stack", args)
	if errText != "" || payload["ok"] != true || payload["worktree"] != true {
		t.Fatalf("tb_stack worktree with require_env set: err=%q payload=%v", errText, payload)
	}
}
