package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// VisualManifestScreen mirrors the subset of .toolbelt/screens.yaml needed by Studio.
type VisualManifestScreen struct {
	Name       string            `yaml:"name" json:"name"`
	Route      string            `yaml:"route" json:"route"`
	URL        string            `yaml:"url" json:"url"`
	Modes      []string          `yaml:"modes" json:"modes"`
	Viewport   []int             `yaml:"viewport" json:"viewport"`
	References map[string]string `yaml:"references" json:"references"`
}

// VisualManifest represents .toolbelt/screens.yaml on disk.
type VisualManifest struct {
	Version    int                    `yaml:"version" json:"version"`
	BaseURL    string                 `yaml:"base_url" json:"base_url"`
	Screens    []VisualManifestScreen `yaml:"screens" json:"screens"`
	Thresholds struct {
		MinSimilarity float64 `yaml:"min_similarity" json:"min_similarity"`
	} `yaml:"thresholds" json:"thresholds"`
}

// VisualSnapshot is returned by GET /api/visual and POST /api/visual/capture.
type VisualSnapshot struct {
	ManifestPath string          `json:"manifest_path"`
	HasManifest  bool            `json:"has_manifest"`
	Manifest     *VisualManifest `json:"manifest,omitempty"`
	Report       json.RawMessage `json:"report,omitempty"`
	RawOutput    string          `json:"raw_output,omitempty"`
	Command      *CommandEntry   `json:"command,omitempty"`
}

// LoadVisualManifest reads .toolbelt/screens.yaml if present.
func LoadVisualManifest(workDir string) (*VisualManifest, bool, error) {
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = root.Close() }()

	data, _, err := readBoundedRegularInRoot(root, ".toolbelt/screens.yaml")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var m VisualManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, true, fmt.Errorf("parsing .toolbelt/screens.yaml: %w", err)
	}
	return &m, true, nil
}

// CaptureVisual runs `tb verify run --ruler visual --worktree --json` through Runner.
func CaptureVisual(ctx context.Context, runner *Runner) VisualSnapshot {
	manifest, hasManifest, _ := LoadVisualManifest(runner.WorkDir)
	res := runner.Run(ctx, "verify", "run", "--ruler", "visual", "--worktree", "--json")

	snap := VisualSnapshot{
		ManifestPath: ".toolbelt/screens.yaml",
		HasManifest:  hasManifest,
		Manifest:     manifest,
		Command:      &res.Entry,
	}
	trimmed := strings.TrimSpace(res.Stdout)
	if json.Valid([]byte(trimmed)) {
		snap.Report = json.RawMessage(trimmed)
	} else {
		snap.RawOutput = firstNonEmpty(trimmed, strings.TrimSpace(res.Stderr))
	}
	return snap
}

// SafeVisualImagePath resolves rel against disk-enumerated raster images under
// .toolbelt/ (and references declared in .toolbelt/screens.yaml). No user input
// flows directly into OS file calls.
func SafeVisualImagePath(workDir, rel string) (string, error) {
	allowed, err := listAllowedVisualImages(workDir)
	if err != nil {
		return "", err
	}
	key := path.Clean(strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/")))
	diskRel, ok := allowed[key]
	if !ok {
		return "", os.ErrNotExist
	}
	return diskRel, nil
}

// OpenAllowedVisualImage opens a disk-enumerated raster image inside os.Root.
func OpenAllowedVisualImage(workDir, rel string) (file *os.File, info os.FileInfo, closeRoot func(), err error) {
	diskRel, err := SafeVisualImagePath(workDir, rel)
	if err != nil {
		return nil, nil, nil, err
	}
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, nil, nil, err
	}
	info, err = root.Lstat(diskRel)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		_ = root.Close()
		return nil, nil, nil, os.ErrNotExist
	}
	file, err = root.Open(diskRel)
	if err != nil {
		_ = root.Close()
		return nil, nil, nil, err
	}
	return file, info, func() { _ = root.Close() }, nil
}

func listAllowedVisualImages(workDir string) (map[string]string, error) {
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	allowed := map[string]string{}
	walkToolbeltImages(root, allowed)
	addManifestRefImages(root, workDir, allowed)
	return allowed, nil
}

func walkToolbeltImages(root *os.Root, allowed map[string]string) {
	info, err := root.Lstat(".toolbelt")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	_ = fs.WalkDir(root.FS(), ".toolbelt", func(p string, d fs.DirEntry, walkErr error) error {
		return visitImageEntry(root, p, d, walkErr, allowed)
	})
}

func visitImageEntry(root *os.Root, p string, d fs.DirEntry, walkErr error, allowed map[string]string) error {
	if walkErr != nil {
		return nil
	}
	if d.Type()&os.ModeSymlink != 0 {
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if d.IsDir() || !isAllowedImageExt(p) {
		return nil
	}
	if checkNoSymlinksInRoot(root, p) == nil {
		allowed[p] = p
	}
	return nil
}

func addManifestRefImages(root *os.Root, workDir string, allowed map[string]string) {
	manifest, ok, err := LoadVisualManifest(workDir)
	if err != nil || !ok || manifest == nil {
		return
	}
	for _, sc := range manifest.Screens {
		for _, ref := range sc.References {
			cand := path.Clean(strings.TrimSpace(strings.ReplaceAll(ref, "\\", "/")))
			if !isAllowedImageExt(cand) || !filepath.IsLocal(filepath.FromSlash(cand)) {
				continue
			}
			if info, serr := root.Lstat(cand); serr == nil && info.Mode().IsRegular() && checkNoSymlinksInRoot(root, cand) == nil {
				allowed[cand] = cand
			}
		}
	}
}

func isAllowedImageExt(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return ext == ".png" || ext == ".webp" || ext == ".jpg" || ext == ".jpeg"
}
