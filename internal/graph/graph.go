package graph

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	DefaultIndexFile      = "graph.json"
	EnvEnable             = "TB_GRAPH"
	FlagEnv               = "TB_FLAG_GRAPH"
	MinCallsConfidence    = 0.6
	SoftResolveConfidence = 0.75
)

type NodeType string

const (
	NodeFile      NodeType = "file"
	NodeFunction  NodeType = "function"
	NodePackage   NodeType = "package"
	NodeClass     NodeType = "class"
	NodeSection   NodeType = "section"
	NodeComponent NodeType = "component"
	NodeHook      NodeType = "hook"
	NodeRoute     NodeType = "route"
	NodePlaybook  NodeType = "playbook"
	NodeSkill     NodeType = "skill"
)

type EdgeType string

const (
	EdgeImports  EdgeType = "imports"
	EdgeCalls    EdgeType = "calls"
	EdgeDefines  EdgeType = "defines"
	EdgeLinks    EdgeType = "links"
	EdgeMentions EdgeType = "mentions"
	EdgeRenders  EdgeType = "renders"
	EdgeTemplate EdgeType = "template"
	EdgeMirror   EdgeType = "mirror"
)

// ConceptMeta holds optional ontology and skill metadata for NodeConcept /
// NodeSkill nodes. Embedded via pointer so Node stays compact (<= 128 bytes,
// zero extra bytes on ordinary nodes, flattened transparently into Node JSON).
type ConceptMeta struct {
	Aliases       []string `json:"aliases,omitempty"`
	Authoritative bool     `json:"authoritative,omitempty"`
	Description   string   `json:"description,omitempty"`
}

type Node struct {
	ID         string   `json:"id"`
	Type       NodeType `json:"type"`
	Path       string   `json:"path,omitempty"`
	StartLine  int      `json:"start_line,omitempty"`
	EndLine    int      `json:"end_line,omitempty"`
	Title      string   `json:"title"`
	Package    string   `json:"package,omitempty"`
	Source     string   `json:"source"`
	Confidence float64  `json:"confidence"`
	*ConceptMeta
}

// NodeAliases returns the concept aliases of n, or nil when unset.
func (n *Node) NodeAliases() []string {
	if n == nil || n.ConceptMeta == nil {
		return nil
	}
	return n.Aliases
}

// IsAuthoritative reports whether n is marked as an authoritative concept.
func (n *Node) IsAuthoritative() bool {
	return n != nil && n.ConceptMeta != nil && n.Authoritative
}

// NodeDescription returns the optional description of n (e.g. from SKILL.md
// frontmatter), or "" when unset.
func (n *Node) NodeDescription() string {
	if n == nil || n.ConceptMeta == nil {
		return ""
	}
	return n.Description
}

type Edge struct {
	SourceID   string   `json:"source_id"`
	TargetID   string   `json:"target_id"`
	Type       EdgeType `json:"type"`
	Source     string   `json:"source"`
	Confidence float64  `json:"confidence"`
}

// IndexVersion is bumped when stored node IDs or node schema change shape.
// An index with an older (or missing) version reads as stale, so the next index
// rebuilds it.
// v2: Go package IDs are import paths; method IDs carry the receiver.
// v3: nodes carry 1-based start_line/end_line; Go indexes type declarations.
const IndexVersion = 3

type Index struct {
	Version     int    `json:"version"`
	Root        string `json:"root"`
	Nodes       []Node `json:"nodes"`
	Edges       []Edge `json:"edges"`
	Fingerprint string `json:"fingerprint,omitempty"`
	BuiltAt     string `json:"built_at,omitempty"`
}

type Store struct {
	mu    sync.RWMutex
	path  string
	index *Index
	stale bool
}

func Enabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(EnvEnable)))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(os.Getenv(FlagEnv)))
	}
	switch v {
	case "1", "true", "on", "yes", "enabled":
		return true
	default:
		return false
	}
}

func DefaultPath(toolbeltDir string) string {
	return filepath.Join(toolbeltDir, DefaultIndexFile)
}

func NewStore(indexPath string) *Store {
	return &Store{path: indexPath, index: &Index{}}
}

func (s *Store) Path() string { return s.path }

// Index is the loaded index; callers must not mutate it.
func (s *Store) Index() *Index { return s.index }

func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.index = &Index{}
		return nil
	}
	if err != nil {
		return err
	}
	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return err
	}
	if idx.Version != IndexVersion {
		// An empty index has no fingerprint, so it reads as stale.
		s.index = &Index{}
		return nil
	}
	s.index = &idx
	return nil
}

func (s *Store) Save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.index, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o600)
}

func (s *Store) Rebuild(root string) (*Index, error) {
	opts := DefaultBuildOptions()
	return s.RebuildOpts(root, &opts)
}

func (s *Store) RebuildOpts(root string, opts *BuildOptions) (*Index, error) {
	idx, err := BuildFromRootOpts(root, opts)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.index = idx
	s.mu.Unlock()
	if err := s.Save(); err != nil {
		return nil, err
	}
	return idx, nil
}

func (s *Store) Stats() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	stats := map[string]int{
		"nodes":            len(s.index.Nodes),
		"edges":            len(s.index.Edges),
		"edge_lint_issues": len(LintEdges(s.index)),
	}
	for i := range s.index.Nodes {
		stats["nodes_"+string(s.index.Nodes[i].Type)]++
	}
	for _, e := range s.index.Edges {
		stats["edges_"+string(e.Type)]++
	}
	return stats
}

