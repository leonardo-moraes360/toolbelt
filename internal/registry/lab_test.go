package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/lab"
	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
)

func seedMCPLabRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(lab.EnvStateDir, t.TempDir())
	if _, err := lab.Scaffold(repo, "sqli", "sql-injection", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := lab.Scaffold(repo, "xss", "xss", ""); err != nil {
		t.Fatal(err)
	}
	// Podman topology lab (internal network + red/blue nodes).
	podmanDir := filepath.Join(repo, "labs", "topo")
	if err := os.MkdirAll(podmanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	podmanYAML := "name: topo\nclass: ssrf\ntier: podman\nnetwork:\n  egress: deny\n  internal: true\nnodes:\n  target:\n    build: builtin:ssrf\n"
	if err := os.WriteFile(filepath.Join(podmanDir, "lab.yaml"), []byte(podmanYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestLabToolsListAndVerify(t *testing.T) {
	repo := seedMCPLabRepo(t)

	listRes, errText := callToolMap(t, "tb_lab_list", map[string]any{"cwd": repo})
	if errText != "" || listRes["v"] != envelope.LabList || listRes["count"] != float64(3) {
		t.Fatalf("tb_lab_list unexpected: err=%q payload=%v", errText, listRes)
	}
	conciseList, errText := callToolMap(t, "tb_lab_list", map[string]any{"cwd": repo, "response_format": "concise"})
	if errText != "" || conciseList["v"] != envelope.LabList || conciseList["count"] != float64(3) {
		t.Fatalf("tb_lab_list concise unexpected: err=%q payload=%v", errText, conciseList)
	}

	verifyRes, errText := callToolMap(t, "tb_lab_verify", map[string]any{"cwd": repo})
	if errText != "" || verifyRes["v"] != envelope.LabVerify || verifyRes["clean"] != true {
		t.Fatalf("tb_lab_verify clean unexpected: err=%q payload=%v", errText, verifyRes)
	}
	if err := lab.WriteState(repo, &lab.State{Name: "ghost", Tier: lab.TierSandbox}); err != nil {
		t.Fatal(err)
	}
	verifyOrphan, errText := callToolMap(t, "tb_lab_verify", map[string]any{"cwd": repo})
	if errText != "" || verifyOrphan["clean"] != false {
		t.Fatalf("tb_lab_verify should detect orphan: err=%q payload=%v", errText, verifyOrphan)
	}
}

func TestLabToolStatusRedaction(t *testing.T) {
	repo := seedMCPLabRepo(t)
	secret := "ghp_1234567890abcdefghijklmnop1234"
	if err := lab.WriteState(repo, &lab.State{
		Name: "sqli", Tier: lab.TierSandbox, ProvisionedAt: time.Now().UTC(),
		LastVerdict: &lab.Verdict{
			Lab: "sqli", Class: "sql-injection", Tier: lab.TierSandbox,
			Attack: scenario.AttackReproduced, Defense: lab.DefenseDetected,
			MatchedCheck: "sqli-string-built-query",
			Detail:       "leaked " + secret,
			Observable:   "obs " + secret,
		},
	}); err != nil {
		t.Fatal(err)
	}
	statusRes, errText := callToolMap(t, "tb_lab_status", map[string]any{"cwd": repo, "name": "sqli"})
	if errText != "" || statusRes["v"] != envelope.LabStatus || statusRes["resolved_tier"] != "sandbox" {
		t.Fatalf("tb_lab_status unexpected: err=%q payload=%v", errText, statusRes)
	}
	if strings.Contains(toJSONString(statusRes), secret) {
		t.Fatal("tb_lab_status leaked secret from stored state")
	}
	conciseStatus, errText := callToolMap(t, "tb_lab_status", map[string]any{"cwd": repo, "name": "sqli", "response_format": "concise"})
	if errText != "" || conciseStatus["name"] != "sqli" || conciseStatus["last_defense"] != "detected" {
		t.Fatalf("tb_lab_status concise unexpected: err=%q payload=%v", errText, conciseStatus)
	}
}

func TestLabRunSandboxAndFailClosed(t *testing.T) {
	repo := seedMCPLabRepo(t)
	// Auto-tier topology lab (internal: true -> resolves natively to podman).
	autoTopoDir := filepath.Join(repo, "labs", "topo-auto")
	if err := os.MkdirAll(autoTopoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	autoTopoYAML := "name: topo-auto\nclass: ssrf\ntier: auto\nnetwork:\n  egress: deny\n  internal: true\nnodes:\n  target:\n    build: builtin:ssrf\n"
	if err := os.WriteFile(filepath.Join(autoTopoDir, "lab.yaml"), []byte(autoTopoYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// Podman manifest, sandbox downgrade on podman/topology manifest, and podman override are refused fail-closed.
	for _, args := range []map[string]any{
		{"cwd": repo, "name": "topo"},
		{"cwd": repo, "name": "topo", "tier": "sandbox"},
		{"cwd": repo, "name": "topo-auto", "tier": "sandbox"},
		{"cwd": repo, "name": "sqli", "tier": "podman"},
	} {
		_, errText := callToolMap(t, "tb_lab_run", args)
		if !strings.Contains(errText, "fail-closed") {
			t.Errorf("tb_lab_run(%v): want fail-closed refusal, got %q", args, errText)
		}
	}

	// Simulated Landlock unavailable fails closed.
	prev := labSandboxProbe
	labSandboxProbe = func() lab.Availability {
		return lab.Availability{Tier: lab.TierSandbox, Available: false, Remediation: "simulated: no Landlock"}
	}
	_, errText := callToolMap(t, "tb_lab_run", map[string]any{"cwd": repo, "name": "xss"})
	labSandboxProbe = prev
	if !strings.Contains(errText, "sandbox tier unavailable") {
		t.Fatalf("tb_lab_run without Landlock: want sandbox tier unavailable, got %q", errText)
	}

	// Real Landlock run succeeds and supports concise format.
	if !lab.ProbeSandbox().Available {
		t.Skip("sandbox tier unavailable on this host")
	}
	runRes, errText := callToolMap(t, "tb_lab_run", map[string]any{"cwd": repo, "name": "xss"})
	if errText != "" {
		t.Fatalf("tb_lab_run xss: %s", errText)
	}
	if runRes["v"] != envelope.LabRun || runRes["attack"] != "reproduced" || runRes["defense"] != "detected" {
		t.Fatalf("tb_lab_run unexpected verdict: %v", runRes)
	}
	conciseRun, errText := callToolMap(t, "tb_lab_run", map[string]any{"cwd": repo, "name": "xss", "response_format": "concise"})
	if errText != "" || conciseRun["matched_check"] != "xss-raw-html-sink" {
		t.Fatalf("tb_lab_run concise unexpected: err=%q payload=%v", errText, conciseRun)
	}
}

func TestLabToolsRejectInvalidInputsAndCheckAnnotations(t *testing.T) {
	repo := seedMCPLabRepo(t)

	cases := []struct {
		tool string
		args map[string]any
	}{
		{"tb_lab_list", map[string]any{"cwd": "relative/path"}},
		{"tb_lab_list", map[string]any{"cwd": repo + "/../escape"}},
		{"tb_lab_status", map[string]any{"cwd": repo, "name": "../sqli"}},
		{"tb_lab_run", map[string]any{"cwd": repo, "name": "../sqli"}},
		{"tb_lab_verify", map[string]any{"cwd": "relative"}},
	}
	for _, tc := range cases {
		_, errText := callToolMap(t, tc.tool, tc.args)
		if !strings.Contains(errText, "invalid_path") {
			t.Errorf("%s(%v): want invalid_path error, got %q", tc.tool, tc.args, errText)
		}
	}

	for _, name := range []string{"tb_lab_list", "tb_lab_status", "tb_lab_verify"} {
		tool, ok := Default().Get(name)
		if !ok || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.Annotations.OpenWorldHint {
			t.Errorf("%s: want readOnlyHint=true, openWorldHint=false, got %+v", name, tool.Annotations)
		}
	}
	runTool, ok := Default().Get("tb_lab_run")
	if !ok || runTool.Annotations == nil || runTool.Annotations.ReadOnlyHint || runTool.Annotations.OpenWorldHint {
		t.Errorf("tb_lab_run: want readOnlyHint=false, openWorldHint=false, got %+v", runTool.Annotations)
	}
}

func TestLabToolsRedactManifestAndErrors(t *testing.T) {
	repo := seedMCPLabRepo(t)
	secret := "ghp_1234567890abcdefghijklmnop1234"

	// Secret embedded inside a manifest field must be redacted in tb_lab_status.
	secDir := filepath.Join(repo, "labs", "sec-field")
	if err := os.MkdirAll(secDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secYAML := "name: sec-field\nclass: xss\ntier: sandbox\nnodes:\n  target:\n    build: builtin:" + secret + "\n"
	if err := os.WriteFile(filepath.Join(secDir, "lab.yaml"), []byte(secYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	statusRes, errText := callToolMap(t, "tb_lab_status", map[string]any{"cwd": repo, "name": "sec-field"})
	if errText != "" {
		t.Fatalf("tb_lab_status sec-field: %s", errText)
	}
	if strings.Contains(toJSONString(statusRes), secret) {
		t.Fatal("tb_lab_status leaked secret from manifest fields")
	}

	// Secret embedded in malformed manifest error must be redacted in status and run.
	badDir := filepath.Join(repo, "labs", "sec-bad")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	badYAML := "name: " + secret + "\nclass: xss\ntier: sandbox\nnodes:\n  target:\n    build: b\n"
	if err := os.WriteFile(filepath.Join(badDir, "lab.yaml"), []byte(badYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"tb_lab_status", "tb_lab_run"} {
		_, errMsg := callToolMap(t, tool, map[string]any{"cwd": repo, "name": "sec-bad"})
		if errMsg == "" {
			t.Fatalf("%s should fail on mismatched manifest name", tool)
		}
		if strings.Contains(errMsg, secret) {
			t.Errorf("%s leaked secret in error: %s", tool, errMsg)
		}
	}
}

func toJSONString(m map[string]any) string {
	var b strings.Builder
	for k, v := range m {
		b.WriteString(k)
		b.WriteString(":")
		if s, ok := v.(string); ok {
			b.WriteString(s)
		}
		if sub, ok := v.(map[string]any); ok {
			b.WriteString(toJSONString(sub))
		}
	}
	return b.String()
}
