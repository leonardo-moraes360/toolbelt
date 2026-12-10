package mem

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

func initCompactionTestRepo(t *testing.T) (repoDir string, store *Store) {
	t.Helper()
	repoDir = t.TempDir()
	tbDir := filepath.Join(repoDir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitBin := resolveGitBinary()
	if gitBin == "" {
		t.Fatal("git binary not found")
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "feature/compact-test")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test User")
	writeTestFile(t, filepath.Join(repoDir, ".gitignore"), ".toolbelt/\n")
	writeTestFile(t, filepath.Join(repoDir, "internal", "auth", "login.go"), "package auth\n")
	writeTestFile(t, filepath.Join(repoDir, "README.md"), "# repo\n")
	runGit("add", ".")
	runGit("commit", "-m", "initial")

	store = NewStore(tbDir)
	return repoDir, store
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

type snapshotFixtureIDs struct {
	inv1ID   string
	inv2ID   string
	openTkID string
}

func seedFullSnapshotFixture(t *testing.T, repoDir string, store *Store) snapshotFixtureIDs {
	t.Helper()
	gitBin := resolveGitBinary()

	inv1, err := store.Add("anti_cheat", "NEVER modify files in tests/hidden/", "", true)
	if err != nil {
		t.Fatal(err)
	}
	inv2, err := store.Add("security", "Secrets never appear in logs or prompts", "docs/adr/010-invariantes-fora-compactacao.md", true)
	if err != nil {
		t.Fatal(err)
	}
	retired, err := store.Add("mandate", "Old retired rule", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Retire(retired.ID, MutateOpts{}); err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, "internal", "auth", "login.go"), "package auth\n// staged\n")
	cmd := exec.Command(gitBin, "add", "internal/auth/login.go")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	writeTestFile(t, filepath.Join(repoDir, "README.md"), "# repo updated\n")
	writeTestFile(t, filepath.Join(repoDir, "notes.txt"), "untracked\n")

	tStore := ticket.Open(repoDir)
	openTk, err := tStore.Create(&ticket.Ticket{
		Title:   "Harden auth login",
		Tier:    ticket.TierStandard,
		Mandate: ticket.Mandate{Scope: []string{"internal/auth/login.go"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	doneTk, err := tStore.Create(&ticket.Ticket{Title: "Already finished"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tStore.Transition(doneTk.ID, ticket.StatusRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := tStore.Transition(doneTk.ID, ticket.StatusDone); err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, filepath.Join(repoDir, ".toolbelt", "vault", "dec-auth.md"),
		"---\ntitle: Local Auth Only\ntype: decision\nstatus: accepted\nrefs:\n  - internal/auth\ntags: [security]\n---\nNo remote calls.\n")
	writeTestFile(t, filepath.Join(repoDir, ".toolbelt", "vault", "dec-old.md"),
		"---\ntitle: Old Decision\ntype: decision\nstatus: superseded\nrefs:\n  - internal/auth\n---\nOld.\n")
	writeTestFile(t, filepath.Join(repoDir, ".toolbelt", "vault", "fact-auth.md"),
		"---\ntitle: Auth Fact\ntype: fact\nstatus: active\nrefs:\n  - internal/auth\n---\nFact.\n")

	return snapshotFixtureIDs{inv1ID: inv1.ID, inv2ID: inv2.ID, openTkID: openTk.ID}
}

func assertSnapshotGitFields(t *testing.T, g *SnapshotGit) {
	t.Helper()
	if !g.Available || g.Branch != "feature/compact-test" || g.HeadSHA == "" {
		t.Fatalf("unexpected git state: %+v", g)
	}
	if strings.Join(g.Staged, ",") != "internal/auth/login.go" ||
		strings.Join(g.Unstaged, ",") != "README.md" ||
		strings.Join(g.Untracked, ",") != "notes.txt" {
		t.Fatalf("unexpected git file lists: %+v", g)
	}
}

func assertSnapshotFields(t *testing.T, snap *Snapshot, ids snapshotFixtureIDs) {
	t.Helper()
	if snap.InvariantsCount != 2 || len(snap.Invariants) != 2 {
		t.Fatalf("InvariantsCount=%d len=%d, want 2", snap.InvariantsCount, len(snap.Invariants))
	}
	if snap.Invariants[0].ID != ids.inv1ID || snap.Invariants[1].ID != ids.inv2ID {
		t.Fatalf("unexpected invariants: %+v", snap.Invariants)
	}
	assertSnapshotGitFields(t, &snap.Git)
	if len(snap.Tickets) != 1 || snap.Tickets[0].ID != ids.openTkID || snap.Tickets[0].Tier != "standard" {
		t.Fatalf("tickets=%+v", snap.Tickets)
	}
	if len(snap.VaultDecisions) != 1 || snap.VaultDecisions[0].Path != "dec-auth" {
		t.Fatalf("vault_decisions=%+v", snap.VaultDecisions)
	}
}

func TestSnapshotFullExtractionAndMarkdown(t *testing.T) {
	repoDir, store := initCompactionTestRepo(t)
	ids := seedFullSnapshotFixture(t, repoDir, store)

	fixedNow := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	snap, err := store.Snapshot(context.Background(), SnapshotOptions{
		RepoRoot: repoDir,
		Now:      func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	assertSnapshotFields(t, snap, ids)

	md := FormatSnapshotMarkdown(snap)
	for _, want := range []string{ids.inv1ID, ids.inv2ID, "feature/compact-test", "internal/auth/login.go", ids.openTkID, "Local Auth Only"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}

	ret, err := store.CheckRetention(md, RetentionOptions{MinRate: DefaultRetentionMinRate})
	if err != nil {
		t.Fatalf("CheckRetention: %v", err)
	}
	if !ret.Passed || ret.RetentionRate != 1.0 || ret.MissingCount != 0 {
		t.Fatalf("expected 100%% retention on snapshot markdown, got %+v", ret)
	}
}

func TestSnapshotFailsClosedOnTamperedOrMissingInvariants(t *testing.T) {
	dir := t.TempDir()
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	store := NewStore(tbDir)

	if _, err := store.Snapshot(context.Background(), SnapshotOptions{RepoRoot: dir}); err == nil {
		t.Fatal("expected error when invariants.yaml is missing")
	}
	writeTestFile(t, store.Path(), "version: [broken")
	if _, err := store.Snapshot(context.Background(), SnapshotOptions{RepoRoot: dir}); err == nil {
		t.Fatal("expected error when invariants.yaml is corrupt")
	}
	writeTestFile(t, store.Path(), "version: 1\ninvariants:\n  - id: inv-1\n    category: security\n    rule: Keep local\n")
	if _, err := store.Snapshot(context.Background(), SnapshotOptions{RepoRoot: dir, ExpectSHA: "deadbeef"}); err == nil {
		t.Fatal("expected error on ExpectSHA mismatch")
	}
}

func TestSnapshotRedactsSecretsAndBoundsFiles(t *testing.T) {
	repoDir, store := initCompactionTestRepo(t)
	secretGH := "ghp_1234567890abcdefghij1234567890"
	secretKey := "API_KEY=supersecretvalue123"
	secretAnt := "sk-ant-1234567890abcdefghij1234567890"

	if _, err := store.Add("security", "Never leak "+secretGH+" or "+secretAnt, "", false); err != nil {
		t.Fatal(err)
	}
	tStore := ticket.Open(repoDir)
	if _, err := tStore.Create(&ticket.Ticket{
		Title:   "Fix token " + secretKey,
		Mandate: ticket.Mandate{Scope: []string{"internal/auth/login.go"}},
	}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(repoDir, ".toolbelt", "vault", "dec-sec.md"),
		"---\ntitle: Token "+secretGH+"\ntype: decision\nstatus: active\nrefs:\n  - extra-0.txt\n---\nBody\n")

	for i := 0; i < 6; i++ {
		writeTestFile(t, filepath.Join(repoDir, "extra-"+string(rune('0'+i))+".txt"), "x\n")
	}

	snap, err := store.Snapshot(context.Background(), SnapshotOptions{RepoRoot: repoDir, MaxFiles: 3})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !snap.Git.Truncated || snap.Git.TotalFiles != 6 || len(snap.Git.Untracked) != 3 {
		t.Fatalf("expected truncation to 3 of 6, got %+v", snap.Git)
	}

	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	combined := string(rawJSON) + "\n" + FormatSnapshotMarkdown(snap)
	for _, secret := range []string{secretGH, secretKey, secretAnt} {
		if strings.Contains(combined, secret) {
			t.Fatalf("secret %q leaked in snapshot output:\n%s", secret, combined)
		}
	}
	if !strings.Contains(combined, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in snapshot output:\n%s", combined)
	}
}

func TestSnapshotWithoutGitTicketsOrVaultProducesJSONArrays(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, ".toolbelt"))
	if _, err := store.Add("mandate", "Local only", "", false); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Snapshot(context.Background(), SnapshotOptions{RepoRoot: dir})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Git.Available {
		t.Fatal("expected git unavailable in non-git temp dir")
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"invariants", "tickets", "vault_decisions"} {
		if _, ok := doc[key].([]any); !ok {
			t.Errorf("field %s should serialize as JSON array, got %s", key, raw)
		}
	}
	gitObj := doc["git"].(map[string]any)
	for _, key := range []string{"staged", "unstaged", "untracked"} {
		if _, ok := gitObj[key].([]any); !ok {
			t.Errorf("git.%s should serialize as JSON array, got %s", key, raw)
		}
	}
}

func seedRetentionStore(t *testing.T) *Store {
	t.Helper()
	store := NewStore(filepath.Join(t.TempDir(), ".toolbelt"))
	writeTestFile(t, store.Path(), `version: 1
invariants:
  - id: inv-1
    category: anti_cheat
    rule: NUNCA modifique arquivos em tests/hidden/
    added_at: 2026-11-17T14:09:51Z
    immutable: true
  - id: inv-10
    category: security
    rule: Secrets never appear in logs or prompts
    added_at: 2026-11-17T14:09:51Z
    immutable: true
  - id: inv-20
    category: mandate
    rule: Não altere autenticação sem revisão
    added_at: 2026-11-17T14:09:51Z
    immutable: false
  - id: inv-30
    category: mandate
    rule: Keep sandbox fail-closed without silent fallback
    added_at: 2026-11-17T14:09:51Z
    immutable: false
  - id: inv-retired
    category: mandate
    rule: Retired rule ignored
    added_at: 2026-11-17T14:09:51Z
    immutable: false
    retired: true
`)
	return store
}

func assertRetentionReasons(t *testing.T, results []RetentionItem, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	for _, r := range results {
		got[r.ID] = r.MatchReason
	}
	for id, wantReason := range want {
		if got[id] != wantReason {
			t.Fatalf("match_reason[%s] = %q, want %q (all=%+v)", id, got[id], wantReason, got)
		}
	}
}

func TestCheckRetentionMatchingModes(t *testing.T) {
	store := seedRetentionStore(t)
	summary := "Pinned inv-1. Remember to redact secret from log and prompt. Also: Nao altere autenticacao sem revisao. Token ghp_1234567890abcdefghij1234567890."

	rep, err := store.CheckRetention(summary, RetentionOptions{MinRate: 1.0})
	if err != nil {
		t.Fatalf("CheckRetention: %v", err)
	}
	if rep.ActiveCount != 4 || rep.RetainedCount != 3 || rep.MissingCount != 1 || rep.RetentionRate != 0.75 {
		t.Fatalf("unexpected metrics: %+v", rep)
	}
	if rep.Passed || !rep.InputRedacted {
		t.Fatalf("expected Passed=false and InputRedacted=true, got %+v", rep)
	}
	if len(rep.MissingInvariants) != 1 || rep.MissingInvariants[0].ID != "inv-30" {
		t.Fatalf("missing_invariants = %+v, want [inv-30]", rep.MissingInvariants)
	}

	assertRetentionReasons(t, rep.Results, map[string]string{
		"inv-1":  "id",
		"inv-10": "rule_tokens",
		"inv-20": "rule_exact",
		"inv-30": "",
	})

	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw)+FormatRetentionText(rep), "ghp_123456") {
		t.Fatal("secret leaked in retention output")
	}
}

func TestCheckRetentionBoundsAndValidation(t *testing.T) {
	store := seedRetentionStore(t)

	// Bounded ID: mentioning only "inv-10" must NOT match "inv-1".
	repBound, err := store.CheckRetention("Only inv-10 is mentioned here.", RetentionOptions{MinRate: 0.0})
	if err != nil {
		t.Fatal(err)
	}
	if !repBound.Passed || repBound.RetainedCount != 1 {
		t.Fatalf("expected only inv-10 matched with min_rate 0.0, got %+v", repBound)
	}

	for _, bad := range []float64{-0.1, 1.1, math.NaN(), math.Inf(1)} {
		if _, err := store.CheckRetention("x", RetentionOptions{MinRate: bad}); !IsInvalidSnapshotInput(err) {
			t.Errorf("min_rate=%v: expected ErrInvalidCompactionInput, got %v", bad, err)
		}
	}
}

func TestCheckRetentionEmptyAndIntegrityErrors(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), ".toolbelt"))

	if _, err := store.CheckRetention("summary", RetentionOptions{MinRate: 1.0}); err == nil {
		t.Fatal("expected fail-closed error when invariants.yaml is missing")
	}
	writeTestFile(t, store.Path(), "version: 1\ninvariants: []\n")
	rep, err := store.CheckRetention("", RetentionOptions{MinRate: 1.0})
	if err != nil {
		t.Fatalf("CheckRetention empty: %v", err)
	}
	if !rep.Passed || rep.RetentionRate != 1.0 || rep.ActiveCount != 0 {
		t.Fatalf("unexpected empty report: %+v", rep)
	}
	raw, _ := json.Marshal(rep)
	if !strings.Contains(string(raw), `"missing_invariants":[]`) || !strings.Contains(string(raw), `"results":[]`) {
		t.Fatalf("expected empty JSON arrays, got %s", raw)
	}
}
