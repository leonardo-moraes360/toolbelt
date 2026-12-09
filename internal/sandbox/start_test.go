package sandbox

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestSandbox(t *testing.T, onOutput func()) *Sandbox {
	t.Helper()
	cfg := Config{
		WorkDir:      t.TempDir(),
		Timeout:      5 * time.Second,
		ProcessGroup: true,
		OnOutput:     onOutput,
	}
	if runtime.GOOS != "linux" || !kernelLandlockPresent() {
		cfg.AllowUnsandboxed = true
	}
	sb, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return sb
}

func TestSandboxStartInteractivePipesAndClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	var stderrHits atomic.Int32
	sb := newTestSandbox(t, func() { stderrHits.Add(1) })
	// Emit stderr before stdout so reading the stdout reply guarantees the
	// child already wrote stderr before proc.Close() kills the process group.
	proc, err := sb.Start(context.Background(), "sh", "-c",
		`while IFS= read -r line; do echo "err:$line" >&2; echo "pid=$$:$line"; done`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Close() }()

	if kernelLandlockPresent() && !proc.Sandboxed {
		t.Fatal("expected Sandboxed=true with Landlock available")
	}
	rd := bufio.NewReader(proc.Stdout)
	var pids []string
	for _, msg := range []string{"turn-1", "turn-2"} {
		if _, err := fmt.Fprintln(proc.Stdin, msg); err != nil {
			t.Fatalf("write %s: %v", msg, err)
		}
		line, err := rd.ReadString('\n')
		if err != nil {
			t.Fatalf("read %s: %v", msg, err)
		}
		line = strings.TrimSpace(line)
		if !strings.HasSuffix(line, ":"+msg) {
			t.Fatalf("unexpected reply %q for %q", line, msg)
		}
		pids = append(pids, strings.TrimSuffix(line, ":"+msg))
	}
	if pids[0] != pids[1] {
		t.Fatalf("expected same persistent child pid across turns, got %v", pids)
	}
	if err := proc.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if stderrHits.Load() == 0 || !strings.Contains(proc.Stderr(), "err:turn-1") || !strings.Contains(proc.Stderr(), "err:turn-2") {
		t.Fatalf("stderr hook/capture failed: hits=%d stderr=%q", stderrHits.Load(), proc.Stderr())
	}
}

func TestSandboxRunOnOutputHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh required")
	}
	var hits atomic.Int32
	sb := newTestSandbox(t, func() { hits.Add(1) })
	res, err := sb.Run(context.Background(), "sh", "-c", "echo hello")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || hits.Load() == 0 {
		t.Fatalf("exit=%d hits=%d", res.ExitCode, hits.Load())
	}
}

func TestSandboxStartFailClosedWithoutLandlock(t *testing.T) {
	t.Cleanup(OverrideLandlockProbe(func() (bool, int, error) {
		return false, 0, errors.New("simulated: no Landlock")
	}))
	if _, err := New(Config{WorkDir: t.TempDir()}); err == nil {
		t.Fatal("expected fail-closed refusal without Landlock")
	}
}
