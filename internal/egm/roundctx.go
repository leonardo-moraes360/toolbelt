package egm

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// roundCtx runs one review or loop next under the state lock.
type roundCtx struct {
	s          *snapshot
	o          *Options
	st         *State
	engine     string
	reason     string
	env        *llmEnv
	isReview   bool
	arbiterRan bool
	// llmFindings are phase 2's findings, merged after the checkers (R19).
	llmFindings []*Finding
}

func (rc *roundCtx) run(ctx context.Context) (*Outcome, error) {
	s, st := rc.s, rc.st
	if done, err := s.gateEntry(st, rc.o, rc.isReview); err != nil {
		return nil, err
	} else if !done {
		if out, err := rc.gateLoop(ctx); out != nil || err != nil {
			return out, err
		}
	}
	if rc.st == nil {
		rc.st = newState(s.rel, Slug(s.rel))
	}
	planned, err := rc.plan(ctx)
	if err != nil {
		return nil, rc.keepArbiters(err)
	}
	if err := rc.ownersRun(planned); err != nil {
		return nil, rc.keepArbiters(err)
	}
	pending := (*State)(nil)
	if rc.o.DryRun {
		pending = rc.st // arbiters did not run: count the pending contests (R27)
	}
	need, left := worstCase(planned, pending), rc.budgetLeft()
	if rc.o.DryRun {
		return &Outcome{Report: s.report(rc.st, rc.st.lastRound(), rc.engine, rc.reason),
			Message: fmt.Sprintf("dry run: worst case %d agent runs; %d left in the cycle budget", need, left)}, nil
	}
	if need > left {
		return nil, rc.keepArbiters(errorf(ExitError, "budget", "the round needs up to %d agent runs and the cycle has %d left (egm.max_agent_runs)", need, left))
	}
	rd, err := rc.round(ctx, planned)
	if err != nil {
		return nil, err // the state was changed in memory only: nothing is saved
	}
	rep := s.report(rc.st, rd, rc.engine, rc.reason)
	if err := s.persist(rc.st, rd, rep); err != nil {
		return nil, err
	}
	return &Outcome{Report: rep, ExitCode: exitFor(rep.Verdict)}, nil
}

// gateLoop is loop next's order: cap (R23), convergence over the current
// content (R26), engine fallback (R26), the arbiters of pending contests,
// then R26's no-change refusal.
func (rc *roundCtx) gateLoop(ctx context.Context) (*Outcome, error) {
	s, st := rc.s, rc.st
	last := st.lastRound()
	if cy := st.cycle(); cy != nil && cy.Capped {
		return &Outcome{Report: s.report(st, last, rc.engine, ""), ExitCode: ExitFail,
			Message: fmt.Sprintf("cycle %d is capped at %d rounds: edit and run `tb egm review --restart`", cy.N, s.set.MaxRounds)}, nil
	}
	if rec := convergedOver(st, s.content, s.policy); rec != nil {
		rep := s.report(st, last, last.Engine, last.EngineReason) // the converged round's, not this run's
		return &Outcome{Report: rep, ExitCode: exitFor(rep.Verdict),
			Message: fmt.Sprintf("already converged over this content in cycle %d (rounds %s): edit the document or its sources, or change the policy, to open a new cycle", rec.Cycle, joinInts(rec.Rounds))}, nil
	}
	if rc.engine == EngineDeterministic && rc.o.Engine != EngineDeterministic && llmOwned(st) {
		return nil, errorf(ExitError, "owner_unavailable", "the llm engine is unavailable (%s) and the state has lineages owned by LLM reviewers: pass --engine deterministic to fall back", rc.reason)
	}
	if rc.env != nil && !rc.o.DryRun {
		ran, err := rc.arbiters(ctx)
		if err != nil {
			return nil, err
		}
		rc.arbiterRan = ran
	}
	if last != nil && last.Content == s.content && stuck(st, rc.env != nil) {
		msg := fmt.Sprintf("document and sources have not changed since round %d; there are open blocking findings", last.N)
		if rc.arbiterRan {
			if err := saveState(s.stateDir, st); err != nil {
				return nil, err
			}
			return &Outcome{Report: s.report(st, last, rc.engine, rc.reason), Message: msg}, nil
		}
		return nil, errorf(ExitError, "no_change", "%s", msg)
	}
	return nil, nil
}

// keepArbiters saves the arbiters' outcomes when the round is then refused,
// so their runs are not paid twice.
func (rc *roundCtx) keepArbiters(err error) error {
	if rc.arbiterRan {
		if serr := saveState(rc.s.stateDir, rc.st); serr != nil {
			return serr
		}
	}
	return err
}

