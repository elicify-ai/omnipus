// ADR-092 D9 — Auto-approve for tools other than bash
// (docs/internal/specs/adr-092-auto-for-other-tools-design.md, §2/§3/§5).
//
// # What this file decides
//
// Under Auto, a call whose effective policy is "ask" runs without a prompt
// when this file's classifier says it may. Everything else keeps today's
// flow (grant store, then a human prompt, or the unattended auto-deny).
// This file never decides whether Auto is ACTIVE (God Mode off and the
// agent loop's shared Auto-approve check resolving on). Auto does not require
// an enforcing kernel sandbox (founder decision, 2026-09-24). This classifier
// never turns an allow or deny into anything else. It only answers: "given
// Auto is on and this call would ask, may it run?"
//
// # API for the agent loop (lane L3)
//
//	ClassifyAutoApprove(ctx, toolName, tool, args) AutoVerdict
//
// The one per-call entry point. ctx MUST be the same turn context the tool's
// Execute will receive (it carries the agent id, workspace id, work folder
// re-root and ReadConfined facts that ResolveTurnFSPolicy reads), tool is
// the agent's own registered instance (ts.agent.Tools.Get(toolName)) or nil,
// args are the call's arguments. It returns Run=false ("asks") for:
//
//   - bash (it has its own ADR-092 mechanism; class AutoShellMode),
//   - every ask-list tool (class AutoAsks),
//   - any name not in the table unless it is an MCP tool whose own
//     classifier approves it (the default for an unknown tool is ASKS),
//   - a RUNS-IF tool whose arguments fail its condition, whose instance is
//     nil or does not implement AutoApproveClassifier, or whose classifier
//     panics.
//
// It returns Run=true for every unconditional RUNS tool, and for a RUNS-IF
// or MCP tool whose own classifier approves this call's arguments.
//
//	WithAutoApproved(ctx, AutoPin) context.Context
//	AutoPinFrom(ctx) (AutoPin, bool)
//	AutoPinForVerdict(toolName, AutoVerdict) AutoPin
//
// When the loop dispatches a call because Auto ran it, it pins the decision
// on the tool's execution context with WithAutoApproved(execCtx,
// AutoPinForVerdict(toolName, verdict)) — the same pattern as
// withPinnedShellMode. The pin is what makes the decision once-per-call:
// each RUNS-IF file tool re-checks its FINAL resolved path against the pin
// (RecheckAutoPin) and refuses — without prompting again — if the path no
// longer satisfies the workspace rule (for example a symlink swapped between
// classification and use). A pin of class "runs" made no location claim, so
// it is never re-checked (ADR-092 correction note, founder decision D8); a
// pin with no class at all is re-checked (fail-closed). A call dispatched
// without a pin (human-approved, or policy allow) is never affected by the
// re-check.
//
// # The workspace path rule (§2, founder ruling J2)
//
// AutoWorkspacePath is the rule, written once: the tool's OWN
// ResolveTurnFSPolicy (no grant overlay, so a bash path grant never widens
// it), then the tool's OWN ResolvePathAllowingPatterns (same op, same
// patterns), then: not in the secret set (fspolicy.IsCarveOut) AND within
// policy.WorkDir or one of policy.AllowedRoots (mounts), tested with
// fspolicy.CoversForGrant. It governs the write and send tools
// (write_file, edit_file, append_file, send_file, browser_screenshot's
// destination): one of those outside the workspace and its mounts asks.
// The reading tools (read_file, list_directory, grep) are class "runs" and
// never consult it (#920, ADR-092 D9 amendment of 2026-09-26). Because the
// classifier resolves through the exact functions the tool uses, the two can
// never disagree about which file a path names.
package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// AutoApproveClass is a tool's Auto-approve classification (§3). The zero
// value is AutoAsks, so a tool nobody classified still asks.
type AutoApproveClass uint8

const (
	// AutoAsks: always asks under Auto; auto-denied in an unattended run.
	AutoAsks AutoApproveClass = iota
	// AutoRuns: runs under Auto whatever the arguments.
	AutoRuns
	// AutoRunsIfArgs: runs only when this call's arguments meet the tool's
	// condition (the J2 workspace path rule for every current member). The
	// tool's live instance must implement AutoApproveClassifier.
	AutoRunsIfArgs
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
	case AutoRunsIfArgs:
		return "runs_if_args"
	case AutoShellMode:
		return "shell_mode"
	default:
		return "asks"
	}
}

// AutoVerdictClass is the typed spelling of an AutoVerdict/AutoPin's Class
// field (T1, pkg/tools/auto_approve.go review): the four values below are
// the only intended members. The named type stops a plain string
// variable from being assigned without an explicit conversion; an untyped
// string literal still compiles (Go constant assignability), so new values
// belong in the const block below, not inline.
type AutoVerdictClass string

