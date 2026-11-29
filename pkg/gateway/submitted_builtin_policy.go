package gateway

import (
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// submittedBuiltinToolPolicyNames is the replacement-map universe: every
// implemented static tool in the same central catalogue GET /tools publishes,
// plus declared future reservations only when the caller actually supplies them.
// The broader seed/ceiling inventory stays unchanged. Requiring its future names
// would reject a complete map authored from GET /tools during staged delivery.
func submittedBuiltinToolPolicyNames[V ~string](submitted map[string]V) map[string]struct{} {
	registry, _ := buildCentralBuiltinRegistry(nil)
	known := make(map[string]struct{})
	for _, tool := range registry.All() {
		known[tool.Name()] = struct{}{}
	}
	declared := buildKnownBuiltinToolNames()
	for name := range submitted {
		if _, recognized := declared[name]; recognized {
			known[name] = struct{}{}
		}
	}
	return known
}

// validateSubmittedBuiltinToolPolicyMap leaves key legitimacy and the missing
// implemented-tool refusals with the existing validator. Unknown/wildcard names
// are never added to the universe; MCP keys retain their documented exception.
//
// An always-ask tool (tools.AlwaysAskTools) may be left out of a replacement
// map: leaving it out is how its per-agent entry is cleared, which restores
// inheritance of the global policy (channels-spec-r8 FR-037, T-10 rows 8-9).
// That inheritance can only resolve to ask or deny for such a tool (FR-036),
// so the omission never loosens the agent below what it stored.
//
// Skill may be left out too (Skills & Tools C-21 row): it has no per-agent
// value, so a map without it is complete.
func validateSubmittedBuiltinToolPolicyMap[V ~string](submitted map[string]V) config.SubmittedToolPolicyDefects {
	universe := submittedBuiltinToolPolicyNames(submitted)
	for name := range universe {
		if _, supplied := submitted[name]; !supplied && (tools.IsAlwaysAsk(name) || name == config.SkillToolName) {
			delete(universe, name)
		}
	}
	return config.ValidateSubmittedToolPolicyMap(submitted, universe)
}

// retainReservedBuiltinToolPolicies preserves only an existing stored entry for
// a declared, not-yet-implemented tool that the request could not learn from GET
// /tools and omitted. Call inside the store mutation, using its current record.
// This never seeds/backfills an absent entry. Supplied reservations follow normal
// replacement/override intent, including an explicit removal of a local override.
//
// A stored old Skill value is kept as well: a record whose C-19 conversion
// is deferred still holds it, and only that conversion removes it (Skills &
// Tools C-21 row); a writer never removes it itself.
func retainReservedBuiltinToolPolicies[V ~string](replacement, current map[string]config.ToolPolicy, submitted map[string]V) {
	if old, ok := current[config.SkillToolName]; ok {
		replacement[config.SkillToolName] = old
	}
	implemented := submittedBuiltinToolPolicyNames(map[string]string(nil))
	declared := buildKnownBuiltinToolNames()
	for name, policy := range current {
		if _, supplied := submitted[name]; supplied {
			continue
		}
		if _, live := implemented[name]; live {
			continue
		}
		if _, reserved := declared[name]; reserved {
			replacement[name] = policy
		}
	}
}