func llmOwned(st *State) bool {
	for _, l := range st.Lineages {
		if !isChecker(l.Owner) && l.Status != StSettled && l.Status != StDeclined {
			return true
		}
	}
	return false
}

func (rc *roundCtx) plan(ctx context.Context) ([]ReviewerRun, error) {
	var planned []ReviewerRun
	if rc.env == nil {
		planned = planReviewers(rc.s.docType, rc.s.hasDetailed, rc.o.Reviewers)
	} else {
		planned = rc.s.planReviewersLLM(rc.o.Reviewers)
	}
	return rc.applyFocusedPostRound1(ctx, planned)
}

// applyFocusedPostRound1 implements egm.post_round_1: focused. After round 1
// of a cycle, when the document or its sources changed since the previous
// round, only owners of active cycle lineages, reviewers whose range touches
// changed lines (or changed code sources), and reviewers that were not_run in
// the previous round are scheduled; the rest are structurally skipped as
// unchanged_range (no coverage downgrade). On an unchanged confirmation round
// (clean_rounds >= 2) all reviewers still run.
func (rc *roundCtx) focusedPrevRound() (prev *Round, cycleStart int) {
	if rc.s.set.PostRound1 != PostRound1Focused || rc.st == nil || rc.o.Restart {
		return nil, 0
	}
	cy := rc.st.cycle()
	if cy == nil || cy.Converged {
		return nil, 0
	}
	prev = rc.st.lastRound()
	if prev == nil || prev.Cycle != cy.N || prev.Content == rc.s.content {
		return nil, 0
	}
	return prev, cy.FirstRound
}

// applyFocusedPostRound1 implements egm.post_round_1: focused. After round 1
// of a cycle, when the document or its sources changed since the previous
// round, only owners of active cycle lineages, reviewers whose range touches
// changed lines (or changed code sources), and reviewers that have not yet
// completed in the current cycle (or did not complete/stay unchanged_range in
// the previous round) are scheduled; the rest are structurally skipped as
// unchanged_range (no coverage downgrade). On an unchanged confirmation round
// (clean_rounds >= 2) all reviewers still run.
func (rc *roundCtx) applyFocusedPostRound1(ctx context.Context, planned []ReviewerRun) ([]ReviewerRun, error) {
	prev, cycleStart := rc.focusedPrevRound()
	if prev == nil {
		return planned, nil
	}
	prevDoc, err := rc.s.readRound(prev.N, rc.s.rel)
	if err != nil || prevDoc == "" {
		return planned, nil
	}
	lm, err := DiffSnapshots(ctx, rc.s.stateDir, prevDoc, rc.s.text)
	if err != nil {
		return nil, err
	}
	changedLines := lm.Changed()
	srcChanged := sourcesDiffer(prev.Sources, rc.s.sources.Included)
	eligible := focusedSkipEligible(rc.st, prev.Cycle, prev)
	for i := range planned {
		r := &planned[i]
		if (r.Status != "pending" && r.Status != "unavailable") ||
			rc.needsFocusedRun(r.Name, cycleStart, eligible, changedLines, srcChanged) {
			continue
		}
		r.Status, r.Reason = "skipped", "unchanged_range"
	}
	return planned, nil
}

// focusedSkipEligible returns the reviewers that may be skipped as
// unchanged_range in the next round of cycle: the reviewer must have actually
// completed at least once in this cycle AND in prev must have either completed
// or already been skipped as unchanged_range (never unavailable, not_selected,
// or not_run).
func focusedSkipEligible(st *State, cycle int, prev *Round) map[string]bool {
	completedInCycle := map[string]bool{}
	for _, rd := range st.cycleRounds(cycle) {
		for _, rv := range rd.Reviewers {
			if rv.Status == "completed" {
				completedInCycle[rv.Name] = true
			}
		}
	}
	eligible := map[string]bool{}
	for _, rv := range prev.Reviewers {
		if !completedInCycle[rv.Name] {
			continue
		}
		if rv.Status == "completed" || (rv.Status == "skipped" && rv.Reason == "unchanged_range") {
			eligible[rv.Name] = true
		}
	}
	return eligible
}

