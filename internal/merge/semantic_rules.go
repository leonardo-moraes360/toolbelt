package merge

import (
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

type parsedImport struct {
	stmt     string
	sortKey  string
	bindings []string
}

type langImportSpec struct {
	rule            string
	requireTopLevel bool
	parse           func(stmt string) (parsedImport, bool)
}

var (
	reJSIdent      = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
	reJSNamedItem  = regexp.MustCompile(`^(?:type\s+)?([A-Za-z_$][A-Za-z0-9_$]*)(?:\s+as\s+([A-Za-z_$][A-Za-z0-9_$]*))?$`)
	reJSNsClause   = regexp.MustCompile(`^\*\s+as\s+([A-Za-z_$][A-Za-z0-9_$]*)$`)
	reJSModuleSpec = regexp.MustCompile(`^(?:"([^"\r\n]+)"|'([^'\r\n]+)')$`)

	rePyImportLine = regexp.MustCompile(`^import\s+(.+)$`)
	rePyFromLine   = regexp.MustCompile(`^from\s+(\.+[A-Za-z0-9_.]*|[A-Za-z_][A-Za-z0-9_.]*)\s+import\s+(.+)$`)
	rePyModItem    = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.]*)(?:\s+as\s+([A-Za-z_][A-Za-z0-9_]*))?$`)
	rePyNameItem   = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(?:\s+as\s+([A-Za-z_][A-Za-z0-9_]*))?$`)

	reRustUseLine  = regexp.MustCompile(`^(?:pub(?:\([A-Za-z0-9_:]+\))?\s+)?use\s+(.+);$`)
	reRustIdent    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reRustPathItem = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(?:\s+as\s+([A-Za-z_][A-Za-z0-9_]*))?$`)
)

func langImportSpecFor(filePath string) (langImportSpec, bool) {
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return langImportSpec{rule: ruleJSImports, parse: parseJSImport}, true
	case ".py", ".pyi":
		return langImportSpec{rule: rulePyImports, requireTopLevel: true, parse: parsePyImport}, true
	case ".rs":
		return langImportSpec{rule: ruleRustImports, parse: parseRustImport}, true
	default:
		return langImportSpec{}, false
	}
}

// langImports deterministically merges single-line import blocks for JS/TS,
// Python and Rust (dedupe + stable sort, preserving exact syntax) and fails
// closed on comments, blank lines, multi-line statements, side-effect/glob
// imports or conflicting local bindings.
func (st *fileState) langImports(rg *region) (lines []string, rule string, ok bool) {
	spec, found := langImportSpecFor(st.path)
	if !found {
		return nil, "", false
	}
	if len(rg.Ours) == 0 && len(rg.Theirs) == 0 {
		return nil, "", false
	}
	indent, ok := uniformIndent(rg, spec.requireTopLevel)
	if !ok {
		return nil, "", false
	}
	parsed := map[string]parsedImport{}
	for _, side := range [][]string{rg.Base, rg.Ours, rg.Theirs} {
		for _, raw := range side {
			stmt := strings.TrimSpace(strings.TrimRight(raw, "\r\n"))
			if stmt == "" {
				return nil, "", false
			}
			p, valid := spec.parse(stmt)
			if !valid {
				return nil, "", false
			}
			parsed[stmt] = p
		}
	}
	kept := mergeStatementSet(rg)
	if hasConflictingBindings(kept, parsed) {
		return nil, "", false
	}
	sort.Slice(kept, func(i, j int) bool {
		pi, pj := parsed[kept[i]], parsed[kept[j]]
		if pi.sortKey != pj.sortKey {
			return pi.sortKey < pj.sortKey
		}
		return pi.stmt < pj.stmt
	})
	eol := detectRegionEOL(rg)
	out := make([]string, len(kept))
	for i, k := range kept {
		out[i] = indent + k + eol
	}
	return out, spec.rule, true
}

// uniformIndent verifies that every line across base/ours/theirs shares the
// exact same leading whitespace (and is empty when requireTopLevel is true).
func uniformIndent(rg *region, requireTopLevel bool) (string, bool) {
	indent := ""
	set := false
	for _, side := range [][]string{rg.Base, rg.Ours, rg.Theirs} {
		for _, raw := range side {
			line := strings.TrimRight(raw, "\r\n")
			if strings.TrimSpace(line) == "" {
				return "", false
			}
			lead := leadingIndent(line)
			if requireTopLevel && lead != "" {
				return "", false
			}
			if !set {
				indent, set = lead, true
			} else if lead != indent {
				return "", false
			}
		}
	}
	return indent, set
}

func leadingIndent(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func mergeStatementSet(rg *region) []string {
	keep := map[string]bool{}
	for _, side := range [][]string{rg.Ours, rg.Theirs} {
		for _, l := range side {
			keep[importKey(l)] = true
		}
	}
	for _, side := range [][]string{rg.Ours, rg.Theirs} {
		have := map[string]bool{}
		for _, l := range side {
			have[importKey(l)] = true
		}
		for _, b := range rg.Base {
			if !have[importKey(b)] {
				delete(keep, importKey(b))
			}
		}
	}
	out := make([]string, 0, len(keep))
	for k := range keep {
		out = append(out, k)
	}
	return out
}

func hasConflictingBindings(kept []string, parsed map[string]parsedImport) bool {
	seen := map[string]string{}
	for _, stmt := range kept {
		for _, b := range parsed[stmt].bindings {
			if prev, dup := seen[b]; dup && prev != stmt {
				return true
			}
			seen[b] = stmt
		}
	}
	return false
}

func detectRegionEOL(rg *region) string {
	for _, side := range [][]string{rg.Ours, rg.Theirs, rg.Base} {
		for _, l := range side {
			if strings.HasSuffix(l, "\r\n") {
				return "\r\n"
			}
		}
	}
	return "\n"
}

func parseJSImport(stmt string) (parsedImport, bool) {
	if strings.Contains(stmt, "//") || strings.Contains(stmt, "/*") || strings.Contains(stmt, "*/") || strings.Contains(stmt, `\`) {
		return parsedImport{}, false
	}
	body := strings.TrimSpace(strings.TrimSuffix(stmt, ";"))
	if strings.Contains(body, ";") {
		return parsedImport{}, false
	}
	rest, ok := cutKeywordPrefix(body, "import")
	if !ok {
		return parsedImport{}, false
	}
	if afterType, isType := cutKeywordPrefix(rest, "type"); isType {
		rest = afterType
	}
	fromIdx := strings.LastIndex(rest, " from ")
	if fromIdx <= 0 {
		return parsedImport{}, false
	}
	clause := strings.TrimSpace(rest[:fromIdx])
	modLit := strings.TrimSpace(rest[fromIdx+len(" from "):])
	m := reJSModuleSpec.FindStringSubmatch(modLit)
	if len(m) != 3 {
		return parsedImport{}, false
	}
	modPath := m[1]
	if modPath == "" {
		modPath = m[2]
	}
	bindings, ok := parseJSImportClause(clause)
	if !ok {
		return parsedImport{}, false
	}
	return parsedImport{stmt: stmt, sortKey: modPath, bindings: bindings}, true
}

func cutKeywordPrefix(s, kw string) (string, bool) {
	if !strings.HasPrefix(s, kw) || len(s) <= len(kw) {
		return "", false
	}
	next := s[len(kw)]
	if next != ' ' && next != '\t' {
		return "", false
	}
	return strings.TrimSpace(s[len(kw)+1:]), true
}

func parseJSImportClause(clause string) ([]string, bool) {
	if clause == "" {
		return nil, false
	}
	if strings.HasPrefix(clause, "{") {
		return parseJSNamedList(clause)
	}
	if m := reJSNsClause.FindStringSubmatch(clause); len(m) == 2 {
		return []string{m[1]}, true
	}
	if reJSIdent.MatchString(clause) {
		return []string{clause}, true
	}
	first, rest, hasComma := strings.Cut(clause, ",")
	if !hasComma {
		return nil, false
	}
	def := strings.TrimSpace(first)
	if !reJSIdent.MatchString(def) {
		return nil, false
	}
	rest = strings.TrimSpace(rest)
	var extra []string
	var ok bool
	if strings.HasPrefix(rest, "{") {
		extra, ok = parseJSNamedList(rest)
	} else if m := reJSNsClause.FindStringSubmatch(rest); len(m) == 2 {
		extra, ok = []string{m[1]}, true
	}
	if !ok {
		return nil, false
	}
	return append([]string{def}, extra...), true
}

func parseJSNamedList(s string) ([]string, bool) {
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, false
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" || strings.ContainsAny(inner, "{}") {
		return nil, false
	}
	parts := strings.Split(inner, ",")
	var bindings []string
	for i, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			if i == len(parts)-1 {
				continue // allow trailing comma
			}
			return nil, false
		}
		m := reJSNamedItem.FindStringSubmatch(item)
		if len(m) != 3 {
			return nil, false
		}
		if m[2] != "" {
			bindings = append(bindings, m[2])
		} else {
			bindings = append(bindings, m[1])
		}
	}
	return bindings, len(bindings) > 0
}

func parsePyImport(stmt string) (parsedImport, bool) {
	if strings.ContainsAny(stmt, `#\();*`) {
		return parsedImport{}, false
	}
	if m := rePyImportLine.FindStringSubmatch(stmt); len(m) == 2 {
		parts := strings.Split(m[1], ",")
		var bindings []string
		firstMod := ""
		for _, part := range parts {
			item := strings.TrimSpace(part)
			im := rePyModItem.FindStringSubmatch(item)
			if len(im) != 3 {
				return parsedImport{}, false
			}
			if firstMod == "" {
				firstMod = im[1]
			}
			switch {
			case im[2] != "":
				bindings = append(bindings, im[2])
			case !strings.Contains(im[1], "."):
				bindings = append(bindings, im[1])
			}
		}
		return parsedImport{stmt: stmt, sortKey: "0\x00" + firstMod, bindings: bindings}, firstMod != ""
	}
	if m := rePyFromLine.FindStringSubmatch(stmt); len(m) == 3 {
		mod := m[1]
		if mod == "__future__" {
			return parsedImport{}, false
		}
		parts := strings.Split(m[2], ",")
		var bindings []string
		for _, part := range parts {
			item := strings.TrimSpace(part)
			im := rePyNameItem.FindStringSubmatch(item)
			if len(im) != 3 {
				return parsedImport{}, false
			}
			if im[2] != "" {
				bindings = append(bindings, im[2])
			} else {
				bindings = append(bindings, im[1])
			}
		}
		return parsedImport{stmt: stmt, sortKey: "1\x00" + mod, bindings: bindings}, len(bindings) > 0
	}
	return parsedImport{}, false
}

