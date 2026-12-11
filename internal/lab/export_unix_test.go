//go:build unix

package lab

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestExportRejectsFIFOTarget(t *testing.T) {
	root := seedExportLab(t, false, "")
	dest := filepath.Join(t.TempDir(), "fifo-dir")
	if err := os.MkdirAll(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dest, "lab.yaml")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unsupported: %v", err)
	}
	if _, err := Export(root, "demo", dest); err == nil {
		t.Fatal("Export must refuse to overwrite a FIFO")
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "lab.yaml" {
		t.Errorf("FIFO failure left partial files in dest: %v", entries)
	}
}

func TestExportRejectsStateFIFO(t *testing.T) {
	root := seedExportLab(t, false, "")
	sp, err := statePath(root, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(sp, 0o600); err != nil {
		t.Skipf("mkfifo unsupported: %v", err)
	}
	if _, err := Export(root, "demo", filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("Export must refuse to read a FIFO state file")
	}
}
