package bus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Bus coordination features (schema v5): channel close, task dependencies (O8),
// channel tasks view (O10), manual claim release & path reservations (O11), and
// cross-task path overlap detection (O12).

// StateBlocked is the task state when an unclaimed task has unsatisfied deps.
const StateBlocked = "blocked"

// Coordination error codes (error text prefixes, matching hierarchy.go).
var (
	ErrChannelClosed      = errors.New("channel_closed")
	ErrDepsBlocked        = errors.New("deps_blocked")
	ErrDepsRequiresAssign = errors.New("deps_requires_assign")
	ErrDepsRequiresThread = errors.New("deps_requires_thread")
	ErrDepsSelf           = errors.New("deps_self")
	ErrDepsCycle          = errors.New("deps_cycle")
)

// coordSchema is shared by fresh schema creation and the v4 -> v5 migration so
// the two cannot drift.
const coordSchema = `
CREATE TABLE task_deps (
	channel TEXT NOT NULL REFERENCES channels(name),
	thread  TEXT NOT NULL,
	dep     TEXT NOT NULL,
	PRIMARY KEY (channel, thread, dep)
);
CREATE INDEX task_deps_dep ON task_deps(channel, dep);
CREATE TABLE task_paths (
	channel TEXT NOT NULL REFERENCES channels(name),
	thread  TEXT NOT NULL,
	path    TEXT NOT NULL,
	PRIMARY KEY (channel, thread, path)
);
CREATE INDEX task_paths_thread ON task_paths(channel, thread);
`

// migrateV4 adds channel close, message/claim deps & paths, release metadata,
// and the task_deps / task_paths tables.
func migrateV4(tx *sql.Tx) error {
	for _, q := range []string{
		`ALTER TABLE channels ADD COLUMN closed_at INTEGER`,
		`ALTER TABLE messages ADD COLUMN deps TEXT`,
		`ALTER TABLE messages ADD COLUMN paths TEXT`,
		`ALTER TABLE claims ADD COLUMN released_by TEXT`,
		`ALTER TABLE claims ADD COLUMN release_reason TEXT`,
		`ALTER TABLE claims ADD COLUMN paths TEXT`,
		coordSchema,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migrating bus schema v4 -> v5: %w", err)
		}
	}
	return nil
}

// CloseChannel closes a channel so new writes (invites, joins, sends, claims,
// releases, completes, heartbeats, watchdog, revokes, extends) are refused
// while read history (recv, log, show, tasks, tree) stays accessible.
// Human-only (CLI), idempotent.
func (s *Store) CloseChannel(name string) (Channel, error) {
	var ch Channel
	err := s.tx(func(tx *sql.Tx) error {
		now := s.nowNS()
		cur, err := readChannel(tx, name)
		if err != nil {
			return err
		}
		if cur.ClosedAt != nil {
			ch = cur
			return nil
		}
		if _, err := tx.Exec(`UPDATE channels SET closed_at = ? WHERE name = ?`, now, name); err != nil {
			return err
		}
		t := fromNS(now)
		cur.ClosedAt = &t
		ch = cur
		return nil
	})
	return ch, err
}

// ChannelsFiltered lists all channels, or only open (non-closed, non-expired)
// channels when onlyOpen is true.
func (s *Store) ChannelsFiltered(onlyOpen bool) ([]Channel, error) {
	rows, err := s.db.Query(`SELECT name, owner, created_at, expires_at, lease_ns, closed_at FROM channels ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.nowNS()
	out := []Channel{}
	for rows.Next() {
		ch, err := scanChannelRow(rows)
		if err != nil {
			return nil, err
		}
		if onlyOpen && !isChannelOpen(&ch, now) {
			continue
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

func isChannelOpen(ch *Channel, now int64) bool {
	if ch.ClosedAt != nil {
		return false
	}
	if ch.ExpiresAt != nil && now >= ch.ExpiresAt.UnixNano() {
		return false
	}
	return true
}

func scanChannelRow(r rowScanner) (Channel, error) {
	var ch Channel
	var created, lease int64
	var exp, closed sql.NullInt64
	if err := r.Scan(&ch.Name, &ch.Owner, &created, &exp, &lease, &closed); err != nil {
		return Channel{}, err
	}
	ch.Lease = time.Duration(lease)
	ch.CreatedAt = fromNS(created)
	ch.ExpiresAt = optTime(exp)
	ch.ClosedAt = optTime(closed)
	return ch, nil
}

func readChannel(q queryRower, name string) (Channel, error) {
	ch, err := scanChannelRow(q.QueryRow(`SELECT name, owner, created_at, expires_at, lease_ns, closed_at FROM channels WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, fmt.Errorf("channel %q does not exist", name)
	}
	return ch, err
}

