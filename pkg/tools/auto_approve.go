// Auto-approve for tools other than bash
// (docs/internal/specs/fewer-permission-questions-2305-spec.md, section 1).
//
// Under Auto, a call whose effective policy is "ask" runs without a prompt
// when this file's table says so. The table is the one source of the label:
// changing the setup and destroying something asks (AutoAsks), the two email
// tools ask in a chat and run in the run of a task (AutoAsksInChats), and
// every other tool runs. A tool this file does not know still asks.
//
// This file never decides whether Auto is active (the agent loop does), and
// it never turns an allow or a deny into anything else. It is no check on
// what a call may touch: each tool resolves its own path when it runs, and
// refuses what lies outside, with or without Auto.
//
// ClassifyAutoApprove is the one per-call entry point. It answers "asks" for
//
//   - bash, which has its own mechanism (class AutoShellMode),
//   - every tool of class AutoAsks,
//   - a name that is not in the table, unless it is an MCP tool whose own
//     classifier approves it,
//   - an MCP tool whose instance is missing or whose classifier panics.
package tools

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// AutoApproveClass is a tool's Auto-approve classification. The zero
// value is AutoAsks, so a tool nobody classified still asks.
type AutoApproveClass uint8

const (
	// AutoAsks: Auto does not skip the approval for this call.
	AutoAsks AutoApproveClass = iota
	// AutoRuns: runs under Auto whatever the arguments.
	AutoRuns
	// AutoAsksInChats: asks in a chat, runs in the run of a task whose Auto
	// is on (send_email, reply). Whether the call
	// is in a task run is known only at the call site, so the class alone
	// asks and the chat-or-task decision is made where the session is known
	// (pkg/agent's autoApproveFor).
	AutoAsksInChats
	// AutoShellMode: bash only. Decided by bash's own ADR-092 shell mode
	// (D3 rules, D7 filesystem, D8 network), never by this classifier. It
	// is a distinct class so the table can list bash explicitly without
	// putting it on the ask-list.
	AutoShellMode
)

// String returns the stable wire/audit spelling of the class.
func (c AutoApproveClass) String() string {
	switch c {
	case AutoRuns:
		return "runs"
	case AutoAsksInChats:
		return "asks_in_chats"
	case AutoShellMode:
		return "shell_mode"
	default:
		return "asks"
	}
}

// AutoVerdictClass is the typed spelling of an AutoVerdict's Class field:
// the three values below are the only intended members. The named type stops a plain string
// variable from being assigned without an explicit conversion; an untyped
// string literal still compiles (Go constant assignability), so new values
// belong in the const block below, not inline.
type AutoVerdictClass string

// Verdict class strings recorded on AutoVerdict.Class (and so in the
// tool.auto_approved audit row).
const (
	AutoVerdictClassRuns              AutoVerdictClass = "runs"
	AutoVerdictClassMCPNotDestructive AutoVerdictClass = "mcp_not_destructive"
	AutoVerdictClassAsksInChats       AutoVerdictClass = "asks_in_chats"
	AutoVerdictClassAsks              AutoVerdictClass = "asks"
)

