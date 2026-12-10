package merge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

const (
	// DefaultReceiptListLimit bounds `tb merge receipts list` when --limit is unset.
	DefaultReceiptListLimit = 20
	maxReceiptFileBytes     = 16 << 20
)

var (
	// ErrInvalidReceiptID marks a malformed receipt ID (maps to usage exit 2).
	ErrInvalidReceiptID = errors.New("invalid_receipt_id")
	reReceiptFilename   = regexp.MustCompile(`^([0-9a-f]{16})\.json$`)
)

// ReceiptSummary is one row of `tb merge receipts list`.
type ReceiptSummary struct {
	ID             string   `json:"id"`
	Path           string   `json:"path"`
	CreatedAt      string   `json:"created_at,omitempty"`
	Strategy       string   `json:"strategy,omitempty"`
	Target         string   `json:"target,omitempty"`
	StartSHA       string   `json:"start_sha,omitempty"`
	Tickets        []string `json:"tickets"`
	Resolutions    int      `json:"resolutions"`
	Unresolved     int      `json:"unresolved"`
	ResultTree     string   `json:"result_tree,omitempty"`
	VerifyVerdict  string   `json:"verify_verdict,omitempty"`
	VerifyPassed   *bool    `json:"verify_passed,omitempty"`
	Applicable     bool     `json:"applicable"`
	Valid          bool     `json:"valid"`
	IntegrityError string   `json:"integrity_error,omitempty"`
}

// ReceiptList is the payload of `tb merge receipts list`.
type ReceiptList struct {
	Repo     string           `json:"repo"`
	Dir      string           `json:"dir"`
	Total    int              `json:"total"`
	Receipts []ReceiptSummary `json:"receipts"`
}

// ReceiptDetail is the payload of `tb merge receipts show <id>`.
type ReceiptDetail struct {
	ID         string   `json:"id"`
	Path       string   `json:"path"`
	Applicable bool     `json:"applicable"`
	Redacted   bool     `json:"redacted,omitempty"`
	Receipt    *Receipt `json:"receipt"`
}

// ListReceipts inspects merge receipts stored for repoDir in read-only mode
// without mutating or sweeping the state directory. limit <= 0 returns all.
func ListReceipts(repoDir string, limit int) (*ReceiptList, error) {
	_, top, err := newRunner(&Options{Repo: repoDir})
	if err != nil {
		return nil, err
	}
	dir, err := receiptDir(top)
	if err != nil {
		return nil, err
	}
	out := &ReceiptList{
		Repo:     redactString(top),
		Dir:      redactString(dir),
		Receipts: []ReceiptSummary{},
	}
	resolvedDir, exists, err := inspectStateDirReadOnly(dir)
	if err != nil {
		return nil, err
	}
	if !exists {
		return out, nil
	}
	ents, err := os.ReadDir(resolvedDir)
	if err != nil {
		return nil, err
	}
	var all []ReceiptSummary
	for _, e := range ents {
		m := reReceiptFilename.FindStringSubmatch(e.Name())
		if len(m) != 2 {
			continue
		}
		all = append(all, summarizeReceiptEntry(resolvedDir, m[1], e.Name()))
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].CreatedAt != all[j].CreatedAt {
			return all[i].CreatedAt > all[j].CreatedAt
		}
		return all[i].ID < all[j].ID
	})
	out.Total = len(all)
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	out.Receipts = all
	return out, nil
}

// ShowReceipt reads and validates a single merge receipt in read-only mode,
// checking path containment, symlink safety, sha256 integrity and applying
// secret redaction to all surfaced fields.
func ShowReceipt(repoDir, id string) (*ReceiptDetail, error) {
	if !reReceiptID.MatchString(id) {
		return nil, fmt.Errorf("%w: %q (want 16 lowercase hex characters)", ErrInvalidReceiptID, id)
	}
	_, top, err := newRunner(&Options{Repo: repoDir})
	if err != nil {
		return nil, err
	}
	resolvedPath, rc, err := openVerifiedReceipt(top, id)
	if err != nil {
		return nil, err
	}
	redacted := redactReceipt(rc)
	cleanPath, pathRedacted := secrets.Redact(resolvedPath)
	return &ReceiptDetail{
		ID:         id,
		Path:       cleanPath,
		Applicable: isReceiptApplicable(rc),
		Redacted:   redacted || pathRedacted,
		Receipt:    rc,
	}, nil
}

// openVerifiedReceipt resolves the repo's state directory read-only, validates
// path containment and symlink safety, reads id.json and checks its sha256.
func openVerifiedReceipt(top, id string) (string, *Receipt, error) {
	dir, err := receiptDir(top)
	if err != nil {
		return "", nil, err
	}
	resolvedDir, exists, err := inspectStateDirReadOnly(dir)
	if err != nil {
		return "", nil, err
	}
	if !exists {
		return "", nil, reasonErr("receipt_not_found", "receipt %s not found for this repository", id)
	}
	resolvedPath, data, err := readSafeReceiptFile(resolvedDir, id)
	if err != nil {
		return "", nil, err
	}
	rc, err := parseVerifiedReceipt(id, data)
	if err != nil {
		return "", nil, err
	}
	return resolvedPath, rc, nil
}

func inspectStateDirReadOnly(dir string) (resolvedDir string, exists bool, err error) {
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", false, reasonErr("invalid_path", "merge state directory %s is a symlink", redactString(dir))
	}
	if !fi.IsDir() {
		return "", false, reasonErr("invalid_path", "merge state directory %s is not a directory", redactString(dir))
	}
	if err := checkStateDirOwner(dir, fi); err != nil {
		return "", false, err
	}
	resolvedDir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false, err
	}
	return resolvedDir, true, nil
}

