package router

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

func TestWasteWatchdogThresholdAndNormalization(t *testing.T) {
	w := NewWasteWatchdog(0) // default = 3
	if got := w.Threshold(); got != DefaultWasteThreshold {
		t.Fatalf("Threshold() = %d, want %d", got, DefaultWasteThreshold)
	}
	fixed := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	w.SetClock(func() time.Time { return fixed })

	var emitted []*Alert
	w.SetEmitter(func(a *Alert) { emitted = append(emitted, a) })

	for _, ev := range []WasteEvent{
		{Worker: "w1", Ticket: "TKT-1", Kind: "search", Action: "Auth   Handler"},
		{Worker: "w1", Ticket: "TKT-1", Kind: "SEARCH", Action: "  auth handler\t"},
	} {
		if a, ok := w.Record(&ev); ok || a != nil {
			t.Fatalf("unexpected alert before threshold: %+v", a)
		}
	}
	// 3rd triggers advisory waste_loop alert.
	a, ok := w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-1", Kind: "search", Action: "auth handler"})
	if !ok || a == nil {
		t.Fatal("expected waste_loop alert on 3rd identical search")
	}
	assertWasteAlertMeta(t, a, "w1", "TKT-1", fixed)
	// 4th without progress does not spam duplicate alerts.
	if dup, ok := w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-1", Kind: "search", Action: "auth handler"}); ok || dup != nil {
		t.Fatalf("expected deduplicated alert on 4th call, got %+v", dup)
	}
	if len(emitted) != 1 {
		t.Fatalf("emitter called %d times, want 1", len(emitted))
	}
}

func assertWasteAlertMeta(t *testing.T, a *Alert, worker, ticketID string, wantTime time.Time) {
	t.Helper()
	if a.Kind != AlertWasteLoop || a.Severity != SevWarn || a.Action != ActionNone {
		t.Fatalf("unexpected alert metadata: %+v", a)
	}
	if a.Worker != worker || a.Ticket != ticketID || !a.Time.Equal(wantTime) {
		t.Fatalf("unexpected alert identity/time: %+v", a)
	}
}

func TestWasteWatchdogProgressResetsCounters(t *testing.T) {
	w := NewWasteWatchdog(3)
	for i := 0; i < 2; i++ {
		if _, ok := w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-2", Kind: "test", Action: "go test ./...", DiffHash: "hash-a"}); ok {
			t.Fatalf("unexpected alert before threshold at i=%d", i)
		}
	}
	// DiffHash changes -> intervening progress resets counters.
	for i := 0; i < 2; i++ {
		if _, ok := w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-2", Kind: "test", Action: "go test ./...", DiffHash: "hash-b"}); ok {
			t.Fatalf("unexpected alert after progress reset at i=%d", i)
		}
	}
	// Explicit RecordProgress resets again.
	w.RecordProgress("w1", "TKT-2", "hash-c")
	for i := 0; i < 2; i++ {
		if _, ok := w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-2", Kind: "test", Action: "go test ./...", DiffHash: "hash-c"}); ok {
			t.Fatalf("unexpected alert after explicit RecordProgress at i=%d", i)
		}
	}
	// 3rd call on hash-c without further progress alerts.
	if _, ok := w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-2", Kind: "test", Action: "go test ./...", DiffHash: "hash-c"}); !ok {
		t.Fatal("expected alert on 3rd repetition without progress")
	}
}

func TestWasteWatchdogRedactsSecrets(t *testing.T) {
	w := NewWasteWatchdog(2)
	secret1 := "ghp_1234567890abcdefghij1234567890abcd"
	secret2 := "sk-ant-api03-secretvalue12345678901234567890"
	cmd := strings.Repeat("x", 140) + " GH_TOKEN=" + secret1 + " Bearer " + secret2
	_, _ = w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-3", Kind: "command", Action: cmd})
	a, ok := w.Record(&WasteEvent{Worker: "w1", Ticket: "TKT-3", Kind: "command", Action: cmd})
	if !ok || a == nil {
		t.Fatal("expected waste_loop alert")
	}
	for _, leaked := range []string{secret1, secret2, "ghp_", "sk-ant-"} {
		if strings.Contains(a.Message, leaked) {
			t.Fatalf("secret leaked into alert message: %q", a.Message)
		}
	}
	if !strings.Contains(a.Message, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in message: %q", a.Message)
	}
}

