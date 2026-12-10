package main

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/doctor"
	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Checks local repository health and prerequisites",
	Long: `Runs local-only health checks for the repository and environment (zero network):
  - git repository root and state
  - .toolbelt/config.yaml presence, syntax, unknown keys and bench directories
  - installed tb version against min_version (when declared in .toolbelt/config.yaml)
  - configured verify toolchain binaries (test_cmd, build_cmd, typecheck_cmd, lint_cmd, checks)
  - verify.require_env availability and allowlist reachability (never prints values)
  - .toolbelt/invariants.yaml integrity (tb mem check)
  - Landlock sandbox support
  - optional .mcp.json registration status

Exits 0 when all hard checks pass (including warnings only) and 1 when a hard check fails.`,
	Args: cobra.NoArgs,
	RunE: runDoctor,
}

func runDoctor(cmd *cobra.Command, _ []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getting current directory: %w", err)
	}
	rep := doctor.Run(&doctor.Options{
		WorkDir:    cwd,
		ConfigFile: cfgFile,
		EnvAllow:   envAllow,
		EnvPass:    envPass,
	})
	if jsonOutput {
		if err := emitJSONIndent(envelope.Doctor, rep); err != nil {
			return err
		}
	} else {
		printDoctorReport(cmd.OutOrStdout(), rep)
	}
	if !rep.OK {
		os.Exit(exitFail)
	}
	return nil
}

func printDoctorReport(w io.Writer, rep *doctor.Report) {
	var nOK, nWarn, nFail int
	for i := range rep.Checks {
		c := &rep.Checks[i]
		tag := "[OK]  "
		switch c.Status {
		case doctor.StatusOK:
			nOK++
		case doctor.StatusWarn:
			nWarn++
			tag = "[WARN]"
		case doctor.StatusFail:
			nFail++
			tag = "[FAIL]"
		}
		fmt.Fprintf(w, "%s %-17s %s\n", tag, c.Name, c.Summary)
		if c.Hint != "" {
			fmt.Fprintf(w, "       hint: %s\n", c.Hint)
		}
	}
	verdict := "OK"
	if !rep.OK {
		verdict = "FAIL"
	}
	fmt.Fprintf(w, "\ndoctor: %s (%d ok, %d warn, %d fail)\n", verdict, nOK, nWarn, nFail)
}
