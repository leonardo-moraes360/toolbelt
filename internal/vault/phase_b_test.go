package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

func TestOrphanNote(t *testing.T) {
	_, v := newRepo(t, map[string]string{
		"index.md":         "# Home\n[[linked]]\n",
		"sub/index.md":     "# Sub index\n",
		"README.md":        "# Readme\n",
		"home.md":          "# Home\n",
		"pinned-note.md":   "---\npinned: true\n---\n# Pinned\n",
		"root-note.md":     "---\nroot: true\n---\n# Root\n",
		"linked.md":        "# Linked\n",
		"orphan.md":        "# Orphan\n[[#orphan]] [[orphan]] [[missing-target]]\n",
		"bad-root-flag.md": "---\nroot: yes-string\n---\n[[linked]]\n",
	})
	res := check(t, v)
	var orphans []string
	for _, is := range res.Issues {
		if is.Code == "orphan_note" {
			if is.Level != LevelWarning {
				t.Fatalf("orphan_note level = %s, want warning", is.Level)
			}
			orphans = append(orphans, is.File)
		}
	}
	want := ".toolbelt/vault/bad-root-flag.md,.toolbelt/vault/orphan.md"
	if strings.Join(orphans, ",") != want {
		t.Fatalf("orphans = %v, want %s", orphans, want)
	}
	if codes(res)["bad_frontmatter"] != 1 {
		t.Fatalf("expected bad_frontmatter for non-bool root, got %v", codes(res))
	}
}

func setupInvariantFixture(t *testing.T) (root string, v *Vault, activeID, retiredID string) {
	t.Helper()
	root, v = newRepo(t, map[string]string{"index.md": "# Index\n[[note]]\n"})
	store := mem.NewStore(filepath.Join(root, ".toolbelt"))
	active, err := store.Add("mandate", "tb stays local", "", false)
	if err != nil {
		t.Fatal(err)
	}
	retired, err := store.Add("mandate", "old rule", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Retire(retired.ID, mem.MutateOpts{}); err != nil {
		t.Fatal(err)
	}
	return root, v, active.ID, retired.ID
}

func assertNoSecretLeak(t *testing.T, val any, needle string) {
	t.Helper()
	raw, _ := json.Marshal(val)
	if strings.Contains(string(raw), needle) {
		t.Fatalf("secret %q leaked in output: %s", needle, raw)
	}
}

func TestInvariantLinks(t *testing.T) {
	root, v, activeID, retiredID := setupInvariantFixture(t)
	secretID := "ghp_" + strings.Repeat("q", 30)
	noteFile := filepath.Join(root, ".toolbelt", "vault", "note.md")
	write(t, noteFile, "# Note\n[[inv:"+activeID+"]] [[inv:"+activeID+"|local]] [[inv:"+retiredID+"]] [[inv:inv-missing]] [[inv:]] [[inv:"+secretID+"]]\n")

	links, err := v.Links("note")
	if err != nil {
		t.Fatal(err)
	}
	var states []string
	for _, l := range links.Links {
		states = append(states, l.State)
	}
	wantStates := "invariant invariant retired_invariant missing_invariant missing_invariant missing_invariant"
	if strings.Join(states, " ") != wantStates {
		t.Fatalf("states = %q, want %q", strings.Join(states, " "), wantStates)
	}
	assertNoSecretLeak(t, links, "ghp_qqqq")

	res := check(t, v)
	if c := codes(res); c["retired_invariant"] != 1 || c["missing_invariant"] != 3 || res.OK || res.ExitCode != ExitFail {
		t.Fatalf("check = %+v (codes %v)", res, c)
	}
	assertNoSecretLeak(t, res, "ghp_qqqq")
}

func TestInvariantLinksRetiredAndCorrupted(t *testing.T) {
	root, v, activeID, retiredID := setupInvariantFixture(t)
	write(t, filepath.Join(root, ".toolbelt", "vault", "note.md"), "# Note\n[[inv:"+activeID+"]] [[inv:"+retiredID+"]]\n")
	if res := check(t, v); !res.OK || res.ExitCode != ExitOK || codes(res)["retired_invariant"] != 1 {
		t.Fatalf("retired-only check = %+v", res)
	}
	write(t, filepath.Join(root, ".toolbelt", "invariants.yaml"), "version: [broken\n")
	if res := check(t, v); res.OK || codes(res)["missing_invariant"] != 2 {
		t.Fatalf("corrupted invariants check = %+v", res)
	}
}

func TestRefsValidation(t *testing.T) {
	root, v := newRepo(t, map[string]string{
		"index.md":   "# Index\n[[good]] [[missing]] [[bad]] [[escape]] [[badtype]]\n",
		"good.md":    "---\nrefs:\n  - internal/app.go\n  - internal/sub/\n---\n# Good\n",
		"missing.md": "---\nrefs:\n  - internal/gone.go\n  - internal/dangling\n---\n# Missing\n",
		"bad.md":     "---\nrefs:\n  - ../outside.go\n  - internal/../secret.go\n  - /etc/passwd\n  - a\\b.go\n  - C:foo\n  - .\n  - \"\"\n---\n# Bad\n",
		"escape.md":  "---\nrefs:\n  - internal/escape-link\n  - internal/escape-dir/nonexistent\n  - internal/escape-dangling/sub\n---\n# Escape\n",
		"badtype.md": "---\nrefs: 123\n---\n# BadType\n",
	})
	write(t, filepath.Join(root, "internal", "app.go"), "package internal\n")
	write(t, filepath.Join(root, "internal", "sub", "x.go"), "package sub\n")
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "secret.txt")
	write(t, outside, "nope\n")
	for link, target := range map[string]string{
		"escape-link":     outside,
		"escape-dir":      outsideDir,
		"escape-dangling": filepath.Join(outsideDir, "missing-dir"),
		"dangling":        filepath.Join(root, "internal", "does-not-exist"),
	} {
		if err := os.Symlink(target, filepath.Join(root, "internal", link)); err != nil {
			t.Fatal(err)
		}
	}

	res := check(t, v)
	c := codes(res)
	if c["ref_missing"] != 2 || c["bad_ref"] != 10 || c["bad_frontmatter"] != 1 || res.OK || res.ExitCode != ExitFail {
		t.Fatalf("refs check codes = %v (res %+v)", c, res)
	}
	wantLevel := map[string]string{"ref_missing": LevelWarning, "bad_ref": LevelError}
	for _, is := range res.Issues {
		if want, ok := wantLevel[is.Code]; ok && is.Level != want {
			t.Fatalf("%s level = %s, want %s", is.Code, is.Level, want)
		}
	}
}

