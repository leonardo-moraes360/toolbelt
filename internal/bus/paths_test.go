package bus

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestNormalizePaths(t *testing.T) {
	got, err := NormalizePaths([]string{" ./internal/bus/ ", "cmd\\tb\\bus.go", "internal/bus", "docs/**/*.md"})
	must(t, err)
	want := []string{"cmd/tb/bus.go", "docs/**/*.md", "internal/bus"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if empty, err := NormalizePaths(nil); err != nil || empty != nil {
		t.Fatalf("nil input: %v %v", empty, err)
	}

	invalid := []string{
		"",
		"   ",
		".",
		"./",
		"/etc/passwd",
		`C:\Windows\System32`,
		"c:/foo/bar",
		"../secret",
		"a/../b",
		"a/b/..",
		"bad\x00path",
		"internal/[unclosed",
		strings.Repeat("a", MaxPathLen+1),
	}
	for _, raw := range invalid {
		if _, err := NormalizePaths([]string{raw}); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("NormalizePaths(%q): got %v, want ErrInvalidPath", raw, err)
		}
	}

	tooMany := make([]string, MaxTaskPaths+1)
	for i := range tooMany {
		tooMany[i] = "f"
	}
	if _, err := NormalizePaths(tooMany); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("too many paths: got %v, want ErrInvalidPath", err)
	}
}

func TestPathsOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"internal/bus/store.go", "internal/bus/store.go", true},
		{"internal/bus/store.go", "internal/bus/lease.go", false},
		{"internal/bus", "internal/bus/store.go", true},
		{"internal/bus/store.go", "internal/bus", true},
		{"internal/bus", "internal/busrun/harness.go", false},
		{"internal/bus", "internal/bus/*.go", true},
		{"internal/bus/*.go", "internal/bus/store.go", true},
		{"internal/bus/*.go", "internal/bus/sub/store.go", false},
		{"internal/bus/*.go", "internal/bus/*.md", false},
		{"internal/bus/*.go", "internal/bus/bus*.go", true},
		{"internal/bus/*_test.go", "internal/bus/store.go", false},
		{"internal/bus/*_test.go", "internal/bus/store_test.go", true},
		{"internal/bus/**", "internal/bus/sub/deep/x.go", true},
		{"internal/bus/**", "cmd/tb/bus.go", false},
		{"**/*.go", "internal/bus/store.go", true},
		{"**/*.go", "docs/cli.md", false},
		{"internal/bus/?.go", "internal/bus/a.go", true},
		{"internal/bus/?.go", "internal/bus/ab.go", false},
		{"internal/bus/[a-c].go", "internal/bus/b.go", true},
		{"internal/bus/[a-c].go", "internal/bus/d.go", false},
		{"internal/bus/[a-c].go", "internal/bus/[b-d].go", true},
		{"internal/bus/[a-c].go", "internal/bus/[x-z].go", false},
	}
	for _, tc := range cases {
		if got := PathsOverlap(tc.a, tc.b); got != tc.want {
			t.Errorf("PathsOverlap(%q, %q) = %t, want %t", tc.a, tc.b, got, tc.want)
		}
		if got := PathsOverlap(tc.b, tc.a); got != tc.want {
			t.Errorf("PathsOverlap(%q, %q) = %t, want %t (symmetry)", tc.b, tc.a, got, tc.want)
		}
	}
}
