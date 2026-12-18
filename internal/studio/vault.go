package studio

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultVaultRelDir = ".toolbelt/vault"
	maxNoteBytes       = 1 << 20 // 1 MiB
)

var reWikilink = regexp.MustCompile(`\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|[^\]]+)?\]\]`)

// VaultNoteSummary describes a Markdown note in .toolbelt/vault/ or rd.md.
type VaultNoteSummary struct {
	Path       string            `json:"path"`
	Dir        string            `json:"dir"`
	Name       string            `json:"name"`
	Title      string            `json:"title"`
	Type       string            `json:"type,omitempty"`
	Stage      string            `json:"stage,omitempty"`
	Owner      string            `json:"owner,omitempty"`
	KPI        string            `json:"kpi,omitempty"`
	Source     string            `json:"source,omitempty"`
	Confidence string            `json:"confidence,omitempty"`
	Tags       []string          `json:"tags,omitempty"`
	Refs       []string          `json:"refs,omitempty"`
	Links      []string          `json:"links,omitempty"`
	UpdatedAt  time.Time         `json:"updated_at"`
	Front      map[string]string `json:"frontmatter,omitempty"`
}

// VaultNoteDetail includes raw Markdown content, parsed frontmatter, and backlinks.
type VaultNoteDetail struct {
	VaultNoteSummary
	Body      string   `json:"body"`
	Raw       string   `json:"raw"`
	Backlinks []string `json:"backlinks"`
}

// SafeVaultWritePath verifies rel is either rd.md or a .md file inside .toolbelt/vault/.
func SafeVaultWritePath(workDir, rel string) (absPath, cleanRel string, err error) {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel)))
	if clean == "" || clean == "." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") {
		return "", "", fmt.Errorf("invalid note path %q", rel)
	}
	if !strings.HasSuffix(strings.ToLower(clean), ".md") {
		return "", "", fmt.Errorf("only .md files are editable in Vault: %q", rel)
	}
	allowed := clean == "rd.md" || strings.HasPrefix(clean, defaultVaultRelDir+"/")
	if !allowed {
		return "", "", fmt.Errorf("write path %q outside .toolbelt/vault/ and rd.md", clean)
	}
	absRoot, err := filepath.Abs(workDir)
	if err != nil {
		return "", "", err
	}
	absTarget := filepath.Join(absRoot, filepath.FromSlash(clean))
	relCheck, err := filepath.Rel(absRoot, absTarget)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", "", fmt.Errorf("path escapes repository root: %q", rel)
	}
	if err := rejectSymlinkEscape(absRoot, absTarget); err != nil {
		return "", "", err
	}
	return absTarget, clean, nil
}

func rejectSymlinkEscape(absRoot, absTarget string) error {
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return fmt.Errorf("resolving repository root: %w", err)
	}
	dir := filepath.Dir(absTarget)
	for dir != absRoot && dir != "." && dir != string(filepath.Separator) {
		info, lerr := os.Lstat(dir)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				dir = filepath.Dir(dir)
				continue
			}
			return fmt.Errorf("stat vault directory: %w", lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink directory in vault path: %q", dir)
		}
		resolved, rerr := filepath.EvalSymlinks(dir)
		if rerr != nil {
			return fmt.Errorf("resolving directory symlink: %w", rerr)
		}
		if pathEscapesRoot(resolvedRoot, resolved) {
			return fmt.Errorf("symlink escapes repository root")
		}
		dir = filepath.Dir(dir)
	}
	info, lerr := os.Lstat(absTarget)
	if lerr != nil {
		if errors.Is(lerr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat target: %w", lerr)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink target: %q", absTarget)
	}
	return nil
}

func pathEscapesRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return true
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func readBoundedRegularFile(path string) (data []byte, info os.FileInfo, err error) {
	info, err = os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("refusing non-regular or symlink file: %q", path)
	}
	if info.Size() > maxNoteBytes {
		return nil, nil, fmt.Errorf("file exceeds maximum size (%d bytes)", maxNoteBytes)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return data, info, nil
}

