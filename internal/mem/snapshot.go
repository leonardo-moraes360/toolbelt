package mem

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/mdparse"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

// DefaultSnapshotMaxFiles bounds the total changed paths recorded in a snapshot.
const DefaultSnapshotMaxFiles = 100

const (
	snapshotGitTimeout   = 10 * time.Second
	snapshotMaxVaultFile = 1 << 20
)

// SnapshotOptions configures mechanical pre-compaction state extraction.
type SnapshotOptions struct {
	RepoRoot  string
	ExpectSHA string
	MaxFiles  int
	Now       func() time.Time
}

// SnapshotInvariant is a compact, secret-redacted active invariant entry.
type SnapshotInvariant struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	Rule      string `json:"rule"`
	Ref       string `json:"ref,omitempty"`
	Immutable bool   `json:"immutable"`
}

// SnapshotGit captures deterministic git working-tree context.
type SnapshotGit struct {
	Available  bool     `json:"available"`
	Branch     string   `json:"branch,omitempty"`
	HeadSHA    string   `json:"head_sha,omitempty"`
	Staged     []string `json:"staged"`
	Unstaged   []string `json:"unstaged"`
	Untracked  []string `json:"untracked"`
	TotalFiles int      `json:"total_files"`
	Truncated  bool     `json:"truncated,omitempty"`
}

// SnapshotTicket captures a compact view of an active/open ticket.
type SnapshotTicket struct {
	ID     string   `json:"id"`
	Title  string   `json:"title,omitempty"`
	Status string   `json:"status"`
	Tier   string   `json:"tier,omitempty"`
	Scope  []string `json:"scope"`
}

// SnapshotDecision captures an active Vault decision note matching changed files.
type SnapshotDecision struct {
	Path        string   `json:"path"`
	File        string   `json:"file"`
	Title       string   `json:"title"`
	Status      string   `json:"status,omitempty"`
	MatchedRefs []string `json:"matched_refs"`
	Tags        []string `json:"tags,omitempty"`
}

// Snapshot is the deterministic pre-compaction state extracted from disk/git (ADR-010 §2).
type Snapshot struct {
	GeneratedAt      time.Time           `json:"generated_at"`
	InvariantsPath   string              `json:"invariants_path"`
	InvariantsSHA256 string              `json:"invariants_sha256"`
	InvariantsCount  int                 `json:"invariants_count"`
	Invariants       []SnapshotInvariant `json:"invariants"`
	Git              SnapshotGit         `json:"git"`
	Tickets          []SnapshotTicket    `json:"tickets"`
	VaultDecisions   []SnapshotDecision  `json:"vault_decisions"`
}

