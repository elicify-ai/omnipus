package omnpkg

// Agent Replace and Merge, the pure part (#1094 B8: spec D8-2, B8R-08a,
// B8R-08b, B8R-08c; CA ruling 145 item 2). No store and no Host: the gateway
// apply step reads the target, calls these functions and writes through
// agentstore (MutateStateWithAgentMD for Replace, AddAssignments for Merge).

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// agentFieldRule is what Replace does with one stored agent field (B8R-08a).
// A refuse rule has no field today; a new field without a rule is refused by
// replaceAgentRecord and fails the coverage test.
type agentFieldRule int

const (
	// agentFieldPreserve keeps the target's value (identity, local runtime,
	// bindings, fields the bundle never carries).
	agentFieldPreserve agentFieldRule = iota + 1
	// agentFieldOverwrite takes the bundle's value when it is present and not
	// empty; an absent, null or empty value keeps the target's.
	agentFieldOverwrite
	// agentFieldUnion keeps every target entry and adds the bundle's missing
	// ones (skills by skill key, MCP assignments by server id).
	agentFieldUnion
	// agentFieldTighten accepts a bundle tool or skill policy only when no
	// tool's or skill's effective policy gets less restrictive
	// (target-relative, B8R-08a; skills by CA ruling 175 line 6).
	agentFieldTighten
)

// agentFieldRules has exactly one rule per stored agent field, keyed by the
// field's JSON path in the stored record (dots join nested members). The
// subagents and tools members are split to the level where their rules
// differ.
var agentFieldRules = map[string]agentFieldRule{
	"id":                               agentFieldPreserve,
	"name":                             agentFieldPreserve,
	"type":                             agentFieldPreserve,
	"workspace":                        agentFieldPreserve,
	"created_at":                       agentFieldPreserve,
	"updated_at":                       agentFieldPreserve,
	"locked":                           agentFieldPreserve,
	"skill_grants":                     agentFieldPreserve,
	"programs":                         agentFieldPreserve,
	"subagents.allow_agents":           agentFieldPreserve,
	"subagents.model":                  agentFieldPreserve,
	"subagents.executor.kind":          agentFieldPreserve,
	"subagents.executor.cli":           agentFieldPreserve,
	"subagents.executor.cli_path":      agentFieldPreserve,
	"subagents.executor.cli_args":      agentFieldPreserve,
	"subagents.executor.env_overrides": agentFieldPreserve,
	"description":                      agentFieldOverwrite,
	"model":                            agentFieldOverwrite,
	"reasoning_effort":                 agentFieldOverwrite,
	"max_tool_iterations":              agentFieldOverwrite,
	"fallback_models":                  agentFieldOverwrite,
	"voice":                            agentFieldOverwrite,
	"figure":                           agentFieldOverwrite,
	"role":                             agentFieldOverwrite,
	"color":                            agentFieldOverwrite,
	"memory_enabled":                   agentFieldOverwrite,
	"context_window_override":          agentFieldOverwrite,
	"model_params":                     agentFieldOverwrite,
	"skills":                           agentFieldUnion,
	"tools.mcp.servers":                agentFieldUnion,
	"tools.builtin.policies":           agentFieldTighten,
	"tools.skills.policies":            agentFieldTighten,
}

// Agent match reasons (B8R-08b): why a live agent with the bundle agent's
// name is not a Replace or Merge target.
const (
	agentNotTargetBuiltIn          = "built_in"
	agentNotTargetTypeMismatch     = "type_mismatch"
	agentNotTargetExecutorMismatch = "executor_mismatch"
)

// agentExecutorKind is the executor kind an agent runs on; no executor is
// native.
func agentExecutorKind(a config.AgentConfig) config.ExecutorKind {
	if a.Subagents != nil && a.Subagents.Executor != nil && a.Subagents.Executor.Kind != "" {
		return a.Subagents.Executor.Kind
	}
	return config.ExecutorKindNative
}

// isBuiltInAgent reports a built-in, system or shipped agent: never a target.
func isBuiltInAgent(a config.AgentConfig) bool {
	if coreagent.IsCoreAgent(a.ID) {
		return true
	}
	switch a.ResolveType(coreagent.IsCoreAgent) {
	case config.AgentTypeCore, config.AgentTypeSystem:
		return true
	}
	return false
}

