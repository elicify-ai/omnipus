//go:build goolm && stdjson

package gateway

// Test 71, system-agent writers: the create_agent tool and the
// set_agent_permissions tool, both through tool_policy_changes. The oracle is in
// agent_writers_skill_tool_value_red_test.go (spec C-21 row "per-agent Skill tool
// value": "`create_agent` with a `Skill` tool change: `allow` is a no-op,
// `ask`/`deny` refused"; "`set_agent_permissions` `tool_policy_changes` naming
// `Skill`: same as create"; a refused value answers with the fixed sentence and
// stores nothing).
//
// The spec does not fix the shape of a tool's no-op answer (Q-NOOP-SHAPE), so an
// allow row asserts only "no error and nothing stored". Nor does it name the
// error code of a tool refusal, so a refusal row asserts the sentence, carried
// in error.message of the tool's JSON answer, and that nothing was stored.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/agentrecord"

	"github.com/stretchr/testify/require"
)

// swToolErrorMessage decodes a refused tool result ({"error":{"message":...}})
// and returns error.message. It fails when the result is not an error result.
func swToolErrorMessage(t *testing.T, res *tools.ToolResult, what string) string {
	t.Helper()
	require.NotNil(t, res, "%s: the tool returned no result", what)
	require.True(t, res.IsError, "%s: a refused Skill value must come back as an error result, got: %s", what, res.ForLLM)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &body), "%s: the error result is JSON: %s", what, res.ForLLM)
	detail, ok := body["error"].(map[string]any)
	require.True(t, ok, "%s: the error result carries an error object: %s", what, res.ForLLM)
	message, _ := detail["message"].(string)
	return message
}

// swToolCreate drives the real create_agent tool for a Main agent; changes is
// the tool_policy_changes argument, or nil to leave it out.
func swToolCreate(t *testing.T, api *restAPI, name string, changes map[string]any) *tools.ToolResult {
	t.Helper()
	args := map[string]any{
		"name": name, "description": "A colleague for test 71.", "soul": "A test colleague.", "model": "scripted-model",
	}
	if changes != nil {
		args["tool_policy_changes"] = changes
	}
	return systools.NewAgentCreateTool(sysDepsFor(t, api)).Execute(context.Background(), args)
}

// swToolCreatedID reads the id out of a successful create_agent answer.
func swToolCreatedID(t *testing.T, res *tools.ToolResult, what string) string {
	t.Helper()
	require.NotNil(t, res, "%s: the tool returned no result", what)
	require.False(t, res.IsError, "%s: the create must succeed: %s", what, res.ForLLM)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &body), "%s: the answer is JSON: %s", what, res.ForLLM)
	id, _ := body["id"].(string)
	require.NotEmpty(t, id, "%s: the answer names the new agent: %s", what, res.ForLLM)
	return id
}

// swToolSetPermissions drives the real set_agent_permissions tool with a
// tool_policy_changes patch, reading the agent's revision first.
func swToolSetPermissions(t *testing.T, api *restAPI, id string, changes map[string]any) *tools.ToolResult {
	t.Helper()
	before, err := agentstore.New(api.homePath).ReadState(id)
	require.NoError(t, err, "setup: read the revision of %s", id)
	return systools.NewAgentPermissionsTool(sysDepsFor(t, api)).Execute(context.Background(), map[string]any{
		"id": id, "revision": before.Revision, "tool_policy_changes": changes,
	})
}

func swSet(pairs map[string]any) map[string]any { return map[string]any{"set": pairs} }

