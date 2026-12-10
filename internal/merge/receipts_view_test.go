package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiptsReadOnlyEmptyDir(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	t.Setenv(EnvStateDir, stateDir)
	dir := newRepo(t)

	list, err := ListReceipts(dir, DefaultReceiptListLimit)
	if err != nil {
		t.Fatalf("ListReceipts empty: %v", err)
	}
	if list.Total != 0 || len(list.Receipts) != 0 {
		t.Fatalf("expected empty list, got %+v", list)
	}
	// Must stay strictly read-only: stateDir must not be created.
	if _, err := os.Stat(stateDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ListReceipts created stateDir: %v", err)
	}
}

func TestReceiptsListShowAndRedact(t *testing.T) {
	t.Setenv(EnvStateDir, t.TempDir())
	dir := newRepo(t)

	secret := "ghp_9999999999abcdefghij1234567890"
	r1, err := writeReceipt(dir, &Receipt{
		V: receiptVersion, CreatedAt: "2026-12-10T10:00:00Z",
		Target: "main", StartSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Strategy: string(StrategyPrompt),
		Tickets:  []ReceiptTicket{{ID: "TKT-001", Base: "b1", Head: "h1"}},
		Resolutions: []ReceiptResolution{{
			Resolution: Resolution{File: "a.go", Ticket: "TKT-001", Commit: "c1", Region: 1, Rule: ruleAgent},
			Text:       "token := \"" + secret + "\"\n",
		}},
		Unresolved: []ReceiptUnresolved{},
		ResultTree: "1111111111111111111111111111111111111111",
	})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := writeReceipt(dir, &Receipt{
		V: receiptVersion, CreatedAt: "2026-12-10T11:00:00Z",
		Target: "main", StartSHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Strategy: string(StrategySemantic),
		Tickets:  []ReceiptTicket{{ID: "TKT-002", Base: "b2", Head: "h2"}},
		Verify:   &VerifyOutcome{Verdict: "FAIL", Passed: false, Reason: "failed with " + secret},
	})
	if err != nil {
		t.Fatal(err)
	}

	list, err := ListReceipts(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 2 || len(list.Receipts) != 1 || list.Receipts[0].ID != r2.ID {
		t.Fatalf("newest-first limit=1: %+v", list)
	}

	detail, err := ShowReceipt(dir, r1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !detail.Applicable || !detail.Redacted {
		t.Fatalf("detail flags: applicable=%v redacted=%v", detail.Applicable, detail.Redacted)
	}
	if got := detail.Receipt.Resolutions[0].Text; strings.Contains(got, secret) || !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("secret not redacted in receipt show: %q", got)
	}

	// Non-prompt receipt must be refused by loadReceipt (--resolutions replay).
	if _, err := loadReceipt(dir, r2.ID); err == nil || !strings.Contains(err.Error(), "receipt_mismatch") {
		t.Fatalf("expected receipt_mismatch for non-prompt receipt, got %v", err)
	}
}

func TestReceiptsRejectTraversalSymlinkAndTampering(t *testing.T) {
	t.Setenv(EnvStateDir, t.TempDir())
	dir := newRepo(t)

	for _, bad := range []string{"../etc/passwd", "0123456789abcdef/..", "short", "ZZZZZZZZZZZZZZZZ", "0123456789abcdef.json"} {
		if _, err := ShowReceipt(dir, bad); !errors.Is(err, ErrInvalidReceiptID) {
			t.Errorf("bad id %q: got %v, want ErrInvalidReceiptID", bad, err)
		}
	}

	ref, err := writeReceipt(dir, &Receipt{
		V: receiptVersion, CreatedAt: "2026-12-10T10:00:00Z",
		Target: "main", StartSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Strategy: string(StrategyPrompt), ResultTree: "1111111111111111111111111111111111111111",
		Verify: &VerifyOutcome{Verdict: "FAIL", Passed: false, Reason: "boom"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertReceiptErrorContains(t, func() error { _, e := loadReceipt(dir, ref.ID); return e }, "receipt_verify_failed")
	assertSymlinkAndTamperedReceipts(t, dir, ref)
}

func assertSymlinkAndTamperedReceipts(t *testing.T, dir string, ref *ReceiptRef) {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	symID := "abcdef0123456789"
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(ref.Path), symID+".json")); err != nil {
		t.Fatal(err)
	}
	assertReceiptErrorContains(t, func() error { _, e := ShowReceipt(dir, symID); return e }, "invalid_path")

	if err := os.WriteFile(ref.Path, []byte("{\"v\":1,\"tampered\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertReceiptErrorContains(t, func() error { _, e := ShowReceipt(dir, ref.ID); return e }, "receipt_tampered")

	list, err := ListReceipts(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range list.Receipts {
		r := &list.Receipts[i]
		if r.Valid || r.IntegrityError == "" {
			t.Errorf("expected invalid summary for %s, got %+v", r.ID, r)
		}
	}
}

func assertReceiptErrorContains(t *testing.T, fn func() error, want string) {
	t.Helper()
	if err := fn(); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got err=%v, want substring %q", err, want)
	}
}