// matchAgentTargets lists the live agents a bundle agent may replace or merge
// into (B8R-08b, D8-2): same name by nameKey, not built-in, same type and
// same executor kind, in live order. A same-name agent that is not a target
// is named in notTarget (agent id → reason). Several targets are all
// returned; the caller never picks one silently.
func matchAgentTargets(bundle config.AgentConfig, live []config.AgentConfig) (targets []config.AgentConfig, notTarget map[string]string) {
	key := nameKey(bundle.Name)
	if key == "" {
		return nil, nil
	}
	bundleType := bundle.ResolveType(nil)
	bundleKind := agentExecutorKind(bundle)
	for _, a := range live {
		if nameKey(a.Name) != key {
			continue
		}
		reason := ""
		switch {
		case isBuiltInAgent(a):
			reason = agentNotTargetBuiltIn
		case a.ResolveType(coreagent.IsCoreAgent) != bundleType:
			reason = agentNotTargetTypeMismatch
		case agentExecutorKind(a) != bundleKind:
			reason = agentNotTargetExecutorMismatch
		}
		if reason != "" {
			if notTarget == nil {
				notTarget = map[string]string{}
			}
			notTarget[a.ID] = reason
			continue
		}
		targets = append(targets, a)
	}
	return targets, notTarget
}

// replaceAgentRecord returns target with the bundle applied by the field
// matrix (B8R-08a). present is the map decodeAgentRecord returned for the
// bundle record (a key there is a present field); its MCP names are already
// rewritten by the import's rename map. effective is the real two-layer
// resolver for this install (agent policy map, tool name → "allow", "ask" or
// "deny"), and tools lists every tool name the install knows. A present field
// without a rule is refused.
func replaceAgentRecord(target, bundle config.AgentConfig, present map[string]any,
	effective func(policies map[string]config.ToolPolicy, tool string) string, tools []string,
) (config.AgentConfig, error) {
	if err := checkAgentFieldRules(present, ""); err != nil {
		return config.AgentConfig{}, err
	}
	out, err := agentRecordMap(target)
	if err != nil {
		return config.AgentConfig{}, err
	}
	keys := make([]string, 0, len(agentFieldRules))
	for k := range agentFieldRules {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		switch agentFieldRules[key] {
		case agentFieldPreserve:
		case agentFieldOverwrite:
			if v, ok := lookupPath(present, key); ok && !emptyFieldValue(v) {
				setPath(out, key, v)
			}
		case agentFieldUnion:
			if unionErr := unionField(out, present, key); unionErr != nil {
				return config.AgentConfig{}, unionErr
			}
		case agentFieldTighten:
			if key == agentSkillPoliciesField {
				if policies, changed := tightenSkillPolicies(target, bundle); changed {
					setPath(out, key, policies)
				}
				continue
			}
			policies, tightenErr := tightenPolicies(target, bundle, effective, tools)
			if tightenErr != nil {
				return config.AgentConfig{}, tightenErr
			}
			deletePath(out, key)
			if len(policies) > 0 {
				setPath(out, key, policies)
			}
		default:
			return config.AgentConfig{}, fmt.Errorf("omnpkg: agent field %q has no replace rule", key)
		}
	}
	b, encodeErr := json.Marshal(out)
	if encodeErr != nil {
		return config.AgentConfig{}, fmt.Errorf("omnpkg: encode replaced agent: %w", encodeErr)
	}
	var result config.AgentConfig
	if decodeErr := json.Unmarshal(b, &result); decodeErr != nil {
		return config.AgentConfig{}, fmt.Errorf("omnpkg: decode replaced agent: %w", decodeErr)
	}
	return result, nil
}

// mergeAgentAdds lists the skill names and MCP server ids of bundle that
// target lacks (B8R-08c): a skill held by key in the list or the grants is
// not missing, an MCP server is matched by id. Both empty means nothing is
// added and no store call is made (S-03a).
func mergeAgentAdds(target, bundle config.AgentConfig) (skillNames, mcp []string) {
	held := map[string]bool{}
	for _, s := range target.Skills {
		held[skills.SkillKey(s)] = true
	}
	for k := range target.SkillGrants {
		held[skills.SkillKey(k)] = true
	}
	for _, s := range bundle.Skills {
		k := skills.SkillKey(s)
		if k == "" || held[k] {
			continue
		}
		held[k] = true
		skillNames = append(skillNames, s)
	}
	heldMCP := map[string]bool{}
	for _, id := range agentMCPServerIDs(target) {
		heldMCP[id] = true
	}
	for _, id := range agentMCPServerIDs(bundle) {
		if id == "" || heldMCP[id] {
			continue
		}
		heldMCP[id] = true
		mcp = append(mcp, id)
	}
	return skillNames, mcp
}

func agentMCPServerIDs(a config.AgentConfig) []string {
	if a.Tools == nil {
		return nil
	}
	ids := make([]string, 0, len(a.Tools.MCP.Servers))
	for _, b := range a.Tools.MCP.Servers {
		ids = append(ids, b.ID)
	}
	return ids
}

// agentRecordMap is the stored encoding of a as a generic map.
func agentRecordMap(a config.AgentConfig) (map[string]any, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: encode target agent: %w", err)
	}
	var m map[string]any
	if decodeErr := json.Unmarshal(b, &m); decodeErr != nil {
		return nil, fmt.Errorf("omnpkg: decode target agent: %w", decodeErr)
	}
	return m, nil
}

