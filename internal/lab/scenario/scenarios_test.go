package scenario

import (
	"slices"
	"strings"
	"testing"
)

var allExpectedClasses = []string{
	"insecure-deserialization",
	"jwt",
	"rce",
	"sql-injection",
	"ssrf",
	"ssti",
	"xss",
	"xxe",
}

func TestAllScenariosRegisteredAndReproduce(t *testing.T) {
	got := Classes()
	if !slices.Equal(got, allExpectedClasses) {
		t.Fatalf("Classes() = %v, want %v", got, allExpectedClasses)
	}
	for _, class := range allExpectedClasses {
		t.Run(class, func(t *testing.T) {
			s, err := For(class)
			if err != nil {
				t.Fatalf("For(%q): %v", class, err)
			}
			out := s.Run()
			if out.Attack != AttackReproduced {
				t.Errorf("%s: attack = %q, want reproduced (detail: %s)", class, out.Attack, out.Detail)
			}
			if strings.TrimSpace(out.Detail) == "" {
				t.Errorf("%s: detail must be non-empty", class)
			}
			if strings.TrimSpace(out.Observable) == "" {
				t.Errorf("%s: observable must be non-empty", class)
			}
		})
	}
}

func TestScenarioTargetsResistBenignInput(t *testing.T) {
	if hasExecutableMarkup(renderRawGreeting("alice")) {
		t.Error("xss: benign greeting should not trigger executable markup")
	}

	routes := map[string]string{
		"public.example/avatar.png":            "public-avatar-bytes",
		metadataHost + "/latest/meta-data/iam": "role=lab-metadata-role",
	}
	if host, _, ok := vulnerableFetch(routes, "https://public.example/avatar.png"); !ok || isInternalHost(host) {
		t.Errorf("ssrf: public route failed or flagged internal: host=%q ok=%v", host, ok)
	}

	if got := renderDynamicTemplate("alice"); got != "Hello alice!" {
		t.Errorf("ssti: benign input = %q, want Hello alice!", got)
	}
	if got := renderDynamicTemplate("{{3+4}}"); got != "Hello 7!" {
		t.Errorf("ssti: addition expression = %q, want Hello 7!", got)
	}

	vfs := map[string]string{"/etc/hostname": "lab-internal-target"}
	if val, exp := vulnerableParseXML(vfs, "<user>alice</user>"); exp || val != "alice" {
		t.Errorf("xxe: benign XML = (%q, %v), want (alice, false)", val, exp)
	}

	if invoked, _ := vulnerableShellPing("127.0.0.1"); len(invoked) != 1 || invoked[0] != "ping" {
		t.Errorf("rce: benign host invoked %v, want [ping]", invoked)
	}

	if user, hook := vulnerableDeserialize("TYPE:Session;user=alice"); user != "alice" || hook != "" {
		t.Errorf("deser: benign session = (%q, %q), want (alice, \"\")", user, hook)
	}

	valid := signJWT(jwtHeader{Alg: "HS256", Typ: "JWT"}, jwtClaims{Sub: "alice", Role: "user"}, "k")
	if claims, ok := vulnerableVerifyJWT(valid, "k"); !ok || claims.Sub != "alice" {
		t.Errorf("jwt: valid HS256 rejected: (%+v, %v)", claims, ok)
	}
	if _, ok := vulnerableVerifyJWT(valid, "wrong-key"); ok {
		t.Error("jwt: wrong HS256 key should be rejected")
	}
}
