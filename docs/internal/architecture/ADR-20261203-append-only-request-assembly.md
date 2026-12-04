# ADR-20261203-append-only-request-assembly: Every request of a turn extends the one before it; a declared boundary is the only exception

- **Status:** Proposed, revised after its one grill round. The founder decided all open questions on 2026-12-04 (see "Founder decisions"). No second grill runs on this revision. Nothing here is implemented.
- **Date:** 2026-12-03 (UTC; 2026-12-04 local). Revised 2026-12-04.
- **Deciders:** Founder (scope, fallback, tool-set boundaries, OpenRouter evidence); architect (the rest).
- **Epic:** elicify-ai/omnipus#2079, "Epic: Anthropic reasoning replay and prompt caching (reliable long agent turns)" (P1). Sub-issues: #750, #654, #943, #815, #1323, #1456.
- **Depends on:** the provider hotfix on `landing/anthropic-thinking-replay`. This revision was checked against its head `b2ce84cfe`, which includes `26ce72189` ("a rejected request falls back to the configured model"). The hotfix's fix round for refusal classification and the effort-resend error is still in progress. Implementation starts from the **landed** commit of that fix round, and the spec records its SHA. Nothing in this ADR may start before that commit is on the release branch.
- **Commissioned by:** team-lead (Mac squad), founder request of 2026-12-04.
- **Source read:** `release/v0.1.1` at `f5fa94e1d` (worktree `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-wt/arch-append-only`), plus the hotfix read with `git show` at `b2ce84cfe`. Read only: no build, no test run, no paid model call. GitNexus MCP tools were unavailable in both sessions; Read and grep were used.
- **Name:** minted with `scripts/new-adr-id.sh "append-only request assembly"` (exit 0, UTC date).
- **API facts:** from current Anthropic documentation, never from memory, fetched 2026-12-03 and 2026-12-04:
  - *Prefix checks on thinking blocks* (`https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks`);
  - *Change tools or instructions without failing the prefix check* (`.../preserved-thinking/change-tools-or-instructions`);
  - *Preserved thinking* (`.../preserved-thinking`);
  - the `claude-api` skill references `shared/preserved-thinking-migration.md` and `shared/preserved-thinking-migration/causes.md`.
- **Review:** grill report `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/reviews-append-only-adr/grill-adr-96abad482.md` (REVISE: 9 MAJOR, 2 MINOR, 1 OBSERVATION). Founder decisions: `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/decisions/2026-12-04-founder-append-only-adr-questions.md`.

> **Corrections in this revision (the first version, commit `96abad482`, was wrong here):**
> 1. **Baseline of the guard.** I said a request is checked against the previous request. That is wrong: the API checks each block against the request that produced it ("Your last request plays no part", *Prefix checks*). The correct baseline is the request that produced the newest replayable block (D6).
> 2. **Replay floor.** I made the floor a message index that only moves forward. That cannot work, because relief shortens the message list. The fix is a stable stamp on each admitted reply (D2).
> 3. **Pre-replay edits.** I said a rewrite made before a reply is first sent back "is not an edit". That is wrong when the rewrite is inside the reply: thinking after a redacted tool call was signed against the original call (D5).
> 4. **Check location.** I placed the check in `callProviderOnce`. Requests are still prepared per candidate below that function, so the check moves to each final attempt (D6).
> 5. **Recovered turns.** I said "a recovered turn" starts a new series. No in-process turn recovery exists at `f5fa94e1d` (a grep for `recover*Turn` and `resume*Turn` functions in `pkg` found none). A restart ends the turn (D1).
> 6. **D7 is replaced.** The same-provider strip-and-retry is replaced, as the founder ruled, by the configured fallback with its visible chat line (D7).

> **Dated erratum (factual), 2026-12-04.** Found by spec grill round 1 on `efc9222d5` and classified as factual by spec grill round 2 on `6e2ae5275`. These three statements below contradict the code or the API; the decision text is left as written, and the spec `docs/internal/specs/append-only-request-assembly-spec.md` carries the corrected rules:
> 1. **D3, goal note.** The note is the goal-authoring rubric, and it holds while the session's active goal has **no criteria yet** (`pkg/agent/goal_loop_forcing.go::goalTurnRecordState` returns false when `len(g.Criteria) > 0`), not "while a goal with a checklist is active". It is withdrawn when registration succeeds or the goal ends (spec US-2 lifecycle table).
> 2. **D10, tail marker.** "The last block of the request where no tool call is pending" can be a thinking or empty text block, which Anthropic does not let carry a marker (prompt-caching page, fetched 2026-12-04). The tail marker goes on the last block of a supported type (non-empty text, image, document, tool result) with no pending call, or nowhere. "Three breakpoints in total" is also wrong: `pkg/providers/anthropic/cache_marks.go::markCache` marks system and tools only with the one-hour lifetime (spec FR-022).
> 3. **D5 and D11, scope of "that reply only".** The statement holds only with provider-default effort. With an explicit effort, the continuation guard (`pkg/providers/anthropic/provider.go::applyEffort`, `::currentLoopLacksThinkingBlocks`) withholds the thinking setting on the request after an edited reply, and the leave-out rule D8 keeps (hotfix `thinking_binding.go::bindReplayedThinking`) then leaves out all earlier reasoning of the turn. Whether that loss is acceptable is a decision, recorded under "Founder amendments" (FD-8).

> **Founder amendments, 2026-12-04.** Decision record: `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/decisions/2026-12-04-founder-1604-V5-and-append-only-spec-r1.md` (founder answers to spec grill round 1). These change the decisions; they are not factual corrections:
> - **FD-6, "Name the rejection."** A fallback caused by a rejected request carries a new `request_rejected` code in all three fallback carriers (live frame, replay frame, REST history message), and the line reads "… because Y rejected the request." live, after reload and in paged history. This supersedes two statements below that assumed no contract or wording change: the affected-documents row for `docs/providers-and-models.md` and `docs/troubleshooting.md` ("… because Y was unavailable.") and the accidental-findings row that offered `request_rejected` as an option. D7 otherwise stands. Spec: "Contract and data changes", FR-026.
> - **FD-7, "Separate issue."** Placement and trust of workspace instruction files go to elicify-ai/omnipus#2081; D4 only keeps them fixed for a turn.
> - **FD-8, "Accept the extra loss."** The explicit-effort loss in erratum item 3 is accepted as a counted, logged `reasoning_left_out` boundary; no unredacted arguments are kept, the loss is never hidden, and the configured fallback stays. Spec: FR-031.

## Summary (plain English)