// swCreateAgentToolRows: create_agent with a Skill tool change.
func swCreateAgentToolRows(t *testing.T) {
	t.Run("control: tool_policy_changes is applied by this writer", func(t *testing.T) {
		api := swAPI(t)
		plain := swToolCreatedID(t, swToolCreate(t, api, "Plain Tool Agent", nil), "create_agent without a patch")
		require.NotEqual(t, "deny", agentrecord.Policies(t, api.homePath, plain, agentrecord.Builtin)["read_file"],
			"instrument: a create without a patch does not store read_file deny, so the patched create below shows the patch was applied")
		id := swToolCreatedID(t, swToolCreate(t, api, "Patched Tool Agent", swSet(map[string]any{"read_file": "deny"})),
			"create_agent, read_file deny")
		require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
			"control: create_agent applies tool_policy_changes, so a Skill change below could have been stored")
		swRequireNoSkill(t, api.homePath, id, "create_agent without a Skill change")
	})
	for _, value := range []string{"ask", "deny"} {
		t.Run("Skill "+value+" is refused with the spec sentence and creates nothing", func(t *testing.T) {
			api := swAPI(t)
			before := swRecordFiles(t, api.homePath)
			res := swToolCreate(t, api, "Refused Tool "+value, swSet(map[string]any{"Skill": value}))
			require.Equal(t, swRefusal, swToolErrorMessage(t, res, "create_agent, Skill "+value),
				"the refusal carries the spec's sentence")
			require.Equal(t, before, swRecordFiles(t, api.homePath), "a refused create writes no agent record")
		})
	}
	t.Run("a refused Skill value refuses the whole patch: the other change is not stored either", func(t *testing.T) {
		api := swAPI(t)
		before := swRecordFiles(t, api.homePath)
		res := swToolCreate(t, api, "Mixed Refused Tool", swSet(map[string]any{"Skill": "deny", "read_file": "deny"}))
		require.Equal(t, swRefusal, swToolErrorMessage(t, res, "create_agent, Skill deny with read_file deny"))
		require.Equal(t, before, swRecordFiles(t, api.homePath), "nothing is stored when one member of the patch is refused")
	})
	t.Run("Skill allow is a no-op: the agent is created, no Skill is stored, the other change is applied", func(t *testing.T) {
		api := swAPI(t)
		res := swToolCreate(t, api, "Allow Tool", swSet(map[string]any{"Skill": "allow", "read_file": "deny"}))
		id := swToolCreatedID(t, res, "create_agent, Skill allow with read_file deny")
		require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
			"instrument: the patch was applied beside the no-op Skill allow")
		swRequireNoSkill(t, api.homePath, id, "create_agent, Skill allow")
	})
	t.Run("Skill allow alone is a no-op and stores no Skill", func(t *testing.T) {
		api := swAPI(t)
		id := swToolCreatedID(t, swToolCreate(t, api, "Allow Alone Tool", swSet(map[string]any{"Skill": "allow"})),
			"create_agent, Skill allow alone")
		swRequireNoSkill(t, api.homePath, id, "create_agent, Skill allow alone")
	})
}

// swSetPermissionsRows: set_agent_permissions tool_policy_changes naming Skill,
// on the stored custom agent "test-agent".
func swSetPermissionsRows(t *testing.T) {
	const id = "test-agent"
	t.Run("control: tool_policy_changes is applied by this writer", func(t *testing.T) {
		api := swAPI(t)
		require.NotEqual(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
			"instrument: the record does not hold read_file deny before the change")
		res := swToolSetPermissions(t, api, id, swSet(map[string]any{"read_file": "deny"}))
		require.False(t, res.IsError, "control: %s", res.ForLLM)
		require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
			"control: set_agent_permissions applies tool_policy_changes, so a Skill change below could have been stored")
	})
	for _, value := range []string{"ask", "deny"} {
		t.Run("Skill "+value+" is refused with the spec sentence and stores nothing", func(t *testing.T) {
			api := swAPI(t)
			before := swRecordBytes(t, api.homePath, id)
			res := swToolSetPermissions(t, api, id, swSet(map[string]any{"Skill": value}))
			require.Equal(t, swRefusal, swToolErrorMessage(t, res, "set_agent_permissions, Skill "+value),
				"the refusal carries the spec's sentence")
			require.Equal(t, string(before), string(swRecordBytes(t, api.homePath, id)), "a refused change leaves the record byte-identical")
		})
	}
	t.Run("a refused Skill value refuses the whole patch: the other change is not stored either", func(t *testing.T) {
		api := swAPI(t)
		before := swRecordBytes(t, api.homePath, id)
		res := swToolSetPermissions(t, api, id, swSet(map[string]any{"Skill": "deny", "read_file": "deny"}))
		require.Equal(t, swRefusal, swToolErrorMessage(t, res, "set_agent_permissions, Skill deny with read_file deny"))
		require.Equal(t, string(before), string(swRecordBytes(t, api.homePath, id)),
			"nothing is stored when one member of the patch is refused")
	})
	t.Run("Skill allow is a no-op: no error, no Skill stored, the other change is applied", func(t *testing.T) {
		api := swAPI(t)
		res := swToolSetPermissions(t, api, id, swSet(map[string]any{"Skill": "allow", "read_file": "deny"}))
		require.False(t, res.IsError, "an allow for Skill is accepted: %s", res.ForLLM)
		require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
			"instrument: the patch was applied beside the no-op Skill allow")
		swRequireNoSkill(t, api.homePath, id, "set_agent_permissions, Skill allow")
	})
	t.Run("Skill allow alone is accepted and stores no Skill", func(t *testing.T) {
		api := swAPI(t)
		res := swToolSetPermissions(t, api, id, swSet(map[string]any{"Skill": "allow"}))
		require.False(t, res.IsError, "an allow for Skill alone is accepted: %s", res.ForLLM)
		swRequireNoSkill(t, api.homePath, id, "set_agent_permissions, Skill allow alone")
	})
}
