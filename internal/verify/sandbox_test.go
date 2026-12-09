package verify

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

func TestLoadVerifyConfigTrustedEnvPassOnly(t *testing.T) {
	dir := goldenRepo(t)
	base := commitConfig(t, dir, "verify:\n  test_cmd: base-test\nenv:\n  allow: [REPO_SAFE]\n  pass: [REPO_SECRET]\n")
	user := config.DefaultConfig()
	user.Env.Pass = []string{"TRUSTED_SECRET"}

	// CLI mode (trustedEnvPassOnly=false) preserves R0 base-ref env.pass.
	cliRC, err := loadVerifyConfig(dir, base, base, user, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cliRC.Env.Pass, []string{"REPO_SECRET"}) {
		t.Fatalf("CLI mode env.pass=%v, want [REPO_SECRET]", cliRC.Env.Pass)
	}

	// MCP mode (trustedEnvPassOnly=true) ignores repo env.pass, preserves
	// trusted env.pass and repo env.allow, and warns without leaking key names.
	mcpRC, err := loadVerifyConfig(dir, base, base, user, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mcpRC.Env.Pass, []string{"TRUSTED_SECRET"}) {
		t.Fatalf("MCP mode env.pass=%v, want [TRUSTED_SECRET]", mcpRC.Env.Pass)
	}
	if !slices.Equal(mcpRC.Env.Allow, []string{"REPO_SAFE"}) {
		t.Fatalf("MCP mode env.allow=%v, want [REPO_SAFE]", mcpRC.Env.Allow)
	}
	joined := strings.Join(mcpRC.Warnings, "\n")
	if !strings.Contains(joined, "ignored .toolbelt/config.yaml env.pass over MCP") {
		t.Fatalf("expected MCP env.pass warning, got %v", mcpRC.Warnings)
	}
	if strings.Contains(joined, "REPO_SECRET") || strings.Contains(joined, "TRUSTED_SECRET") {
		t.Fatalf("warning must not leak secret key names: %v", mcpRC.Warnings)
	}
}

func TestValidateSandboxFailsClosed(t *testing.T) {
	restore := sandbox.OverrideLandlockProbe(func() (bool, int, error) { return false, 0, nil })
	defer restore()

	dir := goldenRepo(t)
	err := ValidateSandbox(dir, &SandboxOptions{ToolName: "tb_verify_run"})
	if err == nil || !IsSandboxError(err) || !strings.Contains(err.Error(), "allow_unsandboxed") {
		t.Fatalf("want fail-closed SandboxError, got %v", err)
	}

	// Coverage ruler also propagates SandboxError directly (never swallowed into
	// a normal CoverageReport).
	cfg := rulerCfg(dir)
	cfg.Timeout = 10 * time.Second
	cfg.Sandbox = &SandboxOptions{ToolName: "tb_verify_run"}
	minCov := 10.0
	cfg.MinCoverage = &minCov
	cfg.CoverageCmd = "echo 50%"
	cfg.CoveragePattern = `(\d+)%`
	if _, err := RunRulers(context.Background(), &cfg, []string{RulerCoverage}); !IsSandboxError(err) {
		t.Fatalf("coverage ruler must fail closed with SandboxError, got %v", err)
	}

	// Worktree mode must validate Landlock BEFORE the cfg.Worktree early return.
	wtCfg := rulerCfg(dir)
	wtCfg.Worktree = true
	wtCfg.Sandbox = &SandboxOptions{ToolName: "tb_verify_run"}
	if _, err := Run(context.Background(), &wtCfg); !IsSandboxError(err) {
		t.Fatalf("worktree run must fail closed with SandboxError, got %v", err)
	}

	// Opting in via AllowUnsandboxed succeeds.
	if err := ValidateSandbox(dir, &SandboxOptions{AllowUnsandboxed: true, ToolName: "tb_verify_run"}); err != nil {
		t.Fatalf("AllowUnsandboxed should succeed, got %v", err)
	}
}

