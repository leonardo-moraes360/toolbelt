package graph

import (
	"path/filepath"
	"sort"
	"strings"
)

// maxLeadingCommentLines bounds how many immediately-preceding doc-comment
// lines are attached to a code node's vector chunk.
const maxLeadingCommentLines = 16

type nodeLineSpan struct {
	start          int
	end            int
	attachComments bool
}

// fileNodeRanges groups ranged symbol and section nodes by slash-normalized
// repository-relative path so vector chunking aligns on function, method,
// type/class and section boundaries rather than arbitrary line windows.
func fileNodeRanges(idx *Index) map[string][]nodeLineSpan {
	if idx == nil {
		return nil
	}
	byPath := map[string][]nodeLineSpan{}
	for i := range idx.Nodes {
		n := &idx.Nodes[i]
		if n.Path == "" || n.StartLine < 1 || n.EndLine < n.StartLine {
			continue
		}
		var attach bool
		switch n.Type {
		case NodeFunction, NodeClass, NodeComponent, NodeHook:
			attach = true
		case NodeSection:
			attach = false
		default:
			continue
		}
		p := filepath.ToSlash(n.Path)
		byPath[p] = append(byPath[p], nodeLineSpan{
			start:          n.StartLine,
			end:            n.EndLine,
			attachComments: attach,
		})
	}
	for p := range byPath {
		s := byPath[p]
		sort.Slice(s, func(i, j int) bool {
			if s[i].start != s[j].start {
				return s[i].start < s[j].start
			}
			return s[i].end < s[j].end
		})
	}
	return byPath
}

// chunkFileForNodes partitions whole-file-redacted source text on node line
// boundaries (functions, methods, types/classes, Markdown/vault sections),
// attaching contiguous leading doc comments to code declarations and falling
// back to sliding-window chunks for uncovered gaps or long bodies. Every byte
// comes strictly from redacted, preserving line numbers and secret redaction.
func chunkFileForNodes(redacted string, spans []nodeLineSpan, maxLines, maxBytes, overlap int) []chunk {
	if len(spans) == 0 {
		return chunkText(redacted, maxLines, maxBytes, overlap)
	}
	lines := splitLinesKeepNewline(redacted)
	total := len(lines)
	if total == 0 {
		return nil
	}
	pts := nodeCutPoints(lines, spans, total)
	var out []chunk
	for i := 0; i+1 < len(pts); i++ {
		start, end := pts[i], pts[i+1]-1
		if end < start {
			continue
		}
		sliceText := strings.Join(lines[start-1:end], "")
		out = append(out, chunkTextAt(sliceText, start, maxLines, maxBytes, overlap)...)
	}
	return out
}

func nodeCutPoints(lines []string, spans []nodeLineSpan, total int) []int {
	pts := make([]int, 0, len(spans)*2+2)
	pts = append(pts, 1, total+1)
	maxPrevEnd := 0
	for _, sp := range spans {
		if sp.start > total {
			continue
		}
		s := max(1, sp.start)
		e := min(sp.end, total)
		if e < s {
			continue
		}
		if sp.attachComments {
			s = attachLeadingComments(lines, s, maxPrevEnd)
		}
		pts = append(pts, s, e+1)
		if e > maxPrevEnd {
			maxPrevEnd = e
		}
	}
	sort.Ints(pts)
	uniq := pts[:0]
	for _, p := range pts {
		if len(uniq) == 0 || uniq[len(uniq)-1] != p {
			uniq = append(uniq, p)
		}
	}
	return uniq
}

func attachLeadingComments(lines []string, startLine, prevEnd int) int {
	floor := max(1, prevEnd+1, startLine-maxLeadingCommentLines)
	s := startLine
	for s > floor && isDocCommentLine(lines[s-2]) {
		s--
	}
	return s
}

func isDocCommentLine(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#")
}

func splitLinesKeepNewline(text string) []string {
	if text == "" {
		return nil
	}
	var out []string
	for rest := text; rest != ""; {
		l := rest
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			l = rest[:i+1]
		}
		out = append(out, l)
		rest = rest[len(l):]
	}
	return out
}
