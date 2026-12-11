package lab

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/sandbox"
)

// EnvPodmanDisable forces the Podman probe to fail closed when set to "1"
// (used by tests and sandbox-only environments).
const EnvPodmanDisable = "TB_LAB_PODMAN_DISABLE"

// podmanCandidates are fixed system directories checked before PATH so
// subprocess resolution does not rely on a writable PATH entry (Sonar go:S4036).
var podmanCandidates = []string{
	"/usr/bin/podman",
	"/bin/podman",
	"/usr/local/bin/podman",
	"/opt/homebrew/bin/podman",
}

// requiredCgroupControllers lists the cgroups v2 controllers required to
// enforce per-node resource caps (A6: --cpus, --memory, --pids-limit).
var requiredCgroupControllers = []string{"cpu", "memory", "pids"}

// Availability reports whether a tier can run here and, when it cannot, a
// specific remediation the caller surfaces instead of degrading isolation.
type Availability struct {
	Tier        Tier   `json:"tier"`
	Available   bool   `json:"available"`
	Remediation string `json:"remediation,omitempty"`
}

// podmanProbe is the podman availability check; overridable in tests.
var podmanProbe = probePodmanReal

// landlockProbe is the Landlock check behind ProbeSandbox; tests replace it to
// reach the fail-closed path on kernels that have Landlock.
var landlockProbe = sandbox.CheckLandlockSupport

// ProbeSandbox reports whether the sandbox tier can run. It requires Landlock
// on Linux; elsewhere the tier is unavailable (fail-closed).
func ProbeSandbox() Availability {
	a := Availability{Tier: TierSandbox}
	if runtime.GOOS != "linux" {
		a.Remediation = "the sandbox tier requires Linux with Landlock; this host is " + runtime.GOOS
		return a
	}
	ok, _, err := landlockProbe()
	if ok {
		a.Available = true
		return a
	}
	a.Remediation = "Landlock is unavailable on this kernel"
	if err != nil {
		a.Remediation += " (" + err.Error() + ")"
	}
	a.Remediation += "; a sandbox-tier lab needs Landlock (Linux 5.13+)"
	return a
}

// ProbePodman reports whether the rootless-Podman topology tier can run.
func ProbePodman() Availability {
	return podmanProbe()
}

// resolvePodmanBin locates the podman executable, checking fixed system paths
// before falling back to PATH.
func resolvePodmanBin() (string, error) {
	if os.Getenv(EnvPodmanDisable) == "1" {
		return "", fmt.Errorf("podman disabled via %s=1", EnvPodmanDisable)
	}
	for _, p := range podmanCandidates {
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if runtime.GOOS == "windows" || fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	p, err := exec.LookPath("podman")
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
}

type podmanInfoPayload struct {
	Host struct {
		CgroupVersion     string   `json:"cgroupVersion"`
		CgroupsVersion    string   `json:"cgroupsVersion"`
		CgroupControllers []string `json:"cgroupControllers"`
		Security          struct {
			Rootless bool `json:"rootless"`
		} `json:"security"`
	} `json:"host"`
}

func probePodmanReal() Availability {
	a := Availability{Tier: TierPodman}
	if os.Getenv(EnvPodmanDisable) == "1" {
		a.Remediation = "Podman tier is disabled via " + EnvPodmanDisable + "=1; " +
			"unset it to enable rootless Podman, or use --tier sandbox"
		return a
	}
	bin, err := resolvePodmanBin()
	if err != nil {
		a.Remediation = "podman not found in system paths or PATH; install rootless Podman (https://podman.io) " +
			"to run a topology lab, or use --tier sandbox for a single-step lab"
		return a
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return probePodmanWithRunner(ctx, &execPodmanRunner{bin: bin})
}

// probePodmanWithRunner runs `podman info --format json` via r and verifies
// rootless execution (A7) and cgroups v2 controller delegation (A6).
func probePodmanWithRunner(ctx context.Context, r podmanRunner) Availability {
	a := Availability{Tier: TierPodman}
	stdout, stderr, err := r.Run(ctx, "info", "--format", "json")
	if err != nil {
		detail := firstLine(string(stderr))
		if detail == "" {
			detail = firstLine(string(stdout))
		}
		if detail == "" {
			detail = err.Error()
		}
		a.Remediation = "`podman info` failed (" + detail + "); " +
			"ensure rootless Podman is configured, or use --tier sandbox"
		return a
	}
	var info podmanInfoPayload
	if err := json.Unmarshal(stdout, &info); err != nil {
		a.Remediation = "`podman info --format json` returned invalid JSON (" + err.Error() + "); " +
			"upgrade or reconfigure rootless Podman, or use --tier sandbox"
		return a
	}
	if !info.Host.Security.Rootless {
		a.Remediation = "Podman is not running rootless; tb lab requires rootless, daemonless Podman (A7). " +
			"Configure rootless Podman, or use --tier sandbox"
		return a
	}
	cgVer := info.Host.CgroupVersion
	if cgVer == "" {
		cgVer = info.Host.CgroupsVersion
	}
	if cgVer != "v2" {
		a.Remediation = fmt.Sprintf("Podman cgroups version is %q, require v2 for per-node resource caps (A6); "+
			"enable unified cgroups v2, or use --tier sandbox", cgVer)
		return a
	}
	if missing := missingCgroupControllers(info.Host.CgroupControllers); len(missing) > 0 {
		a.Remediation = "cgroups v2 controller delegation incomplete (missing: " + strings.Join(missing, ", ") + "); " +
			"delegate cpu, memory, and pids to user sessions (systemd Delegate=yes), or use --tier sandbox"
		return a
	}
	a.Available = true
	return a
}

func missingCgroupControllers(have []string) []string {
	present := make(map[string]bool, len(have))
	for _, c := range have {
		present[strings.TrimSpace(c)] = true
	}
	var missing []string
	for _, req := range requiredCgroupControllers {
		if !present[req] {
			missing = append(missing, req)
		}
	}
	return missing
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}