func parseRustImport(stmt string) (parsedImport, bool) {
	if strings.Contains(stmt, "//") || strings.Contains(stmt, "/*") || strings.Contains(stmt, "*/") || strings.ContainsAny(stmt, "#*") {
		return parsedImport{}, false
	}
	m := reRustUseLine.FindStringSubmatch(stmt)
	if len(m) != 2 {
		return parsedImport{}, false
	}
	usePath := strings.TrimSpace(m[1])
	if usePath == "" || strings.Contains(usePath, ";") {
		return parsedImport{}, false
	}
	bindings, ok := parseRustUsePath(usePath)
	if !ok {
		return parsedImport{}, false
	}
	return parsedImport{stmt: stmt, sortKey: usePath, bindings: bindings}, true
}

func parseRustUsePath(usePath string) ([]string, bool) {
	openIdx := strings.IndexByte(usePath, '{')
	if openIdx < 0 {
		if strings.IndexByte(usePath, '}') >= 0 {
			return nil, false
		}
		return parseRustSingleUse(usePath)
	}
	if !strings.HasSuffix(usePath, "}") || openIdx < 2 || !strings.HasSuffix(usePath[:openIdx], "::") {
		return nil, false
	}
	prefix := strings.TrimSuffix(usePath[:openIdx], "::")
	if !validRustPathPrefix(prefix) {
		return nil, false
	}
	inner := strings.TrimSpace(usePath[openIdx+1 : len(usePath)-1])
	if inner == "" || strings.ContainsAny(inner, "{}") {
		return nil, false
	}
	segs := strings.Split(prefix, "::")
	parentName := segs[len(segs)-1]
	parts := strings.Split(inner, ",")
	var bindings []string
	for i, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			if i == len(parts)-1 {
				continue
			}
			return nil, false
		}
		b, ok := parseRustGroupItem(item, parentName)
		if !ok {
			return nil, false
		}
		if b != "" {
			bindings = append(bindings, b)
		}
	}
	return bindings, true
}

