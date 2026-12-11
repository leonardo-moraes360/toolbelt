package lab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type stubRunner struct {
	stdout []byte
	stderr []byte
	err    error
}

func (s stubRunner) Run(_ context.Context, _ ...string) (stdout, stderr []byte, err error) {
	return s.stdout, s.stderr, s.err
}

// TestProbePodmanFailClosed asserts the podman tier is fail-closed: when it is
// unavailable, ProbePodman reports unavailable with a non-empty remediation and
// never claims availability (A1).
func TestProbePodmanFailClosed(t *testing.T) {
	a := ProbePodman()
	if !a.Available && a.Remediation == "" {
		t.Error("unavailable podman tier must carry a remediation")
	}
	if a.Tier != TierPodman {
		t.Errorf("tier = %q, want podman", a.Tier)
	}
}

func TestProbePodmanDisableEnv(t *testing.T) {
	t.Setenv(EnvPodmanDisable, "1")
	a := probePodmanReal()
	if a.Available || !strings.Contains(a.Remediation, EnvPodmanDisable) {
		t.Fatalf("expected disabled fail-closed availability, got %+v", a)
	}
}

func TestProbePodmanWithRunnerMatrix(t *testing.T) {
	cases := []struct {
		name     string
		runner   stubRunner
		wantOK   bool
		wantHint string
	}{
		{
			name:   "rootless v2 with controllers",
			runner: stubRunner{stdout: []byte(`{"host":{"cgroupVersion":"v2","cgroupControllers":["cpu","memory","pids","io"],"security":{"rootless":true}}}`)},
			wantOK: true,
		},
		{
			name:     "rootful podman refused",
			runner:   stubRunner{stdout: []byte(`{"host":{"cgroupVersion":"v2","cgroupControllers":["cpu","memory","pids"],"security":{"rootless":false}}}`)},
			wantHint: "rootless",
		},
		{
			name:     "cgroups v1 refused",
			runner:   stubRunner{stdout: []byte(`{"host":{"cgroupVersion":"v1","cgroupControllers":["cpu","memory","pids"],"security":{"rootless":true}}}`)},
			wantHint: "v2",
		},
		{
			name:     "missing cgroup controllers refused",
			runner:   stubRunner{stdout: []byte(`{"host":{"cgroupVersion":"v2","cgroupControllers":["pids"],"security":{"rootless":true}}}`)},
			wantHint: "cpu, memory",
		},
		{
			name:     "invalid json refused",
			runner:   stubRunner{stdout: []byte(`not-json`)},
			wantHint: "invalid JSON",
		},
		{
			name:     "podman info error refused",
			runner:   stubRunner{stderr: []byte("cannot connect\ndetail"), err: errors.New("exit 125")},
			wantHint: "cannot connect",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := probePodmanWithRunner(context.Background(), tc.runner)
			if got.Available != tc.wantOK {
				t.Fatalf("Available = %v, want %v (remediation=%q)", got.Available, tc.wantOK, got.Remediation)
			}
			if tc.wantHint != "" && !strings.Contains(got.Remediation, tc.wantHint) {
				t.Errorf("Remediation = %q, want substring %q", got.Remediation, tc.wantHint)
			}
		})
	}
}

func TestResolvePodmanBinPrefersFixedCandidates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix executable permissions test")
	}
	fixedDir := t.TempDir()
	pathDir := t.TempDir()
	fixedBin := filepath.Join(fixedDir, "podman")
	pathBin := filepath.Join(pathDir, "podman")
	for _, p := range []string{fixedBin, pathBin} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prev := podmanCandidates
	podmanCandidates = []string{fixedBin}
	t.Cleanup(func() { podmanCandidates = prev })
	t.Setenv("PATH", pathDir)

	got, err := resolvePodmanBin()
	if err != nil {
		t.Fatalf("resolvePodmanBin: %v", err)
	}
	if got != fixedBin {
		t.Errorf("resolved %q, want fixed candidate %q", got, fixedBin)
	}
}

func TestProbePodmanOverride(t *testing.T) {
	restore := podmanProbe
	defer func() { podmanProbe = restore }()

	podmanProbe = func() Availability { return Availability{Tier: TierPodman, Available: true} }
	if a := ProbePodman(); !a.Available {
		t.Error("override should report available")
	}

	podmanProbe = func() Availability {
		return Availability{Tier: TierPodman, Remediation: "nope"}
	}
	if a := ProbePodman(); a.Available || a.Remediation != "nope" {
		t.Errorf("override should report unavailable with remediation, got %+v", a)
	}
}
