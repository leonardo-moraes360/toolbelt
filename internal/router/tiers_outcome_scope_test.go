package router

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

func mkScopedTicket(t *testing.T, s *ticket.Store, title string, tier ticket.Tier, scope ...string) ticket.Ticket {
	t.Helper()
	tk, err := s.Create(&ticket.Ticket{
		Title:   title,
		Tier:    tier,
		Mandate: ticket.Mandate{Scope: scope},
	})
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func TestScopesOverlap(t *testing.T) {
	cases := []struct {
		name string
		a, b []string
		want bool
	}{
		{"both empty", nil, nil, false},
		{"one empty", []string{"internal/router/plan.go"}, nil, false},
		{"identical file", []string{"internal/router/plan.go"}, []string{"./internal/router/plan.go"}, true},
		{"disjoint files same dir", []string{"internal/router/plan.go"}, []string{"internal/router/state.go"}, false},
		{"parent dir and child file", []string{"internal/router"}, []string{"internal/router/plan.go"}, true},
		{"parent dir slash and nested file", []string{"internal/router/"}, []string{"internal/router/sub/a.go"}, true},
		{"similar dir prefix not parent", []string{"internal/router"}, []string{"internal/router2/plan.go"}, false},
		{"double star and nested file", []string{"internal/router/**"}, []string{"internal/router/sub/a.go"}, true},
		{"double star disjoint dirs", []string{"internal/router/**"}, []string{"internal/ticket/**"}, false},
		{"single star matching file", []string{"internal/router/*.go"}, []string{"internal/router/plan.go"}, true},
		{"single star disjoint ext", []string{"internal/router/*.go"}, []string{"internal/router/*.md"}, false},
		{"single star overlapping globs", []string{"internal/router/*.go"}, []string{"internal/router/plan_*.go"}, true},
		{"single star does not cross subdir", []string{"internal/router/*"}, []string{"internal/router/sub/a.go"}, false},
		{"global ext glob vs matching file", []string{"**/*.go"}, []string{"internal/router/plan.go"}, true},
		{"global ext glob vs other ext", []string{"**/*.go"}, []string{"docs/**/*.md"}, false},
		{"dot root overlaps any path", []string{"."}, []string{"cmd/tb/main.go"}, true},
		{"multi-entry overlap on second", []string{"docs/a.md", "cmd/tb/**"}, []string{"cmd/tb/router.go"}, true},
		{"windows slashes normalized", []string{`internal\router\plan.go`}, []string{"internal/router/**"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ScopesOverlap(tc.a, tc.b); got != tc.want {
				t.Fatalf("ScopesOverlap(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
			if got := ScopesOverlap(tc.b, tc.a); got != tc.want {
				t.Fatalf("symmetric ScopesOverlap(%v, %v) = %v, want %v", tc.b, tc.a, got, tc.want)
			}
		})
	}
}

func TestBuildPlanScopeDisjointWaves(t *testing.T) {
	root := newRepo(t)
	st := ticket.Open(root)
	t1 := mkScopedTicket(t, st, "router plan", ticket.TierCheap, "internal/router/plan.go")
	t2 := mkScopedTicket(t, st, "router pkg", ticket.TierStandard, "internal/router/**")
	t3 := mkScopedTicket(t, st, "ticket board", ticket.TierStrong, "internal/ticket/board.go")
	t4 := mkScopedTicket(t, st, "unscoped", "", nil...)

	b, err := ticket.LoadBoard(st)
	if err != nil {
		t.Fatal(err)
	}
	tiers := &config.RouterTiers{
		Cheap:    &config.RouterTier{Profile: "savings", Model: "haiku"},
		Standard: &config.RouterTier{Profile: "base", Model: "sonnet"},
		Strong:   &config.RouterTier{Profile: "deep", Model: "opus"},
	}
	p := buildPlan(b, 3, 0, ticket.StrategyFIFO, false, 5, tiers)
	if len(p.Rounds) != 2 {
		t.Fatalf("want 2 rounds (t2 deferred), got %d: %+v", len(p.Rounds), p.Rounds)
	}
	// Round 1: t1, t3 (disjoint), t4 (empty scope); t2 deferred because it overlaps t1.
	r1 := p.Rounds[0].Assignments
	if len(r1) != 3 || r1[0].Ticket != t1.ID || r1[1].Ticket != t3.ID || r1[2].Ticket != t4.ID {
		t.Fatalf("round 1 = %+v, want [%s, %s, %s]", r1, t1.ID, t3.ID, t4.ID)
	}
	if r1[0].Tier != "cheap" || r1[0].Profile != "savings" || r1[1].Tier != "strong" || r1[1].Profile != "deep" {
		t.Fatalf("tier/profile not populated in plan: %+v", r1)
	}
	r2 := p.Rounds[1].Assignments
	if len(r2) != 1 || r2[0].Ticket != t2.ID || r2[0].Tier != "standard" || r2[0].Profile != "base" {
		t.Fatalf("round 2 = %+v, want [%s]", r2, t2.ID)
	}
}

func TestRouterLiveScopeDisjointExecution(t *testing.T) {
	root := newRepo(t)
	st := ticket.Open(root)
	t1 := mkScopedTicket(t, st, "a", "", "internal/router/plan.go")
	t2 := mkScopedTicket(t, st, "b", "", "internal/router/**")
	t3 := mkScopedTicket(t, st, "c", "", "internal/ticket/board.go")

	r := newRouter(t, root, func(o *Options) {
		o.Workers = 2
		o.AgentCmd = sh("sleep 0.15; echo ok > out-$TB_TICKET_ID.txt")
	})
	sum := runWithTimeout(context.Background(), t, r)
	if len(sum.Failed) != 0 || len(sum.Done) != 3 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	r1, r2, r3 := get(t, st, t1.ID).Result, get(t, st, t2.ID).Result, get(t, st, t3.ID).Result
	// TKT-001 and TKT-002 overlap in scope: their execution intervals must not overlap.
	overlap12 := r1.StartedAt.Before(*r2.FinishedAt) && r2.StartedAt.Before(*r1.FinishedAt)
	if overlap12 {
		t.Fatalf("overlapping scope tickets ran concurrently: t1=[%s..%s] t2=[%s..%s]",
			r1.StartedAt.Format(time.RFC3339Nano), r1.FinishedAt.Format(time.RFC3339Nano),
			r2.StartedAt.Format(time.RFC3339Nano), r2.FinishedAt.Format(time.RFC3339Nano))
	}
	// TKT-003 is disjoint from TKT-001 and should start in the first wave alongside TKT-001.
	if sum.Assignments[0].Ticket != t1.ID || sum.Assignments[1].Ticket != t3.ID || sum.Assignments[2].Ticket != t2.ID {
		t.Fatalf("expected assignment order [t1, t3, t2], got %+v (r3=%+v)", sum.Assignments, r3)
	}
}

func TestRouterTierRoutingAndOutcomeAccounting(t *testing.T) {
	root := newRepo(t)
	st := ticket.Open(root)
	tCheap := mkScopedTicket(t, st, "cheap task", ticket.TierCheap, "a.txt")
	tStrong := mkScopedTicket(t, st, "strong task", ticket.TierStrong, "b.txt")
	tPlain := mkScopedTicket(t, st, "default task", "", "c.txt")
	tMissing := mkScopedTicket(t, st, "missing standard", ticket.TierStandard, "d.txt")

	cfg := testCfg()
	cfg.MaxWorkers = 2
	cfg.AgentCmd = sh(`echo "default:$TB_TICKET_TIER" > out-$TB_TICKET_ID.txt; echo '{"tokens_in":100,"tokens_out":20,"cost_usd":0.001}'`)
	cfg.Tiers = config.RouterTiers{
		Cheap: &config.RouterTier{
			Profile: "savings",
			Model:   "mini-1",
			Effort:  "low",
			AgentCmd: []string{
				"sh", "-c",
				`echo "{tier}:{profile}:{model}:{effort}:$TB_TIER_MODEL" > out-$TB_TICKET_ID.txt; echo '{"type":"result","total_cost_usd":0.002,"usage":{"input_tokens":200,"output_tokens":50}}'`,
			},
		},
		Strong: &config.RouterTier{
			Profile:  "deep",
			Model:    "opus-1",
			Effort:   "high",
			AgentCmd: []string{"sh", "-c", `echo "{model}" > out-$TB_TICKET_ID.txt; echo '{"tokens":{"input":500,"output":150,"cost_usd":0.05},"disposition":"partial"}'`},
		},
	}

	r := newRouter(t, root, func(o *Options) {
		o.Config = cfg
		o.AgentCmd = nil // use cfg.AgentCmd + cfg.Tiers
	})
	sum := runWithTimeout(context.Background(), t, r)
	if len(sum.Done) != 3 || len(sum.Failed) != 1 || sum.Failed[0] != tMissing.ID {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	assertTierCommitContent(t, root, st, tCheap.ID, "cheap:savings:mini-1:low:mini-1")
	assertTierCommitContent(t, root, st, tPlain.ID, "default:")
	assertUnconfiguredTierFailed(t, st, tMissing.ID)
	assertRecordedTierOutcomes(t, root, tCheap.ID, tStrong.ID, tMissing.ID)
	assertAggregatedStatusSpend(t, root)
}

func assertTierCommitContent(t *testing.T, root string, st *ticket.Store, id, want string) {
	t.Helper()
	tk := get(t, st, id)
	got := runGit(t, root, "show", tk.Result.HeadCommit+":out-"+id+".txt")
	if got != want {
		t.Fatalf("%s output = %q, want %q", id, got, want)
	}
}

func assertUnconfiguredTierFailed(t *testing.T, st *ticket.Store, id string) {
	t.Helper()
	tk := get(t, st, id)
	if tk.Attempts != 1 || tk.Status != ticket.StatusFailed || !strings.Contains(tk.Result.Error, "router.tiers.standard") {
		t.Fatalf("unconfigured tier ticket = %+v (result=%+v)", tk, tk.Result)
	}
}

func assertRecordedTierOutcomes(t *testing.T, root, cheapID, strongID, missingID string) {
	t.Helper()
	checks := []struct {
		id, tier, profile, status, errSubstr string
		disp                                 Disposition
		tokensIn, tokensOut                  int
		costUSD                              float64
	}{
		{id: cheapID, tier: "cheap", profile: "savings", status: "done", disp: DispositionUsed, tokensIn: 200, tokensOut: 50, costUSD: 0.002},
		{id: strongID, tier: "strong", profile: "deep", status: "done", disp: DispositionPartial, tokensIn: 500, tokensOut: 150, costUSD: 0.05},
		{id: missingID, tier: "standard", status: "failed", disp: DispositionDiscarded, errSubstr: "router.tiers.standard"},
	}
	for _, want := range checks {
		o, err := ReadOutcome(root, want.id, 1)
		if err != nil {
			t.Fatalf("ReadOutcome(%s): %v", want.id, err)
		}
		if o.Version != OutcomeVersion || o.Tier != want.tier || o.Profile != want.profile || o.Status != want.status || o.Disposition != want.disp {
			t.Fatalf("%s metadata = %+v, want %+v", want.id, o, want)
		}
		if o.TokensIn != want.tokensIn || o.TokensOut != want.tokensOut || o.CostUSD != want.costUSD {
			t.Fatalf("%s metrics = (%d,%d,%v), want (%d,%d,%v)", want.id, o.TokensIn, o.TokensOut, o.CostUSD, want.tokensIn, want.tokensOut, want.costUSD)
		}
		if want.errSubstr != "" && !strings.Contains(o.ErrorReason, want.errSubstr) {
			t.Fatalf("%s error_reason = %q, want %q", want.id, o.ErrorReason, want.errSubstr)
		}
	}
}

func assertAggregatedStatusSpend(t *testing.T, root string) {
	t.Helper()
	rep, err := LoadStatus(root)
	if err != nil || rep.Spend == nil {
		t.Fatalf("LoadStatus spend missing: rep=%+v err=%v", rep, err)
	}
	sp := rep.Spend
	if sp.Attempts != 4 || sp.Used != 2 || sp.Partial != 1 || sp.Discarded != 1 || sp.TokensIn != 800 || sp.TokensOut != 220 {
		t.Fatalf("aggregated spend = %+v", sp)
	}
	if sp.ByTier["cheap"].Used != 1 || sp.ByTier["strong"].Partial != 1 || sp.ByTier["standard"].Discarded != 1 || sp.ByTier["default"].Used != 1 {
		t.Fatalf("by_tier = %+v", sp.ByTier)
	}
}

func TestOutcomeSecretRedactionAndUpdateDisposition(t *testing.T) {
	root := t.TempDir()
	secretErr := "auth failed with ghp_1234567890abcdefghijklmnop and API_KEY=supersecretvalue123"
	err := WriteOutcome(root, &Outcome{
		TicketID:    "TKT-001",
		Attempt:     1,
		Tier:        "cheap",
		Profile:     "savings",
		Status:      "failed",
		Disposition: DispositionDiscarded,
		DurationMS:  42,
		ErrorReason: secretErr,
		RecordedAt:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(OutcomePath(root, "TKT-001", 1))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "ghp_") || strings.Contains(string(raw), "supersecretvalue123") {
		t.Fatalf("secret leaked into outcome.json:\n%s", raw)
	}
	if !strings.Contains(string(raw), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in outcome.json:\n%s", raw)
	}

	if err := UpdateOutcomeDisposition(root, "TKT-001", 1, DispositionPartial); err != nil {
		t.Fatal(err)
	}
	o, err := ReadOutcome(root, "TKT-001", 1)
	if err != nil || o.Disposition != DispositionPartial {
		t.Fatalf("after update: %+v err=%v", o, err)
	}
	if err := UpdateOutcomeDisposition(root, "TKT-001", 1, Disposition("bogus")); err == nil {
		t.Fatal("invalid disposition should fail")
	}

	// Verify snake_case JSON schema on outcome.json.
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "ticket_id", "attempt", "tier", "profile", "status", "disposition", "duration_ms", "error_reason"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("missing expected key %q in outcome.json", key)
		}
	}
}

func TestPreflightAllowsTierOnlyAgentCmd(t *testing.T) {
	root := newRepo(t)
	st := ticket.Open(root)
	mkScopedTicket(t, st, "tiered only", ticket.TierCheap, "x.txt")

	cfg := testCfg()
	cfg.AgentCmd = nil
	cfg.Tiers.Cheap = &config.RouterTier{
		Profile:  "fast",
		AgentCmd: sh("echo tier-only > out.txt"),
	}
	r := newRouter(t, root, func(o *Options) {
		o.Config = cfg
		o.AgentCmd = nil
	})
	sum := runWithTimeout(context.Background(), t, r)
	if len(sum.Done) != 1 || len(sum.Failed) != 0 {
		t.Fatalf("tier-only router run failed: %+v", sum)
	}
}
