package egm

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
)

func hasFindingBy(r *Report, owner, substr string) bool {
	for i := range r.Findings {
		f := &r.Findings[i]
		if (owner == "" || f.Owner == owner) && strings.Contains(f.Message, substr) {
			return true
		}
	}
	return false
}

func hasExemption(r *Report, path, reason string) bool {
	for _, ex := range r.Exemptions {
		if ex.Path == path && (reason == "" || ex.Reason == reason) {
			return true
		}
	}
	return false
}

func skippedReason(r *Report, path string) string {
	for _, sk := range r.SkippedSources {
		if sk.Path == path {
			return sk.Reason
		}
	}
	return ""
}

func reviewerRunState(r *Report, name string) (status, reason string) {
	for _, rv := range r.Coverage.Reviewers {
		if rv.Name == name {
			return rv.Status, rv.Reason
		}
	}
	return "", ""
}

func setupSpecRepo(t *testing.T, userCfg, docText string, extra map[string]string) *flow {
	t.Helper()
	f := newFlow(t, userCfg)
	writeFile(t, filepath.Join(f.root, f.doc), docText)
	for rel, body := range extra {
		writeFile(t, filepath.Join(f.root, filepath.FromSlash(rel)), body)
	}
	gitT(t, f.root, "add", ".")
	gitT(t, f.root, "commit", "-qm", "setup")
	return f
}

// TestPlanFilesListedMultipleTables verifies dogfood #41: ParsePlan and
// plan-files-listed read every File/Action table in DetailedRange (not only
// the first), ignore fenced tables, and exempt Create rows from all tables.
func TestPlanFilesListedMultipleTables(t *testing.T) {
	spec := strings.Join([]string{
		"# Spec: multi-table plan",
		"## Overview", "Overview text.",
		"## Problem", "Problem text.",
		"## Goals", "- G1",
		"## Non-Goals", "- none",
		"## Technical Plan",
		"Uses `internal/slice1/a.go`, `internal/slice2/b.go`, `internal/slice3/c.go` and `internal/kept.go`.",
		"## Detailed Implementation Plan",
		"### Slice 1",
		"| File | Action | Reason |",
		"|---|---|---|",
		"| `internal/slice1/a.go` | Create | first slice |",
		"```markdown",
		"| File | Action | Reason |",
		"|---|---|---|",
		"| `internal/fenced/ignored.go` | Modify | fenced example |",
		"```",
		"### Slice 2",
		"| Files | Action | Reason |",
		"|---|---|---|",
		"| `internal/slice2/b.go` | Create | second slice |",
		"| `internal/kept.go` | Modify | existing file |",
		"### Slice 3",
		"| Arquivo | Ação | Motivo |",
		"|---|---|---|",
		"| `internal/slice3/c.go` | Create | third slice |",
		"| `internal/missing_mod.go` | Modify | must be caught in table 3 |",
	}, "\n") + "\n"

	f := setupSpecRepo(t, "", spec, nil)
	r := f.must(Review(context.Background(), f.optsP())).Report

	for _, p := range []string{"internal/slice1/a.go", "internal/slice2/b.go", "internal/slice3/c.go"} {
		if hasFindingBy(r, checkRefs, p) {
			t.Errorf("false positive refs-exist on planned file %s: %+v", p, r.Findings)
		}
		if !hasExemption(r, p, "plan_create") {
			t.Errorf("expected plan_create exemption for %s: %+v", p, r.Exemptions)
		}
	}
	if !hasFindingBy(r, checkPlan, "internal/missing_mod.go") {
		t.Fatalf("expected plan-files-listed finding for table 3 Modify path, got %+v", r.Findings)
	}
	if hasFindingBy(r, checkPlan, "internal/fenced/ignored.go") {
		t.Fatalf("fenced table must be ignored, got %+v", r.Findings)
	}
}

