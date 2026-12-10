package egm

import (
	"context"
	"fmt"
	"strings"
)

const (
	exampleMarker      = "<!-- tb:egm-example -->"
	exampleStartMarker = "<!-- tb:egm-example:start -->"
	exampleEndMarker   = "<!-- tb:egm-example:end -->"
	plannedMarker      = "<!-- tb:egm-planned -->"
	plannedStartMarker = "<!-- tb:egm-planned:start -->"
	plannedEndMarker   = "<!-- tb:egm-planned:end -->"
)

type refCandidate struct {
	rel  string
	line int
}

// markerState tracks active <!-- tb:egm-example:start --> and
// <!-- tb:egm-planned:start --> blocks across lines.
type markerState struct {
	inExample bool
	inPlanned bool
}

// stripBacktickSpans removes inline code spans (1 or more backticks matched
// per CommonMark rules) so quoting a marker such as `<!-- tb:egm-planned:start -->`
// in prose never activates or deactivates marker state.
func stripBacktickSpans(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == '`' {
			j++
		}
		ticks := j - i
		closeIdx := findClosingTicks(line, j, ticks)
		if closeIdx < 0 {
			b.WriteString(line[i:j])
			i = j
			continue
		}
		i = closeIdx + ticks
	}
	return b.String()
}

func findClosingTicks(s string, start, ticks int) int {
	for k := start; k < len(s); {
		if s[k] != '`' {
			k++
			continue
		}
		m := k
		for m < len(s) && s[m] == '`' {
			m++
		}
		if m-k == ticks {
			return k
		}
		k = m
	}
	return -1
}

func (m *markerState) update(line string) {
	plain := stripBacktickSpans(line)
	if strings.Contains(plain, exampleStartMarker) {
		m.inExample = true
	}
	if strings.Contains(plain, exampleEndMarker) {
		m.inExample = false
	}
	if strings.Contains(plain, plannedStartMarker) {
		m.inPlanned = true
	}
	if strings.Contains(plain, plannedEndMarker) {
		m.inPlanned = false
	}
}

// isInternalRefPath reports paths that belong to toolbelt, git or Obsidian/vault
// internal directories and never represent tracked repository files (R13, dogfood #41).
func isInternalRefPath(rel string) bool {
	p := strings.TrimSuffix(rel, "/")
	if p == ".toolbelt" || strings.HasPrefix(p, ".toolbelt/") ||
		p == ".git" || strings.HasPrefix(p, ".git/") {
		return true
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".obsidian" || part == ".trash" {
			return true
		}
	}
	return false
}

type refCollector struct {
	set    *Settings
	idx    indexView
	exempt *planExempt
	res    *CheckResult
	seen   map[string]bool
	out    []refCandidate
}

func (rc *refCollector) scanLine(ctx context.Context, line string, lineNum int, ms markerState) error {
	for _, s := range SpanCandidates(line) {
		if !strings.Contains(s, "/") {
			continue
		}
		rel, why := cleanRel("", s)
		if why != "" || rc.seen[rel] {
			continue
		}
		if reason := refExemption(line, rel, rc.set, rc.exempt, ms); reason != "" {
			if reason != "internal" {
				rc.res.Exemptions = append(rc.res.Exemptions, Exemption{Path: rel, Line: lineNum, Reason: reason})
			}
			continue
		}
		link, err := rc.idx.symlinked(ctx, rel)
		if err != nil {
			return err
		}
		if link {
			continue
		}
		rc.seen[rel] = true
		rc.out = append(rc.out, refCandidate{rel: rel, line: lineNum})
	}
	return nil
}

// refCandidates returns the R7 (b) spans with a "/" that survive steps 1–5 of
// resolveSource. Those that leave the root or cross a symlink are dropped
// without saying whether they exist (R13).
func refCandidates(ctx context.Context, d *Doc, set *Settings, idx indexView, exempt *planExempt, res *CheckResult) ([]refCandidate, error) {
	rc := &refCollector{set: set, idx: idx, exempt: exempt, res: res, seen: map[string]bool{}}
	var ms markerState
	for i, l := range d.Lines {
		n := i + 1
		if !d.InFence(n) {
			ms.update(l)
		}
		if err := rc.scanLine(ctx, l, n, ms); err != nil {
			return nil, err
		}
	}
	return rc.out, nil
}

func refExemption(line, rel string, set *Settings, exempt *planExempt, ms markerState) string {
	plain := stripBacktickSpans(line)
	switch {
	case isInternalRefPath(rel):
		return "internal"
	case ms.inExample || strings.Contains(plain, exampleMarker):
		return "example_marker"
	case ms.inPlanned || strings.Contains(plain, plannedMarker):
		return "planned_marker"
	case exempt.matches(rel):
		return "plan_create"
	case MatchAny(set.RefsIgnore, rel):
		return "refs_ignore"
	}
	return ""
}

func checkRefsExist(ctx context.Context, d *Doc, docRel string, set *Settings, idx indexView, exempt *planExempt, res *CheckResult) error {
	cands, err := refCandidates(ctx, d, set, idx, exempt, res)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(cands))
	for _, c := range cands {
		paths = append(paths, strings.TrimSuffix(c.rel, "/"))
	}
	found, err := idx.exists(ctx, paths)
	if err != nil {
		return err
	}
	for _, c := range cands {
		p := strings.TrimSuffix(c.rel, "/")
		kind := found[p]
		res.inputs = append(res.inputs, p+"\t"+kindOrMissing(kind))
		if kind != "" {
			continue
		}
		res.Findings = append(res.Findings, Finding{
			Reviewer: checkRefs, Severity: SevMajor,
			Scope:    Scope{Heading: d.HeadingAt(c.line), Lines: []int{c.line, c.line}},
			Message:  fmt.Sprintf("%#q is not a versioned file or directory", c.rel),
			Evidence: []Evidence{{Path: docRel, Line: c.line}},
			Key:      "refs:" + p,
		})
	}
	return nil
}

// RunCheckers runs the deterministic checkers and the injection scan over the
// snapshot (R13, R17a). They run in both engines.
func RunCheckers(ctx context.Context, d *Doc, docRel, docType string, set *Settings, idx indexView, sources []Source) (*CheckResult, error) {
	res := &CheckResult{}
	res.Findings = append(res.Findings, checkRequiredSections(d, docType, docRel)...)
	exempt := newPlanExempt(ParsePlan(d))
	if err := checkRefsExist(ctx, d, docRel, set, idx, exempt, res); err != nil {
		return nil, err
	}
	if d.HasDetailed() {
		if err := checkPlanFiles(ctx, d, docRel, idx, res); err != nil {
			return nil, err
		}
	}
	res.Findings = append(res.Findings, ScanInjection(d, docRel)...)
	for _, s := range sources {
		if f := ScanInjectionSource(s.Path, s.Text); f != nil {
			res.Findings = append(res.Findings, *f)
		}
	}
	res.Findings = dedupeByKey(res.Findings)
	return res, nil
}

// dedupeByKey keeps the first finding per (reviewer, key): checker lineages
// are matched by key, so a repeated key (the same path twice in the plan)
// must not open a new lineage every round.
func dedupeByKey(fs []Finding) []Finding {
	seen := map[string]bool{}
	out := fs[:0]
	for i := range fs {
		k := fs[i].Reviewer + "\x00" + fs[i].Key
		if fs[i].Key != "" && seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, fs[i])
	}
	return out
}
