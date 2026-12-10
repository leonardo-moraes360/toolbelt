package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/envelope"
	"github.com/leonardo-moraes360/toolbelt/internal/lab"
	"github.com/leonardo-moraes360/toolbelt/internal/secrets"
)

func init() {
	registerLabTools()
}

// LabListItem is one lab entry returned by tb_lab_list.
type LabListItem struct {
	Name         string   `json:"name"`
	Class        string   `json:"class,omitempty"`
	ResolvedTier lab.Tier `json:"resolved_tier,omitempty"`
	Provisioned  bool     `json:"provisioned"`
	HasVerdict   bool     `json:"has_verdict"`
	Attack       string   `json:"attack,omitempty"`
	Defense      string   `json:"defense,omitempty"`
	MatchedCheck string   `json:"matched_check,omitempty"`
	LoadError    string   `json:"load_error,omitempty"`
}

// LabListResult is the lab-list/1.0 payload for tb_lab_list.
type LabListResult struct {
	Count int           `json:"count"`
	Labs  []LabListItem `json:"labs"`
}

// LabStatusResult is the lab-status/1.0 payload for tb_lab_status.
type LabStatusResult struct {
	Lab          *lab.Lab         `json:"lab"`
	ResolvedTier lab.Tier         `json:"resolved_tier"`
	Provisioned  bool             `json:"provisioned"`
	State        *lab.State       `json:"state,omitempty"`
	Sandbox      lab.Availability `json:"sandbox"`
	Podman       lab.Availability `json:"podman"`
}

func registerLabTools() {
	cwdProp := Property{
		Type:        "string",
		Description: "Absolute directory inside the repository (default: the server's working directory)",
	}
	nameProp := Property{
		Type:        "string",
		Description: "Lab name matching [a-z0-9][a-z0-9-]{0,62}",
	}

	Register(&Tool{
		Name:        "tb_lab_list",
		Description: "Lists isolated red+blue labs in the repository with tier and runtime status (parity with tb lab list)",
		InputSchema: &InputSchema{
			Type:       "object",
			Properties: map[string]Property{"cwd": cwdProp},
		},
		Handler: handleLabList,
	})

	Register(&Tool{
		Name:        "tb_lab_status",
		Description: "Shows a lab's manifest, resolved tier, runtime state, and tier availability (parity with tb lab status)",
		InputSchema: &InputSchema{
			Type: "object",
			Properties: map[string]Property{
				"name": nameProp,
				"cwd":  cwdProp,
			},
			Required: []string{"name"},
		},
		Handler: handleLabStatus,
	})

	Register(&Tool{
		Name:        "tb_lab_run",
		Description: "Runs a sandbox-tier red+blue lab fail-closed via Landlock and reports attack/defense verdict (parity with tb lab run)",
		InputSchema: &InputSchema{
			Type: "object",
			Properties: map[string]Property{
				"name": nameProp,
				"cwd":  cwdProp,
				"tier": {
					Type:        "string",
					Description: "Optional tier override (only sandbox or auto resolving to sandbox is permitted; podman is refused fail-closed)",
					Enum:        []string{string(lab.TierAuto), string(lab.TierSandbox), string(lab.TierPodman)},
				},
			},
			Required: []string{"name"},
		},
		Handler: handleLabRun,
	})

	Register(&Tool{
		Name:        "tb_lab_verify",
		Description: "Audits provisioned lab runtime state for orphans and invalid manifests (parity with tb lab verify)",
		InputSchema: &InputSchema{
			Type:       "object",
			Properties: map[string]Property{"cwd": cwdProp},
		},
		Handler: handleLabVerify,
	})
}

func labRootFromArgs(args map[string]any) (string, error) {
	rawCWD := StringArg(args, "cwd")
	if strings.ContainsRune(rawCWD, '\x00') || hasParentSegment(rawCWD) {
		return "", &envelope.ReasonError{
			Reason: "invalid_path",
			Err:    fmt.Errorf("cwd must not contain path traversal"),
		}
	}
	cwd, err := absToolCWD(args)
	if err != nil {
		return "", &envelope.ReasonError{Reason: "invalid_path", Err: err}
	}
	return lab.RepoRoot(cwd), nil
}

