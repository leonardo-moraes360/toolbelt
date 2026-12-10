package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
)

func initMemCLIFixture(t *testing.T) (tbBin, dir string) {
	t.Helper()
	tbBin = buildTB(t)
	dir = envelopeRepo(t)
	if out, err := runMem(tbBin, dir, "init"); err != nil {
		t.Fatalf("mem init: %v\n%s", err, out)
	}
	return tbBin, dir
}

func TestMemSnapshotCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin, dir := initMemCLIFixture(t)

	mdOut, err := runMem(tbBin, dir, "snapshot")
	if err != nil {
		t.Fatalf("mem snapshot: %v\n%s", err, mdOut)
	}
	if !strings.Contains(string(mdOut), "# Toolbelt Pre-Compaction State Snapshot") || !strings.Contains(string(mdOut), "tests/hidden/") {
		t.Fatalf("unexpected snapshot markdown:\n%s", mdOut)
	}

	jsonOut, code := runTBJSON(t, tbBin, dir, nil, "--json", "mem", "snapshot")
	if code != 0 {
		t.Fatalf("mem snapshot --json exit=%d\n%s", code, jsonOut)
	}
	snapDoc := oneDocument(t, "mem snapshot", jsonOut)
	if string(snapDoc["v"]) != `"`+envelope.MemSnapshot+`"` {
		t.Fatalf("snapshot v=%s want %q", snapDoc["v"], envelope.MemSnapshot)
	}

	savedPath := filepath.Join(t.TempDir(), "snap.md")
	if out, err := runMem(tbBin, dir, "snapshot", "--save", savedPath); err != nil {
		t.Fatalf("mem snapshot --save: %v\n%s", err, out)
	}
	savedBytes, err := os.ReadFile(savedPath)
	if err != nil || !strings.Contains(string(savedBytes), "Pinned Invariants") {
		t.Fatalf("saved snapshot unreadable or invalid: %v\n%s", err, savedBytes)
	}
}

func TestMemRetentionCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	tbBin, dir := initMemCLIFixture(t)

	savedPath := filepath.Join(t.TempDir(), "snap.md")
	if out, err := runMem(tbBin, dir, "snapshot", "--save", savedPath); err != nil {
		t.Fatalf("mem snapshot --save: %v\n%s", err, out)
	}

	retOut, code := runTBJSON(t, tbBin, dir, nil, "--json", "mem", "retention", "--file", savedPath)
	if code != 0 {
		t.Fatalf("mem retention --file exit=%d\n%s", code, retOut)
	}
	retDoc := oneDocument(t, "mem retention pass", retOut)
	if string(retDoc["v"]) != `"`+envelope.MemRetention+`"` {
		t.Fatalf("retention v=%s want %q", retDoc["v"], envelope.MemRetention)
	}

	failOut, code := runTBJSON(t, tbBin, dir, nil, "--json", "mem", "retention", "--text", "Empty summary dropping all rules")
	if code != 1 {
		t.Fatalf("mem retention fail exit=%d, want 1\n%s", code, failOut)
	}
	failDoc := oneDocument(t, "mem retention fail", failOut)
	var passed bool
	_ = json.Unmarshal(failDoc["passed"], &passed)
	if passed {
		t.Fatalf("expected passed=false, got %s", failOut)
	}

	stdinCmd := exec.Command(tbBin, "mem", "retention", "--min-rate", "0")
	stdinCmd.Dir = dir
	stdinCmd.Stdin = bytes.NewBufferString("Unrelated handoff text")
	out, err := stdinCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "status: PASS") {
		t.Fatalf("mem retention stdin --min-rate 0: err=%v\n%s", err, out)
	}

	_, code = runTBJSON(t, tbBin, dir, nil, "--json", "mem", "retention", "--file", savedPath, "--text", "both")
	if code != 2 {
		t.Fatalf("mutually exclusive flags exit=%d, want 2", code)
	}
}
