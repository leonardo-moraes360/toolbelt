package stack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

func TestValidateOptionsRuler(t *testing.T) {
	for ruler, wantUsage := range map[string]bool{
		"":                      false,
		"tests":                 false,
		"visual":                false,
		"tests,visual":          false,
		"tests,coverage,visual": false,
		"foo":                   true,
	} {
		err := validateOptions(&Options{Ops: []Op{OpVerify}, Ruler: ruler})
		if got := verify.IsUsageError(err); got != wantUsage {
			t.Fatalf("ruler %q: usage error=%v want %v (%v)", ruler, got, wantUsage, err)
		}
	}
}

func TestVerifyOverridesFromOptions(t *testing.T) {
	o := verifyOverrides(&Options{
		TestCmd: "t", TypecheckCmd: "", TypecheckCmdSet: true, NoLint: true,
		Checks: []config.VerifyCheck{{Name: "a", Cmd: "true"}}, SkipChecks: []string{"b"}, NoChecks: true,
	})
	if !o.TestCmd.Set || o.HiddenTestCmd.Set || !o.TypecheckCmd.Set || o.TypecheckCmd.Cmd != "" || !o.NoLint ||
		len(o.Checks) != 1 || len(o.SkipChecks) != 1 || !o.NoChecks {
		t.Fatalf("overrides=%+v", o)
	}
}

func TestCoverageOptions(t *testing.T) {
	v := 90.0
	o := verifyOverrides(&Options{CoverageCmd: "cov", CoverageCmdSet: true, CoveragePattern: `(\d+)`, CoveragePatternSet: true, MinCoverage: &v})
	if o.CoverageCmd != (verify.CmdOverride{Cmd: "cov", Set: true}) || !o.CoveragePattern.Set || o.MinCoverage == nil || *o.MinCoverage != 90 {
		t.Fatalf("overrides=%+v", o)
	}
	if err := validateOptions(&Options{Ops: []Op{OpVerify}, Ruler: "tests,coverage"}); err != nil {
		t.Fatal(err)
	}
	bad := 101.0
	for _, opts := range []*Options{
		{Ops: []Op{OpVerify}, CoveragePattern: "nogroup", CoveragePatternSet: true},
		{Ops: []Op{OpVerify}, MinCoverage: &bad},
	} {
		if err := validateOptions(opts); !verify.IsUsageError(err) {
			t.Fatalf("opts=%+v: err=%v, want usage error", opts, err)
		}
	}
}

func TestStackVerifyVisualOptInAndTamperFailClosed(t *testing.T) {
	dir := gitRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tbDir, "determinism.yaml"), "version: 1\ndpr: 2\ntimezone: UTC\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-m", "base determinism")
	baseSHA := revParse(t, dir, "HEAD")

	binDir := t.TempDir()
	for _, tool := range []string{"git", "sh", "true"} {
		for _, sysDir := range []string{"/usr/bin", "/bin", "/usr/local/bin"} {
			cand := filepath.Join(sysDir, tool)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				_ = os.Symlink(cand, filepath.Join(binDir, tool))
				break
			}
		}
	}
	t.Setenv("TB_BROWSER", "missing-browser-xyz")
	t.Setenv("PATH", binDir)

	// Clean base: tests,visual composes cleanly (tests PASS, visual SKIPPED(unavailable) -> ok: true).
	res, err := Run(context.Background(), &Options{
		RepoDir: dir, Base: baseSHA, Head: baseSHA,
		Ops: []Op{OpVerify}, Ruler: "tests,visual", TestCmd: "true", MaxIter: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || len(res.Steps) != 1 || !res.Steps[0].OK {
		t.Fatalf("expected stack tests,visual ok, got %+v", res)
	}

	// Uncommitted tamper of determinism.yaml fails closed inside tb stack verify --ruler tests,visual.
	writeFile(t, filepath.Join(tbDir, "determinism.yaml"), "version: 1\ndpr: 1\ntimezone: UTC\n")
	resTamper, err := Run(context.Background(), &Options{
		RepoDir: dir, Base: baseSHA, Worktree: true,
		Ops: []Op{OpVerify}, Ruler: "tests,visual", TestCmd: "true", MaxIter: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resTamper.OK || resTamper.Steps[0].OK || !strings.Contains(resTamper.Steps[0].Reason, "determinism.yaml") {
		t.Fatalf("tampered determinism must fail stack verify: %+v", resTamper)
	}
}