// autoApproveClasses is the table: every built-in tool is listed by name.
// Changing the setup and destroying something asks (AutoAsks); the two email
// tools ask in a chat and run in the run of a task whose Auto is on
// (AutoAsksInChats); everything else runs. MCP tools are not listed here;
// their own annotations decide (MCPTool.AutoApproveVerdict).
var autoApproveClasses = map[string]AutoApproveClass{

	// Files
	"read_file":      AutoRuns,
	"list_directory": AutoRuns,
	"write_file":     AutoRuns,
	"edit_file":      AutoRuns,
	"append_file":    AutoRuns,
	"grep":           AutoRuns,
	"library_list":   AutoRuns,
	"library_read":   AutoRuns,
	"create_image":   AutoRuns,
	"list_mounts":    AutoRuns,
	"request_mount":  AutoAsks,
	// preview_document only reads the file it is given (office-preview spec
	// AD-1); it writes nothing into the workspace, so it runs like read_file.
	"preview_document": AutoRuns,

	// Web
	"search_web":        AutoRuns,
	"fetch_url":         AutoRuns,
	"find_skills":       AutoRuns,
	"install_skill":     AutoAsks,
	"environment_setup": AutoRuns,
	"serve_web":         AutoRuns,

	// Sending out
	"send_message": AutoRuns,
	// answer_request is a thin front for send_message's reply_to form (same reply
	// admission, same authorization), so it classifies exactly as send_message.
	"answer_request": AutoRuns,
	"send_file":      AutoRuns,
	// show_to_user opens a viewer on a file the agent can already read; it
	// reads and sends nothing (chat-links FR-019).
	"show_to_user": AutoRuns,
	"send_email":   AutoAsksInChats,
	"reply":        AutoAsksInChats,
	// create_email_draft only appends to the mailbox's own Drafts folder;
	// this entry covers the whole call, attachments included.
	"create_email_draft": AutoRuns,
	"read_inbox":         AutoRuns,
	"search_email":       AutoRuns,
	"read_message":       AutoRuns,
	// The save tool always writes into the workspace mail folder; it has no
	// path argument.
	"list_email_attachments":    AutoRuns,
	"read_email_attachment":     AutoRuns,
	"download_email_attachment": AutoRuns,

	// Agents & tasks
	"delegate":        AutoRuns,
	"message_parent":  AutoRuns,
	"list_agents":     AutoRuns,
	"create_plan":     AutoRuns,
	"execute_plan":    AutoRuns,
	"update_plan":     AutoRuns,
	"plan_correct":    AutoRuns,
	"stop_plan":       AutoRuns,
	"run_task":        AutoRuns,
	"create_task":     AutoRuns,
	"update_task":     AutoRuns,
	"delete_task":     AutoAsks,
	"list_tasks":      AutoRuns,
	"get_task":        AutoRuns,
	"get_plan":        AutoRuns,
	"get_goal":        AutoRuns,
	"list_jobs":       AutoRuns,
	"inspect_session": AutoRuns,
	"set_goal":        AutoRuns,
	"goal_claim":      AutoRuns,
	"set_todos":       AutoRuns,
	"AskUserQuestion": AutoRuns,
	"Skill":           AutoRuns,
	"ToolSearch":      AutoRuns,

	// Memory & knowledge
	"remember":              AutoRuns,
	"run_retrospective":     AutoRuns,
	"recall_memory":         AutoRuns,
	"recall_conversation":   AutoRuns,
	"knowledge_list":        AutoRuns,
	"knowledge_describe":    AutoRuns,
	"knowledge_find":        AutoRuns,
	"knowledge_read":        AutoRuns,
	"knowledge_edit":        AutoRuns,
	"knowledge_base_create": AutoRuns,
	"knowledge_restructure": AutoRuns,
	"knowledge_configure":   AutoRuns,

	// Browser
	"browser_navigate":      AutoRuns,
	"browser_open_tab":      AutoRuns,
	"browser_click":         AutoRuns,
	"browser_type":          AutoRuns,
	"browser_select_option": AutoRuns,
	"browser_press_key":     AutoRuns,
	"browser_hover":         AutoRuns,
	"browser_handle_dialog": AutoRuns,
	"browser_wait":          AutoRuns,
	"browser_get_text":      AutoRuns,
	"browser_snapshot":      AutoRuns,
	"browser_list_tabs":     AutoRuns,
	"browser_screenshot":    AutoRuns,
	"browser_switch_tab":    AutoRuns,
	"browser_close_tab":     AutoRuns,
	"browser_handover":      AutoRuns,
	// Page scripts and uploads follow the normal tool permission like every
	// other browser tool. Each step inside
	// browser_steps still follows its own tool's permission.
	"browser_evaluate":    AutoRuns,
	"browser_upload_file": AutoRuns,
	"browser_login":       AutoRuns,
	"browser_steps":       AutoRuns,

	// System (settings)
	"get_config": AutoRuns,
	"set_config": AutoAsks,
	"run_doctor": AutoRuns,
	"get_usage":  AutoRuns,

	// System (providers)
	"list_providers":     AutoRuns,
	"list_models":        AutoRuns,
	"configure_provider": AutoAsks,
	"test_provider":      AutoRuns,

	// System (channels)
	"list_channels":     AutoRuns,
	"enable_channel":    AutoAsks,
	"disable_channel":   AutoRuns,
	"configure_channel": AutoAsks,
	"test_channel":      AutoRuns,

	// System (MCP)
	"list_mcp_servers":  AutoRuns,
	"add_mcp_server":    AutoAsks,
	"remove_mcp_server": AutoAsks,

	// System (agents)
	"get_agent":    AutoRuns,
	"create_agent": AutoAsks,
	"update_agent": AutoAsks,
	"delete_agent": AutoAsks,

	// System (workspaces)
	"list_workspaces":  AutoRuns,
	"get_workspace":    AutoRuns,
	"create_workspace": AutoRuns,
	"update_workspace": AutoAsks,
	"delete_workspace": AutoAsks,

	// System (skills)
	"list_skills": AutoRuns,
	"get_skill":   AutoRuns, // skills spec r15 §10: a read
	"edit_skill":  AutoAsks,

	// Connections, permissions, secrets and the agent's own conversations.
	// request_secret shows a card of its own that only a person can fill in.
	"connect_channel": AutoAsks,
	// Explicit entry, never the unknown-name fallback.
	"set_channel_outbound":  AutoAsks,
	"connect_mailbox":       AutoAsks,
	"set_agent_permissions": AutoAsks,
	"remove_secret":         AutoAsks,
	"select_secret_version": AutoAsks,
	"request_secret":        AutoRuns,
	"list_secrets":          AutoRuns,
	"list_mailboxes":        AutoRuns,
	"read_conversation":     AutoRuns,

	// Shell (§3.7)
	"bash": AutoShellMode,
}

