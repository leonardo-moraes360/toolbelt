package lab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
)

type mockCall struct {
	args []string
}

type mockPodmanRunner struct {
	mu      sync.Mutex
	calls   []mockCall
	handler func(ctx context.Context, args []string) (stdout, stderr []byte, err error)
}

func (m *mockPodmanRunner) Run(ctx context.Context, args ...string) (stdout, stderr []byte, err error) {
	m.mu.Lock()
	m.calls = append(m.calls, mockCall{args: append([]string(nil), args...)})
	m.mu.Unlock()
	if m.handler != nil {
		return m.handler(ctx, args)
	}
	return nil, nil, nil
}

func (m *mockPodmanRunner) findCall(prefix ...string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.calls {
		if len(c.args) >= len(prefix) && slices.Equal(c.args[:len(prefix)], prefix) {
			return c.args
		}
	}
	return nil
}

func (m *mockPodmanRunner) allCalls() [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]string, len(m.calls))
	for i, c := range m.calls {
		out[i] = c.args
	}
	return out
}

func newTestDriver(r podmanRunner, avail bool) *PodmanDriver {
	return &PodmanDriver{
		runner: r,
		probe: func() Availability {
			if avail {
				return Availability{Tier: TierPodman, Available: true}
			}
			return Availability{Tier: TierPodman, Remediation: "podman unavailable in test"}
		},
	}
}

func makePodmanLabFixture(t *testing.T, root, name string) *Lab {
	t.Helper()
	labDir := Dir(root, name)
	if err := os.MkdirAll(labDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(labDir, "Containerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(labDir, "seed.txt"), []byte("seed"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeManifest(t, root, name, "name: "+name+"\nclass: sql-injection\ntier: podman\nnodes:\n  target:\n    build: .\n")
	return &Lab{
		Name:    name,
		Class:   "sql-injection",
		Tier:    TierPodman,
		Network: Network{Egress: EgressDeny, Internal: true},
		Nodes: Nodes{
			Target: Node{Build: ".", Expose: []int{8080}, Mounts: []Mount{{Source: "seed.txt", Target: "/seed.txt", ReadOnly: true}}},
			Red:    Node{Image: testDigest, Playbook: "red-sqli", Command: []string{"sleep", "infinity"}, Exec: []string{"/lab-red.sh"}},
			Blue:   Node{Image: testDigest, Playbook: "blue-sqli", Command: []string{"sleep", "infinity"}, Exec: []string{"/lab-blue.sh"}},
		},
		Limits: Limits{CPUs: "0.5", Memory: "256m", PIDs: 128, Timeout: "2m"},
	}
}

func assertHardenedRunArgs(t *testing.T, call []string, labName string) {
	t.Helper()
	wantFlags := []string{
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--read-only",
		"--cpus", "0.5",
		"--memory", "256m",
		"--pids-limit", "128",
		"--network", "tb-lab-" + labName + "-net",
		"tb.lab=" + labName,
	}
	for _, want := range wantFlags {
		if !slices.Contains(call, want) {
			t.Errorf("run args missing %q: %v", want, call)
		}
	}
	for _, forbidden := range []string{"-e", "--env", "--env-host", "--privileged"} {
		if slices.Contains(call, forbidden) {
			t.Errorf("run args must not contain %q: %v", forbidden, call)
		}
	}
}

func TestPodmanUpFailClosed(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "sqli-closed")
	r := &mockPodmanRunner{}
	if _, err := newTestDriver(r, false).Up(context.Background(), root, l); err == nil {
		t.Fatal("Up should fail closed when Podman is unavailable")
	}
	if len(r.allCalls()) != 0 {
		t.Fatalf("unavailable Podman must execute zero commands, got %v", r.allCalls())
	}
}

func hasReadOnlyBindMount(call []string) bool {
	joined := strings.Join(call, " ")
	return slices.Contains(call, "--mount") &&
		strings.Contains(joined, "type=bind,src=") &&
		strings.Contains(joined, ",readonly=true")
}

func TestPodmanUpHardening(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "sqli-topo")
	r := &mockPodmanRunner{}

	st, err := newTestDriver(r, true).Up(context.Background(), root, l)
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if st.Tier != TierPodman || st.Network != "tb-lab-sqli-topo-net" || len(st.Nodes) != 3 {
		t.Fatalf("unexpected state: %+v", st)
	}
	if buildArgs := r.findCall("build"); !slices.Contains(buildArgs, "--pull=never") {
		t.Errorf("build must use --pull=never: %v", buildArgs)
	}
	netArgs := r.findCall("network", "create")
	if !slices.Contains(netArgs, "--internal") || !slices.Contains(netArgs, "tb.lab=sqli-topo") {
		t.Errorf("network create missing --internal or label: %v", netArgs)
	}

	runCount := 0
	sawBindMount := false
	for _, call := range r.allCalls() {
		if len(call) > 0 && call[0] == "run" {
			runCount++
			assertHardenedRunArgs(t, call, "sqli-topo")
			sawBindMount = sawBindMount || hasReadOnlyBindMount(call)
		}
	}
	if runCount != 3 || !sawBindMount {
		t.Errorf("expected 3 hardened runs with --mount readonly=true, got runs=%d mount=%v", runCount, sawBindMount)
	}
}

