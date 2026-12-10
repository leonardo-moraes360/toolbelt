package lab

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

// ExportResult describes the scoped artifacts written by Export.
type ExportResult struct {
	Lab          string   `json:"lab"`
	Class        string   `json:"class"`
	ResolvedTier Tier     `json:"resolved_tier"`
	Destination  string   `json:"destination"`
	Provisioned  bool     `json:"provisioned"`
	HasVerdict   bool     `json:"has_verdict"`
	Redacted     bool     `json:"redacted"`
	Files        []string `json:"files"`
	ExportedAt   string   `json:"exported_at"`
}

type exportBundle struct {
	Lab          *Lab     `json:"lab"`
	ResolvedTier Tier     `json:"resolved_tier"`
	Provisioned  bool     `json:"provisioned"`
	State        *State   `json:"state,omitempty"`
	LastVerdict  *Verdict `json:"last_verdict,omitempty"`
	ExportedAt   string   `json:"exported_at"`
}

// Export writes a scoped, secret-redacted bundle of a lab's manifest, runtime
// state, verdict, and readable summary into destDir. It rejects path
// traversal, symlinks, and non-regular files (such as FIFOs or devices).
func Export(root, name, destDir string) (*ExportResult, error) {
	if err := validateExportInputs(name, destDir); err != nil {
		return nil, err
	}
	l, rawManifest, err := loadManifestForExport(root, name)
	if err != nil {
		return nil, err
	}
	tier, err := ResolveTier(l, "")
	if err != nil {
		return nil, err
	}
	st, err := ReadState(root, l.Name)
	if err != nil {
		return nil, err
	}
	canonicalDest, err := prepareExportDir(destDir)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	artifacts, redacted, err := buildExportArtifacts(l, rawManifest, tier, st, now)
	if err != nil {
		return nil, err
	}

	files := make([]string, 0, len(artifacts))
	for fileName := range artifacts {
		files = append(files, fileName)
	}
	sort.Strings(files)
	for _, fileName := range files {
		if _, err := validateExportTargetPath(canonicalDest, fileName); err != nil {
			return nil, err
		}
	}
	for _, fileName := range files {
		if err := writeExportFile(canonicalDest, fileName, artifacts[fileName]); err != nil {
			return nil, err
		}
	}

	return &ExportResult{
		Lab:          l.Name,
		Class:        l.Class,
		ResolvedTier: tier,
		Destination:  canonicalDest,
		Provisioned:  st != nil,
		HasVerdict:   st != nil && st.LastVerdict != nil,
		Redacted:     redacted,
		Files:        files,
		ExportedAt:   now,
	}, nil
}

func validateExportInputs(name, destDir string) error {
	if !ValidName(name) {
		return fmt.Errorf("invalid_path: invalid lab name %q", name)
	}
	if strings.TrimSpace(destDir) == "" {
		return fmt.Errorf("invalid_path: export destination is required")
	}
	if strings.ContainsRune(destDir, '\x00') {
		return fmt.Errorf("invalid_path: export destination contains null byte")
	}
	if hasTraversalSegment(destDir) {
		return fmt.Errorf("invalid_path: export destination %q must not contain path traversal (..)", destDir)
	}
	return nil
}

