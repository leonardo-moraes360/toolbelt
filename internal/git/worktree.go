package git

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WorktreeRef is the HeadRef marker reported when commands evaluate the
// uncommitted working tree instead of a committed ref.
const WorktreeRef = "WORKTREE"

const (
	binarySniffBytes      = 8192
	maxSyntheticDiffBytes = 4 << 20
)

// Toplevel returns the git working-tree root for dir, falling back to dir
// when git cannot determine it.
func Toplevel(dir string) string {
	out, err := Output(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return dir
	}
	if top := strings.TrimSpace(string(out)); top != "" {
		return top
	}
	return dir
}

// WorktreeDirty reports whether the working tree has uncommitted changes
// (staged, unstaged, or untracked non-ignored files) via `git status --porcelain`.
func WorktreeDirty(repoDir string) (bool, error) {
	out, err := Output(repoDir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return len(bytes.TrimSpace(out)) > 0, nil
}

// UntrackedFiles returns sorted, repo-relative slash paths of untracked
// non-ignored files in the working tree.
func UntrackedFiles(repoDir string) ([]string, error) {
	root := Toplevel(repoDir)
	out, err := Output(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	return parseNULPaths(out), nil
}

// WorktreeNameStatus returns a NUL-separated git name-status diff comparing
// base to the current working tree (staged + unstaged), with untracked
// non-ignored files appended as additions ("A").
func WorktreeNameStatus(repoDir, base string) (nameStatus string, untracked []string, err error) {
	root := Toplevel(repoDir)
	out, err := Output(root, "diff", "--name-status", "-z", "-M", "--end-of-options", base)
	if err != nil {
		return "", nil, err
	}
	untracked, err = UntrackedFiles(root)
	if err != nil {
		return "", nil, err
	}
	if len(untracked) == 0 {
		return string(out), nil, nil
	}
	var b strings.Builder
	b.Write(out)
	if len(out) > 0 && out[len(out)-1] != 0 {
		b.WriteByte(0)
	}
	for _, p := range untracked {
		b.WriteString("A\x00")
		b.WriteString(p)
		b.WriteByte(0)
	}
	return b.String(), untracked, nil
}

// WorktreeChangedFiles returns repo-relative paths changed between base and
// the current working tree (staged + unstaged + untracked non-ignored).
func WorktreeChangedFiles(repoDir, base string) ([]string, error) {
	root := Toplevel(repoDir)
	out, err := Output(root, "diff", "--name-only", "-z", "--end-of-options", base)
	if err != nil {
		return nil, err
	}
	files := parseNULPaths(out)
	seen := make(map[string]struct{}, len(files))
	for _, f := range files {
		seen[f] = struct{}{}
	}
	untracked, err := UntrackedFiles(root)
	if err != nil {
		return nil, err
	}
	for _, p := range untracked {
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		files = append(files, p)
	}
	return files, nil
}

// WorktreeUnifiedDiff returns a unified diff comparing base to the current
// working tree (staged + unstaged), plus synthetic new-file hunks for
// untracked non-ignored regular text files. Pass contextLines < 0 for git's
// default context or >= 0 for -U<contextLines>.
func WorktreeUnifiedDiff(repoDir, base string, contextLines int) (string, error) {
	root := Toplevel(repoDir)
	args := []string{"-c", "core.quotepath=false", "diff"}
	if contextLines >= 0 {
		args = append(args, fmt.Sprintf("-U%d", contextLines))
	}
	args = append(args, "-M", "--no-color", "--no-ext-diff", "--end-of-options", base)
	out, err := Output(root, args...)
	if err != nil {
		return "", err
	}
	untracked, err := UntrackedFiles(root)
	if err != nil {
		return "", err
	}
	if len(untracked) == 0 {
		return string(out), nil
	}
	var b strings.Builder
	b.Write(out)
	if b.Len() > 0 && out[len(out)-1] != '\n' {
		b.WriteByte('\n')
	}
	for _, rel := range untracked {
		appendSyntheticNewFileDiff(&b, root, rel)
	}
	return b.String(), nil
}

func appendSyntheticNewFileDiff(b *strings.Builder, root, rel string) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	fmt.Fprintf(b, "diff --git a/%s b/%s\nnew file mode 100644\n", rel, rel)
	if info.Size() == 0 {
		return
	}
	if info.Size() > maxSyntheticDiffBytes {
		fmt.Fprintf(b, "Binary files /dev/null and b/%s differ\n", rel)
		return
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return
	}
	sniff := data
	if len(sniff) > binarySniffBytes {
		sniff = sniff[:binarySniffBytes]
	}
	if bytes.IndexByte(sniff, 0) >= 0 {
		fmt.Fprintf(b, "Binary files /dev/null and b/%s differ\n", rel)
		return
	}
	text := string(data)
	hasTrailingNL := strings.HasSuffix(text, "\n")
	trimmed := strings.TrimSuffix(text, "\n")
	lines := strings.Split(trimmed, "\n")
	fmt.Fprintf(b, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", rel, len(lines))
	for _, line := range lines {
		b.WriteByte('+')
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if !hasTrailingNL {
		b.WriteString("\\ No newline at end of file\n")
	}
}

func parseNULPaths(out []byte) []string {
	trimmed := bytes.TrimRight(out, "\x00")
	if len(trimmed) == 0 {
		return nil
	}
	parts := bytes.Split(trimmed, []byte{0})
	paths := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		paths = append(paths, filepath.ToSlash(string(p)))
	}
	sort.Strings(paths)
	return paths
}