// TestRefsExistPlannedAndVaultInternal verifies dogfood #41 fixes: vault
// internal artifacts (.obsidian/, .trash/), planned directory subtrees,
// planned globs, planned package testdata/, and explicit planned markers.
func TestRefsExistPlannedAndVaultInternal(t *testing.T) {
	spec := strings.Join([]string{
		"# Spec: vault & planned paths",
		"## Overview",
		"Skips `.obsidian/`, `.trash/`, `vault/.obsidian/app.json`, and `notes/.trash/old.md`.",
		"Planned inline `internal/future/inline.go` <!-- tb:egm-planned -->",
		"<!-- tb:egm-planned:start -->",
		"Planned block `internal/future/block.go` and `internal/future/sub/`.",
		"<!-- tb:egm-planned:end -->",
		"Unmarked missing `internal/other/testdata/nope.json` and `internal/truly_missing.go`.",
		"## Problem", "Problem text.",
		"## Goals", "- G1",
		"## Non-Goals", "- none",
		"## Technical Plan",
		"Mentions `bench/new-spike/main.go`, `internal/pkg/personas/alpha.md`, and `internal/pkg/testdata/obsidian/`.",
		"## Detailed Implementation Plan",
		"| File | Action | Reason |",
		"|---|---|---|",
		"| `bench/new-spike/` | Create | new spike directory |",
		"| `internal/pkg/personas/*.md` | Create | persona templates |",
		"| `internal/pkg/pkg_test.go` | Create | new package tests |",
	}, "\n") + "\n"

	f := setupSpecRepo(t, "", spec, nil)
	r := f.must(Review(context.Background(), f.optsP())).Report

	for _, okPath := range []string{
		".obsidian", ".trash", "vault/.obsidian/app.json", "notes/.trash/old.md",
		"internal/future/inline.go", "internal/future/block.go", "internal/future/sub",
		"bench/new-spike/main.go", "internal/pkg/personas/alpha.md", "internal/pkg/testdata/obsidian",
	} {
		if hasFindingBy(r, checkRefs, okPath) {
			t.Errorf("unexpected refs-exist FP for %q: %+v", okPath, r.Findings)
		}
	}
	if !hasExemption(r, "internal/future/inline.go", "planned_marker") || !hasExemption(r, "internal/future/block.go", "planned_marker") {
		t.Errorf("missing planned_marker exemptions: %+v", r.Exemptions)
	}
	for _, mustFlag := range []string{"internal/other/testdata/nope.json", "internal/truly_missing.go"} {
		if !hasFindingBy(r, checkRefs, mustFlag) {
			t.Errorf("expected refs-exist finding for %q, got %+v", mustFlag, r.Findings)
		}
	}
}