func (rc *roundCtx) needsFocusedRun(name string, cycleStart int, eligible map[string]bool, changedLines map[int]bool, srcChanged bool) bool {
	if !eligible[name] {
		return true
	}
	if items, _ := priorFor(rc.st, name, cycleStart); len(items) > 0 {
		return true
	}
	spec, ok := presetSpec(name)
	if !ok {
		return true
	}
	if spec.CodeSources && srcChanged {
		return true
	}
	rng := rc.s.reviewerRange(spec)
	return Touches([]int{rng[0], rng[1]}, changedLines, 0)
}

func sourcesDiffer(prev map[string]string, cur []Source) bool {
	if len(prev) != len(cur) {
		return true
	}
	for _, s := range cur {
		if prev[s.Path] != s.SHA256 {
			return true
		}
	}
	return false
}

// ownersRun is R26's owner_unavailable: a blocking lineage whose owner does
// not run in this round; the attempt does not count toward the cap.
func (rc *roundCtx) ownersRun(planned []ReviewerRun) error {
	if rc.st == nil {
		return nil
	}
	runs := map[string]bool{}
	for _, r := range planned {
		runs[r.Name] = r.Status == "pending"
	}
	for _, l := range rc.st.Lineages {
		if l.blocking() && !isChecker(l.Owner) && !runs[l.Owner] {
			return errorf(ExitError, "owner_unavailable", "%s is owned by %s, which does not run in this round (%s engine)", l.ID, l.Owner, rc.engine)
		}
	}
	return nil
}

func (rc *roundCtx) budgetLeft() int {
	used := 0
	if cy := rc.st.cycle(); cy != nil && !cy.Converged && !rc.o.Restart {
		used = cy.AgentRuns
	}
	return rc.s.set.MaxAgentRuns - used
}

// round opens round n, runs phase 2 (llm) and phase 3 (match, lineage,
// convergence).
func (rc *roundCtx) round(ctx context.Context, planned []ReviewerRun) (*Round, error) {
	s, st := rc.s, rc.st
	n := len(st.Rounds) + 1
	if cy := st.cycle(); cy == nil || cy.Converged || rc.o.Restart {
		st.Cycles = append(st.Cycles, Cycle{N: len(st.Cycles) + 1, FirstRound: n, Restart: rc.o.Restart})
	}
	rd := Round{
		N: n, Cycle: st.cycle().N, Content: s.content, PolicySHA: s.policy, DocSHA256: s.docSHA, HeadCommit: s.head,
		Sources: map[string]string{}, Engine: rc.engine, EngineReason: rc.reason, Required: RequiredReviewers(s.hasDetailed),
		Reviewers: planned,
	}
	for _, src := range s.sources.Included {
		rd.Sources[src.Path] = src.SHA256
	}
	if len(s.symbols) > 0 {
		rd.Symbols = s.symbols
	}
	r := &reconciler{st: st, round: n, docRel: s.rel, ran: map[string]bool{
		checkRefs: true, checkSections: true, checkPlan: true, injectionChecker: true,
	}}
	if err := rc.reviewersAndPrior(ctx, &rd, r); err != nil {
		return nil, err
	}
	mapper, err := s.mapper(ctx, st)
	if err != nil {
		return nil, err
	}
	r.mapper = mapper
	r.fold(s.checks.Findings)
	r.mergeLLM(rc.llmFindings, &s.set)
	rd.Warnings = append(rd.Warnings, r.warnings...)
	rd.Clean = roundClean(st, &rd, s.sources.Unstaged)
	rd.Downgrades = roundDowngrades(&rd, s.docType, s.hasDetailed, s.sources.MaxExcluded && codeReviewerRan(&rd))
	if rc.env != nil && !rc.env.prof.ToolsCheck {
		rd.Downgrades = append(rd.Downgrades, "tools_check_none")
	}
	st.Rounds = append(st.Rounds, rd)
	advanceCycle(st, &s.set)
	return st.lastRound(), nil
}

// convergedOver is R26's converged refusal: the current cycle converged over
// this content and policy, and no lineage can still change in a new round
// (blocking, unconfirmed fixed, or a pending contest). It returns that
// cycle's convergence record.
func convergedOver(st *State, content, policy string) *Convergence {
	cy := st.cycle()
	if cy == nil || !cy.Converged {
		return nil
	}
	for _, l := range st.Lineages {
		if l.blocking() || (l.Status == StFixed && !l.Confirmed) || l.Status == StContestPending {
			return nil
		}
	}
	for i := len(st.Convergences) - 1; i >= 0; i-- {
		if c := &st.Convergences[i]; c.Cycle == cy.N {
			if c.Content == content && c.PolicySHA == policy {
				return c
			}
			return nil
		}
	}
	return nil
}

func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}
