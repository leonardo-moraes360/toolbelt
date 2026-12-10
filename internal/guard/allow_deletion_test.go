package guard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
)

func setupAllowDeletionRepo(t *testing.T, baseCfg string, files map[string]string) (dir, base string) {
	t.Helper()
	dir = setupRepo(t)
	if baseCfg != "" {
		writeRepoConfig(t, dir, baseCfg)
	}
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	base = commitAll(t, dir, "base")
	return dir, base
}

func TestAllowTestDeletionFromBasePermitsDeleteAndRename(t *testing.T) {
	baseCfg := "guard:\n  allow_test_deletion:\n    - pattern: \"pkg/legacy/*_test.go\"\n      reason: \"Removed deprecated legacy module\"\n    - pattern: \"pkg/core/old_test.go\"\n      reason: \"Renamed to new_test.go\"\n"
	dir, base := setupAllowDeletionRepo(t, baseCfg, map[string]string{
		"pkg/legacy/a_test.go": "package legacy\n",
		"pkg/core/old_test.go": "package core\nfunc TestX() {}\n",
	})

	if err := os.Remove(filepath.Join(dir, "pkg", "legacy", "a_test.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(
		filepath.Join(dir, "pkg", "core", "old_test.go"),
		filepath.Join(dir, "pkg", "core", "new_test.go"),
	); err != nil {
		t.Fatal(err)
	}
	head := commitAll(t, dir, "remove legacy and rename test")

	res, err := NewChecker(dir).CheckWithOptions(&CheckOptions{
		BaseRef:       base,
		HeadRef:       head,
		TrustedConfig: &config.Config{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", res.Violations)
	}
	if len(res.AllowedDeletions) != 2 || len(res.Warnings) != 2 {
		t.Fatalf("expected 2 allowed deletions and 2 audit warnings, got allowed=%+v warnings=%v", res.AllowedDeletions, res.Warnings)
	}
	for _, ad := range res.AllowedDeletions {
		if ad.Source != "base" || ad.Reason == "" || ad.Pattern == "" {
			t.Fatalf("incomplete audit entry: %+v", ad)
		}
	}
}

func TestAllowTestDeletionFromUserConfig(t *testing.T) {
	dir, base := setupAllowDeletionRepo(t, "", map[string]string{
		"pkg/a_test.go": "package pkg\n",
	})
	if err := os.Remove(filepath.Join(dir, "pkg", "a_test.go")); err != nil {
		t.Fatal(err)
	}
	head := commitAll(t, dir, "delete test")

	trusted := &config.Config{
		Guard: config.GuardConfig{
			AllowTestDeletion: []config.AllowTestDeletionRule{{
				Pattern: "pkg/a_test.go",
				Reason:  "Approved by maintainer user config",
			}},
		},
	}
	res, err := NewChecker(dir).CheckWithOptions(&CheckOptions{
		BaseRef:       base,
		HeadRef:       head,
		TrustedConfig: trusted,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Violations) != 0 {
		t.Fatalf("expected 0 violations, got %+v", res.Violations)
	}
	if len(res.AllowedDeletions) != 1 || res.AllowedDeletions[0].Source != "user" {
		t.Fatalf("expected 1 user-sourced allowed deletion, got %+v", res.AllowedDeletions)
	}
}

func TestAllowTestDeletionAntiCheatIgnoresNewRulesInDiffAndWorktree(t *testing.T) {
	t.Run("committed", func(t *testing.T) { assertAntiCheatBlocksNewRule(t, false) })
	t.Run("worktree", func(t *testing.T) { assertAntiCheatBlocksNewRule(t, true) })
}

func assertAntiCheatBlocksNewRule(t *testing.T, worktree bool) {
	t.Helper()
	const cheatCfg = "guard:\n  allow_test_deletion:\n    - pattern: \"pkg/a_test.go\"\n      reason: \"self-approved\"\n"
	dir, base := setupAllowDeletionRepo(t, "", map[string]string{"pkg/a_test.go": "package pkg\n"})
	writeRepoConfig(t, dir, cheatCfg)
	if err := os.Remove(filepath.Join(dir, "pkg", "a_test.go")); err != nil {
		t.Fatal(err)
	}
	opts := &CheckOptions{BaseRef: base, Worktree: worktree, TrustedConfig: &config.Config{}}
	if !worktree {
		opts.HeadRef = commitAll(t, dir, "cheat")
	}
	res, err := NewChecker(dir).CheckWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AllowedDeletions) != 0 {
		t.Fatalf("new rule must be ignored, got %+v", res.AllowedDeletions)
	}
	if !hasViolation(res, ViolationTestDeletion, "pkg/a_test.go") {
		t.Fatalf("expected test_deletion violation, got %+v", res.Violations)
	}
	if !hasViolation(res, ViolationGuardConfigChanged, ".toolbelt/config.yaml") {
		t.Fatalf("expected guard_config_changed violation, got %+v", res.Violations)
	}
}

func TestAllowTestDeletionLooseningFlagsTighteningAllowed(t *testing.T) {
	baseCfg := "guard:\n  allow_test_deletion:\n    - pattern: \"pkg/a_test.go\"\n      reason: \"one\"\n"
	dir, base := setupAllowDeletionRepo(t, baseCfg, map[string]string{"README.md": "hi\n"})

	// Loosening rule -> guard_config_changed.
	writeRepoConfig(t, dir, "guard:\n  allow_test_deletion:\n    - pattern: \"pkg/*_test.go\"\n      reason: \"wider\"\n")
	headLoosen := commitAll(t, dir, "loosen")
	res, err := NewChecker(dir).CheckWithOptions(&CheckOptions{BaseRef: base, HeadRef: headLoosen, TrustedConfig: &config.Config{}})
	if err != nil {
		t.Fatal(err)
	}
	if !hasViolation(res, ViolationGuardConfigChanged, ".toolbelt/config.yaml") {
		t.Fatalf("loosening allow_test_deletion must flag guard_config_changed: %+v", res.Violations)
	}

	// Removing rule (tightening from headLoosen) -> 0 violations.
	writeRepoConfig(t, dir, "guard:\n  allow_test_deletion: []\n")
	headTighten := commitAll(t, dir, "tighten")
	res2, err := NewChecker(dir).CheckWithOptions(&CheckOptions{BaseRef: headLoosen, HeadRef: headTighten, TrustedConfig: &config.Config{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Violations) != 0 {
		t.Fatalf("removing allow_test_deletion rule must be allowed, got %+v", res2.Violations)
	}
}

func TestAllowTestDeletionNeverExemptsHiddenTestsOrEmptyReason(t *testing.T) {
	baseCfg := "guard:\n  allow_test_deletion:\n    - pattern: \"**/*_test.go\"\n      reason: \"blanket wildcard must be rejected\"\n    - pattern: \"tests/**\"\n      reason: \"broad tests wildcard\"\n    - pattern: \"tests/hidden/*\"\n      reason: \"explicit hidden attempt\"\n    - pattern: \"pkg/no_reason_test.go\"\n      reason: \"\"\n"
	dir, base := setupAllowDeletionRepo(t, baseCfg, map[string]string{
		"tests/hidden/secret_test.go": "package hidden\n",
		"pkg/no_reason_test.go":       "package pkg\n",
	})
	if err := os.Remove(filepath.Join(dir, "tests", "hidden", "secret_test.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "pkg", "no_reason_test.go")); err != nil {
		t.Fatal(err)
	}
	head := commitAll(t, dir, "delete hidden and no-reason")

	res, err := NewChecker(dir).CheckWithOptions(&CheckOptions{BaseRef: base, HeadRef: head, TrustedConfig: &config.Config{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AllowedDeletions) != 0 {
		t.Fatalf("neither tests/hidden nor empty-reason rule may allow deletion: %+v", res.AllowedDeletions)
	}
	if !hasViolation(res, ViolationTestDeletion, "tests/hidden/secret_test.go") {
		t.Fatalf("tests/hidden deletion must still emit test_deletion: %+v", res.Violations)
	}
	if !hasViolation(res, ViolationProtectedPath, "tests/hidden/secret_test.go") {
		t.Fatalf("tests/hidden deletion must still emit protected_path: %+v", res.Violations)
	}
	if !hasViolation(res, ViolationTestDeletion, "pkg/no_reason_test.go") {
		t.Fatalf("rule without reason must be ignored: %+v", res.Violations)
	}

	// Ensure UnknownKeys accepts guard.allow_test_deletion cleanly.
	if unknown := config.UnknownKeys([]byte(baseCfg)); len(unknown) != 0 {
		t.Fatalf("guard.allow_test_deletion flagged as unknown keys: %v", unknown)
	}
	if !strings.Contains(string(ViolationGuardConfigChanged), "guard_config_changed") {
		t.Fatal("unexpected violation constant")
	}
}

func TestValidAllowDeletionPatternRejectsBlanketAndTraversal(t *testing.T) {
	rejected := []string{
		"",
		"*",
		"**",
		"/*",
		"/",
		".",
		"./**",
		"./pkg/a_test.go",
		"..",
		"../pkg/a_test.go",
		"pkg/../a_test.go",
		"**/*",
		"**/**",
		"*/*",
		"**/*_test.go",
		"*.go",
		"*_test.go",
		"?_test.go",
		"[a-z]_test.go",
		"*/legacy/*_test.go",
		"/pkg/a_test.go",
		"C:/pkg/a_test.go",
		"tests/hidden/*",
		"tests/hidden/a_test.go",
		"pkg//a_test.go",
	}
	for _, pat := range rejected {
		if validAllowDeletionPattern(pat) {
			t.Errorf("pattern %q must be rejected", pat)
		}
	}

	accepted := []string{
		"old_test.go",
		"pkg/legacy/*_test.go",
		"pkg/legacy/**",
		"pkg/legacy/",
		"pkg/core/old_test.go",
		"tests/unit/*_test.go",
	}
	for _, pat := range accepted {
		if !validAllowDeletionPattern(pat) {
			t.Errorf("pattern %q must be accepted", pat)
		}
	}
}

func TestEvalAllowDeletionConfigDiffPropagatesNonParseErrors(t *testing.T) {
	ioErr := errors.New("simulated git/io failure")
	if _, err := evalAllowDeletionConfigDiff(nil, nil, false, ioErr, "diff"); !errors.Is(err, ioErr) {
		t.Fatalf("expected non-parse error to propagate, got %v", err)
	}
	if vs, err := evalAllowDeletionConfigDiff(nil, nil, false, &verifyParseError{err: ioErr}, "diff"); err != nil || len(vs) != 0 {
		t.Fatalf("generic YAML parse error should defer to verify_config_changed, got vs=%+v err=%v", vs, err)
	}
	if vs, err := evalAllowDeletionConfigDiff(nil, nil, true, &guardSectionError{err: ioErr}, "diff"); err != nil || len(vs) != 1 || vs[0].Type != ViolationGuardConfigChanged {
		t.Fatalf("guardSectionError should emit guard_config_changed, got vs=%+v err=%v", vs, err)
	}
}