// --- JSON string slice helpers (for nullable TEXT columns) ---

func encodeStringList(ss []string) sql.NullString {
	if len(ss) == 0 {
		return sql.NullString{}
	}
	b, _ := json.Marshal(ss)
	return sql.NullString{String: string(b), Valid: true}
}

func decodeStringList(ns sql.NullString) []string {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(ns.String), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// --- Dependencies (O8) ---

// normalizeDeps validates, deduplicates and sorts task.assign dependencies.
func normalizeDeps(in *SendInput) ([]string, error) {
	if len(in.Deps) == 0 {
		return nil, nil
	}
	if in.Type != TypeTaskAssign {
		return nil, fmt.Errorf("%w: only task.assign can declare deps", ErrDepsRequiresAssign)
	}
	if in.Thread == "" {
		return nil, fmt.Errorf("%w: task.assign with deps requires a thread", ErrDepsRequiresThread)
	}
	seen := make(map[string]struct{}, len(in.Deps))
	out := make([]string, 0, len(in.Deps))
	for _, raw := range in.Deps {
		d := strings.TrimSpace(raw)
		if d == "" {
			return nil, fmt.Errorf("invalid dep %q (must be a non-empty thread id)", raw)
		}
		if err := validRef("dep", d); err != nil {
			return nil, err
		}
		if d == in.Thread {
			return nil, fmt.Errorf("%w: thread %q cannot depend on itself", ErrDepsSelf, in.Thread)
		}
		if _, dup := seen[d]; dup {
			continue
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}
	sort.Strings(out)
	return out, nil
}

// validatePathsForSend validates paths declared on SendInput.
func validatePathsForSend(in *SendInput) ([]string, error) {
	if len(in.Paths) == 0 {
		return nil, nil
	}
	if in.Type != TypeTaskAssign {
		return nil, fmt.Errorf("%w: only task.assign can declare paths", ErrPathsRequiresAssign)
	}
	if in.Thread == "" {
		return nil, fmt.Errorf("%w: task.assign with paths requires a thread", ErrPathsRequiresThread)
	}
	return NormalizePaths(in.Paths)
}

// checkDepsNoCycle ensures adding thread -> deps does not form a cycle in task_deps.
func checkDepsNoCycle(tx *sql.Tx, channel, thread string, deps []string) error {
	if len(deps) == 0 {
		return nil
	}
	adj, err := loadDepAdj(tx, channel)
	if err != nil {
		return err
	}
	visited := map[string]bool{}
	queue := append([]string(nil), deps...)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == thread {
			return fmt.Errorf("%w: adding deps on %q would create a dependency cycle", ErrDepsCycle, thread)
		}
		if visited[cur] {
			continue
		}
		visited[cur] = true
		queue = append(queue, adj[cur]...)
	}
	return nil
}

func loadDepAdj(q queryer, channel string) (map[string][]string, error) {
	rows, err := q.Query(`SELECT thread, dep FROM task_deps WHERE channel = ? ORDER BY thread, dep`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var th, dep string
		if err := rows.Scan(&th, &dep); err != nil {
			return nil, err
		}
		out[th] = append(out[th], dep)
	}
	return out, rows.Err()
}

func insertTaskDeps(tx *sql.Tx, channel, thread string, deps []string) error {
	for _, d := range deps {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO task_deps(channel, thread, dep) VALUES (?, ?, ?)`, channel, thread, d); err != nil {
			return err
		}
	}
	return nil
}

func insertTaskPaths(tx *sql.Tx, channel, thread string, paths []string) error {
	for _, p := range paths {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO task_paths(channel, thread, path) VALUES (?, ?, ?)`, channel, thread, p); err != nil {
			return err
		}
	}
	return nil
}

// selectUnsatisfiedDeps finds deps of (channel, thread) that are not yet completed.
const selectUnsatisfiedDeps = `SELECT d.dep FROM task_deps d
	WHERE d.channel = ? AND d.thread = ?
	AND NOT EXISTS (
		SELECT 1 FROM claims c
		WHERE c.channel = d.channel AND c.thread = d.dep AND c.completed_at IS NOT NULL
	)
	ORDER BY d.dep`

