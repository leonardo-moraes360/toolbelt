package lab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

const (
	labelLab     = "tb.lab"
	labelNode    = "tb.lab.node"
	labelManaged = "tb.lab.managed"

	podmanTeardownTimeout = 30 * time.Second
	defaultRedExec        = "/usr/local/bin/lab-red.sh"
	defaultBlueExec       = "/usr/local/bin/lab-blue.sh"
)

// podmanRunner abstracts subprocess execution of the rootless podman CLI so
// the driver stays 100% unit-testable without a host Podman installation.
type podmanRunner interface {
	Run(ctx context.Context, args ...string) (stdout, stderr []byte, err error)
}

// execPodmanRunner executes the resolved podman binary with a stripped
// environment that never propagates host secrets or arbitrary env vars (A5).
type execPodmanRunner struct {
	bin string
}

func (r *execPodmanRunner) Run(ctx context.Context, args ...string) (stdout, stderr []byte, err error) {
	bin := r.bin
	if bin == "" {
		bin, err = resolvePodmanBin()
		if err != nil {
			return nil, nil, err
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // binary resolved from fixed system paths first
	cmd.Env = cleanPodmanEnv()
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

// podmanEnvAllowlist holds only the minimal non-secret OS/XDG variables
// rootless Podman needs to locate its user runtime and storage directories.
var podmanEnvAllowlist = []string{
	"HOME",
	"USER",
	"LOGNAME",
	"XDG_RUNTIME_DIR",
	"XDG_CONFIG_HOME",
	"XDG_DATA_HOME",
	"XDG_CACHE_HOME",
	"TMPDIR",
}

// cleanPodmanEnv returns a minimal environment for invoking the podman CLI,
// ensuring no host secrets, tokens, or arbitrary env vars leak (A5).
func cleanPodmanEnv() []string {
	env := make([]string, 0, len(podmanEnvAllowlist)+1)
	if runtime.GOOS != "windows" {
		env = append(env, "PATH=/usr/bin:/bin:/usr/local/bin")
	}
	for _, k := range podmanEnvAllowlist {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// PodmanDriver manages multi-node rootless Podman labs.
type PodmanDriver struct {
	runner podmanRunner
	probe  func() Availability
}

// newPodmanDriver builds the default production driver. Tests override
// defaultDriver or construct PodmanDriver directly with a mock runner.
var defaultPodmanDriver = func() *PodmanDriver {
	return &PodmanDriver{
		runner: &execPodmanRunner{},
		probe:  ProbePodman,
	}
}

// PodmanNodeStatus describes one container node in a Podman lab.
type PodmanNodeStatus struct {
	Role      string `json:"role"`
	Container string `json:"container"`
	State     string `json:"state"`
	Status    string `json:"status,omitempty"`
	Image     string `json:"image,omitempty"`
}

// PodmanStatus reports live container/network state for a Podman lab.
type PodmanStatus struct {
	Lab     string             `json:"lab"`
	Network string             `json:"network,omitempty"`
	Healthy bool               `json:"healthy"`
	Nodes   []PodmanNodeStatus `json:"nodes"`
	Limits  *Limits            `json:"limits,omitempty"`
}

// PodmanNodeLog holds redacted logs collected from a single node container.
type PodmanNodeLog struct {
	Role      string `json:"role"`
	Container string `json:"container"`
	Output    string `json:"output"`
}

// PodmanOrphan describes a leftover container, network, or volume tagged with
// tb.lab that has no matching active lab state or manifest.
type PodmanOrphan struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Lab  string `json:"lab"`
}

// PodmanVerifyReport summarizes Podman-tier orphan detection for `tb lab verify`.
type PodmanVerifyReport struct {
	Checked bool           `json:"checked"`
	Orphans []PodmanOrphan `json:"orphans,omitempty"`
}

// UpPodman provisions a multi-node Podman lab with fail-closed probe,
// internal egress-deny network, cgroups v2 limits, and automatic rollback on
// partial failure.
func UpPodman(ctx context.Context, root string, l *Lab) (*State, error) {
	return defaultPodmanDriver().Up(ctx, root, l)
}

// StatusPodman queries live Podman containers and network for a lab.
func StatusPodman(ctx context.Context, name string, st *State) (*PodmanStatus, error) {
	return defaultPodmanDriver().Status(ctx, name, st)
}

// RunPodman executes the red attack step and blue detection step against a
// provisioned Podman lab and returns a redacted Verdict.
func RunPodman(ctx context.Context, root string, l *Lab, st *State) (*Verdict, error) {
	return defaultPodmanDriver().Run(ctx, root, l, st)
}

// LogsPodman collects redacted logs for one node ("target"|"red"|"blue") or
// all nodes of a Podman lab when node is empty.
func LogsPodman(ctx context.Context, name, node string) ([]PodmanNodeLog, error) {
	return defaultPodmanDriver().Logs(ctx, name, node)
}

// DownPodman tears down all Podman containers, networks, and volumes labeled
// with tb.lab=<name> and removes the lab's runtime state.
func DownPodman(ctx context.Context, root, name string) error {
	return defaultPodmanDriver().Down(ctx, root, name)
}

// VerifyPodman detects orphaned Podman resources tagged with tb.lab.
func VerifyPodman(ctx context.Context, root string) (*PodmanVerifyReport, error) {
	return defaultPodmanDriver().Verify(ctx, root)
}

// Up provisions the lab topology on rootless Podman.
func (d *PodmanDriver) Up(ctx context.Context, root string, l *Lab) (*State, error) {
	if err := d.requireAvailable(); err != nil {
		return nil, err
	}
	if err := l.ValidatePodman(root); err != nil {
		return nil, err
	}
	lim, err := l.Limits.Effective()
	if err != nil {
		return nil, fmt.Errorf("lab %q: %w", l.Name, err)
	}
	existing, err := ReadState(root, l.Name)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("lab %q is already up (%s tier); run `tb lab down %s` first", l.Name, existing.Tier, l.Name)
	}

	ok := false
	defer func() {
		if !ok {
			cleanCtx, cancel := context.WithTimeout(context.Background(), podmanTeardownTimeout)
			defer cancel()
			_ = d.teardownResources(cleanCtx, l.Name)
		}
	}()

	images, err := d.prepareNodeImages(ctx, root, l)
	if err != nil {
		return nil, err
	}
	netName := podmanNetName(l.Name)
	if err := d.createNetwork(ctx, l, netName); err != nil {
		return nil, err
	}
	nodes, err := d.startNodes(ctx, root, l, netName, lim, images)
	if err != nil {
		return nil, err
	}

	st := &State{
		Name:          l.Name,
		Tier:          TierPodman,
		ProvisionedAt: time.Now().UTC(),
		Network:       netName,
		Egress:        l.Network.Egress,
		EgressAllow:   append([]string(nil), l.Network.Allow...),
		Nodes:         nodes,
		Limits:        &lim,
	}
	if err := WriteState(root, st); err != nil {
		return nil, err
	}
	ok = true
	return st, nil
}

func (d *PodmanDriver) requireAvailable() error {
	avail := d.probe()
	if !avail.Available {
		return fmt.Errorf("podman tier unavailable: %s", avail.Remediation)
	}
	return nil
}

func (d *PodmanDriver) prepareNodeImages(ctx context.Context, root string, l *Lab) (map[string]string, error) {
	images := make(map[string]string, 3)
	for _, entry := range l.namedNodes() {
		if !entry.node.hasContainerSpec() {
			continue
		}
		if entry.node.Image != "" {
			images[entry.role] = entry.node.Image
			continue
		}
		buildDir, err := ResolveBuildContext(root, l.Name, entry.node.Build)
		if err != nil {
			return nil, fmt.Errorf("lab %q node %s: %w", l.Name, entry.role, err)
		}
		tag := podmanLocalImage(l.Name, entry.role)
		args := []string{
			"build",
			"--pull=never",
			"--label", labelLab + "=" + l.Name,
			"--label", labelNode + "=" + entry.role,
			"--label", labelManaged + "=true",
			"--tag", tag,
			buildDir,
		}
		if err := d.runChecked(ctx, "build "+entry.role, args...); err != nil {
			return nil, err
		}
		images[entry.role] = tag
	}
	return images, nil
}

func (d *PodmanDriver) createNetwork(ctx context.Context, l *Lab, netName string) error {
	args := []string{
		"network", "create",
		"--label", labelLab + "=" + l.Name,
		"--label", labelManaged + "=true",
	}
	if l.Network.Egress == EgressDeny {
		args = append(args, "--internal")
	} else {
		log.Warn("lab podman explicit egress allow enabled",
			"lab", l.Name,
			"egress", string(l.Network.Egress),
			"allow", strings.Join(l.Network.Allow, ","),
		)
		args = append(args, "--label", "tb.lab.egress=explicit-allow")
	}
	args = append(args, netName)
	return d.runChecked(ctx, "create network "+netName, args...)
}

func (d *PodmanDriver) startNodes(
	ctx context.Context,
	root string,
	l *Lab,
	netName string,
	lim Limits,
	images map[string]string,
) (map[string]string, error) {
	started := make(map[string]string, len(images))
	for _, entry := range l.namedNodes() {
		img, ok := images[entry.role]
		if !ok {
			continue
		}
		args, err := buildPodmanRunArgs(root, l.Name, entry.role, entry.node, netName, lim, img)
		if err != nil {
			return nil, err
		}
		if err := d.runChecked(ctx, "start node "+entry.role, args...); err != nil {
			return nil, err
		}
		started[entry.role] = podmanContainerName(l.Name, entry.role)
	}
	return started, nil
}

func buildPodmanRunArgs(
	root, labName, role string,
	node *Node,
	netName string,
	lim Limits,
	image string,
) ([]string, error) {
	cName := podmanContainerName(labName, role)
	args := []string{
		"run", "-d",
		"--name", cName,
		"--hostname", role,
		"--network", netName,
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--read-only",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=64m",
		"--cpus", lim.CPUs,
		"--memory", lim.Memory,
		"--pids-limit", strconv.Itoa(lim.PIDs),
		"--label", labelLab + "=" + labName,
		"--label", labelNode + "=" + role,
		"--label", labelManaged + "=true",
	}
	for _, m := range node.Mounts {
		src, err := ResolveMountSource(root, labName, m.Source)
		if err != nil {
			return nil, fmt.Errorf("lab %q node %s mount %q: %w", labName, role, m.Source, err)
		}
		args = append(args, "--mount", "type=bind,src="+src+",dst="+m.Target+",readonly=true")
	}
	args = append(args, image)
	args = append(args, node.Command...)
	return args, nil
}

// Status queries containers and networks labeled for name.
func (d *PodmanDriver) Status(ctx context.Context, name string, st *State) (*PodmanStatus, error) {
	if !nameRE.MatchString(name) {
		return nil, fmt.Errorf("invalid lab name %q", name)
	}
	if err := d.requireAvailable(); err != nil {
		return nil, err
	}
	containers, err := d.listContainersJSON(ctx, labelLab+"="+name)
	if err != nil {
		return nil, err
	}
	nets, err := d.listNetworksJSON(ctx, labelLab+"="+name)
	if err != nil {
		return nil, err
	}
	ps := &PodmanStatus{
		Lab:   name,
		Nodes: make([]PodmanNodeStatus, 0, len(containers)),
	}
	if st != nil {
		ps.Limits = st.Limits
	}
	if len(nets) > 0 {
		ps.Network = nets[0].Name
	}
	targetRunning := false
	for i := range containers {
		c := &containers[i]
		role := c.Labels[labelNode]
		if role == "" {
			role = inferRole(name, c.firstName())
		}
		ps.Nodes = append(ps.Nodes, PodmanNodeStatus{
			Role:      role,
			Container: c.firstName(),
			State:     c.State,
			Status:    c.Status,
			Image:     c.Image,
		})
		if role == "target" && isContainerRunning(c.State, c.Status) {
			targetRunning = true
		}
	}
	sort.Slice(ps.Nodes, func(i, j int) bool { return ps.Nodes[i].Role < ps.Nodes[j].Role })
	ps.Healthy = targetRunning && ps.Network != ""
	return ps, nil
}

// Run executes the red step against target on the private network and evaluates
// the blue detector, applying limits.timeout and redacting all outputs.
func (d *PodmanDriver) Run(ctx context.Context, root string, l *Lab, st *State) (*Verdict, error) {
	if err := d.requireAvailable(); err != nil {
		return nil, err
	}
	if st == nil || st.Tier != TierPodman {
		return nil, fmt.Errorf("lab %q is not provisioned on the podman tier", l.Name)
	}
	timeout, err := l.Limits.TimeoutDuration()
	if err != nil {
		return nil, fmt.Errorf("lab %q: %w", l.Name, err)
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	redRes, err := d.execRedStep(runCtx, l, st)
	if err != nil {
		return nil, err
	}
	targetLog := d.collectTargetLog(runCtx, st)
	blueRes, err := d.execBlueStep(runCtx, l, st)
	if err != nil {
		return nil, err
	}

	observable := joinNonEmpty("\n", redRes.output, targetLog, blueRes.output)
	observable, _ = secrets.Redact(observable)
	detail, _ := secrets.Redact(redRes.detail)

	defense, matchedCheck, err := evaluatePodmanDefense(l, observable, blueRes.detected, blueRes.check)
	if err != nil {
		return nil, err
	}
	return &Verdict{
		Lab:          l.Name,
		Class:        l.Class,
		Tier:         TierPodman,
		Attack:       redRes.attack,
		Defense:      defense,
		MatchedCheck: matchedCheck,
		Detail:       detail,
		Observable:   observable,
	}, nil
}

type redStepResult struct {
	output string
	attack scenario.Attack
	detail string
}

type blueStepResult struct {
	output   string
	detected bool
	check    string
}

func (d *PodmanDriver) execRedStep(ctx context.Context, l *Lab, st *State) (redStepResult, error) {
	container := st.Nodes["red"]
	if container == "" {
		container = st.Nodes["target"]
	}
	if container == "" {
		return redStepResult{attack: scenario.AttackFailed}, fmt.Errorf("lab %q: no running target or red container in state", l.Name)
	}
	cmd := l.Nodes.Red.Exec
	if len(cmd) == 0 {
		cmd = []string{defaultRedExec}
	}
	args := append([]string{"exec", "--", container}, cmd...)
	stdout, stderr, err := d.runner.Run(ctx, args...)
	if ctx.Err() != nil {
		return redStepResult{attack: scenario.AttackFailed}, fmt.Errorf("lab %q red step timed out: %w", l.Name, ctx.Err())
	}
	combined, _ := secrets.Redact(joinNonEmpty("\n", string(stdout), string(stderr)))
	if err != nil || strings.Contains(combined, "attack=failed") {
		detail := firstLine(combined)
		if detail == "" && err != nil {
			detail = err.Error()
		}
		return redStepResult{output: combined, attack: scenario.AttackFailed, detail: "red step failed: " + detail}, nil
	}
	detail := firstLine(combined)
	if detail == "" {
		detail = "red step succeeded against target on internal network"
	}
	return redStepResult{output: combined, attack: scenario.AttackReproduced, detail: detail}, nil
}

func (d *PodmanDriver) collectTargetLog(ctx context.Context, st *State) string {
	target := st.Nodes["target"]
	if target == "" {
		return ""
	}
	stdout, stderr, _ := d.runner.Run(ctx, "logs", target)
	out, _ := secrets.Redact(joinNonEmpty("\n", string(stdout), string(stderr)))
	return out
}

func (d *PodmanDriver) execBlueStep(ctx context.Context, l *Lab, st *State) (blueStepResult, error) {
	container := st.Nodes["blue"]
	if container == "" {
		return blueStepResult{}, nil
	}
	cmd := l.Nodes.Blue.Exec
	if len(cmd) == 0 {
		cmd = []string{defaultBlueExec}
	}
	args := append([]string{"exec", "--", container}, cmd...)
	stdout, stderr, err := d.runner.Run(ctx, args...)
	if ctx.Err() != nil {
		return blueStepResult{}, fmt.Errorf("lab %q blue step timed out: %w", l.Name, ctx.Err())
	}
	combined, _ := secrets.Redact(joinNonEmpty("\n", string(stdout), string(stderr)))
	if err != nil || strings.Contains(combined, "defense=missed") {
		return blueStepResult{output: combined}, nil
	}
	if strings.Contains(combined, "defense=detected") {
		return blueStepResult{
			output:   combined,
			detected: true,
			check:    extractMarker(combined, "check=", l.Nodes.Blue.Playbook),
		}, nil
	}
	return blueStepResult{output: combined}, nil
}

func evaluatePodmanDefense(l *Lab, observable string, blueDetected bool, blueCheck string) (Defense, string, error) {
	defense, matched, err := matchBlueChecks(l.Class, observable)
	if err != nil {
		return DefenseMissed, "", fmt.Errorf("lab %q: %w", l.Name, err)
	}
	if defense == DefenseDetected {
		return defense, matched, nil
	}
	if blueDetected {
		if blueCheck == "" {
			blueCheck = "podman:blue"
		}
		return DefenseDetected, blueCheck, nil
	}
	return DefenseMissed, "", nil
}

// Logs collects redacted logs for one node or all active nodes of a Podman lab.
func (d *PodmanDriver) Logs(ctx context.Context, name, node string) ([]PodmanNodeLog, error) {
	if !nameRE.MatchString(name) {
		return nil, fmt.Errorf("invalid lab name %q", name)
	}
	if err := validateNodeRoleFilter(node); err != nil {
		return nil, err
	}
	if err := d.requireAvailable(); err != nil {
		return nil, err
	}
	if node != "" {
		cName := podmanContainerName(name, node)
		out, err := d.containerLogs(ctx, cName)
		if err != nil {
			return nil, err
		}
		return []PodmanNodeLog{{Role: node, Container: cName, Output: out}}, nil
	}
	containers, err := d.listContainersJSON(ctx, labelLab+"="+name)
	if err != nil {
		return nil, err
	}
	logs := make([]PodmanNodeLog, 0, len(containers))
	for i := range containers {
		c := &containers[i]
		cName := c.firstName()
		role := c.Labels[labelNode]
		if role == "" {
			role = inferRole(name, cName)
		}
		out, err := d.containerLogs(ctx, cName)
		if err != nil {
			return nil, err
		}
		logs = append(logs, PodmanNodeLog{Role: role, Container: cName, Output: out})
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].Role < logs[j].Role })
	return logs, nil
}

func (d *PodmanDriver) containerLogs(ctx context.Context, container string) (string, error) {
	stdout, stderr, err := d.runner.Run(ctx, "logs", container)
	combined, _ := secrets.Redact(joinNonEmpty("\n", string(stdout), string(stderr)))
	if err != nil {
		return "", fmt.Errorf("podman logs %s: %s", container, firstLine(combined))
	}
	return combined, nil
}

// Down tears down all containers, networks, and volumes labeled with
// tb.lab=<name>, converging even on partial failure, and removes runtime state.
func (d *PodmanDriver) Down(ctx context.Context, root, name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid lab name %q", name)
	}
	if err := d.requireAvailable(); err != nil {
		return err
	}
	resErr := d.teardownResources(ctx, name)
	stateErr := RemoveState(root, name)
	return errors.Join(resErr, stateErr)
}

func (d *PodmanDriver) teardownResources(ctx context.Context, name string) error {
	filter := labelLab + "=" + name
	var errs []error
	if err := d.removeLabeled(ctx, []string{"ps", "-aq", "--filter", "label=" + filter}, []string{"rm", "-f"}); err != nil {
		errs = append(errs, err)
	}
	if err := d.removeLabeled(ctx, []string{"network", "ls", "-q", "--filter", "label=" + filter}, []string{"network", "rm", "-f"}); err != nil {
		errs = append(errs, err)
	}
	if err := d.removeLabeled(ctx, []string{"volume", "ls", "-q", "--filter", "label=" + filter}, []string{"volume", "rm", "-f"}); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (d *PodmanDriver) removeLabeled(ctx context.Context, listArgs, rmPrefix []string) error {
	stdout, stderr, err := d.runner.Run(ctx, listArgs...)
	if err != nil {
		return fmt.Errorf("podman %s: %s", strings.Join(listArgs, " "), firstErrDetail(stderr, stdout, err))
	}
	ids := nonEmptyLines(string(stdout))
	if len(ids) == 0 {
		return nil
	}
	args := make([]string, 0, len(rmPrefix)+len(ids))
	args = append(args, rmPrefix...)
	args = append(args, ids...)
	return d.runChecked(ctx, strings.Join(rmPrefix, " "), args...)
}

// Verify checks Podman for containers, networks, or volumes carrying the tb.lab
// label that have no matching active Podman state or manifest.
func (d *PodmanDriver) Verify(ctx context.Context, root string) (*PodmanVerifyReport, error) {
	if !d.probe().Available {
		return &PodmanVerifyReport{Checked: false}, nil
	}
	active, err := activePodmanLabs(root)
	if err != nil {
		return nil, err
	}
	orphans, err := d.findOrphans(ctx, active)
	if err != nil {
		return nil, err
	}
	sort.Slice(orphans, func(i, j int) bool {
		if orphans[i].Lab != orphans[j].Lab {
			return orphans[i].Lab < orphans[j].Lab
		}
		if orphans[i].Kind != orphans[j].Kind {
			return orphans[i].Kind < orphans[j].Kind
		}
		return orphans[i].Name < orphans[j].Name
	})
	return &PodmanVerifyReport{Checked: true, Orphans: orphans}, nil
}

func activePodmanLabs(root string) (map[string]bool, error) {
	provisioned, err := Provisioned(root)
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool, len(provisioned))
	for _, name := range provisioned {
		st, err := ReadState(root, name)
		if err != nil || st == nil {
			continue
		}
		if st.Tier == TierPodman && ManifestExists(root, name) {
			active[name] = true
		}
	}
	return active, nil
}

func (d *PodmanDriver) findOrphans(ctx context.Context, active map[string]bool) ([]PodmanOrphan, error) {
	cOrphans, err := d.containerOrphans(ctx, active)
	if err != nil {
		return nil, err
	}
	nOrphans, err := d.networkOrphans(ctx, active)
	if err != nil {
		return nil, err
	}
	vOrphans, err := d.volumeOrphans(ctx, active)
	if err != nil {
		return nil, err
	}
	orphans := make([]PodmanOrphan, 0, len(cOrphans)+len(nOrphans)+len(vOrphans))
	orphans = append(orphans, cOrphans...)
	orphans = append(orphans, nOrphans...)
	orphans = append(orphans, vOrphans...)
	return orphans, nil
}

func (d *PodmanDriver) containerOrphans(ctx context.Context, active map[string]bool) ([]PodmanOrphan, error) {
	containers, err := d.listContainersJSON(ctx, labelLab)
	if err != nil {
		return nil, err
	}
	var orphans []PodmanOrphan
	for i := range containers {
		c := &containers[i]
		if labName := c.Labels[labelLab]; labName != "" && !active[labName] {
			orphans = append(orphans, PodmanOrphan{Kind: "container", ID: c.ID, Name: c.firstName(), Lab: labName})
		}
	}
	return orphans, nil
}

func (d *PodmanDriver) networkOrphans(ctx context.Context, active map[string]bool) ([]PodmanOrphan, error) {
	nets, err := d.listNetworksJSON(ctx, labelLab)
	if err != nil {
		return nil, err
	}
	var orphans []PodmanOrphan
	for _, n := range nets {
		if labName := n.Labels[labelLab]; labName != "" && !active[labName] {
			orphans = append(orphans, PodmanOrphan{Kind: "network", ID: n.ID, Name: n.Name, Lab: labName})
		}
	}
	return orphans, nil
}

func (d *PodmanDriver) volumeOrphans(ctx context.Context, active map[string]bool) ([]PodmanOrphan, error) {
	vols, err := d.listVolumesJSON(ctx, labelLab)
	if err != nil {
		return nil, err
	}
	var orphans []PodmanOrphan
	for _, v := range vols {
		if labName := v.Labels[labelLab]; labName != "" && !active[labName] {
			orphans = append(orphans, PodmanOrphan{Kind: "volume", Name: v.Name, Lab: labName})
		}
	}
	return orphans, nil
}

type podmanContainerJSON struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
}