func readSafeReceiptFile(resolvedDir, id string) (resolvedPath string, data []byte, err error) {
	p := filepath.Join(resolvedDir, id+".json")
	fi, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, reasonErr("receipt_not_found", "receipt %s not found for this repository", id)
	}
	if err != nil {
		return "", nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", nil, reasonErr("invalid_path", "refusing symlink receipt %s", id)
	}
	if !fi.Mode().IsRegular() {
		return "", nil, reasonErr("invalid_path", "refusing non-regular receipt %s", id)
	}
	if fi.Size() > maxReceiptFileBytes {
		return "", nil, reasonErr("receipt_tampered", "receipt %s exceeds maximum size (%d bytes)", id, maxReceiptFileBytes)
	}
	resolvedPath, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", nil, err
	}
	if !isInsideDir(resolvedDir, resolvedPath) {
		return "", nil, reasonErr("invalid_path", "receipt %s escapes state directory", id)
	}
	data, err = os.ReadFile(resolvedPath) //nolint:gosec // id is 16-hex validated and resolvedPath verified inside resolvedDir
	if err != nil {
		return "", nil, err
	}
	return resolvedPath, data, nil
}

func parseVerifiedReceipt(id string, data []byte) (*Receipt, error) {
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:])[:16] != id {
		return nil, reasonErr("receipt_tampered", "receipt %s no longer matches its ID", id)
	}
	var rc Receipt
	if err := json.Unmarshal(data, &rc); err != nil || rc.V != receiptVersion {
		return nil, reasonErr("receipt_tampered", "receipt %s is not a version %d receipt", id, receiptVersion)
	}
	return &rc, nil
}

func summarizeReceiptEntry(resolvedDir, id, name string) ReceiptSummary {
	s := ReceiptSummary{
		ID:      id,
		Path:    redactString(filepath.Join(resolvedDir, name)),
		Tickets: []string{},
	}
	resolvedPath, data, err := readSafeReceiptFile(resolvedDir, id)
	if err != nil {
		s.IntegrityError = redactString(err.Error())
		return s
	}
	s.Path = redactString(resolvedPath)
	rc, err := parseVerifiedReceipt(id, data)
	if err != nil {
		s.IntegrityError = redactString(err.Error())
		return s
	}
	redactReceipt(rc)
	s.Valid = true
	s.CreatedAt = rc.CreatedAt
	s.Strategy = rc.Strategy
	s.Target = rc.Target
	s.StartSHA = rc.StartSHA
	s.Resolutions = len(rc.Resolutions)
	s.Unresolved = len(rc.Unresolved)
	s.ResultTree = rc.ResultTree
	s.Applicable = isReceiptApplicable(rc)
	for _, tk := range rc.Tickets {
		s.Tickets = append(s.Tickets, tk.ID)
	}
	if rc.Verify != nil {
		s.VerifyVerdict = rc.Verify.Verdict
		passed := rc.Verify.Passed
		s.VerifyPassed = &passed
	}
	return s
}

func isReceiptApplicable(rc *Receipt) bool {
	if rc == nil || rc.Strategy != string(StrategyPrompt) {
		return false
	}
	if len(rc.Unresolved) > 0 || rc.ResultTree == "" {
		return false
	}
	if rc.Verify != nil && !rc.Verify.Passed {
		return false
	}
	return true
}

func isInsideDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func redactString(s string) string {
	out, _ := secrets.Redact(s)
	return out
}

func redactField(s *string) bool {
	if *s == "" {
		return false
	}
	out, found := secrets.Redact(*s)
	*s = out
	return found
}

func redactFields(fields ...*string) bool {
	found := false
	for _, f := range fields {
		if redactField(f) {
			found = true
		}
	}
	return found
}

func redactReceipt(rc *Receipt) bool {
	if rc == nil {
		return false
	}
	found := redactFields(
		&rc.CreatedAt, &rc.Target, &rc.StartSHA, &rc.Strategy, &rc.ResultTree,
		&rc.Agent.Vendor, &rc.Agent.Output, &rc.Agent.ArgvSHA256, &rc.Agent.TB,
	)
	found = redactReceiptEntries(rc) || found
	return redactVerifyOutcome(rc.Verify) || found
}

func redactReceiptEntries(rc *Receipt) bool {
	found := false
	for i := range rc.Tickets {
		found = redactFields(&rc.Tickets[i].ID, &rc.Tickets[i].Base, &rc.Tickets[i].Head) || found
	}
	for i := range rc.Runs {
		found = redactFields(&rc.Runs[i].File, &rc.Runs[i].Reason, &rc.Runs[i].PromptSHA256, &rc.Runs[i].PayloadSHA256) || found
	}
	for i := range rc.Resolutions {
		r := &rc.Resolutions[i]
		found = redactFields(&r.File, &r.Ticket, &r.Commit, &r.Rule, &r.Text) || found
	}
	for i := range rc.Unresolved {
		u := &rc.Unresolved[i]
		found = redactFields(&u.File, &u.Ticket, &u.Commit, &u.Reason) || found
		for j := range u.Hunks {
			found = redactFields(&u.Hunks[j].Reason, &u.Hunks[j].Rule) || found
		}
	}
	return found
}

func redactVerifyOutcome(v *VerifyOutcome) bool {
	if v == nil {
		return false
	}
	found := redactFields(&v.Verdict, &v.ConfigSource, &v.Reason)
	for i := range v.Warnings {
		found = redactField(&v.Warnings[i]) || found
	}
	for i := range v.Checks {
		found = redactFields(&v.Checks[i].Name, &v.Checks[i].Reason) || found
	}
	return found
}