func unsatisfiedDeps(q queryer, channel, thread string) ([]string, error) {
	rows, err := q.Query(selectUnsatisfiedDeps, channel, thread)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var dep string
		if err := rows.Scan(&dep); err != nil {
			return nil, err
		}
		out = append(out, dep)
	}
	return out, rows.Err()
}

// unblockedByComplete returns threads that depended on completedThread and now
// have all of their dependencies completed (and are not themselves completed or revoked).
const selectUnblockedByComplete = `SELECT DISTINCT d.thread FROM task_deps d
	WHERE d.channel = ? AND d.dep = ?
	AND NOT EXISTS (
		SELECT 1 FROM claims c
		WHERE c.channel = d.channel AND c.thread = d.thread
		AND (c.completed_at IS NOT NULL OR c.revoked_at IS NOT NULL)
	)
	AND NOT EXISTS (
		SELECT 1 FROM task_deps d2
		WHERE d2.channel = d.channel AND d2.thread = d.thread
		AND NOT EXISTS (
			SELECT 1 FROM claims c2
			WHERE c2.channel = d2.channel AND c2.thread = d2.dep AND c2.completed_at IS NOT NULL
		)
	)
	ORDER BY d.thread`

func unblockedByComplete(q queryer, channel, completedThread string) ([]string, error) {
	rows, err := q.Query(selectUnblockedByComplete, channel, completedThread)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var th string
		if err := rows.Scan(&th); err != nil {
			return nil, err
		}
		out = append(out, th)
	}
	return out, rows.Err()
}

// --- Path reservations & overlap detection (O11 / O12) ---

