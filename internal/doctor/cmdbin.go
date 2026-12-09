package doctor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
)

// shellBuiltins are POSIX sh builtins / keywords that do not resolve via PATH.
var shellBuiltins = map[string]bool{
	":": true, ".": true, "[": true, "[[": true, "alias": true, "bg": true,
	"break": true, "case": true, "cd": true, "continue": true, "do": true,
	"done": true, "echo": true, "elif": true, "else": true, "esac": true,
	"eval": true, "exit": true, "export": true, "false": true, "fg": true,
	"fi": true, "for": true, "function": true, "if": true, "in": true,
	"jobs": true, "local": true, "printf": true, "pwd": true, "read": true,
	"readonly": true, "return": true, "set": true, "shift": true, "test": true,
	"then": true, "trap": true, "true": true, "type": true, "ulimit": true,
	"umask": true, "unalias": true, "unset": true, "until": true, "wait": true,
	"while": true, "}": true,
}

// shellCommandPrefixes wrap another command that follows them in the same segment.
var shellCommandPrefixes = map[string]bool{
	"!": true, "{": true, "builtin": true, "command": true, "exec": true, "time": true,
}

// extractCommandBinaries returns the executable binary names referenced by a
// shell command string (handling &&, ||, ;, |, comments, subshells, redirections,
// leading VAR=val assignments, and env wrappers) without executing anything.
func extractCommandBinaries(cmdLine string) []string {
	segments := splitShellCommands(cmdLine)
	var bins []string
	seen := map[string]bool{}
	for _, seg := range segments {
		bin := firstBinaryToken(seg)
		if bin == "" || seen[bin] {
			continue
		}
		seen[bin] = true
		bins = append(bins, bin)
	}
	return bins
}

// splitShellCommands splits cmdLine on unquoted command separators (&&, ||,
// |, |&, ;, newlines, and subshell grouping parens) while preserving FD
// redirections (2>&1, >&2, <&0, &>/dev/null) and stripping shell comments.
func splitShellCommands(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	escaped := false
	substDepth := 0

	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, t)
		}
		cur.Reset()
	}

	for i := 0; i < len(s); i++ {
		b := s[i]
		if escaped || quote != 0 {
			cur.WriteByte(b)
			escaped, quote = advanceQuoteState(b, escaped, quote)
			continue
		}
		if b == '\\' {
			escaped = true
			cur.WriteByte(b)
			continue
		}
		if b == '\'' || b == '"' {
			quote = rune(b)
			cur.WriteByte(b)
			continue
		}
		if substDepth > 0 {
			substDepth = updateSubstDepth(b, substDepth)
			cur.WriteByte(b)
			continue
		}
		if b == '$' && i+1 < len(s) && s[i+1] == '(' {
			substDepth = 1
			cur.WriteString("$(")
			i++
			continue
		}
		if skip, end := matchShellComment(s, i); skip {
			flush()
			i = end
			continue
		}
		if sep, adv := matchCommandSeparator(s, i); sep {
			flush()
			i += adv
			continue
		}
		cur.WriteByte(b)
	}
	flush()
	return out
}

func updateSubstDepth(b byte, depth int) int {
	switch b {
	case '(':
		return depth + 1
	case ')':
		return depth - 1
	default:
		return depth
	}
}

func advanceQuoteState(b byte, escaped bool, quote rune) (nextEscaped bool, nextQuote rune) {
	if escaped {
		return false, quote
	}
	if b == '\\' && quote != '\'' {
		return true, quote
	}
	if rune(b) == quote {
		return false, 0
	}
	return false, quote
}

// matchShellComment detects an unquoted '#' starting a comment (at index 0 or
// after whitespace / separator) and returns the index of the terminating '\n'
// (or len(s)-1 at EOF).
func matchShellComment(s string, i int) (skip bool, end int) {
	if s[i] != '#' {
		return false, i
	}
	if i > 0 && !isCommentBoundary(s[i-1]) {
		return false, i
	}
	off := strings.IndexByte(s[i:], '\n')
	if off < 0 {
		return true, len(s) - 1
	}
	return true, i + off
}

func isCommentBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ';' || b == '(' || b == '|' || b == '&'
}