func (c *podmanContainerJSON) firstName() string {
	if len(c.Names) > 0 {
		return c.Names[0]
	}
	return c.ID
}

type podmanNetworkJSON struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

type podmanVolumeJSON struct {
	Name   string            `json:"Name"`
	Labels map[string]string `json:"Labels"`
}

func (d *PodmanDriver) listContainersJSON(ctx context.Context, labelFilter string) ([]podmanContainerJSON, error) {
	return listPodmanJSON[podmanContainerJSON](ctx, d.runner, "ps", "-a", "--filter", "label="+labelFilter, "--format", "json")
}

func (d *PodmanDriver) listNetworksJSON(ctx context.Context, labelFilter string) ([]podmanNetworkJSON, error) {
	return listPodmanJSON[podmanNetworkJSON](ctx, d.runner, "network", "ls", "--filter", "label="+labelFilter, "--format", "json")
}

func (d *PodmanDriver) listVolumesJSON(ctx context.Context, labelFilter string) ([]podmanVolumeJSON, error) {
	return listPodmanJSON[podmanVolumeJSON](ctx, d.runner, "volume", "ls", "--filter", "label="+labelFilter, "--format", "json")
}

func listPodmanJSON[T any](ctx context.Context, r podmanRunner, args ...string) ([]T, error) {
	stdout, stderr, err := r.Run(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("podman %s: %s", strings.Join(args, " "), firstErrDetail(stderr, stdout, err))
	}
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var out []T
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return nil, fmt.Errorf("podman %s json: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

func (d *PodmanDriver) runChecked(ctx context.Context, op string, args ...string) error {
	stdout, stderr, err := d.runner.Run(ctx, args...)
	if err != nil {
		return fmt.Errorf("podman %s: %s", op, firstErrDetail(stderr, stdout, err))
	}
	return nil
}

func podmanNetName(labName string) string {
	return "tb-lab-" + labName + "-net"
}

func podmanContainerName(labName, role string) string {
	return "tb-lab-" + labName + "-" + role
}

func podmanLocalImage(labName, role string) string {
	return "localhost/tb-lab-" + labName + "-" + role + ":local"
}

func inferRole(labName, containerName string) string {
	prefix := "tb-lab-" + labName + "-"
	if strings.HasPrefix(containerName, prefix) {
		return strings.TrimPrefix(containerName, prefix)
	}
	return containerName
}

func validateNodeRoleFilter(node string) error {
	switch node {
	case "", "target", "red", "blue":
		return nil
	default:
		return fmt.Errorf("invalid node %q: must be target|red|blue", node)
	}
}

func isContainerRunning(state, status string) bool {
	return strings.EqualFold(state, "running") || strings.HasPrefix(strings.ToLower(status), "up")
}

func firstErrDetail(stderr, stdout []byte, err error) string {
	for _, raw := range []string{string(stderr), string(stdout)} {
		if line := firstLine(raw); line != "" {
			redacted, _ := secrets.Redact(line)
			return redacted
		}
	}
	if err != nil {
		redacted, _ := secrets.Redact(err.Error())
		return redacted
	}
	return "unknown error"
}

func joinNonEmpty(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			kept = append(kept, t)
		}
	}
	return strings.Join(kept, sep)
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func extractMarker(text, prefix, fallback string) string {
	for _, tok := range strings.Fields(text) {
		if strings.HasPrefix(tok, prefix) {
			if val := strings.TrimPrefix(tok, prefix); val != "" {
				return val
			}
		}
	}
	return fallback
}
