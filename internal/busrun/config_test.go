package busrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
)

func writeTestWake(t *testing.T, root, name, content string, mode os.FileMode) {
	t.Helper()
	p, err := ConfigPath(root, "ch", name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func TestDetectWake(t *testing.T) {
	root := t.TempDir()
	if w, found, err := DetectWake(root, "ch", "cursor-1"); err != nil || found || w != "" {
		t.Fatalf("missing wake file: w=%q found=%v err=%v", w, found, err)
	}
	cases := []struct {
		name string
		yaml string
		want bus.Wake
	}{
		{"n1", "adapter: notify\nnotify:\n  backend: terminal\n", bus.WakeNotify},
		{"e1", "adapter: exec\nexec:\n  argv: [/bin/true]\n", bus.WakeExec},
		{"h1", "adapter: harness\nharness:\n  vendor: claude\n", bus.WakeHarness},
	}
	for _, tc := range cases {
		writeTestWake(t, root, tc.name, tc.yaml, 0o600)
		w, found, err := DetectWake(root, "ch", tc.name)
		if err != nil || !found || w != tc.want {
			t.Errorf("%s: got (%q, %v, %v), want (%q, true, nil)", tc.name, w, found, err, tc.want)
		}
	}
}

func TestDetectWakeRejectsInvalidFilesAndNames(t *testing.T) {
	root := t.TempDir()
	for _, tc := range [][2]string{{"../ch", "w"}, {"ch", "../w"}} {
		if _, found, err := DetectWake(root, tc[0], tc[1]); err == nil || found {
			t.Fatalf("invalid names %v: found=%v err=%v", tc, found, err)
		}
	}
	writeTestWake(t, root, "loose", "adapter: notify\nnotify:\n  backend: terminal\n", 0o644)
	if _, found, err := DetectWake(root, "ch", "loose"); !found || err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("loose perms: found=%v err=%v", found, err)
	}
	writeTestWake(t, root, "bad", "adapter: bogus\n", 0o600)
	if _, found, err := DetectWake(root, "ch", "bad"); !found || err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("bad adapter: found=%v err=%v", found, err)
	}
}