func hasTraversalSegment(p string) bool {
	normalized := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func loadManifestForExport(root, name string) (*Lab, []byte, error) {
	mpath, err := validateManifestChain(root, name)
	if err != nil {
		return nil, nil, err
	}
	raw, err := os.ReadFile(mpath)
	if err != nil {
		return nil, nil, err
	}
	l, err := Parse(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("lab %q: %w", name, err)
	}
	if l.Name != name {
		return nil, nil, fmt.Errorf("lab %q: manifest name is %q", name, l.Name)
	}
	return l, raw, nil
}

// validateManifestChain checks <root>/labs -> <root>/labs/<name> -> lab.yaml
// via Lstat on every segment and verifies canonical confinement under root.
func validateManifestChain(root, name string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("invalid_path: %w", err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("invalid_path: %w", err)
	}

	labsDir := filepath.Join(absRoot, LabsDir)
	labDir := filepath.Join(labsDir, name)
	mpath := filepath.Join(labDir, ManifestName)

	if err := requireRealLabDir(labsDir, name, mpath); err != nil {
		return "", err
	}
	if err := requireRealLabDir(labDir, name, mpath); err != nil {
		return "", err
	}
	return requireConfinedRegularFile(mpath, name, canonicalRoot)
}

func requireRealLabDir(dir, name, mpath string) error {
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("lab %q not found (expected %s)", name, mpath)
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("invalid_path: lab path %s must be a real directory", dir)
	}
	return nil
}

func requireConfinedRegularFile(mpath, name, canonicalRoot string) (string, error) {
	fi, err := os.Lstat(mpath)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("lab %q not found (expected %s)", name, mpath)
	}
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("invalid_path: lab manifest %s must be a regular file", mpath)
	}
	resolved, err := filepath.EvalSymlinks(mpath)
	if err != nil {
		return "", fmt.Errorf("invalid_path: %w", err)
	}
	if !strings.HasPrefix(resolved, canonicalRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid_path: lab manifest %s escapes repository root", mpath)
	}
	return mpath, nil
}

func prepareExportDir(destDir string) (string, error) {
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return "", fmt.Errorf("invalid_path: %w", err)
	}
	if err := checkExportAncestors(absDest); err != nil {
		return "", err
	}
	if err := os.MkdirAll(absDest, 0o700); err != nil {
		return "", err
	}
	fi, err := os.Lstat(absDest)
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return "", fmt.Errorf("invalid_path: export destination %s must be a real directory", absDest)
	}
	canonical, err := filepath.EvalSymlinks(absDest)
	if err != nil {
		return "", fmt.Errorf("invalid_path: %w", err)
	}
	return canonical, nil
}

// checkExportAncestors walks up from absDest to the nearest existing path and
// inspects every existing ancestor for symlinks or non-directory targets.
func checkExportAncestors(absDest string) error {
	cur := absDest
	for {
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			parent := filepath.Dir(cur)
			if parent == cur {
				return nil
			}
			cur = parent
			continue
		}
		if err != nil {
			return err
		}
		if err := ensureDirNoSymlink(cur, fi, true); err != nil {
			return err
		}
		return checkParentChain(filepath.Dir(cur), cur)
	}
}

func checkParentChain(cur, prev string) error {
	for cur != prev {
		fi, err := os.Lstat(cur)
		if err != nil {
			return err
		}
		if err := ensureDirNoSymlink(cur, fi, false); err != nil {
			return err
		}
		prev = cur
		cur = filepath.Dir(cur)
	}
	return nil
}

func ensureDirNoSymlink(path string, fi os.FileInfo, leaf bool) error {
	if fi.Mode()&os.ModeSymlink != 0 {
		if !leaf && isDarwinSystemSymlink(path) {
			return nil
		}
		return fmt.Errorf("invalid_path: export destination contains symlink %s", path)
	}
	if !fi.IsDir() {
		return fmt.Errorf("invalid_path: export destination path %s is not a directory", path)
	}
	return nil
}

func isDarwinSystemSymlink(p string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	return p == "/tmp" || p == "/var" || p == "/etc"
}

