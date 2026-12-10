package doctor

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/mem"
)

func initDoctorRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "t@example.com")
	runGit("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")
	return dir
}

func findCheck(t *testing.T, rep *Report, name string) Check {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("check %q not found in %+v", name, rep.Checks)
	return Check{}
}

func fakeLookPath(avail map[string]string) func(string) (string, error) {
	return func(bin string) (string, error) {
		if p, ok := avail[bin]; ok {
			return p, nil
		}
		return "", errors.New("not found")
	}
}

func TestExtractCommandBinaries(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
	}{
		{"go test ./...", []string{"go"}},
		{"FOO=1 BAR=2 pnpm test && pnpm test:e2e", []string{"pnpm"}},
		{"env -u X -C sub --chdir other FOO=1 cargo clippy || make lint", []string{"cargo", "make"}},
		{"true && ./scripts/test.sh; go vet ./...", []string{"./scripts/test.sh", "go"}},
		{"echo 'hello && bogus' | grep hello", []string{"grep"}},
		{"go test ./... 2>&1", []string{"go"}},
		{"go test ./... >&2 && go vet ./... &>/dev/null", []string{"go"}},
		{"go test ./... 2>&- <&0 &>>out.log", []string{"go"}},
		{"(cd server && go test ./...)", []string{"go"}},
		{"(go test ./...)", []string{"go"}},
		{"# unit tests\ngo test ./...\n# lint\ngolangci-lint run", []string{"go", "golangci-lint"}},
		{"go test ./... # trailing comment", []string{"go"}},
		{"! go vet ./...", []string{"go"}},
		{"2>/dev/null go test ./...", []string{"go"}},
		{"go test $(go list ./...)", []string{"go"}},
		{"FOO=$(echo hi) go test ./...", []string{"go"}},
	}
	for _, tc := range cases {
		got := extractCommandBinaries(tc.cmd)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("extractCommandBinaries(%q) = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

func TestRunHealthyRepo(t *testing.T) {
	dir := initDoctorRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgYAML := "verify:\n  test_cmd: go test ./...\n  build_cmd: go build ./...\n  lint_cmd: go vet ./...\n  require_env:\n    - PAPRIKA_CHROMIUM\nenv:\n  allow:\n    - PAPRIKA_CHROMIUM\n"
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.EnsureDefaultAntiCheat(tbDir); err != nil {
		t.Fatal(err)
	}
	if _, err := config.RegisterMCP(dir); err != nil {
		t.Fatal(err)
	}

	rep := Run(&Options{
		WorkDir:  dir,
		Environ:  []string{"PATH=/usr/bin", "PAPRIKA_CHROMIUM=/opt/chromium"},
		LookPath: fakeLookPath(map[string]string{"go": "/usr/bin/go", "tb": "/usr/local/bin/tb"}),
		CheckLL:  func() (bool, int, error) { return true, 6, nil },
	})
	if !rep.OK || rep.Status != StatusOK {
		t.Fatalf("expected healthy OK report, got ok=%v status=%s checks=%+v", rep.OK, rep.Status, rep.Checks)
	}
	for _, c := range rep.Checks {
		if c.Status != StatusOK {
			t.Errorf("check %s = %s (%s), want ok", c.Name, c.Status, c.Summary)
		}
	}
}

func TestRunWarningsKeepOKTrue(t *testing.T) {
	dir := initDoctorRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Unknown key + bench pointing at missing directory (dogfood #68).
	cfgYAML := "verify:\n  test_cmd: go test ./...\nbench:\n  tasks_dir: bench/missing-tasks\nlogging:\n  level: debug\n"
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	rep := Run(&Options{
		WorkDir:  dir,
		Environ:  []string{"PATH=/usr/bin"},
		LookPath: fakeLookPath(map[string]string{"go": "/usr/bin/go"}),
		CheckLL:  func() (bool, int, error) { return false, 0, errors.New("unsupported") },
	})
	if !rep.OK || rep.Status != StatusWarn {
		t.Fatalf("expected ok=true status=warn, got ok=%v status=%s", rep.OK, rep.Status)
	}
	cfgCheck := findCheck(t, rep, "config")
	if cfgCheck.Status != StatusWarn {
		t.Fatalf("config = %s (%s), want warn", cfgCheck.Status, cfgCheck.Summary)
	}
	if !strings.Contains(cfgCheck.Summary, "logging") || !strings.Contains(cfgCheck.Summary, "bench.tasks_dir") {
		t.Fatalf("config summary should report unknown key and missing bench dir: %s", cfgCheck.Summary)
	}
	if findCheck(t, rep, "invariants").Status != StatusWarn {
		t.Fatalf("missing invariants should be warn")
	}
	if findCheck(t, rep, "sandbox").Status != StatusWarn {
		t.Fatalf("unavailable landlock should be warn")
	}
	if findCheck(t, rep, "mcp").Status != StatusWarn {
		t.Fatalf("missing .mcp.json should be warn")
	}
}

func TestRunHardFailuresAndNoSecretLeaks(t *testing.T) {
	dir := initDoctorRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgYAML := "verify:\n  test_cmd: missing-runner test\n  require_env:\n    - MISSING_BROWSER\n    - SECRET_API_TOKEN\n"
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tbDir, "invariants.yaml"), []byte("version: 1\ninvariants:\n  - id: \"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".mcp.json"), []byte("{invalid json"), 0o644); err != nil {
		t.Fatal(err)
	}

	const secretCanary = "SUPER_SECRET_TOKEN_CANARY_555"
	rep := Run(&Options{
		WorkDir:  dir,
		Environ:  []string{"PATH=/usr/bin", "SECRET_API_TOKEN=" + secretCanary},
		LookPath: fakeLookPath(map[string]string{}),
		CheckLL:  func() (bool, int, error) { return true, 6, nil },
	})
	if rep.OK || rep.Status != StatusFail {
		t.Fatalf("expected fail report, got ok=%v status=%s", rep.OK, rep.Status)
	}
	for _, name := range []string{"verify_toolchain", "verify_env", "invariants", "mcp"} {
		if c := findCheck(t, rep, name); c.Status != StatusFail {
			t.Errorf("check %s = %s (%s), want fail", name, c.Status, c.Summary)
		}
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secretCanary) {
		t.Fatalf("doctor report leaked secret value:\n%s", raw)
	}
}

func TestRunOutsideGitRepoFailsGitCheck(t *testing.T) {
	dir := t.TempDir()
	rep := Run(&Options{
		WorkDir:  dir,
		Environ:  []string{"PATH=/usr/bin"},
		LookPath: fakeLookPath(map[string]string{"go": "/usr/bin/go"}),
		CheckLL:  func() (bool, int, error) { return true, 6, nil },
	})
	if rep.OK || rep.Status != StatusFail {
		t.Fatalf("expected fail outside git repo, got ok=%v status=%s", rep.OK, rep.Status)
	}
	if c := findCheck(t, rep, "git"); c.Status != StatusFail {
		t.Fatalf("git check = %s, want fail", c.Status)
	}
}

func TestRunVerifyEnvPathExecAndHint(t *testing.T) {
	dir := initDoctorRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	execBin := filepath.Join(dir, "fake-chromium")
	if err := os.WriteFile(execBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(dir, "does-not-exist-canary")
	cfgYAML := `verify:
  test_cmd: go test ./...
  require_env:
    - name: PAPRIKA_CHROMIUM
      kind: exec
      hint: "export PAPRIKA_CHROMIUM=$(which chromium)"
    - name: DATA_PATH
      kind: path
      hint: "export DATA_PATH=/path/to/data"
env:
  allow:
    - PAPRIKA_CHROMIUM
    - DATA_PATH
`
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	failRep := Run(&Options{
		WorkDir:  dir,
		Environ:  []string{"PATH=/usr/bin", "PAPRIKA_CHROMIUM=" + dir, "DATA_PATH=" + missingPath},
		LookPath: fakeLookPath(map[string]string{"go": "/usr/bin/go"}),
		CheckLL:  func() (bool, int, error) { return true, 6, nil },
	})
	envChk := findCheck(t, failRep, "verify_env")
	if envChk.Status != StatusFail {
		t.Fatalf("verify_env = %s (%s), want fail", envChk.Status, envChk.Summary)
	}
	if !strings.Contains(envChk.Hint, "which chromium") || !strings.Contains(envChk.Hint, "DATA_PATH") {
		t.Fatalf("expected custom hints in doctor check, got %q", envChk.Hint)
	}
	if strings.Contains(envChk.Summary, missingPath) || strings.Contains(envChk.Hint, missingPath) {
		t.Fatalf("doctor leaked env path value: %+v", envChk)
	}

	okRep := Run(&Options{
		WorkDir:  dir,
		Environ:  []string{"PATH=/usr/bin", "PAPRIKA_CHROMIUM=" + execBin, "DATA_PATH=" + execBin},
		LookPath: fakeLookPath(map[string]string{"go": "/usr/bin/go"}),
		CheckLL:  func() (bool, int, error) { return true, 6, nil },
	})
	if c := findCheck(t, okRep, "verify_env"); c.Status != StatusOK {
		t.Fatalf("verify_env with valid exec/path = %s (%s), want ok", c.Status, c.Summary)
	}
}
