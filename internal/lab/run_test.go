package lab

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/leonardo-moraes360/toolbelt/internal/lab/scenario"
)

func labForClass(name, class string) *Lab {
	return &Lab{
		Name: name, Class: class, Tier: TierSandbox,
		Nodes: Nodes{Target: Node{Build: "builtin:" + class}},
	}
}

func sqliLab() *Lab { return labForClass("sqli", "sql-injection") }

func assertSandboxReproducedAndDetected(t *testing.T, l *Lab, wantCheck string) {
	t.Helper()
	v, err := RunSandbox(l)
	if err != nil {
		t.Fatalf("RunSandbox(%s): %v", l.Class, err)
	}
	if v.Attack != scenario.AttackReproduced {
		t.Errorf("%s: attack = %q, want reproduced", l.Class, v.Attack)
	}
	if v.Defense != DefenseDetected {
		t.Errorf("%s: defense = %q, want detected (observable: %s)", l.Class, v.Defense, v.Observable)
	}
	if v.MatchedCheck == "" {
		t.Errorf("%s: a detected verdict must name the matching check", l.Class)
	}
	if wantCheck != "" && v.MatchedCheck != wantCheck {
		t.Errorf("%s: matched_check = %q, want %q", l.Class, v.MatchedCheck, wantCheck)
	}
}

// TestRunSandboxSQLi is A4: the seed SQLi lab reproduces the attack and the
// paired blue check detects it.
func TestRunSandboxSQLi(t *testing.T) {
	if a := ProbeSandbox(); !a.Available {
		t.Skipf("sandbox tier unavailable here (%s)", a.Remediation)
	}
	assertSandboxReproducedAndDetected(t, sqliLab(), "sqli-string-built-query")
}

func TestRunSandboxAllBlueCheckedClasses(t *testing.T) {
	if a := ProbeSandbox(); !a.Available {
		t.Skipf("sandbox tier unavailable here (%s)", a.Remediation)
	}
	cases := []struct {
		name      string
		class     string
		wantCheck string
	}{
		{"sqli", "sql-injection", "sqli-string-built-query"},
		{"xss", "xss", "xss-raw-html-sink"},
		{"ssrf", "ssrf", "ssrf-user-controlled-fetch"},
		{"ssti", "ssti", "ssti-dynamic-template"},
		{"xxe", "xxe", "xxe-xml-parser"},
		{"rce", "rce", "rce-shell-or-eval-sink"},
		{"deser", "insecure-deserialization", "deser-native-sink"},
		{"jwt", "jwt", "jwt-weak-verification"},
	}
	root := tempRepo(t)
	for _, tc := range cases {
		t.Run(tc.class, func(t *testing.T) {
			if _, err := Scaffold(root, tc.name, tc.class, ""); err != nil {
				t.Fatalf("Scaffold(%s): %v", tc.class, err)
			}
			l, err := Load(root, tc.name)
			if err != nil {
				t.Fatalf("Load(%s): %v", tc.name, err)
			}
			assertSandboxReproducedAndDetected(t, l, tc.wantCheck)
		})
	}
}

func TestRunSandboxUnknownClass(t *testing.T) {
	if a := ProbeSandbox(); !a.Available {
		t.Skipf("sandbox tier unavailable here (%s)", a.Remediation)
	}
	l := sqliLab()
	l.Class = "no-such-class"
	if _, err := RunSandbox(l); err == nil {
		t.Error("RunSandbox should error on a class with no scenario")
	}
}

func TestRunSandboxFailsClosedWithoutLandlock(t *testing.T) {
	if runtime.GOOS == "linux" {
		prev := landlockProbe
		landlockProbe = func() (bool, int, error) { return false, 0, errors.New("simulated: no Landlock") }
		t.Cleanup(func() { landlockProbe = prev })
	}
	if _, err := RunSandbox(sqliLab()); err == nil || !strings.Contains(err.Error(), "sandbox tier unavailable") {
		t.Errorf("RunSandbox must fail closed where the sandbox tier is unavailable: %v", err)
	}
}
