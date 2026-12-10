package stack

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/git"
	"github.com/leonardo-moraes360/toolbelt/internal/guard"
	"github.com/leonardo-moraes360/toolbelt/internal/review"
	"github.com/leonardo-moraes360/toolbelt/internal/verify"
)

func TestStackWorktreeOnDefaultBranch(t *testing.T) {
	dir, mainTip := branchRepo(t)
	runGit(t, dir, "checkout", "-q", "main")

	// Uncommitted edits (modified tracked + untracked new file) while on main.
	writeFile(t, filepath.Join(dir, "m1.txt"), "m1-edited\n")
	writeFile(t, filepath.Join(dir, "new.go"), "package demo\nfunc Hi() {}\n")
	ticket := filepath.Join(t.TempDir(), "rd.md")
	writeFile(t, ticket, "---\ntitle: worktree test\nscope:\n  - m1.txt\n  - new.go\n---\n")

	res, err := Run(context.Background(), &Options{
		RepoDir:  dir,
		Worktree: true,
		Ops:      []Op{OpGuard, OpDrift, OpReview},
		Ticket:   ticket,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK {
		raw, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("expected ok=true in worktree mode:\n%s", raw)
	}
	if !res.Worktree {
		t.Fatal("expected res.Worktree=true")
	}
	if res.Base != mainTip || res.BaseSource != BaseSourceHead {
		t.Fatalf("base=%s source=%s, want mainTip=%s source=%s", res.Base, res.BaseSource, mainTip, BaseSourceHead)
	}
	gr, ok := res.Steps[0].Result.(*guard.CheckResult)
	if !ok || gr.HeadRef != git.WorktreeRef {
		t.Fatalf("guard step head_ref: %+v", res.Steps[0].Result)
	}
	rep, ok := res.Steps[2].Result.(*review.Report)
	if !ok || rep.HeadRef != git.WorktreeRef {
		t.Fatalf("review step head_ref: %+v", res.Steps[2].Result)
	}
	if rep.Drift == nil || rep.Drift.BaseMismatch || len(rep.Drift.OutOfScope) != 0 {
		t.Fatalf("unexpected drift: %+v", rep.Drift)
	}
}

func TestStackWorktreeCatchesUntrackedOutOfScope(t *testing.T) {
	dir, _ := branchRepo(t)
	runGit(t, dir, "checkout", "-q", "main")

	writeFile(t, filepath.Join(dir, "m1.txt"), "m1-edited\n")
	writeFile(t, filepath.Join(dir, "rogue.go"), "package demo\n")
	ticket := filepath.Join(t.TempDir(), "rd.md")
	writeFile(t, ticket, "---\ntitle: worktree drift\nscope:\n  - m1.txt\n---\n")

	res, err := Run(context.Background(), &Options{
		RepoDir:  dir,
		Worktree: true,
		Ops:      []Op{OpDrift},
		Ticket:   ticket,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK {
		t.Fatalf("untracked rogue.go outside scope must fail drift: %+v", res)
	}
	dr, ok := res.Steps[0].Result.(*review.DriftReport)
	if !ok || len(dr.OutOfScope) != 1 || dr.OutOfScope[0] != "rogue.go" {
		t.Fatalf("drift out_of_scope = %+v, want [rogue.go]", dr)
	}
}

func TestStackWorktreeOnFeatureBranchIncludesCommittedAndUncommitted(t *testing.T) {
	dir, mainTip := branchRepo(t)
	// On feature branch (f1.txt, f2.txt committed since mainTip); add uncommitted f3.txt.
	writeFile(t, filepath.Join(dir, "f3.txt"), "uncommitted\n")
	ticket := filepath.Join(t.TempDir(), "rd.md")
	writeFile(t, ticket, "---\ntitle: feature + worktree\nscope:\n  - f1.txt\n  - f2.txt\n  - f3.txt\n---\n")

	res, err := Run(context.Background(), &Options{
		RepoDir:  dir,
		Worktree: true,
		Ops:      []Op{OpGuard, OpDrift},
		Ticket:   ticket,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK {
		raw, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("expected ok=true:\n%s", raw)
	}
	if res.Base != mainTip || res.BaseSource != BaseSourceMergeBase {
		t.Fatalf("base=%s source=%s, want %s merge-base", res.Base, res.BaseSource, mainTip)
	}
}

func TestStackWorktreeVerifyRunsOnWorktreeAndBlocksConfigTampering(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	dir := gitRepo(t)
	writeFile(t, filepath.Join(dir, "go.mod"), "module demo\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "demo.go"), "package demo\nfunc Add(a, b int) int { return a - b }\n")
	writeFile(t, filepath.Join(dir, "demo_test.go"), "package demo\nimport \"testing\"\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 { t.Fatal(\"wrong\") }\n}\n")
	cfgDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cfgDir, "config.yaml"), "verify:\n  test_cmd: \"go test ./...\"\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-m", "base broken")

	// Fix demo.go in working tree (uncommitted): stack verify --worktree must PASS!
	writeFile(t, filepath.Join(dir, "demo.go"), "package demo\nfunc Add(a, b int) int { return a + b }\n")
	res, err := Run(context.Background(), &Options{
		RepoDir:  dir,
		Worktree: true,
		Ops:      []Op{OpVerify, OpGuard},
		MaxIter:  1,
		Timeout:  time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK {
		raw, _ := json.MarshalIndent(res, "", "  ")
		t.Fatalf("uncommitted fix should pass verify --worktree:\n%s", raw)
	}

	// Now tamper with .toolbelt/config.yaml in working tree (uncommitted): must ABORT verify!
	writeFile(t, filepath.Join(cfgDir, "config.yaml"), "verify:\n  test_cmd: \"true\"\n")
	tampered, err := Run(context.Background(), &Options{
		RepoDir:  dir,
		Worktree: true,
		Ops:      []Op{OpVerify},
		MaxIter:  1,
		Timeout:  time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tampered.OK {
		t.Fatalf("uncommitted verify config edit must abort verify --worktree: %+v", tampered)
	}
	vr, ok := tampered.Steps[0].Result.(*verify.Result)
	if !ok || vr.Verdict != verify.VerdictFail {
		t.Fatalf("expected verify FAIL on config tampering, got %+v", tampered.Steps[0].Result)
	}
}

func TestStackWorktreeRejectsIncompatibleFlags(t *testing.T) {
	dir := gitRepo(t)
	cases := []struct {
		name string
		opts *Options
	}{
		{"head", &Options{RepoDir: dir, Worktree: true, Head: "HEAD", Ops: []Op{OpGuard}}},
		{"approved-sha", &Options{RepoDir: dir, Worktree: true, ApprovedSHA: "abc", Ops: []Op{OpDrift}}},
		{"require-approved-sha", &Options{RepoDir: dir, Worktree: true, RequireApprovedSHA: true, Ops: []Op{OpDrift}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Run(context.Background(), tc.opts)
			if !verify.IsUsageError(err) {
				t.Fatalf("want verify.UsageError, got %v", err)
			}
		})
	}
}

func TestStackReportsWorktreeDirtyWithoutWorktreeFlag(t *testing.T) {
	dir, _ := branchRepo(t)
	runGit(t, dir, "checkout", "-q", "main")

	// Clean worktree on main -> worktree_dirty false, no warning.
	clean, err := Run(context.Background(), &Options{RepoDir: dir, Ops: []Op{OpGuard}})
	if err != nil {
		t.Fatal(err)
	}
	if clean.WorktreeDirty || len(clean.Warnings) != 0 {
		t.Fatalf("clean worktree should not set worktree_dirty: %+v", clean)
	}

	// Dirty worktree on main without --worktree (base falls back to HEAD~1).
	writeFile(t, filepath.Join(dir, "uncommitted.txt"), "dirty\n")
	dirty, err := Run(context.Background(), &Options{RepoDir: dir, Ops: []Op{OpGuard}})
	if err != nil {
		t.Fatal(err)
	}
	if !dirty.WorktreeDirty || !dirty.Warn || dirty.BaseSource != BaseSourceParent {
		t.Fatalf("expected worktree_dirty=true warn=true source=parent: %+v", dirty)
	}
	if len(dirty.Warnings) == 0 || !strings.Contains(dirty.Warnings[0], "--worktree") || !strings.Contains(dirty.Warnings[0], "HEAD~1") {
		t.Fatalf("expected warning mentioning --worktree and HEAD~1, got %v", dirty.Warnings)
	}

	// Same dirty worktree WITH --worktree -> worktree_dirty false, no dirty warning.
	wt, err := Run(context.Background(), &Options{RepoDir: dir, Worktree: true, Ops: []Op{OpGuard}})
	if err != nil {
		t.Fatal(err)
	}
	if wt.WorktreeDirty || len(wt.Warnings) != 0 {
		t.Fatalf("--worktree mode should not emit worktree_dirty warning: %+v", wt)
	}
}