// Verdict class strings recorded on AutoVerdict.Class (and so in the
// tool.auto_approved audit row).
const (
	AutoVerdictClassRuns              AutoVerdictClass = "runs"
	AutoVerdictClassRunsIfArgs        AutoVerdictClass = "runs_if_args"
	AutoVerdictClassMCPNotDestructive AutoVerdictClass = "mcp_not_destructive"
	AutoVerdictClassAsks              AutoVerdictClass = "asks"
)

// autoApproveClasses is the §3 table, transcribed one-for-one from the
// founder file /Users/danielpiatkowski/Desktop/auto-approve-choices.json
// (saved 2026-09-23T14:20:18Z): every catalog tool listed explicitly, plus
// bash. "runs" entries become AutoRuns, except the five whose file
// argument carries the J2 path rule (AutoRunsIfArgs); "asks" entries
// become AutoAsks. MCP tools are never listed here (§4) — they are
// classified by their own annotations. read_file and list_directory moved
// from AutoRunsIfArgs to AutoRuns for #920 (founder decisions D2/D3,
// ADR-092 D9 amendment of 2026-09-26), joining grep.
var autoApproveClasses = map[string]AutoApproveClass{

	// Files
	"read_file":      AutoRuns,
	"list_directory": AutoRuns,
	"write_file":     AutoRunsIfArgs,
	"edit_file":      AutoRunsIfArgs,
	"append_file":    AutoRunsIfArgs,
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
	"environment_setup": AutoAsks,
	"serve_web":         AutoAsks,

	// Sending out
	"send_message": AutoRuns,
	// answer_request is a thin front for send_message's reply_to form (same reply
	// admission, same authorization), so it classifies exactly as send_message.
	"answer_request": AutoRuns,
	"send_file":      AutoRunsIfArgs,
	// show_to_user opens a viewer on a file the agent can already read; it
	// reads and sends nothing (chat-links FR-019).
	"show_to_user": AutoRuns,
	"send_email":   AutoAsks,
	"reply":        AutoAsks,
	// create_email_draft only appends to the mailbox's own Drafts folder and
	// never sends, so it runs under Auto like the other non-sending email
	// tools (founder ruling 2026-09-26, decision D45); D33: attachments add
	// NO separate touch point, this entry governs the whole call.
	"create_email_draft": AutoRuns,
	"read_inbox":         AutoRuns,
	"search_email":       AutoRuns,
	"read_message":       AutoRuns,
	// Attachment tools (w4 F3, founder Q4=A): list/read follow the read
	// tools (structure/text metadata only, nothing written); the save tool
	// rides the EXISTING workspace-path conditional class exactly like
	// write_file/send_file — its destination is always the workspace mail
	// hierarchy (no path argument to abuse), and Auto-approve off / a
	// declined ask / an effective deny behave exactly as for any other
	// ask-default tool. No attachment-specific approval exists.
	"list_email_attachments":    AutoRuns,
	"read_email_attachment":     AutoRuns,
	"download_email_attachment": AutoRunsIfArgs,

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
	"browser_screenshot":    AutoRunsIfArgs,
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
	"run_doctor": AutoAsks,
	"get_usage":  AutoRuns,

	// System (providers)
	"list_providers":     AutoRuns,
	"list_models":        AutoRuns,
	"configure_provider": AutoAsks,
	"test_provider":      AutoAsks,

	// System (channels)
	"list_channels":     AutoRuns,
	"enable_channel":    AutoAsks,
	"disable_channel":   AutoAsks,
	"configure_channel": AutoAsks,
	"test_channel":      AutoAsks,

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

	// Omnipus system agent (omnipus-system-agent FR-021, BDD-3.3): the
	// connection, permission and secret-removal/selection tools are on the
	// explicit ask-list — Auto never runs them without a person's approval,
	// and an unattended run refuses them. Asking for a secret on the card,
	// listing secret names and mailboxes, and reading the agent's own
	// conversations run like the other reads (the secret card is itself the
	// person's step).
	"connect_channel": AutoAsks,
	// channels-spec-r8 FR-032/T-10 row 11: explicit entry, never the
	// unknown-name fallback.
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
// table is AutoAsks: in the flipped model a tool someone forgot to classify
// still asks.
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

// PinnedPath is one resolved path an approving classifier checked: Real is
// the resolved absolute path, Access the fspolicy.PathGrantAccessRead|
// PathGrantAccessWrite bitmask the call needs on it.
type PinnedPath struct {
	Real   string
	Access uint64
}

// AutoVerdict is the classifier's answer for one call. Run=false means
// "asks": the loop falls through to the grant store and the prompt (or the
// unattended auto-deny). Class and Reason are recorded in the audit row;
// Paths is set only by the RUNS-IF file tools, for the pin and the audit.
type AutoVerdict struct {
	Run    bool
	Class  AutoVerdictClass
	Reason string
	Paths  []PinnedPath
}

// AutoApproveClassifier is implemented by every AutoRunsIfArgs tool and by
// MCPTool. It must never refuse the call itself — an argument it cannot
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
	case AutoRunsIfArgs:
		return classifyWithInstance(ctx, toolName, tool, args)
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
		verdict.Paths = nil
	}
	return verdict
}

