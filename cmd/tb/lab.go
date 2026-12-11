package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/lab"
	"github.com/leonardo-moraes360/toolbelt/internal/log"
	"github.com/leonardo-moraes360/toolbelt/internal/secplay"
)

func labRoot() string {
	cwd, _ := os.Getwd()
	return lab.RepoRoot(cwd)
}

var labCmd = &cobra.Command{
	Use:   "lab",
	Short: "Isolated red+blue exercise environments (authorized testing only)",
	Long: `tb lab provisions ephemeral, isolated environments to prove a red
playbook's technique works and its paired blue playbook detects it, against a
lab-local target — never the host, never a third party. Single-step labs run on
the sandbox tier (in-process, pure-Go targets); multi-node topologies run on
rootless Podman (cgroups v2, internal egress-deny network, guaranteed teardown)
and fail closed when Podman is unavailable rather than degrading isolation.`,
	// This overrides the root PersistentPreRunE, so it re-applies SilenceUsage
	// (fail-closed errors must not dump usage) and the authorized-use notice,
	// once per repo, shared with tb red.
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		markRunStarted()
		cmd.SilenceUsage = true
		log.Init(jsonOutput)
		dir := secToolbeltDir()
		if secplay.NeedsAck(dir) {
			fmt.Fprintln(os.Stderr, secplay.AuthorizedUseNotice)
			_ = secplay.RecordAck(dir)
		}
		return nil
	},
}

func newLabNewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "new <name>",
		Short: "Scaffolds labs/<name>/lab.yaml",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			class, _ := cmd.Flags().GetString("class")
			target, _ := cmd.Flags().GetString("target")
			path, err := lab.Scaffold(labRoot(), args[0], class, target)
			if err != nil {
				return err
			}
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(map[string]any{"name": args[0], "manifest": path})
			}
			fmt.Printf("wrote %s\n", path)
			return nil
		},
	}
	cmd.Flags().String("class", "", "vulnerability class (ties to the playbook pair), e.g. sql-injection")
	cmd.Flags().String("target", "", "build context for the target node (optional)")
	_ = cmd.MarkFlagRequired("class")
	return cmd
}

func newLabListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Lists labs in the repo",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := labRoot()
			names, err := lab.List(root)
			if err != nil {
				return err
			}
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(map[string]any{"labs": names})
			}
			for _, n := range names {
				st, _ := lab.ReadState(root, n)
				status := "down"
				if st != nil {
					status = "up (" + string(st.Tier) + ")"
				}
				fmt.Printf("%-20s %s\n", n, status)
			}
			if len(names) == 0 {
				fmt.Println("no labs")
			}
			return nil
		},
	}
}

func newLabStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status <name>",
		Short: "Shows a lab's manifest, resolved tier, and tier availability",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := labRoot()
			l, err := lab.Load(root, args[0])
			if err != nil {
				return err
			}
			tier, err := lab.ResolveTier(l, "")
			if err != nil {
				return err
			}
			st, _ := lab.ReadState(root, l.Name)
			sandboxAvail := lab.ProbeSandbox()
			podmanAvail := lab.ProbePodman()
			var podmanStatus *lab.PodmanStatus
			if st != nil && st.Tier == lab.TierPodman && podmanAvail.Available {
				podmanStatus, _ = lab.StatusPodman(cmd.Context(), l.Name, st)
			}
			if jsonOutput {
				payload := map[string]any{
					"lab": l, "resolved_tier": tier, "provisioned": st != nil,
					"sandbox": sandboxAvail, "podman": podmanAvail,
				}
				if podmanStatus != nil {
					payload["podman_status"] = podmanStatus
				}
				return json.NewEncoder(os.Stdout).Encode(payload)
			}
			fmt.Printf("lab:           %s\n", l.Name)
			fmt.Printf("class:         %s\n", l.Class)
			fmt.Printf("resolved tier: %s\n", tier)
			fmt.Printf("provisioned:   %v\n", st != nil)
			fmt.Printf("sandbox tier:  %s\n", availLine(sandboxAvail))
			fmt.Printf("podman tier:   %s\n", availLine(podmanAvail))
			printPodmanStatus(podmanStatus)
			return nil
		},
	}
}