func TestPodmanUpRefusesAlreadyActiveLab(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "active-up")
	if err := WriteState(root, &State{Name: l.Name, Tier: TierPodman, ProvisionedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	r := &mockPodmanRunner{}
	_, err := newTestDriver(r, true).Up(context.Background(), root, l)
	if err == nil || !strings.Contains(err.Error(), "already up") {
		t.Fatalf("Up on active lab = %v, want already-up error", err)
	}
	if len(r.allCalls()) != 0 {
		t.Fatalf("already-active Up must not tear down or invoke podman, got %v", r.allCalls())
	}
	if st, _ := ReadState(root, l.Name); st == nil {
		t.Error("existing state must remain intact when Up refuses duplicate start")
	}
}

func TestPodmanUpExplicitAllowAndRollbackOnPartialFailure(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "rollback-lab")
	l.Network = Network{Egress: EgressExplicitAllow, Internal: false, Allow: []string{"10.0.0.5:8080"}}

	var rmContainers, rmNetworks bool
	r := &mockPodmanRunner{
		handler: func(_ context.Context, args []string) ([]byte, []byte, error) {
			key := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(key, "run") && strings.Contains(key, "tb-lab-rollback-lab-red"):
				return nil, []byte("simulated red start error"), errors.New("exit 125")
			case strings.HasPrefix(key, "ps -aq"):
				return []byte("cid-target\n"), nil, nil
			case strings.HasPrefix(key, "network ls -q"):
				return []byte("nid-1\n"), nil, nil
			case strings.HasPrefix(key, "rm -f"):
				rmContainers = true
			case strings.HasPrefix(key, "network rm -f"):
				rmNetworks = true
			}
			return nil, nil, nil
		},
	}

	if _, err := newTestDriver(r, true).Up(context.Background(), root, l); err == nil {
		t.Fatal("expected error when red node fails to start")
	}
	if !rmContainers || !rmNetworks {
		t.Errorf("partial failure must roll back containers (%v) and network (%v)", rmContainers, rmNetworks)
	}
	if st, _ := ReadState(root, "rollback-lab"); st != nil {
		t.Errorf("failed Up must leave no state, got %+v", st)
	}
	if slices.Contains(r.findCall("network", "create"), "--internal") {
		t.Errorf("explicit-allow should not pass --internal")
	}
}

func newRunMockRunner(fakeSecret string) *mockPodmanRunner {
	return &mockPodmanRunner{
		handler: func(_ context.Context, args []string) ([]byte, []byte, error) {
			key := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(key, "ps -a --filter"):
				return []byte(`[{"Id":"c1","Names":["tb-lab-sqli-run-target"],"State":"running","Status":"Up 5s","Image":"local","Labels":{"tb.lab":"sqli-run","tb.lab.node":"target"}}]`), nil, nil
			case strings.HasPrefix(key, "network ls --filter"):
				return []byte(`[{"id":"n1","name":"tb-lab-sqli-run-net","labels":{"tb.lab":"sqli-run"}}]`), nil, nil
			case strings.HasPrefix(key, "exec -- tb-lab-sqli-run-red"):
				return []byte("attack=reproduced leaked=" + fakeSecret + "\n"), nil, nil
			case strings.HasPrefix(key, "logs tb-lab-sqli-run-target"):
				return []byte(`row := db.query("SELECT * FROM users WHERE user='" + user + "'") API_KEY=supersecret`), nil, nil
			case strings.HasPrefix(key, "exec -- tb-lab-sqli-run-blue"):
				return []byte("defense=detected check=blue-sqli-concat\n"), nil, nil
			}
			return nil, nil, nil
		},
	}
}

