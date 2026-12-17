package tools

// RED test for epic #1459 lane C (agent definition read tools).
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 test 1,
// FR-001 + FR-002; BDD-01. Oracle: the contract field order pinned by lane B in
// contracts/components/schemas/AgentDetail.yaml at commit 95d7c6e7ae (lane B
// report v2 section 3): the six new names are appended, in this exact order,
// after the existing 32. Never read from AgentFieldNames itself — the list
// below is the independent oracle.
import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAgentFieldNames_IncludeStoredDefinition(t *testing.T) {
	// The 32 names pinned before this epic (tool-parity r17 §7.12.1 + effort
	// reasoning_effort + programs + skill_permissions), in schema order, then
	// the six new stored-definition names appended in contract order:
	// legacy_fallbacks, skill_grants, stored_skill_overrides, subagents
	// (allow_agents, model{primary, provider, fallbacks}), created_at,
	// updated_at.
	want := []string{
		"name", "description", "type", "locked", "figure", "role", "color", "voice",
		"model", "provider", "reasoning_effort", "fallback_models", "model_chain", "model_params",
		"max_tool_iterations", "context_window_override", "memory_enabled",
		"soul", "agent_md", "skills", "stale_skill_grants", "tool_permissions", "skill_permissions", "stored_overrides",
		"connectors", "executor", "runnable", "program_warning", "programs",
		"activation_status", "editable_fields", "has_main_chat",
		// #1459 appended, contract order (AgentDetail.yaml 189-260 at 95d7c6e7ae):
		"legacy_fallbacks", "skill_grants", "stored_skill_overrides", "subagents",
		"created_at", "updated_at",
	}
	assert.Equal(t, want, AgentFieldNames,
		"FR-002: the selectable names are the 32 existing names plus the six new stored-definition names, appended in contract order")
}