func printPodmanStatus(ps *lab.PodmanStatus) {
	if ps == nil {
		return
	}
	fmt.Printf("network:       %s\n", ps.Network)
	fmt.Printf("healthy:       %v\n", ps.Healthy)
	if ps.Limits != nil {
		fmt.Printf("limits:        cpus=%s memory=%s pids=%d timeout=%s\n",
			ps.Limits.CPUs, ps.Limits.Memory, ps.Limits.PIDs, ps.Limits.Timeout)
	}
	for _, n := range ps.Nodes {
		fmt.Printf("node %-8s  %s (%s)\n", n.Role+":", n.Container, n.State)
	}
}

func availLine(a lab.Availability) string {
	if a.Available {
		return "available"
	}
	return "unavailable (" + a.Remediation + ")"
}

func newLabUpCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "up <name>",
		Short: "Provisions a lab; fails closed on a missing tier",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLabUp(cmd, args[0])
		},
	}
	cmd.Flags().String("tier", "", "force a tier: sandbox|podman (default: auto)")
	return cmd
}

func runLabUp(cmd *cobra.Command, name string) error {
	root := labRoot()
	l, err := lab.Load(root, name)
	if err != nil {
		return err
	}
	override, _ := cmd.Flags().GetString("tier")
	tier, err := lab.ResolveTier(l, override)
	if err != nil {
		return err
	}
	if tier == lab.TierPodman {
		return runLabUpPodman(cmd, root, l)
	}
	return runLabUpSandbox(root, l, tier)
}

func runLabUpPodman(cmd *cobra.Command, root string, l *lab.Lab) error {
	st, err := lab.UpPodman(cmd.Context(), root, l)
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(st)
	}
	fmt.Printf("lab %s up (podman tier, network %s, %d node(s))\n", l.Name, st.Network, len(st.Nodes))
	return nil
}

func runLabUpSandbox(root string, l *lab.Lab, tier lab.Tier) error {
	avail := lab.ProbeSandbox()
	if !avail.Available {
		// Fail closed: never silently downgrade isolation.
		return fmt.Errorf("%s tier unavailable: %s", tier, avail.Remediation)
	}
	st := &lab.State{Name: l.Name, Tier: tier, ProvisionedAt: time.Now().UTC()}
	if err := lab.WriteState(root, st); err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(st)
	}
	fmt.Printf("lab %s up (%s tier)\n", l.Name, tier)
	return nil
}

func newLabRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run <name>",
		Short: "Drives the red technique and blue detector; reports a verdict",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := labRoot()
			l, err := lab.Load(root, args[0])
			if err != nil {
				return err
			}
			st, err := lab.ReadState(root, l.Name)
			if err != nil {
				return err
			}
			if st == nil {
				return fmt.Errorf("lab %q is not up; run `tb lab up %s` first", l.Name, l.Name)
			}
			var v *lab.Verdict
			switch st.Tier {
			case lab.TierSandbox:
				v, err = lab.RunSandbox(l)
			case lab.TierPodman:
				v, err = lab.RunPodman(cmd.Context(), root, l, st)
			default:
				return fmt.Errorf("lab %q has unknown tier %q", l.Name, st.Tier)
			}
			if err != nil {
				return err
			}
			st.LastVerdict = v
			_ = lab.WriteState(root, st)
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(v)
			}
			fmt.Printf("lab %s: attack=%s defense=%s\n", v.Lab, v.Attack, v.Defense)
			if v.MatchedCheck != "" {
				fmt.Printf("  detected by: %s\n", v.MatchedCheck)
			}
			fmt.Printf("  %s\n", v.Detail)
			return nil
		},
	}
}

func newLabLogsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logs <name>",
		Short: "Shows the last run's result or Podman node logs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := labRoot()
			node, _ := cmd.Flags().GetString("node")
			st, err := lab.ReadState(root, args[0])
			if err != nil {
				return err
			}
			if st != nil && st.Tier == lab.TierPodman {
				return runLabPodmanLogs(cmd, args[0], node, st)
			}
			if node != "" {
				return fmt.Errorf("--node is only supported on the podman tier")
			}
			if st == nil || st.LastVerdict == nil {
				return fmt.Errorf("lab %q has no run yet", args[0])
			}
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(st.LastVerdict)
			}
			v := st.LastVerdict
			fmt.Printf("attack=%s defense=%s\n", v.Attack, v.Defense)
			fmt.Printf("observable: %s\n", v.Observable)
			fmt.Printf("%s\n", v.Detail)
			return nil
		},
	}
	cmd.Flags().String("node", "", "podman node role to inspect: target|red|blue (default: all)")
	return cmd
}