Newer Claude models (Opus 5.5, Sonnet 5.5, Haiku 5.5, Fable and Mythos 5.x) sign each piece of their reasoning, called a *thinking block*. The signature records everything that came before the block when it was written. When we send the reasoning back, the API checks that nothing before it changed. If something did, the request is refused, or, with a special setting, the reasoning is thrown away.

Omnipus rebuilds parts of every request instead of only adding to the end. So the API refused the second model call of every tool-using turn, and the founder's agents went down. The provider hotfix keeps them running by throwing reasoning away. This ADR fixes the cause, **within one turn** (founder decision):

| What changes | Effect for the user |
|---|---|
| Inside a turn, each request only adds to the previous one. Notes such as the clock are added once and left in place. The instructions are fixed for the whole turn. | The model keeps its reasoning from step to step, and the prompt cache hits more often. |
| Each reply is stored once, in the order it arrived. If Omnipus must change part of a reply (for example to hide a secret), that reply's reasoning is not sent back. | Secrets stay hidden, and no request carries reasoning that no longer matches. |
| When Omnipus must rewrite history (context relief, recall, a newly loaded tool, a changed attachment), that point is a *boundary*. Reasoning before it is left out for good. Reasoning written after it is sent back normally. | A boundary costs reasoning once, never on every step. Each boundary is logged and counted. |
| Every final request is checked just before it is sent. A change nobody declared is treated as a boundary and logged as a defect. Tests fail on it. | Future mistakes show up in tests, not as broken agents. |
| If the API still refuses reasoning, Omnipus switches to the configured fallback model and shows the usual "Answered by the Fallback model" line. | The user sees what happened; no silent retry. |
| Reasoning from earlier turns is still not sent back (as the hotfix does). Cross-turn work waits for measurements. | Same as today across turns. |

## Context

### C.1 What the API checks (documentation, not memory)

| Rule | Source | Certainty |
|---|---|---|
| A thinking block is checked against its own record of `system`, `tools`, every earlier message, and content before it in its own message. "Your last request plays no part." | *Prefix checks*, "What counts as a change" | ✅ Verified |
| Changing, inserting, moving or deleting an earlier message counts, whatever its role. | same | ✅ Verified |
| Kept blocks must be an unbroken run. You may leave out the oldest, the newest or all of them, but none in between. Blocks with no other block between them in a turn are checked together. "Once a block is out, keep it out." | *Change tools or instructions*, "Leave out thinking"; *Prefix checks* | ✅ Verified |
| "While a tool call is open, send that turn's thinking back, so that Claude finishes the round with its reasoning." | *Change tools or instructions*, "Leave out thinking" | ✅ Verified |
| Not a change: model, effort, `max_tokens`, `tool_choice` and other parameters; JSON key order; `cache_control`; an unreferenced `defer_loading` tool. | *Prefix checks*, "What doesn't count" | ✅ Verified |
| Switching models: "A thinking block that the new model or account can't use never causes an error. The API drops it for that request." Going back to the first model, the blocks are read again. "Don't remove thinking, and don't keep a separate history for each model." A dropped block does not count as a change. | *Preserved thinking*, "Switch models and back" | ✅ Verified |
| `prefix_mismatch_behavior` takes `"error"` (a 400 naming the first invalid block) or `"drop_block"`, under the beta `thinking-binding-controls-2026-08-01`. Sending it with thinking off is a 400. "Don't send [`drop_block`] on all your conversations to hide errors." | *Prefix checks*, "Set `prefix_mismatch_behavior`" | ✅ Verified |
| The 400 text says the block "is bound to a different conversation". | *Prefix checks*; the live log (12 occurrences, `invalid_request_error`) | ✅ Verified |
| Updated values go in a text block of the user message, after any tool results, sent only when they change, and left there. | *Change tools or instructions*, "Update the date, files, or other context" | ✅ Verified |
| Removing a secret from history: remove the text, then delete every thinking block after the first place it appeared. `drop_block` is not enough. | *Change tools or instructions*, "Remove secrets, personal data, or injected text" | ✅ Verified |
| Clearing, shortening or re-encoding something already sent invalidates the thinking after it. | *Change tools or instructions*, "Shorten or clear old results and images" | ✅ Verified |
| The check runs on the Claude API, on Amazon Bedrock and on other platforms. | page front matter | ✅ Verified |

### C.2 The live failure

`/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-scratch/anthropic-thinking/log-excerpt.txt` holds two failure shapes on `claude-sonnet-5-5`:

| Iteration | API text | Cause |
|---|---|---|
| 2 (same turn) | "Content that preceded this block when it was created is missing from this request, starting at `messages.29.content.0`." | The clock note after history was removed (C1). |
| 1 (new turn) | "The `system` prompt and the earlier `messages` both differ from when this block was created." | An earlier turn's block was replayed after the system prompt changed (C3). |

Each 400 was first logged as `effort setting rejected; resending once without effort` (see "Accidental findings").

### C.3 Every place the request prefix changes today

