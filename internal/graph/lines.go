package graph

import (
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/mdparse"
)

type blockStyle int

const (
	blockBrace blockStyle = iota
	blockIndent
	blockRuby
)

type namedRange struct {
	name      string
	startLine int
	endLine   int
}

// lineIndex maps byte offsets inside a source string to 1-based line numbers.
type lineIndex struct {
	starts []int // byte offset of the start of each 1-based line (index 0 = line 1)
	lines  []string
}

func newLineIndex(src string) *lineIndex {
	if src == "" {
		return &lineIndex{}
	}
	starts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' && i+1 < len(src) {
			starts = append(starts, i+1)
		}
	}
	trimmed := strings.TrimSuffix(src, "\n")
	rawLines := strings.Split(trimmed, "\n")
	for i, l := range rawLines {
		rawLines[i] = strings.TrimSuffix(l, "\r")
	}
	return &lineIndex{starts: starts, lines: rawLines}
}

func (li *lineIndex) totalLines() int {
	return len(li.lines)
}

// lineAt returns the 1-based line number containing byte offset off.
func (li *lineIndex) lineAt(off int) int {
	if len(li.starts) == 0 {
		return 0
	}
	if off < 0 {
		return 1
	}
	i := sort.Search(len(li.starts), func(k int) bool { return li.starts[k] > off })
	if i == 0 {
		return 1
	}
	if i > len(li.lines) {
		return len(li.lines)
	}
	return i
}

// trimEndLine moves endLine upward past blank lines and single-line comments,
// never going below startLine.
func (li *lineIndex) trimEndLine(startLine, endLine int, commentPrefix string) int {
	if endLine > len(li.lines) {
		endLine = len(li.lines)
	}
	for endLine > startLine {
		t := strings.TrimSpace(li.lines[endLine-1])
		if t == "" || (commentPrefix != "" && strings.HasPrefix(t, commentPrefix)) {
			endLine--
			continue
		}
		break
	}
	if endLine < startLine {
		return startLine
	}
	return endLine
}

// sectionRanges computes 1-based inclusive [start, end] line ranges for
// ordered headings: each section runs through the line before the next heading
// with level <= its own level (or totalLines if none).
func sectionRanges(starts, levels []int, totalLines int) [][2]int {
	if len(starts) == 0 {
		return nil
	}
	out := make([][2]int, len(starts))
	for i, start := range starts {
		end := totalLines
		for j := i + 1; j < len(starts); j++ {
			if levels[j] <= levels[i] {
				end = starts[j] - 1
				break
			}
		}
		if end < start {
			end = start
		}
		out[i] = [2]int{start, end}
	}
	return out
}

// markdownSectionRanges computes 1-based inclusive [start, end] line ranges
// for Markdown/vault headings.
func markdownSectionRanges(headings []mdparse.Heading, totalLines int) [][2]int {
	starts := make([]int, len(headings))
	levels := make([]int, len(headings))
	for i, h := range headings {
		starts[i], levels[i] = h.Line, h.Level
	}
	return sectionRanges(starts, levels, totalLines)
}

// htmlSectionRanges computes 1-based inclusive [start, end] line ranges for
// regex matches of reHTMLHeading.
func htmlSectionRanges(src string, matches [][]int) [][2]int {
	if len(matches) == 0 {
		return nil
	}
	li := newLineIndex(src)
	starts := make([]int, len(matches))
	levels := make([]int, len(matches))
	for i, m := range matches {
		lvl, _ := strconv.Atoi(src[m[2]:m[3]])
		if lvl <= 0 {
			lvl = 1
		}
		starts[i], levels[i] = li.lineAt(m[0]), lvl
	}
	return sectionRanges(starts, levels, li.totalLines())
}

// collectRegexRanges extracts unique named declarations from src across res
// in order, delegating end-line calculation to endFn.
func collectRegexRanges(src string, res []*regexp.Regexp, endFn func(li *lineIndex, m []int, startLine int) int) []namedRange {
	li := newLineIndex(src)
	seen := map[string]bool{}
	var out []namedRange
	for _, re := range res {
		if re == nil {
			continue
		}
		for _, m := range re.FindAllStringSubmatchIndex(src, -1) {
			if len(m) < 4 || m[2] < 0 || m[3] <= m[2] {
				continue
			}
			name := src[m[2]:m[3]]
			if seen[name] {
				continue
			}
			seen[name] = true
			startLine := li.lineAt(m[2])
			out = append(out, namedRange{name: name, startLine: startLine, endLine: endFn(li, m, startLine)})
		}
	}
	return out
}

// regexNodeRanges extracts unique named declarations with 1-based inclusive
// start/end line ranges from src using res in order.
func regexNodeRanges(src string, res []*regexp.Regexp, style blockStyle) []namedRange {
	return collectRegexRanges(src, res, func(li *lineIndex, m []int, startLine int) int {
		return declarationEndLine(src, li, m[0], m[1], startLine, style)
	})
}

func declarationEndLine(src string, li *lineIndex, matchStart, matchEnd, startLine int, style blockStyle) int {
	switch style {
	case blockIndent:
		return indentBlockEndLine(li, startLine, "#")
	case blockRuby:
		return rubyBlockEndLine(li, startLine)
	default:
		return braceBlockEndLine(src, li, matchStart, matchEnd, startLine)
	}
}

