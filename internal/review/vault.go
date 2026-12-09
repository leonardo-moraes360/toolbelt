package review

import (
	"os"
	"path/filepath"

	"github.com/leonardo-moraes360/toolbelt/internal/vault"
)

// VaultDecision is an active vault decision note whose frontmatter refs match
// files changed in the diff. Informational context only; never blocks review or drift.
type VaultDecision struct {
	Path        string   `json:"path"`
	File        string   `json:"file"`
	Title       string   `json:"title"`
	Status      string   `json:"status,omitempty"`
	MatchedRefs []string `json:"matched_refs"`
	Tags        []string `json:"tags,omitempty"`
}

// resolveVaultDecisions finds active vault decision notes matching changed files.
// It is a no-op when the repository has no vault or no matching decisions.
func resolveVaultDecisions(repoDir string, changed []string) []VaultDecision {
	if repoDir == "" || len(changed) == 0 {
		return nil
	}
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return nil
	}
	if eval, err := filepath.EvalSymlinks(absRepo); err == nil {
		absRepo = eval
	}
	v, err := vault.Open(absRepo)
	if err != nil || crossesGitBoundary(absRepo, v.Root) {
		return nil
	}
	matches, err := v.MatchDecisions(changed)
	if err != nil || len(matches) == 0 {
		return nil
	}
	out := make([]VaultDecision, 0, len(matches))
	for i := range matches {
		m := &matches[i]
		out = append(out, VaultDecision{
			Path:        m.Note.Path,
			File:        m.Note.File,
			Title:       m.Note.Data.Title,
			Status:      m.Note.Status,
			MatchedRefs: m.MatchedRefs,
			Tags:        m.Note.Data.Tags,
		})
	}
	return out
}

// crossesGitBoundary reports whether walking up from dir to root crosses a
// nested repository's .git entry before reaching root.
func crossesGitBoundary(dir, root string) bool {
	cur := dir
	for cur != root {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return true
		}
		cur = parent
	}
	return false
}
