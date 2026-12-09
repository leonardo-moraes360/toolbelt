package bus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func assignTask(t *testing.T, s *Store, m Member, thread string, deps, paths []string) SendResult {
	t.Helper()
	res, err := s.Send(m, &SendInput{
		To:      "role:worker",
		Type:    TypeTaskAssign,
		Thread:  thread,
		Deps:    deps,
		Paths:   paths,
		Payload: json.RawMessage(`{"ticket":"` + thread + `"}`),
	})
	must(t, err)
	return res
}

func completeTask(t *testing.T, s *Store, m Member, thread string, epoch int64) CompleteResult {
	t.Helper()
	res, err := s.Complete(m, thread, epoch, json.RawMessage(`{"ok":true}`))
	must(t, err)
	return res
}

func wantErrIs(t *testing.T, err, target error, sub string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("got %v, want %v", err, target)
	}
	if sub != "" && !strings.Contains(err.Error(), sub) {
		t.Fatalf("error %q missing %q", err.Error(), sub)
	}
}

func TestChannelCloseRefusesWritesAndKeepsHistory(t *testing.T) {
	s, c, owner, worker := setup(t)
	assignTask(t, s, owner, "T-1", nil, []string{"internal/bus/store.go"})
	cl := claim(t, s, worker, "T-1")

	closed, err := s.CloseChannel("feature-x")
	must(t, err)
	if closed.ClosedAt == nil {
		t.Fatal("CloseChannel did not set ClosedAt")
	}
	c.add(5 * time.Second)
	again, err := s.CloseChannel("feature-x")
	must(t, err)
	if !again.ClosedAt.Equal(*closed.ClosedAt) {
		t.Fatalf("idempotent close changed ClosedAt: %v vs %v", again.ClosedAt, closed.ClosedAt)
	}
	if _, err := s.CloseChannel("missing"); err == nil {
		t.Fatal("close missing channel succeeded")
	}

	writes := map[string]error{
		"invite":   func() error { _, e := s.CreateInvite("feature-x", RoleWorker, "", 0); return e }(),
		"send":     func() error { _, e := s.Send(owner, &SendInput{To: "topic:board", Type: TypeQuery}); return e }(),
		"claim":    func() error { _, e := s.ClaimThread(worker, "T-2"); return e }(),
		"release":  func() error { _, e := s.Release(worker, "T-1", ReleaseOptions{}); return e }(),
		"complete": func() error { _, e := s.Complete(worker, "T-1", cl.Epoch, nil); return e }(),
		"hb":       func() error { _, e := s.Heartbeat(worker); return e }(),
		"watchdog": func() error { _, e := s.Watchdog("feature-x", false); return e }(),
		"revoke":   func() error { _, e := s.Revoke(owner, "T-1", "done"); return e }(),
		"extend":   func() error { _, e := s.ExtendChannel("feature-x", time.Hour); return e }(),
	}
	for name, err := range writes {
		wantErrIs(t, err, ErrChannelClosed, name[:0])
	}

	msgs, err := s.Log("feature-x", "", 10)
	must(t, err)
	if len(msgs) != 1 {
		t.Fatalf("log on closed channel: %+v", msgs)
	}
	_, err = s.Recv(context.Background(), worker, RecvOptions{Peek: true})
	must(t, err)
	st, err := s.Status("feature-x")
	must(t, err)
	tasks, err := s.Tasks("feature-x", TasksFilter{})
	must(t, err)
	if st.ClosedAt == nil || !tasks.Closed || len(tasks.Tasks) != 1 {
		t.Fatalf("closed reads: status=%+v tasks=%+v", st, tasks)
	}
}

func TestChannelsOpenFilter(t *testing.T) {
	s, c, _, _ := setup(t)
	_, _, err := s.CreateChannel("exp-ch", "boss", time.Minute, 0)
	must(t, err)
	_, _, err = s.CreateChannel("open-ch", "boss", 0, 0)
	must(t, err)
	_, err = s.CloseChannel("feature-x")
	must(t, err)
	c.add(2 * time.Minute)

	all, err := s.Channels()
	must(t, err)
	openOnly, err := s.ChannelsFiltered(true)
	must(t, err)
	if len(all) != 3 || len(openOnly) != 1 || openOnly[0].Name != "open-ch" {
		t.Fatalf("channels all=%d open=%+v", len(all), openOnly)
	}
}

