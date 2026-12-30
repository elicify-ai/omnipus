package tools

import "github.com/elicify-ai/omnipus/pkg/config"

// EffectivePolicyForAgentLayer returns the real global×agent resolver
// (resolveEffectivePolicyWith: exact entry before wildcard, deny over ask over
// allow, god mode included) for base's global layer,
// with the agent layer supplied per call. It is the effective-policy function
// the #1094 B8 agent Replace passes to its tighten rule (spec B8R-08a, CA
// ruling 145 item 2); it adds no third layer and copies no resolution logic.
// base.Policies is ignored: every call resolves against the agentPolicies it
// is given. The maps are read, never modified.
func EffectivePolicyForAgentLayer(base ToolPolicyCfg) func(agentPolicies map[string]config.ToolPolicy, tool string) string {
	globalWildcards := buildWildcardIndex(base.GlobalPolicies)
	return func(agentPolicies map[string]config.ToolPolicy, tool string) string {
		cfg := base
		cfg.Policies = agentPolicies
		return string(resolveEffectivePolicyWith(&cfg, tool, buildWildcardIndex(agentPolicies), globalWildcards))
	}
}

// HasOwnPolicy reports whether the agent's policy layer has an exact or
// wildcard match for tool, without consulting other layers.
func (cfg *ToolPolicyCfg) HasOwnPolicy(tool string) bool {
	return cfg != nil && resolveFromMap(tool, cfg.Policies, buildWildcardIndex(cfg.Policies)) != ""
}
