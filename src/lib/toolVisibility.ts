// Client-side render filter for the chat THREAD (transcript) —
// shouldRenderToolCall (tool-call chips) and shouldRenderJudgeVerdictInThread
// (judge-verdict cards). ADR-091 D7/D10 deleted `shouldRenderSubagentSpan`
// (the SubagentBlock delegation-card gate) along with SubagentBlock itself —
// a child's own frames never arrive in the parent's bucket any more, so
// there is no span content left in the thread at any verbosity. The
// `delegate` tool-call badges are hidden in the normal thread: the grey
// event line (DelegationEventLine) is that surface now. Verbose chat still
// renders every delegate call as a badge (delegation-chat-surface spec D2 /
// AC-9). ADR-091 D7's "run is visible by default" rule is superseded for
// the non-verbose path only.
//
// The ActivityPanel slide-out's own step-level policy
// (`shouldRenderToolCallInPanel`, ToolCallBadge's `surface="panel"` prop) is
// ALSO deleted: ActivityPanel.tsx no longer renders ToolCallBadge at all —
// its rows are a flat ActivityRow (status line + open control), not
// expanded native-agent step rows — so that policy had zero production
// callers left. See ToolCallBadge.tsx for the corresponding simplification.
//
// This is a PURE UI decision — it never touches the persisted session
// transcript (JSONL on disk keeps every tool call untouched). It only
// decides whether a given tool call renders inline in the live/finalized
// chat view when "verbose chat" is off. Some tool calls are noisy
// background infra with no standalone meaning to someone reading the
// conversation (a background delegate kicking off) — those stay hidden by
// default when another surface already tells the story (notifications spec
// §12.2: set_goal is row L2, delegate row L7, show_to_user row L5); every
// other tool call is row L6 and shows at Normal (D75 a).
//
// Ground truth for `delegate` was verified directly against the tool
// registry on origin/hotfix/v0.1.1: pkg/tools/delegate.go —
// DelegateTool.execute() defaults `action` to "run" when absent
// (`action == "" { action = "run" }`), and executeRun() defaults `async` to
// `true` when the field is absent (`async := true` before the presence
// check) — i.e. delegate is background-by-default. `action: "status"` is
// dispatched before the async branch even applies, so it wins regardless of
// `async`.

import type { Message as WireMessage } from '@/lib/api/generated/openapi-types'
import type { DetailLevel } from '@/lib/detail-level'

/**
 * Decide whether a tool call should render inline in the chat transcript.
 *
 * This classifier looks at the tool's name, its call-time arguments, and
 * (for SOME tools only) its outcome. Outcome is NOT a blanket override
 * anymore (revised 2026-07-16, user-approved): whether an error/denial
 * forces visibility is now a per-tool-class decision, not a single
 * short-circuit above the switch —
 *   - `ToolSearch` and `Skill`: visible at every detail level, success or
 *     error (notifications spec §12.2 row L6 at Normal, D75 a: every other
 *     tool call shows as a compact line, including calls hidden at Normal
 *     before). The legacy `load_tool` name (ToolSearch before ADR-071 D1)
 *     follows the same rule.
 *   - `delegate`: hidden at Normal for every action but `status`. The
 *     event line carries the delegation story (row L7; a `peek`/`inbox`
 *     call produces no line either — that is the event derivation's job). A
 *     `status` poll is row L6 and shows as a compact name-only line (S-65).
 *     `isError` is never consulted. Verbose and Debug still show every call
 *     (the short-circuit above).
 *   - `bash`: every call is visible at every detail level — foreground,
 *     background dispatch (`run_in_background`), `poll`, `read` and `kill`
 *     (notifications spec §12.2 row L6, D75 a; Chief Architect addendum
 *     4 Dec 11:10Z: background bash has no surface of its own).
 *   - Every other case ignores `isError` entirely (they're either always
 *     visible or hidden by a dedicated surface that does not depend on it).
 *
 * @param tool The tool name as it appears on the wire (e.g. "bash", "delegate", "mcp_github_create_issue").
 * @param _params The tool call's arguments, if any. No case reads them any more (the
 *   last one, `bash`'s action split, went with D75 a); kept so the call signature is unchanged.
 * @param verboseChatEnabled When true, every tool call renders — this function short-circuits to `true`.
 * @param isError When true, the call's outcome was an error/denial/failure. Only honored by the
 *   `show_to_user` case (see above) — every other case decides visibility from the tool name alone.
 *   Defaults to `false` so existing call sites that haven't been updated with an outcome signal
 *   keep their current (name-only) behavior unchanged.
 */