func TestDepsValidationAndCycles(t *testing.T) {
	s, _, owner, _ := setup(t)
	for _, tc := range []struct {
		in   SendInput
		want error
	}{
		{SendInput{To: "topic:x", Type: TypeQuery, Thread: "T-1", Deps: []string{"T-0"}}, ErrDepsRequiresAssign},
		{SendInput{To: "role:worker", Type: TypeTaskAssign, Deps: []string{"T-0"}}, ErrDepsRequiresThread},
		{SendInput{To: "role:worker", Type: TypeTaskAssign, Thread: "T-1", Deps: []string{"T-1"}}, ErrDepsSelf},
	} {
		_, err := s.Send(owner, &tc.in)
		wantErrIs(t, err, tc.want, "")
	}
	assignTask(t, s, owner, "T-1", nil, nil)
	r2 := assignTask(t, s, owner, "T-2", []string{"T-1", "T-1"}, nil)
	if !slices.Equal(r2.Message.Deps, []string{"T-1"}) {
		t.Fatalf("stored deps: %v", r2.Message.Deps)
	}
	assignTask(t, s, owner, "T-3", []string{"T-1", "T-2"}, nil)
	_, err := s.Send(owner, &SendInput{To: "role:worker", Type: TypeTaskAssign, Thread: "T-1", Deps: []string{"T-3"}})
	wantErrIs(t, err, ErrDepsCycle, "")
}

func TestDepsEnforcementAndPendingFilter(t *testing.T) {
	s, _, owner, worker := setup(t)
	assignTask(t, s, owner, "T-1", nil, nil)
	assignTask(t, s, owner, "T-2", []string{"T-1"}, nil)
	assignTask(t, s, owner, "T-3", []string{"T-1", "T-2"}, nil)

	pend, err := s.Pending(worker, 0, 0, []Type{TypeTaskAssign}, true, 50)
	must(t, err)
	if len(pend) != 1 || pend[0].Thread != "T-1" {
		t.Fatalf("pending with blocked deps: %+v", pend)
	}
	_, err = s.ClaimThread(worker, "T-3")
	wantErrIs(t, err, ErrDepsBlocked, "T-1, T-2")

	c1 := claim(t, s, worker, "T-1")
	done1 := completeTask(t, s, worker, "T-1", c1.Epoch)
	if !slices.Equal(done1.Unblocked, []string{"T-2"}) {
		t.Fatalf("unblocked after T-1: %v", done1.Unblocked)
	}
	pend, err = s.Pending(worker, pend[0].Seq, 0, []Type{TypeTaskAssign}, true, 50)
	must(t, err)
	if len(pend) != 1 || pend[0].Thread != "T-2" {
		t.Fatalf("pending after T-1 complete: %+v", pend)
	}
	_, err = s.ClaimThread(worker, "T-3")
	wantErrIs(t, err, ErrDepsBlocked, "T-2")

	c2 := claim(t, s, worker, "T-2")
	done2 := completeTask(t, s, worker, "T-2", c2.Epoch)
	if !slices.Equal(done2.Unblocked, []string{"T-3"}) {
		t.Fatalf("unblocked after T-2: %v", done2.Unblocked)
	}
	if c3 := claim(t, s, worker, "T-3"); c3.Epoch != 1 {
		t.Fatalf("claim T-3: %+v", c3)
	}
	logged, err := s.Log("feature-x", "T-3", 10)
	must(t, err)
	if len(logged) != 1 || !slices.Equal(logged[0].Deps, []string{"T-1", "T-2"}) {
		t.Fatalf("log deps: %+v", logged)
	}
}