func taskPathsOf(q queryer, channel, thread string) ([]string, error) {
	rows, err := q.Query(`SELECT path FROM task_paths WHERE channel = ? AND thread = ? ORDER BY path`, channel, thread)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func loadAllTaskPaths(q queryer, channel string) (map[string][]string, error) {
	rows, err := q.Query(`SELECT thread, path FROM task_paths WHERE channel = ? ORDER BY thread, path`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var th, p string
		if err := rows.Scan(&th, &p); err != nil {
			return nil, err
		}
		out[th] = append(out[th], p)
	}
	return out, rows.Err()
}

// findTaskPathOverlaps checks paths against other open tasks and active claims
// in the same channel (O12, Dogfood #53). Used on Send to report warnings.
func findTaskPathOverlaps(tx *sql.Tx, channel, thread string, paths []string, lease time.Duration, now int64) ([]PathOverlap, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	assigns, err := loadAssigns(tx, channel, now)
	if err != nil {
		return nil, err
	}
	claims, err := loadClaims(tx, channel)
	if err != nil {
		return nil, err
	}
	tpaths, err := loadAllTaskPaths(tx, channel)
	if err != nil {
		return nil, err
	}
	alive, err := loadAgentLiveness(tx, channel, lease, now)
	if err != nil {
		return nil, err
	}
	threads := collectPathThreads(claims, tpaths)
	var overlaps []PathOverlap
	for _, other := range threads {
		if other == thread {
			continue
		}
		state, owner, active := activePathHolder(claims[other], assigns[other], alive)
		if !active {
			continue
		}
		otherPaths := effectivePaths(claims[other], tpaths[other])
		overlaps = appendOverlaps(overlaps, other, state, owner, paths, otherPaths)
	}
	return overlaps, nil
}

func collectPathThreads(claims map[string]*Claim, tpaths map[string][]string) []string {
	set := map[string]struct{}{}
	for th := range tpaths {
		set[th] = struct{}{}
	}
	for th, c := range claims {
		if len(c.Paths) > 0 {
			set[th] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for th := range set {
		out = append(out, th)
	}
	sort.Strings(out)
	return out
}

func activePathHolder(c *Claim, a *assignInfo, alive map[string]bool) (state, owner string, active bool) {
	if c != nil {
		switch {
		case c.RevokedAt != nil || c.CompletedAt != nil:
			return "", "", false
		case c.ReleasedAt != nil:
			return StateReleased, c.Owner, true
		case !alive[c.Owner]:
			return StateExpired, c.Owner, true
		default:
			return StateClaimed, c.Owner, true
		}
	}
	if a != nil && a.live {
		return StateAssigned, "", true
	}
	return "", "", false
}

func effectivePaths(c *Claim, declared []string) []string {
	if c == nil {
		return declared
	}
	return mergePaths(declared, c.Paths)
}

func appendOverlaps(out []PathOverlap, other, state, owner string, mine, theirs []string) []PathOverlap {
	for _, p := range mine {
		for _, q := range theirs {
			if PathsOverlap(p, q) {
				out = append(out, PathOverlap{Thread: other, State: state, Owner: owner, Path: p, OtherPath: q})
			}
		}
	}
	return out
}

// findClaimPathConflicts checks whether paths overlap any currently held active
// claim owned by another agent in the same channel (O11/O12).
func findClaimPathConflicts(tx *sql.Tx, m Member, thread string, paths []string, lease time.Duration, now int64) ([]PathOverlap, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	claims, err := openClaims(tx, m.Channel)
	if err != nil {
		return nil, err
	}
	alive, err := loadAgentLiveness(tx, m.Channel, lease, now)
	if err != nil {
		return nil, err
	}
	var conflicts []PathOverlap
	for i := range claims {
		c := &claims[i]
		if c.Thread == thread || c.Owner == m.ID() || c.RevokedAt != nil || c.ReleasedAt != nil || len(c.Paths) == 0 {
			continue
		}
		if !alive[c.Owner] {
			continue
		}
		conflicts = appendOverlaps(conflicts, c.Thread, StateClaimed, c.Owner, paths, c.Paths)
	}
	return conflicts, nil
}

func requireNoPathConflicts(tx *sql.Tx, m Member, thread string, paths []string, force bool, lease time.Duration, now int64) error {
	if force || len(paths) == 0 {
		return nil
	}
	conflicts, err := findClaimPathConflicts(tx, m, thread, paths, lease, now)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return formatPathConflictError(conflicts)
	}
	return nil
}

func formatPathConflictError(conflicts []PathOverlap) error {
	parts := make([]string, 0, len(conflicts))
	for _, ov := range conflicts {
		parts = append(parts, fmt.Sprintf("%q overlaps %q held by %s on %q", ov.Path, ov.OtherPath, ov.Owner, ov.Thread))
	}
	return fmt.Errorf("%w: %s", ErrPathConflict, strings.Join(parts, "; "))
}

// loadAgentLiveness returns agentID -> alive for the channel.
func loadAgentLiveness(q queryer, channel string, lease time.Duration, now int64) (map[string]bool, error) {
	rows, err := q.Query(`SELECT name, last_seen FROM agents WHERE channel = ?`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		var ls sql.NullInt64
		if err := rows.Scan(&name, &ls); err != nil {
			return nil, err
		}
		v := min(ls.Int64, now)
		out[AgentID(name)] = ls.Valid && now < v+int64(lease)
	}
	return out, rows.Err()
}

// --- Claim with paths & force (O11/O12) ---

// ClaimOptions customizes ClaimThreadWithOptions.
type ClaimOptions struct {
	Paths []string
	Force bool
}

// ClaimThreadWithOptions takes a thread with optional path reservations and
// conflict override (O11/O12). It enforces unsatisfied deps (O8) and active
// claim path conflicts (unless Force is true).
func (s *Store) ClaimThreadWithOptions(m Member, thread string, opt ClaimOptions) (Claim, error) {
	return s.claimThreadWithOptions(m, thread, "", opt)
}

// --- Manual Claim Release (O11) ---

// ReleaseOptions controls manual claim release.
type ReleaseOptions struct {
	Epoch  int64  // optional (>0 fences against stale epoch)
	Reason string // optional; defaults to "manual"
	Force  bool   // CLI supervisor/router only: release another owner's claim
}

type claimReleasedEvent struct {
	State      string `json:"state"`
	Thread     string `json:"thread"`
	Owner      string `json:"owner"`
	ReleasedBy string `json:"released_by"`
	Epoch      int64  `json:"epoch"`
	Reason     string `json:"reason"`
}

func validateReleaseInput(m Member, thread string, opt ReleaseOptions) (string, error) {
	if thread == "" {
		return "", errors.New("thread is required")
	}
	if err := validRef("thread", thread); err != nil {
		return "", err
	}
	reason := strings.TrimSpace(opt.Reason)
	if reason == "" {
		reason = "manual"
	}
	if !reasonRe.MatchString(reason) {
		return "", fmt.Errorf("invalid release reason %q (use [a-z_])", reason)
	}
	if opt.Force && m.Role != RoleRouter && m.Role != RoleSupervisor {
		return "", errors.New("only router or supervisor can force-release another agent's claim")
	}
	return reason, nil
}

// Release manually releases a held claim so another agent (or the same agent)
// can claim it with epoch+1, immediately freeing its path reservations (O11).
// An owner can always release its own claim; with Force=true, a router or
// supervisor can release another agent's claim (CLI only; never exposed in MCP).
func (s *Store) Release(m Member, thread string, opt ReleaseOptions) (Claim, error) {
	reason, err := validateReleaseInput(m, thread, opt)
	if err != nil {
		return Claim{}, err
	}
	var out Claim
	err = s.tx(func(tx *sql.Tx) error {
		now := s.nowNS()
		if _, err := activeChannel(tx, m.Channel, now); err != nil {
			return err
		}
		cur, err := scanClaim(tx.QueryRow(selectClaim, m.Channel, thread))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: thread %q", ErrNoClaim, thread)
		}
		if err != nil {
			return err
		}
		if err := checkReleasable(&cur, m, thread, opt); err != nil {
			return err
		}
		if err := s.touch(tx, m, now); err != nil {
			return err
		}
		if err := applyManualRelease(tx, &cur, m, reason, now); err != nil {
			return err
		}
		out, err = scanClaim(tx.QueryRow(selectClaim, m.Channel, thread))
		return err
	})
	return out, err
}

func applyManualRelease(tx *sql.Tx, cur *Claim, m Member, reason string, now int64) error {
	if _, err := tx.Exec(`UPDATE claims SET released_at = ?, released_by = ?, release_reason = ? WHERE channel = ? AND thread = ?`,
		now, m.ID(), reason, m.Channel, cur.Thread); err != nil {
		return err
	}
	ev := claimReleasedEvent{State: "claim_released", Thread: cur.Thread, Owner: cur.Owner, ReleasedBy: m.ID(), Epoch: cur.Epoch, Reason: reason}
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = insertMessage(tx, m.Channel, m.ID(), "topic:board", cur.Thread, "", TypeTaskStatus, "", "", "", 0, payload, now, nil, nil)
	return err
}

func checkReleasable(cur *Claim, m Member, thread string, opt ReleaseOptions) error {
	switch {
	case cur.RevokedAt != nil:
		return fmt.Errorf("%w: thread %q was revoked by %s (%s)", ErrLeaseLost, thread, cur.RevokedBy, cur.RevokeReason)
	case cur.CompletedAt != nil:
		return fmt.Errorf("thread %q already completed by %s", thread, cur.Owner)
	case cur.ReleasedAt != nil:
		return fmt.Errorf("%w: thread %q is already released", ErrLeaseLost, thread)
	case cur.Owner != m.ID() && !opt.Force:
		return fmt.Errorf("%w: thread %q is owned by %s (pass --force as supervisor/router to release another agent's claim)", ErrLeaseLost, thread, cur.Owner)
	case opt.Epoch > 0 && cur.Epoch != opt.Epoch:
		return fmt.Errorf("%w: thread %q is at epoch %d, not %d", ErrLeaseLost, thread, cur.Epoch, opt.Epoch)
	}
	return nil
}

// --- Channel tasks view (O10) ---

// TasksFilter restricts Store.Tasks output.
type TasksFilter struct {
	State  string // optional: open, blocked, assigned, claimed, expired, released, completed, revoked
	Owner  string // optional: agent:<name> or <name>
	Thread string // optional: exact thread id
}

// TaskInfo is a read-only summary of a task/claim in a channel (O10). It never
// carries payloads, results, tokens, invites or Agent Card sessions.
type TaskInfo struct {
	Thread      string     `json:"thread"`
	State       string     `json:"state"`
	Owner       string     `json:"owner,omitempty"`
	Epoch       int64      `json:"epoch,omitempty"`
	Outcome     *string    `json:"outcome,omitempty"`
	LeaseEndsAt *time.Time `json:"lease_ends_at,omitempty"`
	Parent      string     `json:"parent,omitempty"`
	Deps        []string   `json:"deps,omitempty"`
	BlockedBy   []string   `json:"blocked_by,omitempty"`
	Paths       []string   `json:"paths,omitempty"`
	AssignedBy  string     `json:"assigned_by,omitempty"`
	AssignID    string     `json:"assign_id,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	ClaimedAt   *time.Time `json:"claimed_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

// TasksResult is returned by Store.Tasks.
type TasksResult struct {
	Channel string     `json:"channel"`
	Closed  bool       `json:"closed,omitempty"`
	Tasks   []TaskInfo `json:"tasks"`
}

var validTaskStates = map[string]bool{
	"": true, "open": true, StateBlocked: true, StateAssigned: true, StateClaimed: true,
	StateExpired: true, StateReleased: true, StateCompleted: true, StateRevoked: true,
}

func validateTasksFilter(f *TasksFilter) (string, error) {
	if !validTaskStates[f.State] {
		return "", fmt.Errorf("invalid state %q (use open, blocked, assigned, claimed, expired, released, completed or revoked)", f.State)
	}
	owner := strings.TrimSpace(f.Owner)
	if owner != "" && !strings.HasPrefix(owner, "agent:") {
		owner = AgentID(owner)
	}
	return owner, nil
}

type taskSnap struct {
	ch       Channel
	assigns  map[string]*assignInfo
	links    map[string]linkInfo
	claims   map[string]*Claim
	deps     map[string][]string
	paths    map[string][]string
	lastSeen map[string]int64
	alive    map[string]bool
	now      int64
}

// Tasks returns a structured, read-only view of all tasks and claims in a
// channel (O10). Uses a deferred read snapshot so it never takes the write lock
// and works on expired and closed channels.
func (s *Store) Tasks(channel string, filter TasksFilter) (TasksResult, error) {
	ownerFilter, err := validateTasksFilter(&filter)
	if err != nil {
		return TasksResult{}, err
	}
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return TasksResult{}, err
	}
	defer conn.Close() //nolint:errcheck // read-only
	if _, err := conn.ExecContext(ctx, "BEGIN DEFERRED"); err != nil {
		return TasksResult{}, err
	}
	defer conn.ExecContext(ctx, "ROLLBACK") //nolint:errcheck // read-only
	tx := connReader{ctx: ctx, c: conn}
	snap, err := loadTaskSnap(tx, channel, s.nowNS())
	if err != nil {
		return TasksResult{}, err
	}
	return buildTasksResult(snap, &filter, ownerFilter), nil
}

func loadTaskSnap(tx treeReader, channel string, now int64) (*taskSnap, error) {
	ch, err := readChannel(tx, channel)
	if err != nil {
		return nil, err
	}
	assigns, err := loadAssignsWithCreated(tx, channel, now)
	if err != nil {
		return nil, err
	}
	links, _, err := loadLinks(tx, channel, assigns)
	if err != nil {
		return nil, err
	}
	claims, err := loadClaims(tx, channel)
	if err != nil {
		return nil, err
	}
	deps, err := loadDepAdj(tx, channel)
	if err != nil {
		return nil, err
	}
	paths, err := loadAllTaskPaths(tx, channel)
	if err != nil {
		return nil, err
	}
	lastSeen, alive, err := loadAgentLeaseMap(tx, channel, ch.Lease, now)
	if err != nil {
		return nil, err
	}
	return &taskSnap{ch: ch, assigns: assigns, links: links, claims: claims, deps: deps, paths: paths, lastSeen: lastSeen, alive: alive, now: now}, nil
}

func loadAssignsWithCreated(tx treeReader, channel string, now int64) (map[string]*assignInfo, error) {
	rows, err := tx.Query(`SELECT seq, id, sender, thread, expires_at, created_at FROM messages
		WHERE channel = ? AND type = 'task.assign' AND thread IS NOT NULL ORDER BY seq`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*assignInfo{}
	for rows.Next() {
		var seq, created int64
		var id, by, thread string
		var exp sql.NullInt64
		if err := rows.Scan(&seq, &id, &by, &thread, &exp, &created); err != nil {
			return nil, err
		}
		a := out[thread]
		if a == nil {
			a = &assignInfo{seq: seq, by: by, id: id, createdAt: fromNS(created)}
			out[thread] = a
		}
		if !exp.Valid || exp.Int64 > now {
			a.live = true
		}
	}
	return out, rows.Err()
}

func loadAgentLeaseMap(tx treeReader, channel string, lease time.Duration, now int64) (lastSeen map[string]int64, alive map[string]bool, err error) {
	rows, err := tx.Query(`SELECT name, last_seen FROM agents WHERE channel = ?`, channel)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	lastSeen = map[string]int64{}
	alive = map[string]bool{}
	for rows.Next() {
		var name string
		var ls sql.NullInt64
		if err := rows.Scan(&name, &ls); err != nil {
			return nil, nil, err
		}
		id := AgentID(name)
		v := min(ls.Int64, now)
		lastSeen[id] = v
		alive[id] = ls.Valid && now < v+int64(lease)
	}
	return lastSeen, alive, rows.Err()
}

func buildTasksResult(snap *taskSnap, filter *TasksFilter, ownerFilter string) TasksResult {
	threads := collectTaskThreads(snap.assigns, snap.claims)
	res := TasksResult{Channel: snap.ch.Name, Closed: snap.ch.ClosedAt != nil, Tasks: []TaskInfo{}}
	for _, th := range threads {
		if filter.Thread != "" && th != filter.Thread {
			continue
		}
		info := makeTaskInfo(snap, th)
		if !matchesTaskFilter(&info, filter.State, ownerFilter) {
			continue
		}
		res.Tasks = append(res.Tasks, info)
	}
	return res
}

func collectTaskThreads(assigns map[string]*assignInfo, claims map[string]*Claim) []string {
	type item struct {
		thread string
		order  int64
	}
	seen := map[string]bool{}
	var list []item
	for th, a := range assigns {
		seen[th] = true
		list = append(list, item{thread: th, order: a.createdAt.UnixNano()})
	}
	for th, c := range claims {
		if seen[th] {
			continue
		}
		list = append(list, item{thread: th, order: c.ClaimedAt.UnixNano()})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].order != list[j].order {
			return list[i].order < list[j].order
		}
		return list[i].thread < list[j].thread
	})
	out := make([]string, len(list))
	for i, it := range list {
		out[i] = it.thread
	}
	return out
}

