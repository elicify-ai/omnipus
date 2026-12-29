// useRunningActivity — Activity Bar data hook.
//
// Aggregates all currently-running (and recently-finished) background work
// for the ACTIVE session into a single view: subagent delegation spans
// (native agents AND external-CLI 3rd-party agents — both ride the exact
// same `subagent_start`/`subagent_end` WS event lifecycle, see chat.ts) and
// background `bash` sessions (`run_in_background: true` dispatch, plus any
// later `poll`/`read`/`kill` calls against the same session_id — see
// groupBashSessions below for why liveness is read from each call's RESULT
// payload rather than the tool_call's own completion status).
//
// Spans and background bash read the chat store's foreground
// `messages`/`toolCalls` fields, already derived for the active session (see
// bucketToForeground in chat.ts) — no cross-session aggregation there. Task and
// scheduler runs (FR-033) are the exception: they come from the active AGENT's
// `GET /agents/{id}/activity-runs`, polled, and show even when this chat spawned
// nothing. A failed poll is surfaced (toast plus stale rows), never silent.
//
// Elapsed time: SubagentSpan carries no start timestamp on the wire, so agent
// spans are timed from first observation — the first time an item is seen in
// the running set, its key is stamped with Date.now() in firstSeenAtMap and
// durationMs is recomputed from that stamp on every 1Hz tick (the same
// interval-based pattern RateLimitIndicator.tsx uses). The stamp is deleted
// once the item leaves the running set so a later re-run of the same key
// starts fresh.
//
// Background bash commands are different since F-c (DECISION-fc.md): their
// result payload is the contract-governed `BashSessionResult` (asyncapi),
// which carries `startedAt` (Unix seconds, ProcessSession.StartTime). When a
// session's result carries it, the timer is anchored to the REAL start —
// overwritten onto the stamp map even if a poll-only view had already stamped
// first-seen — so the elapsed display is correct on the first render and
// survives a reload (the saved { text } envelope carries the field verbatim).
// A result without `startedAt` (saved before the field existed) keeps the
// first-seen behaviour, including its reload restart.
//
// The stamp map is a MODULE-LEVEL singleton, not a per-mount useRef: this
// hook lives inside ActivityBar, which is mounted inside ChatScreen — a
// different route than Settings. Navigating Chat -> Settings -> Chat
// unmounts and remounts ChatScreen/ActivityBar, which would wipe a
// component-local ref and reset a still-running task's displayed elapsed
// time toward 0 even though the real task keeps running server-side.
// Hoisting the map to module scope lets it survive that in-app
// remount (it does NOT persist across a full page reload — it isn't
// written to localStorage/anywhere durable, since it only needs to survive
// client-side navigation, not a hard refresh).

import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useChatStore } from '@/store/chat'
import type { SubagentSpan, SubagentSpanTerminal } from '@/store/chat'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { fetchAgentActivityRuns, fetchAgents } from '@/lib/api'
import { savedResultText } from '@/lib/savedToolResult'
import { logError } from '@/lib/telemetry'
import type { Agent, ToolCall } from '@/lib/api'
import type { AgentActivityRun } from '@/lib/api/generated/openapi-types'
// F-c (DECISION-fc.md D3): the bash tool's background-session result payload is
// contract-governed (contracts/asyncapi.yaml `BashSessionResult`) — the runtime
// Zod schema for validation and the generated type as the reader's return.
import { BashSessionResult as BashSessionResultSchema } from '@/lib/api/generated/ws-schemas'
import type { BashSessionResult } from '@/lib/api/generated/asyncapi-types'

export type ActivityStatus = 'running' | 'success' | 'error' | 'cancelled' | 'interrupted' | 'timeout' | 'parked'

export interface AgentActivityItem {
  kind: 'agent'
  key: string // spanId
  agentId?: string
  agentName: string
  agentType: 'native' | '3p' | 'unknown'
  /** The resolved agent, when known — its avatar is drawn with AgentMark. */
  agent?: Agent
  taskLabel: string
  status: ActivityStatus
  durationMs?: number
  /**
   * The span's final result text (terminal spans only) — Fix 2 (2026-07-16):
   * SubagentBlock's thread card (now hidden from the thread by default) was
   * the only surface showing this; carried onto the item here so
   * ActivityPanel's expanded row can render it, matching SubagentBlock's own
   * "Final result" section (see SubagentBlock.tsx).
   */
  finalResult?: string
  /**
   * Populated when status === 'interrupted' (terminal spans only) — see
   * SubagentSpanTerminal.reason. Carried the same way as finalResult (Fix 2)
   * so ActivityPanel can append the human-readable reason to the row's
   * status text, mirroring SubagentBlock's own inline reason label. Render
   * via formatInterruptReason (@/lib/subagentStatus), not this raw value.
   */
  interruptReason?: SubagentSpanTerminal['reason']
  /**
   * ADR-091 D7/FR-E-004: the last `subagent_message.text` reduced onto this
   * span, or 'steered' for a bare steer/respond — see
   * `SubagentSpanBase.statusLine`'s doc comment. Undefined until the
   * child's first `subagent_message` arrives.
   */
  statusLine?: string
  /**
   * ADR-091 D7/FR-E-004: the last `subagent_state.state` reduced onto this
   * span — see `SubagentSpanBase.lifecycleState`'s doc comment. The side
   * panel row reads the precise lifecycle here. A queued launch emits
   * `subagent_start` before the child actually starts — I-4; that open
   * bracket must not count as running activity.
   */
  lifecycleState?: SubagentSpan['lifecycleState']
  /**
   * ADR-091 D7: the child's own routable session id
   * (`SubagentStartFrame.child_session_id`) — the side panel's open control
   * target. Absent on a transcript written before this delivery (history
   * only), in which case the row renders without the open control.
   */
  childSessionId?: string
  /**
   * ADR-091 D7 table's "last update N s ago" — the ISO timestamp of the
   * last `subagent_message`/`subagent_state` frame reduced onto this span
   * (also seeded at `subagent_start`/`subagent_end`). See
   * `SubagentSpanBase.lastUpdateAt`'s doc comment.
   */
  lastUpdateAt?: string
}

