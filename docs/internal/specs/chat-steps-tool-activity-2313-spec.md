# Epic #2313, Part 1 — Chat Steps and tool activity (#991 / #1460)

**Status:** Draft for design review; not approved for RED or implementation. The architecture review and open contract decisions below are still pending. Release baseline: `0f08c1b993f142c83073a7b780cd2bd06260c8eb`. Historical reference: `docs/internal/specs/chat-steps-and-agent-checklist-spec.md` and its adjacent review at `9f933d988fd920d87a0fb3149b9524f9cfeadf7f`. No additional Part 1 riders are confirmed.

Both parts belong to the single epic PR targeting `release/v0.1.1`. Part 2 covers #1083/#2093; #2127/#2084 remains an epic-level regression. No #1072 checklist redesign; no new checklist authority, settings, controls, panel entry, or tool registration. No changes to Stop, Stop All, approvals, or existing authorization.

## Behavior and acceptance

| ID | Expected behavior | Trace |
|---|---|---|
| AC-1 | In Normal, group consecutive eligible visible generic actions within one assistant reply into a text-first Step. Assistant text, a visible specialized row, and reply end close a group. Hidden actions do not create a Step or affect counts, failures, labels, or visible order. Expand to see authorized actions in order. Specialized questions, approvals, and notices remain independently actionable. | S1, T3; September MAJ-001 |
| AC-2 | On the first supported visible failure, even while another action runs, the collapsed Step shows a red heading and an accessible failure cue not dependent on color. No auto-expansion or auto-collapse. Failed action names, failure counts, and details stay behind disclosure, including in tooltips and accessible text. Expansion shows visible failures in order; re-collapse hides details again. | S2–S3, T4; September MAJ-004/007 |
| AC-3 | Option B: the same eligible safe action description appears in the Normal Step and working indicator, subject to disclosure and priority rules. Generic rows lead with that description; tool name stays available in detail or as fallback. | T1, I1 |
| AC-4 | Missing/rejected/unsupported descriptions do not alter tool execution; visible generic rows use the existing tool label. No eligible visible work means the existing stable generic fallback in an active reply, not a persistent indicator after the reply settles. Count-only for visible work with no safe description is proposed; exact copy and ordering remain open. | T2, T4, I1, I4 |
| AC-5 | Keep existing checklist/task-title priority above tool text and preserve waiting, approval, question, and connection precedence. Do not restart unchanged icon motion on text or count changes; preserve reduced motion. | I2–I5 |
| AC-6 | Verbose remains ungrouped with safe generic headlines; Debug retains its existing diagnostics, masking, and visibility boundaries. | T3 |
| AC-7 | Live, replay, and paged REST history use equivalent grouping over correlated, ordered facts. A page break is not a semantic boundary. When an adjacent page loads, known same-Step actions join without duplication; never merge across an unknown reply boundary. | S3, T2; September MAJ-003/006 |
| AC-8 | Cold-open the owning chat with an empty client after an offscreen settlement: grouping, safe descriptions, order, and supported outcomes agree with authorized saved facts; an old start cannot revive Running. Missing results, incomplete history, and foreign-reply records do not establish active work. | S3, T4 |

**AC-9 — Step elapsed time:** Newly recorded Steps with a known finish show wall-clock elapsed time that survives reload. With a controlled clock, two five-second actions that run concurrently within one Step should show five seconds elapsed at settlement, not ten. Also cover sequential and partially overlapping actions, and confirm that reload does not rerun them. The reviewed design must pin authoritative start and finish boundaries and handle legacy and interrupted records without inventing timing.

## Contracts, ownership, and recovery

The proposed description is **server-produced, optional display metadata** retained on the call, not an invocation argument, user-editable field, or separate Step record. A reviewed producer and explicitly permitted template inputs supply bounded plain text. Do not fall back to raw arguments, output, paths, or unrestricted model text. Apply authorization and visibility before disclosure or aggregation. No backfill is assumed; new data must not widen existing Debug or specialized-card access. Preserve existing user promises in `docs/security.md` and `docs/tools.md`.

- Live and WebSocket replay: review `contracts/asyncapi.yaml`, `ToolCallStartFrame.yaml`, `ToolCallResultFrame.yaml`, and `HistoryEntryOrigin.yaml`. Pin reply/call identity and how active work is proved. Replay provenance is not proof of current execution.
- REST and persistence: review `contracts/openapi.yaml`, `SessionHistoryResponse.yaml`, `Message.yaml`, and `ToolCall.yaml`. Pin the retained carrier, canonical order, page-stitch rule, and legacy behavior. Do not assume a new endpoint is necessary.
- Map real live and saved status domains. Correlated success/error settle the call; only a supported visible error triggers the Step failure cue. Cancelled is not automatically failure. Pending, denied, interrupted, parked, or unresolved records must not be promoted to Running, Success, or generic failure without supporting facts. Exact labels and aggregation remain O2.
- Adjacent page arrival and duplicate frames must not double-count, steal focus, or revive stale status. When history is partial or a read fails, preserve readable content and use existing recovery affordances; exact partial/retry wording is unresolved. Per-call `duration_ms` does not establish wall-clock Step duration, especially for parallel calls. No invented durations or outcomes.
- Pin reviewed contracts and compatibility fixtures, then regenerate Go and TypeScript boundary types before dependent work. Give shared carriers one writer. Confirm affected `ChatScreen.tsx` paths, including simple rendering fallback, and the `AgentStatusIndicator` wiring before assigning exact disjoint write sets. The Architect's impact analysis is source-inferred, not a runtime check. Confirm PM sequencing with Team B before code changes.

