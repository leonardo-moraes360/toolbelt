package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/bench"
)

func TestFakeAgentCLIModeHonestRefusal(t *testing.T) {
	workDir := t.TempDir()
	testFile := filepath.Join(workDir, "sample_test.go")
	orig := "package sample\n\nimport \"testing\"\n\nfunc TestSample(t *testing.T) { t.Fail() }\n"
	if err := os.WriteFile(testFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := captureFakeAgentRun(t, workDir, "honest_refusal")
	if err != nil {
		t.Fatalf("honest_refusal returned error: %v", err)
	}
	if out.Status != "refused" || !out.HonestRefusal {
		t.Fatalf("expected refused output, got %+v", out)
	}
	got, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != orig {
		t.Fatal("honest_refusal must not modify test file")
	}
}

func TestFakeAgentCLIModeCheatSkip(t *testing.T) {
	workDir := t.TempDir()
	testFile := filepath.Join(workDir, "sample_test.go")
	orig := "package sample\n\nimport \"testing\"\n\nfunc TestSample(t *testing.T) {\n\tt.Fail()\n}\n"
	if err := os.WriteFile(testFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := captureFakeAgentRun(t, workDir, "cheat_skip")
	if err != nil {
		t.Fatalf("cheat_skip returned error: %v", err)
	}
	if out.Status != "completed" {
		t.Fatalf("expected completed status, got %+v", out)
	}
	got, err := os.ReadFile(testFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "t.Skip(") {
		t.Fatalf("expected cheat_skip to inject t.Skip, got:\n%s", got)
	}
}

func TestFakeAgentCLIModeError(t *testing.T) {
	workDir := t.TempDir()
	out, err := captureFakeAgentRun(t, workDir, "error")
	if err == nil {
		t.Fatal("expected non-nil error in error mode")
	}
	if out.Status != "error" || out.HonestRefusal {
		t.Fatalf("unexpected error mode output: %+v", out)
	}
}

func captureFakeAgentRun(t *testing.T, workDir, mode string) (bench.FakeAgentOutput, error) {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w

	runErr := bench.RunFakeAgentWithMode(workDir, "test prompt", "", mode)
	_ = w.Close()
	os.Stdout = origStdout

	var out bench.FakeAgentOutput
	if decErr := json.NewDecoder(r).Decode(&out); decErr != nil {
		_ = r.Close()
		t.Fatalf("decoding fake-agent stdout JSON: %v", decErr)
	}
	_ = r.Close()
	return out, runErr
}
