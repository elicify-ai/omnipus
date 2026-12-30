# #2313 → #2492 handover: helper, task and plan Activity

**December 30, 2026 · transfer record, not a landing approval.** #2492, **All work is a task**, takes #2093 and the helper portion of #1083. Preserve the behavior below when a helper is presented as a task; adapt terminology, not ownership, lifecycle, controls, or navigation. The PM will map these stable handover IDs to #2492 requirement numbers and check them with the Chief Architect. #2313 Part 1 (Activity entry, focus, and restart verdict repair under its existing cutoff) comes first. #2313 Part 2 is only #991 and #1460; it does not rebuild helper, task, or plan rows.

## Founder decisions to carry forward

Dates are UTC. Quotation marks are used only for recorded choice/UI wording, not reconstructed founder sentences. Where the original answer is unavailable in the handover record, wording below is a faithful paraphrase from the December 29 decision log, with the source distinction kept explicit. The screen column identifies the affected surface when no dedicated picture was recorded.

| ID | Date | Decision | Screen or picture |
|---|---|---|---|
| H01 | Dec 29 | A → B → C: A shows B only; B shows C only. | Chat Activity → helper/task rows; compare the two parent chats. |
| H02 | Dec 29 | Count only direct helpers actually Running; queued or waiting work is not running. | Agents pill and Activity → Running now; labels may change in #2492. |
| H03 | Dec 29 | Sessions keeps the full hierarchy; the chat view does not flatten grandchildren into the root. | Sessions tree versus the selected chat’s Activity. |
| H04 | Dec 29 | Leave ordinary Stop and Stop All, their controls and scope, unchanged. | Composer Stop and its existing Stop All confirmation. |
| H05 | Dec 29 | Leave pending helper approvals and their existing handling unchanged. | Owning chat’s approval card and existing Stop interactions. |
| H06 | Dec 29 | #1083 is about finding and inspecting work and its saved history, not changing how it executes or stops. | Activity row and saved helper conversation in Sessions. |
| P01 | Dec 29 | If A creates a plan and B starts it, show the execution in B’s pill and Activity, not A’s. | Two-chat A/B comparison; starting chat’s plan Activity. |
| P02 | Dec 29 | The plan keeps its original home. | Original plan in Plans; Activity’s Open action. |
| P03 | Dec 29 | Keep the starting-chat association through chat switches and reload. | Return to B and cold reload with no execute event. |
| P04 | Dec 29 | “Show it as queued”: accepted work waiting for an execution slot appears as Queued, not Running; one queued run reads “Plans · 1 queued” in the old terminology. | Queue-only Plans pill and Activity → Queued. |
| P05 | Dec 29 | Only actual admission makes the same plan active in Running; a queued stop must not have counted as Running. | Queued → Running now, or Queued → Recently finished on Stop. |
| P06 | Dec 29 | Completed, stopped, and failed plan work stays in the starting chat’s existing bounded Recently finished list after the running pill clears. | Activity → Recently finished; the idle-entry mockup’s second state illustrates the entry point, not a shipped plan row. |
| P07 | Dec 29 | “Open” points to the original plan; no separate history screen or timer for those finished plan rows. | Activity row → original plan in Plans. |
| A01 | Dec 29 | Keep the visible pill as the Activity entry; do not show a second icon beside it. | Workspace mockup `epic-2313-activity-entry-states.html`, state 1. |
| A02 | Dec 29 | When no pill is visible but this chat has eligible Recently finished work, show one quiet “Open Activity” icon in the existing row below the chat. | Same mockup, state 2; same Activity sheet. |
| A03 | Dec 29 | No count, badge, animation, timer, or new history view for the idle icon; show nothing when there is no qualifying recent work. | Same mockup, states 2 and 3. |
| X01 | Dec 30 | Keep the decisions; only change words where a helper is now a task. | #2492 requirements table; all affected chat, Activity and Sessions surfaces. |

Daniel’s December 30 handover instruction, in his own words: “every design decision that i made together with the Development lead will most probably stay except for label changes / Agent vs tasks”. The PM then confirmed that the decisions stay and only terminology changes. The idle-entry mockup is in the Development Studio workspace; it is not a file on this branch. Other screens are scenario references, not invented screenshots. Separate Dec 29 Chief Architect confirmations and draft rules to carry forward for mapping (not represented as verbatim founder quotes):

| ID | Date | Confirmed behavior or draft constraint | Screen |
|---|---|---|---|
| A04 | Dec 29 | Keep the same sheet if its trigger changes within the same chat; on close try the original opener, otherwise the same chat’s enabled message box. Do not move focus back to an old chat, override focus already moved elsewhere, or add a timer or general focus mechanism. | Activity close and same-chat composer; Part 1 browser spec below. |
| P08 | Dec 29 | One Activity entry per saved plan; only user-stopped plans can restart. An accepted restart replaces the old terminal entry and queues the same plan in the verified restarting chat; refusal preserves the prior entry. | Plans → Play and Activity → Queued/Recently finished. |
| P09 | Dec 29 | A start without a verified chat, including Plans-screen/bodyless API starts, has no chat Activity. An accepted Plans-screen restart clears the prior chat association. | Plans screen versus both chat Activity panels. |
| H07 | Dec 29 draft | Open navigates to authorized history; it is not Resume. Preserve existing Resume where supported and preserve saved history after Activity eviction. | Activity row → helper history; Sessions. |
| P10 | Dec 29 draft | Engine-confirmed parked work is Waiting, not Running. Preserve current task/scheduler and judge placement; those contextual rows alone do not qualify the idle icon. Keep one capped combined Recently finished list. | Activity → Waiting / Recently finished; see preserved draft for ordering and copy. |