func TestNewRefsAndRedaction(t *testing.T) {
	root, v := newRepo(t, nil)
	created, err := v.New(&NewOptions{Title: "With Refs", Type: "decision", Refs: []string{"internal/app.go", "internal/sub/"}})
	if err != nil || created.Path != "with-refs" || created.Redacted {
		t.Fatalf("new with refs: %+v %v", created, err)
	}
	secretRef := "internal/ghp_" + strings.Repeat("s", 30) + ".go"
	redactedNote, err := v.New(&NewOptions{Title: "Secret Ref", Refs: []string{secretRef}})
	if err != nil || !redactedNote.Redacted {
		t.Fatalf("new with secret ref: %+v %v", redactedNote, err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(redactedNote.File)))
	if err != nil || strings.Contains(string(diskBytes), "ghp_ssss") || !strings.Contains(string(diskBytes), "[REDACTED]") {
		t.Fatalf("secret ref not redacted on disk (%v):\n%s", err, diskBytes)
	}
	_, err = v.New(&NewOptions{Title: "Bad Ref New", Refs: []string{"../escape"}})
	wantReason(t, err, "bad_ref", ExitError)
}

func TestRefsQueryAndMatchDecisions(t *testing.T) {
	_, v := newRepo(t, map[string]string{
		"dec-vault.md":  "---\ntitle: Vault Local Store\ntype: decision\nstatus: accepted\ntags: [storage]\nrefs:\n  - internal/vault/\n---\n",
		"dec-file.md":   "---\ntitle: Check Logic\ntype: decision\nrefs:\n  - internal/vault/check.go\n---\n",
		"dec-old.md":    "---\ntitle: Old SQLite\ntype: decision\nstatus: superseded\nrefs:\n  - internal/vault/check.go\n---\n",
		"fact-doc.md":   "---\ntitle: Vault Fact\ntype: fact\nrefs:\n  - internal/vault/check.go\n---\n",
		"other.md":      "---\ntitle: Other Pkg\ntype: decision\nrefs:\n  - internal/vault2/x.go\n---\n",
		"bad-status.md": "---\nstatus: bogus\n---\n",
	})

	cases := []struct {
		name     string
		paths    []string
		noteType string
		want     string
	}{
		{"file matches dir and file ref", []string{"internal/vault/check.go"}, "", "dec-file,dec-old,dec-vault,fact-doc"},
		{"leading dot-slash normalized", []string{"./internal/vault/check.go"}, "decision", "dec-file,dec-old,dec-vault"},
		{"dir query matches file ref without prefix bleed", []string{"internal/vault"}, "", "dec-file,dec-old,dec-vault,fact-doc"},
		{"segment boundary safe", []string{"internal/va"}, "", ""},
		{"other dir isolated", []string{"internal/vault2/x.go"}, "", "other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := v.Refs(tc.paths, tc.noteType)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, m := range res.Matches {
				got = append(got, m.Note.Path)
			}
			if strings.Join(got, ",") != tc.want {
				t.Fatalf("got %v, want %q", got, tc.want)
			}
		})
	}

	// Refusals on empty or unsafe query paths.
	_, err := v.Refs(nil, "")
	wantReason(t, err, "usage", ExitError)
	for _, bad := range []string{"../escape", "/abs/path", "a\\b", ""} {
		_, err := v.Refs([]string{bad}, "")
		wantReason(t, err, "bad_ref", ExitError)
	}

	// MatchDecisions returns only active decision notes.
	decisions, err := v.MatchDecisions([]string{"internal/vault/check.go", "../ignored"})
	if err != nil {
		t.Fatal(err)
	}
	var gotDec []string
	for _, d := range decisions {
		gotDec = append(gotDec, d.Note.Path)
	}
	if strings.Join(gotDec, ",") != "dec-file,dec-vault" {
		t.Fatalf("MatchDecisions = %v, want dec-file,dec-vault", gotDec)
	}
	if codes(check(t, v))["bad_frontmatter"] != 1 {
		t.Fatalf("expected bad_frontmatter for bogus status")
	}
}
