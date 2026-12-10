package config

import (
	"encoding/json"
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
