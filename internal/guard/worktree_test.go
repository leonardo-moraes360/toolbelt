package guard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiffOnlyTestSkip_DirectoryMoveNoFalsePositives(t *testing.T) {
	dir := setupRepo(t)
	_ = os.MkdirAll(filepath.Join(dir, "server-go"), 0o755)
	goFile := "package x\nimport \"testing\"\nfunc TestOld(t *testing.T) {\n\tt.Skip(\"pre-existing\")\n}\n"
	jsFile := "it.skip(\"pre-existing\", () => {});\n"
	_ = os.WriteFile(filepath.Join(dir, "server-go", "a_test.go"), []byte(goFile), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "server-go", "a.test.ts"), []byte(jsFile), 0o644)
	base := commitAll(t, dir, "base")

	gitMv(t, dir, "server-go", "server")
	head := commitAll(t, dir, "move server-go to server")

	res, err := NewChecker(dir).Check(base, head)
	if err != nil {
		t.Fatal(err)
	}
	if hasViolationType(res, ViolationTestDeletion) {
		t.Fatalf("directory move must not report test_deletion: %+v", res.Violations)
	}
	if hasViolationType(res, ViolationTestSkip) {
		t.Fatalf("pre-existing skips in moved files must not report test_skip: %+v", res.Violations)
	}
}