export interface BashActivityItem {
  kind: 'bash'
  key: string // session_id — one item per background session, not per tool_call (a session spans a dispatch call plus any number of later poll/read/kill calls; see groupBashSessions)
  command: string
  /** B4 (fix round 1): 'unknown' marks a session whose only observed result
   * failed the schema — the row stays visible instead of vanishing, and is
   * deliberately not classified as failed (see isFailedStatus in ActivityBar). */
  status: 'running' | 'success' | 'error' | 'cancelled' | 'unknown'
  durationMs?: number
}

/**
 * ADR-049 D2/D4/US-13/SD-C11 — a live judge-verdict push, always terminal
 * (the wire has no "judge started" frame — only the completed verdict is
 * ever pushed, so this item never appears in `running`, only
 * `recentlyFinished`; it must stay expandable even though it has no
 * `steps`, mirroring the "zero steps but a final result" span case).
 *
 * `status` reuses the shared `ActivityStatus` vocabulary so `isFailedStatus`
 * (ActivityBar.tsx) and `getSpanStatusDot` (toolStatusConfig.tsx) keep
 * working unmodified: `met: true` → 'success', `met: false` → 'error' (an
 * unmet verdict is treated as the "failure" the retained-failure
 * reachability rule (US-13 AS-7) means by "a judge call fails" — the wire
 * has no separate judge-infrastructure-failure signal at all, since a judge
 * that is merely unavailable produces no verdict/frame whatsoever, ADR D7).
 *
 * `criterionVerdicts[].text` is the raw `criterion_id` (a UUID) — the live
 * frame carries no criterion TITLE lookup (that lives on the originating
 * Task's `AcceptanceCriterion[]`, which this global, task-agnostic feed has
 * no access to), so this renders the real identifier available rather than
 * fabricating a label.
 *
 * `spend` is NOT populated: `JudgeVerdictFrame`/`JudgeVerdict` (contracts
 * C11/C20, Wave 0) carry no tokens/cost field today, only `Message.tokens`/
 * `Message.cost` do (and only on the PERSISTED transcript twin, not the live
 * push) — see this wave's report for the flagged contract gap against
 * AS-5/SC-048's "spend visible" requirement.
 */
export interface JudgeActivityItem {
  kind: 'judge'
  key: string // verdict id
  scope: 'task' | 'plan' | 'goal'
  taskId?: string
  planId?: string
  round: number
  met: boolean
  criterionVerdicts: { text: string; met: boolean; reason: string }[]
  model: string
  judgeAgentId: string
  judgedAt: string
  status: ActivityStatus
  /**
   * Always absent — a judge call has no wire-level "started" moment to
   * measure elapsed time from (see this interface's doc comment). Declared
   * (rather than omitted) so every `ActivityItem` union member shares the
   * same optional key, letting existing call sites that generically read
   * `someItem.durationMs` off the union (e.g. `ActivityPanel.tsx`,
   * `useRunningActivity.test.ts`) keep compiling without a per-call-site
   * `item.kind` narrowing check.
   */
  durationMs?: undefined
}

/**
 * FR-033: one open task or scheduler run for the active agent
 * (GET /agents/{id}/activity-runs), shown even when the current chat spawned
 * nothing. A `main` run is one MAIN row, never a task row plus a child row.
 */
export interface TaskRunActivityItem {
  kind: 'task'
  key: string // run_id
  taskLabel: string
  status: ActivityStatus
  /** The run's session lifecycle: queued and waiting rows are not executing. */
  runState: AgentActivityRun['state']
  runKind: AgentActivityRun['kind']
  mode: AgentActivityRun['mode']
  taskId?: string
  agentId?: string
  agentName: string
  /** The assignee, when known — its avatar is drawn with AgentMark. */
  agent?: Agent
  /** The run's own session - the target of the Open control. */
  sessionId?: string
  /** Provider-run tokens still available. null / undefined = UNKNOWN, never zero (BDD-10.3). */
  availableTokens?: number | null
  durationMs?: number
  /** True when the last run poll failed: this row is the last known state and may be out of date. */
  stale?: boolean
}

/**
 * FR-013 / U4: a child's report the server refused at an inbox cap and did not
 * save, from the span's `subagent_message` of kind `not_delivered`. Always
 * terminal; a refusal is not an agent failure, so it never raises the failed pill.
 */
export interface NotDeliveredActivityItem {
  kind: 'not_delivered'
  key: string
  taskLabel: string
  status: ActivityStatus
  agentId?: string
  agentName: string
  agent?: Agent
  /** The server-authored line; never the refused body. */
  text?: string
  at: string
  durationMs?: undefined
}

export type ActivityItem =
  | AgentActivityItem
  | BashActivityItem
  | JudgeActivityItem
  | TaskRunActivityItem
  | NotDeliveredActivityItem

export interface RunningActivity {
  runningCount: number
  /**
   * ADR-091 D7/FR-E-005 (founder decision, round 8; cross-family review
   * finding 20): the open session's direct AGENT children whose
   * `lifecycleState` (the ADR-053 eight-state domain reduced from
   * `subagent_state`) is exactly `'running'` — excludes background shell
   * jobs (`runningCount` still includes those), a QUEUED child (`span.status`
   * is already `'running'` from the moment `subagent_start` fires, before
   * the child has actually started — D7 table), and a child whose
   * lifecycleState already reached a terminal value (`completed`, `failed`,
   * …) via an earlier `subagent_state` even though its `subagent_end` (which
   * flips `span.status`) hasn't arrived yet. Also excludes a span with no
   * lifecycleState at all yet (subagent_start received, no subagent_state
   * received) — "how many sub-agents are running" answers `'running'`
   * exactly, not "started and not yet known to have stopped". This is what
   * the Activity Bar's pill AND avatar stack read (`runningChildItems`
   * below): "The SPA must not count shell jobs in the pill, because the
   * pill answers 'how many sub-agents are running'" (WP-E spec, explicit
   * prohibitions). A grandchild counts in its own parent's set only when
   * that parent's own session is the one open — this hook is already
   * scoped to the active session (file header), so that scoping falls out
   * for free.
   */
  runningChildren: number
  /**
   * The actual `AgentActivityItem`s backing `runningChildren` above — same
   * `lifecycleState === 'running'` filter, exposed as a list (not just a
   * count) so the Activity Bar's avatar stack shows the SAME agents the
   * pill's number describes, rather than the broader open-work list (which
   * also retains queued/waiting spans and shell jobs).
   */
  runningChildItems: AgentActivityItem[]
  /** Open work, including queued/waiting rows retained in separate panel sections. Only status 'running' contributes to runningCount. */
  running: ActivityItem[]
  recentlyFinished: ActivityItem[]
}

