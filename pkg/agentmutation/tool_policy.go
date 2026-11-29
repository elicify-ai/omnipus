package agentmutation

import (
	"errors"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

var ErrCeilingChanged = errors.New("agentmutation: global ceiling changed")

type ToolPolicyChanges struct {
	Set    map[string]config.ToolPolicy
	Remove []string
}

func validPolicy(p config.ToolPolicy) bool {
	return p == config.ToolPolicyAllow || p == config.ToolPolicyAsk || p == config.ToolPolicyDeny
}

// acceptedPolicyName is the one name rule for every caller of
// ApplyToolPolicyChanges (tool-parity spec r17 §7.5 AG-07, FR-132, dataset
// D-10, #1295): a built-in tool name or an MCP policy key (prefix "mcp_",
// patterns included), the same rule as SelectOverrides.
func acceptedPolicyName(name string, known map[string]struct{}) bool {
	if _, builtin := known[name]; builtin {
		return true
	}
	return strings.HasPrefix(name, config.MCPToolPolicyKeyPrefix)
}

// ApplyToolPolicyChanges applies set and remove to a copy of current. .set
// takes acceptedPolicyName; .remove takes the same plus any key currently
// stored on the agent, so stale entries can be removed (r17 FR-132, D-10).
// current is never mutated, including on refusal.
func ApplyToolPolicyChanges(current map[string]config.ToolPolicy, patch ToolPolicyChanges, known map[string]struct{}) (map[string]config.ToolPolicy, error) {
	// Skill has no per-agent value (Skills & Tools C-21 row): set allow is
	// accepted and not stored, set ask or deny is refused, and a removal is
	// a no-op (a stored old value leaves only through the C-19 conversion).
	if v, ok := patch.Set[config.SkillToolName]; ok && v != config.ToolPolicyAllow {
		return nil, &FieldError{Code: InvalidInput, Fields: []string{"tool_policy_changes.set"},
			Reason: config.AgentSkillToolRefusal, Message: config.AgentSkillToolRefusal}
	}
	seenRemove := make(map[string]struct{}, len(patch.Remove))
	for _, name := range patch.Remove {
		if _, exists := seenRemove[name]; exists {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"tool_policy_changes.remove"}, Reason: "duplicate removal: " + name}
		}
		seenRemove[name] = struct{}{}
		if _, stored := current[name]; !stored && !acceptedPolicyName(name, known) {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"tool_policy_changes.remove"}, Reason: "unknown tool: " + name}
		}
		if _, overlap := patch.Set[name]; overlap {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"tool_policy_changes"}, Reason: "tool appears in both set and remove: " + name}
		}
	}
	for name, policy := range patch.Set {
		if !acceptedPolicyName(name, known) {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"tool_policy_changes.set"}, Reason: "unknown tool: " + name}
		}
		if !validPolicy(policy) {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"tool_policy_changes.set"}, Reason: fmt.Sprintf("invalid policy %q for %s", policy, name)}
		}
	}
	out := make(map[string]config.ToolPolicy, max(len(current), len(patch.Set)))
	for name, policy := range current {
		out[name] = policy
	}
	for name, policy := range patch.Set {
		if name == config.SkillToolName {
			continue
		}
		out[name] = policy
	}
	for _, name := range patch.Remove {
		if name == config.SkillToolName {
			continue
		}
		delete(out, name)
	}
	return out, nil
}

func SelectOverrides(complete map[string]config.ToolPolicy, overrideNames []string, ceiling map[string]config.ToolPolicy) (map[string]config.ToolPolicy, error) {
	if v, ok := complete[config.SkillToolName]; ok && v != config.ToolPolicyAllow {
		return nil, &FieldError{Code: InvalidInput, Fields: []string{"config.builtin.policies"},
			Reason: config.AgentSkillToolRefusal, Message: config.AgentSkillToolRefusal}
	}
	for name, global := range ceiling {
		if name == config.SkillToolName {
			continue // may be left out; never stored (C-21 row)
		}
		value, ok := complete[name]
		if !ok || !validPolicy(value) {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"config.builtin.policies"}, Reason: "missing or invalid tool: " + name}
		}
		_ = global
	}
	for name, value := range complete {
		if _, builtin := ceiling[name]; builtin {
			continue
		}
		if !strings.HasPrefix(name, config.MCPToolPolicyKeyPrefix) || !validPolicy(value) {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"config.builtin.policies"}, Reason: "unknown or invalid tool: " + name}
		}
	}
	overrides := make(map[string]config.ToolPolicy, len(overrideNames))
	selected := make(map[string]struct{}, len(overrideNames))
	for _, name := range overrideNames {
		if name == config.SkillToolName {
			continue // accepted and not stored, whatever override_names says
		}
		if _, duplicate := selected[name]; duplicate {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"override_names"}, Reason: "duplicate override: " + name}
		}
		selected[name] = struct{}{}
		value, ok := complete[name]
		_, builtin := ceiling[name]
		if !ok || (!builtin && !strings.HasPrefix(name, config.MCPToolPolicyKeyPrefix)) {
			return nil, &FieldError{Code: InvalidInput, Fields: []string{"override_names"}, Reason: "unknown override: " + name}
		}
		overrides[name] = value
	}
	for name, global := range ceiling {
		if _, explicit := selected[name]; explicit || name == config.SkillToolName {
			continue
		}
		if complete[name] != global {
			return nil, fmt.Errorf("%w: inherited echo for %s is %q, current ceiling is %q", ErrCeilingChanged, name, complete[name], global)
		}
	}
	return overrides, nil
}
