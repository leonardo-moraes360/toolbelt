package doctor

import (
	"fmt"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/version"
)

const releaseInstallURLPrefix = "https://github.com/leonardo-moraes360/toolbelt/releases/tag/v"

func checkVersion(cfg *config.Config, currentVersion string) Check {
	cur := strings.TrimSpace(currentVersion)
	if cur == "" {
		cur = version.Get().Short()
	}
	minVer := strings.TrimSpace(cfg.MinVersion)
	if minVer == "" {
		return Check{
			Name:    "version",
			Status:  StatusOK,
			Summary: fmt.Sprintf("tb %s (no min_version configured)", cur),
			Details: map[string]any{"current": cur},
		}
	}

	parsedMin, err := version.ParseSemver(minVer)
	if err != nil {
		return Check{
			Name:    "version",
			Status:  StatusFail,
			Summary: fmt.Sprintf("invalid min_version %q: %v", minVer, err),
			Hint:    "set min_version in .toolbelt/config.yaml to a valid SemVer (e.g. 1.0.0-rc.4 or 1.1.0)",
			Details: map[string]any{"current": cur, "min_version": minVer},
		}
	}

	normMin := parsedMin.String()
	ok, reason := version.SatisfiesMin(cur, normMin)
	details := map[string]any{
		"current":     cur,
		"min_version": normMin,
	}
	if !ok {
		return Check{
			Name:    "version",
			Status:  StatusFail,
			Summary: reason,
			Hint:    upgradeHint(normMin),
			Details: details,
		}
	}
	if reason != "" {
		details["dev"] = true
		return Check{
			Name:    "version",
			Status:  StatusWarn,
			Summary: reason,
			Hint:    "install a release binary to verify min_version: " + upgradeHint(normMin),
			Details: details,
		}
	}
	return Check{
		Name:    "version",
		Status:  StatusOK,
		Summary: fmt.Sprintf("tb %s satisfies min_version %s", strings.TrimPrefix(cur, "v"), normMin),
		Details: details,
	}
}

func upgradeHint(normMin string) string {
	return fmt.Sprintf("upgrade tb to at least v%s (download %s%s or run `go install github.com/leonardo-moraes360/toolbelt/cmd/tb@v%s`)",
		normMin, releaseInstallURLPrefix, normMin, normMin)
}