| # | Where (file::symbol) | What changes | Scope | Certainty |
|---|---|---|---|---|
| C1 | `pkg/agent/prompt_cache_tail.go::buildVolatileContext`, `::appendVolatileNote`, `::withoutVolatileNotes`, `::consolidateVolatileNotes`, called from `pkg/agent/loop_run_turn.go::prepareCallMessages` | A request-only note after history (clock to the second, scratchpad `pkg/agent/loop.go::buildScratchpadNote`, manifest `pkg/agent/tool_manifest.go::injectManifestNote`, goal checklist `pkg/agent/goal_compile_llm.go::injectGoalRubricNote`) is removed and rebuilt on every request. | Within a turn | ✅ Verified (code and live error) |
| C2 | `pkg/agent/workspace_instructions.go::buildWorkspaceInstructionsNote`, `::injectWorkspaceInstructions` | `AGENT.md` and the mount instruction files are re-read before every request and merged into `system`. | Within and across turns | ✅ Verified |
| C3 | `pkg/agent/context.go::buildDynamicContextFor`, `::BuildMessagesForSession` | The system message is rebuilt at turn start (watching line, channels, delegation, working dir, mode note, sender, active skills, breadcrumb). | Across turns | ✅ Verified |
| C4 | `pkg/agent/web_rendering_note.go::injectWebRenderingNote` | Web-chat note, depending on the surface. | Across turns | 🔶 Inferred (rare) |
| C5 | `pkg/agent/loop_run_turn.go::prepareToolSurface`, `pkg/agent/prompt_cache_sessions.go::cacheToolSurface` | The tool list changes: a `ToolSearch` load (compressed manifest is the default, `pkg/config/defaults.go`), a deny or disconnect, goal narrowing on the first request of an ADR-088 forced turn, and `tools = nil` on the graceful stop. | Within a turn | ✅ Verified |
| C6 | `pkg/agent/midturn_budget.go::midTurnWindowCheck` → `pkg/agent/window_checkpoint.go::checkpointWindow`; `pkg/agent/window_relief.go::slideOldest`, `::shortenResult`, `::rebuildBreadcrumb`; `pkg/agent/context_relief_notice.go::injectContextReliefNotice` | Mid-turn relief evicts steps, shortens sent tool results, rewrites the breadcrumb and adds a relief notice. | Within a turn | ✅ Verified |
| C7 | `pkg/agent/window_trim_checked.go::trimWindowChecked`; Site-2 (`loop_run_turn.go`) and Site-3 (`loop_run_turn_response.go`) rebuilds via `pkg/agent/loop_window.go::assembleMessages` | Whole-turn eviction before a turn; a full mid-turn rebuild after a timeout or overflow. | Within and across turns | ✅ Verified |
| C8 | `pkg/agent/recall_injection.go::spliceRecallSpan` | A recalled span is inserted mid-history. | Within a turn | ✅ Verified |
| C9 | `pkg/agent/media_downgrade.go::stripRejectedImageMedia` | Images removed for a retry. | Within a turn | ✅ Verified |
| C10 | `pkg/agent/loop_truncation.go::continuationChainMessages`, `::stripContinuationChain` | Truncation chain appended, then stripped. | Within a turn | ✅ Verified |
| C11 | `pkg/providers/anthropic/provider.go::parseResponse`, `::buildParams` | A reply is stored flattened (joined text, thinking list, tool calls) and replayed as thinking, then text, then tool calls. Interleaved replies come back reordered. | Within a turn | ✅ Verified (order lost); 🔶 Inferred (medium) that 5.5 models interleave in practice |
| C12 | `pkg/agent/msg_normalize.go::normalizeMessagesForProvider` (Rule B), `pkg/agent/window_normalize.go::normalizeWindowMessages` | Merges same-role plain messages; moves `Volatile` messages to the end. | Edge cases | 🔶 Inferred (low) |
| C13 | Hotfix `pkg/providers/anthropic/thinking_binding.go::currentLoopStart` | A steering message (`admitSteeringInput`) starts a new "loop", so earlier reasoning is left out. | Within a turn | ✅ Verified |
| C14 | Fallback or routing to another model | Not a prefix change. The API drops blocks the new model cannot read, without an error (C.1). | Within a turn | ✅ Verified (documentation) |
| C15 | `pkg/agent/loop_run_turn_attempt.go::runProviderAttempt` → `::prepareAttemptRequest` → `pkg/agent/pdf_present.go::presentAttemptPDFs`; `::prepareAttemptStage` (inspection images, page images, document previews, image fit) | Each attempt is prepared per candidate, **below** `callProviderOnce`. PDFs are presented on every attempt, in-place retries included, with a fresh access check. A revoked access, a newer PDF displacing an older one, or a candidate that presents PDFs differently changes earlier content. | Within a turn | ✅ Verified (code comment "PDFs are presented on EVERY call") |
| C16 | `pkg/agent/loop_run_turn_response.go::recordToolCalls` (`admittedToolCall`, the redaction step "r17 SR-3"; `arguments_elided_over_bound`) | A reply's tool arguments are redacted, and over-size arguments elided, **before** the reply is stored. Thinking after that tool call in the same reply was signed against the original. | Within a turn | ✅ Verified |

### C.4 What the hotfix does now (`b2ce84cfe`)

| Hotfix rule | Symbol | Note |
|---|---|---|
| Applies only to the native endpoint and the listed preserved-thinking models | `thinking_binding.go::preservedThinkingModels`, `::nativeEndpoint`, `::bindsThinking` | Keeps working after this ADR. |
| Leaves out earlier turns' thinking | `::withoutEarlierTurnThinking`, `::currentLoopStart` | Retired by D2 (D12). |
| Sends the loop's thinking with `drop_block` | `::bindReplayedThinking` | Replaced by `"error"` (D7, founder decision). |
| Thinking off, budget or withheld: leaves the loop's thinking out | `::bindReplayedThinking` default branch | Stays, but must be reported to the agent (D8). |
| A rejected request (HTTP 400) moves to the next configured candidate; refusals, overflow and cancellation stay terminal | `26ce72189`: `pkg/providers/fallback.go::FallbackChain.Execute`, `FailoverError.IsRetriable` | D7 reuses it. |

The continuation guard is `pkg/providers/anthropic/provider.go::currentLoopLacksThinkingBlocks`, read by `::applyEffort`. If any tool-call message after the last real user message carries no thinking, the guard withholds the thinking setting. When the setting is withheld while an effort is requested, the hotfix leaves out all of the loop's thinking (grill MAJ-004).

## Decision

### D1. Scope: one request series per turn

A **request series** is every provider attempt one turn makes in one process. Retries, effort resends and fallback candidates are all part of it. Inside a series, each attempt's messages extend the messages of the attempt that produced the newest replayable block, with the same `system` and the same tool definitions. The only exception is a boundary (D6).

Founder decision Q1: **within one turn only.** Retention, boundary frequency and cost are measured (D13) before any cross-turn work is commissioned. A process restart ends a turn; no in-process recovery of an interrupted turn exists, so the next turn starts a new series. A turn the user stopped is never resumed.

### D2. Replay eligibility: a stable stamp, not a position

| Rule | Detail |
|---|---|
| Stamp | When an assistant reply is admitted (D5), the message receives a private, in-memory **replay stamp** of (series, generation). It is `json:"-"` and never encoded by `pkg/session/model_payload.go`. `pkg/agent/window_groups.go::sameArchiveIdentity` must not compare it. Stamps are never rewritten. |
| Series start | New series, generation 1. Messages from earlier turns, and messages rebuilt from the archive, carry no stamp and are never replayed. This replaces the hotfix's earlier-turn rule. |
| Eligible | A message's signed reasoning is sent if its stamp equals (current series, current generation), and admission did not mark it non-replayable (D5). |
| Boundary | Raises the generation by one. Every earlier stamp is stale from then on, so "once out, keep out" holds. Replies admitted after the boundary carry the new generation and are sent back normally. |
| History length | Irrelevant. If relief shrinks the history from 100 messages to 20, the next fresh block is still replayed on the next attempt (fixes MAJ-003). |
| Steering | A steering message is not a boundary (fixes C13). |
| Concurrency | State lives in the running turn's own state, one per turn, so concurrent sessions are independent. |

The strip happens in the agent, per attempt (D6), on every signed carrier (D9). Leaving out a front run or all blocks is allowed by the API (C.1).