func runLabPodmanLogs(cmd *cobra.Command, name, node string, st *lab.State) error {
	logs, err := lab.LogsPodman(cmd.Context(), name, node)
	if err != nil {
		return err
	}
	if jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{
			"lab":          name,
			"tier":         lab.TierPodman,
			"logs":         logs,
			"last_verdict": st.LastVerdict,
		})
	}
	for _, entry := range logs {
		fmt.Printf("[%s] %s\n%s\n", entry.Role, entry.Container, entry.Output)
	}
	if len(logs) == 0 {
		fmt.Printf("no logs for lab %s\n", name)
	}
	return nil
}

func newLabDownCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "down <name>",
		Short: "Tears a lab down (guaranteed, idempotent)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := labRoot()
			st, _ := lab.ReadState(root, args[0])
			var err error
			if (st != nil && st.Tier == lab.TierPodman) || (st == nil && lab.ProbePodman().Available) {
				err = lab.DownPodman(cmd.Context(), root, args[0])
			} else {
				err = lab.RemoveState(root, args[0])
			}
			if err != nil {
				return err
			}
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(map[string]any{"lab": args[0], "state": "down"})
			}
			fmt.Printf("lab %s down\n", args[0])
			return nil
		},
	}
}

func newLabExportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "export <name>",
		Short: "Exports scoped, redacted lab artifacts into a directory (opt-in)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dest, _ := cmd.Flags().GetString("to")
			res, err := lab.Export(labRoot(), args[0], dest)
			if err != nil {
				return err
			}
			if jsonOutput {
				return emitJSONIndent(envelope.LabExport, res)
			}
			fmt.Printf("exported lab %s to %s (%d files)\n", res.Lab, res.Destination, len(res.Files))
			for _, f := range res.Files {
				fmt.Printf("  %s\n", f)
			}
			return nil
		},
	}
	cmd.Flags().String("to", "", "destination directory for exported lab artifacts")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func newLabVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "verify",
		Short: "Detects orphaned lab state and Podman resources",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := labRoot()
			rep, err := lab.Verify(root)
			if err != nil {
				return err
			}
			podmanRep, err := lab.VerifyPodman(cmd.Context(), root)
			if err != nil {
				return err
			}
			rep.MergePodman(podmanRep)
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(rep)
			}
			return printVerifyReport(rep)
		},
	}
}

func printVerifyReport(rep *lab.VerifyReport) error {
	if rep.Clean {
		fmt.Printf("clean (%d provisioned, 0 orphans)\n", len(rep.Provisioned))
		return nil
	}
	for _, n := range rep.Orphans {
		fmt.Printf("orphan: %s (state without manifest; run `tb lab down %s`)\n", n, n)
	}
	for _, n := range rep.Invalid {
		fmt.Printf("invalid: %s (manifest present but fails to load; fix labs/%s/lab.yaml)\n", n, n)
	}
	for _, po := range rep.PodmanOrphans {
		fmt.Printf("podman orphan: %s %s (lab %s; run `tb lab down %s`)\n", po.Kind, po.Name, po.Lab, po.Lab)
	}
	if len(rep.PodmanOrphans) > 0 {
		return fmt.Errorf("%d orphan(s), %d invalid manifest(s), %d podman orphan(s)",
			len(rep.Orphans), len(rep.Invalid), len(rep.PodmanOrphans))
	}
	return fmt.Errorf("%d orphan(s), %d invalid manifest(s)", len(rep.Orphans), len(rep.Invalid))
}

func init() {
	labCmd.AddCommand(
		newLabNewCmd(),
		newLabListCmd(),
		newLabStatusCmd(),
		newLabUpCmd(),
		newLabRunCmd(),
		newLabLogsCmd(),
		newLabExportCmd(),
		newLabDownCmd(),
		newLabVerifyCmd(),
	)
	rootCmd.AddCommand(labCmd)
}
