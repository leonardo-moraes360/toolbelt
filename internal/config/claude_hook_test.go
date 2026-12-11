package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fixedBashPath() string {
	for _, p := range []string{"/bin/bash", "/usr/bin/bash"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func TestInstallClaudeHookCreatesValidScriptAndSettings(t *testing.T) {
	repo := t.TempDir()
	res, err := InstallClaudeHook(repo)
	if err != nil {
		t.Fatalf("InstallClaudeHook: %v", err)
	}
	if res.ScriptStatus != MCPStatusCreated || res.SettingsStatus != MCPStatusCreated {
		t.Fatalf("statuses = (%s, %s), want (created, created)", res.ScriptStatus, res.SettingsStatus)
	}

	assertEnsureTBScript(t, res.ScriptPath)

	if bash := fixedBashPath(); bash != "" && runtime.GOOS != "windows" {
		if out, err := exec.Command(bash, "-n", res.ScriptPath).CombinedOutput(); err != nil {
			t.Fatalf("bash -n failed: %v\n%s", err, out)
		}
		verifyEnsureTBFastPath(t, bash, repo, res.ScriptPath)
	}

	// Second run is strictly idempotent.
	res2, err := InstallClaudeHook(repo)
	if err != nil {
		t.Fatalf("second InstallClaudeHook: %v", err)
	}
	if res2.ScriptStatus != MCPStatusKept || res2.SettingsStatus != MCPStatusKept {
		t.Fatalf("second run statuses = (%s, %s), want (kept, kept)", res2.ScriptStatus, res2.SettingsStatus)
	}
}

func assertEnsureTBScript(t *testing.T, scriptPath string) {
	t.Helper()
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("stat script: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("script mode = %o, want executable", info.Mode().Perm())
	}
	rawScript, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	scriptStr := string(rawScript)
	for _, needle := range []string{
		"min_version",
		"TB_VERSION",
		"checksums.txt",
		"sha256sum",
		"shasum -a 256",
		"CLAUDE_ENV_FILE",
		"go install",
		"leonardo-moraes360/toolbelt",
	} {
		if !strings.Contains(scriptStr, needle) {
			t.Errorf("ensure-tb.sh missing %q", needle)
		}
	}
}

func verifyEnsureTBFastPath(t *testing.T, bash, repo, scriptPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".toolbelt", "config.yaml"), []byte("min_version: 1.0.0-rc.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubBin := t.TempDir()
	stubTB := filepath.Join(stubBin, "tb")
	if err := os.WriteFile(stubTB, []byte("#!/bin/sh\necho 'toolbelt 1.0.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(t.TempDir(), "claude.env")
	cmd := exec.Command(bash, scriptPath)
	cmd.Dir = repo
	cmd.Env = []string{
		"HOME=" + t.TempDir(),
		"PATH=" + stubBin + ":/usr/bin:/bin",
		"CLAUDE_PROJECT_DIR=" + repo,
		"CLAUDE_ENV_FILE=" + envFile,
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ensure-tb.sh fast path failed: %v\n%s", err, out)
	}
	envContent, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("reading CLAUDE_ENV_FILE: %v", err)
	}
	if !strings.Contains(string(envContent), stubBin) {
		t.Errorf("CLAUDE_ENV_FILE = %q, want PATH export containing %q", envContent, stubBin)
	}
}

func TestInstallClaudeHookPreservesExistingSettingsAndHooks(t *testing.T) {
	repo := t.TempDir()
	claudeDir := filepath.Join(repo, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `{
  "permissions": {
    "allow": ["Bash(go test:*)"]
  },
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": ".claude/hooks/guard.sh"}]}
    ],
    "SessionStart": [
      {"matcher": "", "hooks": [{"type": "command", "command": ".claude/hooks/custom-start.sh"}]}
    ]
  }
}`
	settingsPath := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := InstallClaudeHook(repo)
	if err != nil {
		t.Fatalf("InstallClaudeHook: %v", err)
	}
	if res.SettingsStatus != MCPStatusUpdated {
		t.Fatalf("SettingsStatus = %q, want updated", res.SettingsStatus)
	}

	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid merged JSON: %v\n%s", err, raw)
	}
	if _, ok := doc["permissions"]; !ok {
		t.Fatalf("existing permissions key was lost:\n%s", raw)
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if _, ok := hooks["PreToolUse"]; !ok {
		t.Fatalf("existing PreToolUse hook was lost:\n%s", raw)
	}
	ss, _ := hooks["SessionStart"].([]any)
	if len(ss) != 2 {
		t.Fatalf("expected 2 SessionStart entries, got %d:\n%s", len(ss), raw)
	}
	if !strings.Contains(string(raw), "custom-start.sh") || !strings.Contains(string(raw), ClaudeEnsureScriptRel) {
		t.Fatalf("merged settings missing expected hooks:\n%s", raw)
	}

	// Re-running does not duplicate the SessionStart entry.
	res2, err := InstallClaudeHook(repo)
	if err != nil {
		t.Fatalf("second InstallClaudeHook: %v", err)
	}
	if res2.SettingsStatus != MCPStatusKept {
		t.Fatalf("second SettingsStatus = %q, want kept", res2.SettingsStatus)
	}
}

func TestInstallClaudeHookRefusesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, repo, outside string)
	}{
		{"symlinked .claude dir", setupSymlinkClaudeDir},
		{"symlinked .claude/hooks dir", setupSymlinkHooksDir},
		{"symlinked ensure-tb.sh", setupSymlinkEnsureScript},
		{"symlinked settings.json", setupSymlinkSettingsJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			tc.setup(t, repo, t.TempDir())
			if _, err := InstallClaudeHook(repo); err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("InstallClaudeHook err = %v, want symlink refusal", err)
			}
		})
	}
}

