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
}