func TestRunConfiguredCmdInSandboxMissingCommandExits127(t *testing.T) {
	if ok, _, err := sandbox.CheckLandlockSupport(); !ok {
		t.Skipf("Landlock unavailable: %v", err)
	}
	dir := goldenRepo(t)
	cfg := rulerCfg(dir)
	cfg.Sandbox = &SandboxOptions{ToolName: "tb_verify_run"}
	cfg.VisibleTest = "tb-no-such-sandbox-cmd-xyz"

	multi, err := RunRulers(context.Background(), &cfg, []string{RulerTests})
	if err != nil {
		t.Fatalf("missing command should map to exit 127 result, got err: %v", err)
	}
	if multi.ExitCode() != 127 {
		t.Fatalf("want exit code 127, got %d (%+v)", multi.ExitCode(), multi.Payload())
	}
}

func TestRunConfiguredCmdInSandboxTimeout(t *testing.T) {
	if ok, _, err := sandbox.CheckLandlockSupport(); !ok {
		t.Skipf("Landlock unavailable: %v", err)
	}
	dir := goldenRepo(t)
	cfg := rulerCfg(dir)
	cfg.Timeout = 250 * time.Millisecond
	cfg.MaxIterations = 1
	cfg.Sandbox = &SandboxOptions{ToolName: "tb_verify_run"}
	cfg.VisibleTest = "sleep 10"

	res, err := Run(context.Background(), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != VerdictEscalate || !strings.Contains(res.Reason, "timed out") {
		t.Fatalf("want timeout escalation, got verdict=%s reason=%q", res.Verdict, res.Reason)
	}
	// Ensure no stale temp dirs remain from our test's repo.
	if _, err := os.Stat(filepath.Join(dir, "README")); err != nil {
		t.Fatal(err)
	}
}

func TestWorktreeSandboxTrustedEnvPassAndRequireEnv(t *testing.T) {
	dir := goldenRepo(t)
	base := commitConfig(t, dir, "verify:\n  test_cmd: \"true\"\n  require_env: [WORKTREE_REQ]\nenv:\n  allow: [WORKTREE_REQ]\n  pass: [REPO_SECRET]\n")
	user := config.DefaultConfig()
	user.Env.Pass = []string{"TRUSTED_SECRET"}

	makeCfg := func() Config {
		cfg := rulerCfg(dir)
		cfg.BaseRef = base
		cfg.Worktree = true
		cfg.TrustedConfig = user
		cfg.TrustedEnvPassOnly = true
		cfg.Sandbox = &SandboxOptions{AllowUnsandboxed: true, ToolName: "tb_verify_run"}
		return cfg
	}

	t.Setenv("WORKTREE_REQ", "")
	cfg := makeCfg()
	res, err := Run(context.Background(), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != VerdictFail || res.Iterations != 0 || !slices.Equal(res.MissingEnv, []string{"WORKTREE_REQ"}) {
		t.Fatalf("want pre-flight require_env FAIL with missing_env=[WORKTREE_REQ], got %+v", res)
	}
	warnings := strings.Join(res.Warnings, "\n")
	if !strings.Contains(warnings, "ignored .toolbelt/config.yaml env.pass over MCP") {
		t.Fatalf("want TrustedEnvPassOnly warning in worktree mode, got %v", res.Warnings)
	}
	if strings.Contains(warnings, "base resolves to head") {
		t.Fatalf("worktree mode should not emit base-resolves-to-head warning: %v", res.Warnings)
	}

	t.Setenv("WORKTREE_REQ", "ok")
	cfg = makeCfg()
	res, err = Run(context.Background(), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != VerdictPass || !slices.Equal(cfg.EnvPass, []string{"TRUSTED_SECRET"}) {
		t.Fatalf("want PASS with trusted env.pass only, got verdict=%s env.pass=%v", res.Verdict, cfg.EnvPass)
	}
}
