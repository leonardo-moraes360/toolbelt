package review

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"

	"github.com/leonardo-moraes360/toolbelt/internal/mdparse"
	"gopkg.in/yaml.v3"
)

// WarningEmptyDeclaredScope is emitted in DriftReport/Report Warnings when a
// ticket/rd.md yields no recognizable scope patterns.
const WarningEmptyDeclaredScope = "empty_declared_scope: ticket/rd.md declares no recognized scope patterns"

var (
	listItemRe     = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(.+)$`)
	checkboxItemRe = regexp.MustCompile(`^[-*+]\s+\[[ xX]\]\s+(.+)$`)
	baseCommitRe   = regexp.MustCompile(`(?i)^(?:base_commit|base)\s*:\s*(\S+)`)
	tableSepCellRe = regexp.MustCompile(`^:?-+:?$`)
	inlineTickRe   = regexp.MustCompile("`([^`]+)`")
	splitSepRe     = regexp.MustCompile(`[,;\s]+`)
)

var allowedHeadingPrefixWords = map[string]bool{
	"in": true, "no": true, "na": true, "em": true, "do": true, "da": true,
	"de": true, "dos": true, "das": true, "the": true, "os": true, "as": true,
	"file": true, "files": true, "arquivo": true, "arquivos": true,
	"path": true, "paths": true, "caminho": true, "caminhos": true,
	"changed": true, "affected": true, "target": true, "allowed": true,
	"ticket": true, "pr": true, "task": true, "change": true, "changes": true,
	"modificados": true, "alterados": true, "permitidos": true, "alvo": true,
	"areas": true, "zonas": true,
}

var tablePathHeaders = map[string]bool{
	"file": true, "files": true, "arquivo": true, "arquivos": true,
	"path": true, "paths": true, "caminho": true, "caminhos": true,
}

func LoadTicket(path string) (*TicketScope, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("ticket not found: %s", path)
		}
		return nil, fmt.Errorf("ticket unreadable (%s): %w", path, err)
	}
	text := string(data)
	ticket, ok, err := parseTicketFrontmatter(text)
	if err != nil {
		return nil, fmt.Errorf("ticket invalid (%s): %w", path, err)
	}
	if ok {
		return ticket, nil
	}
	return parseTicketMarkdown(text), nil
}