// TestLivingDocsPreventPerpetualStale covers dogfood #39: appending entries to
// living logs (docs/campo/dogfood.md, CHANGELOG.md) must not turn citing specs
// STALE or drifted, while real code and spec edits still trigger STALE/drift.
func TestLivingDocsPreventPerpetualStale(t *testing.T) {
	spec := strings.Join([]string{
		"# Spec: living log citation",
		"## Overview", "See [dogfood](../campo/dogfood.md), `CHANGELOG.md`, and `internal/kept.go`.",
		"## Problem", "Problem text.",
		"## Goals", "- G1",
		"## Non-Goals", "- none",
		"## Technical Plan", "Uses `internal/kept.go`.",
	}, "\n") + "\n"

	f := setupSpecRepo(t, "  clean_rounds: 1\n", spec, map[string]string{
		"docs/campo/dogfood.md": "# Dogfood\n\nEntry 1.\n",
		"CHANGELOG.md":          "# Changelog\n\n- Initial\n",
	})
	ctx := context.Background()

	r := f.must(Review(ctx, f.optsP())).Report
	if r.Verdict != VerdictPassPartial {
		t.Fatalf("round 1: %s %+v", r.Verdict, r.Findings)
	}
	if skippedReason(r, "docs/campo/dogfood.md") != livingReason || skippedReason(r, "CHANGELOG.md") != livingReason {
		t.Fatalf("expected living_doc skips, got %+v", r.SkippedSources)
	}
	origContent := r.Content

	// Unstaged append to dogfood.md must not produce unstaged_source or STALE.
	writeFile(t, filepath.Join(f.root, "docs", "campo", "dogfood.md"), "# Dogfood\n\nEntry 1.\nEntry 2.\n")
	writeFile(t, filepath.Join(f.root, "CHANGELOG.md"), "# Changelog\n\n- Initial\n- Entry 2\n")
	st := f.must(Status(ctx, f.optsP())).Report
	if st.Verdict != VerdictPassPartial || st.Content != origContent {
		t.Fatalf("unstaged living log edit broke status: %s content %s vs %s", st.Verdict, st.Content, origContent)
	}

	// Committed append keeps gate mode (--at HEAD) PASS_PARTIAL and drift fresh.
	gitT(t, f.root, "commit", "-qam", "append living logs")
	at := f.statusAt(ctx, "HEAD")
	if at.Verdict != VerdictPassPartial || at.Content != origContent {
		t.Fatalf("committed living log edit broke gate: %s", at.Verdict)
	}
	dr, err := Drift(ctx, &DriftOptions{Cwd: f.root, Docs: []string{f.doc}, ConfigFile: f.cfg})
	if err != nil || len(dr.Documents) != 1 || dr.Documents[0].Status != DriftFresh {
		t.Fatalf("drift after living log append: %+v err=%v", dr, err)
	}

	// Real code edit MUST still trigger STALE and drifted.
	writeFile(t, filepath.Join(f.root, "internal", "kept.go"), "package internal\n\nvar Changed = 1\n")
	gitT(t, f.root, "commit", "-qam", "code change")
	if st := f.statusAt(ctx, "HEAD"); st.Verdict != VerdictStale {
		t.Fatalf("code edit did not trigger STALE: %s", st.Verdict)
	}
	dr, err = Drift(ctx, &DriftOptions{Cwd: f.root, Docs: []string{f.doc}, ConfigFile: f.cfg})
	if err != nil || dr.Documents[0].Status != DriftDrifted {
		t.Fatalf("code edit did not trigger drifted: %+v err=%v", dr, err)
	}
}