/** True when `item` is a direct agent child whose lifecycleState is exactly 'running' — see `RunningActivity.runningChildren`'s doc comment. */
function isRunningAgentChild(item: ActivityItem): item is AgentActivityItem {
  return item.kind === 'agent' && item.lifecycleState === 'running'
}

/** Cap on how many finished items are retained for display (most-recent-first). */
const RECENTLY_FINISHED_CAP = 8

/**
 * key -> first-seen-running timestamp (ms). Module-level singleton (see file
 * header) so elapsed time survives ActivityBar unmount/remount across
 * in-app route navigation (Chat -> Settings -> Chat), not just within a
 * single mount's lifetime. Never persisted beyond the page's JS runtime.
 */
const firstSeenAtMap = new Map<string, number>()

/**
 * key -> first-observed-FINISHED timestamp (ms). Module-level singleton, same
 * rationale as `firstSeenAtMap` (survives unmount/remount, stamped once and
 * then stable across re-renders) but tracking the OPPOSITE transition:
 * agent spans and background bash sessions carry no wire-level completion
 * timestamp (see file header), so the first render that observes an item as
 * no-longer-running is used as its recency signal for the merge below.
 * Cleared when the same key is later observed running again, so a later
 * finish gets a fresh stamp instead of reusing a stale one.
 *
 * 14-reviewer sign-off Finding #2: judge verdicts (a GLOBAL, app-lifetime
 * feed capped at 8 in their own store — see judgeActivity.ts) used to be
 * unconditionally tail-appended to `recentlyFinished` after every agent/bash
 * item, so a STALE judge verdict always survived the trailing
 * `.slice(-RECENTLY_FINISHED_CAP)` cut regardless of genuine recency —
 * silently evicting more-recently-finished agent/bash items instead of the
 * judge item, breaking the "most-recent-first" invariant. The fix merges all
 * three sources by a real, comparable recency signal before capping: this
 * map's observed-finish time for agent/bash items, and the verdict's own
 * real `judged_at` server timestamp for judge items (both are Unix-ms scale,
 * so they compare directly) — see `mergeAndCapFinished` below.
 */
const finishedObservedAtMap = new Map<string, number>()

/** Records `key` as finished if not already recorded; returns the stamp
 * (first-observation time, stable across re-renders). See `finishedObservedAtMap`.
 * B7 (fix round 1): `at` anchors the stamp at a KNOWN finish time — the saved
 * message timestamp of a finish loaded from history — instead of the first
 * observation, so a result saved more than five minutes ago never re-shows the
 * pill after a load. Live finishes pass nothing and keep today's behaviour
 * (stamp = now). First stamp wins: a live observation made before the saved
 * page loaded is not moved backwards by a later load. */
function observeFinishedAt(key: string, at?: number): number {
  const existing = finishedObservedAtMap.get(key)
  if (existing !== undefined) return existing
  const now = at ?? Date.now()
  finishedObservedAtMap.set(key, now)
  return now
}

/**
 * key -> the FROZEN durationMs of a finished background bash session (ms).
 * Module-level singleton, same rationale as the maps above. The first render
 * that observes the session finished computes the frozen value from its
 * stamp (real start since F-c, else elapsed-since-first-seen) and stores it
 * here, because `trackDurationMs` deletes the stamp when an item leaves the
 * running set — without this map every later render would recompute
 * `undefined` and the finished row's duration would blank after one 1Hz
 * tick. Cleared when the same session id is seen running again, so a re-run
 * freezes fresh. Never persisted beyond the page's JS runtime.
 */
const finishedDurationMsMap = new Map<string, number>()

/** Clears `key`'s finished-observation stamp — called whenever `key` is seen
 * running again, so a subsequent finish is stamped fresh rather than reusing
 * a stale time from a previous finish. */
function clearFinishedAt(key: string): void {
  finishedObservedAtMap.delete(key)
}

/**
 * F-a (founder follow-up, 2026-12-05): how long a finished background command
 * keeps the Commands pill visible once nothing is running any more.
 *
 * A successfully-finished command used to leave the Activity bar completely
 * unmounted — `showCommands` counted still-running commands and retained
 * failures but not a fresh success — so the just-finished command's done row
 * in the panel was unreachable the moment the poll returned (VA-11c on
 * e305184d1). Now the pill stays as "N finished" for this window after the
 * client OBSERVED the finish — the same recency signal `finishedObservedAtMap`
 * already provides for merge ordering — and the bar unmounts again once it
 * passes, preserving Fix 1's "glance, not a permanent history browser" idle
 * intent for the quiet case. Deliberate stops ('cancelled') window the same
 * way; failures keep Fix 1's permanent-at-idle retention and are never
 * windowed.
 *
 * After a reload the transcript-derived finished rows are re-stamped at first
 * observation (see `finishedObservedAtMap`'s doc comment), so the window
 * restarts on reload — the done row stays readable after a reload the same
 * way it was live.
 */
export const FINISHED_COMMAND_RETENTION_MS = 5 * 60_000

/**
 * True when `key`'s finish was observed within FINISHED_COMMAND_RETENTION_MS
 * of `now` (see the constant's doc comment). Callers pass keys from
 * `recentlyFinished` only — those are stamped in the same render pass that
 * produced the list, so a missing stamp (never expected) reads as expired
 * rather than holding the pill forever.
 */
export function finishedObservedWithinRetention(key: string, now: number): boolean {
  const at = finishedObservedAtMap.get(key)
  return at !== undefined && now - at < FINISHED_COMMAND_RETENTION_MS
}

/** A finished `ActivityItem` plus its recency signal, pending merge. */
interface FinishedCandidate {
  item: ActivityItem
  /** Unix-ms recency signal — `observeFinishedAt`'s stamp for agent/bash
   * items, `Date.parse(verdict.judged_at)` for judge items. */
  time: number
  /** Deterministic tie-breaker for candidates whose `time` is identical
   * (routine: several items finishing within the same synchronous render
   * pass all observe the same `Date.now()` millisecond) — assigned in the
   * stable push order the caller iterates its three sources in, so ties
   * resolve identically on every render. */
  seq: number
}

