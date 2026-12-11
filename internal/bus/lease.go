package bus

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Lease, heartbeat and watchdog (docs/bus-lease.md, B2).

const (
	DefaultLease = 2 * time.Minute
	MinLease     = 30 * time.Second
	MaxLease     = time.Hour

	// WatchdogSender is the broker-only sender of lease_expired: agent
	// names cannot hold ":", so no session can send as system:*.
	WatchdogSender = "system:watchdog"
)

// ErrLeaseLost: the caller no longer holds the thread at the epoch it
// presented (taken over, released, or another epoch).
var ErrLeaseLost = errors.New("lease_lost")

// migrateV1 adds the lease columns; existing agents start alive at the
// migration time, so an upgrade does not expire everyone at once.
func migrateV1(tx *sql.Tx, now int64) error {
	for _, q := range []string{
		`ALTER TABLE channels ADD COLUMN lease_ns INTEGER NOT NULL DEFAULT 120000000000`,
		`ALTER TABLE agents ADD COLUMN last_seen INTEGER`,
		`ALTER TABLE claims ADD COLUMN epoch INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE claims ADD COLUMN released_at INTEGER`,
		`ALTER TABLE claims ADD COLUMN prev_owner TEXT`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migrating bus schema v1 -> v2: %w", err)
		}
	}
	_, err := tx.Exec(`UPDATE agents SET last_seen = ?`, now)
	return err
}

// touch renews the caller's lease and keeps its recorded tb_version current.
func (s *Store) touch(tx *sql.Tx, m Member, now int64) error {
	if _, err := tx.Exec(`UPDATE agents SET last_seen = ? WHERE channel = ? AND name = ?`, now, m.Channel, m.Name); err != nil {
		return err
	}
	return stampCardTBVersion(tx, m.Channel, m.Name, s.currentTBVersion())
}

// leaseOf returns an agent's last_seen, clamped to now (a clock stepped
// backwards cannot extend a lease), and whether it is alive.
func leaseOf(q queryRower, channel, agentID string, lease time.Duration, now int64) (lastSeen int64, alive bool, err error) {
	var ls sql.NullInt64
	err = q.QueryRow(`SELECT last_seen FROM agents WHERE channel = ? AND ? = 'agent:' || name`, channel, agentID).Scan(&ls)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	v := min(ls.Int64, now)
	return v, ls.Valid && now < v+int64(lease), nil
}

// ClaimThread takes a thread (docs/bus-lease.md R2): a free thread with
// epoch 1; one's own held thread idempotently; a released thread, or one
// whose owner is not alive, by takeover with epoch+1 (publishing
// lease_expired when it was not released yet). An alive owner keeps it.
func (s *Store) ClaimThread(m Member, thread string) (Claim, error) {
	return s.claimThreadWithOptions(m, thread, "", ClaimOptions{})
}

func (s *Store) claimThreadWithOptions(m Member, thread, marker string, opt ClaimOptions) (Claim, error) {
	if thread == "" {
		return Claim{}, errors.New("thread is required")
	}
	if err := validRef("thread", thread); err != nil {
		return Claim{}, err
	}
	optPaths, err := NormalizePaths(opt.Paths)
	if err != nil {
		return Claim{}, err
	}
	var c Claim
	err = s.tx(func(tx *sql.Tx) error {
		now := s.nowNS()
		ch, err := activeChannel(tx, m.Channel, now)
		if err != nil {
			return err
		}
		if err := s.touch(tx, m, now); err != nil {
			return err
		}
		taskPaths, err := taskPathsOf(tx, m.Channel, thread)
		if err != nil {
			return err
		}
		cur, err := scanClaim(tx.QueryRow(selectClaim, m.Channel, thread))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			c, err = claimNew(tx, m, thread, marker, mergePaths(taskPaths, optPaths), opt.Force, ch.Lease, now)
			return err
		case err != nil:
			return err
		}
		c, err = claimExisting(tx, &cur, m, ch.Lease, now, marker, taskPaths, optPaths, opt.Force)
		return err
	})
	return c, err
}