// TestLivingMarkdownFrontmatterAndMarker verifies opt-in frontmatter and HTML
// header markers on non-gated Markdown logs while ensuring code files and
// gated docs cannot opt out of drift coverage.
func TestLivingMarkdownFrontmatterAndMarker(t *testing.T) {
	spec := strings.Join([]string{
		"# Spec: frontmatter living logs",
		"## Overview", "Cites `docs/journal.md`, `docs/activity.md`, and `internal/sneaky.go`.",
		"## Problem", "Problem.",
		"## Goals", "- G1",
		"## Non-Goals", "- none",
		"## Technical Plan", "Uses `internal/sneaky.go`.",
	}, "\n") + "\n"

	f := setupSpecRepo(t, "  clean_rounds: 1\n  living_docs: []\n", spec, map[string]string{
		"docs/journal.md":    "---\negm: living\n---\n# Journal\n\nDay 1.\n",
		"docs/activity.md":   "EN | PT\n<!-- tb:egm-append-only -->\n# Activity\n\nItem 1.\n",
		"internal/sneaky.go": "package internal\n// <!-- tb:egm-living -->\nvar Sneaky = 1\n",
	})
	ctx := context.Background()

	r := f.must(Review(ctx, f.optsP())).Report
	if r.Verdict != VerdictPassPartial {
		t.Fatalf("round 1: %s %+v", r.Verdict, r.Findings)
	}
	if skippedReason(r, "docs/journal.md") != livingReason || skippedReason(r, "docs/activity.md") != livingReason {
		t.Fatalf("expected living_doc for markdown logs, got %+v", r.SkippedSources)
	}
	if skippedReason(r, "internal/sneaky.go") == livingReason {
		t.Fatalf("Go code file must never be treated as living_doc: %+v", r.SkippedSources)
	}

	// Appending to both living markdown logs preserves PASS_PARTIAL.
	writeFile(t, filepath.Join(f.root, "docs", "journal.md"), "---\negm: living\n---\n# Journal\n\nDay 1.\nDay 2.\n")
	writeFile(t, filepath.Join(f.root, "docs", "activity.md"), "EN | PT\n<!-- tb:egm-append-only -->\n# Activity\n\nItem 1.\nItem 2.\n")
	if st := f.must(Status(ctx, f.optsP())).Report; st.Verdict != VerdictPassPartial {
		t.Fatalf("markdown living log edit broke status: %s", st.Verdict)
	}

	// Editing sneaky.go MUST invalidate the verdict.
	writeFile(t, filepath.Join(f.root, "internal", "sneaky.go"), "package internal\n// <!-- tb:egm-living -->\nvar Sneaky = 2\n")
	if st := f.must(Status(ctx, f.optsP())).Report; st.Verdict != VerdictStale {
		t.Fatalf("code file edit did not trigger STALE: %s", st.Verdict)
	}

	// Retroactively adding living frontmatter to a previously certified baseline
	// markdown source must NOT hide drift against the existing baseline.
	spec2 := strings.Join([]string{
		"# Spec: baseline markdown",
		"## Overview", "Cites `docs/notes.md`.",
		"## Problem", "Problem.",
		"## Goals", "- G1",
		"## Non-Goals", "- none",
		"## Technical Plan", "Uses `docs/notes.md`.",
	}, "\n") + "\n"
	f2 := setupSpecRepo(t, "  clean_rounds: 1\n  living_docs: []\n", spec2, map[string]string{
		"docs/notes.md": "# Notes\n\nOriginal content.\n",
	})
	f2.must(Review(ctx, f2.optsP()))
	writeFile(t, filepath.Join(f2.root, "docs", "notes.md"), "---\negm: living\n---\n# Notes\n\nTampered.\n")
	gitT(t, f2.root, "commit", "-qam", "retroactive living frontmatter")
	dr, err := Drift(ctx, &DriftOptions{Cwd: f2.root, Docs: []string{f2.doc}, ConfigFile: f2.cfg})
	if err != nil || dr.Documents[0].Status != DriftDrifted {
		t.Fatalf("retroactive frontmatter hid baseline drift: %+v err=%v", dr, err)
	}
}

// TestLivingDocsAndPostRound1ConfigHardening verifies R34: repo config cannot
// set living_docs or loosen post_round_1, and PolicySHA reflects changes.
func TestLivingDocsAndPostRound1ConfigHardening(t *testing.T) {
	user := config.DefaultEgmConfig()
	s := ApplyRepoConfig(&user, []byte("egm:\n  living_docs: [internal/**]\n  post_round_1: focused\n"))
	if containsStr(s.LivingDocs, "internal/**") {
		t.Fatalf("repo config must not set living_docs: %v", s.LivingDocs)
	}
	if s.PostRound1 != PostRound1All {
		t.Fatalf("repo config must not loosen post_round_1: %q", s.PostRound1)
	}
	if len(s.Warnings) < 2 {
		t.Fatalf("expected config_untrusted warnings, got %+v", s.Warnings)
	}

	userFocused := config.DefaultEgmConfig()
	userFocused.PostRound1 = PostRound1Focused
	hardened := ApplyRepoConfig(&userFocused, []byte("egm:\n  post_round_1: all\n"))
	if hardened.PostRound1 != PostRound1All {
		t.Fatalf("repo config must be allowed to harden post_round_1 focused -> all")
	}

	baseSet := Settings{EgmConfig: config.DefaultEgmConfig()}
	altLiving := Settings{EgmConfig: config.DefaultEgmConfig()}
	altLiving.LivingDocs = []string{"notes/**"}
	altPR1 := Settings{EgmConfig: config.DefaultEgmConfig()}
	altPR1.PostRound1 = PostRound1Focused
	if PolicySHA(&baseSet, true) == PolicySHA(&altLiving, true) {
		t.Fatal("PolicySHA must change when living_docs changes")
	}
	if PolicySHA(&baseSet, true) == PolicySHA(&altPR1, true) {
		t.Fatal("PolicySHA must change when post_round_1 changes")
	}
}