// Snapshot extracts a compact, deterministic, secret-redacted pre-compaction
// state snapshot directly from disk and git. It fails closed if the invariants
// file is missing, unreadable, malformed, unevaluable, or fails ExpectSHA.
func (s *Store) Snapshot(ctx context.Context, opts SnapshotOptions) (*Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rep, err := s.Check(opts.ExpectSHA, nil, false)
	if err != nil {
		return nil, err
	}
	active, err := s.List("", false)
	if err != nil {
		return nil, err
	}

	maxFiles := opts.MaxFiles
	if maxFiles <= 0 {
		maxFiles = DefaultSnapshotMaxFiles
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	repoRoot := opts.RepoRoot
	if repoRoot == "" {
		repoRoot = filepath.Dir(filepath.Dir(s.path))
	}

	invs := make([]SnapshotInvariant, 0, len(active))
	for i := range active {
		inv := &active[i]
		invs = append(invs, SnapshotInvariant{
			ID:        redactSecrets(inv.ID),
			Category:  redactSecrets(inv.Category),
			Rule:      redactSecrets(inv.Rule),
			Ref:       redactSecrets(inv.Ref),
			Immutable: inv.Immutable,
		})
	}

	gitState, changedAll := collectGitSnapshot(ctx, repoRoot, maxFiles)
	tickets := collectActiveTickets(repoRoot)
	decisions := collectVaultDecisions(repoRoot, changedAll)

	return &Snapshot{
		GeneratedAt:      nowFn().UTC(),
		InvariantsPath:   redactSecrets(rep.Path),
		InvariantsSHA256: rep.SHA256,
		InvariantsCount:  len(invs),
		Invariants:       invs,
		Git:              gitState,
		Tickets:          tickets,
		VaultDecisions:   decisions,
	}, nil
}

// FormatSnapshotMarkdown renders a Snapshot as a compact Markdown block ready
// to pin outside LLM compaction.
func FormatSnapshotMarkdown(snap *Snapshot) string {
	if snap == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Toolbelt Pre-Compaction State Snapshot\n\n")
	fmt.Fprintf(&b, "- invariants_sha256: `%s`\n", snap.InvariantsSHA256)
	fmt.Fprintf(&b, "- invariants_count: %d\n", snap.InvariantsCount)
	if snap.Git.Available {
		fmt.Fprintf(&b, "- git: branch=`%s` head=`%s` (staged=%d, unstaged=%d, untracked=%d)\n",
			snap.Git.Branch, snap.Git.HeadSHA, len(snap.Git.Staged), len(snap.Git.Unstaged), len(snap.Git.Untracked))
	} else {
		b.WriteString("- git: unavailable\n")
	}

	writeSnapshotInvariantsMD(&b, snap.Invariants)
	writeSnapshotGitMD(&b, &snap.Git)
	writeSnapshotTicketsMD(&b, snap.Tickets)
	writeSnapshotDecisionsMD(&b, snap.VaultDecisions)

	return redactSecrets(b.String())
}

func writeSnapshotInvariantsMD(b *strings.Builder, invs []SnapshotInvariant) {
	b.WriteString("\n## Pinned Invariants (Do Not Compact)\n")
	if len(invs) == 0 {
		b.WriteString("- (none)\n")
		return
	}
	for i := range invs {
		inv := &invs[i]
		meta := inv.Category
		if inv.Immutable {
			meta += ", immutable"
		}
		fmt.Fprintf(b, "- [%s] (%s) %s", inv.ID, meta, inv.Rule)
		if inv.Ref != "" {
			fmt.Fprintf(b, " (ref: %s)", inv.Ref)
		}
		b.WriteByte('\n')
	}
}

func writeSnapshotGitMD(b *strings.Builder, g *SnapshotGit) {
	if !g.Available {
		return
	}
	b.WriteString("\n## Working Tree\n")
	if len(g.Staged) == 0 && len(g.Unstaged) == 0 && len(g.Untracked) == 0 {
		b.WriteString("- clean\n")
		return
	}
	writeFileGroupMD(b, "Staged", g.Staged)
	writeFileGroupMD(b, "Unstaged", g.Unstaged)
	writeFileGroupMD(b, "Untracked", g.Untracked)
	if g.Truncated {
		fmt.Fprintf(b, "- (truncated; %d total changed files)\n", g.TotalFiles)
	}
}

func writeFileGroupMD(b *strings.Builder, label string, files []string) {
	if len(files) == 0 {
		return
	}
	fmt.Fprintf(b, "- %s (%d): %s\n", label, len(files), strings.Join(files, ", "))
}

func writeSnapshotTicketsMD(b *strings.Builder, tickets []SnapshotTicket) {
	if len(tickets) == 0 {
		return
	}
	b.WriteString("\n## Active Tickets\n")
	for i := range tickets {
		tk := &tickets[i]
		meta := tk.Status
		if tk.Tier != "" {
			meta += ", tier=" + tk.Tier
		}
		fmt.Fprintf(b, "- %s [%s]", tk.ID, meta)
		if tk.Title != "" {
			fmt.Fprintf(b, " %s", tk.Title)
		}
		if len(tk.Scope) > 0 {
			fmt.Fprintf(b, " — scope: %s", strings.Join(tk.Scope, ", "))
		}
		b.WriteByte('\n')
	}
}

func writeSnapshotDecisionsMD(b *strings.Builder, decisions []SnapshotDecision) {
	if len(decisions) == 0 {
		return
	}
	b.WriteString("\n## Relevant Vault Decisions\n")
	for i := range decisions {
		d := &decisions[i]
		fmt.Fprintf(b, "- %s", d.Path)
		if d.Status != "" {
			fmt.Fprintf(b, " (%s)", d.Status)
		}
		fmt.Fprintf(b, ": %s [refs: %s]\n", d.Title, strings.Join(d.MatchedRefs, ", "))
	}
}

func redactSecrets(s string) string {
	if s == "" {
		return ""
	}
	out, _ := secrets.Redact(s)
	return out
}

func redactStrings(list []string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, redactSecrets(s))
	}
	return out
}