/**
 * Merges finished items from all three ActivityItem sources (agent spans,
 * bash sessions, judge verdicts) by real recency (`time`, falling back to
 * `seq` on an exact tie) and caps at `RECENTLY_FINISHED_CAP` — replacing the
 * old "push in source order, then slice(-CAP)" approach that always kept
 * whichever source was iterated LAST (judge verdicts) regardless of actual
 * recency (Finding #2). Exported (pure) so the ordering/eviction contract is
 * unit-testable in isolation from the hook's data-fetching machinery.
 */
export function mergeAndCapFinished(candidates: FinishedCandidate[]): ActivityItem[] {
  return [...candidates]
    .sort((a, b) => b.time - a.time || b.seq - a.seq)
    .slice(0, RECENTLY_FINISHED_CAP)
    .map((c) => c.item)
}

interface ResolvedAgent {
  agentName: string
  agentType: 'native' | '3p' | 'unknown'
  agent?: Agent
}

/** Resolve a span's agentId against the reused agents list. Never throws — unknown/missing agentId falls back to 'unknown'. */
function resolveAgent(agentId: string | undefined, agents: Agent[]): ResolvedAgent {
  if (!agentId) return { agentName: 'Unknown agent', agentType: 'unknown' }
  const agent = agents.find((a) => a.id === agentId)
  if (!agent) return { agentName: agentId, agentType: 'unknown' }
  return {
    agentName: agent.name,
    agentType: agent.type === 'subagent_3p' ? '3p' : 'native',
    agent,
  }
}

/**
 * Resolve the agentId to display for a span. The span's own stamped
 * `agentId` — set by the start/end reducer from
 * `SubagentStartFrame.AgentId`/`SubagentEndFrame.AgentId` (the real target
 * agent for EVERY delegation kind, `pkg/agent/steer_frames.go`) — is the
 * single source of truth (DEL-F26). The former originating-`delegate`-call
 * `params.agent_id` workaround is removed: it existed only for a
 * pre-ADR-091 emitter gap that always stamped the parent's id on the wire,
 * which today's emitter no longer does, so `span.agentId` is correct for
 * targeted and untargeted delegation alike.
 */
function resolveSpanAgentId(span: SubagentSpan): string | undefined {
  return span.agentId
}

/**
 * Elapsed time for a running item, stamping its first-seen time on first
 * observation; the final duration for a finished item. Shared by the
 * agent-span and bash-call loops below (see file header for why elapsed
 * time is tracked here rather than carried on the wire).
 *
 * F-c: `knownStartMs` is the bash session's wire-anchored real start
 * (`startedAt * 1000`). When running and the anchor is a finite number, it
 * OVERWRITES the stamp — fixing a stamp a poll-only view took earlier once
 * the dispatch's saved page loads — and the elapsed time reads from it
 * (clamped at 0 for clock skew). Without an anchor, behaviour is exactly as
 * before: first-seen stamp, first render reads 0. Agent spans pass nothing.
 */
function trackDurationMs(
  key: string,
  isRunning: boolean,
  finishedDurationMs: number | undefined,
  firstSeenAtMap: Map<string, number>,
  knownStartMs?: number,
): number | undefined {
  if (!isRunning) {
    firstSeenAtMap.delete(key)
    return finishedDurationMs
  }
  if (knownStartMs !== undefined && Number.isFinite(knownStartMs)) {
    firstSeenAtMap.set(key, knownStartMs)
    return Math.max(0, Date.now() - knownStartMs)
  }
  if (firstSeenAtMap.get(key) === undefined) {
    firstSeenAtMap.set(key, Date.now())
  }
  return Math.max(0, Date.now() - firstSeenAtMap.get(key)!)
}

/**
 * A background `bash` session's status payload, validated out of a `bash`
 * tool_call's `result` field against the contract schema (F-c,
 * DECISION-fc.md D3: contracts/asyncapi.yaml `BashSessionResult`, generated
 * Zod in `@/lib/api/generated/ws-schemas`; the hand-written reader this
 * replaces was an HC#8 gap).
 *
 * The call's own `tc.status` ("did this tool_call finish executing") is NOT
 * the same thing as the background session's own liveness — for a
 * `run_in_background: true` dispatch, the call itself returns almost
 * immediately with `tc.status === 'success'` (dispatching to the background
 * is a fast, synchronous operation from the call's point of view); it is
 * never `'running'` for more than a brief instant. The real "is the session
 * still running" signal lives inside the call's RESULT payload instead,
 * emitted identically by the dispatch, poll, read and kill writers in
 * `pkg/tools/shell_bg.go` (as the generated `BashSessionResult`).
 *
 * IMPORTANT — verified against the Go source, do not "correct" this back
 * without re-checking: the session-id field in this JSON payload is
 * `sessionId` (camelCase), NOT `session_id`. The snake_case `session_id`
 * name is only ever the tool's INPUT arg key for poll/read/kill
 * (`args["session_id"]` in `ExecTool.getSessionArg`) — it never appears in a
 * result payload.
 */
/**
 * Validates a bash tool_call's `result` as a `BashSessionResult`. `result`
 * is typed `unknown` on the wire (`ToolCall.result` in `@/lib/api`) but
 * arrives as the JSON-encoded `ForLLM` string in practice
 * (`pkg/agent/loop.go`'s `ToolExecEndPayload.Result: contentForLLM`);
 * tolerate an already-parsed object too, mirroring the same
 * string-or-object tolerance `BrowserNavigate.tsx`/`BrowserTool.tsx` use for
 * their own tool results.
 *
 * A reloaded result is the saved `{ text }` envelope
 * (pkg/agent/tool_result_transcript.go::projectRecordedResult); its text is
 * what the live frame carried, so it is read the same way (#2059) — which is
 * also why a schema field survives a reload.
 *
 * Never throws. Three outcomes:
 *  - `null` — not valid JSON, not an object, or no result at all: skip this
 *    call for session-tracking purposes (unchanged behaviour; there is
 *    nothing to show or diagnose).
 *  - `schema-rejected` — parsed fine but failed the `BashSessionResult`
 *    schema (the Zod is `.strict()`, so an unknown extra key rejects too).
 *    B4 (fix round 1): no longer indistinguishable from an absent result —
 *    the caller keeps the session's last-known row (or opens an
 *    unknown-status row when this is the only result) and emits one scrubbed
 *    diagnostic per call id. The payload's `sessionId` is still surfaced
 *    (read from the raw object, without trusting the rest of it) so the
 *    last-known row can be found; nothing else from the payload is used.
 *  - `valid` — the validated `BashSessionResult`.
 */
