package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
)

func TestDoctorCLI_HealthyAndWarnExitZero(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)
	dir := envelopeRepo(t)

	// Initialize config, invariants and .mcp.json.
	for _, args := range [][]string{
		{"init", "--register-mcp"},
		{"mem", "init"},
	} {
		out, code := runTBJSON(t, bin, dir, nil, args...)
		if code != 0 {
			t.Fatalf("tb %v exit %d\n%s", args, code, out)
		}
	}

	// JSON output: doctor/1.0 envelope and exit 0 (ok or warnings only).
	out, code := runTBJSON(t, bin, dir, nil, "doctor", "--json")
	if code != 0 {
		t.Fatalf("tb doctor --json exit %d, want 0\n%s", code, out)
	}
	doc := oneDocument(t, "doctor", out)
	var v string
	_ = json.Unmarshal(doc["v"], &v)
	if v != envelope.Doctor {
		t.Fatalf("v = %q, want %q", v, envelope.Doctor)
	}
	var okVal bool
	_ = json.Unmarshal(doc["ok"], &okVal)
	if !okVal {
		t.Fatalf("ok = false, want true:\n%s", out)
	}

	// Text output also exits 0 and prints summary.
	txt, code := runTBJSON(t, bin, dir, nil, "doctor")
	if code != 0 {
		t.Fatalf("tb doctor exit %d, want 0\n%s", code, txt)
	}
	if !strings.Contains(string(txt), "doctor: OK") {
		t.Fatalf("unexpected text output:\n%s", txt)
	}
}

func TestDoctorCLI_HardFailureExitsOneWithSingleJSONDocAndNoSecretLeak(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)
	dir := envelopeRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgYAML := "verify:\n  test_cmd: tb-missing-binary-xyz\n  require_env:\n    - TB_DOCTOR_MISSING_VAR\n    - TB_DOCTOR_SECRET_TOKEN\n"
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	const secretCanary = "CLI_DOCTOR_SECRET_CANARY_42"
	out, code := runTBJSON(t, bin, dir, []string{"TB_DOCTOR_SECRET_TOKEN=" + secretCanary}, "doctor", "--json")
	if code != 1 {
		t.Fatalf("tb doctor --json exit %d, want 1\n%s", code, out)
	}
	if strings.Contains(string(out), secretCanary) {
		t.Fatalf("doctor --json leaked secret value:\n%s", out)
	}
	doc := oneDocument(t, "doctor fail", out)
	var v string
	_ = json.Unmarshal(doc["v"], &v)
	if v != envelope.Doctor {
		t.Fatalf("v = %q, want %q", v, envelope.Doctor)
	}
	var okVal bool
	_ = json.Unmarshal(doc["ok"], &okVal)
	if okVal {
		t.Fatalf("ok = true, want false:\n%s", out)
	}
}

func TestDoctorCLI_RespectsEnvFlags(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	bin := buildTB(t)
	dir := envelopeRepo(t)
	tbDir := filepath.Join(dir, ".toolbelt")
	if err := os.MkdirAll(tbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgYAML := "verify:\n  test_cmd: go test ./...\n  require_env:\n    - PAPRIKA_CHROMIUM\n"
	if err := os.WriteFile(filepath.Join(tbDir, "config.yaml"), []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without --env PAPRIKA_CHROMIUM (and not in env.allow), fails.
	_, code := runTBJSON(t, bin, dir, []string{"PAPRIKA_CHROMIUM=/opt/chromium"}, "doctor", "--json")
	if code != 1 {
		t.Fatalf("expected exit 1 when PAPRIKA_CHROMIUM is filtered, got %d", code)
	}

	// With --env PAPRIKA_CHROMIUM, passes.
	out, code := runTBJSON(t, bin, dir, []string{"PAPRIKA_CHROMIUM=/opt/chromium"}, "doctor", "--json", "--env", "PAPRIKA_CHROMIUM")
	if code != 0 {
		t.Fatalf("expected exit 0 with --env PAPRIKA_CHROMIUM, got %d\n%s", code, out)
	}
}
