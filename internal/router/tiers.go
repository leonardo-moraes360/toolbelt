package router

import (
	"errors"
	"fmt"
	"strings"

	"github.com/leonardo-moraes360/toolbelt/internal/config"
	"github.com/leonardo-moraes360/toolbelt/internal/ticket"
)

// errTierUnconfigured indicates a ticket requested a logical tier that is not
// configured in trusted router.tiers; it is a configuration error and fails
// without retrying.
var errTierUnconfigured = errors.New("router tier not configured")

type resolvedTier struct {
	tier    string
	profile string
	model   string
	effort  string
	argv    []string
	busTo   string
}

// resolveTier resolves the effective worker command, profile and bus target for
// ticket t. When t.Tier is empty, the default router config (r.argv / r.cfg.Bus.To)
// is used unchanged. When t.Tier is non-empty, router.tiers.<tier> MUST be
// configured in trusted config; otherwise an actionable errTierUnconfigured error
// is returned.
func (r *Router) resolveTier(t *ticket.Ticket, onBus bool) (resolvedTier, error) {
	rt := resolvedTier{
		tier:  string(t.Tier),
		argv:  r.argv,
		busTo: r.cfg.Bus.To,
	}
	if t.Tier == "" {
		if !onBus && len(rt.argv) == 0 {
			return resolvedTier{}, fmt.Errorf("%w: ticket %s has no tier and router.agent_cmd is not configured", errTierUnconfigured, t.ID)
		}
		return rt, nil
	}

	tc := r.cfg.Tiers.Get(string(t.Tier))
	if tc == nil {
		return resolvedTier{}, fmt.Errorf("%w: ticket %s requests tier %q; configure router.tiers.%s in trusted config (~/.config/toolbelt/config.yaml or -c)",
			errTierUnconfigured, t.ID, t.Tier, t.Tier)
	}

	rt.profile = tierProfileName(tc, t.Tier)
	rt.model = tc.Model
	rt.effort = tc.Effort
	if tc.BusTo != "" {
		rt.busTo = tc.BusTo
	}

	if !onBus {
		tpl := tc.AgentCmd
		if len(tpl) == 0 {
			tpl = r.argv
		}
		if len(tpl) == 0 {
			return resolvedTier{}, fmt.Errorf("%w: ticket %s requests tier %q, which has no agent_cmd and no default router.agent_cmd",
				errTierUnconfigured, t.ID, t.Tier)
		}
		rt.argv = expandTierArgv(tpl, &rt)
	}
	return rt, nil
}

func tierProfileName(tc *config.RouterTier, tier ticket.Tier) string {
	if tc == nil {
		return ""
	}
	if tc.Profile != "" {
		return tc.Profile
	}
	if tc.Model != "" {
		return tc.Model
	}
	return string(tier)
}

func resolveTierProfile(tiers *config.RouterTiers, tier ticket.Tier) string {
	if tiers == nil || tier == "" {
		return ""
	}
	return tierProfileName(tiers.Get(string(tier)), tier)
}

// expandTierArgv substitutes {tier}, {profile}, {model}, and {effort} inside
// each command argument without shell expansion.
func expandTierArgv(tpl []string, rt *resolvedTier) []string {
	repl := strings.NewReplacer(
		"{tier}", rt.tier,
		"{profile}", rt.profile,
		"{model}", rt.model,
		"{effort}", rt.effort,
	)
	out := make([]string, len(tpl))
	for i, arg := range tpl {
		out[i] = repl.Replace(arg)
	}
	return out
}

func tierEnvVars(rt *resolvedTier) []string {
	var extra []string
	if rt.tier != "" {
		extra = append(extra, "TB_TICKET_TIER="+rt.tier)
	}
	if rt.profile != "" {
		extra = append(extra, "TB_TIER_PROFILE="+rt.profile)
	}
	if rt.model != "" {
		extra = append(extra, "TB_TIER_MODEL="+rt.model)
	}
	if rt.effort != "" {
		extra = append(extra, "TB_TIER_EFFORT="+rt.effort)
	}
	return extra
}