func claimNew(tx *sql.Tx, m Member, thread, marker string, paths []string, force bool, lease time.Duration, now int64) (Claim, error) {
	if err := requireDepsSatisfied(tx, m.Channel, thread); err != nil {
		return Claim{}, err
	}
	if err := requireNoPathConflicts(tx, m, thread, paths, force, lease, now); err != nil {
		return Claim{}, err
	}
	if _, err := tx.Exec(`INSERT INTO claims(channel, thread, owner, claimed_at, epoch, confinement, paths) VALUES (?, ?, ?, ?, 1, ?, ?)`,
		m.Channel, thread, m.ID(), now, nullStr(marker), encodeStringList(paths)); err != nil {
		return Claim{}, err
	}
	return Claim{Channel: m.Channel, Thread: thread, Owner: m.ID(), ClaimedAt: fromNS(now), Epoch: 1, Confinement: marker, Paths: paths}, nil
}

func requireDepsSatisfied(tx *sql.Tx, channel, thread string) error {
	blocking, err := unsatisfiedDeps(tx, channel, thread)
	if err != nil {
		return err
	}
	if len(blocking) > 0 {
		return fmt.Errorf("%w: thread %q is blocked by incomplete dependencies: %s", ErrDepsBlocked, thread, strings.Join(blocking, ", "))
	}
	return nil
}

// claimExisting decides a claim on a thread that already has a row.
func claimExisting(tx *sql.Tx, cur *Claim, m Member, lease time.Duration, now int64, marker string, taskPaths, optPaths []string, force bool) (Claim, error) {
	thread := cur.Thread
	switch {
	case cur.RevokedAt != nil:
		return Claim{}, fmt.Errorf("thread %q revoked by %s (%s)", thread, cur.RevokedBy, cur.RevokeReason)
	case cur.CompletedAt != nil:
		return Claim{}, fmt.Errorf("thread %q already completed by %s", thread, cur.Owner)
	case cur.ReleasedAt != nil:
		return checkedTakeover(tx, cur, m, lease, now, marker, mergePaths(taskPaths, mergePaths(cur.Paths, optPaths)), force)
	case cur.Owner == m.ID():
		return reclaimOwned(tx, cur, m, lease, now, marker, taskPaths, optPaths, force)
	}
	lastSeen, alive, err := leaseOf(tx, m.Channel, cur.Owner, lease, now)
	if err != nil {
		return Claim{}, err
	}
	if alive {
		return Claim{}, fmt.Errorf("thread %q already claimed by %s (lease ends %s)", thread, cur.Owner,
			fromNS(lastSeen+int64(lease)).Format(time.RFC3339))
	}
	paths := mergePaths(taskPaths, mergePaths(cur.Paths, optPaths))
	if err := requireDepsSatisfied(tx, m.Channel, thread); err != nil {
		return Claim{}, err
	}
	if err := requireNoPathConflicts(tx, m, thread, paths, force, lease, now); err != nil {
		return Claim{}, err
	}
	if err := publishExpired(tx, cur, lastSeen, now); err != nil {
		return Claim{}, err
	}
	return takeover(tx, cur, m, now, marker, paths)
}

func reclaimOwned(tx *sql.Tx, cur *Claim, m Member, lease time.Duration, now int64, marker string, taskPaths, optPaths []string, force bool) (Claim, error) {
	// A thread the member already holds unconfined never gains the marker:
	// an unconfined process held that epoch.
	if marker != "" && cur.Confinement != marker {
		return Claim{}, fmt.Errorf("thread %q is already held unconfined by %s", cur.Thread, cur.Owner)
	}
	if len(optPaths) == 0 {
		return *cur, nil
	}
	merged := mergePaths(cur.Paths, mergePaths(taskPaths, optPaths))
	if err := requireNoPathConflicts(tx, m, cur.Thread, merged, force, lease, now); err != nil {
		return Claim{}, err
	}
	if _, err := tx.Exec(`UPDATE claims SET paths = ? WHERE channel = ? AND thread = ?`, encodeStringList(merged), cur.Channel, cur.Thread); err != nil {
		return Claim{}, err
	}
	out := *cur
	out.Paths = merged
	return out, nil
}

