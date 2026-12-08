package verify

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/execenv"
)

func TestValidateRequireEnv(t *testing.T) {
	if err := ValidateRequireEnv([]string{"PAPRIKA_CHROMIUM", "FOO_1", "_BAR"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, bad := range []string{"", " ", "FOO=bar", "123BAD", "FOO-BAR", "FOO\nBAR"} {
		if err := ValidateRequireEnv([]string{bad}); err == nil {
			t.Errorf("ValidateRequireEnv(%q) = nil, want error", bad)
		}
	}
}

func TestCheckRequireEnvClassifiesWithoutLeakingValues(t *testing.T) {
	const secretVal = "SUPER_SECRET_CANARY_98765"
	const normalVal = "/opt/pw-browsers/chromium-secret-path"
	environ := []string{
		"PATH=/usr/bin",
		"PAPRIKA_CHROMIUM=" + normalVal,
		"MY_CUSTOM_VAR=custom-val-canary",
		"MY_API_KEY=" + secretVal,
		"EMPTY_VAR=",
	}

	rep := CheckRequireEnv(
		[]string{"PAPRIKA_CHROMIUM", "MY_CUSTOM_VAR", "MY_API_KEY", "MISSING_VAR", "EMPTY_VAR"},
		environ,
		execenv.Options{Allow: []string{"PAPRIKA_CHROMIUM"}},
	)
	if rep.OK() {
		t.Fatal("expected report to fail")
	}
	if !reflect.DeepEqual(rep.Present, []string{"PAPRIKA_CHROMIUM"}) {
		t.Errorf("Present = %v, want [PAPRIKA_CHROMIUM]", rep.Present)
	}
	if !reflect.DeepEqual(rep.Missing, []string{"EMPTY_VAR", "MISSING_VAR"}) {
		t.Errorf("Missing = %v, want [EMPTY_VAR MISSING_VAR]", rep.Missing)
	}
	if !reflect.DeepEqual(rep.Filtered, []string{"MY_CUSTOM_VAR"}) {
		t.Errorf("Filtered = %v, want [MY_CUSTOM_VAR]", rep.Filtered)
	}
	if !reflect.DeepEqual(rep.BlockedSecret, []string{"MY_API_KEY"}) {
		t.Errorf("BlockedSecret = %v, want [MY_API_KEY]", rep.BlockedSecret)
	}
	msg := rep.FormatError()
	for _, leak := range []string{secretVal, normalVal, "custom-val-canary"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("FormatError leaked env value %q: %s", leak, msg)
		}
	}
	for _, want := range []string{"MISSING_VAR", "EMPTY_VAR", "MY_CUSTOM_VAR", "env.allow", "MY_API_KEY", "env.pass"} {
		if !strings.Contains(msg, want) {
			t.Errorf("FormatError missing %q: %s", want, msg)
		}
	}

	// Passing MY_API_KEY via Pass and MY_CUSTOM_VAR via Allow satisfies all set vars.
	rep2 := CheckRequireEnv(
		[]string{"PAPRIKA_CHROMIUM", "MY_CUSTOM_VAR", "MY_API_KEY"},
		environ,
		execenv.Options{Allow: []string{"PAPRIKA_CHROMIUM", "MY_CUSTOM_VAR"}, Pass: []string{"MY_API_KEY"}},
	)
	if !rep2.OK() {
		t.Fatalf("expected OK, got %+v (%s)", rep2, rep2.FormatError())
	}
}

func TestRunFailsFastOnMissingRequireEnv(t *testing.T) {
	dir := goldenRepo(t)
	marker := filepath.Join(dir, "should-not-run")

	cfg := DefaultConfig(dir)
	cfg.BaseRef = "HEAD"
	cfg.HeadRef = "HEAD"
	cfg.BuildCmd = "touch " + marker
	cfg.VisibleTest = "touch " + marker
	cfg.RequireEnv = []string{"TB_TEST_MISSING_REQ_ENV_XYZ"}
	cfg.Timeout = 10 * time.Second

	res, err := Run(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Verdict != VerdictFail {
		t.Fatalf("verdict = %s, want FAIL", res.Verdict)
	}
	if res.Iterations != 0 {
		t.Fatalf("iterations = %d, want 0 (pre-flight must abort before build/test)", res.Iterations)
	}
	if !reflect.DeepEqual(res.MissingEnv, []string{"TB_TEST_MISSING_REQ_ENV_XYZ"}) {
		t.Fatalf("missing_env = %v", res.MissingEnv)
	}
	if !strings.Contains(res.Reason, "TB_TEST_MISSING_REQ_ENV_XYZ") {
		t.Fatalf("reason = %q, want var name", res.Reason)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("build/test command executed despite missing verify.require_env")
	}
}

func TestRunPassesWhenRequireEnvSatisfiedAndAllowed(t *testing.T) {
	dir := goldenRepo(t)
	t.Setenv("TB_TEST_REQ_ENV_OK", "present-value-canary")

	cfg := DefaultConfig(dir)
	cfg.BaseRef = "HEAD"
	cfg.HeadRef = "HEAD"
	cfg.VisibleTest = "test -n \"$TB_TEST_REQ_ENV_OK\""
	cfg.RequireEnv = []string{"TB_TEST_REQ_ENV_OK"}
	cfg.EnvAllow = []string{"TB_TEST_REQ_ENV_OK"}
	cfg.Timeout = 10 * time.Second

	res, err := Run(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Verdict != VerdictPass {
		t.Fatalf("verdict = %s, reason = %q, want PASS", res.Verdict, res.Reason)
	}
	if len(res.MissingEnv) != 0 {
		t.Fatalf("missing_env = %v, want empty", res.MissingEnv)
	}
}

func TestRunFailsFastWhenRequireEnvFilteredByAllowlist(t *testing.T) {
	dir := goldenRepo(t)
	const secretCanary = "DO_NOT_LEAK_THIS_TOKEN_VALUE"
	t.Setenv("TB_TEST_REQ_TOKEN", secretCanary)

	cfg := DefaultConfig(dir)
	cfg.BaseRef = "HEAD"
	cfg.HeadRef = "HEAD"
	cfg.VisibleTest = "true"
	cfg.RequireEnv = []string{"TB_TEST_REQ_TOKEN"}
	cfg.Timeout = 10 * time.Second

	res, err := Run(context.Background(), &cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Verdict != VerdictFail {
		t.Fatalf("verdict = %s, want FAIL", res.Verdict)
	}
	if res.Iterations != 0 {
		t.Fatalf("iterations = %d, want 0", res.Iterations)
	}
	if !strings.Contains(res.Reason, "TB_TEST_REQ_TOKEN") || !strings.Contains(res.Reason, "env.pass") {
		t.Fatalf("reason = %q, want TB_TEST_REQ_TOKEN and env.pass hint", res.Reason)
	}
	raw, _ := res.JSON()
	if strings.Contains(string(raw), secretCanary) {
		t.Fatalf("verify JSON leaked secret value:\n%s", raw)
	}
}

func TestLoadVerifyConfigRequireEnvFromBaseAndWorktreeWarning(t *testing.T) {
	dir := goldenRepo(t)
	writeFile(t, filepath.Join(dir, ".toolbelt", "config.yaml"), "verify:\n  test_cmd: \"true\"\n  require_env:\n    - PAPRIKA_CHROMIUM\nenv:\n  allow:\n    - PAPRIKA_CHROMIUM\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "config with require_env")
	base := gitRev(t, dir)

	user := config.DefaultConfig()
	user.Verify.RequireEnv = []string{"USER_VAR"}

	rc, err := LoadVerifyConfig(dir, base, base, user, false)
	if err != nil {
		t.Fatalf("LoadVerifyConfig: %v", err)
	}
	if !reflect.DeepEqual(rc.Verify.RequireEnv, []string{"PAPRIKA_CHROMIUM"}) {
		t.Fatalf("RequireEnv = %v, want [PAPRIKA_CHROMIUM]", rc.Verify.RequireEnv)
	}
	if !reflect.DeepEqual(user.Verify.RequireEnv, []string{"USER_VAR"}) {
		t.Fatalf("user config mutated: %v", user.Verify.RequireEnv)
	}

	// Working-tree edit to require_env is ignored and warned.
	writeFile(t, filepath.Join(dir, ".toolbelt", "config.yaml"), "verify:\n  test_cmd: \"true\"\n  require_env:\n    - OTHER_VAR\n")
	rc2, err := LoadVerifyConfig(dir, base, base, nil, false)
	if err != nil {
		t.Fatalf("LoadVerifyConfig worktree diff: %v", err)
	}
	if !reflect.DeepEqual(rc2.Verify.RequireEnv, []string{"PAPRIKA_CHROMIUM"}) {
		t.Fatalf("RequireEnv = %v, want base [PAPRIKA_CHROMIUM]", rc2.Verify.RequireEnv)
	}
	foundWarn := false
	for _, w := range rc2.Warnings {
		if strings.Contains(w, "verify.require_env") {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected warning mentioning verify.require_env, got %v", rc2.Warnings)
	}
}