func TestWasteWatchdogObserveOutput(t *testing.T) {
	w := NewWasteWatchdog(3)
	// Edit between test runs resets the loop: zero false positives.
	cleanLog := strings.Join([]string{
		"$ go test ./...",
		"$ go test ./...",
		`{"type":"tool_use","name":"Edit","input":{"path":"a.go"}}`,
		"$ go test ./...",
		"$ go test ./...",
	}, "\n")
	if got := w.ObserveOutput("w1", "TKT-4", cleanLog); len(got) != 0 {
		t.Fatalf("expected 0 alerts for edit-test loop, got %+v", got)
	}

	// Repeating the same tool_use search 3x with no edit emits one waste_loop alert.
	loopLog := strings.Join([]string{
		`{"type":"tool_use","name":"tb_graph_search","input":{"query":"auth"}}`,
		`{"type":"tool_use","name":"tb_graph_search","input":{"query":"auth"}}`,
		`{"type":"tool_use","name":"tb_graph_search","input":{"query":"auth"}}`,
	}, "\n")
	got := w.ObserveOutput("w2", "TKT-5", loopLog)
	if len(got) != 1 || got[0].Kind != AlertWasteLoop || got[0].Action != ActionNone {
		t.Fatalf("expected 1 advisory waste_loop alert, got %+v", got)
	}
}

func TestWasteWatchdogConcurrentRace(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultRouterConfig()
	cfg.WasteThreshold = 3
	r, err := New(&Options{Root: root, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			worker := fmt.Sprintf("w%d", id+1)
			tkt := fmt.Sprintf("TKT-%d", id+1)
			for i := 0; i < 6; i++ {
				r.RecordAction(&WasteEvent{
					Worker: worker,
					Ticket: tkt,
					Kind:   "search",
					Action: "same query",
				})
				if i == 3 {
					r.RecordProgress(worker, tkt, fmt.Sprintf("diff-%d", i))
				}
			}
			r.WasteWatchdog().Reset(worker, tkt)
		}(g)
	}
	wg.Wait()

	alerts, err := ReadAlerts(root, AlertFilter{Kind: AlertWasteLoop})
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 8 {
		t.Fatalf("ReadAlerts(waste_loop) = %d, want 8", len(alerts))
	}
	for _, a := range alerts {
		if a.Action != ActionNone || a.Severity != SevWarn {
			t.Fatalf("expected advisory warn/none alert, got %+v", a)
		}
	}
}

func TestRouterWasteAlertAdvisoryNeverKillsWorker(t *testing.T) {
	root := newRepo(t)
	s := ticket.Open(root)
	tk, err := s.Create(&ticket.Ticket{Title: "looping search but succeeds"})
	if err != nil {
		t.Fatal(err)
	}
	// Agent prints 3 identical searches (triggers advisory waste_loop) and exits 0 with a real change.
	script := `echo '$ tb graph search auth'
echo '$ tb graph search auth'
echo '$ tb graph search auth'
echo done > ok.txt
`
	cfg := testCfg()
	cfg.WasteThreshold = 3
	r, err := New(&Options{
		Root:             root,
		Config:           cfg,
		Workers:          1,
		AgentCmd:         []string{"/bin/sh", "-c", script},
		AllowUnsandboxed: true,
		Tick:             20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := r.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(sum.Done) != 1 || sum.Done[0] != tk.ID {
		t.Fatalf("worker should complete cleanly despite waste alert: sum=%+v", sum)
	}
	alerts, err := ReadAlerts(root, AlertFilter{Kind: AlertWasteLoop})
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 {
		t.Fatalf("expected 1 waste_loop alert in alerts.jsonl, got %+v", alerts)
	}
	if alerts[0].Action != ActionNone || alerts[0].Ticket != tk.ID {
		t.Fatalf("unexpected waste_loop alert: %+v", alerts[0])
	}
}

func TestRouterWasteDisabledWithNegativeThreshold(t *testing.T) {
	cfg := testCfg()
	cfg.WasteThreshold = -1
	r, err := New(&Options{Root: t.TempDir(), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if r.WasteWatchdog() != nil {
		t.Fatal("expected nil WasteWatchdog when WasteThreshold < 0")
	}
	if a, ok := r.RecordAction(&WasteEvent{Worker: "w1", Ticket: "TKT-1", Kind: "search", Action: "x"}); ok || a != nil {
		t.Fatalf("unexpected alert when disabled: %+v", a)
	}
}