func checkedTakeover(tx *sql.Tx, cur *Claim, m Member, lease time.Duration, now int64, marker string, paths []string, force bool) (Claim, error) {
	if err := requireDepsSatisfied(tx, m.Channel, cur.Thread); err != nil {
		return Claim{}, err
	}
	if err := requireNoPathConflicts(tx, m, cur.Thread, paths, force, lease, now); err != nil {
		return Claim{}, err
	}
	return takeover(tx, cur, m, now, marker, paths)
}

// takeover gives cur to m with epoch+1; prev_owner records another owner.
// A takeover replaces the confinement marker: a claim by an unconfined
// member must never inherit the previous owner's.
func takeover(tx *sql.Tx, cur *Claim, m Member, now int64, marker string, paths []string) (Claim, error) {
	prev := sql.NullString{}
	if cur.Owner != m.ID() {
		prev = sql.NullString{String: cur.Owner, Valid: true}
	}
	epoch := cur.Epoch + 1
	if _, err := tx.Exec(`UPDATE claims SET owner = ?, claimed_at = ?, epoch = ?, released_at = NULL, released_by = NULL, release_reason = NULL, prev_owner = ?, confinement = ?, paths = ? WHERE channel = ? AND thread = ?`,
		m.ID(), now, epoch, prev, nullStr(marker), encodeStringList(paths), cur.Channel, cur.Thread); err != nil {
		return Claim{}, err
	}
	return Claim{Channel: cur.Channel, Thread: cur.Thread, Owner: m.ID(), ClaimedAt: fromNS(now), Epoch: epoch,
		PrevOwner: prev.String, Confinement: marker, Paths: paths}, nil
}

// expiredEvent is the lease_expired payload (R5).
type expiredEvent struct {
	State         string `json:"state"`
	Thread        string `json:"thread"`
	PreviousOwner string `json:"previous_owner"`
	Epoch         int64  `json:"epoch"`
	LastSeen      string `json:"last_seen,omitempty"`
}