func TestPodmanStatusAndLogs(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "sqli-run")
	st := &State{
		Name: l.Name, Tier: TierPodman, Network: "tb-lab-sqli-run-net",
		Nodes:  map[string]string{"target": "tb-lab-sqli-run-target"},
		Limits: &l.Limits,
	}
	drv := newTestDriver(newRunMockRunner("ghp_1234567890abcdef1234567890abcdef"), true)

	status, err := drv.Status(context.Background(), l.Name, st)
	if err != nil || !status.Healthy || status.Network != "tb-lab-sqli-run-net" || len(status.Nodes) != 1 {
		t.Fatalf("Status = (%+v, %v)", status, err)
	}
	nodeLogs, err := drv.Logs(context.Background(), l.Name, "target")
	if err != nil || len(nodeLogs) != 1 || strings.Contains(nodeLogs[0].Output, "supersecret") {
		t.Fatalf("Logs(target) = (%+v, %v)", nodeLogs, err)
	}
	allLogs, err := drv.Logs(context.Background(), l.Name, "")
	if err != nil || len(allLogs) != 1 {
		t.Fatalf("Logs(all) = (%+v, %v)", allLogs, err)
	}
	if _, err := drv.Logs(context.Background(), l.Name, "evil"); err == nil {
		t.Error("Logs must reject unknown node role")
	}
}

func TestPodmanRunAndSecretRedaction(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "sqli-run")
	st := &State{
		Name: l.Name, Tier: TierPodman, Network: "tb-lab-sqli-run-net",
		Nodes: map[string]string{
			"target": "tb-lab-sqli-run-target",
			"red":    "tb-lab-sqli-run-red",
			"blue":   "tb-lab-sqli-run-blue",
		},
		Limits: &l.Limits,
	}
	fakeSecret := "ghp_1234567890abcdef1234567890abcdef"
	v, err := newTestDriver(newRunMockRunner(fakeSecret), true).Run(context.Background(), root, l, st)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if v.Attack != scenario.AttackReproduced || v.Defense != DefenseDetected || v.MatchedCheck == "" {
		t.Fatalf("Verdict = %+v", v)
	}
	if strings.Contains(v.Observable, fakeSecret) || strings.Contains(v.Detail, fakeSecret) || strings.Contains(v.Observable, "supersecret") {
		t.Fatalf("secrets leaked in verdict: detail=%q observable=%q", v.Detail, v.Observable)
	}
	if !strings.Contains(v.Observable, "[REDACTED]") {
		t.Errorf("expected redacted placeholder in observable: %q", v.Observable)
	}
}

func TestPodmanRunTimeout(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "timeout-lab")
	l.Limits.Timeout = "20ms"
	st := &State{Name: l.Name, Tier: TierPodman, Nodes: map[string]string{"target": "tb-lab-timeout-lab-target"}}

	r := &mockPodmanRunner{
		handler: func(ctx context.Context, _ []string) ([]byte, []byte, error) {
			<-ctx.Done()
			return nil, nil, ctx.Err()
		},
	}
	_, err := newTestDriver(r, true).Run(context.Background(), root, l, st)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestPodmanVerifyDetectsOrphans(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "active-lab")
	if err := WriteState(root, &State{Name: l.Name, Tier: TierPodman, ProvisionedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	r := &mockPodmanRunner{
		handler: func(_ context.Context, args []string) ([]byte, []byte, error) {
			key := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(key, "ps -a"):
				return []byte(`[
					{"Id":"c1","Names":["tb-lab-active-lab-target"],"Labels":{"tb.lab":"active-lab"}},
					{"Id":"c2","Names":["tb-lab-crashed-target"],"Labels":{"tb.lab":"crashed"}}
				]`), nil, nil
			case strings.HasPrefix(key, "network ls"):
				return []byte(`[{"id":"n2","name":"tb-lab-crashed-net","labels":{"tb.lab":"crashed"}}]`), nil, nil
			case strings.HasPrefix(key, "volume ls"):
				return []byte(`[{"Name":"tb-lab-crashed-vol","Labels":{"tb.lab":"crashed"}}]`), nil, nil
			}
			return nil, nil, nil
		},
	}
	rep, err := newTestDriver(r, true).Verify(context.Background(), root)
	if err != nil || !rep.Checked || len(rep.Orphans) != 3 {
		t.Fatalf("Verify = (%+v, %v), want 3 orphans", rep, err)
	}
	unavailRep, err := newTestDriver(r, false).Verify(context.Background(), root)
	if err != nil || unavailRep.Checked || len(unavailRep.Orphans) != 0 {
		t.Fatalf("Verify unavailable = (%+v, %v)", unavailRep, err)
	}
}