func buildExportArtifacts(l *Lab, rawManifest []byte, tier Tier, st *State, exportedAt string) (artifacts map[string]string, redacted bool, err error) {
	artifacts = make(map[string]string, 5)

	addRedacted := func(name, content string) {
		out, found := secrets.Redact(content)
		if found {
			redacted = true
		}
		artifacts[name] = out
	}

	addRedacted("lab.yaml", string(rawManifest))

	bundle := exportBundle{
		Lab:          l,
		ResolvedTier: tier,
		Provisioned:  st != nil,
		State:        st,
		ExportedAt:   exportedAt,
	}
	if st != nil && st.LastVerdict != nil {
		bundle.LastVerdict = st.LastVerdict
	}
	bundleJSON, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, false, err
	}
	addRedacted("bundle.json", string(bundleJSON)+"\n")
	addRedacted("summary.md", renderExportSummary(l, tier, st, exportedAt))

	if st != nil && st.LastVerdict != nil {
		verdictJSON, err := json.MarshalIndent(st.LastVerdict, "", "  ")
		if err != nil {
			return nil, false, err
		}
		addRedacted("verdict.json", string(verdictJSON)+"\n")
		addRedacted("logs.txt", renderExportLogs(st.LastVerdict))
	}

	return artifacts, redacted, nil
}

func renderExportSummary(l *Lab, tier Tier, st *State, exportedAt string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Lab Export: %s\n\n", l.Name)
	fmt.Fprintf(&b, "- Class: `%s`\n", l.Class)
	fmt.Fprintf(&b, "- Resolved tier: `%s`\n", tier)
	fmt.Fprintf(&b, "- Provisioned: `%v`\n", st != nil)
	fmt.Fprintf(&b, "- Exported at: `%s`\n", exportedAt)
	if st != nil && st.LastVerdict != nil {
		v := st.LastVerdict
		fmt.Fprintf(&b, "\n## Last Verdict\n\n")
		fmt.Fprintf(&b, "- Attack: `%s`\n", v.Attack)
		fmt.Fprintf(&b, "- Defense: `%s`\n", v.Defense)
		if v.MatchedCheck != "" {
			fmt.Fprintf(&b, "- Matched check: `%s`\n", v.MatchedCheck)
		}
		fmt.Fprintf(&b, "- Detail: %s\n", v.Detail)
		fmt.Fprintf(&b, "- Observable: `%s`\n", v.Observable)
	}
	return b.String()
}

func renderExportLogs(v *Verdict) string {
	var b strings.Builder
	fmt.Fprintf(&b, "lab=%s class=%s tier=%s\n", v.Lab, v.Class, v.Tier)
	fmt.Fprintf(&b, "attack=%s defense=%s\n", v.Attack, v.Defense)
	if v.MatchedCheck != "" {
		fmt.Fprintf(&b, "matched_check=%s\n", v.MatchedCheck)
	}
	fmt.Fprintf(&b, "observable: %s\n", v.Observable)
	fmt.Fprintf(&b, "detail: %s\n", v.Detail)
	return b.String()
}

func validateExportTargetPath(canonicalDest, fileName string) (string, error) {
	if fileName == "" || fileName == "." || fileName == ".." || strings.ContainsAny(fileName, `/\`) {
		return "", fmt.Errorf("invalid_path: unsafe export artifact name %q", fileName)
	}
	target := filepath.Join(canonicalDest, fileName)
	if filepath.Dir(target) != canonicalDest {
		return "", fmt.Errorf("invalid_path: export file %q escapes destination", fileName)
	}
	if err := checkSafeExportTarget(canonicalDest, target); err != nil {
		return "", err
	}
	return target, nil
}

func writeExportFile(canonicalDest, fileName, content string) error {
	target, err := validateExportTargetPath(canonicalDest, fileName)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(canonicalDest, ".tb-lab-export-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := checkSafeExportTarget(canonicalDest, target); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func checkSafeExportTarget(canonicalDest, target string) error {
	fi, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("invalid_path: refusing to overwrite symlink %s", target)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("invalid_path: refusing to overwrite non-regular file %s", target)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return fmt.Errorf("invalid_path: %w", err)
	}
	if filepath.Dir(resolved) != canonicalDest {
		return fmt.Errorf("invalid_path: export file %s resolves outside destination", target)
	}
	return nil
}