func hasParentSegment(p string) bool {
	normalized := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func labNameFromArgs(args map[string]any) (string, error) {
	name := strings.TrimSpace(StringArg(args, "name"))
	if !lab.ValidName(name) {
		return "", &envelope.ReasonError{
			Reason: "invalid_path",
			Err:    fmt.Errorf("invalid lab name %q", name),
		}
	}
	return name, nil
}

func redactVerdict(v *lab.Verdict) *lab.Verdict {
	if v == nil {
		return nil
	}
	cp := *v
	cp.Detail, _ = secrets.Redact(cp.Detail)
	cp.Observable, _ = secrets.Redact(cp.Observable)
	return &cp
}

func redactState(st *lab.State) *lab.State {
	if st == nil {
		return nil
	}
	cp := *st
	cp.LastVerdict = redactVerdict(st.LastVerdict)
	return &cp
}

func handleLabList(_ context.Context, args map[string]any) (any, error) {
	root, err := labRootFromArgs(args)
	if err != nil {
		return nil, err
	}
	names, err := lab.List(root)
	if err != nil {
		return nil, err
	}
	items := make([]LabListItem, 0, len(names))
	for _, n := range names {
		items = append(items, buildLabListItem(root, n))
	}
	return &LabListResult{Count: len(items), Labs: items}, nil
}

func buildLabListItem(root, name string) LabListItem {
	item := LabListItem{Name: name}
	if l, err := lab.Load(root, name); err != nil {
		msg, _ := secrets.Redact(err.Error())
		item.LoadError = msg
	} else {
		item.Class = l.Class
		if tier, terr := lab.ResolveTier(l, ""); terr == nil {
			item.ResolvedTier = tier
		}
	}
	if st, err := lab.ReadState(root, name); err == nil && st != nil {
		item.Provisioned = true
		if st.LastVerdict != nil {
			item.HasVerdict = true
			item.Attack = string(st.LastVerdict.Attack)
			item.Defense = string(st.LastVerdict.Defense)
			item.MatchedCheck = st.LastVerdict.MatchedCheck
		}
	}
	return item
}

func handleLabStatus(_ context.Context, args map[string]any) (any, error) {
	root, err := labRootFromArgs(args)
	if err != nil {
		return nil, err
	}
	name, err := labNameFromArgs(args)
	if err != nil {
		return nil, err
	}
	l, err := lab.Load(root, name)
	if err != nil {
		return nil, err
	}
	tier, err := lab.ResolveTier(l, "")
	if err != nil {
		return nil, err
	}
	st, err := lab.ReadState(root, l.Name)
	if err != nil {
		return nil, err
	}
	return &LabStatusResult{
		Lab:          l,
		ResolvedTier: tier,
		Provisioned:  st != nil,
		State:        redactState(st),
		Sandbox:      lab.ProbeSandbox(),
		Podman:       lab.ProbePodman(),
	}, nil
}

// labSandboxProbe is the fail-closed sandbox probe used by tb_lab_run; tests
// may override it to exercise the fail-closed refusal path.
var labSandboxProbe = lab.ProbeSandbox

func handleLabRun(_ context.Context, args map[string]any) (any, error) {
	root, err := labRootFromArgs(args)
	if err != nil {
		return nil, err
	}
	name, err := labNameFromArgs(args)
	if err != nil {
		return nil, err
	}
	l, err := lab.Load(root, name)
	if err != nil {
		return nil, err
	}
	tier, err := lab.ResolveTier(l, StringArg(args, "tier"))
	if err != nil {
		return nil, &envelope.ReasonError{Reason: "usage", Err: err}
	}
	if tier != lab.TierSandbox {
		return nil, fmt.Errorf("tb_lab_run supports only the sandbox tier; lab %q resolved to %q (refused fail-closed)", l.Name, tier)
	}
	st, err := lab.ReadState(root, l.Name)
	if err != nil {
		return nil, err
	}
	if st != nil && st.Tier != lab.TierSandbox {
		return nil, fmt.Errorf("lab %q is provisioned on the %s tier; tb_lab_run supports only sandbox (refused fail-closed)", l.Name, st.Tier)
	}
	if avail := labSandboxProbe(); !avail.Available {
		return nil, fmt.Errorf("sandbox tier unavailable: %s", avail.Remediation)
	}

	v, err := lab.RunSandbox(l)
	if err != nil {
		return nil, err
	}
	v = redactVerdict(v)
	if st != nil {
		st.LastVerdict = v
		_ = lab.WriteState(root, st)
	}
	return v, nil
}

func handleLabVerify(_ context.Context, args map[string]any) (any, error) {
	root, err := labRootFromArgs(args)
	if err != nil {
		return nil, err
	}
	return lab.Verify(root)
}

// --- Lean response compactors for tb_lab_* ---

type conciseLabListItem struct {
	Name        string   `json:"name"`
	Class       string   `json:"class,omitempty"`
	Tier        lab.Tier `json:"tier,omitempty"`
	Provisioned bool     `json:"provisioned,omitempty"`
	Defense     string   `json:"defense,omitempty"`
}

type conciseLabList struct {
	Count int                  `json:"count"`
	Labs  []conciseLabListItem `json:"labs"`
}

func compactLabList(result any) any {
	res, ok := result.(*LabListResult)
	if !ok || res == nil {
		return result
	}
	items := make([]conciseLabListItem, len(res.Labs))
	for i, it := range res.Labs {
		items[i] = conciseLabListItem{
			Name:        it.Name,
			Class:       it.Class,
			Tier:        it.ResolvedTier,
			Provisioned: it.Provisioned,
			Defense:     it.Defense,
		}
	}
	return conciseLabList{Count: res.Count, Labs: items}
}

type conciseLabStatus struct {
	Name             string   `json:"name"`
	Class            string   `json:"class"`
	ResolvedTier     lab.Tier `json:"resolved_tier"`
	Provisioned      bool     `json:"provisioned"`
	SandboxAvailable bool     `json:"sandbox_available"`
	PodmanAvailable  bool     `json:"podman_available"`
	LastAttack       string   `json:"last_attack,omitempty"`
	LastDefense      string   `json:"last_defense,omitempty"`
	MatchedCheck     string   `json:"matched_check,omitempty"`
}

func compactLabStatus(result any) any {
	res, ok := result.(*LabStatusResult)
	if !ok || res == nil || res.Lab == nil {
		return result
	}
	out := conciseLabStatus{
		Name:             res.Lab.Name,
		Class:            res.Lab.Class,
		ResolvedTier:     res.ResolvedTier,
		Provisioned:      res.Provisioned,
		SandboxAvailable: res.Sandbox.Available,
		PodmanAvailable:  res.Podman.Available,
	}
	if res.State != nil && res.State.LastVerdict != nil {
		out.LastAttack = string(res.State.LastVerdict.Attack)
		out.LastDefense = string(res.State.LastVerdict.Defense)
		out.MatchedCheck = res.State.LastVerdict.MatchedCheck
	}
	return out
}

type conciseLabVerdict struct {
	Lab          string `json:"lab"`
	Class        string `json:"class"`
	Tier         string `json:"tier"`
	Attack       string `json:"attack"`
	Defense      string `json:"defense"`
	MatchedCheck string `json:"matched_check,omitempty"`
}

func compactLabRun(result any) any {
	v, ok := result.(*lab.Verdict)
	if !ok || v == nil {
		return result
	}
	return conciseLabVerdict{
		Lab:          v.Lab,
		Class:        v.Class,
		Tier:         string(v.Tier),
		Attack:       string(v.Attack),
		Defense:      string(v.Defense),
		MatchedCheck: v.MatchedCheck,
	}
}