// matchCommandSeparator reports whether s[i] starts a command separator and
// how many extra bytes to consume beyond i. FD redirections (&>, >&, <&) and
// command substitution $( are not treated as separators.
func matchCommandSeparator(s string, i int) (sep bool, extra int) {
	switch s[i] {
	case ';', '\n', ')':
		return true, 0
	case '(':
		if i > 0 && s[i-1] == '$' {
			return false, 0
		}
		return true, 0
	case '|':
		if i+1 < len(s) && (s[i+1] == '|' || s[i+1] == '&') {
			return true, 1
		}
		return true, 0
	case '&':
		if isAmpersandRedirect(s, i) {
			return false, 0
		}
		if i+1 < len(s) && s[i+1] == '&' {
			return true, 1
		}
		return true, 0
	}
	return false, 0
}

func isAmpersandRedirect(s string, i int) bool {
	if i > 0 && (s[i-1] == '>' || s[i-1] == '<') {
		return true
	}
	return i+1 < len(s) && s[i+1] == '>'
}

func firstBinaryToken(segment string) string {
	tokens := shellFields(segment)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" || isEnvAssignment(tok) || shellCommandPrefixes[tok] {
			continue
		}
		if skip, next := skipRedirection(tokens, i); skip {
			i = next
			continue
		}
		if tok == "env" {
			i = skipEnvFlags(tokens, i)
			continue
		}
		if shellBuiltins[tok] || strings.HasPrefix(tok, "$") {
			return ""
		}
		return tok
	}
	return ""
}

// skipRedirection skips leading redirection tokens such as >out, 2>&1,
// &>/dev/null, or "> out" (consuming the target arg when standalone).
func skipRedirection(tokens []string, idx int) (skip bool, next int) {
	tok := tokens[idx]
	rest := strings.TrimLeft(tok, "0123456789")
	switch {
	case strings.HasPrefix(rest, "&>"):
		rest = rest[2:]
	case strings.HasPrefix(rest, ">") || strings.HasPrefix(rest, "<"):
		rest = strings.TrimLeft(rest, "><&")
	default:
		return false, idx
	}
	// Standalone operator like ">" or "2>" takes the next token as its target.
	if rest == "" && idx+1 < len(tokens) {
		return true, idx + 1
	}
	return true, idx
}

func skipEnvFlags(tokens []string, idx int) int {
	for i := idx + 1; i < len(tokens); i++ {
		t := tokens[i]
		if t == "--" {
			return i
		}
		if (t == "-u" || t == "-C" || t == "--unset" || t == "--chdir") && i+1 < len(tokens) {
			i++
			continue
		}
		if strings.HasPrefix(t, "-") || isEnvAssignment(t) {
			continue
		}
		return i - 1
	}
	return len(tokens)
}

func isEnvAssignment(tok string) bool {
	k, _, ok := strings.Cut(tok, "=")
	if !ok || k == "" {
		return false
	}
	for i, r := range k {
		if i == 0 && !(r == '_' || unicode.IsLetter(r)) {
			return false
		}
		if !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

func shellFields(s string) []string {
	var fields []string
	var cur strings.Builder
	var quote rune
	escaped := false
	substDepth := 0

	flush := func() {
		if cur.Len() > 0 {
			fields = append(fields, cur.String())
			cur.Reset()
		}
	}

	for i := 0; i < len(s); i++ {
		b := s[i]
		if escaped {
			cur.WriteByte(b)
			escaped = false
			continue
		}
		if b == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if rune(b) == quote {
				quote = 0
			} else {
				cur.WriteByte(b)
			}
			continue
		}
		if substDepth > 0 {
			substDepth = updateSubstDepth(b, substDepth)
			cur.WriteByte(b)
			continue
		}
		switch {
		case b == '\'' || b == '"':
			quote = rune(b)
		case b == '$' && i+1 < len(s) && s[i+1] == '(':
			substDepth = 1
			cur.WriteString("$(")
			i++
		case unicode.IsSpace(rune(b)):
			flush()
		default:
			cur.WriteByte(b)
		}
	}
	flush()
	return fields
}

// resolveBinary checks whether bin exists and is executable (using lookPath
// for bare names, or stat relative to baseDir for paths with a slash).
func resolveBinary(bin, baseDir string, lookPath func(string) (string, error)) (string, bool) {
	if strings.ContainsRune(bin, '/') || (filepath.Separator != '/' && strings.ContainsRune(bin, filepath.Separator)) {
		p := bin
		if !filepath.IsAbs(p) && baseDir != "" {
			p = filepath.Join(baseDir, p)
		}
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Mode().Perm()&0o111 == 0 {
			return "", false
		}
		return p, true
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	p, err := lookPath(bin)
	if err != nil {
		return "", false
	}
	return p, true
}