// AutoWorkspacePath applies the §2 workspace path rule (J2) to one path
// argument, resolving it exactly the way the calling tool will:
// ResolveTurnFSPolicy(ctx, agentHome, restrict) with no grant overlay, then
// ResolvePathAllowingPatterns with the tool's own op and patterns. It
// returns the pinned resolved path and true when the path is outside the
// secret set and within the work folder or a mount; otherwise false and the
// reason. Any resolution error is a false (asks), never a refusal.
func AutoWorkspacePath(
	ctx context.Context,
	agentHome string,
	restrict bool,
	toolName string,
	op FSOp,
	raw string,
	patterns []*regexp.Regexp,
	access uint64,
) (PinnedPath, bool, string) {
	policy, err := ResolveTurnFSPolicy(ctx, agentHome, restrict)
	if err != nil {
		return PinnedPath{}, false, fmt.Sprintf("filesystem policy could not be resolved: %v", err)
	}
	handle, err := ResolvePathAllowingPatterns(ctx, policy, toolName, "", op, raw, patterns)
	if err != nil {
		return PinnedPath{}, false, fmt.Sprintf("path %q could not be resolved: %v", raw, err)
	}
	realPath, realErr := handle.RealPath()
	if closeErr := handle.Close(); closeErr != nil {
		slog.Warn("auto-approve: closing classifier path handle failed", "tool", toolName, "error", closeErr)
	}
	if realErr != nil {
		return PinnedPath{}, false, fmt.Sprintf("path %q has no resolved location: %v", raw, realErr)
	}
	if ok, reason := autoPathCovered(policy, realPath); !ok {
		return PinnedPath{}, false, reason
	}
	return PinnedPath{Real: realPath, Access: access}, true, ""
}

// autoPathCovered is the J2 containment test on an already-resolved path:
// not a secret, and inside WorkDir or a mount. It uses the policy's own
// AllowedRoots — never an allow-pattern grant ResolvePathAllowingPatterns
// may add for a single call — so the operator's regex axis does not widen
// what Auto runs.
func autoPathCovered(policy fspolicy.FSPolicy, realPath string) (bool, string) {
	if fspolicy.IsCarveOut(realPath, policy) {
		return false, fmt.Sprintf("%q is in the protected secret set", realPath)
	}
	// Skills spec r15 §10.1 item 4: a path inside <home>/skills/ always
	// asks, so the standard card appears for a skill change under Auto.
	if fspolicy.CoversForDeny(registrySkillsRoot(), realPath) {
		return false, "skill folder changes always ask"
	}
	if policy.WorkDir != "" && fspolicy.CoversForGrant(policy.WorkDir, realPath) {
		return true, ""
	}
	if _, own := fspolicy.OwnPlaceFor(realPath, policy); own {
		return true, "" // ResolvePath already decided what a write may touch
	}
	for _, root := range policy.AllowedRoots {
		if fspolicy.CoversForGrant(root, realPath) {
			return true, ""
		}
	}
	return false, fmt.Sprintf("%q is outside the workspace and its mounts", realPath)
}

// autoWorkspaceVerdict is the whole classifier for a single-path RUNS-IF
// file tool: the J2 rule on one argument.
func autoWorkspaceVerdict(
	ctx context.Context,
	agentHome string,
	restrict bool,
	toolName string,
	op FSOp,
	raw string,
	patterns []*regexp.Regexp,
	access uint64,
) AutoVerdict {
	pinned, ok, reason := AutoWorkspacePath(ctx, agentHome, restrict, toolName, op, raw, patterns, access)
	if !ok {
		return autoAsks(reason)
	}
	return AutoVerdict{
		Run:    true,
		Class:  AutoVerdictClassRunsIfArgs,
		Reason: toolName + " path is inside the workspace or a mount",
		Paths:  []PinnedPath{pinned},
	}
}

// AutoPin is the Auto decision pinned on one call's execution context.
//
// Class is the verdict's class (AutoVerdictClassRuns, …RunsIfArgs,
// …MCPNotDestructive), copied by AutoPinForVerdict. RecheckAutoPin skips a
// pin of class AutoVerdictClassRuns (D8); the zero value "" is re-checked,
// so a pin literal built without a class keeps the fail-closed meaning it
// had before the field existed.
type AutoPin struct {
	Tool  string
	Class AutoVerdictClass
	Paths []PinnedPath
}