// publishExpired releases cur and publishes lease_expired to topic:board
// from system:watchdog.
func publishExpired(tx *sql.Tx, cur *Claim, lastSeen, now int64) error {
	if _, err := tx.Exec(`UPDATE claims SET released_at = ?, released_by = ?, release_reason = ? WHERE channel = ? AND thread = ?`,
		now, WatchdogSender, "expired", cur.Channel, cur.Thread); err != nil {
		return err
	}
	ev := expiredEvent{State: "lease_expired", Thread: cur.Thread, PreviousOwner: cur.Owner, Epoch: cur.Epoch}
	if lastSeen > 0 {
		ev.LastSeen = fromNS(lastSeen).Format(time.RFC3339)
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = insertMessage(tx, cur.Channel, WatchdogSender, "topic:board", cur.Thread, "", TypeTaskStatus, "", "", "", 0, payload, now, nil, nil)
	return err
}

type CompleteResult struct {
	Claim   Claim   `json:"claim"`
	Message Message `json:"message"`
	// OpenChildren lists delegated sub-threads still open when the parent
	// completed. It is a warning only: completing is never refused for it.
	OpenChildren []string `json:"open_children,omitempty"`
	// Unblocked lists dependent threads whose dependencies are all satisfied now.
	Unblocked []string `json:"unblocked,omitempty"`
}

// Complete closes a thread with a result (R3): only the current owner, at
// the epoch it got from claim, on a claim that was not released; it also
// publishes task.result to topic:board.
func (s *Store) Complete(m Member, thread string, epoch int64, result json.RawMessage) (CompleteResult, error) {
	if thread == "" {
		return CompleteResult{}, errors.New("thread is required")
	}
	if epoch <= 0 {
		return CompleteResult{}, errors.New("epoch is required: pass the epoch claim returned")
	}
	payload, err := sanitizePayload(result)
	if err != nil {
		return CompleteResult{}, err
	}
	var res CompleteResult
	err = s.tx(func(tx *sql.Tx) error {
		now := s.nowNS()
		if _, err := activeChannel(tx, m.Channel, now); err != nil {
			return err
		}
		cur, err := scanClaim(tx.QueryRow(selectClaim, m.Channel, thread))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("thread %q was not claimed (use claim first)", thread)
		}
		if err != nil {
			return err
		}
		if err := checkCompletable(&cur, m, thread, epoch); err != nil {
			return err
		}
		if err := s.touch(tx, m, now); err != nil {
			return err
		}
		msg, err := insertMessage(tx, m.Channel, m.ID(), "topic:board", thread, "", TypeTaskResult, "",
			"", "", 0, payload, now, nil, nil)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE claims SET completed_at = ?, result_id = ? WHERE channel = ? AND thread = ?`,
			now, msg.ID, m.Channel, thread); err != nil {
			return err
		}
		t := fromNS(now)
		cur.CompletedAt = &t
		cur.ResultID = msg.ID
		open, err := openChildren(tx, m.Channel, thread, now)
		if err != nil {
			return err
		}
		unblocked, err := unblockedByComplete(tx, m.Channel, thread)
		if err != nil {
			return err
		}
		res = CompleteResult{Claim: cur, Message: msg, OpenChildren: open, Unblocked: unblocked}
		return nil
	})
	return res, err
}

// checkCompletable is Complete's fencing: only the live owner at the epoch it
// claimed may close the thread.
func checkCompletable(cur *Claim, m Member, thread string, epoch int64) error {
	switch {
	case cur.RevokedAt != nil:
		return fmt.Errorf("%w: thread %q was revoked by %s (%s)", ErrLeaseLost, thread, cur.RevokedBy, cur.RevokeReason)
	case cur.CompletedAt != nil:
		return fmt.Errorf("thread %q already completed", thread)
	case cur.Owner != m.ID():
		return fmt.Errorf("%w: thread %q is now owned by %s (epoch %d)", ErrLeaseLost, thread, cur.Owner, cur.Epoch)
	case cur.ReleasedAt != nil:
		return fmt.Errorf("%w: thread %q was released after the lease expired; claim it again", ErrLeaseLost, thread)
	case cur.Epoch != epoch:
		return fmt.Errorf("%w: thread %q is at epoch %d, not %d", ErrLeaseLost, thread, cur.Epoch, epoch)
	}
	return nil
}

// HeldThread is a thread the agent holds.
type HeldThread struct {
	Thread string `json:"thread"`
	Epoch  int64  `json:"epoch"`
}

// LostThread is a thread the agent lost: taken over (NewOwner set) or
// released by the watchdog.
type LostThread struct {
	Thread   string `json:"thread"`
	NewOwner string `json:"new_owner,omitempty"`
	Reason   string `json:"reason,omitempty"` // revoke reason, when revoked
}

// HeartbeatResult is R4's answer.
type HeartbeatResult struct {
	LeaseEndsAt       time.Time    `json:"lease_ends_at"`
	HeartbeatInterval string       `json:"heartbeat_interval"`
	Held              []HeldThread `json:"held"`
	Lost              []LostThread `json:"lost"`
}

// Heartbeat renews the caller's lease and reports what it holds and has
// lost (R4). It never revives a released claim.
func (s *Store) Heartbeat(m Member) (HeartbeatResult, error) {
	var res HeartbeatResult
	err := s.tx(func(tx *sql.Tx) error {
		now := s.nowNS()
		ch, err := activeChannel(tx, m.Channel, now)
		if err != nil {
			return err
		}
		if err := s.touch(tx, m, now); err != nil {
			return err
		}
		res = HeartbeatResult{LeaseEndsAt: fromNS(now + int64(ch.Lease)), HeartbeatInterval: (ch.Lease / 3).String(),
			Held: []HeldThread{}, Lost: []LostThread{}}
		// A row revoked or voluntarily released by its own owner is not a loss.
		rows, err := tx.Query(`SELECT thread, owner, epoch, released_at, prev_owner, revoke_reason, release_reason FROM claims
			WHERE channel = ? AND completed_at IS NULL AND (owner = ? OR prev_owner = ?)
			AND (revoked_by IS NULL OR revoked_by != owner)
			AND (released_by IS NULL OR released_by != owner) ORDER BY thread`,
			m.Channel, m.ID(), m.ID())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var thread, owner string
			var epoch int64
			var released sql.NullInt64
			var prev, revokeReason, releaseReason sql.NullString
			if err := rows.Scan(&thread, &owner, &epoch, &released, &prev, &revokeReason, &releaseReason); err != nil {
				return err
			}
			switch {
			case owner != m.ID():
				res.Lost = append(res.Lost, LostThread{Thread: thread, NewOwner: owner})
			case released.Valid:
				reason := revokeReason.String
				if reason == "" && releaseReason.String != "expired" {
					reason = releaseReason.String
				}
				res.Lost = append(res.Lost, LostThread{Thread: thread, Reason: reason})
			default:
				res.Held = append(res.Held, HeldThread{Thread: thread, Epoch: epoch})
			}
		}
		return rows.Err()
	})
	return res, err
}

// Expired is a claim the watchdog released (or would release).
type Expired struct {
	Thread        string    `json:"thread"`
	PreviousOwner string    `json:"previous_owner"`
	Epoch         int64     `json:"epoch"`
	LastSeen      time.Time `json:"last_seen"`
}

// Watchdog releases every open claim whose owner is not alive and
// publishes one lease_expired per claim (R5). Human or router only (CLI).
func (s *Store) Watchdog(channel string, dryRun bool) ([]Expired, error) {
	out := []Expired{}
	err := s.tx(func(tx *sql.Tx) error {
		now := s.nowNS()
		ch, err := activeChannel(tx, channel, now)
		if err != nil {
			return err // an expired channel refuses writes, the watchdog's too (R9)
		}
		claims, err := openClaims(tx, channel)
		if err != nil {
			return err
		}
		for i := range claims {
			c := &claims[i]
			if c.ReleasedAt != nil {
				continue
			}
			lastSeen, alive, err := leaseOf(tx, channel, c.Owner, ch.Lease, now)
			if err != nil {
				return err
			}
			if alive {
				continue
			}
			out = append(out, Expired{Thread: c.Thread, PreviousOwner: c.Owner, Epoch: c.Epoch, LastSeen: fromNS(lastSeen)})
			if !dryRun {
				if err := publishExpired(tx, c, lastSeen, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return out, err
}

func openClaims(tx queryer, channel string) ([]Claim, error) {
	rows, err := tx.Query(`SELECT `+claimColumns+` FROM claims WHERE channel = ? AND completed_at IS NULL ORDER BY thread`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Claim
	for rows.Next() {
		c, err := scanClaim(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// AgentLease is an agent in status: no Agent Card (its session field is a
// vendor resume handle), no token.
type AgentLease struct {
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	Alive     bool      `json:"alive"`
	LastSeen  time.Time `json:"last_seen"`
	TBVersion string    `json:"tb_version,omitempty"`
}

// ClaimLease is an open claim in status.
type ClaimLease struct {
	Thread string `json:"thread"`
	Owner  string `json:"owner"`
	Epoch  int64  `json:"epoch"`
	State  string `json:"state"` // held, expired, released or revoked
	// Outcome is how the claim ended: null while held or merely expired (an
	// expired claim reverts to held on the owner's next heartbeat), "expired"
	// once the watchdog released it, "released" when released manually,
	// "revoked" when a supervisor closed it, "taken_over" when another agent
	// took it over. Completed claims leave the open list, so "completed" never
	// appears here.
	Outcome *string  `json:"outcome"`
	Paths   []string `json:"paths,omitempty"`
}

func claimOutcome(state, prevOwner, releasedBy string) *string {
	var o string
	switch {
	case state == "revoked":
		o = "revoked"
	case state == "released":
		if releasedBy != "" && releasedBy != WatchdogSender {
			o = "released"
		} else {
			o = "expired"
		}
	case state == "expired":
		return nil
	case prevOwner != "":
		o = "taken_over"
	default:
		return nil
	}
	return &o
}

// LeaseStatus is R8's status.
type LeaseStatus struct {
	Channel      string        `json:"channel"`
	Lease        string        `json:"lease"`
	ClosedAt     *time.Time    `json:"closed_at,omitempty"`
	Agents       []AgentLease  `json:"agents"`
	Claims       []ClaimLease  `json:"claims"`
	VersionDrift *VersionDrift `json:"version_drift,omitempty"`
}

// Status lists agents' liveness and open claims (R8), reading only. Both
// reads share one transaction so a heartbeat cannot land between them.
func (s *Store) Status(channel string) (LeaseStatus, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return LeaseStatus{}, err
	}
	defer tx.Rollback() //nolint:errcheck // read-only
	now := s.nowNS()
	ch, err := activeChannel(tx, channel, now)
	if err != nil && !errors.Is(err, ErrChannelExpired) && !errors.Is(err, ErrChannelClosed) {
		return LeaseStatus{}, err
	}
	st := LeaseStatus{Channel: channel, Lease: ch.Lease.String(), ClosedAt: ch.ClosedAt, Agents: []AgentLease{}, Claims: []ClaimLease{}}
	alive, err := agentLeases(tx, &st, ch.Lease, now)
	if err != nil {
		return LeaseStatus{}, err
	}
	st.VersionDrift = detectVersionDrift(st.Agents, s.currentTBVersion())
	claims, err := openClaims(tx, channel)
	if err != nil {
		return LeaseStatus{}, err
	}
	for i := range claims {
		c := &claims[i]
		state := "held"
		switch {
		case c.RevokedAt != nil:
			state = "revoked"
		case c.ReleasedAt != nil:
			state = "released"
		case !alive[c.Owner]:
			state = "expired"
		}
		st.Claims = append(st.Claims, ClaimLease{
			Thread: c.Thread, Owner: c.Owner, Epoch: c.Epoch, State: state,
			Outcome: claimOutcome(state, c.PrevOwner, c.ReleasedBy), Paths: c.Paths,
		})
	}
	return st, nil
}

// agentLeases fills st.Agents and returns liveness by agent ID.
func agentLeases(tx *sql.Tx, st *LeaseStatus, lease time.Duration, now int64) (map[string]bool, error) {
	rows, err := tx.Query(`SELECT name, role, last_seen, card FROM agents WHERE channel = ? ORDER BY name`, st.Channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	alive := map[string]bool{}
	for rows.Next() {
		var a AgentLease
		var ls sql.NullInt64
		var card string
		if err := rows.Scan(&a.Name, &a.Role, &ls, &card); err != nil {
			return nil, err
		}
		v := min(ls.Int64, now)
		a.LastSeen, a.Alive = fromNS(v), ls.Valid && now < v+int64(lease)
		a.TBVersion = extractCardTBVersion(card)
		alive[AgentID(a.Name)] = a.Alive
		st.Agents = append(st.Agents, a)
	}
	return alive, rows.Err()
}