### D3. Turn notes: appended when they change, kept in place

The clock, scratchpad, goal-checklist and manifest notes become **turn notes**: user-role text messages marked with a new private note-kind marker. The documented form is a text block after the tool results; the adapter's serialization of that message must be deterministic. Copies already sent are never rewritten or removed during ordinary operation. Notes are not written to the session store, because the next series starts above them (D2).

| Note | Absent → present | Changed | Cleared or no longer applicable |
|---|---|---|---|
| Clock | Rendered at series start, to the **minute** (today: seconds). | A new copy is appended before the next attempt after a minute change. | Never cleared. |
| Scratchpad (`buildScratchpadNote`) | Appended at the first attempt where it is non-empty. | A new full copy is appended. | An explicit short withdrawal note is appended ("the scratchpad is now empty"); an empty string is never sent. |
| Goal checklist (`injectGoalRubricNote`) | Appended at the first attempt where a goal with a checklist is active. | A new full copy is appended. | An explicit withdrawal note is appended when the goal ends or loses its checklist. |
| Manifest (`injectManifestNote`) | Appended at the **first eligible attempt**: the compressed manifest is on and the request is not goal-narrowed. Goal narrowing (ADR-088 layer 1) still suppresses it. | Not re-sent: a mid-turn load is reported by the `ToolSearch` result. | No withdrawal: the only later ineligible request is the graceful stop, which sends no tools at all. |

Further rules:
- The wording of the minute-resolution clock and of the withdrawal notes is product prompt text, authored by `prometheus-prompt-engineer`.
- If the previous assistant turn holds a server tool call with no result yet, the note goes into the next user message instead (*Change tools or instructions*, "Your user's words … in a tool loop"). Applicability to native web search: 🔶 Inferred.
- **Marker:** `providers.Message.Volatile` and its helpers (`withoutVolatileNotes`, `consolidateVolatileNotes`) are deleted, not shimmed. Every reader moves to the new marker: `pkg/providers/anthropic/cache_marks.go::markCache` (D10), `pkg/providers/anthropic/provider.go::currentLoopLacksThinkingBlocks` (D8), `pkg/providers/bedrock/provider_bedrock.go::currentLoopHasToolCall` and `pkg/agent/window_normalize.go::normalizeWindowMessages`. A note is never treated as a real user message.
- **Relief (fixes MAJ-005):** turn notes have no archive address, so `mapWindowMessages` gives them `-1` and `slideOldest` refuses to cut across them. At a relief boundary, the turn first removes **only** its turn-note messages, runs relief, then appends one fresh copy of each applicable note at the end. Steering messages and continuation controls are not notes and stay protected (`protectWindowControls`, `protectedWindowMessage`). Relief is already a boundary, so no extra reasoning is lost.
- **Budget:** turn notes count against the mid-turn budget like any message. Growth is bounded: at most one clock copy a minute, plus one copy per scratchpad or goal change. When the budget is exceeded, relief fires and collapses the notes to one copy each.

### D4. Fixed instructions per series (answers A1)

A1 answer: **option A.** The **instruction content** is rendered once at series start and reused byte for byte for every attempt of the series, **including after a boundary**. It consists of:
- the static prompt;
- the dynamic-context lines;
- the active skills;
- the workspace-instructions note;
- the web-rendering note.

The **history projections** (the breadcrumb and the relief notice) change only at a declared relief boundary. Site-2 and Site-3 rebuilds reuse the frozen instruction content and re-render only the projections and the window. An `AGENT.md` edit made during a turn takes effect on the next turn.

The tool list is not frozen. A change in tool membership is a boundary (D6). Founder decision Q3: accept it, log it, count it, and do not use the Anthropic beta for now.

Observation for epic #2079, not decided here: the documentation advises sending files other people can edit (`AGENTS.md`, `CLAUDE.md`) only in a `tool_result`, never in `system` (*Change tools or instructions*, "Text that other people can edit"). Omnipus puts them in `system` (C2). That is a prompt-injection design question for a later ADR.

### D5. One authoritative admitted reply (answers A2, fixes MAJ-002, OBS-001)

A2 answer: **option A.**

| Rule | Detail |
|---|---|
| Authority | The Anthropic adapter returns a reply's content as an ordered list of blocks. **Admission** (`recordToolCalls`, the final-answer path in `pkg/agent/loop_run_turn_iterations.go`, and the continuation path) turns it once into the **admitted ordered block list**, which is the single authority for replay. `Content`, `ToolCalls` and `ThinkingBlocks` are views derived at admission. The message is not edited afterwards; any replacement goes through admission again. |
| Admission edits | Redaction replaces the replayed tool arguments; over-size elision does too. If **any** block of the reply is changed by admission, **none** of that reply's thinking is replayable. Thinking before the edit cannot be kept either, because the documentation's secret rule says to drop thinking after the first appearance, and a model may have reasoned about the secret before the call. This is the simplest safe rule and it is rare. Redacted or oversized arguments are never kept to save a signature. |
| Run validity | The reply's blocks are never sent, so the next reply's first block was produced without them. The run stays unbroken; no generation change is needed. |
| Storage | The ordered list is private and in-memory only (`json:"-"`), turn-local, and not added to the disk codec. Within-turn scope means a message rebuilt from the archive is never replayed. The persisted `thinking_blocks` member stays as it is (no replay reader in this phase; the cross-turn follow-up decides). |
| Old serializer | The flat "thinking first" replay in `buildParams` is **deleted**. A message without an admitted list is sent as text and tool calls only. |
| Public surface | Unchanged: the gateway and SPA receive the same chat projections. |

### D6. One check on every final attempt (fixes MAJ-001, MAJ-006)

**Where.** In `pkg/agent/loop_run_turn_attempt.go::runProviderAttempt`, right after `prepareAttemptRequest`, before the provider is called. Every path reaches this point: the plain call, every fallback candidate, and every `callWithEffort` resend (`pkg/agent/loop_run_turn.go::callProviderOnce` calls `runProviderAttempt` in all three branches). What is checked is the finalized attempt: candidate preparation done, PDFs presented with fresh access checks, images fitted. Authorized attachment bytes are never frozen to keep a signature.

**Baseline.** The finalized attempt that produced the newest replayable reply of the current generation. That attempt is stored when the reply is admitted. Within a generation, each producing attempt extends the one before it, because anything else raises the generation. So comparing with the newest one covers every eligible block. A failed attempt that produced no reply is never a baseline.

**Comparison.** The `system` content is byte-identical. The tools are compared as a name-keyed set of full definitions. The baseline's messages are an exact prefix of this attempt's messages, compared after stripping ineligible reasoning.

