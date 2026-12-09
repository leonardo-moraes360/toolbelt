package sandbox

import (
	"context"
	"io"
	"os"
	"runtime"
	"sync"
	"time"
)

// Process is a running sandboxed child with live stdin/stdout pipes.
// Always call Close when done so the process group and pipes are released.
type Process struct {
	Stdin     io.WriteCloser
	Stdout    io.ReadCloser
	Sandboxed bool

	stderr    *tailBuffer
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
	res       *Result
	err       error
}

func openStdioPipes() (inR, inW, outR, outW *os.File, err error) {
	inR, inW, err = os.Pipe()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	outR, outW, err = os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		return nil, nil, nil, nil, err
	}
	return inR, inW, outR, outW, nil
}

func closeFiles(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			_ = f.Close()
		}
	}
}

// Start launches command inside the sandbox with live stdin/stdout pipes and a
// bounded stderr tail buffer. The Landlock and network-denial guarantees match
// Run: Start never bypasses fail-closed isolation.
func (s *Sandbox) Start(ctx context.Context, command string, args ...string) (*Process, error) {
	bin, err := resolveCommand(command)
	if err != nil {
		return nil, err
	}
	childCtx, cancel := context.WithCancel(ctx)
	cmd, sandboxed, err := s.buildCmd(childCtx, bin, args...)
	if err != nil {
		cancel()
		return nil, err
	}

	inR, inW, outR, outW, err := openStdioPipes()
	if err != nil {
		cancel()
		return nil, err
	}

	stderr := &tailBuffer{max: MaxOutputBytes, onWrite: s.config.OnOutput}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, stderr

	group := s.config.ProcessGroup
	if group {
		killProcessGroup(cmd)
	}

	p := &Process{
		Stdin:     inW,
		Stdout:    outR,
		Sandboxed: sandboxed,
		stderr:    stderr,
		cancel:    cancel,
		done:      make(chan struct{}),
	}

	started := make(chan error, 1)
	go func() {
		if group {
			// Pdeathsig (linux) tracks the OS thread that forks; keep it pinned
			// until the child exits and the group is reaped.
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
		}
		start := time.Now()
		if err := cmd.Start(); err != nil {
			started <- err
			return
		}
		closeFiles(inR, outW)
		started <- nil

		waitErr := cmd.Wait()
		if group {
			reapProcessGroup(cmd)
		}
		res := &Result{Output: stderr.String(), Duration: time.Since(start), Sandboxed: sandboxed}
		p.res, p.err = classifyRunError(childCtx, cmd, res, waitErr)
		close(p.done)
	}()

	if err := <-started; err != nil {
		closeFiles(inR, inW, outR, outW)
		cancel()
		return nil, err
	}
	return p, nil
}

// Done is closed once the child has exited and its process group has been reaped.
func (p *Process) Done() <-chan struct{} { return p.done }

// Stderr returns the bounded stderr captured so far.
func (p *Process) Stderr() string { return p.stderr.String() }

// Kill cancels the child context, terminating the process (and its process
// group when ProcessGroup is enabled).
func (p *Process) Kill() { p.cancel() }

// Wait blocks until the child exits and returns its classified Result.
func (p *Process) Wait() (*Result, error) {
	<-p.done
	return p.res, p.err
}

// Close closes stdin, terminates the child if still running, waits for cleanup
// and closes stdout.
func (p *Process) Close() error {
	p.closeOnce.Do(func() {
		_ = p.Stdin.Close()
		p.cancel()
		<-p.done
		_ = p.Stdout.Close()
	})
	return nil
}