// checkAgentFieldRules refuses a present field with no rule: a member is
// decided when its path is a rule key, or when it is an object on the way to
// rule keys and all its members are decided.
func checkAgentFieldRules(m map[string]any, prefix string) error {
	for k, v := range m {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		if _, ok := agentFieldRules[path]; ok {
			continue
		}
		child, isMap := v.(map[string]any)
		if isMap && hasRuleBelow(path) {
			if err := checkAgentFieldRules(child, path); err != nil {
				return err
			}
			continue
		}
		return fmt.Errorf("omnpkg: agent field %q has no replace rule", path)
	}
	return nil
}

func hasRuleBelow(path string) bool {
	for k := range agentFieldRules {
		if strings.HasPrefix(k, path+".") {
			return true
		}
	}
	return false
}

func lookupPath(m map[string]any, path string) (any, bool) {
	parts := strings.Split(path, ".")
	var cur any = m
	for _, p := range parts {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = obj[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func setPath(m map[string]any, path string, v any) {
	parts := strings.Split(path, ".")
	cur := m
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = v
}

func deletePath(m map[string]any, path string) {
	parts := strings.Split(path, ".")
	cur := m
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, parts[len(parts)-1])
}

// emptyFieldValue is a null, empty string, empty list or empty object: an
// overwrite field with such a value keeps the target's value.
func emptyFieldValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// unionField appends to the target list at path the bundle entries it lacks,
// in bundle order: skills by skill key, MCP assignments by server id.
func unionField(out, present map[string]any, path string) error {
	add, ok := lookupPath(present, path)
	if !ok || add == nil {
		return nil
	}
	addList, isList := add.([]any)
	if !isList {
		return fmt.Errorf("omnpkg: bundle agent field %q is not a list", path)
	}
	var cur []any
	if v, has := lookupPath(out, path); has && v != nil {
		if cur, isList = v.([]any); !isList {
			return fmt.Errorf("omnpkg: target agent field %q is not a list", path)
		}
	}
	key := func(item any) (string, error) {
		if path == "skills" {
			s, isString := item.(string)
			if !isString {
				return "", fmt.Errorf("omnpkg: agent skills entry is not a name")
			}
			return skills.SkillKey(s), nil
		}
		obj, isMap := item.(map[string]any)
		if !isMap {
			return "", fmt.Errorf("omnpkg: agent field %q entry is not an object", path)
		}
		id, _ := obj["id"].(string)
		return id, nil
	}
	held := map[string]bool{}
	for _, item := range cur {
		k, err := key(item)
		if err != nil {
			return err
		}
		held[k] = true
	}
	merged := append([]any{}, cur...)
	for _, item := range addList {
		k, err := key(item)
		if err != nil {
			return err
		}
		if k == "" || held[k] {
			continue
		}
		held[k] = true
		merged = append(merged, item)
	}
	if len(merged) > 0 {
		setPath(out, path, merged)
	}
	return nil
}

// policyRank orders effective policies by restriction: deny over ask over
// allow. ok is false for any other value.
func policyRank(p string) (rank int, ok bool) {
	switch config.ToolPolicy(p) {
	case config.ToolPolicyAllow:
		return 0, true
	case config.ToolPolicyAsk:
		return 1, true
	case config.ToolPolicyDeny:
		return 2, true
	}
	return 0, false
}

// tightenPolicies is the target-relative tighten rule (B8R-08a, R3-05): the
// bundle's policy entries (exact and wildcard keys; MCP names already
// rewritten), sorted by key, are tried one at a time against the target's
// current map; an entry is accepted only if no tool name's effective policy
// under the real resolver gets less restrictive, over every tool name the
// install knows plus every exact name either map carries. Otherwise it is
// dropped. Target-only entries are kept; an entry whose value is not allow,
// ask or deny is dropped.
func tightenPolicies(target, bundle config.AgentConfig,
	effective func(map[string]config.ToolPolicy, string) string, tools []string,
) (map[string]config.ToolPolicy, error) {
	current := map[string]config.ToolPolicy{}
	if target.Tools != nil {
		for k, v := range target.Tools.Builtin.Policies {
			current[k] = v
		}
	}
	if bundle.Tools == nil || len(bundle.Tools.Builtin.Policies) == 0 {
		return current, nil
	}
	if effective == nil {
		return nil, errors.New("omnpkg: no tool policy resolver for the tighten rule")
	}
	incoming := bundle.Tools.Builtin.Policies
	nameSet := map[string]bool{}
	for _, n := range tools {
		nameSet[n] = true
	}
	for k := range incoming {
		nameSet[k] = true
	}
	for k := range current {
		nameSet[k] = true
	}
	names := make([]string, 0, len(nameSet))
	for n := range nameSet {
		if n != "" && !strings.HasSuffix(n, "*") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	keys := make([]string, 0, len(incoming))
	for k := range incoming {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		val := incoming[key]
		if _, valid := policyRank(string(val)); !valid {
			continue
		}
		if have, has := current[key]; has && have == val {
			continue
		}
		candidate := make(map[string]config.ToolPolicy, len(current)+1)
		for k, v := range current {
			candidate[k] = v
		}
		candidate[key] = val
		loosens, err := policyLoosens(current, candidate, names, effective)
		if err != nil {
			return nil, err
		}
		if !loosens {
			current = candidate
		}
	}
	return current, nil
}

// policyLoosens reports whether any name's effective policy under candidate
// is less restrictive than under current.
func policyLoosens(current, candidate map[string]config.ToolPolicy, names []string,
	effective func(map[string]config.ToolPolicy, string) string,
) (bool, error) {
	for _, name := range names {
		before, ok := policyRank(effective(current, name))
		if !ok {
			return false, fmt.Errorf("omnpkg: resolver gave an unknown policy for %q", name)
		}
		after, ok := policyRank(effective(candidate, name))
		if !ok {
			return false, fmt.Errorf("omnpkg: resolver gave an unknown policy for %q", name)
		}
		if after < before {
			return true, nil
		}
	}
	return false, nil
}

// agentSkillPoliciesField is the stored path of the agent's own skill
// permissions (config.AgentSkillsCfg).
const agentSkillPoliciesField = "tools.skills.policies"

// tightenSkillPolicies is the target-relative tighten rule for the agent's
// skill permissions (CA ruling 175 line 6, the B8R-08a tool-policy rule): the
// bundle's entries, sorted by key, are tried one at a time against the
// target's current map; an entry is accepted only if no skill's effective
// permission gets less restrictive (deny over ask over allow), else it is
// dropped. Target-only entries are kept; an entry whose value is not allow,
// ask or deny is dropped. The effective permission is the one skill
// resolver, tools.ResolveSkillDecision (no third layer), read with the
// global value at its loosest (allow, which is also the God Mode floor): the
// agent value is then the whole permission layer, so an entry accepted here
// loosens no skill under any global value the install has now or later.
// Named effect (CA ruling 179 item 2): when the install already denies a
// skill, an entry that would only loosen the agent's own value is dropped,
// and the agent keeps its stricter value.
// changed is false when the result equals the target's map; the caller then
// leaves the stored field exactly as it was.
func tightenSkillPolicies(target, bundle config.AgentConfig) (policies map[string]config.ToolPolicy, changed bool) {
	current := map[string]config.ToolPolicy{}
	if target.Tools != nil && target.Tools.Skills != nil {
		for k, v := range target.Tools.Skills.Policies {
			current[k] = v
		}
	}
	if bundle.Tools == nil || bundle.Tools.Skills == nil || len(bundle.Tools.Skills.Policies) == 0 {
		return current, false
	}
	incoming := bundle.Tools.Skills.Policies
	keys := make([]string, 0, len(incoming))
	for k := range incoming {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		val := incoming[key]
		if _, valid := policyRank(string(val)); !valid || key == "" {
			continue
		}
		if have, has := current[key]; has && have == val {
			continue
		}
		candidate := make(map[string]config.ToolPolicy, len(current)+1)
		for k, v := range current {
			candidate[k] = v
		}
		candidate[key] = val
		if skillPolicyLoosens(current, candidate) {
			continue
		}
		current, changed = candidate, true
	}
	return current, changed
}

// skillPolicyLoosens reports whether any skill's effective permission under
// candidate is less restrictive than under current. Skill keys are looked up
// exactly (tools.SkillPolicyValues), so only keys in either map can differ.
func skillPolicyLoosens(current, candidate map[string]config.ToolPolicy) bool {
	for _, m := range []map[string]config.ToolPolicy{current, candidate} {
		for key := range m {
			if skillPermissionRank(key, current[key]) > skillPermissionRank(key, candidate[key]) {
				return true
			}
		}
	}
	return false
}

// skillPermissionRank is the restriction rank (allow 0, ask 1, deny 2) of the
// skill resolver's outcome for an agent value over the loosest global value.
func skillPermissionRank(key string, agent config.ToolPolicy) int {
	d := tools.ResolveSkillDecision(tools.SkillDecisionInput{
		Key: key, Granted: true, Verified: true,
		Global: config.ToolPolicyAllow, Agent: agent,
	})
	switch {
	case d.Outcome == tools.SkillOutcomeDeny:
		return 2
	case d.PermissionOpen:
		return 1
	}
	return 0
}