// AtomicWriteFile writes data to a temporary sibling file, syncs it, and renames atomically.
func AtomicWriteFile(target string, data []byte) error {
	if len(data) > maxNoteBytes {
		return fmt.Errorf("note exceeds maximum size (%d bytes)", maxNoteBytes)
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("creating directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tb-studio-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ListVaultNotes scans .toolbelt/vault/ (plus rd.md if present) from disk.
func ListVaultNotes(workDir string) ([]VaultNoteSummary, error) {
	absRoot, err := filepath.Abs(workDir)
	if err != nil {
		return nil, err
	}
	var notes []VaultNoteSummary

	rdPath := filepath.Join(absRoot, "rd.md")
	if err := rejectSymlinkEscape(absRoot, rdPath); err == nil {
		if s, rerr := readNoteSummary(absRoot, rdPath, "rd.md"); rerr == nil {
			notes = append(notes, s)
		}
	}

	vaultRoot := filepath.Join(absRoot, filepath.FromSlash(defaultVaultRelDir))
	vInfo, err := os.Lstat(vaultRoot)
	if errors.Is(err, os.ErrNotExist) {
		return notes, nil
	}
	if err != nil || vInfo.Mode()&os.ModeSymlink != 0 || !vInfo.IsDir() {
		return notes, nil
	}
	err = filepath.WalkDir(vaultRoot, func(path string, d fs.DirEntry, walkErr error) error {
		return visitVaultEntry(absRoot, vaultRoot, path, d, walkErr, &notes)
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].Path < notes[j].Path })
	return notes, nil
}

func visitVaultEntry(absRoot, vaultRoot, path string, d fs.DirEntry, walkErr error, notes *[]VaultNoteSummary) error {
	if walkErr != nil {
		return nil
	}
	if d.Type()&os.ModeSymlink != 0 {
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}
	if d.IsDir() {
		if strings.HasPrefix(d.Name(), ".") && path != vaultRoot {
			return filepath.SkipDir
		}
		return nil
	}
	if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
		return nil
	}
	if err := rejectSymlinkEscape(absRoot, path); err != nil {
		return nil
	}
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return nil
	}
	if s, err := readNoteSummary(absRoot, path, filepath.ToSlash(rel)); err == nil {
		*notes = append(*notes, s)
	}
	return nil
}

// ReadVaultNote reads a single note and computes its backlinks across the vault.
func ReadVaultNote(workDir, rel string) (*VaultNoteDetail, error) {
	abs, clean, err := SafeVaultWritePath(workDir, rel)
	if err != nil {
		return nil, err
	}
	rawBytes, info, err := readBoundedRegularFile(abs)
	if err != nil {
		return nil, err
	}
	raw := string(rawBytes)
	summary, body := parseNoteContent(clean, raw, info.ModTime())

	allNotes, _ := ListVaultNotes(workDir)
	backlinks := computeBacklinks(clean, summary.Name, allNotes)

	return &VaultNoteDetail{
		VaultNoteSummary: summary,
		Body:             body,
		Raw:              raw,
		Backlinks:        backlinks,
	}, nil
}

func readNoteSummary(_, absPath, rel string) (VaultNoteSummary, error) {
	raw, info, err := readBoundedRegularFile(absPath)
	if err != nil {
		return VaultNoteSummary{}, err
	}
	s, _ := parseNoteContent(rel, string(raw), info.ModTime())
	return s, nil
}

func parseNoteContent(rel, raw string, modTime time.Time) (summary VaultNoteSummary, body string) {
	fm, body := splitFrontmatter(raw)
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	dir := filepath.ToSlash(filepath.Dir(rel))
	if rel == "rd.md" {
		dir = ""
	} else {
		dir = strings.TrimPrefix(dir, defaultVaultRelDir)
		dir = strings.TrimPrefix(dir, "/")
	}

	summary = VaultNoteSummary{
		Path:       rel,
		Dir:        dir,
		Name:       base,
		Title:      extractTitle(fm, body, base),
		Type:       fmString(fm, "type"),
		Stage:      strings.ToLower(fmString(fm, "stage")),
		Owner:      fmString(fm, "owner"),
		KPI:        fmString(fm, "kpi"),
		Source:     fmString(fm, "source"),
		Confidence: fmString(fm, "confidence"),
		Tags:       fmStringSlice(fm, "tags"),
		Refs:       fmStringSlice(fm, "refs"),
		Links:      extractWikilinks(body),
		UpdatedAt:  modTime.UTC(),
		Front:      flattenFrontmatter(fm),
	}
	return summary, body
}