func makeTaskInfo(snap *taskSnap, th string) TaskInfo {
	a := snap.assigns[th]
	c := snap.claims[th]
	deps := snap.deps[th]
	blocked := computeBlockedDeps(deps, snap.claims)
	info := TaskInfo{
		Thread:    th,
		Parent:    snap.links[th].parent,
		Deps:      deps,
		BlockedBy: blocked,
		Paths:     effectivePaths(c, snap.paths[th]),
	}
	if a != nil {
		info.AssignedBy = a.by
		info.AssignID = a.id
		info.CreatedAt = a.createdAt
	}
	if c == nil {
		info.State = unclaimedTaskState(a, blocked)
		return info
	}
	if info.CreatedAt.IsZero() {
		info.CreatedAt = c.ClaimedAt
	}
	info.Owner = c.Owner
	info.Epoch = c.Epoch
	claimed := c.ClaimedAt
	info.ClaimedAt = &claimed
	info.CompletedAt = c.CompletedAt
	info.State = claimedTaskState(c, snap.alive[c.Owner])
	info.Outcome = taskOutcome(info.State, c)
	if info.State == StateClaimed {
		if ls, ok := snap.lastSeen[c.Owner]; ok && ls > 0 {
			ends := fromNS(ls + int64(snap.ch.Lease))
			info.LeaseEndsAt = &ends
		}
	}
	return info
}

