package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
)

func TestInitJSONClaudeHook(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir := t.TempDir()
	writeInitFixture(t, dir, map[string]string{"go.mod": "module example.com/demo\n\ngo 1.22\n"})

	payload := runInitJSON(t, tbBin, dir, nil, "--claude-hook")
	hookObj, ok := payload["claude_hook"].(map[string]any)
	if !ok {
		t.Fatalf("claude_hook field missing from init --json: %v", payload)
	}
	if hookObj["script_status"] != "created" || hookObj["settings_status"] != "created" {
		t.Fatalf("unexpected claude_hook payload: %v", hookObj)
	}

	rawSettings, err := os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawSettings), "SessionStart") || !strings.Contains(string(rawSettings), ".claude/hooks/ensure-tb.sh") {
		t.Fatalf("settings.json missing SessionStart hook:\n%s", rawSettings)
	}

	// Second run is idempotent.
	payload2 := runInitJSON(t, tbBin, dir, nil, "--claude-hook")
	hookObj2, _ := payload2["claude_hook"].(map[string]any)
	if hookObj2["script_status"] != "kept" || hookObj2["settings_status"] != "kept" {
		t.Fatalf("second run statuses = %v, want kept/kept", hookObj2)
	}

	// --claude-hook with --global is refused.
	cmd := exec.Command(tbBin, "init", "--global", "--claude-hook")
	cmd.Dir = dir
	if err := cmd.Run(); err == nil {
		t.Fatal("expected error for init --global --claude-hook")
	}
}

func TestBusStatusAndMembersCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin := buildTB(t)
	dir := t.TempDir()
	busCLISetup(t, tbBin, dir)

	// tb bus status --json returns agents with tb_version.
	var st bus.LeaseStatus
	unmarshalOut(t, runBus(t, tbBin, dir, "status", "fx"), &st)
	if len(st.Agents) < 1 {
		t.Fatalf("expected >= 1 agent in status, got %+v", st.Agents)
	}
	if st.Agents[0].TBVersion == "" {
		t.Fatalf("expected tb_version recorded on agent: %+v", st.Agents[0])
	}

	// tb bus members --json returns MembersStatus.
	var ms bus.MembersStatus
	unmarshalOut(t, runBus(t, tbBin, dir, "members", "fx"), &ms)
	if ms.Channel != "fx" || len(ms.Members) < 1 {
		t.Fatalf("unexpected members status: %+v", ms)
	}

	// Simulate another member on an older version directly in the SQLite store.
	s, err := bus.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.SetTBVersion(func() string { return "0.9.0" })
	inv, err := s.CreateInvite("fx", bus.RoleWorker, "old-worker", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join("fx", inv.Code, &bus.AgentCard{Name: "old-worker"}, ""); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	// Both JSON and text outputs report version_drift.
	var driftStatus bus.LeaseStatus
	unmarshalOut(t, runBus(t, tbBin, dir, "status", "fx"), &driftStatus)
	if driftStatus.VersionDrift == nil || !strings.Contains(driftStatus.VersionDrift.Warning, "version_drift") {
		t.Fatalf("expected version_drift in status --json: %+v", driftStatus)
	}

	txtCmd := exec.Command(tbBin, "bus", "members", "fx")
	txtCmd.Dir = dir
	txtOut, err := txtCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tb bus members fx: %v\n%s", err, txtOut)
	}
	if !strings.Contains(string(txtOut), "version_drift") || !strings.Contains(string(txtOut), "tb_version=0.9.0") {
		t.Fatalf("members text output missing version_drift/tb_version:\n%s", txtOut)
	}
}

func TestDoctorCLI_MinVersion(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	dir := envelopeRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Default build (whether tagged, dev, or untagged 0.0.0 Go pseudo-version
	// in a shallow CI checkout) must not fail when min_version is 1.0.0-rc.4.
	defaultBin := buildTB(t)
	writeDoctorMinVersion(t, tbDir, "1.0.0-rc.4")
	outDefault, codeDefault := runTBJSON(t, defaultBin, dir, nil, "doctor", "--json")
	if codeDefault != 0 {
		t.Fatalf("tb doctor --json with default build exit %d, want 0\n%s", codeDefault, outDefault)
	}
	assertDoctorHasVersionStatus(t, outDefault, true, "ok", "warn")

	// Untagged 0.0.0 Go pseudo-version warns transparently (exit 0) even
	// against a high min_version.
	pseudoBin := buildTBWithVersion(t, "0.0.0-20261211105925-afe9f1fc4e2e")
	writeDoctorMinVersion(t, tbDir, "99.0.0")
	outPseudo, codePseudo := runTBJSON(t, pseudoBin, dir, nil, "doctor", "--json")
	if codePseudo != 0 {
		t.Fatalf("untagged pseudo-version build should warn, not fail: exit %d\n%s", codePseudo, outPseudo)
	}
	assertDoctorHasVersionStatus(t, outPseudo, true, "warn")

	// Release-versioned binary is deterministic regardless of git clone depth:
	// ok when satisfied, fail (exit 1) with upgrade hint when older.
	relBin := buildTBWithVersion(t, "1.0.0-rc.4")
	writeDoctorMinVersion(t, tbDir, "1.0.0-rc.4")
	outOK, codeOK := runTBJSON(t, relBin, dir, nil, "doctor", "--json")
	if codeOK != 0 {
		t.Fatalf("tb doctor --json with satisfied min_version exit %d, want 0\n%s", codeOK, outOK)
	}
	assertDoctorHasVersionStatus(t, outOK, true, "ok")

	writeDoctorMinVersion(t, tbDir, "99.0.0")
	outFail, codeFail := runTBJSON(t, relBin, dir, nil, "doctor", "--json")
	if codeFail != 1 || !strings.Contains(string(outFail), "v99.0.0") {
		t.Fatalf("tb doctor --json with min_version 99.0.0 exit %d, want 1 with v99.0.0 hint:\n%s", codeFail, outFail)
	}
	assertDoctorHasVersionStatus(t, outFail, false, "fail")
}

func buildTBWithVersion(t *testing.T, ver string) string {
	t.Helper()
	return buildTBArgs(t, "-ldflags", "-X github.com/leonardo-moraes360/toolbelt/internal/version.Version="+ver)
}

func writeDoctorMinVersion(t *testing.T, tbDir, minVer string) {
	t.Helper()
	cfgYAML := "min_version: " + minVer + "\nverify:\n  test_cmd: go test ./...\n"
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertDoctorHasVersionStatus(t *testing.T, out []byte, wantOK bool, allowed ...string) {
	t.Helper()
	var rep struct {
		OK     bool `json:"ok"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(out, &rep); err != nil {
		t.Fatalf("unmarshal doctor json: %v\n%s", err, out)
	}
	if rep.OK != wantOK {
		t.Fatalf("expected ok=%v: %s", wantOK, out)
	}
	for _, c := range rep.Checks {
		if c.Name != "version" {
			continue
		}
		for _, want := range allowed {
			if c.Status == want {
				return
			}
		}
	}
	t.Fatalf("expected version check with status in %v:\n%s", allowed, out)
}
