package studio

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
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

var (
	reWikilink     = regexp.MustCompile(`\[\[([^\]\n]{1,200})\]\]`)
	reVaultSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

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

// SafeVaultWritePath verifies rel is either rd.md or a .md file inside .toolbelt/vault/
// with strictly allowlisted path segments, returning the validated canonical relative path.
func SafeVaultWritePath(workDir, rel string) (absPath, cleanRel string, err error) {
	cleanRel, err = sanitizeVaultRelPath(rel)
	if err != nil {
		return "", "", err
	}
	absRoot, err := filepath.Abs(workDir)
	if err != nil {
		return "", "", err
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = root.Close() }()

	if err := checkNoSymlinksInRoot(root, cleanRel); err != nil {
		return "", "", err
	}
	return filepath.Join(absRoot, filepath.FromSlash(cleanRel)), cleanRel, nil
}

// sanitizeVaultRelPath reconstructs a clean slash-separated relative path strictly
// from allowlisted characters (never containing "..", leading "/", or symlinks).
func sanitizeVaultRelPath(rel string) (string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	if trimmed == "rd.md" {
		return "rd.md", nil
	}
	if !strings.HasPrefix(trimmed, defaultVaultRelDir+"/") {
		return "", fmt.Errorf("write path %q outside .toolbelt/vault/ and rd.md", rel)
	}
	rest := strings.TrimPrefix(trimmed, defaultVaultRelDir+"/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || len(parts) > 8 {
		return "", fmt.Errorf("invalid vault path depth: %q", rel)
	}
	cleanParts := make([]string, 0, len(parts)+2)
	cleanParts = append(cleanParts, ".toolbelt", "vault")
	for i, seg := range parts {
		if seg == "." || seg == ".." || !reVaultSegment.MatchString(seg) {
			return "", fmt.Errorf("invalid path segment %q", seg)
		}
		if i == len(parts)-1 && !strings.HasSuffix(strings.ToLower(seg), ".md") {
			return "", fmt.Errorf("only .md files are editable in Vault: %q", rel)
		}
		cleanParts = append(cleanParts, seg)
	}
	return strings.Join(cleanParts, "/"), nil
}

func checkNoSymlinksInRoot(root *os.Root, cleanRel string) error {
	parts := strings.Split(cleanRel, "/")
	cur := ""
	for _, seg := range parts {
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		info, err := root.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in vault path: %q", cur)
		}
	}
	return nil
}

// WriteVaultNoteAtomic validates rel and atomically writes data inside workDir using os.OpenRoot.
func WriteVaultNoteAtomic(workDir, rel string, data []byte) (string, error) {
	if len(data) > maxNoteBytes {
		return "", fmt.Errorf("note exceeds maximum size (%d bytes)", maxNoteBytes)
	}
	cleanRel, err := sanitizeVaultRelPath(rel)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	if err := checkNoSymlinksInRoot(root, cleanRel); err != nil {
		return "", err
	}
	dir := path.Dir(cleanRel)
	if dir != "." && dir != "" {
		if err := root.MkdirAll(dir, 0o750); err != nil {
			return "", fmt.Errorf("creating directory: %w", err)
		}
	}
	if err := atomicWriteInRoot(root, cleanRel, data); err != nil {
		return "", err
	}
	return cleanRel, nil
}

