package verify

import (
	"regexp"
	"strconv"
	"strings"
)

// TestCounts holds structured test counts extracted from a test runner's output
// when detectable.
type TestCounts struct {
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
	Total   int `json:"total"`
}

var (
	cargoResultRE = regexp.MustCompile(`^test result:\s+(?:ok|FAILED)\.\s+(\d+)\s+passed;\s+(\d+)\s+failed;\s+(\d+)\s+ignored;`)
	vitestJestRE  = regexp.MustCompile(`^Tests(?::\s+|\s{2,})(.+)$`)
	countTokenRE  = regexp.MustCompile(`(\d+)\s+(passed|failed|skipped|todo|pending|total|errors?|xfailed|xpassed|deselected|flaky|did not run)\b`)
	pytestLineRE  = regexp.MustCompile(`^=*\s*(.+?)\s+in\s+\d+(?:\.\d+)?s\b.*=*$`)
	pytestBodyRE  = regexp.MustCompile(`^(?:\d+\s+(?:passed|failed|skipped|errors?|xfailed|xpassed|deselected|warnings?)(?:\s*,\s*)?)+$`)
	playwrightRE  = regexp.MustCompile(`^\d+\s+(?:passed|failed|skipped|flaky|did not run)(?:\s*,\s*\d+\s+(?:passed|failed|skipped|flaky|did not run))*(?:\s+\([^)]+\))?$`)
	goVerboseRE   = regexp.MustCompile(`^\s*--- (PASS|FAIL|SKIP):\s+\S+`)
	goPkgRE       = regexp.MustCompile(`^(ok|FAIL)\s+\S+\s+(?:\d+(?:\.\d+)?s|\(cached\)|\[[^\]]+\])`)
	goNoFilesRE   = regexp.MustCompile(`^\?\s+\S+\s+\[no test files\]`)
)

// ParseTestCounts extracts structured test counts from common runner outputs
// (go test, vitest, jest, playwright, pytest, cargo test). It returns nil when
// the output does not contain a recognizable runner summary.
func ParseTestCounts(output string) *TestCounts {
	clean := stripANSI(output)
	if strings.TrimSpace(clean) == "" {
		return nil
	}
	lines := strings.Split(clean, "\n")
	parsers := []func([]string) *TestCounts{
		parseCargoCounts,
		parseVitestJestCounts,
		parsePytestCounts,
		parsePlaywrightCounts,
		parseGoTestCounts,
	}
	for _, fn := range parsers {
		if c := fn(lines); c != nil {
			return c
		}
	}
	return nil
}

func parseCargoCounts(lines []string) *TestCounts {
	var c TestCounts
	matched := false
	for _, line := range lines {
		m := cargoResultRE.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 4 {
			continue
		}
		matched = true
		c.Passed += mustAtoi(m[1])
		c.Failed += mustAtoi(m[2])
		c.Skipped += mustAtoi(m[3])
	}
	if !matched {
		return nil
	}
	c.Total = c.Passed + c.Failed + c.Skipped
	return &c
}

func parseVitestJestCounts(lines []string) *TestCounts {
	var last *TestCounts
	for _, line := range lines {
		m := vitestJestRE.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 2 {
			continue
		}
		if c, ok := extractTokenCounts(m[1]); ok {
			last = &c
		}
	}
	return last
}

func parsePytestCounts(lines []string) *TestCounts {
	var last *TestCounts
	for _, line := range lines {
		m := pytestLineRE.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 2 {
			continue
		}
		body := strings.ToLower(strings.TrimSpace(m[1]))
		if body == "no tests ran" {
			last = &TestCounts{}
			continue
		}
		if !pytestBodyRE.MatchString(body) {
			continue
		}
		if c, ok := extractTokenCounts(body); ok {
			last = &c
		}
	}
	return last
}

func parsePlaywrightCounts(lines []string) *TestCounts {
	var c TestCounts
	matched := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !playwrightRE.MatchString(trim) {
			continue
		}
		if part, ok := extractTokenCounts(trim); ok {
			matched = true
			c.Passed += part.Passed
			c.Failed += part.Failed
			c.Skipped += part.Skipped
		}
	}
	if !matched {
		return nil
	}
	c.Total = c.Passed + c.Failed + c.Skipped
	return &c
}

func parseGoTestCounts(lines []string) *TestCounts {
	if c := parseGoVerboseCounts(lines); c != nil {
		return c
	}
	return parseGoPackageCounts(lines)
}

func parseGoVerboseCounts(lines []string) *TestCounts {
	var c TestCounts
	matched := false
	for _, line := range lines {
		m := goVerboseRE.FindStringSubmatch(line)
		if len(m) != 2 {
			continue
		}
		matched = true
		switch m[1] {
		case "PASS":
			c.Passed++
		case "FAIL":
			c.Failed++
		case "SKIP":
			c.Skipped++
		}
	}
	if !matched {
		return nil
	}
	c.Total = c.Passed + c.Failed + c.Skipped
	return &c
}

func parseGoPackageCounts(lines []string) *TestCounts {
	var c TestCounts
	matched := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "testing: warning: no tests to run" || goNoFilesRE.MatchString(trim) {
			matched = true
			continue
		}
		m := goPkgRE.FindStringSubmatch(trim)
		if len(m) != 2 {
			continue
		}
		matched = true
		if strings.Contains(trim, "[no tests to run]") {
			continue
		}
		if m[1] == "ok" {
			c.Passed++
		} else {
			c.Failed++
		}
	}
	if !matched {
		return nil
	}
	c.Total = c.Passed + c.Failed + c.Skipped
	return &c
}

func extractTokenCounts(s string) (TestCounts, bool) {
	matches := countTokenRE.FindAllStringSubmatch(strings.ToLower(s), -1)
	if len(matches) == 0 {
		return TestCounts{}, false
	}
	var c TestCounts
	explicitTotal := -1
	for _, m := range matches {
		n := mustAtoi(m[1])
		switch m[2] {
		case "passed", "xpassed", "flaky":
			c.Passed += n
		case "failed", "error", "errors":
			c.Failed += n
		case "skipped", "todo", "pending", "xfailed", "deselected", "did not run":
			c.Skipped += n
		case "total":
			explicitTotal = n
		}
	}
	sum := c.Passed + c.Failed + c.Skipped
	if explicitTotal > sum {
		c.Total = explicitTotal
	} else {
		c.Total = sum
	}
	return c, true
}

func mustAtoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