func TestPathOverlapsAndConflicts(t *testing.T) {
	s, c, owner, w1 := setup(t)
	w2 := third(t, s, "worker-2")

	for _, tc := range []struct {
		in   SendInput
		want error
	}{
		{SendInput{To: "topic:x", Type: TypeQuery, Thread: "Q", Paths: []string{"a.go"}}, ErrPathsRequiresAssign},
		{SendInput{To: "role:worker", Type: TypeTaskAssign, Paths: []string{"a.go"}}, ErrPathsRequiresThread},
		{SendInput{To: "role:worker", Type: TypeTaskAssign, Thread: "BAD", Paths: []string{"../escape"}}, ErrInvalidPath},
	} {
		_, err := s.Send(owner, &tc.in)
		wantErrIs(t, err, tc.want, "")
	}

	r1 := assignTask(t, s, owner, "T-1", nil, []string{"internal/bus/**"})
	r2 := assignTask(t, s, owner, "T-2", nil, []string{"internal/bus/store.go"})
	if len(r1.Overlaps) != 0 || len(r2.Overlaps) != 1 || r2.Overlaps[0].Thread != "T-1" {
		t.Fatalf("overlaps: r1=%+v r2=%+v", r1.Overlaps, r2.Overlaps)
	}

	c1 := claim(t, s, w1, "T-1")
	if !slices.Equal(c1.Paths, []string{"internal/bus/**"}) {
		t.Fatalf("inherited paths: %v", c1.Paths)
	}
	_, err := s.ClaimThread(w2, "T-2")
	wantErrIs(t, err, ErrPathConflict, "T-1")
	_, err = s.ClaimThreadWithOptions(w2, "RES-1", ClaimOptions{Paths: []string{"internal/bus/lease.go"}})
	wantErrIs(t, err, ErrPathConflict, "T-1")

	forced, err := s.ClaimThreadWithOptions(w2, "RES-1", ClaimOptions{Paths: []string{"internal/bus/lease.go"}, Force: true})
	must(t, err)
	if !slices.Equal(forced.Paths, []string{"internal/bus/lease.go"}) {
		t.Fatalf("forced paths: %v", forced.Paths)
	}
	// Same owner does not self-conflict; expired owner does not block another agent.
	claim(t, s, w1, "T-2")
	c.add(DefaultLease + time.Second)
	_, err = s.Heartbeat(w2)
	must(t, err)
	_, err = s.ClaimThreadWithOptions(w2, "NEW-1", ClaimOptions{Paths: []string{"internal/bus/store.go"}})
	must(t, err)
}

func TestManualClaimReleaseAndForceRelease(t *testing.T) {
	s, _, owner, w1 := setup(t)
	w2 := third(t, s, "worker-2")
	assignTask(t, s, owner, "T-1", nil, []string{"internal/bus/**"})
	c1 := claim(t, s, w1, "T-1")

	rel, err := s.Release(w1, "T-1", ReleaseOptions{Epoch: c1.Epoch, Reason: "handoff"})
	must(t, err)
	if rel.ReleasedBy != w1.ID() || rel.ReleaseReason != "handoff" {
		t.Fatalf("manual release: %+v", rel)
	}
	hb, err := s.Heartbeat(w1)
	must(t, err)
	if len(hb.Lost) != 0 || len(hb.Held) != 0 {
		t.Fatalf("voluntary release reported lost: %+v", hb)
	}
	st, err := s.Status("feature-x")
	must(t, err)
	if len(st.Claims) != 1 || st.Claims[0].Outcome == nil || *st.Claims[0].Outcome != "released" {
		t.Fatalf("manual release status: %+v", st.Claims)
	}
	_, err = s.Complete(w1, "T-1", c1.Epoch, nil)
	wantErrIs(t, err, ErrLeaseLost, "")

	c2 := claim(t, s, w2, "T-1")
	if c2.Epoch != 2 || c2.ReleasedBy != "" {
		t.Fatalf("takeover after release: %+v", c2)
	}
	if _, err := s.Release(w1, "T-1", ReleaseOptions{Force: true}); err == nil {
		t.Fatal("worker allowed to force-release")
	}
	_, err = s.Release(owner, "T-1", ReleaseOptions{Epoch: 99, Force: true})
	wantErrIs(t, err, ErrLeaseLost, "")
	_, err = s.Release(owner, "T-1", ReleaseOptions{Reason: "reassigned", Force: true})
	must(t, err)
	hb2, err := s.Heartbeat(w2)
	must(t, err)
	if len(hb2.Lost) != 1 || hb2.Lost[0].Reason != "reassigned" {
		t.Fatalf("force release not in Lost: %+v", hb2.Lost)
	}
}

