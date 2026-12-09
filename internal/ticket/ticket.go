// Package ticket implements ticket storage (.toolbelt/tickets) and the board
// that orders what is ready or blocked (Phase 3).
package ticket

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Status string

const (
	StatusPending  Status = "pending"
	StatusRunning  Status = "running"
	StatusDone     Status = "done"
	StatusFailed   Status = "failed"
	StatusCanceled Status = "canceled"
)

// AllStatuses lists valid statuses in display order.
var AllStatuses = []Status{StatusPending, StatusRunning, StatusDone, StatusFailed, StatusCanceled}

func (s Status) Valid() bool {
	for _, v := range AllStatuses {
		if v == s {
			return true
		}
	}
	return false
}

func ParseStatus(s string) (Status, error) {
	st := Status(strings.ToLower(strings.TrimSpace(s)))
	if !st.Valid() {
		return "", fmt.Errorf("invalid status %q (use pending, running, done, failed or canceled)", s)
	}
	return st, nil
}

var transitions = map[Status][]Status{
	StatusPending:  {StatusRunning, StatusCanceled},
	StatusRunning:  {StatusDone, StatusFailed, StatusPending, StatusCanceled},
	StatusFailed:   {StatusPending},
	StatusCanceled: {StatusPending},
	StatusDone:     {},
}

func CanTransition(from, to Status) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

const (
	PermRead     = "read"
	PermWrite    = "write"
	PermRunTests = "run_tests"
)

// Tier is a logical model tier requested by a ticket (cheap, standard, strong).
// Empty means unset (router uses default worker config).
type Tier string

const (
	TierCheap    Tier = "cheap"
	TierStandard Tier = "standard"
	TierStrong   Tier = "strong"
)

// AllTiers lists valid logical model tiers in ascending order.
var AllTiers = []Tier{TierCheap, TierStandard, TierStrong}

func (t Tier) Valid() bool {
	switch t {
	case TierCheap, TierStandard, TierStrong:
		return true
	}
	return false
}

// ParseTier parses a logical model tier; empty string is accepted as unset.
func ParseTier(s string) (Tier, error) {
	v := Tier(strings.ToLower(strings.TrimSpace(s)))
	if v == "" {
		return "", nil
	}
	if !v.Valid() {
		return "", fmt.Errorf("invalid tier %q (use cheap, standard or strong)", s)
	}
	return v, nil
}

// DefaultPermissions applies when a ticket declares no permissions.
func DefaultPermissions() []string { return []string{PermRead, PermWrite, PermRunTests} }

type Mandate struct {
	Scope       []string `yaml:"scope,omitempty" json:"scope"`
	Forbidden   []string `yaml:"forbidden,omitempty" json:"forbidden"`
	Permissions []string `yaml:"permissions,omitempty" json:"permissions"`
}