var ctxKeyAutoPin = &toolCtxKey{"autoApprovePin"}

// WithAutoApproved pins an Auto decision on ctx. The loop calls it only for
// a call Auto ran without a prompt.
func WithAutoApproved(ctx context.Context, pin AutoPin) context.Context {
	return context.WithValue(ctx, ctxKeyAutoPin, pin)
}

// AutoPinFrom returns the pinned Auto decision, if any.
func AutoPinFrom(ctx context.Context) (AutoPin, bool) {
	if ctx == nil {
		return AutoPin{}, false
	}
	pin, ok := ctx.Value(ctxKeyAutoPin).(AutoPin)
	return pin, ok
}

// AutoPinForVerdict builds the pin for a running verdict, carrying its
// class so RecheckAutoPin can tell a "runs" decision (no location claim)
// from a RUNS-IF one (D8).
func AutoPinForVerdict(toolName string, verdict AutoVerdict) AutoPin {
	return AutoPin{Tool: toolName, Class: verdict.Class, Paths: append([]PinnedPath(nil), verdict.Paths...)}
}

// ErrAutoPinMoved is returned by RecheckAutoPin when an auto-approved call's
// final path no longer satisfies the rule it was approved under.
var ErrAutoPinMoved = errors.New("auto-approved path no longer inside the workspace or a mount")

// RecheckAutoPin re-applies the J2 rule to a tool's final resolved path. It
// is a no-op (nil) when ctx carries no pin for toolName — a human-approved
// or allow-policy call is never affected. A pin of class
// AutoVerdictClassRuns is also a no-op: a RUNS verdict made no location
// claim for the re-check to re-verify (ADR-092 correction note, founder
// decision D8), and the secret set is not part of the pin at all —
// ResolvePath refuses fspolicy.IsCarveOut on every call. Any other pin,
// including one with an empty Class, is re-checked: the path must still be
// outside the secret set and inside the work folder or a mount, and access
// must be covered by the access the classifier pinned; otherwise the call
// is refused with an error wrapping ErrOutsideScope and ErrAutoPinMoved.
func RecheckAutoPin(ctx context.Context, toolName string, policy fspolicy.FSPolicy, realPath string, access uint64) error {
	pin, ok := AutoPinFrom(ctx)
	if !ok || pin.Tool != toolName {
		return nil
	}
	if pin.Class == AutoVerdictClassRuns {
		return nil
	}
	var pinnedAccess uint64
	for _, p := range pin.Paths {
		pinnedAccess |= p.Access
	}
	if access&^pinnedAccess != 0 {
		return fmt.Errorf("%w: %w: %s needs access %b on %q but Auto approved only %b; nothing was read or written",
			ErrOutsideScope, ErrAutoPinMoved, toolName, access, realPath, pinnedAccess)
	}
	if covered, reason := autoPathCovered(policy, realPath); !covered {
		return fmt.Errorf("%w: %w: %s: %s; nothing was read or written",
			ErrOutsideScope, ErrAutoPinMoved, toolName, reason)
	}
	return nil
}

// resolveAutoCheckedPath is ResolvePathAllowingPatterns followed by
// RecheckAutoPin on the handle's resolved path: the one call every RUNS-IF
// file tool makes instead of resolving directly. On a re-check failure the
// handle is closed and the error returned; the caller refuses.
func resolveAutoCheckedPath(
	ctx context.Context,
	policy fspolicy.FSPolicy,
	toolName string,
	op FSOp,
	raw string,
	patterns []*regexp.Regexp,
	access uint64,
) (*PathHandle, error) {
	handle, err := ResolvePathAllowingPatterns(ctx, policy, toolName, "", op, raw, patterns)
	if err != nil {
		return nil, err
	}
	if _, pinned := AutoPinFrom(ctx); !pinned {
		return handle, nil
	}
	realPath, err := handle.RealPath()
	if err == nil {
		err = RecheckAutoPin(ctx, toolName, policy, realPath, access)
	}
	if err != nil {
		if closeErr := handle.Close(); closeErr != nil {
			slog.Warn("auto-approve: closing refused path handle failed", "tool", toolName, "error", closeErr)
		}
		return nil, err
	}
	return handle, nil
}

// Every AutoRunsIfArgs file tool in this package implements the classifier.
var (
	_ AutoApproveClassifier = (*WriteFileTool)(nil)
	_ AutoApproveClassifier = (*EditFileTool)(nil)
	_ AutoApproveClassifier = (*AppendFileTool)(nil)
	_ AutoApproveClassifier = (*SendFileTool)(nil)
)