// AutoApproveClassOf returns name's classification. A name missing from the
// table is AutoAsks: a tool someone forgot to classify still asks.
func AutoApproveClassOf(name string) AutoApproveClass {
	return autoApproveClasses[name]
}

// AutoApproveClassTable returns a copy of the whole table, for the gateway's
// drift guard and the generated docs. Mutating the copy changes nothing.
func AutoApproveClassTable() map[string]AutoApproveClass {
	out := make(map[string]AutoApproveClass, len(autoApproveClasses))
	for name, class := range autoApproveClasses {
		out[name] = class
	}
	return out
}

// AutoVerdict is the classifier's answer for one call. Run=false means
// "asks": the loop falls through to the grant store and the prompt (or the
// unattended auto-deny). Class and Reason are recorded in the audit row.
type AutoVerdict struct {
	Run    bool
	Class  AutoVerdictClass
	Reason string
}

// AutoApproveClassifier is implemented by MCPTool, the only kind of tool the
// table cannot name. It must never refuse the call itself: what it cannot
// evaluate is an "asks" verdict, not an error.
type AutoApproveClassifier interface {
	AutoApproveVerdict(ctx context.Context, args map[string]any) AutoVerdict
}

// autoAsks builds an "asks" verdict with a reason.
func autoAsks(reason string) AutoVerdict {
	return AutoVerdict{Class: AutoVerdictClassAsks, Reason: reason}
}

// ClassifyAutoApprove is the per-call entry point for the agent loop; see
// the file header for the full contract. It assumes Auto is already active
// and the call's effective policy is "ask" — checking those is the caller's
// job.
func ClassifyAutoApprove(ctx context.Context, toolName string, tool Tool, args map[string]any) AutoVerdict {
	class, listed := autoApproveClasses[toolName]
	if !listed {
		if !strings.HasPrefix(toolName, "mcp_") {
			return autoAsks(fmt.Sprintf("%s has no Auto-approve classification; unclassified tools ask", toolName))
		}
		return classifyWithInstance(ctx, toolName, tool, args)
	}
	switch class {
	case AutoRuns:
		return AutoVerdict{Run: true, Class: AutoVerdictClassRuns, Reason: toolName + " runs under Auto"}
	case AutoAsksInChats:
		return AutoVerdict{Class: AutoVerdictClassAsksInChats, Reason: toolName + " asks in a chat; only the run of a task whose Auto is on runs it"}
	case AutoShellMode:
		return autoAsks("bash is decided by its own shell permission mode, not the Auto-approve classifier")
	default:
		return autoAsks(toolName + " is on the Auto-approve ask-list")
	}
}

// classifyWithInstance delegates to the tool's own AutoApproveClassifier.
// A missing instance, a missing implementation or a panic is "asks".
func classifyWithInstance(ctx context.Context, toolName string, tool Tool, args map[string]any) (verdict AutoVerdict) {
	if tool == nil {
		return autoAsks(toolName + ": no registered instance to classify the call")
	}
	classifier, ok := tool.(AutoApproveClassifier)
	if !ok {
		return autoAsks(toolName + ": tool does not implement an Auto-approve classifier")
	}
	defer func() {
		if r := recover(); r != nil {
			slog.Error("auto-approve: classifier panicked; the call asks", "tool", toolName, "panic", r)
			verdict = autoAsks(fmt.Sprintf("%s: classifier failed: %v", toolName, r))
		}
	}()
	verdict = classifier.AutoApproveVerdict(ctx, args)
	if !verdict.Run {
		verdict.Class = AutoVerdictClassAsks
	}
	return verdict
}