func resolveGitBinary() string {
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = []string{
			`C:\Program Files\Git\cmd\git.exe`,
			`C:\Program Files (x86)\Git\cmd\git.exe`,
		}
	} else {
		candidates = []string{
			"/usr/bin/git",
			"/bin/git",
			"/usr/local/bin/git",
			"/opt/homebrew/bin/git",
		}
	}
	for _, p := range candidates {
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if runtime.GOOS == "windows" || fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func runSnapshotGit(ctx context.Context, bin, dir string, args ...string) ([]byte, error) {
	tctx, cancel := context.WithTimeout(ctx, snapshotGitTimeout)
	defer cancel()
	full := []string{
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "protocol.allow=never",
	}
	full = append(full, args...)
	cmd := exec.CommandContext(tctx, bin, full...) //nolint:gosec // fixed git binary path and controlled read-only args
	cmd.Dir = dir
	cmd.Env = cleanGitEnv()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}

func cleanGitEnv() []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env,
		"GIT_PAGER=cat",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ASKPASS=",
	)
}

func collectGitSnapshot(ctx context.Context, repoRoot string, maxFiles int) (gitState SnapshotGit, changedAll []string) {
	empty := SnapshotGit{
		Staged:    []string{},
		Unstaged:  []string{},
		Untracked: []string{},
	}
	bin := resolveGitBinary()
	if bin == "" || repoRoot == "" {
		return empty, nil
	}
	if _, err := runSnapshotGit(ctx, bin, repoRoot, "rev-parse", "--git-dir"); err != nil {
		return empty, nil
	}

	out := empty
	out.Available = true

	if branchBytes, err := runSnapshotGit(ctx, bin, repoRoot, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		out.Branch = redactSecrets(strings.TrimSpace(string(branchBytes)))
	} else if symBytes, symErr := runSnapshotGit(ctx, bin, repoRoot, "symbolic-ref", "--short", "HEAD"); symErr == nil {
		out.Branch = redactSecrets(strings.TrimSpace(string(symBytes)))
	}
	if shaBytes, err := runSnapshotGit(ctx, bin, repoRoot, "rev-parse", "--short", "HEAD"); err == nil {
		out.HeadSHA = redactSecrets(strings.TrimSpace(string(shaBytes)))
	}

	statusBytes, err := runSnapshotGit(ctx, bin, repoRoot, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return out, nil
	}
	staged, unstaged, untracked := parsePorcelainZ(statusBytes)
	changedAll = uniqueSortedUnion(staged, unstaged, untracked)
	out.TotalFiles = len(changedAll)

	out.Staged, out.Unstaged, out.Untracked, out.Truncated = boundGitFileGroups(staged, unstaged, untracked, maxFiles)
	return out, changedAll
}

func parsePorcelainZ(raw []byte) (staged, unstaged, untracked []string) {
	tokens := bytes.Split(raw, []byte{0})
	stagedSet := map[string]struct{}{}
	unstagedSet := map[string]struct{}{}
	untrackedSet := map[string]struct{}{}

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) < 4 || tok[2] != ' ' {
			continue
		}
		x, y := tok[0], tok[1]
		path := filepath.ToSlash(string(tok[3:]))
		if isRenameOrCopyStatus(x, y) {
			i++ // skip original path emitted after NUL for renames/copies
		}
		classifyPorcelainEntry(x, y, path, stagedSet, unstagedSet, untrackedSet)
	}
	return sortedRedactedKeys(stagedSet), sortedRedactedKeys(unstagedSet), sortedRedactedKeys(untrackedSet)
}

func isRenameOrCopyStatus(x, y byte) bool {
	return x == 'R' || x == 'C' || y == 'R' || y == 'C'
}

func classifyPorcelainEntry(x, y byte, path string, stagedSet, unstagedSet, untrackedSet map[string]struct{}) {
	if path == "" || (x == '!' && y == '!') {
		return
	}
	if x == '?' && y == '?' {
		untrackedSet[path] = struct{}{}
		return
	}
	if x != ' ' && x != '?' {
		stagedSet[path] = struct{}{}
	}
	if y != ' ' && y != '?' {
		unstagedSet[path] = struct{}{}
	}
}

func sortedRedactedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, redactSecrets(k))
	}
	sort.Strings(out)
	return out
}

func uniqueSortedUnion(groups ...[]string) []string {
	seen := map[string]struct{}{}
	for _, g := range groups {
		for _, p := range g {
			seen[p] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func boundGitFileGroups(staged, unstaged, untracked []string, maxFiles int) (bStaged, bUnstaged, bUntracked []string, truncated bool) {
	remaining := maxFiles
	take := func(list []string) []string {
		if remaining <= 0 {
			if len(list) > 0 {
				truncated = true
			}
			return []string{}
		}
		if len(list) > remaining {
			truncated = true
			res := append([]string(nil), list[:remaining]...)
			remaining = 0
			return res
		}
		remaining -= len(list)
		if list == nil {
			return []string{}
		}
		return list
	}
	return take(staged), take(unstaged), take(untracked), truncated
}

func collectActiveTickets(repoRoot string) []SnapshotTicket {
	out := []SnapshotTicket{}
	if repoRoot == "" {
		return out
	}
	ticketsDir := filepath.Join(repoRoot, ".toolbelt", "tickets")
	if fi, err := os.Stat(ticketsDir); err != nil || !fi.IsDir() {
		return out
	}
	list, err := ticket.Open(repoRoot).List(ticket.Filter{
		Statuses: []ticket.Status{ticket.StatusPending, ticket.StatusRunning},
	})
	if err != nil {
		return out
	}
	for i := range list {
		tk := &list[i]
		out = append(out, SnapshotTicket{
			ID:     redactSecrets(tk.ID),
			Title:  redactSecrets(tk.Title),
			Status: redactSecrets(string(tk.Status)),
			Tier:   redactSecrets(string(tk.Tier)),
			Scope:  redactStrings(tk.Mandate.Scope),
		})
	}
	return out
}

type vaultFrontmatter struct {
	Title  string        `yaml:"title"`
	Type   string        `yaml:"type"`
	Status string        `yaml:"status"`
	Refs   stringOrSlice `yaml:"refs"`
	Tags   stringOrSlice `yaml:"tags"`
}

type stringOrSlice []string

func (s *stringOrSlice) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		if strings.TrimSpace(value.Value) != "" {
			*s = []string{strings.TrimSpace(value.Value)}
		}
		return nil
	case yaml.SequenceNode:
		out := make([]string, 0, len(value.Content))
		for _, item := range value.Content {
			if item.Kind == yaml.ScalarNode && strings.TrimSpace(item.Value) != "" {
				out = append(out, strings.TrimSpace(item.Value))
			}
		}
		*s = out
		return nil
	default:
		return nil
	}
}

func collectVaultDecisions(repoRoot string, changed []string) []SnapshotDecision {
	out := []SnapshotDecision{}
	if repoRoot == "" || len(changed) == 0 {
		return out
	}
	vaultDir, resolvedRoot, ok := resolveSnapshotVaultDir(repoRoot)
	if !ok {
		return out
	}
	cleanChanged := normalizeSnapshotPaths(changed)
	if len(cleanChanged) == 0 {
		return out
	}

	_ = filepath.WalkDir(vaultDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if p != vaultDir && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".md") {
			return nil
		}
		if dec, matched := parseMatchingVaultDecision(resolvedRoot, vaultDir, p, cleanChanged); matched {
			out = append(out, dec)
		}
		return nil
	})

	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func resolveSnapshotVaultDir(repoRoot string) (vaultDir, resolvedRoot string, ok bool) {
	resolvedRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return "", "", false
	}
	vaultRel := config.DefaultConfig().Vault.Path
	cfgPath := filepath.Join(resolvedRoot, config.DefaultConfigDir, config.DefaultConfigFile)
	if c, err := config.LoadFile(cfgPath); err == nil && strings.TrimSpace(c.Vault.Path) != "" {
		vaultRel = c.Vault.Path
	}
	joined := filepath.Join(resolvedRoot, filepath.Clean(filepath.FromSlash(vaultRel)))
	fi, err := os.Stat(joined)
	if err != nil || !fi.IsDir() {
		return "", "", false
	}
	resolvedVault, err := filepath.EvalSymlinks(joined)
	if err != nil || !isInsideDir(resolvedRoot, resolvedVault) {
		return "", "", false
	}
	return resolvedVault, resolvedRoot, true
}

