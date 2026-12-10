package graph

import (
	"fmt"
	"sort"
)

// EdgeLintPair is one permitted (From, To) node-type pair for an EdgeType
// (RDFS-style domain/range schema; docs/pesquisa/achados.md).
type EdgeLintPair struct {
	From NodeType `json:"from"`
	To   NodeType `json:"to"`
}

// EdgeLintIssue reports an edge that violates EdgeSchema.
type EdgeLintIssue struct {
	EdgeType   EdgeType `json:"edge_type"`
	SourceID   string   `json:"source_id"`
	SourceType NodeType `json:"source_type,omitempty"`
	TargetID   string   `json:"target_id"`
	TargetType NodeType `json:"target_type,omitempty"`
	Reason     string   `json:"reason"`
}

var (
	mentionTargetTypes = []NodeType{
		NodeFile, NodeFunction, NodeClass, NodeSection,
		NodeComponent, NodeHook, NodeRoute, NodePackage,
		NodeNote, NodeConcept, NodePlaybook, NodeSkill,
	}
	linkTargetTypes = []NodeType{
		NodeFile, NodeSection, NodeNote, NodeConcept, NodeSkill,
	}
)

func pairsFromTo(froms, tos []NodeType) []EdgeLintPair {
	out := make([]EdgeLintPair, 0, len(froms)*len(tos))
	for _, f := range froms {
		for _, t := range tos {
			out = append(out, EdgeLintPair{From: f, To: t})
		}
	}
	return out
}

// EdgeSchema defines the allowed (FromNodeType, ToNodeType) pairs for every
// EdgeType emitted by toolbelt's indexers and node sources.
var EdgeSchema = map[EdgeType][]EdgeLintPair{
	EdgeImports: {
		{From: NodeFile, To: NodePackage},
		{From: NodeFile, To: NodeFile},
	},
	EdgeCalls: pairsFromTo(
		[]NodeType{NodeFunction, NodeFile, NodeComponent, NodeHook},
		[]NodeType{NodeFunction, NodeComponent, NodeHook},
	),
	EdgeDefines: {
		{From: NodePackage, To: NodeFile},
		{From: NodeFile, To: NodeFunction},
		{From: NodeFile, To: NodeClass},
		{From: NodeFile, To: NodeSection},
		{From: NodeFile, To: NodeComponent},
		{From: NodeFile, To: NodeHook},
		{From: NodeFile, To: NodeRoute},
		{From: NodeFile, To: NodeSkill},
		{From: NodeNote, To: NodeSection},
		{From: NodeConcept, To: NodeSection},
		{From: NodeSkill, To: NodeSection},
	},
	EdgeLinks:    pairsFromTo([]NodeType{NodeFile, NodeNote, NodeSkill}, linkTargetTypes),
	EdgeMentions: pairsFromTo([]NodeType{NodeFile, NodeNote, NodeSkill}, mentionTargetTypes),
	EdgeRenders: {
		{From: NodeComponent, To: NodeComponent},
		{From: NodeFile, To: NodeComponent},
	},
	EdgeTemplate: {
		{From: NodeComponent, To: NodeFile},
		{From: NodeFile, To: NodeComponent},
	},
	EdgeMirror: {
		{From: NodePlaybook, To: NodePlaybook},
	},
	EdgeTagged: {
		{From: NodeNote, To: NodeTag},
		{From: NodeConcept, To: NodeTag},
	},
	EdgeRepresents: pairsFromTo([]NodeType{NodeConcept}, mentionTargetTypes),
}

// LintEdges validates every edge in idx against EdgeSchema in pure Go and
// returns deterministic, deduplicated violations sorted by
// (EdgeType, SourceID, TargetID, Reason).
//
// Edges whose endpoints are absent from idx.Nodes (e.g. unresolved stdlib
// calls or broken doc links) are skipped because they have no target NodeType
// to validate; unknown EdgeTypes are always flagged.
func LintEdges(idx *Index) []EdgeLintIssue {
	if idx == nil || len(idx.Edges) == 0 {
		return nil
	}
	nodeTypes := make(map[string]NodeType, len(idx.Nodes))
	for i := range idx.Nodes {
		nodeTypes[idx.Nodes[i].ID] = idx.Nodes[i].Type
	}
	allowed := buildAllowedEdgeMap()

	var issues []EdgeLintIssue
	for i := range idx.Edges {
		if is, bad := validateEdge(&idx.Edges[i], nodeTypes, allowed); bad {
			issues = append(issues, is)
		}
	}
	return sortAndDedupeIssues(issues)
}

func buildAllowedEdgeMap() map[EdgeType]map[EdgeLintPair]bool {
	allowed := make(map[EdgeType]map[EdgeLintPair]bool, len(EdgeSchema))
	for et, pairs := range EdgeSchema {
		m := make(map[EdgeLintPair]bool, len(pairs))
		for _, p := range pairs {
			m[p] = true
		}
		allowed[et] = m
	}
	return allowed
}

func validateEdge(
	e *Edge,
	nodeTypes map[string]NodeType,
	allowed map[EdgeType]map[EdgeLintPair]bool,
) (EdgeLintIssue, bool) {
	srcType, hasSrc := nodeTypes[e.SourceID]
	dstType, hasDst := nodeTypes[e.TargetID]
	rules, known := allowed[e.Type]
	if !known {
		return EdgeLintIssue{
			EdgeType:   e.Type,
			SourceID:   e.SourceID,
			SourceType: srcType,
			TargetID:   e.TargetID,
			TargetType: dstType,
			Reason:     fmt.Sprintf("unknown edge type %q", e.Type),
		}, true
	}
	if !hasSrc || !hasDst || rules[EdgeLintPair{From: srcType, To: dstType}] {
		return EdgeLintIssue{}, false
	}
	return EdgeLintIssue{
		EdgeType:   e.Type,
		SourceID:   e.SourceID,
		SourceType: srcType,
		TargetID:   e.TargetID,
		TargetType: dstType,
		Reason:     fmt.Sprintf("edge %q does not allow %s -> %s", e.Type, srcType, dstType),
	}, true
}

func sortAndDedupeIssues(issues []EdgeLintIssue) []EdgeLintIssue {
	if len(issues) == 0 {
		return nil
	}
	sort.Slice(issues, func(i, j int) bool {
		a, b := &issues[i], &issues[j]
		if a.EdgeType != b.EdgeType {
			return a.EdgeType < b.EdgeType
		}
		if a.SourceID != b.SourceID {
			return a.SourceID < b.SourceID
		}
		if a.TargetID != b.TargetID {
			return a.TargetID < b.TargetID
		}
		return a.Reason < b.Reason
	})
	out := issues[:0]
	for i := range issues {
		if n := len(out); n > 0 && out[n-1] == issues[i] {
			continue
		}
		out = append(out, issues[i])
	}
	return out
}

// LintEdges validates the loaded index against EdgeSchema.
func (s *Store) LintEdges() []EdgeLintIssue {
	s.mu.RLock()
	idx := s.index
	s.mu.RUnlock()
	return LintEdges(idx)
}
