// Package lab provisions ephemeral, isolated red+blue exercise environments
// (`tb lab`). It supports the single-step sandbox tier (Landlock + seccomp,
// ADR-004) driving an in-process pure-Go target and the multi-service rootless
// Podman tier (cgroups v2, internal egress-deny network, guaranteed teardown),
// failing closed whenever a required tier is unavailable. See
// docs/specs/red-blue-labs.md and ADR-017.
package lab

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
	"gopkg.in/yaml.v3"
)

// Tier is the isolation engine a lab runs on.
type Tier string

const (
	// TierAuto lets ResolveTier pick based on the lab's shape.
	TierAuto Tier = "auto"
	// TierSandbox is the single-node, single-step sandbox (Landlock + seccomp).
	TierSandbox Tier = "sandbox"
	// TierPodman is the multi-service rootless-Podman topology (Phase 2).
	TierPodman Tier = "podman"
)

// Egress is the lab network egress policy.
type Egress string

const (
	// EgressDeny is the default: no host route, no internet.
	EgressDeny Egress = "deny"
	// EgressExplicitAllow opens only the destinations the manifest lists.
	EgressExplicitAllow Egress = "explicit-allow"
)

// Default and upper-bound resource limits for Podman lab nodes (A6).
const (
	DefaultCPUs    = "1.0"
	DefaultMemory  = "512m"
	DefaultPIDs    = 256
	DefaultTimeout = 10 * time.Minute

	maxCPUs        = 16.0
	maxMemoryBytes = int64(16) << 30 // 16 GiB
	maxPIDs        = 4096
	maxTimeout     = time.Hour
)

var (
	// nameRE constrains lab and node names to a safe, path-friendly shape.
	nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	// digestImageRE requires an immutable sha256 digest pin on Podman images.
	digestImageRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]*@sha256:[a-f0-9]{64}$`)
	// cpusRE accepts positive decimal CPU limits without flag prefixes.
	cpusRE = regexp.MustCompile(`^\d+(\.\d+)?$`)
	// memoryRE accepts positive integer memory limits with optional k/m/g unit.
	memoryRE = regexp.MustCompile(`^[1-9]\d*[kmgKMG]?$`)
	// egressTargetRE allows hostnames, IPs, CIDRs, or host:port entries without shell/flag chars.
	egressTargetRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,253}$`)
)

// ValidName reports whether name matches the safe lab name syntax.
func ValidName(name string) bool {
	return nameRE.MatchString(name)
}

// Lab is a parsed lab.yaml manifest.
type Lab struct {
	Name    string  `yaml:"name" json:"name"`
	Class   string  `yaml:"class" json:"class"`
	Tier    Tier    `yaml:"tier,omitempty" json:"tier,omitempty"`
	Network Network `yaml:"network,omitempty" json:"network"`
	Nodes   Nodes   `yaml:"nodes" json:"nodes"`
	Limits  Limits  `yaml:"limits,omitempty" json:"limits"`
}

// Network is the lab's network policy.
type Network struct {
	Egress Egress `yaml:"egress,omitempty" json:"egress"`
	// Allow lists explicit destinations when Egress is EgressExplicitAllow.
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	// Internal, when true, puts nodes on one private net with no host route.
	Internal bool `yaml:"internal,omitempty" json:"internal"`
}

// Nodes is the minimal target/red/blue topology. Only Target is required; red
// and blue are optional (a run can name playbooks instead).
type Nodes struct {
	Target Node `yaml:"target" json:"target"`
	Red    Node `yaml:"red,omitempty" json:"red,omitempty"`
	Blue   Node `yaml:"blue,omitempty" json:"blue,omitempty"`
}

// Mount is an explicit read-only host-to-container bind mount confined to the repo.
type Mount struct {
	Source   string `yaml:"source" json:"source"`
	Target   string `yaml:"target" json:"target"`
	ReadOnly bool   `yaml:"read_only,omitempty" json:"read_only,omitempty"`
}

// Node is one lab node. For the sandbox tier only the playbook wiring and the
// in-process scenario matter; image/build/expose/command/exec/mounts describe
// the Podman topology.
type Node struct {
	Image    string   `yaml:"image,omitempty" json:"image,omitempty"`
	Build    string   `yaml:"build,omitempty" json:"build,omitempty"`
	Expose   []int    `yaml:"expose,omitempty" json:"expose,omitempty"`
	Playbook string   `yaml:"playbook,omitempty" json:"playbook,omitempty"`
	Command  []string `yaml:"command,omitempty" json:"command,omitempty"`
	Exec     []string `yaml:"exec,omitempty" json:"exec,omitempty"`
	Mounts   []Mount  `yaml:"mounts,omitempty" json:"mounts,omitempty"`
}

