package vault

import "sort"

// CheckResult is tb vault check (R16).
type CheckResult struct {
	OK       bool    `json:"ok"`
	Vault    string  `json:"vault"`
	Notes    int     `json:"notes"`
	Errors   int     `json:"errors"`
	Warnings int     `json:"warnings"`
	Issues   []Issue `json:"issues"`
	ExitCode int     `json:"exit_code"`
}

var linkIssue = map[string]string{
	StateBroken:              "broken_link",
	StateAmbiguous:           "ambiguous_link",
	StateBrokenFragment:      "broken_fragment",
	StateMissingAttachment:   "missing_attachment",
	StateAmbiguousAttachment: "ambiguous_attachment",
	StateMissingInvariant:    "missing_invariant",
	StateRetiredInvariant:    "retired_invariant",
}

var issueLevel = map[string]string{
	"broken_link":          LevelError,
	"ambiguous_link":       LevelError,
	"missing_invariant":    LevelError,
	"broken_fragment":      LevelWarning,
	"missing_attachment":   LevelWarning,
	"ambiguous_attachment": LevelWarning,
	"retired_invariant":    LevelWarning,
}

// Check validates the whole vault (R16, Phase B): errors give exit 1,
// warnings never change the exit code.
func (v *Vault) Check() (*CheckResult, error) {
	sc, err := v.scan()
	if err != nil {
		return nil, err
	}
	ix := newIndex(sc, v.Root)
	ix.computeBacklinks()
	issues := append([]Issue{}, sc.issues...)
	for _, n := range sc.notes {
		issues = append(issues, v.checkNote(ix, n)...)
	}
	sortIssues(issues)
	res := &CheckResult{OK: true, Vault: v.Rel, Notes: len(sc.notes), Issues: redactIssues(issues)}
	if res.Issues == nil {
		res.Issues = []Issue{}
	}
	for _, is := range res.Issues {
		if is.Level == LevelError {
			res.Errors++
		} else {
			res.Warnings++
		}
	}
	if res.Errors > 0 {
		res.OK, res.ExitCode = false, ExitFail
	}
	return res, nil
}

func (v *Vault) checkNote(ix *index, n *Note) []Issue {
	issues := append([]Issue{}, n.Issues...)
	issues = append(issues, v.checkRefs(n)...)
	for _, l := range ix.links(n) {
		code, bad := linkIssue[l.State]
		if !bad {
			continue
		}
		data := &IssueData{Target: linkText(l.Data)}
		if code == "missing_invariant" && ix.invErr != nil {
			data.Detail = "invariants.yaml unreadable"
		}
		issues = append(issues, Issue{Code: code, Level: issueLevel[code], File: n.File, Line: l.Line, Col: l.Col, Data: data})
	}
	if !n.isOrphanExempt() && len(ix.backlinks[n]) == 0 {
		issues = append(issues, Issue{Code: "orphan_note", Level: LevelWarning, File: n.File})
	}
	return issues
}

func sortIssues(issues []Issue) {
	sort.SliceStable(issues, func(i, j int) bool {
		a, b := issues[i], issues[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		return a.Code < b.Code
	})
}

func linkText(d LinkData) string {
	if d.Fragment == "" {
		return d.Target
	}
	return d.Target + "#" + d.Fragment
}
