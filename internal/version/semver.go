package version

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Semver represents a parsed SemVer 2.0.0 version (optional leading "v" stripped).
type Semver struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
	Build      string
}

// String formats the normalized SemVer string without a leading "v".
func (s Semver) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d.%d.%d", s.Major, s.Minor, s.Patch)
	if len(s.Prerelease) > 0 {
		b.WriteByte('-')
		b.WriteString(strings.Join(s.Prerelease, "."))
	}
	if s.Build != "" {
		b.WriteByte('+')
		b.WriteString(s.Build)
	}
	return b.String()
}

// ParseSemver strictly parses a SemVer 2.0.0 version string (accepting an
// optional leading "v", e.g. "v1.0.0-rc.4" or "1.0.0-rc.4").
func ParseSemver(raw string) (Semver, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Semver{}, errors.New("version must not be empty")
	}
	s = strings.TrimPrefix(s, "v")

	var build string
	if core, meta, hasMeta := strings.Cut(s, "+"); hasMeta {
		if !validBuildMeta(meta) {
			return Semver{}, fmt.Errorf("invalid build metadata %q", meta)
		}
		build = meta
		s = core
	}

	var pre []string
	if core, preStr, hasPre := strings.Cut(s, "-"); hasPre {
		var err error
		pre, err = parsePrerelease(preStr)
		if err != nil {
			return Semver{}, err
		}
		s = core
	}

	major, minor, patch, err := parseCore(s)
	if err != nil {
		return Semver{}, err
	}
	return Semver{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		Prerelease: pre,
		Build:      build,
	}, nil
}

func parseCore(core string) (major, minor, patch int, err error) {
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return 0, 0, 0, fmt.Errorf("expected MAJOR.MINOR.PATCH, got %q", core)
	}
	if major, err = parseStrictUint(parts[0]); err != nil {
		return 0, 0, 0, fmt.Errorf("invalid major version %q: %w", parts[0], err)
	}
	if minor, err = parseStrictUint(parts[1]); err != nil {
		return 0, 0, 0, fmt.Errorf("invalid minor version %q: %w", parts[1], err)
	}
	if patch, err = parseStrictUint(parts[2]); err != nil {
		return 0, 0, 0, fmt.Errorf("invalid patch version %q: %w", parts[2], err)
	}
	return major, minor, patch, nil
}

func parseStrictUint(s string) (int, error) {
	if s == "" || !isAllDigits(s) {
		return 0, errors.New("must contain only ASCII digits")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, errors.New("leading zeros are not allowed")
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, errors.New("number out of range")
	}
	return n, nil
}

func parsePrerelease(pre string) ([]string, error) {
	if pre == "" {
		return nil, errors.New("prerelease must not be empty")
	}
	parts := strings.Split(pre, ".")
	for _, p := range parts {
		if err := validatePreIdent(p); err != nil {
			return nil, fmt.Errorf("invalid prerelease identifier %q: %w", p, err)
		}
	}
	return parts, nil
}

func validatePreIdent(p string) error {
	if p == "" {
		return errors.New("must not be empty")
	}
	for i := 0; i < len(p); i++ {
		if !isIdentChar(p[i]) {
			return errors.New("contains invalid character")
		}
	}
	if isAllDigits(p) && len(p) > 1 && p[0] == '0' {
		return errors.New("numeric identifier must not have leading zeros")
	}
	return nil
}

func validBuildMeta(build string) bool {
	if build == "" {
		return false
	}
	for _, p := range strings.Split(build, ".") {
		if p == "" {
			return false
		}
		for i := 0; i < len(p); i++ {
			if !isIdentChar(p[i]) {
				return false
			}
		}
	}
	return true
}

func isIdentChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-'
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Compare compares two SemVer 2.0.0 version strings and returns -1 if a < b,
// 0 if a == b, or +1 if a > b. Build metadata is ignored per SemVer 2.0.0 §10.
func Compare(a, b string) (int, error) {
	va, err := ParseSemver(a)
	if err != nil {
		return 0, fmt.Errorf("invalid version %q: %w", a, err)
	}
	vb, err := ParseSemver(b)
	if err != nil {
		return 0, fmt.Errorf("invalid version %q: %w", b, err)
	}
	if cmp := compareInt(va.Major, vb.Major); cmp != 0 {
		return cmp, nil
	}
	if cmp := compareInt(va.Minor, vb.Minor); cmp != 0 {
		return cmp, nil
	}
	if cmp := compareInt(va.Patch, vb.Patch); cmp != 0 {
		return cmp, nil
	}
	return comparePrerelease(va.Prerelease, vb.Prerelease), nil
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func comparePrerelease(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	limit := min(len(a), len(b))
	for i := 0; i < limit; i++ {
		if cmp := comparePreIdent(a[i], b[i]); cmp != 0 {
			return cmp
		}
	}
	return compareInt(len(a), len(b))
}

func comparePreIdent(a, b string) int {
	numA, numB := isAllDigits(a), isAllDigits(b)
	switch {
	case numA && numB:
		return compareNumericStrings(a, b)
	case numA:
		return -1
	case numB:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

// compareNumericStrings compares two canonical non-negative integer strings
// without overflow risk.
func compareNumericStrings(a, b string) int {
	if len(a) != len(b) {
		return compareInt(len(a), len(b))
	}
	return strings.Compare(a, b)
}

// IsDev reports whether v represents an unversioned local development build,
// including Go's untagged base-zero pseudo-versions
// (v0.0.0-YYYYMMDDHHMMSS-<12+hex>[+dirty]).
func IsDev(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	switch s {
	case "", "dev", "(devel)":
		return true
	default:
		return isUntaggedPseudoVersion(s)
	}
}

func isUntaggedPseudoVersion(s string) bool {
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimSuffix(s, "+dirty")
	rest, ok := strings.CutPrefix(s, "0.0.0-")
	if !ok {
		return false
	}
	ts, hash, ok := strings.Cut(rest, "-")
	if !ok {
		return false
	}
	return len(ts) == 14 && isAllDigits(ts) && len(hash) >= 12 && isAllLowerHex(hash)
}

func isAllLowerHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// SatisfiesMin checks whether current satisfies the minimum SemVer constraint
// minVer. For local development builds ("dev", "(devel)", or untagged 0.0.0
// Go pseudo-versions), it returns (true, warningReason) so developers are
// warned transparently without hard failures. When current is a SemVer older
// than minVer, or minVer is invalid, it returns (false, reason).
func SatisfiesMin(current, minVer string) (ok bool, reason string) {
	minTrim := strings.TrimSpace(minVer)
	if minTrim == "" {
		return true, ""
	}
	parsedMin, err := ParseSemver(minTrim)
	if err != nil {
		return false, fmt.Sprintf("invalid min_version %q: %v", minTrim, err)
	}
	curTrim := strings.TrimSpace(current)
	if IsDev(curTrim) {
		label := curTrim
		if label == "" {
			label = "dev"
		}
		return true, fmt.Sprintf("development build (%s); cannot verify min_version %s", label, parsedMin.String())
	}
	cmp, err := Compare(curTrim, parsedMin.String())
	if err != nil {
		return false, fmt.Sprintf("unrecognized tb version %q (required min_version %s)", curTrim, parsedMin.String())
	}
	if cmp < 0 {
		return false, fmt.Sprintf("installed tb %s is older than required min_version %s", strings.TrimPrefix(curTrim, "v"), parsedMin.String())
	}
	return true, ""
}