**Result.**

| Situation | Action | Log |
|---|---|---|
| Append-only | Send eligible reasoning. | Debug count only. |
| Difference, with a **declared** cause since the baseline: `relief`, `recall`, `rebuild`, `media_strip`, `continuation_strip`, `graceful_stop`, `binding_rejected` (D7), `reasoning_left_out` (D8), each raised by its own call site; or `tools` (membership changed) and `attachments` (only media or document parts differ), which the check classifies itself | Raise the generation, strip, send. | One `warn` line: cause, series, iteration, first differing index and role. Counted per cause. |
| Difference with **no declared cause** (for example a changed tool description or a re-rendered `system`) | Raise the generation, strip, send. Production stays safe. | One `error` line, cause `undeclared`, counted. Tests fail on any undeclared event (T3). |

Logs never carry prompt text, signatures, tool arguments or raw provider bodies.

The adapter turns the checked messages into the request body deterministically: the same messages give the same body, apart from fields the API ignores. The strict fake (T1) checks the real HTTP body, not the agent's messages.

### D7. A binding refusal goes to the configured fallback (founder decision Q2; replaces the first D7)

| Step | Behaviour |
|---|---|
| Setting | Native requests to preserved-thinking models set `prefix_mismatch_behavior: "error"` explicitly under the beta. |
| Classification | The provider returns a typed binding error for an `invalid_request_error` 400 whose message says the block "is bound to a different conversation". A test built on the captured live bodies pins this discriminator. The error is never an effort rejection: `pkg/agent/effort_request.go::callWithEffort` neither resends it nor caches it. The hotfix fix round owns the effort-resend part (dependency). |
| Eligibility | In the agent's per-candidate run function, the typed error raises the generation (cause `binding_rejected`) before control returns to the chain. Every later attempt, the next candidate included, sends no earlier reasoning. |
| Fallback | The existing chain moves to the next configured candidate (`26ce72189`: a 400 is retriable, with no cooldown). The existing fallback success path, `pkg/agent/fallback_note.go::queueProviderFallbackNote`, emits the `provider_fallback` frame and the persisted note line, rendered by `src/components/chat/ProviderFallbackNoteLine.tsx`. It stays visible after a reload. No new recovery path exists. |
| All candidates refuse, or no fallback is configured | The existing visible `provider_request_rejected` outcome. Because the generation was raised, the user's next message starts clean. |
| Cancellation | Unchanged: Stop during the fallback ends the turn as today. |
| No duplicates | A binding 400 rejects the request before any output, so no partial text and no tool call exist to duplicate. 🔶 Inferred (high): an HTTP status error arrives before any stream event. |
| Next iteration | Starts again from the primary (no cooldown on a format rejection), with the raised generation. |

### D8. Continuation guard and provider-side leave-outs (fixes MAJ-004)