type ParsedBashResult =
  | { kind: 'valid'; result: BashSessionResult }
  | { kind: 'schema-rejected'; sessionId?: string; issues: string }
  | null

function parseBashSessionResult(saved: unknown): ParsedBashResult {
  const result = savedResultText(saved)
  let parsed: unknown
  if (typeof result === 'string') {
    try {
      parsed = JSON.parse(result)
    } catch {
      return null
    }
  } else if (result && typeof result === 'object') {
    parsed = result
  } else {
    return null
  }
  const validated = BashSessionResultSchema.safeParse(parsed)
  if (validated.success) return { kind: 'valid', result: validated.data }
  // B4: the session id is the one field safe to carry out of a rejected
  // payload — a plain string check, no schema trust — so the caller can find
  // the session's last-known row. Issues are codes+paths only (never the
  // payload, never command output).
  const rawSessionId = (parsed as { sessionId?: unknown } | null)?.sessionId
  return {
    kind: 'schema-rejected',
    ...(typeof rawSessionId === 'string' && rawSessionId ? { sessionId: rawSessionId } : {}),
    issues: validated.error.issues.map((issue) => `${issue.path.join('.') || '(root)'}:${issue.code}`).join(','),
  }
}

/**
 * A bash tool_call is relevant to background-session tracking when it's
 * either the initial dispatch (`run_in_background: true` — action is
 * implicitly `"run"`) or one of the three actions that only ever operate on
 * an already-dispatched background session (`poll`/`read`/`kill`). See
 * `pkg/tools/shell.go`'s `execute()` switch and the tool's `action` enum
 * (`"run" | "poll" | "read" | "kill"`).
 */
function isSessionRelevantBashCall(tc: ToolCall): boolean {
  if (tc.tool !== 'bash') return false
  if (tc.params.run_in_background === true) return true
  const action = tc.params.action
  return action === 'poll' || action === 'read' || action === 'kill'
}

/**
 * Maps a background session's backend status
 * (`pkg/tools/session.go`'s `ProcessSession.Status`: `"running"` | `"done"`
 * | `"timeout"` | `"killed"`, set from `pkg/tools/shell.go`'s background
 * goroutine / `executeKill`) onto `BashActivityItem`'s 4-value status union.
 *
 * `"done"` and `"timeout"`/`"killed"` are NOT equivalent conceptually (a
 * normal exit vs. a hang vs. an explicit kill), but `BashActivityItem` only
 * supports `'running' | 'success' | 'error' | 'cancelled'` today, so the
 * closest-fit mapping is:
 *   - `"running"` -> `'running'`
 *   - `"done"`    -> `'success'`   (normal completion — matches the
 *                     pre-fix bash-item behavior, which never inspected
 *                     exitCode either)
 *   - `"timeout"` -> `'error'`     (closest fit: it failed to finish)
 *   - `"killed"`  -> `'cancelled'` (closest fit: something stopped it)
 *   - anything else (e.g. `session.go`'s defensive `"exited"`, which
 *     `IsDone()` treats as terminal but which no live code path actually
 *     sets — session_test.go:80 is the only place that string appears) ->
 *     `'error'`, a conservative default so an unrecognized terminal status
 *     doesn't silently vanish instead of surfacing in recentlyFinished.
 */
function mapBashSessionStatus(status: string): BashActivityItem['status'] {
  switch (status) {
    case 'running':
      return 'running'
    case 'done':
      return 'success'
    case 'timeout':
      return 'error'
    case 'killed':
    case 'canceled': // pkg/tools/session.go::StatusCanceled: stopped on purpose, like killed
      return 'cancelled'
    case 'unknown': // B4: set only by the schema-rejected branch below, never by the wire
      return 'unknown'
    default:
      return 'error'
  }
}

interface BashSessionState {
  latestStatus: string
  /** Only the dispatch call carries the actual command text — poll/read/kill calls only carry session_id+action. */
  command?: string
  /**
   * F-c: the session's real start, from the payload's `startedAt` (Unix
   * seconds → ms), used as the elapsed-time anchor. Optional: results saved
   * before the field existed carry none and keep the first-seen fallback.
   * Carried forward like `command` — whichever call carries it (dispatch,
   * poll, read or kill) anchors the session; a poll-only first view is
   * re-anchored once the dispatch's saved page loads.
   */
  startedAtMs?: number
  /**
   * R4 (fix round 2, replacing B7's message-timestamp anchor): the anchor for
   * the F-a five-minute finished window of a TERMINAL result observed from
   * saved history, read off the call's own per-record provenance (see
   * ToolCall.savedAt/savedFromHistory in sessions.ts) — three states:
   *  - a number: the write time of the record holding the finishing result;
   *    a result saved more than five minutes ago never re-shows the pill.
   *  - `null`: saved, but the record carries no readable time — anchored as
   *    ALREADY EXPIRED. Never the wall clock, never a neighbouring record's
   *    time (a folded narration row's recent timestamp would otherwise
   *    wrongly hold the pill open).
   *  - `undefined`: a live finish, which keeps the first-observation anchor.
   */
  finishedSavedAtMs?: number | null
}

/**
 * B4 (fix round 1): call ids whose schema-rejected bash result already got
 * their scrubbed diagnostic. Module-level singleton (same lifetime pattern as
 * the maps above) so the once-per-call-id rule holds across re-renders of the
 * 1 Hz tick and across hook unmount/remount — a rejected result stays in the
 * baked transcript and would otherwise re-log on every pass. A DIFFERENT call
 * id carrying the same bad payload is a distinct diagnostic (the contract's
 * "once per call id", not once per session or payload). Grows only by distinct
 * rejected call ids, which contract drift makes rare.
 */
const schemaRejectedLoggedCallIds = new Set<string>()

/**
 * Emits the B4 diagnostic for one schema-rejected bash result: identifies the
 * rejected call (and session, when the payload carried a usable id) and the
 * validation issue codes — never the payload itself, never command output.
 */
function noteRejectedBashResult(callId: string, sessionId: string | undefined, issues: string): void {
  if (schemaRejectedLoggedCallIds.has(callId)) return
  schemaRejectedLoggedCallIds.add(callId)
  logError({
    event: 'bashResultSchemaRejected',
    callId,
    ...(sessionId ? { sessionId } : {}),
    issues,
  })
}