func computeBlockedDeps(deps []string, claims map[string]*Claim) []string {
	var blocked []string
	for _, d := range deps {
		if dc := claims[d]; dc == nil || dc.CompletedAt == nil {
			blocked = append(blocked, d)
		}
	}
	return blocked
}

func unclaimedTaskState(a *assignInfo, blocked []string) string {
	if a != nil && !a.live {
		return StateExpired
	}
	if len(blocked) > 0 {
		return StateBlocked
	}
	return StateAssigned
}

func claimedTaskState(c *Claim, isAlive bool) string {
	switch {
	case c.RevokedAt != nil:
		return StateRevoked
	case c.CompletedAt != nil:
		return StateCompleted
	case c.ReleasedAt != nil:
		return StateReleased
	case !isAlive:
		return StateExpired
	default:
		return StateClaimed
	}
}

func taskOutcome(state string, c *Claim) *string {
	if state == StateCompleted {
		s := StateCompleted
		return &s
	}
	return claimOutcome(state, c.PrevOwner, c.ReleasedBy)
}

func matchesTaskFilter(info *TaskInfo, state, owner string) bool {
	if owner != "" && info.Owner != owner {
		return false
	}
	if state == "" {
		return true
	}
	if state == "open" {
		return info.State != StateCompleted && info.State != StateRevoked
	}
	return info.State == state
}
