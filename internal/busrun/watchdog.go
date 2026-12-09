package busrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/bus"
)

// silenceWatchdog cancels an active turn when the child produces no stdout,
// stderr, or bus progress for timeout.
type silenceWatchdog struct {
	timeout   time.Duration
	lastNano  atomic.Int64
	tripped   atomic.Bool
	trippedCh chan struct{}
	stopCh    chan struct{}
	done      chan struct{}
	cancel    context.CancelFunc
	stopOnce  sync.Once
}

func startSilenceWatchdog(ctx context.Context, timeout time.Duration, pollBus func() bool) (context.Context, *silenceWatchdog) {
	if timeout <= 0 {
		return ctx, nil
	}
	wdCtx, cancel := context.WithCancel(ctx)
	wd := &silenceWatchdog{
		timeout:   timeout,
		trippedCh: make(chan struct{}),
		stopCh:    make(chan struct{}),
		done:      make(chan struct{}),
		cancel:    cancel,
	}
	wd.Touch()

	interval := timeout / 4
	if interval < 5*time.Millisecond {
		interval = 5 * time.Millisecond
	}
	if interval > 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}

	go wd.loop(wdCtx, interval, pollBus)
	return wdCtx, wd
}

func (w *silenceWatchdog) loop(ctx context.Context, interval time.Duration, pollBus func() bool) {
	defer close(w.done)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-w.stopCh:
			return
		case <-ctx.Done():
			return
		case <-t.C:
			if pollBus != nil && pollBus() {
				w.Touch()
				continue
			}
			elapsed := time.Duration(time.Now().UnixNano() - w.lastNano.Load())
			if elapsed >= w.timeout {
				w.tripped.Store(true)
				close(w.trippedCh)
				w.cancel()
				return
			}
		}
	}
}

// Touch resets the silence timer on child output or bus activity.
func (w *silenceWatchdog) Touch() {
	if w == nil {
		return
	}
	w.lastNano.Store(time.Now().UnixNano())
}

// Tripped reports whether the silence threshold was exceeded.
func (w *silenceWatchdog) Tripped() bool {
	return w != nil && w.tripped.Load()
}

// TrippedCh is closed if the silence watchdog trips.
func (w *silenceWatchdog) TrippedCh() <-chan struct{} {
	if w == nil {
		return nil
	}
	return w.trippedCh
}

// Stop shuts down the watchdog goroutine and releases its derived context.
func (w *silenceWatchdog) Stop() {
	if w == nil {
		return
	}
	w.stopOnce.Do(func() {
		close(w.stopCh)
		<-w.done
		w.cancel()
	})
}

// busProgress captures observable progress made by the agent on the bus
// (cursor read, sent messages, or claim transitions). The harness's own
// background lease heartbeat does not change any of these fields.
type busProgress struct {
	cursor      int64
	lastSentSeq int64
	claimSig    string
}

func (p busProgress) advancedFrom(prev busProgress) bool {
	return p.cursor > prev.cursor || p.lastSentSeq > prev.lastSentSeq || p.claimSig != prev.claimSig
}

func (h *Harness) snapshotProgress() busProgress {
	var p busProgress
	if h.store == nil {
		return p
	}
	if cur, err := h.store.Cursor(h.member); err == nil {
		p.cursor = cur
	}
	agentID := h.member.ID()
	if msgs, err := h.store.Log(h.member.Channel, "", 50); err == nil {
		for i := range msgs {
			if msgs[i].From == agentID && msgs[i].Seq > p.lastSentSeq {
				p.lastSentSeq = msgs[i].Seq
			}
		}
	}
	if st, err := h.store.Status(h.member.Channel); err == nil {
		var claims []string
		for _, c := range st.Claims {
			if c.Owner == agentID {
				claims = append(claims, fmt.Sprintf("%s:%d:%s", c.Thread, c.Epoch, c.State))
			}
		}
		sort.Strings(claims)
		p.claimSig = strings.Join(claims, ",")
	}
	return p
}

// newBusActivityPoller returns a poller for silenceWatchdog that reports true
// whenever the child advances its bus cursor, sends a message, or mutates a claim.
func (h *Harness) newBusActivityPoller(initial busProgress) func() bool {
	if h.store == nil {
		return nil
	}
	last := initial
	return func() bool {
		cur := h.snapshotProgress()
		if cur.advancedFrom(last) {
			last = cur
			return true
		}
		return false
	}
}

func classifyStopExit(out *Outcome, err error) string {
	switch {
	case out.RateLimited:
		return "rate_limited"
	case out.SilentTimeout:
		return "silence_timeout"
	case out.TimedOut:
		return "timeout"
	case err != nil:
		return "error"
	case out.ExitCode == 0:
		return "ok"
	default:
		return fmt.Sprintf("exit:%d", out.ExitCode)
	}
}

func normalizeStopReason(out *Outcome, err error) string {
	if out.StopReason != "" {
		return sanitizeToken(out.StopReason, "unknown")
	}
	if err != nil {
		switch {
		case errors.Is(err, bus.ErrSessionInUse):
			return "session_in_use"
		case errors.Is(err, bus.ErrUnauthorized):
			return "unauthorized"
		case errors.Is(err, context.DeadlineExceeded):
			return "deadline_exceeded"
		case errors.Is(err, context.Canceled):
			return "canceled"
		default:
			return "adapter_error"
		}
	}
	switch {
	case out.SilentTimeout:
		return "silence_timeout"
	case out.TimedOut:
		return "timeout"
	case out.RateLimited:
		return "rate_limited"
	case out.ExitCode == 0:
		return "ok"
	case strings.Contains(out.Output, "session_in_use"):
		return "session_in_use"
	case strings.HasPrefix(out.Output, "no result event"):
		return "no_result"
	default:
		return "nonzero_exit"
	}
}

// computeStopFingerprint returns a deterministic, secret-free SHA-256 hex digest
// over the turn's exit class, normalized stop reason, and progress bit.
func computeStopFingerprint(exitClass, stopReason string, progressed bool) string {
	canonical := fmt.Sprintf("v1|exit=%s|reason=%s|progress=%t",
		sanitizeToken(exitClass, "unknown"),
		sanitizeToken(stopReason, "unknown"),
		progressed,
	)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

type restReviewResult struct {
	triggered   bool
	fingerprint string
	exitClass   string
	stopReason  string
	consecutive int
}

// evaluateStop updates consecutive identical no-progress stop state and
// reports whether rest_review should pause the harness.
func (h *Harness) evaluateStop(out *Outcome, err error, progressed bool) restReviewResult {
	if progressed {
		h.st.LastStopFingerprint = ""
		h.st.IdenticalStops = 0
		return restReviewResult{}
	}
	exitClass := classifyStopExit(out, err)
	stopReason := normalizeStopReason(out, err)
	fp := computeStopFingerprint(exitClass, stopReason, false)
	if h.st.LastStopFingerprint == fp {
		h.st.IdenticalStops++
	} else {
		h.st.LastStopFingerprint = fp
		h.st.IdenticalStops = 1
	}
	maxStops := h.cfg.RestReview.MaxIdenticalStops
	if maxStops > 0 && h.st.IdenticalStops >= maxStops {
		n := h.st.IdenticalStops
		h.st.IdenticalStops = 0
		return restReviewResult{
			triggered:   true,
			fingerprint: fp,
			exitClass:   exitClass,
			stopReason:  stopReason,
			consecutive: n,
		}
	}
	return restReviewResult{
		fingerprint: fp,
		exitClass:   exitClass,
		stopReason:  stopReason,
		consecutive: h.st.IdenticalStops,
	}
}