| Rule | Detail |
|---|---|
| Guard for preserved-thinking destinations | `currentLoopLacksThinkingBlocks` withholds the thinking setting only when the **latest** assistant tool-call message, the open tool call, carries no replayable thinking. Earlier tool calls left out by a boundary or by admission are a documented front-run omission (C.1) and do not count. The setting is therefore withheld on at most the first request after a boundary or an admission edit. Fresh thinking produced from then on is replayed. |
| Guard for other Claude models | Unchanged (not bound; existing behaviour). |
| Provider leave-outs are reported | When the adapter leaves out replayable reasoning on its own (thinking off, budget or withheld; the hotfix's request-validity rule), it reports a count through the existing per-request report option (`pkg/providers/effortdialect/encode.go::Report`, `::ReportOptionKey`, `Sent`, already filled by the Anthropic adapter). The agent records cause `reasoning_left_out` and raises the generation, so blocks left out once are never sent again ("once out, keep out"). |
| Tests | Two or more continuations after a boundary, with an explicit positive effort and with provider-default effort. |

### D9. Reasoning carriers and model transitions (fixes MAJ-009; founder decision Q4)

| Carrier (route) | Field | Signed? | This ADR | Guarantee claimed |
|---|---|---|---|---|
| Native Anthropic thinking (`pkg/providers/anthropic`) | admitted ordered list (D5), view `ThinkingBlocks` | Yes | Eligibility (D2), check (D6), `"error"` (D7) | Yes, after T1 to T3 and U1 to U9 pass |
| OpenRouter reasoning details (`pkg/providers/common/common.go`, set only by `SerializeOpenRouterMessages`) | `ReasoningDetails` | Opaque, possibly signed | Same eligibility stamp and strip, applied uniformly | **No**, until U11 passes (founder Q4) |
| OpenAI-compatible reasoning text | `ReasoningContent` | No | Unchanged | Not applicable |
| Gemini thought signatures | `ToolCall.ThoughtSignature` | Provider-specific | Unchanged, out of scope | Not claimed |
| Amazon Bedrock (`pkg/providers/bedrock`) | none: `parseResponse` and `buildAssistantContent` keep only text and tool calls | — | Unchanged | Not applicable (nothing replayed) |

| Transition within a series | Rule |
|---|---|
| Primary → fallback (a different Claude model) | Eligible reasoning is sent unchanged; the API drops blocks the fallback cannot read, with no error (C.1). A model change is **not** a boundary. |
| Fallback → primary (next iteration) | Eligible reasoning of both models is sent unchanged. The primary reads its own blocks and those it can read, and the API drops the rest. |
| Primary → a fallback on another route (OpenRouter, OpenAI-compatible, Bedrock) | Each route serializes only its own carrier; a native signature is never translated to another route, or the reverse. |
| Primary → a non-thinking fallback | Its reply has no reasoning; the primary's reasoning stays eligible. |
| Any → a model reached with thinking off or a budget | The provider leave-out rule (D8) applies and is recorded. |
| Different attachment presentation per candidate | The check sees an `attachments` difference, which is a boundary. This is conservative and rare. |
| Same model with a different account (multi-key) | The API drops blocks from another account with no error (C.1); it is not a boundary. |

### D10. Cache breakpoint (fixes MIN-001)

`markCache` now places the tail breakpoint on the **last block of the request** where no tool call is pending. The old exception that skipped a trailing volatile or clock note is deleted, because notes are now stable and form part of the next request's prefix. The tools and system breakpoints are unchanged (three breakpoints in total). No promise is made that cache reads grow on every call. A cache hit needs:
- a request above the model's minimum cacheable length;
- a cache entry still alive (5 minutes on the tail);
- the same model and route;
- no boundary in between.

A unit test proves where the breakpoint goes; live savings are measured only in approved runs (U9).

### D11. Compaction and other history rewriting

| Rewrite | Rule | Reasoning kept |
|---|---|---|
| Whole-turn eviction before a turn | Before the series starts; nothing to strip. | Unchanged |
| Mid-turn relief, recall splice, Site-2 and Site-3 rebuilds, media strip, continuation strip, graceful stop, tool-set change, attachment change, binding refusal, provider leave-out | A declared boundary (D6). The generation rises; reasoning admitted before it is never sent again; reasoning admitted after it is replayed. | Lost once at that point |
| Admission edit (redaction, elision) | That reply's thinking is not replayable (D5); not a boundary. | That reply only |
| A future summarizing compaction | Must be a declared boundary: the summary plus the new turn, with no earlier reasoning sent. | Lost at that point |

Product behaviour of relief, recall, truncation and goal narrowing is unchanged. These ADRs keep their decisions; each of their rewrites becomes a declared boundary:
- the ADR titled "Context overflow — the sliding window extended mid-turn, tool results emptied with a recall mark, and a per-result cap at the door";
- "Truncation is an outcome, not a silence";
- "Work-first goal flow: instant activation, agent-authored goal record, forced two-door first move, steering instead of confirmation, keeper repairs".

### D12. What happens to the hotfix

| Hotfix rule | After this ADR |
|---|---|
| `withoutEarlierTurnThinking`, `currentLoopStart` | **Deleted.** Replaced by D2's series-start rule. |
| `drop_block` in `bindReplayedThinking` | **Replaced** by explicit `"error"` (D7). |
| Thinking off, budget or withheld: leave out the loop's thinking | **Stays**, and its count is reported to the agent (D8). |
| `preservedThinkingModels`, `nativeEndpoint`, the beta header | **Stay.** |
| 400 → configured fallback (`26ce72189`) | **Stays.** D7 builds on it. |
| The leave-out and drop log lines | Stay at `warn` level with the review fixes; after this ADR any API-side drop or refusal is a defect signal. |

### D13. Size, route and measurement

This is a feature-size change (root `CLAUDE.md`, "Change sizes and the review gate"). It runs as spec, RED, GREEN and CHECK, then the 5-reviewer gate, then hands-on UAT on the exact candidate commit (it touches `pkg/agent`). One backend owner holds `pkg/agent` and `pkg/providers`; there is no frontend code change, because the fallback line already exists.

The implementation adds counters, from which the cross-turn decision (Q1) is later taken:
- boundaries per turn, by cause;
- undeclared events;
- replayed and left-out blocks per request;
- binding refusals and fallbacks.

## Test strategy

### T1. A strict fake of the API check (answers A3)

A3 answer: **option A**, a test-support package `pkg/providers/anthropic/anthropictest`. It is an ordinary Go package imported only by `_test.go` files, following the precedent of `pkg/agent/testutil`, whose header says it "is intentionally not a _test.go file so it can be imported from any _test.go". No production package may import it, and reviewers check that.

It is an HTTP fake of the Messages API. It works from the documented rules (C.1), never from Omnipus code:

| Rule | Fake behaviour |
|---|---|
| Record per minted block | A digest of the canonical `system`, the tools (a name-keyed set of full definitions, skipping unreferenced `defer_loading` tools), every earlier message, earlier content in the same message, the previous thinking block, the model and the account. |
| Replay | Recompute the digest. In `"error"` mode a mismatch returns a 400, `invalid_request_error`, saying "is bound to a different conversation" and naming the path. In `"drop_block"` mode the block is dropped with an `input_transformations` entry. |
| Run | Kept blocks must be an unbroken run; blocks with no block between them in a turn are checked together. A block re-sent after being left out fails. |
| Model and account | A block from a model or account that cannot read it is dropped silently, with no error (C.1). |
| Ignored | Parameters, key order, `cache_control`, a string versus a single text block. |
| Validity | `block_binding` without the beta, or with thinking off, is a 400. Changed thinking text is its own 400. |
| Accounting | Every minted block gets an id, and every request records the ids it received. This gives the independent retention oracle for T3. |

**Instrument checks.**
- An honest append-only replay yields no error and no drop.
- Each known edit is caught: an edited first message, a gap, a reorder, a changed text before a block, a changed tool description, an added tool, a removed note, and a re-sent left-out block.
- Each rule has a mutation probe: switch the rule off in the fake and show that the named test fails.

### T2. Red before green (corrected)

The saved narrow failing run on the **pre-change production code** is the RED evidence: the command, its exit code and the failing assertion. The fake in `"error"` mode must reproduce both live failures of C.2. A tests-only commit is not RED evidence by itself, and the candidate CI run is not the route for pre-change proof.

### T3. Agent-level scenarios with an independent oracle (fixes MAJ-006)

Each scenario **declares its expected boundaries** (cause and attempt number) from its own script, never from the guard's log. The fake's records then give the oracle:

| Assertion | Pass when |
|---|---|
| Retention | Every block minted after the latest expected boundary is present, in order, in every later request of the turn. |
| Keep-out | No block minted before an expected boundary appears after it. |
| Boundary list | The observed boundary causes equal the expected list exactly; the `undeclared` count is zero. |
| Body | The captured HTTP bodies, not the agent's message lists, satisfy all of the above. |

| Scenario | Expected |
|---|---|
| 6-step loop, controlled clock crossing 2 minutes, scratchpad: absent → set → changed → cleared | No boundary; 2 extra clock copies; 3 scratchpad messages (set, changed, withdrawal); all reasoning retained |
| Goal-narrowed first request, then full tools | Manifest absent on request 1, appended on the first eligible request; boundary `tools` on the widening |
| Interleaved reply (text, thinking, tool call, thinking, tool call) and parallel tool calls | Replayed in received order |
| Admission edit: thinking → redacted tool call → thinking; and an over-size argument | That reply sends no thinking; earlier and later replies are retained; no undeclared event |
| `ToolSearch` load at step 2, then 2 or more steps, with explicit positive effort and with provider-default effort | One `tools` boundary; thinking setting withheld at most once; fresh reasoning retained on both later steps |
| Relief shrinking history from 100 entries to 20, with a pending steering message | One `relief` boundary; notes reseeded once each; steering still delivered once; the next fresh block replayed immediately |
| Recall, media strip, continuation, Site-3 rebuild, graceful stop | One boundary each, with the named cause |
| PDF: access revoked between attempts; a newer PDF displaces an older one; fallback presents it as text | `attachments` boundary; the revoked bytes are never sent |
| Two different replies reusing one tool-call id | Eligibility follows each message, not the id |
| `AGENT.md` edited by a tool mid-turn | No change within the series; new text on the next turn |
| Binding 400 from the primary, then the fallback answers | `binding_rejected`; the fallback answers; the frame and persisted note appear; the next iteration returns to the primary with no stale reasoning; no duplicated text or tool call |
| Binding 400 on every candidate; and no fallback configured | `provider_request_rejected` shown; the next turn is clean |
| Primary → fallback → primary across a different Claude model | No boundary; the fake drops unreadable blocks silently; the primary's blocks are retained |
| Two concurrent sessions | Independent generations and counters |
| Non-Anthropic route through `pkg/agent/testutil/scenario_provider.go::ScenarioProvider` | Same note placement; no signed carrier sent |
| Cache-marker unit test | The tail breakpoint is on the last block with no pending tool call; notes are not skipped |

**Mutants that must fail:**
- an always-strip implementation;
- a per-request system timestamp;
- removing the admission rule;
- reordering stored blocks;
- re-sending a left-out block;
- the guard scanning all tool calls instead of the open one;
- logging an undeclared change as declared.

### T4. Hands-on UAT rows (real Anthropic, exact candidate commit)

Paid runs need the founder's approval for that run. Rows U1 to U9 run on `claude-sonnet-5-5` and `claude-opus-5-5`, with the beta header present.

**Evidence for retention:**
- the adapter's per-request count of sent thinking blocks, compared with the count of blocks returned by earlier responses (response accounting, independent of the guard);
- plus "no boundary line" and "no fallback line".

| Row | Steps | Pass when |
|---|---|---|
| U1 | One turn of 6 or more tool steps, explicit effort | Every step sends all thinking returned by the earlier steps; zero boundaries; zero fallback lines |
| U2 | Three turns with tools | Each turn's first request sends no earlier-turn thinking (intentional); within each turn, as U1 |
| U3 | One controlled `ToolSearch` load, then 2 or more steps | Exactly one `tools` boundary; both later steps send the fresh thinking |
| U4 | A tool loop longer than 2 minutes | Clock copies equal the observed minute crossings plus one; no boundary (automated with a controlled clock in T3) |
| U5 | Steering message during a tool loop | Delivered exactly once; no boundary; earlier thinking still sent |
| U6 | Graceful Stop, then, separately, a second (forced) Stop | Graceful: a final summary with no tool executed afterwards and one `graceful_stop` boundary. Forced: the turn ends stopped. |
| U7 | Small budget fixture firing exactly one relief | One relief, history shrinks, a pending steering message survives, and fresh thinking is sent on the next 2 steps |
| U8 | Restart between two turns | The next turn completes; its first request sends no earlier-turn thinking. Interrupted-turn recovery does not exist and is not tested. |
| U9 | Steps under 5 minutes apart, above the minimum cacheable length, no boundary | `cache_read` above zero on steps 2 and later; no monotonic-growth claim |
| U10 | Non-Anthropic regression | Automated with the scripted provider (T3). A paid route runs only with the founder's run-specific approval receipt; DeepSeek needs explicit consent. |
| U11 | OpenRouter acceptance (founder Q4), paid, approved separately | (a) On OpenRouter-routed Claude Sonnet 5.5, a 6-step tool turn sends each step's `reasoning_details` back on later steps, with zero errors. (b) Transitions native → OpenRouter → native complete with no error. (c) A separate scripted probe, outside the product, sends one captured conversation twice: verbatim (success), then with `system` changed (a binding 400 or a reported drop). If (c) shows no check, the OpenRouter guarantee is recorded as "not applicable", not as passed. Until U11 passes, no document claims OpenRouter coverage. |
| U12 | Visible fallback: a UAT instance whose provider `anthropic` points at the strict fake in always-refuse mode, with a configured fallback | The live chat shows "Answered by the Fallback model …"; it is still there after a reload; with no fallback, the rejected-request message shows; Stop during the fallback works |

Stable rows become automated end-to-end tests over time (root `CLAUDE.md`, "Hands-on pipeline").

## Hard constraints and affected documents

| Constraint (root `CLAUDE.md`) | How it is met |
|---|---|
| #1 single binary, #2 pure Go | No new dependency; the existing Anthropic SDK carries the beta. |
| #3 footprint | Per turn: one baseline snapshot (references to the request's messages), stamps, counters, and at most a few note copies. |
| #8 contract-first | No byte crossing the gateway or SPA boundary changes. The fallback frame and note already exist (`contracts/components/schemas/ProviderFallbackFrame.yaml`). New fields are private (`json:"-"`) and stay out of the disk codec. |
| Size budgets | `pkg/agent/context.go` (2,128 lines) and `pkg/agent/loop_run_turn.go` (1,767) receive nothing new; new logic goes in new files. |
| Retired surfaces | None touched; `Volatile` is deleted outright. |

| Document | Change (documentation TODOs) |
|---|---|
| `docs/operations/observability.md`, "Request layout" (user-facing) | Notes are added once and kept for the turn; instructions are fixed per turn; earlier turns' reasoning is not sent; boundary causes and log levels; the `undeclared` error line; the counters. |
| `docs/providers-and-models.md` and `docs/troubleshooting.md` (user-facing; the hotfix already edits them) | Add that a refused reasoning replay follows the same fallback path. The user sees "Answered by the Fallback model (X) because Y was unavailable." live and after a reload, or the rejected-request message when no fallback answers. The turn then continues without the earlier reasoning. |
| `docs/internal/specs/prompt-caching-spec.md`, User Story 3 | Amendment: turn notes are appended and kept, and the tail breakpoint moves (D10). |
| ADR "Context overflow — the sliding window extended mid-turn, …" | Dated amendment: relief and recall are declared boundaries; turn notes are reseeded at relief. |
| ADR-071 "Tool manifest tier redesign" | Dated amendment: the manifest is appended at the first eligible attempt only. |
| `pkg/agent/workspace_instructions.go::injectWorkspaceInstructions` comment | Corrected (stale, see "Accidental findings"). |
| `docs/internal/architecture/AS-IS-architecture.md` | Request assembly updated after landing. |

## Consequences

**Positive**

- Within a turn, reasoning survives every step except a declared boundary.
- Every attempt is checked in its final form.
- Undeclared rewrites fail tests and log at `error` level in production.
- Refusals become visible fallbacks, as the founder ruled.
- Fewer cache misses within a turn (measured, not promised).

**Negative**

- Each boundary still loses the reasoning before it. A `ToolSearch` load early in a turn is common in compressed mode (founder accepted, Q3).
- A redacted or over-size reply loses its own reasoning.
- An `AGENT.md` edit during a turn waits for the next turn.
- Earlier-turn reasoning stays lost (Q1).
- With no fallback configured, a binding defect fails that turn visibly.
- Size: estimated 800 to 1,200 production lines plus tests (🔶 Inferred from the decisions above).

**Neutral**

- Bedrock unchanged.
- Product behaviour of relief, recall, truncation and goals unchanged.
- No UI code change.

## Alternatives considered

| Option | Why rejected |
|---|---|
| Keep the hotfix's `drop_block` | The documentation says not to use it on every conversation to hide errors; the founder chose `"error"` (Q2). |
| Same-provider strip-and-retry after a refusal (first D7) | Bypasses the configured fallback and its visible line; the founder ruled it out (grill MAJ-008). |
| A message-index floor | Cannot survive a shrinking history (grill MAJ-003). |
| Check against the previous request | The API checks against the producing request (C.1). |
| Remove reasoning per destination model | The API drops unreadable blocks itself, without an error; removing them makes the loss permanent (C.1). |
| Persist notes or the ordered blocks | Not needed within one turn; grows history. |
| `clear_at` system messages, the `tool_addition` beta | Anthropic-only betas; the founder deferred them (Q3). |
| Enumerate rewrite sites only, with no central check | A missed site becomes a refusal. Declared causes plus one central check that flags anything undeclared covers both. |

## Accidental findings (for team-lead; not fixed here)

| Finding | Evidence | Certainty |
|---|---|---|
| Every 400 or 422 on a request carrying effort is treated as an effort rejection, resent without effort, and possibly cached for the life of the process. The live binding 400s were logged this way. The hotfix fix round reportedly addresses it. | `pkg/agent/effort_request.go::isEffortRejection`, `::callWithEffort`; log lines 1174443 and 1174456 | ✅ Verified (base code); fix round ❓ Unknown |
| After `26ce72189`, a fallback caused by a rejected request is labelled `unavailable_code: rate_limited` on the wire, because `fallbackUnavailableCode` maps every other error to that code. The chat sentence says "was unavailable". If the founder wants it named, the contract shape is a new enum value `request_rejected` on `ProviderFallbackFrame.unavailable_code`, with the note text "… because Y rejected the request." That is backend-lead's contract edit, belonging to the hotfix round. | `pkg/agent/fallback_note.go::fallbackUnavailableCode` (identical at `b2ce84cfe`), `::fallbackNoteText`; `contracts/components/schemas/ProviderFallbackFrame.yaml` | ✅ Verified |
| The "Call-order contract" comment on `injectWorkspaceInstructions` says the manifest note goes in at index 1; it is now appended at the end. | `pkg/agent/workspace_instructions.go`, `pkg/agent/tool_manifest.go::injectManifestNote` | ✅ Verified |

## Founder decisions (2026-12-04; no questions open)

| Question | Decision | Where applied |
|---|---|---|
| Q1 scope | Within one turn only; measure retention, boundary frequency and cost first | D1, D13 |
| Q2 refusal behaviour | `"error"`, then the configured fallback with the visible chat line; replay eligibility is updated | D7 |
| Q3 tool-set changes | Accept the boundary, log and count it; no Anthropic beta now | D4, D6 |
| Q4 OpenRouter | Claim coverage only after a real signed-replay and transition test, paid and approved separately | D9, U11 |
| Standing rule | Every provider 400 that is not a refusal, overflow or Stop goes to the configured fallback with the chat line | D7 (dependency `26ce72189`) |

## Review resolution (grill `96abad482`)

| Finding | Resolution |
|---|---|
| MAJ-001 | D6 (check on each final attempt in `runProviderAttempt`; fresh PDF access kept); T3 PDF row |
| MAJ-002 | D5 admission rule; correction 3; T3 admission row |
| MAJ-003 | D2 stamp and generation; T3 shrink row |
| MAJ-004 | D8 guard on the open tool call, and leave-out reporting; T3 effort rows |
| MAJ-005 | D3 relief reseed, notes-only removal, budget |
| MAJ-006 | D6 declared versus undeclared; T3 independent oracle and mutants |
| MAJ-007 | D3 lifecycle table |
| MAJ-008 | D7, founder Q2 |
| MAJ-009 | D9 carrier and transition tables; U11 |
| MIN-001 | D10; U9 |
| MIN-002 | U10 |
| OBS-001 | D5 single authority; old serializer deleted |
| A1, A2, A3 | D4, D5, T1 |

## Evidence

| Claim | Evidence | Certainty |
|---|---|---|
| API rules in C.1 | WebFetch of *Prefix checks* (2026-12-03 and 2026-12-04), *Change tools or instructions* and *Preserved thinking* (2026-12-04) | Verified |
| Binding 400 text | grep of the live log: 12 × "bound to a different conversation", `invalid_request_error` | Verified |
| Attempts prepared below `callProviderOnce`; every path reaches `runProviderAttempt` | `pkg/agent/loop_run_turn_attempt.go::runProviderAttempt`, `::prepareAttemptRequest`; grep shows 3 calls in `loop_run_turn.go::callProviderOnce` | Verified |
| Admission redacts and elides before storage | `pkg/agent/loop_run_turn_response.go::recordToolCalls` | Verified |
| Unarchived messages block `slideOldest` | `pkg/agent/window_relief.go::slideOldest` (`lines[i] < 0` → false), `pkg/agent/window_groups.go::mapWindowMessages` | Verified |
| Guard and hotfix interaction | `git show b2ce84cfe:pkg/providers/anthropic/provider.go` (`applyEffort`, `currentLoopLacksThinkingBlocks`) and `thinking_binding.go::bindReplayedThinking` | Verified |
| Fallback path and visible line | `pkg/agent/fallback_note.go::queueProviderFallbackNote`, `src/components/chat/ProviderFallbackNoteLine.tsx`, commit `26ce72189` message | Verified (source); browser behaviour Unknown until U12 |
| Carriers | `pkg/providers/common/common.go` (`ReasoningDetails` set only by `SerializeOpenRouterMessages`), `pkg/session/model_payload.go`, `pkg/providers/bedrock/provider_bedrock.go` | Verified |
| Cache breakpoint rule | `pkg/providers/anthropic/cache_marks.go::markCache` | Verified |
| Test-support precedent | `pkg/agent/testutil/scenario_provider.go` header; grep found no non-test importer of `pkg/agent/testutil` | Verified |
| Epic | `gh issue view 2079`: OPEN, "Epic: Anthropic reasoning replay and prompt caching (reliable long agent turns)" | Verified |
| No in-process turn recovery | grep for `func .*recover[A-Za-z]*Turn` and `func .*[Rr]esume[A-Za-z]*Turn` in `pkg`: no match | Verified (by search) |