func parseRustSingleUse(usePath string) ([]string, bool) {
	mainPath, alias, hasAlias := strings.Cut(usePath, " as ")
	mainPath = strings.TrimSpace(mainPath)
	if !validRustPathPrefix(mainPath) {
		return nil, false
	}
	if hasAlias {
		alias = strings.TrimSpace(alias)
		if !reRustIdent.MatchString(alias) {
			return nil, false
		}
		if alias == "_" {
			return nil, true
		}
		return []string{alias}, true
	}
	segs := strings.Split(mainPath, "::")
	last := segs[len(segs)-1]
	return []string{last}, true
}

func parseRustGroupItem(item, parentName string) (string, bool) {
	m := reRustPathItem.FindStringSubmatch(item)
	if len(m) != 3 {
		return "", false
	}
	if m[2] != "" {
		if m[2] == "_" {
			return "", true
		}
		return m[2], true
	}
	if m[1] == "self" {
		return parentName, true
	}
	return m[1], true
}

func validRustPathPrefix(p string) bool {
	p = strings.TrimPrefix(p, "::")
	if p == "" {
		return false
	}
	for _, seg := range strings.Split(p, "::") {
		if !reRustIdent.MatchString(seg) {
			return false
		}
	}
	return true
}

var defaultAppendOnlyBasenames = map[string]bool{
	"changelog.md": true,
	"changes.md":   true,
	"history.md":   true,
	"news.md":      true,
}