// isZero reports whether a node is unset (used by tier resolution; Node is not
// comparable because of slice fields).
func (n *Node) isZero() bool {
	return n.Image == "" && n.Build == "" && n.Playbook == "" &&
		len(n.Expose) == 0 && len(n.Command) == 0 && len(n.Exec) == 0 && len(n.Mounts) == 0
}

// hasContainerSpec reports whether a node defines a container image or build context.
func (n *Node) hasContainerSpec() bool {
	return n.Image != "" || n.Build != ""
}

// Limits caps a lab's resources. Enforced by cgroups v2 on the Podman tier
// (Phase 2); the sandbox tier honors only Timeout today.
type Limits struct {
	CPUs    string `yaml:"cpus,omitempty" json:"cpus,omitempty"`
	Memory  string `yaml:"memory,omitempty" json:"memory,omitempty"`
	PIDs    int    `yaml:"pids,omitempty" json:"pids,omitempty"`
	Timeout string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// TimeoutDuration parses Limits.Timeout, defaulting to 10m when empty and
// erroring on a malformed, non-positive, or excessive value.
func (l Limits) TimeoutDuration() (time.Duration, error) {
	if l.Timeout == "" {
		return DefaultTimeout, nil
	}
	if strings.HasPrefix(l.Timeout, "-") {
		return 0, fmt.Errorf("limits.timeout must be positive, got %q", l.Timeout)
	}
	d, err := time.ParseDuration(l.Timeout)
	if err != nil {
		return 0, fmt.Errorf("limits.timeout %q: %w", l.Timeout, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("limits.timeout must be positive, got %q", l.Timeout)
	}
	if d > maxTimeout {
		return 0, fmt.Errorf("limits.timeout %q exceeds max %s", l.Timeout, maxTimeout)
	}
	return d, nil
}

// Validate checks resource caps against safe formats and ceilings.
func (l Limits) Validate() error {
	if err := validateCPUs(l.CPUs); err != nil {
		return err
	}
	if err := validateMemory(l.Memory); err != nil {
		return err
	}
	if l.PIDs < 0 || l.PIDs > maxPIDs {
		return fmt.Errorf("limits.pids must be between 0 and %d, got %d", maxPIDs, l.PIDs)
	}
	_, err := l.TimeoutDuration()
	return err
}

// Effective validates Limits and fills empty fields with safe defaults.
func (l Limits) Effective() (Limits, error) {
	if err := l.Validate(); err != nil {
		return Limits{}, err
	}
	eff := l
	if eff.CPUs == "" {
		eff.CPUs = DefaultCPUs
	}
	if eff.Memory == "" {
		eff.Memory = DefaultMemory
	}
	if eff.PIDs == 0 {
		eff.PIDs = DefaultPIDs
	}
	if eff.Timeout == "" {
		eff.Timeout = DefaultTimeout.String()
	}
	return eff, nil
}

func validateCPUs(raw string) error {
	if raw == "" {
		return nil
	}
	if !cpusRE.MatchString(raw) {
		return fmt.Errorf("limits.cpus %q must be a positive number", raw)
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v <= 0 || v > maxCPUs {
		return fmt.Errorf("limits.cpus %q must be > 0 and <= %.1f", raw, maxCPUs)
	}
	return nil
}

func validateMemory(raw string) error {
	if raw == "" {
		return nil
	}
	if !memoryRE.MatchString(raw) {
		return fmt.Errorf("limits.memory %q must match <positive-int>[k|m|g]", raw)
	}
	b, err := parseMemoryBytes(raw)
	if err != nil || b <= 0 || b > maxMemoryBytes {
		return fmt.Errorf("limits.memory %q exceeds maximum %d bytes", raw, maxMemoryBytes)
	}
	return nil
}

func parseMemoryBytes(raw string) (int64, error) {
	mult := int64(1)
	num := raw
	switch raw[len(raw)-1] {
	case 'k', 'K':
		mult = 1 << 10
		num = raw[:len(raw)-1]
	case 'm', 'M':
		mult = 1 << 20
		num = raw[:len(raw)-1]
	case 'g', 'G':
		mult = 1 << 30
		num = raw[:len(raw)-1]
	}
	v, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return 0, err
	}
	if v > maxMemoryBytes/mult {
		return 0, fmt.Errorf("overflow")
	}
	return v * mult, nil
}

// Parse decodes a lab.yaml manifest and validates it. src is the file bytes.
func Parse(src []byte) (*Lab, error) {
	var l Lab
	if err := yaml.Unmarshal(src, &l); err != nil {
		return nil, fmt.Errorf("lab.yaml: %w", err)
	}
	if l.Tier == "" {
		l.Tier = TierAuto
	}
	if l.Network.Egress == "" {
		l.Network.Egress = EgressDeny
	}
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return &l, nil
}

// Validate checks the manifest's structural invariants. It does not cross-check
// the class against the playbook corpus; the runner does that at run time.
func (l *Lab) Validate() error {
	if !nameRE.MatchString(l.Name) {
		return fmt.Errorf("lab name %q must match %s", l.Name, nameRE)
	}
	if l.Class == "" {
		return fmt.Errorf("lab %q: class is required", l.Name)
	}
	if err := l.validateTier(); err != nil {
		return err
	}
	if err := l.validateNetwork(); err != nil {
		return err
	}
	if l.Nodes.Target.isZero() {
		return fmt.Errorf("lab %q: a target node is required", l.Name)
	}
	if err := l.validateNodesStructure(); err != nil {
		return err
	}
	if err := l.Limits.Validate(); err != nil {
		return fmt.Errorf("lab %q: %w", l.Name, err)
	}
	return nil
}

func (l *Lab) validateTier() error {
	switch l.Tier {
	case TierAuto, TierSandbox, TierPodman:
		return nil
	default:
		return fmt.Errorf("lab %q: tier %q must be one of auto|sandbox|podman", l.Name, l.Tier)
	}
}

func (l *Lab) validateNetwork() error {
	switch l.Network.Egress {
	case EgressDeny:
		if len(l.Network.Allow) > 0 {
			return fmt.Errorf("lab %q: network.allow requires network.egress=explicit-allow", l.Name)
		}
		return nil
	case EgressExplicitAllow:
		if l.Network.Internal {
			return fmt.Errorf("lab %q: network.egress=explicit-allow conflicts with network.internal=true", l.Name)
		}
		if len(l.Network.Allow) == 0 {
			return fmt.Errorf("lab %q: network.egress=explicit-allow requires at least one network.allow entry", l.Name)
		}
		for _, entry := range l.Network.Allow {
			if !egressTargetRE.MatchString(entry) {
				return fmt.Errorf("lab %q: invalid network.allow entry %q", l.Name, entry)
			}
		}
		return nil
	default:
		return fmt.Errorf("lab %q: network.egress %q must be deny|explicit-allow", l.Name, l.Network.Egress)
	}
}

func (l *Lab) validateNodesStructure() error {
	for _, entry := range l.namedNodes() {
		if entry.node.isZero() {
			continue
		}
		if err := validateNodeStructure(l.Name, entry.role, entry.node); err != nil {
			return err
		}
	}
	return nil
}

type namedNode struct {
	role string
	node *Node
}

func (l *Lab) namedNodes() []namedNode {
	return []namedNode{
		{role: "target", node: &l.Nodes.Target},
		{role: "red", node: &l.Nodes.Red},
		{role: "blue", node: &l.Nodes.Blue},
	}
}

func validateNodeStructure(labName, role string, n *Node) error {
	if hasUnsafeArg(n.Image) {
		return fmt.Errorf("lab %q: node %s image %q is invalid", labName, role, n.Image)
	}
	if hasUnsafeArg(n.Build) {
		return fmt.Errorf("lab %q: node %s build %q is invalid", labName, role, n.Build)
	}
	if err := validateArgv(labName, role, "command", n.Command); err != nil {
		return err
	}
	if err := validateArgv(labName, role, "exec", n.Exec); err != nil {
		return err
	}
	for _, port := range n.Expose {
		if port < 1 || port > 65535 {
			return fmt.Errorf("lab %q: node %s expose port %d out of range 1..65535", labName, role, port)
		}
	}
	for _, m := range n.Mounts {
		if err := validateMountStructure(labName, role, m); err != nil {
			return err
		}
	}
	return nil
}

func validateArgv(labName, role, field string, argv []string) error {
	if len(argv) == 0 {
		return nil
	}
	if argv[0] == "" || hasUnsafeArg(argv[0]) {
		return fmt.Errorf("lab %q: node %s %s[0] %q is invalid", labName, role, field, argv[0])
	}
	for i, arg := range argv {
		if strings.ContainsAny(arg, "\r\n\x00") {
			return fmt.Errorf("lab %q: node %s %s[%d] contains control characters", labName, role, field, i)
		}
	}
	return nil
}

func validateMountStructure(labName, role string, m Mount) error {
	if !m.ReadOnly {
		return fmt.Errorf("lab %q: node %s mount %q refused (host bind mounts must be read_only: true)", labName, role, m.Source)
	}
	if m.Source == "" || hasUnsafeArg(m.Source) || filepath.IsAbs(m.Source) || strings.ContainsAny(m.Source, ":,") {
		return fmt.Errorf("lab %q: node %s mount source %q must be a clean repo-relative path", labName, role, m.Source)
	}
	if !strings.HasPrefix(m.Target, "/") || strings.ContainsAny(m.Target, ":, \t\r\n\x00") || containsDotDot(m.Target) {
		return fmt.Errorf("lab %q: node %s mount target %q must be a clean absolute container path", labName, role, m.Target)
	}
	return nil
}

func hasUnsafeArg(s string) bool {
	return strings.HasPrefix(s, "-") || strings.ContainsAny(s, "\r\n\x00")
}

func containsDotDot(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

// ValidatePodman enforces Podman-tier security invariants against the repo root:
// every container node uses either a sha256-digest-pinned image or an in-repo
// build context (no path traversal or symlink escape), and any host mount is
// strictly read-only, confined to the repo, and never on the secrets deny list.
func (l *Lab) ValidatePodman(root string) error {
	if err := l.Validate(); err != nil {
		return err
	}
	if !l.Nodes.Target.hasContainerSpec() {
		return fmt.Errorf("lab %q: podman tier requires target.image (digest-pinned) or target.build", l.Name)
	}
	for _, entry := range l.namedNodes() {
		if entry.node.isZero() {
			continue
		}
		if err := l.validatePodmanNode(root, entry.role, entry.node); err != nil {
			return err
		}
	}
	return nil
}

func (l *Lab) validatePodmanNode(root, role string, n *Node) error {
	if n.Image != "" && n.Build != "" {
		return fmt.Errorf("lab %q: node %s must set either image or build, not both", l.Name, role)
	}
	if n.Image != "" && !digestImageRE.MatchString(n.Image) {
		return fmt.Errorf("lab %q: node %s image %q must be pinned by @sha256 digest", l.Name, role, n.Image)
	}
	if n.Build != "" {
		if _, err := ResolveBuildContext(root, l.Name, n.Build); err != nil {
			return fmt.Errorf("lab %q: node %s build: %w", l.Name, role, err)
		}
	}
	for _, m := range n.Mounts {
		if _, err := ResolveMountSource(root, l.Name, m.Source); err != nil {
			return fmt.Errorf("lab %q: node %s mount %q: %w", l.Name, role, m.Source, err)
		}
	}
	return nil
}

// ResolveBuildContext resolves a node's build directory inside root (checking
// the lab directory first, then the repo root), rejecting builtin targets,
// path traversal, symlink escapes outside root, and missing Containerfiles.
func ResolveBuildContext(root, labName, build string) (string, error) {
	if strings.HasPrefix(build, "builtin:") {
		return "", fmt.Errorf("build %q is a sandbox-only builtin scenario; podman tier requires a local Containerfile context or digest-pinned image", build)
	}
	dir, err := resolveConfinedPath(root, labName, build)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("build context %q must be an existing directory", build)
	}
	if err := verifyContainerfile(root, dir); err != nil {
		return "", err
	}
	return dir, nil
}

func verifyContainerfile(root, dir string) error {
	realRoot, err := canonicalDir(root)
	if err != nil {
		return err
	}
	for _, name := range []string{"Containerfile", "Dockerfile"} {
		cand := filepath.Join(dir, name)
		if _, err := os.Lstat(cand); err != nil {
			continue
		}
		realFile, err := filepath.EvalSymlinks(cand)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if !isWithin(realRoot, realFile) {
			return fmt.Errorf("%s escapes repository root via symlink", name)
		}
		return nil
	}
	return fmt.Errorf("build context %q has no Containerfile or Dockerfile", dir)
}

// ResolveMountSource resolves a read-only mount source strictly inside root,
// rejecting repo-root mounts, .git, traversal, symlink escapes, option
// injection characters (',' or ':'), and paths on secrets.Denied (including
// recursive inspection when mounting a directory).
func ResolveMountSource(root, labName, src string) (string, error) {
	if strings.ContainsAny(src, ":,") {
		return "", fmt.Errorf("path %q contains disallowed mount separator", src)
	}
	resolved, err := resolveConfinedPath(root, labName, src)
	if err != nil {
		return "", err
	}
	if hasUnsafeMountHostPath(resolved) {
		return "", fmt.Errorf("resolved path for %q contains disallowed mount separator", src)
	}
	realRoot, err := canonicalDir(root)
	if err != nil {
		return "", err
	}
	if err := checkMountRelAllowed(realRoot, resolved, src); err != nil {
		return "", err
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("path %q: %w", src, err)
	}
	if fi.IsDir() {
		if err := verifyMountDirSafe(realRoot, resolved); err != nil {
			return "", err
		}
	} else if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("path %q must be a regular file or directory", src)
	}
	return resolved, nil
}

func checkMountRelAllowed(realRoot, target, display string) error {
	rel, err := filepath.Rel(realRoot, target)
	if err != nil || !isWithin(realRoot, target) {
		return fmt.Errorf("path %q escapes repository root", display)
	}
	relSlash := filepath.ToSlash(rel)
	if relSlash == "." || relSlash == ".git" || strings.HasPrefix(relSlash, ".git/") {
		return fmt.Errorf("path %q is denied by mount policy", display)
	}
	if secrets.Denied(relSlash) || secrets.Denied(relSlash+"/x") {
		return fmt.Errorf("path %q is denied by secret policy", display)
	}
	return nil
}

func verifyMountDirSafe(realRoot, dir string) error {
	return filepath.WalkDir(dir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := checkMountRelAllowed(realRoot, p, p); err != nil {
			return err
		}
		return checkMountDirEntry(realRoot, p, d)
	})
}

