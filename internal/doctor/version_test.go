package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

type versionCheckCase struct {
	name           string
	minVersion     string
	currentVersion string
	wantStatus     Status
	wantOK         bool
	wantSummary    string
	wantHint       string
}

func TestCheckVersionScenarios(t *testing.T) {
	cases := []versionCheckCase{
		{
			name:           "no min_version is ok even on dev",
			minVersion:     "",
			currentVersion: "dev",
			wantStatus:     StatusOK,
			wantOK:         true,
			wantSummary:    "no min_version configured",
		},
		{
			name:           "exact match is ok",
			minVersion:     "v1.0.0-rc.4",
			currentVersion: "1.0.0-rc.4",
			wantStatus:     StatusOK,
			wantOK:         true,
			wantSummary:    "satisfies min_version 1.0.0-rc.4",
		},
		{
			name:           "final release satisfies rc min_version",
			minVersion:     "1.0.0-rc.4",
			currentVersion: "1.0.0",
			wantStatus:     StatusOK,
			wantOK:         true,
			wantSummary:    "satisfies min_version 1.0.0-rc.4",
		},
		{
			name:           "dev build warns without failing",
			minVersion:     "1.0.0-rc.4",
			currentVersion: "dev",
			wantStatus:     StatusWarn,
			wantOK:         true,
			wantSummary:    "development build (dev)",
			wantHint:       "v1.0.0-rc.4",
		},
		{
			name:           "untagged pseudo-version warns without failing",
			minVersion:     "1.0.0-rc.4",
			currentVersion: "0.0.0-20261211105925-afe9f1fc4e2e",
			wantStatus:     StatusWarn,
			wantOK:         true,
			wantSummary:    "development build (0.0.0-20261211105925-afe9f1fc4e2e)",
			wantHint:       "v1.0.0-rc.4",
		},
		{
			name:           "older rc fails with upgrade instructions",
			minVersion:     "1.0.0-rc.4",
			currentVersion: "1.0.0-rc.3",
			wantStatus:     StatusFail,
			wantOK:         false,
			wantSummary:    "older than required min_version 1.0.0-rc.4",
			wantHint:       "go install github.com/leonardo-moraes360/toolbelt/cmd/tb@v1.0.0-rc.4",
		},
		{
			name:           "invalid min_version fails",
			minVersion:     "not-a-semver",
			currentVersion: "1.1.0",
			wantStatus:     StatusFail,
			wantOK:         false,
			wantSummary:    "invalid min_version",
			wantHint:       "valid SemVer",
		},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			runVersionCheckCase(t, tc)
		})
	}
}

func runVersionCheckCase(t *testing.T, tc *versionCheckCase) {
	t.Helper()
	dir := setupDoctorVersionRepo(t, tc.minVersion)
	rep := Run(&Options{
		WorkDir:        dir,
		Environ:        []string{"PATH=/usr/bin"},
		LookPath:       fakeLookPath(map[string]string{"go": "/usr/bin/go", "tb": "/usr/local/bin/tb"}),
		CheckLL:        func() (bool, int, error) { return true, 6, nil },
		CurrentVersion: tc.currentVersion,
	})
	if rep.OK != tc.wantOK {
		t.Fatalf("rep.OK = %v, want %v (checks=%+v)", rep.OK, tc.wantOK, rep.Checks)
	}
	vc := findCheck(t, rep, "version")
	if vc.Status != tc.wantStatus {
		t.Fatalf("version check status = %s (%s), want %s", vc.Status, vc.Summary, tc.wantStatus)
	}
	if tc.wantSummary != "" && !strings.Contains(vc.Summary, tc.wantSummary) {
		t.Errorf("summary %q does not contain %q", vc.Summary, tc.wantSummary)
	}
	if tc.wantHint != "" && !strings.Contains(vc.Hint, tc.wantHint) {
		t.Errorf("hint %q does not contain %q", vc.Hint, tc.wantHint)
	}
}

func setupDoctorVersionRepo(t *testing.T, minVersion string) string {
	t.Helper()
	dir := initDoctorRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var cfgYAML strings.Builder
	if minVersion != "" {
		cfgYAML.WriteString("min_version: " + minVersion + "\n")
	}
	cfgYAML.WriteString("verify:\n  test_cmd: go test ./...\n")
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.EnsureDefaultAntiCheat(tbDir); err != nil {
		t.Fatal(err)
	}
	if _, err := config.RegisterMCP(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}
