package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/merge"
)

func setupCLIVerifyRepo(t *testing.T) string {
	t.Helper()
	dir := mergeRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".toolbelt/tickets/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".toolbelt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".toolbelt", "config.yaml"), []byte("verify:\n  test_cmd: \"test -f ok.txt\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mergeGit(t, dir, "add", "-f", ".gitignore", ".toolbelt/config.yaml")
	mergeGit(t, dir, "commit", "-q", "-m", "add verify config")
	mergeTicket(t, dir, "bad.txt", "no ok.txt yet\n")
	mergeTicket(t, dir, "ok.txt", "ready\n")
	return dir
}

func assertCLIMergeVerifyFlow(t *testing.T, bin, dir string) string {
	t.Helper()
	start := mergeGit(t, dir, "rev-parse", "main")

	failOut, code := runTBJSON(t, bin, dir, nil, "merge", "--verify", "--json", "1")
	if code == 0 || mergeGit(t, dir, "rev-parse", "main") != start {
		t.Fatalf("expected fail-closed verify: code=%d out=%s", code, failOut)
	}
	var failRes struct {
		V       string               `json:"v"`
		Applied bool                 `json:"applied"`
		Receipt *merge.ReceiptRef    `json:"receipt"`
		Verify  *merge.VerifyOutcome `json:"verify"`
	}
	if err := json.Unmarshal(failOut, &failRes); err != nil || failRes.V != envelope.Merge || failRes.Applied || failRes.Receipt == nil || failRes.Verify == nil || failRes.Verify.Passed {
		t.Fatalf("unexpected fail json: %v\n%s", err, failOut)
	}

	passOut, code := runTBJSON(t, bin, dir, nil, "merge", "--verify", "--json", "2")
	if code != 0 || mergeGit(t, dir, "rev-parse", "main") == start {
		t.Fatalf("expected verify pass and advance: code=%d out=%s", code, passOut)
	}
	return failRes.Receipt.ID
}

func assertCLIReceiptsInspect(t *testing.T, bin, dir, failReceiptID string) {
	t.Helper()
	assertCLIReceiptsJSON(t, bin, dir, failReceiptID)
	assertCLIReceiptsTextAndErrors(t, bin, dir, failReceiptID)
}

func assertCLIReceiptsJSON(t *testing.T, bin, dir, failReceiptID string) {
	t.Helper()
	listOut, code := runTBJSON(t, bin, dir, nil, "--json", "merge", "receipts", "list")
	var listDoc struct {
		V     string `json:"v"`
		Total int    `json:"total"`
	}
	if code != 0 || json.Unmarshal(listOut, &listDoc) != nil || listDoc.V != envelope.MergeReceipts || listDoc.Total != 2 {
		t.Fatalf("list json: code=%d out=%s", code, listOut)
	}

	showOut, code := runTBJSON(t, bin, dir, nil, "--json", "merge", "receipts", "show", failReceiptID)
	var showDoc struct {
		V       string         `json:"v"`
		ID      string         `json:"id"`
		Receipt *merge.Receipt `json:"receipt"`
	}
	if code != 0 || json.Unmarshal(showOut, &showDoc) != nil || showDoc.V != envelope.MergeReceipt || showDoc.ID != failReceiptID {
		t.Fatalf("show envelope: code=%d out=%s", code, showOut)
	}
	if showDoc.Receipt == nil || showDoc.Receipt.Verify == nil || showDoc.Receipt.Verify.Passed {
		t.Fatalf("show verify payload: %+v", showDoc.Receipt)
	}
}

func assertCLIReceiptsTextAndErrors(t *testing.T, bin, dir, failReceiptID string) {
	t.Helper()
	if txt, err := runTB(t, bin, dir, "merge", "receipts", "list"); err != nil || !strings.Contains(txt, failReceiptID) {
		t.Fatalf("text list: %v\n%s", err, txt)
	}
	if txt, err := runTB(t, bin, dir, "merge", "receipts", "show", failReceiptID); err != nil || !strings.Contains(txt, "verify: ") {
		t.Fatalf("text show: %v\n%s", err, txt)
	}

	badOut, code := runTBJSON(t, bin, dir, nil, "--json", "merge", "receipts", "show", "../etc/passwd")
	if code != exitUsage || !strings.Contains(string(badOut), `"v":"error/1.0"`) {
		t.Fatalf("bad id: code=%d out=%s", code, badOut)
	}
}

func TestMergeVerifyAndReceiptsCLI(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	t.Setenv(merge.EnvStateDir, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	bin := buildTB(t)
	dir := setupCLIVerifyRepo(t)

	emptyOut, code := runTBJSON(t, bin, dir, nil, "--json", "merge", "receipts", "list")
	var emptyDoc struct {
		V     string `json:"v"`
		Total int    `json:"total"`
	}
	if code != 0 || json.Unmarshal(emptyOut, &emptyDoc) != nil || emptyDoc.V != envelope.MergeReceipts || emptyDoc.Total != 0 {
		t.Fatalf("empty list json: code=%d out=%s", code, emptyOut)
	}

	failID := assertCLIMergeVerifyFlow(t, bin, dir)
	assertCLIReceiptsInspect(t, bin, dir, failID)
}