func checkMountDirEntry(realRoot, p string, d os.DirEntry) error {
	mode := d.Type()
	if mode&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil {
			return fmt.Errorf("symlink %q: %w", p, err)
		}
		return checkMountRelAllowed(realRoot, resolved, p)
	}
	if !mode.IsRegular() && !mode.IsDir() {
		return fmt.Errorf("path %q is not a regular file or directory", p)
	}
	return nil
}

func hasUnsafeMountHostPath(resolved string) bool {
	if strings.ContainsAny(resolved, ",\r\n\x00") {
		return true
	}
	check := resolved
	if len(check) >= 2 && check[1] == ':' && ((check[0] >= 'A' && check[0] <= 'Z') || (check[0] >= 'a' && check[0] <= 'z')) {
		check = check[2:]
	}
	return strings.Contains(check, ":")
}

func resolveConfinedPath(root, labName, relPath string) (string, error) {
	if relPath == "" || hasUnsafeArg(relPath) || filepath.IsAbs(relPath) {
		return "", fmt.Errorf("path %q must be relative to the lab or repo root", relPath)
	}
	realRoot, err := canonicalDir(root)
	if err != nil {
		return "", err
	}
	labDir := Dir(realRoot, labName)
	cand := filepath.Join(labDir, relPath)
	if !isWithin(realRoot, filepath.Clean(cand)) {
		return "", fmt.Errorf("path %q escapes repository root", relPath)
	}
	if _, err := os.Lstat(cand); err != nil {
		alt := filepath.Join(realRoot, relPath)
		if !isWithin(realRoot, filepath.Clean(alt)) {
			return "", fmt.Errorf("path %q escapes repository root", relPath)
		}
		cand = alt
	}
	resolved, err := filepath.EvalSymlinks(cand)
	if err != nil {
		return "", fmt.Errorf("path %q: %w", relPath, err)
	}
	if !isWithin(realRoot, resolved) {
		return "", fmt.Errorf("path %q escapes repository root via symlink", relPath)
	}
	return resolved, nil
}

func canonicalDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}

func isWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