export function shouldRenderToolCall(
  tool: string,
  params: Record<string, unknown> | undefined,
  verboseChatEnabled: boolean,
  isError: boolean = false,
): boolean {
  // Verbose mode shows everything, unconditionally — check first so nothing
  // below needs to reason about it.
  if (verboseChatEnabled) {
    return true
  }

  switch (tool) {
    // --- Hidden by default: noisy infra with no standalone chat meaning ---

    case 'show_to_user':
      // chat-links spec FR-018: a successful call's reader-facing surface is
      // the Library opening (or the "Open in Library" notice), not the call
      // chip. A refusal (other workspace, missing file, rate limit, …) has no
      // other surface, so an error still forces visibility.
      return isError

    case 'set_goal':
      // ADR-088 D5/A-3 (work-first goal flow), re-anchored by ADR-082 D9:
      // `set_goal` is the working agent's write-path for the goal record
      // (register/update). The record-rendering surface for a reader is the
      // typed record card (GoalEchoCard), rendered directly from THIS
      // call's own result by its dedicated tool UI (SetGoalToolUI, live;
      // the parts-loop `set_goal` branch, replay) — never the raw tool
      // call, same rationale as `delegate`'s hide (a dedicated, purpose-
      // built surface already exists, so the call chip adds no
      // reader-facing meaning). This `false` governs only the RAW call
      // chip's own visibility (GenericToolCall/the Fallback, which a
      // registered dedicated tool UI bypasses entirely) — it does not hide
      // the card itself. No error exception HERE: unlike show_to_user,
      // a failed/rejected `set_goal` submission does not bring the RAW call
      // chip back — but it is not invisible either (ADR-082 D9 review S4):
      // the dedicated UI renders a one-line quiet "Goal registration
      // failed" trace (detail on expand) for a failed call when verbose
      // chat is off, and falls through to GenericToolCall — this `true`
      // branch above — when it is on. See SetGoalToolUI.tsx's
      // classifySetGoalCall, the single decision table both the renderer
      // and ChatScreen's wouldToolCallBeVisible consult.
      return false

    case 'delegate': {
      // Delegation chat surface (spec D2): at Normal the grey event line is
      // the delegation summary (notifications spec §12.2 row L7), so every
      // delegate call — `run` included — stays off the badge row. The one
      // exception is a status poll: it is row L6 and shows as a compact
      // name-only line (S-65). Verbose already returned true above (AC-9).
      // `isError` is not consulted: a refusal is a line, not a badge.
      return isDelegateStatusPoll(tool, params)
    }

    // --- Always visible: deliberate, standalone-meaningful actions ---
    // Named explicitly (rather than left to fall through) so this switch
    // stays a readable, exhaustive table — a future reader can see at a
    // glance these were a deliberate inclusion, not an oversight.

    case 'bash':
      // Every action — foreground run, background dispatch, poll, read,
      // kill — is row L6: background bash has no surface of its own, so
      // each call shows as one line at Normal (notifications spec §12.2,
      // D75 a; Chief Architect addendum 4 Dec 11:10Z).
      return true

    case 'ToolSearch':
    case 'load_tool':
    case 'Skill':
      // Notifications spec §12.2 row L6, D75 a: at Normal every other tool
      // call shows as a compact line — including these, which were hidden on
      // success before (a failure was already visible). `load_tool` is the
      // pre-ADR-071-D1 name of ToolSearch (mirroring humanizeToolName.ts's
      // EXPLICIT_LABELS entry, FR-015), kept so a transcript recorded before
      // the rename renders exactly like a new one.
      return true

    case 'remember':
    case 'get_usage':
    case 'run_doctor':
      return true

    // Deliberately left visible — these surface memory/metadata context to
    // the user; hiding them is a candidate for a future, separately-decided
    // pass, not decided here.
    case 'recall_memory':
    case 'read_agent_metadata':
      return true

    default:
      // Covers every mcp_* real external MCP tool call and any
      // unrecognized/future tool name. Deliberate: the hide-list above is a
      // closed set of exact literal names, never a wildcard/prefix match —
      // an unknown tool is always shown rather than silently swallowed.
      return true
  }
}