func (s *Store) Callers(function string, depth int) []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if depth <= 0 {
		depth = 1
	}
	targets := s.findFunctionIDs(function)
	seen := map[string]bool{}
	var out []Node
	frontier := targets
	for d := 0; d < depth; d++ {
		var next []string
		for _, tid := range frontier {
			for _, e := range s.index.Edges {
				if e.Type != EdgeCalls || e.TargetID != tid {
					continue
				}
				if e.Confidence < MinCallsConfidence {
					continue
				}
				if seen[e.SourceID] {
					continue
				}
				seen[e.SourceID] = true
				if n, ok := s.nodeByID(e.SourceID); ok {
					out = append(out, n)
					next = append(next, e.SourceID)
				}
			}
		}
		frontier = next
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

var ErrCallsUnsupported = errors.New("unsupported for this language: graph has no call edges")

func isCallUnsupportedExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".c", ".h", ".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx":
		return true
	default:
		return false
	}
}

func (s *Store) EmptyCallersReason(function string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, id := range s.findFunctionIDs(function) {
		n, ok := s.nodeByID(id)
		if !ok || n.Path == "" {
			continue
		}
		if isCallUnsupportedExt(filepath.Ext(n.Path)) {
			return fmt.Errorf("%w: %s", ErrCallsUnsupported, n.Path)
		}
	}
	return nil
}

func (s *Store) EmptyImpactReason(file string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, id := range s.findPackageOrFileIDs(file) {
		n, ok := s.nodeByID(id)
		if !ok || n.Path == "" {
			continue
		}
		if isCallUnsupportedExt(filepath.Ext(n.Path)) {
			return fmt.Errorf("%w: %s", ErrCallsUnsupported, n.Path)
		}
	}
	return nil
}

func (s *Store) Deps(moduleOrFile string, transitive bool) []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	roots := s.findPackageOrFileIDs(moduleOrFile)
	seen := map[string]bool{}
	var out []Node
	frontier := roots
	for len(frontier) > 0 {
		var next []string
		for _, rid := range frontier {
			for _, e := range s.index.Edges {
				if e.Type != EdgeImports || e.SourceID != rid {
					continue
				}
				if seen[e.TargetID] {
					continue
				}
				seen[e.TargetID] = true
				if n, ok := s.nodeByID(e.TargetID); ok {
					out = append(out, n)
					if transitive {
						next = append(next, e.TargetID)
					}
				}
			}
		}
		if !transitive {
			break
		}
		frontier = next
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) Impact(file string, depth int) []Node {
	return s.ImpactFiles([]string{file}, depth)
}

// ImpactFiles computes the combined caller impact across one or more files.
func (s *Store) ImpactFiles(files []string, depth int) []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if depth <= 0 {
		depth = 2
	}
	funcs := s.collectDefinedFuncs(files)
	seen := map[string]bool{}
	var out []Node
	frontier := keys(funcs)
	for d := 0; d < depth; d++ {
		var next []string
		for _, tid := range frontier {
			next = s.appendImpactCallers(tid, seen, &out, next)
		}
		frontier = next
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) collectDefinedFuncs(files []string) map[string]bool {
	funcs := map[string]bool{}
	for _, file := range files {
		if strings.TrimSpace(file) == "" {
			continue
		}
		for _, id := range s.findPackageOrFileIDs(file) {
			for _, e := range s.index.Edges {
				if e.Type == EdgeDefines && e.SourceID == id {
					funcs[e.TargetID] = true
				}
			}
		}
	}
	return funcs
}

func (s *Store) appendImpactCallers(tid string, seen map[string]bool, out *[]Node, next []string) []string {
	for _, e := range s.index.Edges {
		if e.Type != EdgeCalls || e.TargetID != tid || e.Confidence < MinCallsConfidence || seen[e.SourceID] {
			continue
		}
		seen[e.SourceID] = true
		if n, ok := s.nodeByID(e.SourceID); ok {
			*out = append(*out, n)
			next = append(next, e.SourceID)
		}
	}
	return next
}

func (s *Store) RequireEnabled() error {
	if !Enabled() {
		return fmt.Errorf("graph disabled (enable with --enable or %s=on; ADR-011)", EnvEnable)
	}
	return nil
}

func (s *Store) nodeByID(id string) (Node, bool) {
	for i := range s.index.Nodes {
		if s.index.Nodes[i].ID == id {
			return s.index.Nodes[i], true
		}
	}
	return Node{}, false
}

func (s *Store) findFunctionIDs(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	for i := range s.index.Nodes {
		n := &s.index.Nodes[i]
		switch n.Type {
		case NodeFunction, NodeComponent, NodeHook:
		default:
			continue
		}
		if !functionQueryMatches(n, name) {
			continue
		}
		if seen[n.ID] {
			continue
		}
		seen[n.ID] = true
		ids = append(ids, n.ID)
	}
	return ids
}

func functionQueryMatches(n *Node, query string) bool {
	if n.Title == query || strings.HasSuffix(n.Title, "."+query) {
		return true
	}
	id := n.ID
	if strings.HasSuffix(id, "."+query) || strings.HasSuffix(id, "/"+query) || strings.HasSuffix(id, ":"+query) {
		return true
	}
	idDot := strings.ReplaceAll(id, "/", ".")
	return strings.HasSuffix(idDot, "."+query) || strings.HasSuffix(idDot, ":"+query)
}

func (s *Store) findPackageOrFileIDs(q string) []string {
	q = strings.TrimSpace(q)
	var ids []string
	for i := range s.index.Nodes {
		n := &s.index.Nodes[i]
		if n.Type != NodePackage && n.Type != NodeFile {
			continue
		}
		if n.Title == q || n.Path == q || strings.Contains(n.Path, q) || strings.HasSuffix(n.ID, q) {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