/**
 * Groups session-relevant bash tool_calls by their background session id —
 * read from each call's own RESULT payload (`ParsedBashSessionResult.sessionId`),
 * not `params.session_id` (that's only present as an input arg on
 * poll/read/kill calls; the result payload is the uniform source of truth
 * present on dispatch/poll/read/kill alike).
 *
 * `orderedCalls` must already be in chronological arrival order (the same
 * assumption `recentlyFinished` ordering already relies on elsewhere in this
 * file), so a single forward scan naturally lands on the LATEST-observed
 * status per session by the time the loop ends. See the caller in
 * `useRunningActivity` for why this can't just be the live flat `toolCalls`
 * map alone: once a turn finishes, `chat.ts` "bakes" that turn's live tool
 * calls into the finalized message's own `message.tool_calls` array and
 * clears the flat map (`chat.ts`'s `draft.toolCalls = {}` on the `done`
 * frame) — so a still-running background session dispatched in an
 * already-finished turn would otherwise vanish from tracking the instant
 * that turn completes, even though the real process keeps running
 * server-side. The caller concatenates every finalized message's baked
 * `tool_calls` (in message order) with the live flat map's current entries
 * (always the newest, in-flight turn) before calling this function.
 */
function groupBashSessions(orderedCalls: ToolCall[], savedFinishAtMs?: ReadonlyMap<string, number | null>): Map<string, BashSessionState> {
  const sessions = new Map<string, BashSessionState>()
  for (const tc of orderedCalls) {
    if (!isSessionRelevantBashCall(tc)) continue
    const parsedResult = parseBashSessionResult(tc.result)
    // B4 (fix round 1): a parsed-but-schema-rejected result is never silently
    // dropped. The session's last-known state is kept untouched (the rejected
    // payload must not move the row — an invalid "done" must not settle a
    // running row), a session with no prior state opens as 'unknown' so its
    // row stays visible, and one scrubbed diagnostic fires per call id.
    if (parsedResult?.kind === 'schema-rejected') {
      // R3 (fix round 2): identity recovery. The result payload's sessionId
      // (the one field safe to carry out of a rejected payload) speaks
      // first; when it is absent/empty/non-string, the call's INPUT
      // session_id — the `session_id` arg every poll/read/kill carries —
      // recovers the target's identity. Identity only: the row keeps its
      // last-known state or opens as 'unknown' and NEVER accepts what the
      // invalid payload claimed (a rejected "done" must not settle a row or
      // start the finished window). With neither source the row is
      // call-scoped (`bash-unknown:<call id>`) so separate unidentifiable
      // calls stay separate rows instead of collapsing into one bucket.
      const recoveredId =
        parsedResult.sessionId ??
        (typeof tc.params.session_id === 'string' && tc.params.session_id ? tc.params.session_id : undefined)
      noteRejectedBashResult(tc.id, parsedResult.sessionId, parsedResult.issues)
      const key = recoveredId ?? `bash-unknown:${tc.id}`
      if (!sessions.has(key)) {
        sessions.set(key, { latestStatus: 'unknown' })
      }
      continue
    }
    if (!parsedResult) continue // malformed/unparseable/missing result — skip, don't throw, don't guess
    const valid = parsedResult.result
    const isDispatch = tc.params.run_in_background === true
    const command = isDispatch
      ? (typeof tc.params.command === 'string' && tc.params.command) ||
        (typeof tc.params.description === 'string' && tc.params.description) ||
        '(unknown command)'
      : undefined
    const existing = sessions.get(valid.sessionId)
    // R4: a TERMINAL result observed from a saved history row carries the
    // finishing call's own saved-record anchor (see finishedSavedAtMs — a
    // record write time, `null` for saved-without-readable-time, undefined
    // for live). The forward scan overwrites, so the LAST terminal call's
    // anchor — the freshest saved view of the finish — wins.
    const savedAt =
      valid.status !== 'running' ? savedFinishAtMs?.get(tc.id) : undefined
    sessions.set(valid.sessionId, {
      latestStatus: valid.status,
      command: command ?? existing?.command,
      startedAtMs:
        valid.startedAt !== undefined ? valid.startedAt * 1000 : existing?.startedAtMs,
      ...(savedAt !== undefined ? { finishedSavedAtMs: savedAt } : {}),
    })
  }
  return sessions
}

// A delegation bracket can stay open across Stop/Resume (ADR-20260928 D2).
// The lifecycle state is the ONLY running signal (DEL-F27): an open
// `subagent_start` bracket with no `lifecycleState` yet (its `status` is
// already 'running' from the bracket opening, before the child has actually
// started — D7 table) must NOT count as running activity, and the former
// guessed `span.status` fallback is removed. A missing/unknown state maps to
// 'parked' — pending, not executing.
/** Map one wire run onto its Activity row. Queued/waiting runs are parked, not executing. */
function taskRunItem(run: AgentActivityRun, agents: Agent[], stale: boolean): TaskRunActivityItem {
  const resolved = resolveAgent(run.agent_id, agents)
  const startedAt = Date.parse(run.started_at)
  return {
    kind: 'task',
    key: run.run_id,
    taskLabel: run.mode === 'main' ? `MAIN · ${run.task_title}` : run.task_title,
    status: run.state === 'running' ? 'running' : 'parked',
    runState: run.state,
    runKind: run.kind,
    mode: run.mode,
    taskId: run.task_id,
    agentId: run.agent_id,
    agentName: resolved.agentName,
    agent: resolved.agent,
    sessionId: run.session_id,
    // The endpoint carries no token figure (descoped): unknown, never zero.
    availableTokens: null,
    // A stale row must not keep a ticking timer: the run may already be over.
    durationMs: !stale && run.state === 'running' && !Number.isNaN(startedAt) ? Math.max(0, Date.now() - startedAt) : undefined,
    stale: stale || undefined,
  }
}

function activityStatusForSpan(span: SubagentSpan): ActivityStatus {
  switch (span.lifecycleState) {
    case 'running': return 'running'
    case 'queued':
    case 'needs_input':
    case 'stopped': return 'parked'
    case 'completed': return 'success'
    case 'failed': return 'error'
    default: return 'parked'
  }
}

const OPEN_RUNS_POLL_MS = 5_000
const IDLE_POLL_MS = 30_000

