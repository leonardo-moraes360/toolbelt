package version

import (
	"strings"
	"testing"
)

func TestParseSemverValid(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"0.0.1", "0.0.1"},
		{"v1.0.0", "1.0.0"},
		{"1.0.0-rc.4", "1.0.0-rc.4"},
		{"v1.0.0-rc.4", "1.0.0-rc.4"},
		{"1.2.3-alpha.1+build.42", "1.2.3-alpha.1+build.42"},
		{"2.10.0-0.3.7", "2.10.0-0.3.7"},
	}
	for _, tc := range cases {
		sv, err := ParseSemver(tc.in)
		if err != nil {
			t.Errorf("ParseSemver(%q) error = %v", tc.in, err)
			continue
		}
		if sv.String() != tc.want {
			t.Errorf("ParseSemver(%q).String() = %q, want %q", tc.in, sv.String(), tc.want)
		}
	}
}

func TestParseSemverInvalid(t *testing.T) {
	cases := []string{
		"",
		"dev",
		"1",
		"1.2",
		"1.2.3.4",
		"01.2.3",
		"1.02.3",
		"1.2.03",
		"1.2.3-",
		"1.2.3-rc.01",
		"1.2.3-rc..1",
		"1.2.3-rc_1",
		"1.2.3+",
		"1.2.3+build..1",
		"1.2.3+bad_meta",
		"vv1.0.0",
	}
	for _, in := range cases {
		if sv, err := ParseSemver(in); err == nil {
			t.Errorf("ParseSemver(%q) succeeded (%+v), want error", in, sv)
		}
	}
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.0.0", "1.0.0", 0},
		{"1.0.0+build.1", "1.0.0+build.2", 0},
		{"1.0.0-rc.3", "1.0.0-rc.4", -1},
		{"1.0.0-rc.4", "1.0.0-rc.3", 1},
		{"1.0.0-rc.4", "1.0.0-rc.10", -1},
		{"1.0.0-rc.4", "1.0.0", -1},
		{"1.0.0", "1.0.0-rc.4", 1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-alpha.beta", "1.0.0-beta", -1},
		{"1.0.0-beta", "1.0.0-beta.2", -1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-beta.11", "1.0.0-rc.1", -1},
		{"1.0.0", "1.1.0", -1},
		{"1.1.0", "2.0.0-rc.1", -1},
	}
	for _, tc := range cases {
		got, err := Compare(tc.a, tc.b)
		if err != nil {
			t.Errorf("Compare(%q, %q) error = %v", tc.a, tc.b, err)
			continue
		}
		if got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	if _, err := Compare("bad", "1.0.0"); err == nil {
		t.Error("Compare(bad, 1.0.0) should fail")
	}
	if _, err := Compare("1.0.0", "bad"); err == nil {
		t.Error("Compare(1.0.0, bad) should fail")
	}
}

func TestIsDev(t *testing.T) {
	cases := []struct {
		v    string
		want bool
	}{
		{"", true},
		{"dev", true},
		{"DEV", true},
		{"(devel)", true},
		{"0.0.0-20261211105925-afe9f1fc4e2e", true},
		{"v0.0.0-20261211105925-afe9f1fc4e2e", true},
		{"v0.0.0-20261211105925-afe9f1fc4e2e+dirty", true},
		{"0.0.0-20261211105925-afe9f1fc4e2e+dirty", true},
		{"v0.0.0-20261211105925-afe9f1fc4e2eabcd", true},
		{"0.0.0-2026121110592-afe9f1fc4e2e", false},
		{"0.0.0-20261211105925-afe9f1fc4e2", false},
		{"0.0.0-20261211105925-zzzzzzzzzzzz", false},
		{"0.0.0-0.20261211105925-afe9f1fc4e2e", false},
		{"0.0.0-rc.1", false},
		{"v0.0.1", false},
		{"v0.1.0", false},
		{"v1.0.0-rc.3", false},
		{"v1.0.0-rc.4", false},
		{"v1.2.3-0.20261211105925-afe9f1fc4e2e", false},
	}
	for _, tc := range cases {
		if got := IsDev(tc.v); got != tc.want {
			t.Errorf("IsDev(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

func TestSatisfiesMin(t *testing.T) {
	cases := []struct {
		name       string
		current    string
		min        string
		wantOK     bool
		wantSubstr string
	}{
		{"empty min allows anything", "dev", "", true, ""},
		{"exact match", "1.0.0-rc.4", "v1.0.0-rc.4", true, ""},
		{"release beats rc", "1.0.0", "1.0.0-rc.4", true, ""},
		{"newer minor", "1.1.0", "1.0.0-rc.4", true, ""},
		{"older rc fails", "1.0.0-rc.3", "1.0.0-rc.4", false, "older than required min_version 1.0.0-rc.4"},
		{"rc fails against final", "1.0.0-rc.4", "1.0.0", false, "older than required min_version 1.0.0"},
		{"dev build warns transparently", "dev", "1.0.0-rc.4", true, "development build (dev)"},
		{"devel build warns transparently", "(devel)", "1.0.0-rc.4", true, "development build ((devel))"},
		{"untagged pseudo-version warns transparently", "0.0.0-20261211105925-afe9f1fc4e2e", "1.0.0-rc.4", true, "development build (0.0.0-20261211105925-afe9f1fc4e2e)"},
		{"dirty untagged pseudo-version warns transparently", "v0.0.0-20261211105925-afe9f1fc4e2e+dirty", "1.0.0-rc.4", true, "development build (v0.0.0-20261211105925-afe9f1fc4e2e+dirty)"},
		{"post-tag pseudo-version is not dev and satisfies", "v1.2.3-0.20261211105925-afe9f1fc4e2e", "1.0.0-rc.4", true, ""},
		{"older minor real version fails", "v0.1.0", "1.0.0-rc.4", false, "older than required min_version 1.0.0-rc.4"},
		{"invalid min fails", "1.1.0", "not-semver", false, "invalid min_version"},
		{"unrecognized current fails", "custom-build", "1.0.0", false, "unrecognized tb version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := SatisfiesMin(tc.current, tc.min)
			if ok != tc.wantOK {
				t.Fatalf("SatisfiesMin(%q, %q) ok=%v (%q), want %v", tc.current, tc.min, ok, reason, tc.wantOK)
			}
			if tc.wantSubstr == "" && reason != "" {
				t.Fatalf("expected empty reason, got %q", reason)
			}
			if tc.wantSubstr != "" && !strings.Contains(reason, tc.wantSubstr) {
				t.Fatalf("reason %q does not contain %q", reason, tc.wantSubstr)
			}
		})
	}
}