func readVaultNoteFrontmatter(repoRoot, filePath string) (src string, fm vaultFrontmatter, ok bool) {
	resolvedFile, err := filepath.EvalSymlinks(filePath)
	if err != nil || !isInsideDir(repoRoot, resolvedFile) {
		return "", fm, false
	}
	fi, err := os.Stat(resolvedFile)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > snapshotMaxVaultFile {
		return "", fm, false
	}
	data, err := os.ReadFile(resolvedFile)
	if err != nil {
		return "", fm, false
	}
	src = string(data)
	fmBlock, hasFM, err := mdparse.SplitFrontmatter(src)
	if err != nil || !hasFM {
		return "", fm, false
	}
	if err := yaml.Unmarshal([]byte(fmBlock.YAML), &fm); err != nil {
		return "", fm, false
	}
	return src, fm, true
}

func parseMatchingVaultDecision(repoRoot, vaultDir, filePath string, cleanChanged []string) (SnapshotDecision, bool) {
	src, fm, ok := readVaultNoteFrontmatter(repoRoot, filePath)
	if !ok || !strings.EqualFold(strings.TrimSpace(fm.Type), "decision") || !isActiveVaultStatus(fm.Status) {
		return SnapshotDecision{}, false
	}
	matched := matchVaultRefs(fm.Refs, cleanChanged)
	if len(matched) == 0 {
		return SnapshotDecision{}, false
	}
	relNote, err := filepath.Rel(vaultDir, filePath)
	if err != nil {
		return SnapshotDecision{}, false
	}
	relFile, err := filepath.Rel(repoRoot, filePath)
	if err != nil {
		return SnapshotDecision{}, false
	}
	notePath := strings.TrimSuffix(filepath.ToSlash(relNote), ".md")
	title := strings.TrimSpace(fm.Title)
	if title == "" {
		title = extractH1Title(src, filepath.Base(notePath))
	}
	return SnapshotDecision{
		Path:        redactSecrets(notePath),
		File:        redactSecrets(filepath.ToSlash(relFile)),
		Title:       redactSecrets(title),
		Status:      redactSecrets(strings.ToLower(strings.TrimSpace(fm.Status))),
		MatchedRefs: redactStrings(matched),
		Tags:        redactStrings(fm.Tags),
	}, true
}

func isActiveVaultStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "active", "accepted", "proposed":
		return true
	default:
		return false
	}
}

func extractH1Title(src, fallback string) string {
	for _, h := range mdparse.Headings(src) {
		if h.Level == 1 && strings.TrimSpace(h.Text) != "" {
			return strings.TrimSpace(h.Text)
		}
	}
	return fallback
}

func normalizeSnapshotPaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	seen := map[string]struct{}{}
	for _, p := range paths {
		clean := cleanRelativeSlashPath(p)
		if clean == "" {
			continue
		}
		if _, ok := seen[clean]; !ok {
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
	}
	return out
}

func cleanRelativeSlashPath(raw string) string {
	s := filepath.ToSlash(strings.TrimSpace(raw))
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	s = strings.TrimSuffix(s, "/")
	if s == "" || strings.HasPrefix(s, "/") || strings.Contains(s, "..") {
		return ""
	}
	return s
}

func matchVaultRefs(refs, changed []string) []string {
	var matched []string
	seen := map[string]struct{}{}
	for _, rawRef := range refs {
		ref := cleanRelativeSlashPath(rawRef)
		if ref == "" {
			continue
		}
		for _, q := range changed {
			if ref == q || strings.HasPrefix(q, ref+"/") || strings.HasPrefix(ref, q+"/") {
				if _, ok := seen[ref]; !ok {
					seen[ref] = struct{}{}
					matched = append(matched, ref)
				}
				break
			}
		}
	}
	sort.Strings(matched)
	return matched
}

func isInsideDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// IsInvalidSnapshotInput reports whether an error indicates invalid user input.
func IsInvalidSnapshotInput(err error) bool {
	return errors.Is(err, ErrInvalidCompactionInput)
}

// ErrInvalidCompactionInput marks usage/argument validation errors in snapshot/retention.
var ErrInvalidCompactionInput = errors.New("invalid compaction input")