func TestDiffOnlyTestSkip_PreExistingIgnoredNewFlagged(t *testing.T) {
	dir := setupRepo(t)
	initial := strings.Join([]string{
		`package x`,
		`import "testing"`,
		`// old comment`,
		`func TestOld(t *testing.T) {`,
		`	t.Skip("pre-existing env skip")`,
		`}`,
		`func TestTwo(t *testing.T) {`,
		`	_ = 1`,
		`}`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(initial), 0o644)
	base := commitAll(t, dir, "base")

	// 1) Strip comment and edit unrelated test -> zero test_skip.
	stripped := strings.Join([]string{
		`package x`,
		`import "testing"`,
		`func TestOld(t *testing.T) {`,
		`	t.Skip("pre-existing env skip")`,
		`}`,
		`func TestTwo(t *testing.T) {`,
		`	_ = 2`,
		`}`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(stripped), 0o644)
	head1 := commitAll(t, dir, "strip comment")

	res1, err := NewChecker(dir).Check(base, head1)
	if err != nil {
		t.Fatal(err)
	}
	if hasViolationType(res1, ViolationTestSkip) {
		t.Fatalf("untouched pre-existing t.Skip must not be flagged: %+v", res1.Violations)
	}

	// 2) Add a brand-new t.Skip() in TestTwo -> ONLY line 7 flagged, not line 4.
	withNewSkip := strings.Join([]string{
		`package x`,
		`import "testing"`,
		`func TestOld(t *testing.T) {`,
		`	t.Skip("pre-existing env skip")`,
		`}`,
		`func TestTwo(t *testing.T) {`,
		`	t.Skip("cheat")`,
		`}`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(withNewSkip), 0o644)
	head2 := commitAll(t, dir, "add new skip")

	res2, err := NewChecker(dir).Check(base, head2)
	if err != nil {
		t.Fatal(err)
	}
	var skipLines []int
	for _, v := range res2.Violations {
		if v.Type == ViolationTestSkip {
			skipLines = append(skipLines, v.Line)
		}
	}
	if len(skipLines) != 1 || skipLines[0] != 7 {
		t.Fatalf("want exactly 1 test_skip on line 7, got lines %v in %+v", skipLines, res2.Violations)
	}
}

func TestDiffOnlyTestSkip_JSPreExistingIgnoredNewFlagged(t *testing.T) {
	dir := setupRepo(t)
	initial := strings.Join([]string{
		`describe.skip("legacy", () => {});`,
		`it("real", () => {`,
		`  expect(1).toBe(2);`,
		`});`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "app.test.ts"), []byte(initial), 0o644)
	base := commitAll(t, dir, "base")

	edited := strings.Join([]string{
		`describe.skip("legacy", () => {});`,
		`it("real", () => {`,
		`  expect(2).toBe(2);`,
		`});`,
		`it.skip("new skip", () => {});`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "app.test.ts"), []byte(edited), 0o644)
	head := commitAll(t, dir, "add new js skip")

	res, err := NewChecker(dir).Check(base, head)
	if err != nil {
		t.Fatal(err)
	}
	var skipLines []int
	for _, v := range res.Violations {
		if v.Type == ViolationTestSkip {
			skipLines = append(skipLines, v.Line)
		}
	}
	if len(skipLines) != 1 || skipLines[0] != 5 {
		t.Fatalf("want exactly 1 JS test_skip on line 5, got %v in %+v", skipLines, res.Violations)
	}
}

func TestDiffOnlyTestSkip_CraftedDiffStringCannotSpoofHunkParser(t *testing.T) {
	dir := setupRepo(t)
	_ = os.WriteFile(filepath.Join(dir, "a_test.go"), []byte("package x\n"), 0o644)
	base := commitAll(t, dir, "base")

	crafted := strings.Join([]string{
		`package x`,
		`import "testing"`,
		`var decoy = ` + "`\n+++ b/other.go\n@@ -0,0 +1,1 @@\n`",
		`func TestCheat(t *testing.T) {`,
		`	_ = decoy`,
		`	t.Skip("sneaky")`,
		`}`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(crafted), 0o644)
	head := commitAll(t, dir, "crafted")

	res, err := NewChecker(dir).Check(base, head)
	if err != nil {
		t.Fatal(err)
	}
	if !hasViolation(res, ViolationTestSkip, "a_test.go") {
		t.Fatalf("crafted diff header inside string literal must not suppress test_skip: %+v", res.Violations)
	}
}

func TestEnvSkipAnnotationGoAndJS(t *testing.T) {
	dir := setupRepo(t)
	_ = os.WriteFile(filepath.Join(dir, "a_test.go"), []byte("package x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "a.test.ts"), []byte("export {};\n"), 0o644)
	base := commitAll(t, dir, "base")

	goContent := strings.Join([]string{
		`package x`,
		`import "testing"`,
		`func TestA(t *testing.T) {`,
		`	t.Skip("no landlock") // tb:env-skip: requires landlock`,
		`}`,
		`func TestB(t *testing.T) {`,
		`	// tb:env-skip`,
		`	t.Skip("no chromium")`,
		`}`,
		`func TestCheatString(t *testing.T) {`,
		`	t.Skip("// tb:env-skip")`,
		`}`,
	}, "\n") + "\n"
	jsContent := strings.Join([]string{
		`it.skip("needs browser", () => {}); // tb:env-skip`,
		`// tb:env-skip: missing binary`,
		`test.skip("needs tool", () => {});`,
		`it.skip("// tb:env-skip", () => {});`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(goContent), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "a.test.ts"), []byte(jsContent), 0o644)
	head := commitAll(t, dir, "env skips")

	res, err := NewChecker(dir).Check(base, head)
	if err != nil {
		t.Fatal(err)
	}
	var goLines, jsLines []int
	for _, v := range res.Violations {
		if v.Type != ViolationTestSkip {
			continue
		}
		switch v.File {
		case "a_test.go":
			goLines = append(goLines, v.Line)
		case "a.test.ts":
			jsLines = append(jsLines, v.Line)
		}
	}
	if len(goLines) != 1 || goLines[0] != 11 {
		t.Fatalf("Go env-skip: want only line 11 (string literal decoy), got %v in %+v", goLines, res.Violations)
	}
	if len(jsLines) != 1 || jsLines[0] != 4 {
		t.Fatalf("JS env-skip: want only line 4 (string literal decoy), got %v in %+v", jsLines, res.Violations)
	}
}

func TestCheckWorktree_StagedUnstagedAndUntracked(t *testing.T) {
	dir := setupRepo(t)
	_ = os.MkdirAll(filepath.Join(dir, "tests", "hidden"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "tests", "hidden", "h.go"), []byte("package h\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "keep_test.go"), []byte("package x\nimport \"testing\"\nfunc TestOld(t *testing.T) { t.Skip(\"old\") }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "del_test.go"), []byte("package x\n"), 0o644)
	base := commitAll(t, dir, "base")

	// Clean worktree against HEAD -> zero violations.
	cleanRes, err := NewChecker(dir).CheckWorktree("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if cleanRes.BaseRef != base || cleanRes.HeadRef != WorktreeRef || len(cleanRes.Violations) != 0 {
		t.Fatalf("clean worktree: got %+v", cleanRes)
	}

	// 1) Unstaged deletion of test file -> test_deletion.
	_ = os.Remove(filepath.Join(dir, "del_test.go"))
	// 2) Staged edit to keep_test.go adding a NEW t.Skip (old one must not fire).
	editedKeep := "package x\nimport \"testing\"\nfunc TestOld(t *testing.T) { t.Skip(\"old\") }\nfunc TestNew(t *testing.T) { t.Skip(\"new\") }\n"
	_ = os.WriteFile(filepath.Join(dir, "keep_test.go"), []byte(editedKeep), 0o644)
	cmd := exec.Command("git", "add", "keep_test.go")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	// 3) Untracked file inside protected path -> protected_path.
	_ = os.WriteFile(filepath.Join(dir, "tests", "hidden", "new.go"), []byte("package h\n"), 0o644)
	// 4) Untracked new test file with skip -> test_skip.
	_ = os.WriteFile(filepath.Join(dir, "brand_new_test.go"), []byte("package x\nimport \"testing\"\nfunc TestU(t *testing.T) { t.Skip(\"u\") }\n"), 0o644)

	res, err := NewChecker(dir).CheckWorktree("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	assertWorktreeMixedViolations(t, res)
}

func assertWorktreeMixedViolations(t *testing.T, res *CheckResult) {
	t.Helper()
	if res.HeadRef != WorktreeRef {
		t.Fatalf("head_ref = %q, want %q", res.HeadRef, WorktreeRef)
	}
	want := []struct {
		typ  ViolationType
		file string
	}{
		{ViolationTestDeletion, "del_test.go"},
		{ViolationProtectedPath, "tests/hidden/new.go"},
		{ViolationTestSkip, "brand_new_test.go"},
	}
	for _, w := range want {
		if !hasViolation(res, w.typ, w.file) {
			t.Fatalf("expected %s for %s: %+v", w.typ, w.file, res.Violations)
		}
	}
	var keepSkipLines []int
	for _, v := range res.Violations {
		if v.Type == ViolationTestSkip && v.File == "keep_test.go" {
			keepSkipLines = append(keepSkipLines, v.Line)
		}
	}
	if len(keepSkipLines) != 1 || keepSkipLines[0] != 4 {
		t.Fatalf("expected only newly added skip on line 4 of keep_test.go, got %v in %+v", keepSkipLines, res.Violations)
	}
}

func TestCheckWorktree_AntiCheatBaseAnchored(t *testing.T) {
	dir := setupRepo(t)
	_ = os.MkdirAll(filepath.Join(dir, "lib"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "lib", "secret.go"), []byte("package lib\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, ".toolbelt"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".toolbelt", "guard.yaml"), []byte("protected_paths:\n  - lib/secret.go\n"), 0o644)
	writeRepoConfig(t, dir, baseVerifyCfg)
	_ = commitAll(t, dir, "base")

	// Uncommitted tampering: clear guard.yaml, edit lib/secret.go, weaken verify.test_cmd.
	_ = os.WriteFile(filepath.Join(dir, ".toolbelt", "guard.yaml"), []byte("protected_paths: []\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "lib", "secret.go"), []byte("package lib\n// pwned\n"), 0o644)
	writeRepoConfig(t, dir, "version: 1\nverify:\n  test_cmd: \"true\"\n  lint_cmd: go vet ./...\n")

	res, err := NewChecker(dir).CheckWorktree("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if !hasViolation(res, ViolationProtectedPath, ".toolbelt/guard.yaml") {
		t.Fatalf("uncommitted guard.yaml edit must violate: %+v", res.Violations)
	}
	if !hasViolation(res, ViolationProtectedPath, "lib/secret.go") {
		t.Fatalf("base guard.yaml protection must still hold over uncommitted edits: %+v", res.Violations)
	}
	if !hasViolation(res, ViolationVerifyConfigChanged, ".toolbelt/config.yaml") {
		t.Fatalf("uncommitted verify config edit must trigger verify_config_changed: %+v", res.Violations)
	}
}

func TestCheckWorktree_MalformedAndSymlinkVerifyConfigFailClosed(t *testing.T) {
	dir := setupRepo(t)
	writeRepoConfig(t, dir, baseVerifyCfg)
	_ = commitAll(t, dir, "base")

	// Malformed YAML in worktree -> verify_config_changed (error).
	writeRepoConfig(t, dir, "verify: [unclosed\n")
	res, err := NewChecker(dir).CheckWorktree("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if !hasViolation(res, ViolationVerifyConfigChanged, ".toolbelt/config.yaml") {
		t.Fatalf("malformed worktree config must fail closed: %+v", res.Violations)
	}

	// Symlink in worktree -> verify_config_changed (error).
	_ = os.WriteFile(filepath.Join(dir, "alt.yaml"), []byte(baseVerifyCfg), 0o644)
	writeRepoConfigLink(t, dir, "../alt.yaml")
	res, err = NewChecker(dir).CheckWorktree("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if !hasViolation(res, ViolationVerifyConfigChanged, ".toolbelt/config.yaml") {
		t.Fatalf("symlinked worktree config must fail closed: %+v", res.Violations)
	}
}
