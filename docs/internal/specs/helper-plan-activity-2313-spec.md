# Epic #2313, Part 2 — Helper and plan activity (#1083 / #2093)

**Status:** Draft for design review; not approval to implement. Baseline: `release/v0.1.1` at `0f08c1b993f142c83073a7b780cd2bd06260c8eb`. Part 1 covers #991 and #1460. Both parts ship in one epic PR. #2127/#2084 remains regression coverage.

## Confirmed behavior

- **Helpers:** Make helper work and saved history discoverable in the correct chat. Leaving Activity does not delete a helper session. Opening a saved conversation is distinct from resuming work; keep Resume where already supported. Preserve Stop, Stop All, their entry points and confirmation behavior, and pending helper approvals exactly as shipped.
- **Plans:** A run belongs to the chat that starts it, not the plan’s home. If Chat A creates a plan and Chat B starts it, only B shows the run. **Open** targets the original plan. The pill and matching Activity entry remain consistent on chat switch and cold reload. Completion, stop, or failure clears the running pill and moves the run into the starting chat’s existing bounded **Recently finished** list while retained. No new history screen or timer.

## Release evidence and proposed design

| Surface | Release facts | Proposed contract; requires review |
|---|---|---|
| Helper lifecycle | `src/hooks/useRunningActivity.ts::useRunningActivity` reads the active chat’s spans; `mergeAndCapFinished` caps the shared Recently finished list at eight. `ActivityPanel` routes Open to the child conversation when a target exists. Existing placement/reload baseline checks a Bash row, not a helper conversation. | Reconcile authorized helper ancestry and latest lifecycle; deduplicate by helper identity, not label. Keep queued, waiting, running and terminal distinct. Do not infer Running from a start notice without current state. Recover independently of the loaded transcript page where possible. |
| UI/API start | `PlanActionButton` and `src/lib/api/plans.ts::executePlan` use a bodyless approve POST carrying the plan ID. `pkg/gateway/rest_plans.go::handlePlanApprove` does not have starting-chat identity. Approval is not admission to running. | If an existing UI flow genuinely starts from a chat, validate that chat at the server boundary. A start without a verified chat must not be assigned to the creator or an unrelated chat by inference. Confirm exact UI behavior below. |
| Agent-tool start | `pkg/tools/plan.go::PlanExecuteTool.Execute` checks delegation and saves initiator context. Its acting transcript is not necessarily durable root-chat attribution. `PlanCreateTool.Execute` records creation `OriginSessionID`, which is a separate fact. | Derive validated starting-chat identity from server-owned context, never a caller override. Keep plan home and current authorization rules unchanged. |
| Run persistence and cold load | `pkg/agent/plan_engine.go` and `pkg/plan/store.go` persist lifecycle on the plan. Plan ID is not a per-run ID; mutable timestamps and correction IDs are not lifecycle revisions. `pkg/gateway/rest_sessions.go::getSession` is a candidate authenticated cold-read seam, not an existing run projection. | Persist run ID, plan ID, validated starting chat and monotonic lifecycle revision at the actual guarded start transition. Duplicates must not mint or reassign a run. Use the same authorized projection for the pill and Activity. Reconcile live and cold state by run identity and revision; a stale tool result never restores Running. Distinguish accepted/queued from actual admission. |

**Agent-tool parity:** The UI/API and agent-tool paths should share lifecycle rules, attribution validation and recovery whenever they have a verified starting chat. Run identity, attribution and lifecycle revision are server-owned and not writable plan fields. Exercise both paths separately, including no-chat and duplicate-start cases. Pin any schema, compatibility fixtures and generated Go/TypeScript types before dependent edits; assign shared contracts and carriers one writer.

## Acceptance cases — proposed tests, all unrun

| Trace | Scenario | Oracle |
|---|---|---|
| H1 | Start direct and nested helpers A → B → C; switch chats and cold-reload. | A shows B but not C, and B shows C. Each counts one while its direct helper is running; an unrelated chat shows neither. Queued and waiting helpers do not count as Running. Sessions retains the full hierarchy. |
| H1 | Complete, stop or fail a helper; evict its row from Recently finished; cold-reopen via Sessions. | Open resolves to the correct saved conversation with history intact and does not restart it. Test Resume separately where supported. |
| H2 | Exercise existing ordinary Stop and Stop All with descendants, unrelated work and pending approvals. | Match baseline, including ordinary Stop’s existing handling of owning-chat approvals; no changes to cancellation scope, confirmation, disclosure or saved history. |
| P1 | Create in Chat A, start in Chat B with distinct plan/run/chat IDs. Switch and start a fresh browser context with no execute event. | Exactly one active pill and matching Activity row in B, neither in A or unrelated chats. Open reaches the existing plan without moving it. |
| P1 | Repeat the authorized start via both entry points where a chat exists; repeat with duplicate, unauthorized, and no-chat inputs. | Same attribution and authorized recovery rules; no duplicate run, reattribution, or information disclosure. No-chat rendering depends on O-P1. |
| P2 | Complete, stop, or fail offscreen with an old Running tool result and an older live update still available. | On return and cold reload no running pill reappears. The correct outcome is in the starting chat’s existing bounded Recently finished list while retained; Open targets the same plan. |
| R1 | Open an existing task link from a chat in another workspace. | Opens the task’s owning workspace. |

## Open decisions and gates

- **O-H1 — resolved:** Activity lists direct helpers only. For A → B → C, A shows B but not C; B shows C. The running count includes only each chat’s direct helpers in the Running state. Sessions retains the full hierarchy.
- **O-H2 — resolved:** In the existing row below the chat, show one neutral icon button labeled **Open Activity** only when no Activity pill is visible and the current chat has authorized entries in Recently finished. No count, badge, animation, new timer, or history surface. Any visible pill remains the entry point; with no pill and nothing recent, show no idle icon. Open the existing panel. Preserve existing retention and Sessions discovery. Acceptance: terminal-only state and cold reload expose a keyboard-operable control; pill-visible and empty states do not show a duplicate or empty control.
- **O-P1 — proposed for review:** A plan started from the Plans screen or API without a verified starting chat remains visible through its existing plan surface, but does not appear in any chat’s Activity. Do not infer a starting chat from plan home. A chat-attributed run accepted but not yet admitted must never count as Running; any queued presentation is a separate design choice. Verify with two chats, a start from the Plans screen, and a cold reload, then independently verify a genuinely chat-attributed start.
- **O-P2:** Review the proposed durable run carrier, authorization and lifecycle versioning; settle restart identity, stale update precedence, cold-read shape and legacy behavior before making these into RED test oracles.

**Reachability and docs:** Verify the existing Activity pill, panel, Open route and Sessions search by keyboard and in a narrow layout. Update `docs/using-omnipus-ui.md` and `docs/agents.md` for helper discovery and plan activity; preserve Stop guidance. Use real persisted gateway state for cold-load acceptance, explicit lifecycle barriers instead of elapsed sleeps, and independent hands-on validation against the integrated candidate.

**Delivery:** Resolve these decisions and the outstanding ADR findings before formal spec review and implementation. Run RED, GREEN and independent CHECK after design clearance and PM sequencing with Team B. Review and test one frozen candidate for the complete epic. This working copy authorizes no product or remote changes.