func atomicWriteInRoot(root *os.Root, cleanRel string, data []byte) error {
	suffix, err := randomHexSuffix()
	if err != nil {
		return err
	}
	dir := path.Dir(cleanRel)
	tmpRel := ".tb-studio-" + suffix + ".tmp"
	if dir != "." && dir != "" {
		tmpRel = dir + "/" + tmpRel
	}
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(tmpRel)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := root.Rename(tmpRel, cleanRel); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func randomHexSuffix() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func readBoundedRegularInRoot(root *os.Root, rel string) (data []byte, info os.FileInfo, err error) {
	info, err = root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("refusing non-regular or symlink file: %q", rel)
	}
	if info.Size() > maxNoteBytes {
		return nil, nil, fmt.Errorf("file exceeds maximum size (%d bytes)", maxNoteBytes)
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	data, err = io.ReadAll(io.LimitReader(f, maxNoteBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > maxNoteBytes {
		return nil, nil, fmt.Errorf("file exceeds maximum size (%d bytes)", maxNoteBytes)
	}
	return data, info, nil
}

// ListVaultNotes scans .toolbelt/vault/ (plus rd.md if present) from disk inside os.Root.
func ListVaultNotes(workDir string) ([]VaultNoteSummary, error) {
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	var notes []VaultNoteSummary
	if raw, info, rerr := readBoundedRegularInRoot(root, "rd.md"); rerr == nil {
		s, _ := parseNoteContent("rd.md", string(raw), info.ModTime())
		notes = append(notes, s)
	}

	vInfo, err := root.Lstat(defaultVaultRelDir)
	if errors.Is(err, os.ErrNotExist) {
		return notes, nil
	}
	if err != nil || vInfo.Mode()&os.ModeSymlink != 0 || !vInfo.IsDir() {
		return notes, nil
	}

	err = fs.WalkDir(root.FS(), defaultVaultRelDir, func(p string, d fs.DirEntry, walkErr error) error {
		return visitVaultEntryInRoot(root, p, d, walkErr, &notes)
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].Path < notes[j].Path })
	return notes, nil
}

func visitVaultEntryInRoot(root *os.Root, rel string, d fs.DirEntry, walkErr error, notes *[]VaultNoteSummary) error {
	if walkErr != nil {
		return nil
	}
	if d.Type()&os.ModeSymlink != 0 {
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if d.IsDir() {
		if strings.HasPrefix(d.Name(), ".") && rel != defaultVaultRelDir {
			return fs.SkipDir
		}
		return nil
	}
	if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
		return nil
	}
	if err := checkNoSymlinksInRoot(root, rel); err != nil {
		return nil
	}
	raw, info, err := readBoundedRegularInRoot(root, rel)
	if err != nil {
		return nil
	}
	s, _ := parseNoteContent(rel, string(raw), info.ModTime())
	*notes = append(*notes, s)
	return nil
}

// ReadVaultNote resolves rel strictly against disk-enumerated vault notes and reads via os.Root.
func ReadVaultNote(workDir, rel string) (*VaultNoteDetail, error) {
	allNotes, err := ListVaultNotes(workDir)
	if err != nil {
		return nil, err
	}
	cleanReq, err := sanitizeVaultRelPath(rel)
	if err != nil {
		return nil, err
	}
	var diskRel string
	for i := range allNotes {
		if allNotes[i].Path == cleanReq {
			diskRel = allNotes[i].Path
			break
		}
	}
	if diskRel == "" {
		return nil, os.ErrNotExist
	}

	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	rawBytes, info, err := readBoundedRegularInRoot(root, diskRel)
	if err != nil {
		return nil, err
	}
	raw := string(rawBytes)
	summary, body := parseNoteContent(diskRel, raw, info.ModTime())
	backlinks := computeBacklinks(diskRel, summary.Name, allNotes)

	return &VaultNoteDetail{
		VaultNoteSummary: summary,
		Body:             body,
		Raw:              raw,
		Backlinks:        backlinks,
	}, nil
}

func parseNoteContent(rel, raw string, modTime time.Time) (summary VaultNoteSummary, body string) {
	fm, body := splitFrontmatter(raw)
	base := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	dir := path.Dir(rel)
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
		inner := m[1]
		if before, _, ok := strings.Cut(inner, "|"); ok {
			inner = before
		}
		if before, _, ok := strings.Cut(inner, "#"); ok {
			inner = before
		}
		target := strings.TrimSpace(inner)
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

// UpdateNoteFrontmatterField atomically updates (or inserts) a single YAML frontmatter key
// on an existing disk-enumerated vault note.
func UpdateNoteFrontmatterField(workDir, rel, key, value string) error {
	detail, err := ReadVaultNote(workDir, rel)
	if err != nil {
		return err
	}
	fm, body := splitFrontmatter(detail.Raw)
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
	_, err = WriteVaultNoteAtomic(workDir, detail.Path, buf.Bytes())
	return err
}