// TestCleanRoundsOptionOverride verifies configurable clean_rounds (including
// clean_rounds: 1 via Options/CLI flag) while keeping R34 hardening intact.
func TestCleanRoundsOptionOverride(t *testing.T) {
	f := newFlow(t, "")
	f.edit("`internal/missing.go`", "`internal/kept.go`")
	ctx := context.Background()

	// Invalid clean_rounds values refused cleanly.
	bad := f.opts()
	bad.CleanRounds = -1
	_, err := Review(ctx, &bad)
	wantReason(t, err, "usage")
	bad.CleanRounds = 99
	_, err = Review(ctx, &bad)
	wantReason(t, err, "usage")

	// clean_rounds: 1 converges in round 1.
	o := f.opts()
	o.CleanRounds = 1
	r := f.must(Review(ctx, &o)).Report
	if r.Verdict != VerdictPassPartial || r.LoopState != "converged" || r.Round != 1 {
		t.Fatalf("clean_rounds=1 round 1: %s %s r=%d", r.Verdict, r.LoopState, r.Round)
	}
	if st := f.must(Status(ctx, &o)).Report; st.Verdict != VerdictPassPartial {
		t.Fatalf("status with clean_rounds=1: %s", st.Verdict)
	}
	// Default status (clean_rounds=2) sees policy mismatch -> STALE.
	if st := f.must(Status(ctx, f.optsP())).Report; st.Verdict != VerdictStale {
		t.Fatalf("status with default clean_rounds=2: %s", st.Verdict)
	}
}

// TestPostRound1FocusedScoping verifies egm.post_round_1: focused skips
// untouched-range reviewers after round 1 without downgrading coverage, keeps
// owners of active lineages and changed-range reviewers, and runs all
// reviewers on an unchanged confirmation round.
func TestPostRound1FocusedScoping(t *testing.T) {
	spec := strings.Join([]string{
		"# Spec: focused",
		"## Overview", "Overview text.",
		"## Problem", "Problem text.",
		"## Goals", "- G1",
		"## Non-Goals", "- none",
		"## Technical Plan", "Uses `internal/kept.go`.",
		"## Detailed Implementation Plan",
		"| File | Action | Reason |",
		"|---|---|---|",
		"| `internal/kept.go` | Modify | initial |",
	}, "\n") + "\n"

	f := setupSpecRepo(t, "  post_round_1: focused\n  clean_rounds: 2\n", spec, nil)
	ctx := context.Background()

	r1 := f.must(Review(ctx, f.optsP())).Report
	if st, _ := reviewerRunState(r1, "design"); st != "unavailable" {
		t.Fatalf("round 1 must schedule design, got %q", st)
	}

	// Edit ONLY DetailedRange -> FeatureRange-only reviewers (design, style-feature)
	// are skipped as unchanged_range without adding a coverage downgrade.
	f.edit("| `internal/kept.go` | Modify | initial |", "| `internal/kept.go` | Modify | updated detail |")
	r2 := f.must(LoopNext(ctx, f.optsP())).Report
	for _, name := range []string{"design", "style-feature"} {
		st, why := reviewerRunState(r2, name)
		if st != "skipped" || why != "unchanged_range" {
			t.Errorf("round 2 %s = (%q, %q), want (skipped, unchanged_range)", name, st, why)
		}
		if containsStr(r2.Downgrades, "reviewer_skipped:"+name) {
			t.Errorf("unchanged_range must not downgrade coverage: %v", r2.Downgrades)
		}
	}
	if st, _ := reviewerRunState(r2, "implementation-readiness"); st != "unavailable" {
		t.Fatalf("round 2 must still schedule implementation-readiness, got %q", st)
	}

	// Round 3 over UNCHANGED content (confirmation round for clean_rounds: 2)
	// must schedule all reviewers again and converge cleanly.
	r3 := f.must(LoopNext(ctx, f.optsP())).Report
	if st, _ := reviewerRunState(r3, "design"); st != "unavailable" {
		t.Fatalf("confirmation round must run design, got %q", st)
	}
	if r3.Verdict != VerdictPassPartial || r3.LoopState != "converged" {
		t.Fatalf("round 3 verdict=%s loop=%s", r3.Verdict, r3.LoopState)
	}

	// An owner of an open lineage stays scheduled even when its range is untouched.
	rc := &roundCtx{
		s: &snapshot{doc: ParseDoc(spec, config.DefaultEgmConfig().DetailHeadings)},
		st: &State{
			Lineages: []*Lineage{{ID: "F-1", Owner: "design", Status: StOpen, Severity: SevMajor}},
		},
	}
	if !rc.needsFocusedRun("design", 1, map[string]bool{}, map[int]bool{9: true}, false) {
		t.Fatal("owner of an open lineage must stay scheduled in focused mode")
	}
}

