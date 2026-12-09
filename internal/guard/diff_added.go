package guard

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	envSkipRe    = regexp.MustCompile(`^tb:env-skip(?:$|[\s:])`)
)

type diffLineParser struct {
	added        map[string]map[int]bool
	currentFile  string
	inHunk       bool
	oldRemaining int
	newRemaining int
	newLine      int
}

// parseAddedLines parses a git unified diff (with any -U context size) and
// returns, for each destination file path (slash-normalized), the set of
// 1-based line numbers added in that file. Files present in the diff with no
// added lines (e.g. pure renames or deletion-only edits) map to an empty map.
func parseAddedLines(unifiedDiff string) map[string]map[int]bool {
	p := &diffLineParser{added: map[string]map[int]bool{}}
	for _, rawLine := range strings.Split(unifiedDiff, "\n") {
		if p.inHunk && p.consumeHunkLine(rawLine) {
			continue
		}
		p.consumeHeaderLine(strings.TrimSuffix(rawLine, "\r"))
	}
	return p.added
}

func (p *diffLineParser) consumeHunkLine(rawLine string) bool {
	if rawLine == "" {
		return true
	}
	switch rawLine[0] {
	case '+':
		if p.currentFile != "" {
			ensureFileAddedMap(p.added, p.currentFile)[p.newLine] = true
		}
		p.newLine++
		p.newRemaining--
	case '-':
		p.oldRemaining--
	case ' ':
		p.newLine++
		p.oldRemaining--
		p.newRemaining--
	case '\\':
		// "\ No newline at end of file" does not consume hunk lines.
		return true
	default:
		p.inHunk = false
		return false
	}
	if p.oldRemaining <= 0 && p.newRemaining <= 0 {
		p.inHunk = false
	}
	return true
}

func (p *diffLineParser) consumeHeaderLine(line string) {
	switch {
	case strings.HasPrefix(line, "diff --git "):
		p.currentFile = ""
		p.inHunk = false
	case strings.HasPrefix(line, "rename to "):
		path := filepath.ToSlash(unquoteGitPath(strings.TrimPrefix(line, "rename to ")))
		if path != "" {
			p.currentFile = path
			ensureFileAddedMap(p.added, p.currentFile)
		}
	case strings.HasPrefix(line, "+++ "):
		rawPath := strings.TrimPrefix(line, "+++ ")
		if i := strings.IndexByte(rawPath, '\t'); i >= 0 {
			rawPath = rawPath[:i]
		}
		if rawPath == "/dev/null" {
			p.currentFile = ""
			return
		}
		path := strings.TrimPrefix(unquoteGitPath(rawPath), "b/")
		if path != "" {
			p.currentFile = filepath.ToSlash(path)
			ensureFileAddedMap(p.added, p.currentFile)
		}
	case strings.HasPrefix(line, "@@ "):
		oldCount, newStart, newCount, ok := parseHunkHeader(line)
		if !ok {
			return
		}
		p.oldRemaining = oldCount
		p.newRemaining = newCount
		p.newLine = newStart
		p.inHunk = p.oldRemaining > 0 || p.newRemaining > 0
	}
}

func ensureFileAddedMap(added map[string]map[int]bool, path string) map[int]bool {
	m, ok := added[path]
	if !ok {
		m = map[int]bool{}
		added[path] = m
	}
	return m
}

func parseHunkHeader(line string) (oldCount, newStart, newCount int, ok bool) {
	m := hunkHeaderRe.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, 0, false
	}
	oldCount = 1
	if m[2] != "" {
		n, err := strconv.Atoi(m[2])
		if err != nil {
			return 0, 0, 0, false
		}
		oldCount = n
	}
	ns, err := strconv.Atoi(m[3])
	if err != nil {
		return 0, 0, 0, false
	}
	newCount = 1
	if m[4] != "" {
		n, err := strconv.Atoi(m[4])
		if err != nil {
			return 0, 0, 0, false
		}
		newCount = n
	}
	return oldCount, ns, newCount, true
}

var gitEscapeBytes = map[byte]byte{
	'\\': '\\',
	'"':  '"',
	'n':  '\n',
	'r':  '\r',
	't':  '\t',
	'a':  '\a',
	'b':  '\b',
	'f':  '\f',
	'v':  '\v',
}

// unquoteGitPath decodes git's C-style quoted path when present, returning the
// path verbatim otherwise.
func unquoteGitPath(s string) string {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	inner := s[1 : len(s)-1]
	var out []byte
	for i := 0; i < len(inner); i++ {
		if inner[i] != '\\' || i+1 >= len(inner) {
			out = append(out, inner[i])
			continue
		}
		i++
		if b, ok := gitEscapeBytes[inner[i]]; ok {
			out = append(out, b)
			continue
		}
		if b, n, ok := parseGitOctal(inner[i:]); ok {
			out = append(out, b)
			i += n - 1
			continue
		}
		out = append(out, inner[i])
	}
	return string(out)
}

func parseGitOctal(s string) (b byte, consumed int, ok bool) {
	if len(s) < 3 || s[0] < '0' || s[0] > '7' {
		return 0, 0, false
	}
	v, err := strconv.ParseUint(s[:3], 8, 8)
	if err != nil {
		return 0, 0, false
	}
	return byte(v), 3, true
}

// isEnvSkipComment reports whether a comment (e.g. "// tb:env-skip" or
// "// tb:env-skip: requires landlock") marks an environment-conditional skip.
func isEnvSkipComment(commentText string) bool {
	s := strings.TrimSpace(commentText)
	if !strings.HasPrefix(s, "//") {
		return false
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "//"))
	return envSkipRe.MatchString(s)
}

// jsLineComment returns the trailing // comment on a JS/TS source line,
// ignoring // inside string literals.
func jsLineComment(line string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if quote != 0 {
			switch ch {
			case '\\':
				escaped = true
			case quote:
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '/':
			if i+1 < len(line) && line[i+1] == '/' {
				return line[i:]
			}
		}
	}
	return ""
}

func hasJSEnvSkip(lines []string, idx int) bool {
	if isEnvSkipComment(jsLineComment(lines[idx])) {
		return true
	}
	if idx > 0 {
		prev := strings.TrimSpace(lines[idx-1])
		if strings.HasPrefix(prev, "//") && isEnvSkipComment(prev) {
			return true
		}
	}
	return false
}

// readWorktreeFile reads a regular file from the working tree without
// following symlinks or opening special files (FIFOs, sockets, devices).
func readWorktreeFile(repoRoot, rel string) (string, error) {
	abs := filepath.Join(repoRoot, filepath.FromSlash(rel))
	info, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", os.ErrInvalid
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