func TestConcurrentConflictingPathClaims(t *testing.T) {
	s, _, _, w1 := setup(t)
	w2 := third(t, s, "worker-2")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, tc := range []struct {
		m      Member
		thread string
	}{{w1, "T-A"}, {w2, "T-B"}} {
		wg.Add(1)
		go func(i int, m Member, th string) {
			defer wg.Done()
			_, errs[i] = s.ClaimThreadWithOptions(m, th, ClaimOptions{Paths: []string{"internal/bus/store.go"}})
		}(i, tc.m, tc.thread)
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one overlapping path claim must win: %v / %v", errs[0], errs[1])
	}
	loser := errs[0]
	if loser == nil {
		loser = errs[1]
	}
	wantErrIs(t, loser, ErrPathConflict, "")
}

func setupTasksFixture(t *testing.T) (s *Store, owner, w1 Member, c1 Claim) {
	t.Helper()
	s, _, owner, w1 = setup(t)
	assignTask(t, s, owner, "T-1", nil, []string{"a.go"})
	assignTask(t, s, owner, "T-2", []string{"T-1"}, []string{"b.go"})
	assignTask(t, s, owner, "T-3", nil, []string{"c.go"})
	assignTask(t, s, owner, "T-4", nil, nil)
	c1 = claim(t, s, w1, "T-1")
	_, err := s.ClaimThreadWithOptions(w1, "RES-1", ClaimOptions{Paths: []string{"docs/**"}})
	must(t, err)
	_, err = s.Revoke(owner, "T-4", "canceled")
	must(t, err)
	return s, owner, w1, c1
}

func TestTasksViewStatesAndNoSecretLeak(t *testing.T) {
	s, _, w1, c1 := setupTasksFixture(t)
	res, err := s.Tasks("feature-x", TasksFilter{})
	must(t, err)
	if len(res.Tasks) != 5 {
		t.Fatalf("expected 5 tasks, got %d", len(res.Tasks))
	}
	byThread := map[string]TaskInfo{}
	for _, tk := range res.Tasks {
		byThread[tk.Thread] = tk
	}
	wantStates := map[string]string{
		"T-1": StateClaimed, "T-2": StateBlocked, "T-3": StateAssigned, "T-4": StateRevoked, "RES-1": StateClaimed,
	}
	for th, want := range wantStates {
		if byThread[th].State != want {
			t.Errorf("%s state = %q, want %q", th, byThread[th].State, want)
		}
	}
	if byThread["T-1"].LeaseEndsAt == nil || !slices.Equal(byThread["T-1"].Paths, []string{"a.go"}) {
		t.Fatalf("T-1 details: %+v", byThread["T-1"])
	}
	if !slices.Equal(byThread["T-2"].BlockedBy, []string{"T-1"}) {
		t.Fatalf("T-2 blocked_by: %+v", byThread["T-2"])
	}
	b, err := json.Marshal(res)
	must(t, err)
	if strings.Contains(string(b), "ticket") || strings.Contains(string(b), "token") {
		t.Fatalf("tasks JSON leaked payload/token: %s", b)
	}
	completeTask(t, s, w1, "T-1", c1.Epoch)
	after, err := s.Tasks("feature-x", TasksFilter{Thread: "T-2"})
	must(t, err)
	if len(after.Tasks) != 1 || after.Tasks[0].State != StateAssigned || len(after.Tasks[0].BlockedBy) != 0 {
		t.Fatalf("T-2 after T-1 complete: %+v", after.Tasks)
	}
}

