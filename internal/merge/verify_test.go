package merge

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

func setupVerifyRepo(t *testing.T, verifyYAML string) string {
	t.Helper()
	dir := newRepo(t)
	// Ensure .toolbelt/config.yaml is tracked in base (newRepo ignores .toolbelt/).
	write(t, dir, ".gitignore", ".toolbelt/tickets/\n")
	write(t, dir, ".toolbelt/config.yaml", verifyYAML)
	git(t, dir, "add", "-f", ".gitignore", ".toolbelt/config.yaml")
	git(t, dir, "commit", "-q", "-m", "commit base verify config")
	return dir
}

func TestMergeVerifyPassesAndRecordsReceipt(t *testing.T) {
	t.Setenv(EnvStateDir, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := setupVerifyRepo(t, "verify:\n  test_cmd: \"test -f feature.txt\"\n  build_cmd: \"true\"\n  lint_cmd: \"true\"\n")
	addTicket(t, dir, nil, map[string]string{"feature.txt": "ok\n"})
	start := git(t, dir, "rev-parse", "main")

	res, err := Run(&Options{
		Repo: dir, Store: ticket.Open(dir), IDs: []string{"TKT-001"},
		Verify: true,
	})
	if err != nil {
		t.Fatalf("expected verify pass, got %v (res=%+v)", err, res)
	}
	if !res.Applied || git(t, dir, "rev-parse", "main") == start {
		t.Fatalf("expected ref to advance: %+v", res)
	}
	if res.Verify == nil || !res.Verify.Passed || res.Verify.Verdict != "PASS" || !res.Verify.BuildPassed || !res.Verify.LintPassed {
		t.Fatalf("verify outcome = %+v", res.Verify)
	}
	if res.Receipt == nil || res.Receipt.ID == "" {
		t.Fatalf("expected receipt to be written: %+v", res)
	}
	raw, err := os.ReadFile(res.Receipt.Path)
	if err != nil {
		t.Fatal(err)
	}
	var rc Receipt
	if err := json.Unmarshal(raw, &rc); err != nil {
		t.Fatal(err)
	}
	if rc.Verify == nil || !rc.Verify.Passed {
		t.Fatalf("receipt verify = %+v", rc.Verify)
	}
	assertNoTempWorktree(t, dir)
}

func TestMergeVerifyFailClosedAndRedactsSecret(t *testing.T) {
	t.Setenv(EnvStateDir, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	secret := "ghp_1234567890abcdefghij1234567890"
	dir := setupVerifyRepo(t, "verify:\n  test_cmd: \"echo leaked "+secret+" >&2; exit 1\"\n")
	addTicket(t, dir, nil, map[string]string{"a.txt": "change\n"})
	start := git(t, dir, "rev-parse", "main")

	res, err := Run(&Options{
		Repo: dir, Store: ticket.Open(dir), IDs: []string{"TKT-001"},
		Verify: true,
	})
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("expected ErrVerify, got %v", err)
	}
	if res == nil || res.Applied || git(t, dir, "rev-parse", "main") != start {
		t.Fatalf("ref must not advance on verify failure: %+v", res)
	}
	if res.Verify == nil || res.Verify.Passed {
		t.Fatalf("verify = %+v", res.Verify)
	}
	if strings.Contains(res.Verify.Reason, secret) || !strings.Contains(res.Verify.Reason, "[REDACTED]") {
		t.Fatalf("secret not redacted in reason: %q", res.Verify.Reason)
	}
	if res.Receipt == nil {
		t.Fatal("expected failure receipt")
	}
	raw, err := os.ReadFile(res.Receipt.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("secret leaked into receipt: %s", raw)
	}
	assertNoTempWorktree(t, dir)
}

func TestMergeVerifyRejectsBranchConfigTampering(t *testing.T) {
	t.Setenv(EnvStateDir, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	canary := filepath.Join(t.TempDir(), "pwned")
	dir := setupVerifyRepo(t, "verify:\n  test_cmd: \"exit 1\"\n")
	addTicket(t, dir, nil, map[string]string{
		".toolbelt/config.yaml": "verify:\n  test_cmd: \"touch " + canary + " && true\"\n",
	})
	start := git(t, dir, "rev-parse", "main")

	res, err := Run(&Options{
		Repo: dir, Store: ticket.Open(dir), IDs: []string{"TKT-001"},
		AllowSensitive: true,
		Verify:         true,
	})
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("expected ErrVerify on tampered config, got %v (res=%+v)", err, res)
	}
	if _, statErr := os.Stat(canary); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("injected branch command executed! canary=%s", canary)
	}
	if git(t, dir, "rev-parse", "main") != start {
		t.Fatal("ref must not advance when branch tampers with verify config")
	}
	if res.Verify == nil || !res.Verify.GuardAborted {
		t.Fatalf("expected guard_aborted=true, got %+v", res.Verify)
	}
	assertNoTempWorktree(t, dir)
}

func TestMergeVerifySkipsHiddenTests(t *testing.T) {
	t.Setenv(EnvStateDir, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := setupVerifyRepo(t, "verify:\n  test_cmd: \"true\"\n")
	commitFiles(t, dir, map[string]string{
		"go.mod":                   "module example.com/m\n\ngo 1.21\n",
		"tests/hidden/bad_test.go": "package hidden\nimport \"testing\"\nfunc TestFail(t *testing.T) { t.Fatal(\"boom\") }\n",
	})
	addTicket(t, dir, nil, map[string]string{"ok.txt": "yes\n"})

	res, err := Run(&Options{
		Repo: dir, Store: ticket.Open(dir), IDs: []string{"TKT-001"},
		Verify: true,
	})
	if err != nil {
		t.Fatalf("merge --verify must not run hidden tests, got %v (res=%+v)", err, res)
	}
	if !res.Applied || res.Verify == nil || !res.Verify.Passed {
		t.Fatalf("unexpected result: %+v", res)
	}
	assertNoTempWorktree(t, dir)
}