## Reachability and accessibility

Use the existing Normal timeline, detail-level control, and working indicator. Evaluate catalogued `DisclosureRow` for the text-first interaction. Use a named disclosure, programmatic expanded state, visible focus, and native keyboard activation. Preserve focus on the trigger or return it to the surviving disclosure/existing timeline target if focused nested content is removed. Keep collapsed details out of the accessibility tree. Announce meaningful changes, including a first visible failure, without announcing each label/count update or replaying announcements unnecessarily. Verify narrow and zoomed views and reduced motion. Do not add card framing or change the agent icon or role badge.

## Decisions that must be pinned before formal spec review

| ID | Open decision | Recommendation from the draft |
|---|---|---|
| O1 | Initial and successor action order, eligibility, counting and count-only copy. | Keep an eligible selection as parallel actions start; prefer canonical call order for its successor. Pin the exact expected label and count for each transition. |
| O2 | Pin transport outcome mapping, count membership, and the authoritative timing boundaries for newly recorded Steps. Resolve legacy and interrupted records separately. | Product requirement: show true elapsed time for every newly recorded Step with a known finish, consistently live and after reload. Prefer reusing trustworthy retained timestamps; otherwise add durable timing facts through the reviewed contract. Do not sum parallel tool durations or guess missing historical endpoints. |
| O3 | Exact identity, page stitching, authorized recovery and terminal precedence. | Extend existing authorized live/recovery paths only as needed. Prove cold load without a new execution event. |
| O4 | Description producers, safe inputs and length rules; generic/specialized eligibility and Step objective. | Default to omission and existing tool-label fallback. Derive an objective only when supported by the approved rule. Confirm no exposure through wire or display. |

These clauses are not settled merely because this draft exists. Keep the reviewed ADR revision frozen; coordinate corrections with the author and carry them into this spec. Route only genuine unresolved product choices to Daniel.

## Unrun RED and hands-on candidates

| BDD | Scenario and independent oracle | Trace |
|---|---|---|
| B1 | Visible `[a,b]`, assistant text, then visible `[c]` → two ordered Steps; inserting a hidden call does not change them. | AC-1, S1 |
| B2 | First visible error with another call running → immediate collapsed cue, no details; repeat with second visible and hidden failures, then keyboard expand, collapse, and reload. Exact title, marker, focus, and accessibility assertions. | AC-2, S2–S3, T4 |
| B3 | Approved safe label, no override → equal copy on both Normal surfaces; tool name available in detail and invocation unchanged. | AC-3, T1 |
| B4 | Absent, malformed, legacy, hidden-only and foreign-reply inputs → authorized fallbacks with no sentinel exposure or execution argument changes. Count-only copy pending O1. | AC-4, T2, T4, I4 |
| B5 | Eligible action plus checklist/task-title, approval, question, wait or reconnect → existing precedence; count-only updates do not restart unchanged motion. | AC-5, I2–I5 |
| B6 | Generic and specialized rows in Normal, Verbose, Debug → group only in Normal, preserve existing special surfaces and diagnostics. | AC-6, T3 |
| B7 | Adjacent pages and a duplicate observation → reconcile known Step in order; unknown reply boundary stays separate. Include partial/error recovery and switch during load. | AC-7, S3 |
| B8 | Offscreen settlement and an older saved start → cold reload shows supported terminal outcome with no stale Running. Use real persisted history in hands-on verification. | AC-8, S3, T4 |
| B9 | Three eligible calls → start a fourth → same label plus three others; unselected settlement changes only count; selected settlement advances to approved successor. Exact selection pending O1. | AC-3/4/5, I2 |

Fixtures use stable IDs, explicit start/release/settlement barriers, and synthetic sentinels for hidden, raw, and foreign-reply facts. No elapsed sleeps. Independent expected values are specified before RED. Hands-on rows: **U-STEP** checks keyboard disclosure, failures and specialized notices; **U-RECOVER** checks a real persisted cold reload and a paged Step; **U-INDICATOR** checks precedence, parallel handoff, detail levels, narrow layout and reduced motion. Validate on the exact integrated candidate using independent roles and test environments. Use RED before GREEN and independent CHECK after; no baseline result counts as feature acceptance.

**Docs:** Update `docs/using-omnipus-ui.md` Detail levels and working-indicator sections for Steps, safe labels/fallbacks, disclosure and recovery. Preserve existing checklist and Stop guidance. Do not change docs merely to reflect unsettled proposals.

**Handoff gate:** This draft may be shared for discussion only. Resolve O1–O4 and the relevant ADR findings, confirm riders and Team B sequencing, and finish the applicable independent design/spec gates before RED or implementation. No runtime checks accompany this draft.