func splitFrontmatter(raw string) (fm map[string]any, body string) {
	trimmed := strings.TrimPrefix(raw, "\uFEFF")
	if !strings.HasPrefix(trimmed, "---\n") && !strings.HasPrefix(trimmed, "---\r\n") {
		return nil, raw
	}
	rest := trimmed[4:]
	if strings.HasPrefix(trimmed, "---\r\n") {
		rest = trimmed[5:]
	}
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return nil, raw
	}
	yamlPart := rest[:idx]
	after := rest[idx+4:]
	after = strings.TrimLeft(after, "\r\n")

	if err := yaml.Unmarshal([]byte(yamlPart), &fm); err != nil {
		return nil, raw
	}
	return fm, after
}

func extractTitle(fm map[string]any, body, fallback string) string {
	if t := fmString(fm, "title"); t != "" {
		return t
	}
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(t, "# "))
		}
	}
	return fallback
}

func extractWikilinks(body string) []string {
	matches := reWikilink.FindAllStringSubmatch(body, -1)
	seen := map[string]bool{}
	var out []string
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		target := strings.TrimSpace(m[1])
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		out = append(out, target)
	}
	return out
}

func computeBacklinks(targetPath, targetName string, all []VaultNoteSummary) []string {
	targetStem := strings.TrimSuffix(strings.TrimPrefix(targetPath, defaultVaultRelDir+"/"), ".md")
	var back []string
	for i := range all {
		n := &all[i]
		if n.Path == targetPath {
			continue
		}
		for _, link := range n.Links {
			norm := strings.TrimSuffix(strings.TrimPrefix(link, "/"), ".md")
			if strings.EqualFold(norm, targetName) || strings.EqualFold(norm, targetStem) {
				back = append(back, n.Path)
				break
			}
		}
	}
	sort.Strings(back)
	return back
}

func fmString(fm map[string]any, key string) string {
	if fm == nil {
		return ""
	}
	v, ok := fm[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func fmStringSlice(fm map[string]any, key string) []string {
	if fm == nil {
		return nil
	}
	v, ok := fm[key]
	if !ok || v == nil {
		return nil
	}
	switch x := v.(type) {
	case []any:
		var out []string
		for _, item := range x {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if s := strings.TrimSpace(x); s != "" {
			return []string{s}
		}
	}
	return nil
}

func flattenFrontmatter(fm map[string]any) map[string]string {
	if len(fm) == 0 {
		return nil
	}
	out := make(map[string]string, len(fm))
	for k, v := range fm {
		if v == nil {
			continue
		}
		switch x := v.(type) {
		case []any:
			var parts []string
			for _, item := range x {
				parts = append(parts, fmt.Sprint(item))
			}
			out[k] = strings.Join(parts, ", ")
		default:
			out[k] = strings.TrimSpace(fmt.Sprint(x))
		}
	}
	return out
}

// UpdateNoteFrontmatterField atomically updates (or inserts) a single YAML frontmatter key.
func UpdateNoteFrontmatterField(workDir, rel, key, value string) error {
	abs, _, err := SafeVaultWritePath(workDir, rel)
	if err != nil {
		return err
	}
	raw, _, err := readBoundedRegularFile(abs)
	if err != nil {
		return err
	}
	fm, body := splitFrontmatter(string(raw))
	if fm == nil {
		fm = map[string]any{}
	}
	fm[key] = value
	fm["updated"] = time.Now().UTC().Format("2006-01-02")

	encoded, err := yaml.Marshal(fm)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(encoded)
	buf.WriteString("---\n\n")
	buf.WriteString(strings.TrimLeft(body, "\r\n"))
	return AtomicWriteFile(abs, buf.Bytes())
}
