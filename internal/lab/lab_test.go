package lab

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testDigest = "docker.io/library/alpine@sha256:de4fe7064d8f98419ea6b49190df1abbf43450c1702eeb864fe9ced453c1cc5f"

func TestParseValidManifest(t *testing.T) {
	src := []byte(`name: sqli
class: sql-injection
tier: sandbox
network:
  egress: deny
nodes:
  target:
    build: builtin:sql-injection
    expose: [8080]
limits:
  timeout: "5m"
`)
	l, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if l.Name != "sqli" || l.Class != "sql-injection" || l.Tier != TierSandbox {
		t.Errorf("unexpected manifest: %+v", l)
	}
	if d, _ := l.Limits.TimeoutDuration(); d != 5*time.Minute {
		t.Errorf("timeout = %v, want 5m", d)
	}
}

func TestParseDefaultsAndEffectiveLimits(t *testing.T) {
	l, err := Parse([]byte("name: x\nclass: sql-injection\nnodes:\n  target:\n    build: b\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if l.Tier != TierAuto || l.Network.Egress != EgressDeny {
		t.Errorf("unexpected defaults: tier=%q egress=%q", l.Tier, l.Network.Egress)
	}
	eff, err := l.Limits.Effective()
	if err != nil {
		t.Fatalf("Effective: %v", err)
	}
	if eff.CPUs != DefaultCPUs || eff.Memory != DefaultMemory || eff.PIDs != DefaultPIDs || eff.Timeout != DefaultTimeout.String() {
		t.Errorf("Effective = %+v", eff)
	}
}

func TestParseRejects(t *testing.T) {
	cases := map[string]string{
		"bad name":                "name: Bad_Name\nclass: sql-injection\nnodes:\n  target:\n    build: b\n",
		"no class":                "name: x\nnodes:\n  target:\n    build: b\n",
		"bad tier":                "name: x\nclass: c\ntier: docker\nnodes:\n  target:\n    build: b\n",
		"bad egress":              "name: x\nclass: c\nnetwork:\n  egress: allow-all\nnodes:\n  target:\n    build: b\n",
		"allow with deny":         "name: x\nclass: c\nnetwork:\n  egress: deny\n  allow: [10.0.0.1]\nnodes:\n  target:\n    build: b\n",
		"empty allow":             "name: x\nclass: c\nnetwork:\n  egress: explicit-allow\nnodes:\n  target:\n    build: b\n",
		"explicit-allow internal": "name: x\nclass: c\nnetwork:\n  egress: explicit-allow\n  internal: true\n  allow: [10.0.0.1]\nnodes:\n  target:\n    build: b\n",
		"bad allow flag":          "name: x\nclass: c\nnetwork:\n  egress: explicit-allow\n  allow: [--privileged]\nnodes:\n  target:\n    build: b\n",
		"no target":               "name: x\nclass: c\nnodes: {}\n",
		"neg pids":                "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  pids: -1\n",
		"excessive pids":          "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  pids: 99999\n",
		"bad cpus flag":           "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  cpus: --privileged\n",
		"excessive cpus":          "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  cpus: \"64\"\n",
		"bad memory flag":         "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  memory: -512m\n",
		"excessive memory":        "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  memory: 64g\n",
		"bad timeout":             "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  timeout: nope\n",
		"excessive timeout":       "name: x\nclass: c\nnodes:\n  target:\n    build: b\nlimits:\n  timeout: 4h\n",
		"rw bind mount":           "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    mounts:\n      - source: data\n        target: /data\n",
		"abs bind mount":          "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    mounts:\n      - source: /etc/passwd\n        target: /data\n        read_only: true\n",
		"colon in mount source":   "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    mounts:\n      - source: foo:rw\n        target: /data\n        read_only: true\n",
		"comma in mount source":   "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    mounts:\n      - source: foo,readonly=false\n        target: /data\n        read_only: true\n",
		"bad expose port":         "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    expose: [70000]\n",
		"image flag inject":       "name: x\nclass: c\nnodes:\n  target:\n    image: --privileged\n",
		"exec flag inject":        "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    exec: [--privileged, /bin/sh]\n",
		"command empty first arg": "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    command: [\"\"]\n",
		"exec newline injection":  "name: x\nclass: c\nnodes:\n  target:\n    build: b\n    exec: [sh, \"ok\\nwhoami\"]\n",
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
}

func mustWriteFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setupPodmanValidationFixture(t *testing.T) (root string) {
	t.Helper()
	root = tempRepo(t)
	outside := t.TempDir()
	mustWriteFixture(t, filepath.Join(outside, "Containerfile"), "FROM scratch\n")
	mustWriteFixture(t, filepath.Join(outside, "secret.txt"), "topsecret")

	labDir := Dir(root, "demo")
	mustWriteFixture(t, filepath.Join(labDir, "ctx", "Containerfile"), "FROM scratch\n")
	mustWriteFixture(t, filepath.Join(labDir, "fixture.txt"), "ok")
	mustWriteFixture(t, filepath.Join(labDir, "safe-dir", "data.txt"), "safe")
	mustWriteFixture(t, filepath.Join(labDir, "dirty-dir", ".env"), "API_KEY=1")
	mustWriteFixture(t, filepath.Join(root, ".env"), "SECRET=1")
	mustWriteFixture(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")

	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(labDir, "escape-link")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(labDir, "sym-dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(labDir, "sym-dir", "leak.txt")); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func podmanTargetLab(target *Node) *Lab {
	return &Lab{
		Name:    "demo",
		Class:   "sql-injection",
		Tier:    TierPodman,
		Network: Network{Egress: EgressDeny},
		Nodes:   Nodes{Target: *target},
	}
}

func TestValidatePodmanSecurityInvariants(t *testing.T) {
	root := setupPodmanValidationFixture(t)

	valid := &Lab{
		Name: "demo", Class: "sql-injection", Tier: TierPodman,
		Network: Network{Egress: EgressDeny, Internal: true},
		Nodes: Nodes{
			Target: Node{
				Build: "ctx",
				Mounts: []Mount{
					{Source: "fixture.txt", Target: "/fixture.txt", ReadOnly: true},
					{Source: "safe-dir", Target: "/safe-dir", ReadOnly: true},
				},
			},
			Red: Node{Image: testDigest},
		},
	}
	if err := valid.ValidatePodman(root); err != nil {
		t.Fatalf("expected valid Podman lab, got: %v", err)
	}

	rejectCases := []struct {
		name string
		node Node
		hint string
	}{
		{"unpinned image tag", Node{Image: "alpine:latest"}, "@sha256"},
		{"builtin target refused on podman", Node{Build: "builtin:sql-injection"}, "sandbox-only"},
		{"path traversal build", Node{Build: "../../../../etc"}, "escapes repository root"},
		{"both image and build", Node{Image: testDigest, Build: "ctx"}, "not both"},
		{"secret file mount refused", Node{Image: testDigest, Mounts: []Mount{{Source: ".env", Target: "/env", ReadOnly: true}}}, "secret policy"},
		{"repo root mount refused", Node{Image: testDigest, Mounts: []Mount{{Source: "../..", Target: "/repo", ReadOnly: true}}}, "mount policy"},
		{"toolbelt dir mount refused", Node{Image: testDigest, Mounts: []Mount{{Source: "../../.toolbelt", Target: "/tb", ReadOnly: true}}}, "secret policy"},
		{"git dir mount refused", Node{Image: testDigest, Mounts: []Mount{{Source: "../../.git", Target: "/git", ReadOnly: true}}}, "mount policy"},
		{"dir containing secret refused", Node{Image: testDigest, Mounts: []Mount{{Source: "dirty-dir", Target: "/dirty", ReadOnly: true}}}, "secret policy"},
	}
	if runtime.GOOS != "windows" {
		rejectCases = append(rejectCases,
			struct {
				name string
				node Node
				hint string
			}{"symlink escape build", Node{Build: "escape-link"}, "symlink"},
			struct {
				name string
				node Node
				hint string
			}{"dir containing symlink escape refused", Node{Image: testDigest, Mounts: []Mount{{Source: "sym-dir", Target: "/sym", ReadOnly: true}}}, "escapes repository root"},
		)
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			err := podmanTargetLab(&tc.node).ValidatePodman(root)
			if err == nil || !strings.Contains(err.Error(), tc.hint) {
				t.Errorf("ValidatePodman() = %v, want error containing %q", err, tc.hint)
			}
		})
	}
}
