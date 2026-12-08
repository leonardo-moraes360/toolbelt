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
	"break": true, "builtin": true, "case": true, "cd": true, "command": true,
	"continue": true, "do": true, "done": true, "echo": true, "elif": true,
	"else": true, "esac": true, "eval": true, "exec": true, "exit": true,
	"export": true, "false": true, "fg": true, "fi": true, "for": true,
	"function": true, "if": true, "in": true, "jobs": true, "local": true,
	"printf": true, "pwd": true, "read": true, "readonly": true, "return": true,
	"set": true, "shift": true, "test": true, "then": true, "time": true,
	"trap": true, "true": true, "type": true, "ulimit": true, "umask": true,
	"unalias": true, "unset": true, "until": true, "wait": true, "while": true,
	"!": true, "{": true, "}": true,
}

// extractCommandBinaries returns the executable binary names referenced by a
// shell command string (handling &&, ||, ;, |, leading VAR=val assignments, and
// env wrappers) without executing anything.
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

// splitShellCommands splits cmdLine on unquoted &&, ||, ;, |, and newlines.
func splitShellCommands(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	escaped := false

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
		switch b {
		case '\\':
			cur.WriteByte(b)
			escaped = true
		case '\'', '"':
			quote = rune(b)
			cur.WriteByte(b)
		case ';', '\n':
			flush()
		case '|', '&':
			if i+1 < len(s) && s[i+1] == b {
				i++
			}
			flush()
		default:
			cur.WriteByte(b)
		}
	}
	flush()
	return out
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

func firstBinaryToken(segment string) string {
	tokens := shellFields(segment)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" || isEnvAssignment(tok) {
			continue
		}
		if tok == "env" {
			i = skipEnvFlags(tokens, i)
			continue
		}
		if shellBuiltins[tok] {
			return ""
		}
		// Skip dynamic variable expansions like $GO or $(which go).
		if strings.HasPrefix(tok, "$") {
			return ""
		}
		return tok
	}
	return ""
}

func skipEnvFlags(tokens []string, idx int) int {
	for i := idx + 1; i < len(tokens); i++ {
		t := tokens[i]
		if t == "--" {
			return i
		}
		if t == "-u" && i+1 < len(tokens) {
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

	flush := func() {
		if cur.Len() > 0 {
			fields = append(fields, cur.String())
			cur.Reset()
		}
	}

	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case unicode.IsSpace(r):
			flush()
		default:
			cur.WriteRune(r)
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