func isAppendOnlyPath(filePath string, configured []string) bool {
	rel := path.Clean(filepath.ToSlash(filePath))
	base := strings.ToLower(path.Base(rel))
	if defaultAppendOnlyBasenames[base] {
		return true
	}
	ext := strings.ToLower(path.Ext(base))
	if ext == ".jsonl" || ext == ".ndjson" {
		return true
	}
	for _, glob := range configured {
		if secrets.MatchGlob(glob, rel) {
			return true
		}
		if !strings.Contains(glob, "/") && secrets.MatchGlob(glob, path.Base(rel)) {
			return true
		}
	}
	return false
}

// appendBoth deterministically resolves pure append (or prepend) conflicts in
// append-only files (changelogs, JSONL logs, or user-configured append_only
// globs). If either side modified or removed existing base lines, it fails
// closed.
func (st *fileState) appendBoth(rg *region) ([]string, bool) {
	if !isAppendOnlyPath(st.path, st.appendOnly) {
		return nil, false
	}
	if len(rg.Ours) == 0 || len(rg.Theirs) == 0 {
		return nil, false
	}
	eol := detectRegionEOL(rg)
	if basePrefixMatch(rg.Base, rg.Ours) && basePrefixMatch(rg.Base, rg.Theirs) {
		oursAdded := rg.Ours[len(rg.Base):]
		theirsAdded := rg.Theirs[len(rg.Base):]
		if len(oursAdded) == 0 || len(theirsAdded) == 0 {
			return nil, false
		}
		out := append([]string{}, rg.Ours[:len(rg.Base)]...)
		out = appendLinesWithSep(out, oursAdded, eol)
		if !slices.Equal(oursAdded, theirsAdded) {
			out = appendLinesWithSep(out, theirsAdded, eol)
		}
		return out, true
	}
	if len(rg.Base) > 0 && baseSuffixMatch(rg.Base, rg.Ours) && baseSuffixMatch(rg.Base, rg.Theirs) {
		oursAdded := rg.Ours[:len(rg.Ours)-len(rg.Base)]
		theirsAdded := rg.Theirs[:len(rg.Theirs)-len(rg.Base)]
		if len(oursAdded) == 0 || len(theirsAdded) == 0 {
			return nil, false
		}
		out := append([]string{}, oursAdded...)
		if !slices.Equal(oursAdded, theirsAdded) {
			out = appendLinesWithSep(out, theirsAdded, eol)
		}
		out = appendLinesWithSep(out, rg.Base, eol)
		return out, true
	}
	return nil, false
}

func basePrefixMatch(base, side []string) bool {
	if len(side) < len(base) {
		return false
	}
	for i := range base {
		if side[i] == base[i] {
			continue
		}
		// Allow EOF base line without trailing newline when side kept the exact
		// same text and appended a newline before new lines.
		if i == len(base)-1 && !strings.HasSuffix(base[i], "\n") &&
			strings.TrimRight(side[i], "\r\n") == strings.TrimRight(base[i], "\r\n") {
			continue
		}
		return false
	}
	return true
}

func baseSuffixMatch(base, side []string) bool {
	if len(side) < len(base) {
		return false
	}
	off := len(side) - len(base)
	for i := range base {
		if side[off+i] != base[i] {
			return false
		}
	}
	return true
}

func appendLinesWithSep(dst, src []string, eol string) []string {
	if len(src) == 0 {
		return dst
	}
	if len(dst) > 0 && !strings.HasSuffix(dst[len(dst)-1], "\n") {
		dst = append([]string(nil), dst...)
		dst[len(dst)-1] += eol
	}
	return append(dst, src...)
}
