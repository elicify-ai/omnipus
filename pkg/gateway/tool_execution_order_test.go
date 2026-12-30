package gateway

// B11 inventory guard for #2486 "tool calls sent together run together".
//
// Spec "Built-in decisions": one production table keyed by exact registered
// tool name in pkg/tools/tool_execution_order.go gives every registered
// built-in tool its execution-order class — T (together), K (together for
// independent known targets) or O (in order). Unlisted or
// replaced-by-unknown tools are O. knowledge_edit stands in the table as K;
// its argument mode decides whether one call is together (append_section and
// replace_body) or ordered (every other mode).
//
// The whole table is compared with the spec's table, not a sample, and every
// class and knowledge_edit mode is checked through ToolExecutionOrderFor.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// specTogetherTools are the T rows of the spec's built-in decisions table.
var specTogetherTools = []string{
	"search_web", "fetch_url", "grep", "read_file", "list_directory",
	"library_list", "library_read", "list_mounts", "list_agents", "get_agent",
	"list_tasks", "get_task", "get_plan", "get_goal", "list_jobs",
	"list_workspaces", "get_workspace", "get_config", "get_usage",
	"list_providers", "list_channels", "list_mcp_servers", "find_skills",
	"knowledge_list", "knowledge_describe", "knowledge_find", "knowledge_read",
	"read_inbox", "search_email", "list_email_attachments",
	"read_email_attachment", "inspect_session", "recall_memory", "remember",
	"create_image", "run_doctor",
}

// specKeyedTools are the K rows of the spec's built-in decisions table.
var specKeyedTools = []string{
	"write_file", "edit_file", "append_file",
}

// specOrderedTools are the O rows of the spec's built-in decisions table and
// its "Later, with what it takes" list. knowledge_edit is checked separately
// because its table row is K/O.
var specOrderedTools = []string{
	"AskUserQuestion", "Skill", "ToolSearch", "add_mcp_server",
	"answer_request", "bash", "browser_click", "browser_close_tab",
	"browser_evaluate", "browser_get_text", "browser_handle_dialog",
	"browser_handover", "browser_hover", "browser_list_tabs", "browser_login",
	"browser_navigate", "browser_open_tab", "browser_press_key",
	"browser_screenshot", "browser_select_option", "browser_snapshot",
	"browser_steps", "browser_switch_tab", "browser_type", "browser_upload_file",
	"browser_wait", "configure_channel", "configure_provider", "connect_channel",
	"create_agent", "create_email_draft", "create_plan", "create_task",
	"create_workspace", "delegate", "delete_agent", "delete_task",
	"delete_workspace", "disable_channel", "download_email_attachment",
	"edit_skill", "enable_channel", "environment_setup", "execute_plan",
	"get_skill", "goal_claim", "install_skill", "knowledge_base_create",
	"knowledge_configure", "knowledge_restructure", "list_models",
	"list_secrets", "list_skills", "message_parent", "plan_correct",
	"preview_document", "read_message", "recall_conversation",
	"remove_mcp_server", "remove_secret", "reply", "request_mount",
	"request_secret", "run_retrospective", "run_task", "select_secret_version",
	"send_email", "send_file", "send_message", "serve_web",
	"set_agent_permissions", "set_channel_outbound", "set_config", "set_goal",
	"set_todos", "show_to_user", "stop_plan", "test_channel", "test_provider",
	"update_agent", "update_plan", "update_task", "update_workspace",
}

func specExecutionOrderTable() map[string]tools.ToolExecutionOrder {
	expected := make(map[string]tools.ToolExecutionOrder,
		len(specTogetherTools)+len(specKeyedTools)+len(specOrderedTools)+1)
	for _, name := range specTogetherTools {
		expected[name] = tools.ToolTogether
	}
	for _, name := range specKeyedTools {
		expected[name] = tools.ToolKeyed
	}
	// knowledge_edit stands in the table as K; ToolExecutionOrderFor decides
	// its modes.
	expected["knowledge_edit"] = tools.ToolKeyed
	for _, name := range specOrderedTools {
		expected[name] = tools.ToolOrdered
	}
	return expected
}

func TestBuiltinToolExecutionOrder_CoversRegisteredTools(t *testing.T) {
	expected := specExecutionOrderTable()
	require.Len(t, expected, 123, "SETUP: spec table size is fixed by its T, K, knowledge_edit and O rows")

	table := tools.ToolExecutionOrderTable()
	assert.Equal(t, expected, table,
		"the production execution-order table must match the spec's table exactly, every T/K/O name and class (#2486 spec, Built-in decisions)")

	// Every non-mode tool's decision matches its table class, with and without
	// unrelated arguments.
	for name, want := range expected {
		if name == "knowledge_edit" {
			continue
		}
		assert.Equal(t, want, tools.ToolExecutionOrderFor(name, nil),
			"ToolExecutionOrderFor(%q, nil) matches its table class (#2486 spec, Built-in decisions)", name)
		assert.Equal(t, want, tools.ToolExecutionOrderFor(name, map[string]any{"op": "replace_body"}),
			"an op argument does not change the class of non-mode tool %q", name)
	}

	// knowledge_edit: K in the table; only append_section and replace_body are
	// together; every other mode and an unknown/absent mode are ordered.
	for _, op := range []string{"append_section", "replace_body"} {
		assert.Equal(t, tools.ToolKeyed, tools.ToolExecutionOrderFor("knowledge_edit", map[string]any{"op": op}),
			"knowledge_edit mode %q runs together for independent notes (#2486 spec, Built-in decisions)", op)
	}
	for _, op := range []string{"create", "set_property", "link", "embed", "relation", "", "unknown_mode"} {
		assert.Equal(t, tools.ToolOrdered, tools.ToolExecutionOrderFor("knowledge_edit", map[string]any{"op": op}),
			"knowledge_edit mode %q stays ordered (#2486 spec, Built-in decisions)", op)
	}
	assert.Equal(t, tools.ToolOrdered, tools.ToolExecutionOrderFor("knowledge_edit", nil),
		"knowledge_edit without an op stays ordered")
	assert.Equal(t, tools.ToolOrdered, tools.ToolExecutionOrderFor("knowledge_edit", map[string]any{"op": 7}),
		"a non-string knowledge_edit op stays ordered")

	// Unknown names are ordered in every argument shape.
	for _, name := range []string{"", "not_a_builtin_2486", "knowledge_edit_v2"} {
		assert.Equal(t, tools.ToolOrdered, tools.ToolExecutionOrderFor(name, nil),
			"unlisted tool %q is ordered (#2486 spec, Built-in decisions)", name)
		assert.Equal(t, tools.ToolOrdered, tools.ToolExecutionOrderFor(name, map[string]any{"op": "append_section"}),
			"unlisted tool %q with an op argument is still ordered", name)
	}

	// Policy-only names are not registered tools and must not be required in
	// the table as if they were. The spec names these three.
	known := buildKnownBuiltinToolNames()
	for _, name := range []string{"connect_mailbox", "read_conversation", "list_mailboxes"} {
		_, isKnown := known[name]
		assert.True(t, isKnown, "SETUP: %q must be a known policy name", name)
		_, inTable := table[name]
		assert.False(t, inTable, "policy-only name %q has no live registration and no table row (#2486 spec, Built-in decisions)", name)
	}
}