export function useRunningActivity(): RunningActivity {
  const messages = useChatStore((s) => s.messages)
  const toolCalls = useChatStore((s) => s.toolCalls)
  // ADR-049 D2/D4/US-13: global (session-agnostic) judge-verdict feed — see judgeActivity.ts.
  const judgeVerdicts = useJudgeActivityStore((s) => s.verdicts)

  // Reused ['agents'] query (prefetched by AppShell) — no extra network request.
  const { data: agents = [] } = useQuery({
    queryKey: ['agents'],
    queryFn: fetchAgents,
    staleTime: 30_000,
  })

  // FR-033: the active agent's open task/scheduler runs. Polled while the
  // activity surface is mounted; a failed poll leaves the last rows in place.
  // The server returns open runs only, so rows mean something is changing.
  // With none, the slow poll is a backstop: a run that opens or closes is
  // announced, and the announcement reloads this list at once
  // (chat/slices/frames.ts::refreshListsForFrame).
  const activeAgentId = useSessionStore((s) => s.activeAgentId)
  const { data: activityRuns, isError: activityRunsFailed } = useQuery({
    queryKey: ['agent-activity-runs', activeAgentId],
    queryFn: () => fetchAgentActivityRuns(activeAgentId as string),
    enabled: !!activeAgentId,
    refetchInterval: (query) => (query.state.data?.length ? OPEN_RUNS_POLL_MS : IDLE_POLL_MS),
    staleTime: 2_000,
  })

  // 1Hz re-render tick so running-item elapsed time stays live. Mirrors the
  // interval-cleanup pattern in RateLimitIndicator.tsx (effect re-subscribes
  // on unmount only — no leaked timers).
  const [, setTick] = useState(0)
  useEffect(() => {
    const id = setInterval(() => setTick((t) => t + 1), 1000)
    return () => clearInterval(id)
  }, [])

  // A failed poll must not look like "nothing running" or leave finished runs
  // looking live: say so once per failure episode, and mark the rows stale.
  const toldRunsFailure = useRef(false)
  useEffect(() => {
    if (!activityRunsFailed) {
      toldRunsFailure.current = false
      return
    }
    if (toldRunsFailure.current) return
    toldRunsFailure.current = true
    useUiStore.getState().addToast({
      message: "Couldn't refresh task and scheduler runs. The list may be out of date.",
      variant: 'warning',
    })
  }, [activityRunsFailed])

  const agentSpans: SubagentSpan[] = useMemo(() => messages.flatMap((m) => m.spans ?? []), [messages])

  // All tool calls the active session knows about, live turn plus every
  // already-finalized (baked) turn — see groupBashSessions' doc comment for
  // why the live flat `toolCalls` map alone isn't enough: `chat.ts` bakes a
  // finished turn's tool calls into that message's own `tool_calls` array and
  // clears the flat map, so anything keyed only off the live map loses track
  // the instant a turn completes. Finalized messages are already in
  // chronological order; the live map (always the newest, in-flight turn) is
  // concatenated/merged last so it wins on any id collision (there shouldn't
  // be one in practice).
  const allToolCalls = useMemo(
    () => [...messages.flatMap((m) => m.tool_calls ?? []), ...Object.values(toolCalls)],
    [messages, toolCalls],
  )
  // R4 (fix round 2, replacing round 1 B7's message-timestamp map): call id
  // -> the call's own saved-record anchor, read off the per-call provenance
  // fields stamped at the two history-loading sites (sessions.ts::rawToMessage
  // for REST pages, frames.ts::tool_call_start for socket-snapshot carriers):
  //  - a number — Date.parse of the call's savedAt (the record's write time);
  //  - `null` — saved but the record has no readable time (savedFromHistory
  //    only): the anchor is ALREADY EXPIRED, never the wall clock and never a
  //    folded neighbour's timestamp;
  //  - absent — a live call (no history origin): no entry, keeping the
  //    first-observation anchor.
  // Reading the CALL's field (not the holding row's timestamp) is what makes
  // same-turn folding safe: folding keeps call objects, so each call keeps
  // its OWN record's time even when three records fold into one row.
  const savedFinishAtMs = useMemo(() => {
    const map = new Map<string, number | null>()
    for (const call of allToolCalls) {
      if (call.savedAt !== undefined) {
        const at = Date.parse(call.savedAt)
        map.set(call.id, Number.isFinite(at) ? at : null)
      } else if (call.savedFromHistory) {
        map.set(call.id, null)
      }
    }
    return map
  }, [allToolCalls])
  const bashSessions = useMemo(() => groupBashSessions(allToolCalls, savedFinishAtMs), [allToolCalls, savedFinishAtMs])

  const running: ActivityItem[] = []
  // Collected across all three sources, then merged by real recency and
  // capped in one pass (see `mergeAndCapFinished`) instead of being pushed
  // straight into a single array in source-iteration order — Finding #2:
  // that used to let judge verdicts (always iterated last) permanently win
  // the `.slice(-CAP)` cut regardless of actual recency.
  const finishedCandidates: FinishedCandidate[] = []
  // Deterministic tie-breaker for candidates whose `time` collides (see
  // FinishedCandidate's doc comment) — assigned in the same stable
  // agent-spans-then-bash-sessions-then-judge-verdicts push order every
  // render, so ties resolve identically across re-renders.
  let finishedSeq = 0

  for (const span of agentSpans) {
    const effectiveAgentId = resolveSpanAgentId(span)
    const resolved = resolveAgent(effectiveAgentId, agents)
    const status = activityStatusForSpan(span)
    const isSpanRunning = status === 'running'
    // End-frame details exist only on a terminal bracket. Lifecycle Stop
    // has no end or honest final duration, so omit them rather than ticking.
    const terminal = span.status === 'running' || isSpanRunning ? null : (span as SubagentSpanTerminal)
    const finishedDurationMs = terminal?.durationMs
    const durationMs = trackDurationMs(span.spanId, isSpanRunning, finishedDurationMs, firstSeenAtMap)
    const item: AgentActivityItem = {
      kind: 'agent',
      key: span.spanId,
      agentId: effectiveAgentId,
      ...resolved,
      taskLabel: span.taskLabel,
      status,
      durationMs,
      finalResult: terminal?.finalResult,
      interruptReason: terminal?.reason,
      statusLine: span.statusLine,
      lifecycleState: span.lifecycleState,
      childSessionId: span.childSessionId,
      lastUpdateAt: span.lastUpdateAt,
    }
    // Keep pending work in the panel's open-work list, in its own section,
    // without treating it as executing or starting its elapsed timer.
    if (isSpanRunning || span.lifecycleState === 'queued' || span.lifecycleState === 'needs_input') {
      clearFinishedAt(span.spanId)
      running.push(item)
    } else {
      finishedCandidates.push({ item, time: observeFinishedAt(span.spanId), seq: finishedSeq++ })
    }
    if (span.notDelivered) {
      const refusal: NotDeliveredActivityItem = {
        kind: 'not_delivered',
        key: `${span.spanId}:not_delivered`,
        taskLabel: span.taskLabel,
        status: 'cancelled',
        agentId: effectiveAgentId,
        agentName: resolved.agentName,
        agent: resolved.agent,
        text: span.notDelivered.text,
        at: span.notDelivered.at,
      }
      const refusedAt = Date.parse(span.notDelivered.at)
      finishedCandidates.push({ item: refusal, time: Number.isNaN(refusedAt) ? observeFinishedAt(refusal.key) : refusedAt, seq: finishedSeq++ })
    }
  }

  // A MAIN run that is already this chat's child span is that span's row, not a
  // second one (FR-033 "one MAIN row, no task+child duplicate").
  const spawnedSessionIds = new Set(agentSpans.flatMap((s) => (s.childSessionId ? [s.childSessionId] : [])))
  for (const run of activityRuns ?? []) {
    if (run.session_id && spawnedSessionIds.has(run.session_id)) continue
    running.push(taskRunItem(run, agents, activityRunsFailed))
  }

  for (const [sessionId, session] of bashSessions) {
    const isRunning = session.latestStatus === 'running'
    // Unlike SubagentSpan, a background session carries no wire-level end
    // time — freeze the elapsed value at the moment it's observed finished
    // (one tick after this would've shown almost the same number anyway),
    // rather than leaving it undefined. With F-c's anchor the frozen duration
    // runs from the real start to when this client observed the finish —
    // which can be later than the finish itself, since the observing poll or
    // read result may arrive after the process already exited; a result
    // without startedAt keeps the elapsed-since-first-seen value. Clamped at
    // 0: a future server start (clock skew) must not freeze a negative.
    // The freeze is stored in finishedDurationMsMap so it survives the
    // renders AFTER trackDurationMs deletes the stamp; a session already
    // finished when the page loads (no stamp, no freeze) still shows no
    // duration, as today.
    const priorStamp = firstSeenAtMap.get(sessionId)
    let finishedDurationMs: number | undefined
    if (!isRunning) {
      if (priorStamp !== undefined) {
        finishedDurationMs = Math.max(0, Date.now() - priorStamp)
        finishedDurationMsMap.set(sessionId, finishedDurationMs)
      } else {
        finishedDurationMs = finishedDurationMsMap.get(sessionId)
      }
    }
    const durationMs = trackDurationMs(sessionId, isRunning, finishedDurationMs, firstSeenAtMap, session.startedAtMs)
    const item: BashActivityItem = {
      kind: 'bash',
      key: sessionId,
      command: session.command ?? '(unknown command)',
      status: mapBashSessionStatus(session.latestStatus),
      durationMs,
    }
    if (isRunning) {
      clearFinishedAt(sessionId)
      finishedDurationMsMap.delete(sessionId)
      running.push(item)
    } else if (session.latestStatus === 'unknown') {
      // R2 (fix round 2): an unresolved session — its only observed result
      // failed the schema — is open work, NOT a finish. It rides `running`
      // (the Commands pill and the panel's Background commands section stay
      // reachable for as long as the row exists) and never takes a
      // finish-observation stamp or a seat in the finished window:
      // unreadable status is unresolved, not completed.
      running.push(item)
    } else {
      // R4 (was B7): a finish loaded from saved history anchors its recency
      // stamp at the finishing record's write time, not at this page's first
      // observation — opening an old chat must not read "N finished" for a
      // command that finished long ago. A saved finish whose record carries
      // no readable time (`null`) anchors as ALREADY EXPIRED (0): never the
      // clock, never a folded neighbour's time — no pill at all. Live
      // finishes keep the observation stamp. First stamp wins inside
      // observeFinishedAt (CHECK R2-3: a live stamp is never moved backwards
      // by a later saved load).
      const time =
        session.finishedSavedAtMs === undefined
          ? observeFinishedAt(sessionId)
          : observeFinishedAt(sessionId, session.finishedSavedAtMs ?? 0)
      finishedCandidates.push({ item, time, seq: finishedSeq++ })
    }
  }

  // ADR-049 D2/D4/US-13/SD-C11: judge verdicts are a GLOBAL feed (the wire
  // frame carries no session_id — see judgeActivity.ts), always terminal —
  // there is no "judge started" frame, only the completed verdict push, so
  // every item here is a finished candidate, sharing the same
  // RECENTLY_FINISHED_CAP with agent/bash items via `mergeAndCapFinished`
  // below. Its recency signal is the verdict's own real `judged_at` server
  // timestamp (Unix-ms via Date.parse — comparable directly against the
  // client-observed `time` stamps agent/bash items use above) rather than a
  // client-observed stamp, since the verdict itself already carries one.
  for (const verdict of judgeVerdicts) {
    const item: JudgeActivityItem = {
      kind: 'judge',
      key: verdict.id,
      scope: verdict.scope,
      taskId: verdict.task_id,
      planId: verdict.plan_id,
      round: verdict.round,
      met: verdict.met,
      criterionVerdicts: verdict.per_criterion.map((cv) => ({
        text: cv.criterion_id,
        met: cv.met,
        reason: cv.reason,
      })),
      model: verdict.model,
      judgeAgentId: verdict.judge_agent_id,
      judgedAt: verdict.judged_at,
      status: verdict.met ? 'success' : 'error',
    }
    finishedCandidates.push({ item, time: Date.parse(verdict.judged_at), seq: finishedSeq++ })
  }

  const runningChildItems = running.filter(isRunningAgentChild)

  return {
    runningCount: running.filter((item) => item.status === 'running').length,
    runningChildren: runningChildItems.length,
    runningChildItems,
    running,
    recentlyFinished: mergeAndCapFinished(finishedCandidates),
  }
}