func TestTasksFilters(t *testing.T) {
	s, _, w1, _ := setupTasksFixture(t)
	cases := []struct {
		filter TasksFilter
		want   int
	}{
		{TasksFilter{State: StateBlocked}, 1},
		{TasksFilter{Owner: w1.Name}, 2},
		{TasksFilter{State: "open"}, 4},
		{TasksFilter{Thread: "T-3"}, 1},
	}
	for _, tc := range cases {
		got, err := s.Tasks("feature-x", tc.filter)
		must(t, err)
		if len(got.Tasks) != tc.want {
			t.Errorf("filter %+v: got %d tasks, want %d", tc.filter, len(got.Tasks), tc.want)
		}
	}
	if _, err := s.Tasks("feature-x", TasksFilter{State: "bogus"}); err == nil {
		t.Fatal("invalid state accepted")
	}
}

// writeV4Store builds a frozen v4 database on top of v3Schema (reusing the v3
// DDL to avoid duplicated schema blocks across test files).
func writeV4Store(t *testing.T, extra string) string {
	t.Helper()
	dir := writeV3Store(t, `ALTER TABLE messages ADD COLUMN parent TEXT;`+linksSchema+`PRAGMA user_version = 4;`+extra)
	return dir
}

func TestMigrateV4ToV5(t *testing.T) {
	dir := writeV4Store(t, "")
	s, err := Open(dir)
	must(t, err)
	defer s.Close()
	if v := userVersion(t, s); v != SchemaVersion {
		t.Fatalf("user_version %d, want %d", v, SchemaVersion)
	}
	msgs, err := s.Log("c", "", 10)
	must(t, err)
	if len(msgs) != 1 || msgs[0].Thread != "T" || len(msgs[0].Deps) != 0 || len(msgs[0].Paths) != 0 {
		t.Fatalf("messages after v4->v5: %+v", msgs)
	}
	cl, err := s.Claim("c", "T")
	must(t, err)
	if cl.Epoch != 2 || cl.ReleasedBy != "" || len(cl.Paths) != 0 {
		t.Fatalf("claim after v4->v5: %+v", cl)
	}
	boss := Member{Channel: "c", Name: "boss", Role: RoleSupervisor}
	assignTask(t, s, boss, "T2", []string{"T"}, []string{"cmd/tb/bus.go"})
	tasks, err := s.Tasks("c", TasksFilter{})
	must(t, err)
	ch, err := s.CloseChannel("c")
	must(t, err)
	if len(tasks.Tasks) != 2 || ch.ClosedAt == nil {
		t.Fatalf("post-migration ops: tasks=%d closed=%v", len(tasks.Tasks), ch.ClosedAt)
	}
}

func TestMigrateV4FailureLeavesV4(t *testing.T) {
	dir := writeV4Store(t, `ALTER TABLE channels ADD COLUMN closed_at INTEGER;`)
	if s, err := Open(dir); err == nil {
		s.Close()
		t.Fatal("migration over conflicting column succeeded")
	}
	db, err := sql.Open("sqlite", filepath.Join(Dir(dir), "bus.db"))
	must(t, err)
	defer db.Close()
	var v, tables int
	must(t, db.QueryRow(`PRAGMA user_version`).Scan(&v))
	must(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('task_deps', 'task_paths')`).Scan(&tables))
	if v != 4 || tables != 0 {
		t.Fatalf("after failed v4->v5: version %d, new tables %d", v, tables)
	}
}

func TestOpenRefusesFutureSchemaV6(t *testing.T) {
	dir := writeV4Store(t, `PRAGMA user_version = 6;`)
	if s, err := Open(dir); err == nil {
		s.Close()
		t.Fatal("future v6 schema accepted")
	} else if !strings.Contains(err.Error(), "unknown bus schema v6") {
		t.Fatalf("unexpected error: %v", err)
	}
}