// Notifications spec §12.2: tool calls that another row covers, so they are
// NOT row L6 ("every other tool call"). L5 — tool calls with visible output
// (files, web pages, images), which keep their cards at every level;
// show_to_user, whose success surface is the Library (Chief Architect
// addendum 4 Dec 11:10Z). L2 — set_goal and the task tools (goal and task
// results). L7 — delegate (the delegation event line). Canonical names and
// the legacy aliases old transcripts still carry.
const NOT_ROW_L6_TOOLS: ReadonlySet<string> = new Set([
  // L5: files
  'read_file', 'file.read', 'write_file', 'file.write', 'edit_file', 'append_file',
  'list_directory', 'list_dir', 'file.list',
  // L5: web pages and previews
  'search_web', 'web_search', 'fetch_url', 'web_fetch',
  'serve_web', 'web_serve', 'serve_workspace', 'run_in_workspace',
  'create_email_draft', 'create-email-draft', 'show_to_user',
  // L2: goal and task results
  'set_goal', 'create_task', 'update_task', 'run_task', 'delete_task',
  // L7: delegation
  'delegate',
])

/**
 * Notifications spec §12.2 row L6 ("every other tool call") at Normal: one
 * compact line that names the tool, no result and no raw details (D75 a;
 * Chief Architect addendum 4 Dec 11:10Z). True only at the Normal level and
 * only for an L6 tool — browser tools (L5, images) and the tools listed in
 * NOT_ROW_L6_TOOLS keep their cards; Verbose and Debug keep every card. A
 * delegate status poll is L6 although `delegate` is otherwise L7 (S-65).
 */
export function rendersCompactToolLine(
  tool: string,
  level: DetailLevel,
  params?: Record<string, unknown>,
): boolean {
  if (level !== 'normal') return false
  if (/^browser[._]/.test(tool)) return false
  // S-65: a delegate status poll is row L6, not part of the L7 summary.
  if (isDelegateStatusPoll(tool, params)) return true
  return !NOT_ROW_L6_TOOLS.has(tool)
}

/** A `delegate` call whose action is `status` (a poll of a running helper). */
function isDelegateStatusPoll(tool: string, params: Record<string, unknown> | undefined): boolean {
  return tool === 'delegate' && params?.action === 'status'
}

/**
 * Decide whether a `Message.type === 'judge_verdict'` transcript entry
 * renders as a standalone card in the chat THREAD (ADR-049 SD-C10). Judge
 * calls are out-of-turn internal LLM actions with no standalone meaning to a
 * reader — so they follow a hide-by-default, verbose-only rule rather than
 * a bespoke policy.
 * Delegate badges are verbose-only too (delegation chat surface D2); the
 * grey event line is the normal-thread delegation surface, and a judge
 * verdict is not that line. The verdict is still fully persisted (transcript
 * entry) and fully transparent via the ActivityPanel (panel visibility is
 * NOT gated by this function at all — see `useRunningActivity`/
 * `ActivityPanel`, which always render a judge row regardless of verbose
 * chat).
 */
export function shouldRenderJudgeVerdictInThread(verboseChatEnabled: boolean): boolean {
  return verboseChatEnabled
}

/**
 * Q33: retain classified diagnostics in state; hide them only at rendering.
 * `noticeShows` is the caller's `showsDetailRow(level, 'L9.notice', { inProgress })`
 * verdict for this message (§11.2: Normal while its turn runs, Verbose after).
 */
export function shouldRenderContextWindowNoticeInThread(
  messageType: WireMessage['type'],
  noticeShows: boolean,
): boolean {
  return messageType !== 'context_window_notice' || noticeShows
}