func setupSymlinkClaudeDir(t *testing.T, repo, outside string) {
	t.Helper()
	if err := os.Symlink(outside, filepath.Join(repo, ".claude")); err != nil {
		t.Fatal(err)
	}
}

func setupSymlinkHooksDir(t *testing.T, repo, outside string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, ".claude", "hooks")); err != nil {
		t.Fatal(err)
	}
}

func setupSymlinkEnsureScript(t *testing.T, repo, outside string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, ".claude", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "evil.sh")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(repo, ".claude", "hooks", "ensure-tb.sh")); err != nil {
		t.Fatal(err)
	}
}

func setupSymlinkSettingsJSON(t *testing.T, repo, outside string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "settings.json")
	if err := os.WriteFile(target, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(repo, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
}

func requireBashForHookTest(t *testing.T) (bash, repo, scriptPath string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("bash hook execution tests skipped on Windows")
	}
	bash = fixedBashPath()
	if bash == "" {
		t.Skip("bash not installed at /bin/bash or /usr/bin/bash")
	}
	repo = t.TempDir()
	res, err := InstallClaudeHook(repo)
	if err != nil {
		t.Fatalf("InstallClaudeHook: %v", err)
	}
	return bash, repo, res.ScriptPath
}

func runEnsureTBHook(t *testing.T, bash, repo, scriptPath, binDir string, extraEnv ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(bash, scriptPath)
	cmd.Dir = repo
	env := []string{
		"HOME=" + t.TempDir(),
		"PATH=" + binDir + ":/usr/bin:/bin",
		"CLAUDE_PROJECT_DIR=" + repo,
	}
	env = append(env, extraEnv...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func writeFakeBin(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureTBScriptRejectsInvalidAndMultilineVersion(t *testing.T) {
	bash, repo, scriptPath := requireBashForHookTest(t)
	badVersions := []string{
		"1.0.0\n/../../evil; id",
		"1.0.0\r/evil",
		"01.2.3",
		"not-semver",
	}
	fakeBin := t.TempDir()
	for _, ver := range badVersions {
		out, err := runEnsureTBHook(t, bash, repo, scriptPath, fakeBin, "TB_VERSION="+ver)
		if err == nil {
			t.Fatalf("TB_VERSION=%q unexpectedly succeeded:\n%s", ver, out)
		}
		if !strings.Contains(out, "invalid target version") {
			t.Errorf("TB_VERSION=%q output = %q, want invalid target version", ver, out)
		}
	}
}

func writeFakeReleaseCurl(t *testing.T, dir, asset, checksumHex, payload string) {
	t.Helper()
	writeFakeBin(t, dir, "curl", fmt.Sprintf(`#!/bin/sh
out=""
url=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-o" ]; then out="$2"; shift 2; continue; fi
  url="$1"; shift
done
case "$url" in
  *checksums.txt) printf '%%s  %%s\n' %q %q > "$out" ;;
  *) printf '%%s' %q > "$out" ;;
esac
`, checksumHex, asset, payload))
}

func TestEnsureTBScriptFailsClosedOnSHA256Mismatch(t *testing.T) {
	bash, repo, scriptPath := requireBashForHookTest(t)
	fakeBin := t.TempDir()
	sentinel := filepath.Join(t.TempDir(), "go-called")
	asset := fmt.Sprintf("toolbelt_1.0.0-rc.4_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	writeFakeReleaseCurl(t, fakeBin, asset, strings.Repeat("0", 64), "corrupt-payload")
	writeFakeBin(t, fakeBin, "go", fmt.Sprintf("#!/bin/sh\ntouch %q\nexit 0\n", sentinel))

	out, err := runEnsureTBHook(t, bash, repo, scriptPath, fakeBin, "TB_VERSION=1.0.0-rc.4")
	if err == nil {
		t.Fatalf("expected failure on SHA-256 mismatch, got exit 0:\n%s", out)
	}
	if !strings.Contains(out, "SHA-256 mismatch") {
		t.Errorf("output missing SHA-256 mismatch:\n%s", out)
	}
	if _, statErr := os.Stat(sentinel); statErr == nil {
		t.Fatal("go install fallback was invoked after SHA-256 mismatch")
	}
}

func TestEnsureTBScriptPropagatesGoInstallFailure(t *testing.T) {
	bash, repo, scriptPath := requireBashForHookTest(t)
	fakeBin := t.TempDir()
	writeFakeBin(t, fakeBin, "curl", "#!/bin/sh\nexit 22\n")
	writeFakeBin(t, fakeBin, "go", "#!/bin/sh\necho 'simulated go install failure' >&2\nexit 1\n")

	out, err := runEnsureTBHook(t, bash, repo, scriptPath, fakeBin, "TB_VERSION=1.0.0-rc.4")
	if err == nil {
		t.Fatalf("expected non-zero exit when go install fails, got exit 0:\n%s", out)
	}
	if !strings.Contains(out, "falling back to go install") {
		t.Errorf("output missing go install fallback notice:\n%s", out)
	}
}

func TestEnsureTBScriptPropagatesTarExtractionFailure(t *testing.T) {
	bash, repo, scriptPath := requireBashForHookTest(t)
	fakeBin := t.TempDir()
	sentinel := filepath.Join(t.TempDir(), "go-called")
	payload := "not-a-valid-tarball"
	sum := sha256.Sum256([]byte(payload))
	asset := fmt.Sprintf("toolbelt_1.0.0-rc.4_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	writeFakeReleaseCurl(t, fakeBin, asset, hex.EncodeToString(sum[:]), payload)
	writeFakeBin(t, fakeBin, "go", fmt.Sprintf("#!/bin/sh\ntouch %q\nexit 0\n", sentinel))

	out, err := runEnsureTBHook(t, bash, repo, scriptPath, fakeBin, "TB_VERSION=1.0.0-rc.4")
	if err == nil {
		t.Fatalf("expected non-zero exit when tar extraction fails, got exit 0:\n%s", out)
	}
	if _, statErr := os.Stat(sentinel); statErr == nil {
		t.Fatal("go install fallback should not run after post-checksum tar failure")
	}
}
