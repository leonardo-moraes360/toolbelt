package lab

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
)

func seedExportLab(t *testing.T, withVerdict bool, secretInDetail string) string {
	t.Helper()
	root := tempRepo(t)
	body := "name: demo\nclass: sql-injection\ntier: sandbox\nnodes:\n  target:\n    build: builtin:sql-injection\n"
	if secretInDetail != "" {
		body = "# note " + secretInDetail + "\n" + body
	}
	writeManifest(t, root, "demo", body)
	if withVerdict {
		st := &State{
			Name:          "demo",
			Tier:          TierSandbox,
			ProvisionedAt: time.Now().UTC(),
			LastVerdict: &Verdict{
				Lab:          "demo",
				Class:        "sql-injection",
				Tier:         TierSandbox,
				Attack:       scenario.AttackReproduced,
				Defense:      DefenseDetected,
				MatchedCheck: "sqli-string-built-query",
				Detail:       "tautology matched " + secretInDetail,
				Observable:   `db.query("SELECT " + u)`,
			},
		}
		if err := WriteState(root, st); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestExportWithVerdictAndRedaction(t *testing.T) {
	secret := "ghp_1234567890abcdefghijklmnop1234"
	root := seedExportLab(t, true, secret)
	dest := filepath.Join(t.TempDir(), "bundle")

	res, err := Export(root, "demo", dest)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if res.Lab != "demo" || !res.Provisioned || !res.HasVerdict || !res.Redacted {
		t.Fatalf("unexpected ExportResult: %+v", res)
	}
	wantFiles := []string{"bundle.json", "lab.yaml", "logs.txt", "summary.md", "verdict.json"}
	if !slices.Equal(res.Files, wantFiles) {
		t.Fatalf("Files = %v, want %v", res.Files, wantFiles)
	}
	for _, f := range res.Files {
		data, err := os.ReadFile(filepath.Join(res.Destination, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		text := string(data)
		if strings.Contains(text, secret) {
			t.Errorf("exported %s leaked secret: %s", f, text)
		}
	}
	raw, err := os.ReadFile(filepath.Join(res.Destination, "bundle.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("bundle.json invalid JSON: %v", err)
	}
	if doc["resolved_tier"] != "sandbox" {
		t.Errorf("resolved_tier = %v, want sandbox", doc["resolved_tier"])
	}
}

func TestExportManifestOnlyWithoutState(t *testing.T) {
	root := seedExportLab(t, false, "")
	dest := filepath.Join(t.TempDir(), "out")

	res, err := Export(root, "demo", dest)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if res.Provisioned || res.HasVerdict {
		t.Fatalf("expected unprovisioned export, got %+v", res)
	}
	wantFiles := []string{"bundle.json", "lab.yaml", "summary.md"}
	if !slices.Equal(res.Files, wantFiles) {
		t.Fatalf("Files = %v, want %v", res.Files, wantFiles)
	}
}

func TestExportSecurityRejectsUnsafeInputs(t *testing.T) {
	root := seedExportLab(t, true, "")
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	symDir := filepath.Join(base, "symdir")
	if err := os.Symlink(realDir, symDir); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	regularFile := filepath.Join(base, "file.txt")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Destination containing a pre-planted symlink artifact.
	poisonDir := filepath.Join(base, "poison")
	if err := os.MkdirAll(poisonDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(poisonDir, "summary.md")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		label string
		name  string
		dest  string
	}{
		{"traversal name", "../demo", filepath.Join(base, "ok1")},
		{"empty dest", "demo", ""},
		{"relative traversal dest", "demo", "../outside"},
		{"embedded traversal dest", "demo", base + "/a/../b"},
		{"symlink dest", "demo", symDir},
		{"child of symlink dest", "demo", filepath.Join(symDir, "sub")},
		{"file as dest", "demo", regularFile},
		{"poisoned symlink artifact", "demo", poisonDir},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if _, err := Export(root, tc.name, tc.dest); err == nil {
				t.Errorf("%s: expected error, got nil", tc.label)
			}
		})
	}
	// Outside file must remain untouched, and poisonDir must have no partial writes.
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Errorf("outside file was modified: %q", string(b))
	}
	entries, err := os.ReadDir(poisonDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "summary.md" {
		t.Errorf("poisonDir had partial writes: %v", entries)
	}
}

func TestExportRejectsUnsafeSources(t *testing.T) {
	outside := t.TempDir()
	extLab := filepath.Join(outside, "ext")
	if err := os.MkdirAll(extLab, 0o700); err != nil {
		t.Fatal(err)
	}
	validYAML := "name: symdir\nclass: xss\ntier: sandbox\nnodes:\n  target:\n    build: builtin:xss\n"
	extManifest := filepath.Join(extLab, ManifestName)
	if err := os.WriteFile(extManifest, []byte(validYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	root := seedExportLab(t, false, "")
	// 1. Symlinked labs/<name> directory pointing outside the repo.
	if err := os.Symlink(extLab, Dir(root, "symdir")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := Export(root, "symdir", filepath.Join(t.TempDir(), "out1")); err == nil {
		t.Error("Export must reject symlinked labs/<name> directory")
	}

	// 2. Symlinked labs/<name>/lab.yaml pointing outside the repo.
	symFileDir := Dir(root, "symfile")
	if err := os.MkdirAll(symFileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	extFile := filepath.Join(outside, "symfile.yaml")
	if err := os.WriteFile(extFile, []byte(strings.ReplaceAll(validYAML, "symdir", "symfile")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extFile, filepath.Join(symFileDir, ManifestName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(root, "symfile", filepath.Join(t.TempDir(), "out2")); err == nil {
		t.Error("Export must reject symlinked lab.yaml")
	}

	// 3. Symlinked state file in stateDir.
	sp, err := statePath(root, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
		t.Fatal(err)
	}
	extState := filepath.Join(outside, "state.json")
	if err := os.WriteFile(extState, []byte(`{"name":"demo","tier":"sandbox"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extState, sp); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(root, "demo", filepath.Join(t.TempDir(), "out3")); err == nil {
		t.Error("Export must reject symlinked state file")
	}
}

func TestVerifyAuditsOrphansAndInvalid(t *testing.T) {
	root := seedExportLab(t, false, "")
	if err := WriteState(root, &State{Name: "orphan", Tier: TierSandbox}); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, root, "broken", "name: wrong\nclass: xss\n")
	if err := WriteState(root, &State{Name: "broken", Tier: TierSandbox}); err != nil {
		t.Fatal(err)
	}

	rep, err := Verify(root)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if rep.Clean {
		t.Fatalf("expected unclean report: %+v", rep)
	}
	if !slices.Equal(rep.Orphans, []string{"orphan"}) {
		t.Errorf("orphans = %v, want [orphan]", rep.Orphans)
	}
	if !slices.Equal(rep.Invalid, []string{"broken"}) {
		t.Errorf("invalid = %v, want [broken]", rep.Invalid)
	}

	// MergePodman folds checked Podman orphan reports into VerifyReport.
	cleanRep := &VerifyReport{Provisioned: []string{}, Orphans: []string{}, Invalid: []string{}, Clean: true}
	cleanRep.MergePodman(&PodmanVerifyReport{Checked: false})
	if cleanRep.PodmanChecked || !cleanRep.Clean {
		t.Fatalf("unchecked Podman report must not alter Clean: %+v", cleanRep)
	}
	cleanRep.MergePodman(&PodmanVerifyReport{Checked: true})
	if !cleanRep.PodmanChecked || !cleanRep.Clean {
		t.Fatalf("checked clean Podman report must remain clean: %+v", cleanRep)
	}
	cleanRep.MergePodman(&PodmanVerifyReport{
		Checked: true,
		Orphans: []PodmanOrphan{{Kind: "container", Name: "tb-lab-old-target", Lab: "old"}},
	})
	if cleanRep.Clean || len(cleanRep.PodmanOrphans) != 1 {
		t.Fatalf("Podman orphans must mark report unclean: %+v", cleanRep)
	}
}