## Part 1 behavior to preserve when #2492 rebuilds the rows

Local Part 1 branch `feat/2313-landing-1` at `9d46154b61700b30780549339ea2298ce6b5e6ca`: `ActivityBar.tsx::ChatActivityBar` supplies the idle entry and keeps pill precedence; `ActivityPanel.tsx::ActivityPanel` uses the existing sheet; `OmnipusComposer.tsx` supplies the actual same-chat textarea. An eligible explicit terminal helper or command opens the same panel. Switching chat or losing access closes it without old-chat focus restoration. Loading or a failed workspace-entry retry that leaves the same chat committed does not hide Activity. This local candidate is not a landing receipt. The four browser focus cases passed on the earlier `1932cde7` runner (run `52645397977`); the final joined run remains separate. Preserve the local test and documentation changes as well as the behavior.

The stale judge-verdict repair stays with #2313, not #2492. The joined-base regression reproduced the bug in run `52647913640`: a pre-Stop verdict must not complete or count toward a restarted execution; a fresh valid verdict after Play still must work. The patch had not transferred into the parent checkout at handover preparation. If it is not green by December 30 at 07:00 UTC, defer it to #2313 Part 2 as agreed. This engine correctness fix is separate from P08/P09 row placement.

## Preserved tests and what they establish

The test-only handoff before the docs was `handoff/2492-2313-tests` at `7b3ff5c6c6e7622ea224c01877dd13d4c295558f` (`5950d006` plus `7b3ff5c6`). No #2093 product source was included: reported source `18317993db21cb0ae18e46740dfc0668e3091cea` and its child-local recovery patch were not readable in the parent repository. No generated contracts or passing #2093 run are claimed.

| Test | Decisions exercised | Evidence and limit |
|---|---|---|
| `src/hooks/useRunningActivity.direct-helpers-2313.test.ts` — A and B foreground cases | H01/H02: each chat counts only its direct running helper. | Both passed on the earlier release-joined `4909c853` feature checkout. Does not verify the Sessions tree, authorization, or cold recovery. |
| Same file — completed/failed lifecycle cases | H02: C leaves B’s running count and appears recently finished even before the saved end frame. | Both passed on `4909c853`. These are helper lifecycle tests, not verification of plan retention or all terminal states. |
| `pkg/agent/plan_activity_attribution_test.go::TestExecutePlanPersistsStartingChatWithoutChangingOrigin` | P01/P02 server prerequisite: verified chat B can approve, origin stays A, saved starting-chat ID must be B. | Expected failure on the earlier baseline, run `52630670566`: only the saved starting-chat value was missing. No pill, reload, Plans restart, or UI proof. |
| Part 1 `ActivityBar.test.tsx` and `tests/e2e/chat-activity-close-focus.spec.ts` (not copies on this branch) | A01–A04: idle entry, pill precedence, access-loss visibility, and two close-focus paths in both motion modes. | 71 focused ActivityBar/ActivityPanel tests passed on the provisional Part 1 tree. Earlier browser 4/4 covers surviving and detached opener, not cross-chat/access-loss browser focus, rapid reopen, or an explicit assertion that Escape did not stop the turn. |

## Open at transfer

- Map the IDs to #2492’s requirement numbers and approve final Agent/Task labels without altering direct ownership, state transitions, or Open/Resume semantics. Leave space for #2483’s later progress line and expandable to-do list; no placeholder UI or new to-do contract is implied.
- Validate authorized cold recovery separately from live rendering: A → B → C, unrelated chats, terminal-only recovery without the relevant transcript page, retained visibility versus Sessions history, and authorized Open. Keep Stop, Stop All, pending approvals and owning-workspace task links as regressions, not redesigns.
- Reconcile #2492’s data model with the historical saved-plan proposal and document how it preserves semantics. Verify accepted/refused approval and restart, duplicate accepts, late verdict/status writes, queued Stop, waiting, offscreen settlement, delayed or partial responses, access loss, reconnect, and A → B → A. A partial read must not prove recovered Running. The old starting-chat proposal is not an instruction to adopt its schema unchanged.
- Verify shared cap and stable ordering, finished states and mixed-state placement, and document the visible changes. The historical review questions and draft technical details remain in [Helper and plan Activity](helper-plan-activity-2313-spec.md); the retained #2313 work is in [Chat Steps and tool activity](chat-steps-tool-activity-2313-spec.md).
