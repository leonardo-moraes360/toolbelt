package mem

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/leonardo-moraes360/toolbelt/internal/mdparse"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

const (
	maxAgentDocBytes = 512 * 1024
	maxRuleRunes     = 500
	minRuleRunes     = 8
)

var (
	agentRuleFiles = []string{"AGENTS.md", "CLAUDE.md", "AI_POLICY.md"}

	reHeadingLine = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*\s*$`)
	reListItem    = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(.+)$`)
	reImperative  = regexp.MustCompile(`(?i)\b(?:never|must|must\s+not|do\s+not|don't|forbidden|prohibited|shall\s+not|nunca|jamais|proibido|proibida)\b`)
	rePTNegative  = regexp.MustCompile(`\bNÃO\b|\bNAO\b|(?i)^(?:não|nao)\s+\p{L}+`)

	ruleHeadingTokens = map[string]bool{
		"rule": true, "rules": true,
		"invariant": true, "invariants": true,
		"constraint": true, "constraints": true,
		"guardrail": true, "guardrails": true,
		"prohibition": true, "prohibitions": true,
		"policy": true, "policies": true,
		"mandatory": true, "forbidden": true,
		"regra": true, "regras": true,
		"invariante": true, "invariantes": true,
		"restricao": true, "restricoes": true,
		"proibicao": true, "proibicoes": true,
		"politica": true,
	}

	antiCheatKeywords = []string{
		"tests/hidden", "thresholds.yaml", "anti_cheat", "anti-cheat",
		"delete test", "skip test", "t.skip", "reward hack",
		"apague teste", "pule teste",
	}

	securityKeywords = []string{
		"secret", "token", "password", "credential", "private key",
		"api key", "sandbox", "segredo", "senha", "chave privada",
		"bypasspermissions", "dangerously-skip-permissions",
	}
)

// ExtractedRule is a single imperative rule candidate parsed from an agent
// documentation file (AGENTS.md, CLAUDE.md, or AI_POLICY.md).
type ExtractedRule struct {
	Category string `json:"category"`
	Rule     string `json:"rule"`
	Source   string `json:"source"`
}

// ImportAgentsResult summarizes the result of importing explicit rules from
// repository agent docs into .toolbelt/invariants.yaml.
type ImportAgentsResult struct {
	Path    string      `json:"path"`
	Sources []string    `json:"sources"`
	Added   int         `json:"added"`
	Skipped int         `json:"skipped"`
	Rules   []Invariant `json:"rules,omitempty"`
}

// ExtractAgentRules parses explicit imperative rules and constraint bullets
// from markdown content (skipping frontmatter and fenced code blocks),
// redacting secrets before returning candidates.
func ExtractAgentRules(source, content string) []ExtractedRule {
	body := stripFrontmatter(content)
	lines := mdparse.Lines(body)

	var out []ExtractedRule
	inFence := false
	inRuleSection := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" {
			continue
		}
		if hm := reHeadingLine.FindStringSubmatch(trimmed); len(hm) == 2 {
			inRuleSection = isRuleHeading(hm[1])
			continue
		}
		lm := reListItem.FindStringSubmatch(trimmed)
		if len(lm) != 2 {
			continue
		}
		rawItem := strings.TrimSpace(lm[1])
		if !inRuleSection && !matchesImperativeRule(rawItem) {
			continue
		}
		cleaned := cleanImportedRule(rawItem)
		if len([]rune(cleaned)) < minRuleRunes {
			continue
		}
		out = append(out, ExtractedRule{
			Category: classifyRuleCategory(cleaned),
			Rule:     cleaned,
			Source:   source,
		})
	}
	return out
}

// ImportAgentRules reads repo-root AGENTS.md, CLAUDE.md, and AI_POLICY.md
// (refusing symlinks via os.OpenRoot), redacts secrets, deduplicates against
// existing invariants in toolbeltDir/invariants.yaml, and appends new rules
// idempotently.
func ImportAgentRules(repoRoot, toolbeltDir string) (*ImportAgentsResult, error) {
	store := NewStore(toolbeltDir)
	f, err := store.Load()
	if err != nil {
		return nil, err
	}

	res := &ImportAgentsResult{
		Path:    store.Path(),
		Sources: []string{},
	}

	seen := map[string]bool{}
	for i := range f.Invariants {
		if k := dedupRuleKey(f.Invariants[i].Rule); k != "" {
			seen[k] = true
		}
	}

	osRoot, err := os.OpenRoot(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("opening repository root: %w", err)
	}
	defer osRoot.Close()

	baseNano := time.Now().UTC().UnixNano()
	now := time.Now().UTC()
	var offset int64

	for _, name := range agentRuleFiles {
		content, ok, err := readRepoDoc(osRoot, name)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}
		if !ok {
			continue
		}
		res.Sources = append(res.Sources, name)
		for _, cand := range ExtractAgentRules(name, content) {
			key := dedupRuleKey(cand.Rule)
			if key == "" || seen[key] {
				res.Skipped++
				continue
			}
			seen[key] = true
			inv := Invariant{
				ID:        fmt.Sprintf("inv-%d", baseNano+offset),
				Category:  cand.Category,
				Rule:      cand.Rule,
				AddedAt:   now,
				Immutable: false,
			}
			offset++
			f.Invariants = append(f.Invariants, inv)
			res.Rules = append(res.Rules, inv)
			res.Added++
		}
	}

	if res.Added > 0 {
		if err := store.Save(f); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func readRepoDoc(root *os.Root, name string) (content string, ok bool, err error) {
	fi, err := root.Lstat(name)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() || fi.Size() > maxAgentDocBytes {
		return "", false, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAgentDocBytes+1))
	if err != nil {
		return "", false, err
	}
	if int64(len(data)) > maxAgentDocBytes {
		return "", false, nil
	}
	return string(data), true, nil
}

func stripFrontmatter(content string) string {
	parsed, ok, err := mdparse.SplitFrontmatter(content)
	if !ok || err != nil {
		return content
	}
	lines := mdparse.Lines(content)
	if parsed.EndLine >= len(lines) {
		return ""
	}
	return strings.Join(lines[parsed.EndLine:], "\n")
}

func isRuleHeading(heading string) bool {
	norm := normalizeForSearch(heading)
	for _, tok := range strings.FieldsFunc(norm, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if ruleHeadingTokens[tok] || ruleHeadingTokens[strings.TrimSuffix(tok, "s")] {
			return true
		}
	}
	return false
}

func matchesImperativeRule(item string) bool {
	return reImperative.MatchString(item) || rePTNegative.MatchString(item)
}

// cleanImportedRule redacts secrets BEFORE stripping control characters and
// truncating, so truncation can never split a secret token.
func cleanImportedRule(raw string) string {
	redacted, _ := secrets.Redact(raw)
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, redacted)
	collapsed := strings.Join(strings.Fields(cleaned), " ")
	rs := []rune(collapsed)
	if len(rs) > maxRuleRunes {
		return string(rs[:maxRuleRunes])
	}
	return collapsed
}

func classifyRuleCategory(rule string) string {
	low := normalizeForSearch(rule)
	for _, kw := range antiCheatKeywords {
		if strings.Contains(low, kw) {
			return "anti_cheat"
		}
	}
	for _, kw := range securityKeywords {
		if strings.Contains(low, kw) {
			return "security"
		}
	}
	return "mandate"
}

func dedupRuleKey(rule string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rule), ".;: ")
	if trimmed == "" {
		return ""
	}
	return strings.Join(strings.Fields(normalizeForSearch(trimmed)), " ")
}