func TestPodmanDownConvergesOnPartialFailure(t *testing.T) {
	root := tempRepo(t)
	l := makePodmanLabFixture(t, root, "down-lab")
	if err := WriteState(root, &State{Name: l.Name, Tier: TierPodman, ProvisionedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	var removedNet, removedVol bool
	r := &mockPodmanRunner{
		handler: func(_ context.Context, args []string) ([]byte, []byte, error) {
			key := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(key, "ps -aq"):
				return []byte("c1\n"), nil, nil
			case strings.HasPrefix(key, "rm -f"):
				return nil, []byte("busy container"), errors.New("exit 1")
			case strings.HasPrefix(key, "network ls -q"):
				return []byte("n1\n"), nil, nil
			case strings.HasPrefix(key, "network rm -f"):
				removedNet = true
			case strings.HasPrefix(key, "volume ls -q"):
				return []byte("v1\n"), nil, nil
			case strings.HasPrefix(key, "volume rm -f"):
				removedVol = true
			}
			return nil, nil, nil
		},
	}
	if err := newTestDriver(r, true).Down(context.Background(), root, l.Name); err == nil {
		t.Fatal("expected partial error to be surfaced after converging cleanup")
	}
	if !removedNet || !removedVol {
		t.Errorf("Down must remove network (%v) and volume (%v) even after container rm error", removedNet, removedVol)
	}
	if st, _ := ReadState(root, l.Name); st != nil {
		t.Errorf("Down must still remove local state on partial container error, got %+v", st)
	}
}

func TestCleanPodmanEnvStripsHostSecrets(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_secretvalue12345678901234567890")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "aws-secret")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-secret")

	joined := strings.Join(cleanPodmanEnv(), "\n")
	for _, secret := range []string{"GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "ANTHROPIC_API_KEY", "aws-secret", "sk-ant-secret"} {
		if strings.Contains(joined, secret) {
			t.Errorf("cleanPodmanEnv leaked %q", secret)
		}
	}
}

func TestSeedSQLiPodmanManifestValid(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	l, err := Load(root, "sqli-podman")
	if err != nil {
		t.Fatalf("Load sqli-podman: %v", err)
	}
	tier, err := ResolveTier(l, "")
	if err != nil || tier != TierPodman {
		t.Fatalf("ResolveTier = (%q, %v), want podman", tier, err)
	}
	if err := l.ValidatePodman(root); err != nil {
		t.Fatalf("ValidatePodman(sqli-podman): %v", err)
	}
	if l.Network.Egress != EgressDeny || !l.Network.Internal {
		t.Errorf("sqli-podman must enforce egress=deny and internal=true: %+v", l.Network)
	}
	cf, err := os.ReadFile(filepath.Join(Dir(root, "sqli-podman"), "Containerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cf), "ENTRYPOINT") || !strings.Contains(string(cf), "CMD ") {
		t.Errorf("sqli-podman Containerfile must use CMD (not ENTRYPOINT) so node command overrides work")
	}
}

func TestPodmanLiveLifecycle(t *testing.T) {
	if os.Getenv("TB_LAB_PODMAN_LIVE") != "1" {
		t.Skip("set TB_LAB_PODMAN_LIVE=1 to run live rootless Podman integration test")
	}
	avail := ProbePodman()
	if !avail.Available {
		t.Skipf("rootless Podman unavailable: %s", avail.Remediation)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	t.Setenv(EnvStateDir, t.TempDir())
	l, err := Load(root, "sqli-podman")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ctx := context.Background()
	defer func() { _ = DownPodman(ctx, root, l.Name) }()

	st, err := UpPodman(ctx, root, l)
	if err != nil {
		t.Fatalf("UpPodman: %v", err)
	}
	v, err := RunPodman(ctx, root, l, st)
	if err != nil {
		t.Fatalf("RunPodman: %v", err)
	}
	if v.Attack != scenario.AttackReproduced || v.Defense != DefenseDetected {
		t.Fatalf("live verdict = %+v, want reproduced/detected", v)
	}
	if err := DownPodman(ctx, root, l.Name); err != nil {
		t.Fatalf("DownPodman: %v", err)
	}
	rep, err := VerifyPodman(ctx, root)
	if err != nil || len(rep.Orphans) > 0 {
		t.Fatalf("VerifyPodman after Down = (%+v, %v)", rep, err)
	}
}