// braceBlockEndLine scans from matchStart/matchEnd for a brace-delimited body
// and returns the 1-based line of its matching '}'. A ';' before '{' ends an
// abstract/prototype declaration on that line; an unclosed or missing brace
// falls back safely to startLine (or EOF if opened).
func braceBlockEndLine(src string, li *lineIndex, matchStart, matchEnd, startLine int) int {
	openPos := strings.LastIndexByte(src[matchStart:matchEnd], '{')
	var i int
	if openPos >= 0 {
		i = matchStart + openPos
	} else {
		i = matchEnd
		for i < len(src) {
			if next, skipped := skipCodeTrivia(src, i); skipped {
				i = next
				continue
			}
			switch src[i] {
			case '{':
				goto matchedOpen
			case ';':
				return li.lineAt(i)
			}
			i++
		}
		return startLine
	}
matchedOpen:
	depth := 0
	for i < len(src) {
		if next, skipped := skipCodeTrivia(src, i); skipped {
			i = next
			continue
		}
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return max(startLine, li.lineAt(i))
			}
		}
		i++
	}
	return max(startLine, li.totalLines())
}

// skipCodeTrivia advances past // comments, /* */ comments, and quoted literals
// so braces inside them do not throw off braceBlockEndLine.
func skipCodeTrivia(src string, i int) (int, bool) {
	c := src[i]
	if c == '/' && i+1 < len(src) {
		switch src[i+1] {
		case '/':
			return skipLineComment(src, i+2), true
		case '*':
			return skipBlockComment(src, i+2), true
		}
	}
	if c == '"' || c == '\'' || c == '`' {
		return skipQuotedLiteral(src, i, c), true
	}
	return i, false
}

func skipLineComment(src string, i int) int {
	for i < len(src) && src[i] != '\n' {
		i++
	}
	return i
}

func skipBlockComment(src string, i int) int {
	for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
		i++
	}
	if i+1 < len(src) {
		return i + 2
	}
	return len(src)
}

func skipQuotedLiteral(src string, i int, quote byte) int {
	for j := i + 1; j < len(src); j++ {
		if src[j] == '\\' && quote != '`' && j+1 < len(src) {
			j++
			continue
		}
		if src[j] == quote {
			return j + 1
		}
	}
	return len(src)
}

// indentBlockEndLine finds the 1-based end line of an indentation-delimited
// block starting at startLine (e.g. Python def/class), trimming trailing blank
// and comment lines.
func indentBlockEndLine(li *lineIndex, startLine int, commentPrefix string) int {
	if startLine < 1 || startLine > len(li.lines) {
		return startLine
	}
	baseIndent := pyLeadingIndent(li.lines[startLine-1])
	end := len(li.lines)
	for lineNo := startLine + 1; lineNo <= len(li.lines); lineNo++ {
		line := li.lines[lineNo-1]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || (commentPrefix != "" && strings.HasPrefix(trimmed, commentPrefix)) {
			continue
		}
		if pyLeadingIndent(line) <= baseIndent {
			end = lineNo - 1
			break
		}
	}
	return li.trimEndLine(startLine, end, commentPrefix)
}

var (
	reRubyOpen = mustRE(`^\s*(?:def|class|module|if|unless|case|begin|while|until|for)\b`)
	reRubyDo   = mustRE(`\bdo(?:\s*\|[^|]*\|)?\s*(?:#.*)?$`)
	reRubyEnd  = mustRE(`^\s*end\b`)
)

// rubyBlockEndLine finds the matching `end` line for a Ruby def/class/module
// starting at startLine, falling back to startLine on one-liners or EOF.
func rubyBlockEndLine(li *lineIndex, startLine int) int {
	if startLine < 1 || startLine > len(li.lines) {
		return startLine
	}
	first := li.lines[startLine-1]
	if strings.Contains(first, "; end") || reRubyEnd.MatchString(first) {
		return startLine
	}
	depth := 1
	for lineNo := startLine + 1; lineNo <= len(li.lines); lineNo++ {
		line := li.lines[lineNo-1]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if reRubyEnd.MatchString(line) {
			depth--
			if depth == 0 {
				return lineNo
			}
			continue
		}
		if reRubyOpen.MatchString(line) || reRubyDo.MatchString(line) {
			depth++
		}
	}
	return max(startLine, li.totalLines())
}

func appendNamedNodesWithRanges(
	nodes []Node,
	edges []Edge,
	fileID, modName, relPath string,
	items []namedRange,
	nodeType NodeType,
	idPrefix string,
	conf float64,
) ([]Node, []Edge) {
	slash := filepath.ToSlash(relPath)
	for _, item := range items {
		id := idPrefix + ":" + modName + "." + item.name
		nodes = append(nodes, Node{
			ID: id, Type: nodeType, Path: slash,
			StartLine: item.startLine, EndLine: item.endLine,
			Title: item.name, Package: modName, Source: "extracted", Confidence: conf,
		})
		edges = append(edges, Edge{
			SourceID: fileID, TargetID: id, Type: EdgeDefines, Source: "extracted", Confidence: conf,
		})
	}
	return nodes, edges
}