// TestLineageMatchingParaphrasesAndEntities verifies pure-Go normalization,
// CamelCase splitting, entity extraction, symmetry, determinism and paraphrase
// vs distinct-finding discrimination.
func TestLineageMatchingParaphrasesAndEntities(t *testing.T) {
	toks := Normalize("Implicar `vault` impede desligar o VaultIndexer mantendo o MarkdownIndexer.", 4)
	for _, want := range []string{"vaul", "inde", "mark"} {
		if !toks[want] {
			t.Errorf("Normalize missing %q: %v", want, toks)
		}
	}
	ents := ExtractEntities("R10 does not define `mdparse.Slugify(title)` or T-G1 and orphan_note.")
	for _, want := range []string{"r10", "mdparse.slugify", "slugify", "t-g1", "orphan_note"} {
		if !ents[want] {
			t.Errorf("ExtractEntities missing %q: %v", want, ents)
		}
	}

	paraphrases := [][2]string{
		{
			"R10 does not specify what `mdparse.Slugify(title)` returns for an empty slug or emoji title.",
			"Missing specification in R10 for `Slugify` when a title with only emoji produces an empty slug.",
		},
		{
			"A R20 não diz como desativar só o indexador `vault` mantendo `markdown`.",
			"Implicar `vault` quando `markdown` está em `Docs` impede desligar o VaultIndexer mantendo o MarkdownIndexer.",
		},
		{
			"T-G1 accepts TTY confirmation via `os.ModeCharDevice`, which the same user can forge with a pty.",
			"Human confirmation by TTY (`os.ModeCharDevice`) used for T-G1 is forgeable by the same user using a pty.",
		},
	}
	for i, pair := range paraphrases {
		s1 := Sim(pair[0], pair[1], 4)
		s2 := Sim(pair[1], pair[0], 4)
		if s1 != s2 {
			t.Errorf("pair %d not symmetric: %v vs %v", i, s1, s2)
		}
		if s1 < 0.23 {
			t.Errorf("paraphrase pair %d scored %.3f (< 0.23)", i, s1)
		}
	}

	distinct := [][2]string{
		{
			"Commands `show`, `links` and `backlinks` do not specify exit codes for broken targets.",
			"The `orphan_note` rule does not state whether `refs` or self-links `[[#h]]` count.",
		},
		{
			"Missing timeout limit in `egm.timeout_per_reviewer` validation.",
			"The `vault.max_note_bytes` cap rejects valid UTF-8 notes with BOM.",
		},
	}
	for i, pair := range distinct {
		if sc := Sim(pair[0], pair[1], 4); sc >= 0.23 {
			t.Errorf("distinct pair %d wrongly scored %.3f (>= 0.23)", i, sc)
		}
	}
	if Sim("", "", 4) != 0 || Sim("R10 `Slugify`", "R10 `Slugify`", 4) != 1 {
		t.Fatal("edge cases failed")
	}
}