// Acceptance.Timeout is a duration string (e.g. "10m").
type Acceptance struct {
	Criteria []string `yaml:"criteria,omitempty" json:"criteria"`
	Timeout  string   `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// Subscription reserves a ticket for a worker (direct delivery).
type Subscription struct {
	Worker         string    `yaml:"worker" json:"worker"`
	DirectDelivery bool      `yaml:"direct_delivery" json:"direct_delivery"`
	ExpiresAt      time.Time `yaml:"expires_at" json:"expires_at"`
}

func (s *Subscription) Live(now time.Time) bool {
	return s != nil && s.Worker != "" && now.Before(s.ExpiresAt)
}

type Result struct {
	Branch     string     `yaml:"branch,omitempty" json:"branch,omitempty"`
	BaseCommit string     `yaml:"base_commit,omitempty" json:"base_commit,omitempty"`
	HeadCommit string     `yaml:"head_commit,omitempty" json:"head_commit,omitempty"`
	Workspace  string     `yaml:"workspace,omitempty" json:"workspace,omitempty"`
	ExitCode   int        `yaml:"exit_code" json:"exit_code"`
	Error      string     `yaml:"error,omitempty" json:"error,omitempty"`
	StartedAt  *time.Time `yaml:"started_at,omitempty" json:"started_at,omitempty"`
	FinishedAt *time.Time `yaml:"finished_at,omitempty" json:"finished_at,omitempty"`
	Log        string     `yaml:"log,omitempty" json:"log,omitempty"`
	// Bus attempts (docs/bus-router.md): who completed it, at which epoch,
	// from the claim row, never from the payload.
	BusAgent string `yaml:"bus_agent,omitempty" json:"bus_agent,omitempty"`
	BusEpoch int64  `yaml:"bus_epoch,omitempty" json:"bus_epoch,omitempty"`
}

// FormatVersion is the version of the ticket YAML written by this tb. A file
// without `version` is version 1. A newer version is refused, never rewritten.
const FormatVersion = 1

type Ticket struct {
	Version      int           `yaml:"version,omitempty" json:"-"`
	ID           string        `yaml:"id" json:"id"`
	Title        string        `yaml:"title" json:"title"`
	Description  string        `yaml:"description,omitempty" json:"description,omitempty"`
	Status       Status        `yaml:"status" json:"status"`
	Priority     int           `yaml:"priority" json:"priority"`
	Tier         Tier          `yaml:"tier,omitempty" json:"tier,omitempty"`
	CreatedAt    time.Time     `yaml:"created_at" json:"created_at"`
	UpdatedAt    time.Time     `yaml:"updated_at" json:"updated_at"`
	Mandate      Mandate       `yaml:"mandate" json:"mandate"`
	Acceptance   Acceptance    `yaml:"acceptance" json:"acceptance"`
	Dependencies []string      `yaml:"dependencies,omitempty" json:"dependencies"`
	Subscription *Subscription `yaml:"subscription,omitempty" json:"subscription,omitempty"`
	Attempts     int           `yaml:"attempts" json:"attempts"`
	Worker       string        `yaml:"worker,omitempty" json:"worker,omitempty"`
	Result       *Result       `yaml:"result,omitempty" json:"result,omitempty"`
	MergedAt     *time.Time    `yaml:"merged_at,omitempty" json:"merged_at,omitempty"`
	Source       string        `yaml:"source,omitempty" json:"source,omitempty"`
	// BusThread is the bus thread of the current or last unconfirmed bus
	// attempt; cleared once the router saw it completed or revoked.
	BusThread string `yaml:"bus_thread,omitempty" json:"bus_thread,omitempty"`
}

// TimeoutDuration returns 0 when no timeout is set.
func (t *Ticket) TimeoutDuration() time.Duration {
	if t.Acceptance.Timeout == "" {
		return 0
	}
	d, err := time.ParseDuration(t.Acceptance.Timeout)
	if err != nil {
		return 0
	}
	return d
}

var idRe = regexp.MustCompile(`^TKT-(\d{3,})$`)

// NormalizeID accepts "TKT-001", "tkt-1" or "1" and returns the canonical ID.
func NormalizeID(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return FormatID(n), nil
	}
	if strings.HasPrefix(s, "TKT-") {
		if n, err := strconv.Atoi(strings.TrimPrefix(s, "TKT-")); err == nil && n > 0 && idRe.MatchString(FormatID(n)) {
			return FormatID(n), nil
		}
	}
	return "", fmt.Errorf("invalid ticket ID %q (expected TKT-NNN)", s)
}

// FormatID formats n as TKT-NNN (3+ digits).
func FormatID(n int) string { return fmt.Sprintf("TKT-%03d", n) }

func idNumber(id string) int {
	m := idRe.FindStringSubmatch(id)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// Validate checks fields only; dependencies are not consulted.
func (t *Ticket) Validate() error {
	if strings.TrimSpace(t.Title) == "" {
		return fmt.Errorf("ticket title is required")
	}
	if t.Status != "" && !t.Status.Valid() {
		return fmt.Errorf("invalid status %q", t.Status)
	}
	if t.Tier != "" && !t.Tier.Valid() {
		return fmt.Errorf("invalid tier %q (use cheap, standard or strong)", t.Tier)
	}
	for _, p := range t.Mandate.Permissions {
		switch p {
		case PermRead, PermWrite, PermRunTests:
		default:
			return fmt.Errorf("invalid permission %q (use read, write or run_tests)", p)
		}
	}
	if t.Acceptance.Timeout != "" {
		d, err := time.ParseDuration(t.Acceptance.Timeout)
		if err != nil || d <= 0 {
			return fmt.Errorf("invalid timeout %q (e.g. 10m)", t.Acceptance.Timeout)
		}
	}
	return nil
}