func parseTicketFrontmatter(text string) (*TicketScope, bool, error) {
	trimmed := strings.TrimLeft(text, "\r\n")
	fm, ok, err := mdparse.SplitFrontmatter(trimmed)
	if !ok {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var t TicketScope
	if err := yaml.Unmarshal([]byte(fm.YAML), &t); err != nil {
		return nil, false, err
	}
	body := frontmatterBody(trimmed, fm.EndLine)
	if t.Description == "" {
		t.Description = strings.TrimSpace(body)
	}
	if len(t.Scope) == 0 {
		t.Scope = parseMarkdownScope(body)
	}
	if len(t.Forbidden) == 0 {
		t.Forbidden = parseMarkdownForbidden(body)
	}
	if len(t.Acceptance) == 0 {
		t.Acceptance = parseMarkdownAcceptance(body)
	}
	return &t, true, nil
}

func frontmatterBody(src string, endLine int) string {
	lines := mdparse.Lines(src)
	if endLine >= len(lines) {
		return ""
	}
	return strings.Join(lines[endLine:], "\n")
}

func parseTicketMarkdown(text string) *TicketScope {
	t := &TicketScope{
		Description: text,
		Scope:       parseMarkdownScope(text),
		Forbidden:   parseMarkdownForbidden(text),
		BaseCommit:  parseMarkdownBaseCommit(text),
		Acceptance:  parseMarkdownAcceptance(text),
	}
	return t
}

func parseMarkdownBaseCommit(text string) string {
	lines := mdparse.Lines(text)
	masked := fenceMask(lines)
	for i, line := range lines {
		if masked[i] {
			continue
		}
		if m := baseCommitRe.FindStringSubmatch(strings.TrimSpace(line)); len(m) > 1 {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

func parseMarkdownAcceptance(text string) []string {
	lines := mdparse.Lines(text)
	masked := fenceMask(lines)
	var out []string
	for i, line := range lines {
		if masked[i] {
			continue
		}
		if m := checkboxItemRe.FindStringSubmatch(strings.TrimSpace(line)); len(m) > 1 {
			if item := strings.TrimSpace(m[1]); item != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

func parseMarkdownScope(text string) []string {
	if items := collectHeadingList(text, "scope", "escopo"); len(items) > 0 {
		return items
	}
	return collectLabelList(text, "scope", "escopo")
}

func parseMarkdownForbidden(text string) []string {
	if items := collectHeadingList(text, "forbidden", "proibido"); len(items) > 0 {
		return items
	}
	return collectLabelList(text, "forbidden", "proibido")
}

type headingScanState struct {
	inSection    bool
	sectionLevel int
	tableCol     int
	targets      map[string]bool
}

func (st *headingScanState) onHeading(level int, title string) (stop bool) {
	st.tableCol = -1
	if st.inSection {
		return level <= st.sectionLevel || isCompetingHeading(title, st.targets)
	}
	if headingMatchesTargets(title, st.targets) {
		st.inSection = true
		st.sectionLevel = level
	}
	return false
}

func collectHeadingList(text string, names ...string) []string {
	lines := mdparse.Lines(text)
	masked := fenceMask(lines)
	st := headingScanState{tableCol: -1, targets: headingTargetSet(names)}
	var items []string

	for i := 0; i < len(lines); i++ {
		if masked[i] {
			st.tableCol = -1
			continue
		}
		if level, title, ok := parseATXHeading(lines[i]); ok {
			if st.onHeading(level, title) {
				break
			}
			continue
		}
		if !st.inSection {
			continue
		}
		var stop bool
		items, st.tableCol, i, stop = collectSectionLine(lines, masked, i, st.tableCol, st.targets, items)
		if stop {
			break
		}
	}
	return items
}

func collectSectionLine(
	lines []string,
	masked []bool,
	idx, tableCol int,
	targets map[string]bool,
	items []string,
) (out []string, nextTableCol, nextIdx int, stop bool) {
	trimmed := strings.TrimSpace(lines[idx])
	if trimmed == "" {
		return items, -1, idx, false
	}
	if isCompetingLabel(trimmed, targets) {
		return items, -1, idx, true
	}
	if tableCol >= 0 {
		if cells, ok := parseTableRow(trimmed); ok {
			if tableCol < len(cells) {
				items = append(items, parseTableCellItems(cells[tableCol])...)
			}
			return items, tableCol, idx, false
		}
		tableCol = -1
	}
	if idx+1 < len(lines) && !masked[idx+1] {
		if col, ok := matchTableHeader(trimmed, strings.TrimSpace(lines[idx+1])); ok {
			return items, col, idx + 1, false
		}
	}
	if listItems, ok := parseListItems(trimmed); ok {
		items = append(items, listItems...)
	}
	return items, tableCol, idx, false
}

func collectLabelList(text string, names ...string) []string {
	labelRe := regexp.MustCompile(`(?i)^(?:` + strings.Join(names, "|") + `)\s*:\s*(.*)$`)
	lines := mdparse.Lines(text)
	masked := fenceMask(lines)
	for i, line := range lines {
		if masked[i] {
			continue
		}
		m := labelRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		return collectLabelItems(lines, masked, i, strings.TrimSpace(m[1]))
	}
	return nil
}

func parseLabelInlineRest(rest string) []string {
	if rest == "" {
		return nil
	}
	if listItems, ok := parseListItems(rest); ok {
		return listItems
	}
	return splitList(rest)
}

func collectLabelItems(lines []string, masked []bool, startIdx int, rest string) []string {
	items := parseLabelInlineRest(rest)
	blankStreak := 0
	for j := startIdx + 1; j < len(lines) && !masked[j]; j++ {
		trimmed := strings.TrimSpace(lines[j])
		if trimmed == "" {
			blankStreak++
			if blankStreak > 1 && len(items) > 0 {
				break
			}
			continue
		}
		blankStreak = 0
		listItems, ok := parseListItems(trimmed)
		if !ok {
			break
		}
		items = append(items, listItems...)
	}
	return items
}

func fenceMask(lines []string) []bool {
	out := make([]bool, len(lines))
	var fenceCh byte
	fenceLen := 0
	for i, line := range lines {
		ch, n, rest := detectFence(line)
		switch {
		case fenceLen == 0 && n > 0:
			fenceCh, fenceLen = ch, n
			out[i] = true
		case fenceLen > 0:
			out[i] = true
			if ch == fenceCh && n >= fenceLen && strings.TrimSpace(rest) == "" {
				fenceLen = 0
			}
		}
	}
	return out
}

func detectFence(line string) (ch byte, n int, rest string) {
	t := line
	for i := 0; i < 3 && strings.HasPrefix(t, " "); i++ {
		t = t[1:]
	}
	if t == "" || (t[0] != '`' && t[0] != '~') {
		return 0, 0, ""
	}
	c := t[0]
	for n < len(t) && t[n] == c {
		n++
	}
	if n < 3 {
		return 0, 0, ""
	}
	rest = t[n:]
	if c == '`' && strings.Contains(rest, "`") {
		return 0, 0, ""
	}
	return c, n, rest
}

func parseATXHeading(line string) (level int, title string, ok bool) {
	t := line
	for i := 0; i < 3 && strings.HasPrefix(t, " "); i++ {
		t = t[1:]
	}
	for level < len(t) && t[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level == len(t) || (t[level] != ' ' && t[level] != '\t') {
		return 0, "", false
	}
	title = strings.TrimSpace(t[level:])
	if j := strings.TrimRight(title, "#"); j != title && (j == "" || strings.HasSuffix(j, " ") || strings.HasSuffix(j, "\t")) {
		title = strings.TrimSpace(j)
	}
	if title == "" {
		return 0, "", false
	}
	return level, title, true
}

func headingTargetSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names)+2)
	for _, n := range names {
		norm := mdparse.NormalizeForSearch(strings.TrimSpace(n))
		if norm == "" {
			continue
		}
		set[norm] = true
		if norm == "proibido" {
			set["proibidos"] = true
			set["proibicoes"] = true
		}
	}
	return set
}

func headingWords(title string) []string {
	norm := mdparse.NormalizeForSearch(title)
	return strings.FieldsFunc(norm, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

var excludedHeadingWords = map[string]bool{
	"out": true, "fora": true, "excluded": true, "excluido": true,
	"excluidos": true, "forbidden": true, "proibido": true, "proibidos": true,
}

func hasExcludedHeadingWord(words []string, targets map[string]bool) bool {
	for _, w := range words {
		if !targets[w] && excludedHeadingWords[w] {
			return true
		}
	}
	return false
}

func headingMatchesTargets(title string, targets map[string]bool) bool {
	words := headingWords(title)
	if len(words) == 0 || hasExcludedHeadingWord(words, targets) {
		return false
	}
	if targets[words[0]] {
		return true
	}
	idx := -1
	for i := 1; i < len(words); i++ {
		if targets[words[i]] {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	for _, w := range words[:idx] {
		if !allowedHeadingPrefixWords[w] {
			return false
		}
	}
	return true
}

func isCompetingHeading(title string, targets map[string]bool) bool {
	words := headingWords(title)
	if len(words) == 0 {
		return false
	}
	if headingMatchesTargets(title, targets) {
		return false
	}
	for _, w := range words {
		switch w {
		case "forbidden", "proibido", "proibidos", "out", "fora", "non", "excluded", "excluido", "acceptance", "aceite", "notes", "notas":
			return true
		}
	}
	return false
}

func isCompetingLabel(trimmed string, targets map[string]bool) bool {
	colon := strings.IndexByte(trimmed, ':')
	if colon <= 0 {
		return false
	}
	head := mdparse.NormalizeForSearch(strings.TrimSpace(trimmed[:colon]))
	if targets[head] {
		return false
	}
	switch head {
	case "forbidden", "proibido", "proibidos", "scope", "escopo",
		"out of scope", "fora do escopo", "acceptance", "aceite", "criterios de aceite":
		return true
	default:
		return false
	}
}

func matchTableHeader(headerLine, sepLine string) (int, bool) {
	headers, ok := parseTableRow(headerLine)
	if !ok {
		return -1, false
	}
	seps, ok := parseTableRow(sepLine)
	if !ok || len(seps) != len(headers) {
		return -1, false
	}
	for _, s := range seps {
		if !tableSepCellRe.MatchString(strings.TrimSpace(s)) {
			return -1, false
		}
	}
	for i, h := range headers {
		words := headingWords(h)
		if len(words) > 0 && tablePathHeaders[words[0]] {
			return i, true
		}
	}
	return -1, false
}

func parseTableRow(line string) ([]string, bool) {
	if !strings.Contains(line, "|") {
		return nil, false
	}
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	parts := strings.Split(s, "|")
	if len(parts) < 2 {
		return nil, false
	}
	return parts, true
}

func parseTableCellItems(cell string) []string {
	cell = strings.TrimSpace(cell)
	if cell == "" {
		return nil
	}
	return parseRawScopeItems(cell)
}

func parseListItems(line string) ([]string, bool) {
	trimmed := strings.TrimSpace(line)
	if checkboxItemRe.MatchString(trimmed) {
		return nil, false
	}
	m := listItemRe.FindStringSubmatch(trimmed)
	if m == nil {
		return nil, false
	}
	return parseRawScopeItems(m[1]), true
}

func parseRawScopeItems(raw string) []string {
	prefix := stripScopeNote(raw)
	if ticks := extractBacktickItems(prefix); len(ticks) > 0 {
		return ticks
	}
	if shouldSplitMultiItem(prefix) {
		return splitList(prefix)
	}
	if item := cleanScopePath(prefix); item != "" {
		return []string{item}
	}
	return nil
}

func stripScopeNote(s string) string {
	s = strings.TrimSpace(s)
	for _, sep := range []string{" — ", " – ", "—", "–", " - "} {
		if idx := strings.Index(s, sep); idx >= 0 {
			s = strings.TrimSpace(s[:idx])
		}
	}
	if !strings.Contains(s, "`") {
		if idx := strings.Index(s, ": "); idx > 0 {
			s = strings.TrimSpace(s[:idx])
		}
		if idx := strings.Index(s, " ("); idx > 0 && strings.HasSuffix(s, ")") {
			s = strings.TrimSpace(s[:idx])
		}
	}
	return s
}

func extractBacktickItems(s string) []string {
	locs := inlineTickRe.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return nil
	}
	first := trimScopeToken(s[locs[0][2]:locs[0][3]])
	if first == "" {
		return nil
	}
	if len(locs) == 1 {
		return []string{first}
	}
	out := []string{first}
	for i := 1; i < len(locs); i++ {
		between := s[locs[i-1][1]:locs[i][0]]
		if !isConnectorGap(between) {
			return out
		}
		if item := trimScopeToken(s[locs[i][2]:locs[i][3]]); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func isConnectorGap(gap string) bool {
	for _, tok := range splitSepRe.Split(strings.TrimSpace(gap), -1) {
		t := strings.ToLower(strings.Trim(tok, ".,;:&"))
		if t == "" || t == "e" || t == "and" {
			continue
		}
		return false
	}
	return true
}

func shouldSplitMultiItem(s string) bool {
	if strings.ContainsAny(s, ",;") {
		return true
	}
	fields := strings.Fields(s)
	if len(fields) < 3 {
		return false
	}
	hasConnector := false
	for _, f := range fields {
		low := strings.ToLower(strings.TrimRight(f, ".,;:"))
		if low == "e" || low == "and" {
			hasConnector = true
			continue
		}
		if !looksLikePathToken(f) {
			return false
		}
	}
	return hasConnector
}

func looksLikePathToken(s string) bool {
	s = trimScopeToken(s)
	return strings.ContainsAny(s, "/.*")
}

func cleanScopePath(s string) string {
	prefix := stripScopeNote(s)
	if ticks := extractBacktickItems(prefix); len(ticks) > 0 {
		return ticks[0]
	}
	return trimScopeToken(prefix)
}

func trimScopeToken(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, ".,;:")
	s = strings.Trim(strings.TrimSpace(s), "\"'`")
	s = strings.TrimRight(s, ".,;:")
	low := strings.ToLower(s)
	if low == "" || low == "e" || low == "and" {
		return ""
	}
	return s
}

func splitList(s string) []string {
	prefix := stripScopeNote(s)
	if ticks := extractBacktickItems(prefix); len(ticks) > 0 && onlyBackticksAndSeparators(prefix) {
		return ticks
	}
	parts := splitSepRe.Split(strings.TrimSpace(prefix), -1)
	var out []string
	for _, p := range parts {
		p = cleanScopePath(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func onlyBackticksAndSeparators(s string) bool {
	stripped := inlineTickRe.ReplaceAllString(s, " ")
	return isConnectorGap(stripped)
}
