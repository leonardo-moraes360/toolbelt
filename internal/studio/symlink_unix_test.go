//go:build unix

package studio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVaultSymlinkEscapeBlocked(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("# outside secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vaultDir := filepath.Join(dir, ".toolbelt", "vault")
	if err := os.MkdirAll(vaultDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(vaultDir, "leak.md")); err != nil {
		t.Fatal(err)
	}
	notes, err := ListVaultNotes(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range notes {
		if strings.Contains(notes[i].Path, "leak.md") {
			t.Fatalf("ListVaultNotes leaked symlinked note: %+v", notes[i])
		}
	}
	if _, err := ReadVaultNote(dir, ".toolbelt/vault/leak.md"); err == nil {
		t.Fatalf("ReadVaultNote allowed symlink escape")
	}
}
