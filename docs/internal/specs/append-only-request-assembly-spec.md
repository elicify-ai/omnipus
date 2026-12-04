# Feature Specification: Append-only request assembly (keep Claude's reasoning within a turn)

**Created**: 2026-12-04
**Status**: Draft (grill round 1 fixed; before grill round 2 of 2)
**Epic**: elicify-ai/omnipus#2079, "Epic: Anthropic reasoning replay and prompt caching (reliable long agent turns)" (P1); sub-issues #750, #654, #943, #815, #1323, #1456, and #2081 (out of scope here, see FD-7).
**Input**:
- The corrected ADR `docs/internal/architecture/ADR-20261203-append-only-request-assembly.md` (branch `architect/append-only-request`, commit `8b2f6d7f8`, plus the dated erratum of 2026-12-04 that this fix round adds). Its decisions are D1 to D13.
- The ADR grill report `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/reviews-append-only-adr/grill-adr-96abad482.md`.
- The founder decisions `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/decisions/2026-12-04-founder-append-only-adr-questions.md` and `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/decisions/2026-12-04-founder-1604-V5-and-append-only-spec-r1.md`.
- The spec grill round 1 report on `efc9222d5`: `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/reviews-append-only-adr/grill-spec-r1-efc9222d5.md`. Every finding is answered in "Review resolution (spec grill round 1)" at the end.
- Code read at `release/v0.1.1` `f5fa94e1d` (re-checked in this worktree for the round-1 fixes), plus the hotfix `landing/anthropic-thinking-replay` at `b2ce84cfe`.

**Depends on:** the landed commit of the hotfix fix round on `landing/anthropic-thinking-replay` (refusal classification, the effort-resend error, and the recovered-rejection warning). That round was still in progress when this was written. The implementing lead records the landed SHA here before RED starts, and the test author re-reads those three parts of the landed code before RED. No requirement below may be implemented on a base that lacks it.

**Work-package riders:** none are confirmed. The one candidate rider (the REST `Message` enum that already lacks `model_not_found`) is listed under "Rider proposal for team-lead". Rider selection and ownership need the chief's confirmation before RED (❓ Unknown today).

**Process note:** the plan-spec skill's two confirmation gates (Phase 1 and Phase 5.5) are met by the process, not by this draft. The requirements come from the corrected ADR and the founder decisions. Anything still open would be listed under "Open questions for the founder" (none after this round) or "Ambiguity Warnings", and is settled in the founder interview after grill round 2.

## Founder decisions (recorded exactly; not reopened here)

| ID | Founder answer (verbatim where recorded) | Meaning for this spec |
|---|---|---|
| FD-1 (Q1) | "ok we go with option a for reasoning" | Within one turn only. Measure retention, boundary frequency and cost before any cross-turn work. |
| FD-2 (Q2) | "Error, then fallback" | Explicit error mode. A refusal updates which reasoning may be sent and enters the configured fallback flow, with the existing visible chat line. |
| FD-3 (Q3) | "i accept but check if we have issues about anthropic and caching, combine them into a new p1 epic" | Accept the deliberate boundary at tool-set changes; log and count it; no Anthropic beta now. Epic #2079 created. |
| FD-4 (Q4) | "Real OpenRouter test first" | Claim OpenRouter coverage only after a real signed-replay and transition test, run separately with paid-run approval. |
| FD-5 (standing) | "a provider 400 falls back to the configured fallback with a visible chat line; real-API test on the founder's live app after landing" | Every provider 400 that is not a refusal, overflow or Stop goes to the configured fallback with the chat line. |
| FD-6 (spec grill r1, Q1; was OQ-1) | "Name the rejection." Record: "Correct the internal label. The chat line says '... because <model> rejected the request', live and after reload, including paged history. A small contract change." | A new `request_rejected` value in every fallback carrier (live frame, replay frame, REST history message). The chat line reads "Answered by the Fallback model (X) because Y rejected the request." live, after reload and in paged history. In scope: contract, backend, frontend, docs, UAT row U12b (mandatory). See "Contract and data changes". |
| FD-7 (spec grill r1, Q2; was OQ-2) | "Separate issue." Filed as elicify-ai/omnipus#2081, "Decide request placement for workspace instruction files by trust (follow-up from #2079)", a sub-issue of #2079. | Out of scope for this spec. Where instruction files are placed, and how much they are trusted, is decided in #2081 (architect design plus security review). This spec only keeps them fixed for the length of a turn (FR-008). |
| FD-8 (spec grill r1, Q3) | "Accept the extra loss." Record: "It is a counted, logged boundary; the spec and its tests are corrected to say so." Grill option text: "Accept the validity-first omission as an explicit, counted boundary in these cases; correct the promise and tests accordingly." The grill also states that neither option permits keeping unredacted arguments, hiding the loss, or bypassing the configured fallback. | With an explicit effort, when the reply holding the open tool call has no reasoning that may be sent because admission redacted or shortened its tool call, the request leaves out all earlier reasoning of the turn. That is one `reasoning_left_out` boundary: counted and logged, never hidden. No unredacted arguments are kept, and the configured fallback stays. The same mechanism already applies under ADR D8 when that reply came from a model with no native reasoning (for example a fallback on another route); the spec now states both cases plainly. US-5, US-7, S-20, S-41 and FR-031. |

## Open questions for the founder

None after grill round 1. The two earlier questions were answered (FD-6, FD-7), and the conflict the grill found in the admission rule was answered too (FD-8). The one remaining choice is a work-package rider, which is team-lead's and the chief's to make, not the founder's.

### Rider proposal for team-lead (not a founder question)

**Context.** The REST history `Message` schema (`contracts/components/schemas/Message.yaml`, `unavailable_code`) allows only `rate_limited` and `model_retired`, while the live and replay fallback schemas also allow `model_not_found`. The history projection validates that enum, and a value that fails it becomes the malformed-item placeholder (`pkg/gateway/history_page_prepare.go::historyProviderFallbackProfile`, comment "whatever fails it degrades through the D4 malformed-item placeholder"). So a model-not-found fallback line can turn into a placeholder in paged history. That is an existing defect, found by the grill, not caused by this feature. FD-6 edits the same enum line.

| Option | Meaning |
|---|---|
| **A (recommended)** | Ride along: add `model_not_found` in the same edit as `request_rejected`, with one extra row in the history test (test 34). Same file, same tests, about one line. |
| B | Leave it out of this package; team-lead proposes an issue to the founder (memory rule: align before filing). |

Recommendation: **A**, because the change sits on the line FD-6 already edits and the line otherwise disappears from history (real functionality lost). Until the chief confirms, test 34 covers `request_rejected` only, and the `model_not_found` row is marked "[rider]".

---

## Available Reference Patterns

`docs/reference/go-implementation/00-overview.md` is not in this tree. No reference pattern applies.

## Existing Codebase Context

GitNexus MCP tools were unavailable in this session. The tables come from Read and grep at `f5fa94e1d` and from `git show` of the hotfix at `b2ce84cfe`. Every impact entry is **Inferred** from a caller search, not from a GitNexus impact run. The implementing lead re-runs a GitNexus impact analysis before editing.

### Symbols involved

| Symbol | Role | What it does today |
|---|---|---|
| `pkg/agent/loop_run_turn.go::prepareCallMessages` | modifies | Removes and rebuilds the request-only notes, re-reads workspace instructions, and injects notes on every request. |
| `pkg/agent/prompt_cache_tail.go::buildVolatileContext`, `::appendVolatileNote`, `::withoutVolatileNotes`, `::consolidateVolatileNotes` | deletes / replaces | Build and strip the request-only note. |
| `pkg/agent/loop_run_turn_attempt.go::runProviderAttempt`, `::prepareAttemptRequest` | extends | One attempt per candidate; per-candidate media and PDF preparation. This is where the final check goes. |
| `pkg/agent/loop_run_turn.go::callProviderOnce` | calls | Single, fallback-chain and effort-resend paths, all reaching `runProviderAttempt`. |
| `pkg/agent/loop_run_turn_response.go::recordToolCalls`; the final-answer path in `pkg/agent/loop_run_turn_iterations.go` | modifies | Admission of replies: redaction, elision, `ThinkingBlocks` copy. |
| `pkg/agent/workspace_instructions.go::injectWorkspaceInstructions`; `pkg/agent/web_rendering_note.go::injectWebRenderingNote`; `pkg/agent/context.go::BuildMessagesForSession` | modifies | Instruction content rendering. |
| `pkg/agent/window_relief.go::slideOldest`; `pkg/agent/window_groups.go::mapWindowMessages`, `::protectedWindowMessage`, `::sameArchiveIdentity` | calls / constrains | Relief stops at messages with no archive address; protected controls. |
| `pkg/agent/recall_injection.go::spliceRecallSpan`; `pkg/agent/media_downgrade.go::stripRejectedImageMedia`; `pkg/agent/loop_truncation.go::stripContinuationChain`; `pkg/agent/turn_exit.go::interruptHintMessage` | extends | Rewrite sites that declare boundaries. |
| `pkg/agent/effort_request.go::isEffortRejection`, `::callWithEffort` | calls (hotfix-owned) | Effort resend; must not swallow a binding refusal. |
| `pkg/agent/fallback_note.go::queueProviderFallbackNote`, `::fallbackUnavailableCode`, `::fallbackNoteText` | modifies (FD-6) | The fallback frame and saved note. `fallbackUnavailableCode` maps every error that is not bad-model or retired-model to `rate_limited`; `fallbackNoteText` builds the saved sentence (verified at `b2ce84cfe`). |
| `pkg/agent/goal_loop_forcing.go::goalTurnRecordState`, `::evaluateGoalForcing`; `pkg/agent/goal_compile_llm.go::buildGoalRubricInjectionNote`, `::injectGoalRubricNote` | calls / modifies | The goal-authoring rubric: holds while the session's active goal has no criteria yet (`len(g.Criteria) == 0`). |
| `pkg/agent/pdf_present.go::fitPDFRequestBytes`; `pkg/providers/pdf_wire.go::SerializedRequestBytes` | constrains | Builds a request body only to measure its size; never sent. Must not count as a send. |
| `pkg/gateway/history_page_prepare.go::historyWireMessage`, `::validateHistorySourceFrame`, `::historyProviderFallbackProfile` | calls (validated against regenerated types) | Paged history validates the saved fallback note against the generated `Message` schema; a failure becomes the malformed-item placeholder. |
| `src/lib/ws.ts::parseFrameSafe`; `src/lib/api/sessions.ts` (history projection of `providerFallbackNote`) | calls (validated against regenerated types) | Live and replayed frames are validated with the generated Zod schemas; paged history is projected from the REST `Message`. |
| `src/components/chat/ErrorDetailDisclosure.tsx`; `src/lib/llm-error.ts::getLLMErrorDisplay`; `src/store/chat/slices/frames.ts` (error case) | calls (unchanged) | "Technical details" appear only if Verbose chat was on when the error arrived; replay carries no detail. |
| `pkg/providers/fallback.go::FallbackChain.Execute`; `pkg/providers/types.go::FailoverError.IsRetriable` (hotfix) | calls | A 400 moves to the next candidate. |
| `pkg/providers/anthropic/provider.go::buildParams`, `::parseResponse`, `::applyEffort`, `::currentLoopLacksThinkingBlocks` | modifies | Serialization, block order, continuation guard. |
| `pkg/providers/anthropic/thinking_binding.go` (hotfix) | modifies / deletes | Earlier-turn strip (deleted); `drop_block` (replaced by `error`); leave-out rule (kept, reported). |
| `pkg/providers/anthropic/cache_marks.go::markCache` | modifies | Tail cache breakpoint. |
| `pkg/providers/effortdialect/encode.go::Report`, `::ReportOptionKey`, `Sent` | extends | The per-request report channel from adapter to agent. |
| `pkg/providers/bedrock/provider_bedrock.go::currentLoopHasToolCall` | modifies | Reads the note marker. |
| `pkg/providers/protocoltypes/types.go::Message` | extends | Private fields only (`json:"-"`). |
| `src/components/chat/ProviderFallbackNoteLine.tsx`; `src/components/chat/SystemMessageRows.tsx`; `src/store/chat/slices/provider-frames.ts::handleProviderFrame`, `::assembleFallbackNoteMessage` | calls; `assembleFallbackNoteMessage` modifies (FD-6) | Live and replayed fallback line. The live sentence is assembled in the frontend from the code; the replayed and paged-history sentence is the backend's saved text. |
| `contracts/components/schemas/ProviderFallbackFrame.yaml`, `ProviderFallbackNote.yaml`, `Message.yaml`; the inline copies `ProviderFallbackFrame` and `ProviderFallbackNote` in `contracts/asyncapi.yaml` | modifies (FD-6) | The `unavailable_code` enums of all three carriers. |

### Impact assessment (Inferred)

| Symbol modified | Risk | d=1 dependents | d=2 dependents |
|---|---|---|---|
| `prepareCallMessages` | HIGH (every agent request) | the request iteration conductor (`loop_run_turn_iterations.go`) | every agent turn |
| `runProviderAttempt` | HIGH | `callProviderOnce` (3 call sites) | every model call in a turn |
| `recordToolCalls` | MEDIUM | tool dispatch in `loop_run_turn_response.go` | tool execution, transcript |
| `buildParams` / `parseResponse` | HIGH (every Anthropic call) | the Anthropic `Chat` / `ChatStream` | all Anthropic routes |
| `markCache` | MEDIUM | `buildParams` | cache cost |
| `Message` private fields | MEDIUM | `sameArchiveIdentity`, `mapWindowMessages`, the codec `pkg/session/model_payload.go` | window relief, archive |

HIGH risk is flagged. The implementing lead runs GitNexus `impact` on each before editing and reports the result to team-lead.

### Relevant execution flows

| Flow | Relevance |
|---|---|
| Agent turn: iteration → tool surface → call messages → provider call → response admission → tool dispatch | Every decision applies here. |
| Fallback chain: candidate → attempt → classify → next candidate → fallback note | FD-2 recovery path. |
| Mid-turn relief: budget check → checkpoint → relief → retained window | Boundaries and note reseeding. |
| Gateway → SPA: `provider_fallback` frame live; `replay_provider_fallback` on reload | Visible outcome (frontend). |

### Cluster placement

The feature spans the agent loop (`pkg/agent`), the providers (`pkg/providers`, mostly `anthropic`), the gateway history check (regenerated types only), the contracts and, for the visible outcome, the chat UI (`src/components/chat`, `src/store/chat`, `src/lib`). One backend owner (`backend-lead`) holds both Go areas, the contract edits and the regeneration. One frontend owner (`frontend-lead`) changes the live sentence assembly and owns the frontend tests' production side (root `CLAUDE.md`, "Feature ownership"). The contract lands first; the frontend consumes generated types only.

---

## User Stories & Acceptance Criteria

Actors:
- **User**: a person chatting with an agent in the web chat.
- **Operator**: the person who runs the Omnipus instance and reads its logs.
- **Agent**: the model working through tools.
- **Test author / reviewer**: the person or agent who must be able to detect regressions.

### User Story 1: The agent keeps its reasoning between the steps of one turn (P0)

A user asks an agent on a newer Claude model to do a multi-step job with tools. Today the model loses its reasoning at every step, and before the hotfix the second step was refused outright. With this story, every step of the turn sends the model all the reasoning it produced earlier in the same turn. The model does not restart its thinking, and the turn does not fail.

**Why this priority**: it is the founder's outage. Agents on these models are the main workload.

**Independent Test**: with a strict stand-in for the provider that enforces the documented check, a six-step turn completes, and every request carries every block returned earlier in the turn.

**Acceptance Scenarios**:
1. **Given** an agent on a preserved-thinking model, **When** it runs a turn of six tool steps, **Then** each request carries all reasoning blocks returned by the earlier steps of that turn, in order, and the provider reports no mismatch.
2. **Given** a turn in progress, **When** the user sends a steering message, **Then** the earlier reasoning of the turn is still sent on the next request.
3. **Given** a conversation with earlier turns that produced reasoning, **When** a new turn starts, **Then** no reasoning from earlier turns is sent (founder decision FD-1).
4. **Given** a reply whose blocks arrived interleaved (text, reasoning, tool call, reasoning, tool call), **When** it is sent back, **Then** its blocks are in the order received, and separate text blocks stay separate.
5. **Given** the gateway restarts between two turns, **When** the next turn runs, **Then** it completes and sends no earlier-turn reasoning.

### User Story 2: Changing context is added, never rewritten (P0)

The clock, the agent's scratchpad (`set_todos`), the goal-authoring rubric and the tool summary (the manifest) are request-time notes. Today they are removed and rebuilt on every request, which invalidates the model's reasoning. With this story, each note follows its own lifecycle (table below): it is added at the end when its rule says so, and copies already sent are left in place for the rest of the turn.

**Note lifecycle** (corrects ADR D3 for the goal note and keeps D3 for the others; see the ADR erratum of 2026-12-04):

| Note | First appears | Later changes | Withdrawal |
|---|---|---|---|
| Clock | On the first request of the turn, rendered to the minute. | A new copy on the first request after the minute changes; none within the same minute. | None. |
| Scratchpad (`pkg/agent/loop.go::buildScratchpadNote`) | On the first request where the session's active scratchpad has items. | A new full copy on the first request after the items change. | A withdrawal note ("the scratchpad is now empty") on the first request after it is cleared. |
| Goal-authoring rubric (`pkg/agent/goal_compile_llm.go::buildGoalRubricInjectionNote`) | On the first request where `pkg/agent/goal_loop_forcing.go::goalTurnRecordState` holds: the session has an active goal **with no criteria yet**. | None: the rubric text depends only on the channel, which is fixed for the turn. A failed registration leaves the predicate true and adds nothing. Goal narrowing escaping after failed attempts leaves the predicate true and adds nothing. | A withdrawal note on the first request after the predicate stops holding (successful registration adds criteria, or the goal ends). |
| Manifest (`pkg/agent/tool_manifest.go::injectManifestNote`) | On the **first eligible request**: the compressed manifest is on and the request is not goal-narrowed. That may be request 1, 2 or later. | Not re-sent: a mid-turn tool load is reported by the `ToolSearch` result. | None (the graceful stop sends no tools at all). |

**Why this priority**: it caused the same-turn refusal in the live log.

**Independent Test**: a scripted turn with a controlled clock, scratchpad changes and goal registration shows each note added exactly when its lifecycle says, and earlier copies byte-identical.

**Acceptance Scenarios**:
1. **Given** a turn running across two minute changes, **When** requests are sent, **Then** one new clock note is added on the first request after each minute change, and none in between.
2. **Given** a scratchpad that is empty, then set, then changed, then cleared, **When** requests are sent, **Then** the turn carries exactly three scratchpad notes: the set copy, the changed copy, and a withdrawal that says it is empty.
3. **Given** a goal turn whose first request offers only the goal tools, **When** the full tool set returns, **Then** the tool summary appears for the first time on that request, and not on the first.
4. **Given** a turn that ended, **When** the next turn starts, **Then** the notes of the previous turn are not in its history.
5. **Given** an agent's instruction file (`AGENT.md`) edited during a turn, **When** the turn continues, **Then** the instructions sent stay as they were at turn start, and the edit takes effect on the next turn.
6. **Given** a session whose active goal has no criteria yet, **When** the turn runs, **Then** the goal-authoring rubric appears once on the first request; after a failed registration nothing is added; after a successful registration one withdrawal note is added on the next request.

### User Story 3: Deliberate history changes cost reasoning once, and are counted (P1)

Omnipus must sometimes change history mid-turn: context relief, recalling an old conversation, loading a new tool, removing an image the model refused, a changed attachment, or a graceful stop. With this story, each such point is a boundary. Reasoning before it is never sent again, and reasoning produced after it is sent normally. The operator can see each boundary and its cause.

**Timeline rule (used by every boundary scenario).** "Request k" is what Omnipus sends; "reply k" is what the model returns to request k. A boundary that takes effect before request k means: request k carries no reasoning from replies before the boundary; reply k is admitted in the new generation; request k+1 carries the reasoning of reply k.

**Why this priority**: it removes repeated loss and makes the remaining loss measurable (FD-1, FD-3).

**Independent Test**: one scripted turn per cause, each showing one boundary with that cause and full retention after it.

**Acceptance Scenarios**:
1. **Given** a turn where reply 2 loads a new tool, so a tools boundary takes effect before request 3, **When** requests 3 and 4 are sent, **Then** one boundary with cause "tools" is recorded, request 3 carries no reasoning from replies 1 and 2, and request 4 carries the reasoning of reply 3.
2. **Given** a turn that needs context relief that shortens the history from 100 entries to 20 before request k, **When** requests k and k+1 are sent, **Then** one boundary with cause "relief" is recorded, request k carries no reasoning from before the relief, request k+1 carries the reasoning of reply k, the notes appear once each at the end of request k, and a pending steering message is delivered exactly once.
3. **Given** any boundary, **When** later requests in the same turn are sent, **Then** no reasoning from before the boundary is ever sent again.
4. **Given** a turn with boundaries, **When** it ends, **Then** the operator's log shows the number of boundaries by cause for that turn.

### User Story 4: Unexpected changes are caught, not hidden (P0)

A future code change might again rewrite something before reasoning. With this story, every final request is checked just before it is sent. A change that no code declared is still handled safely: the reasoning is left out and the request succeeds. It is also logged as an error and makes tests fail.

**Why this priority**: without it, the outage can return silently.

**Independent Test**: a deliberately broken build that re-renders the system prompt on every request fails the test suite, even though every request succeeds.

**Acceptance Scenarios**:
1. **Given** a change to the instructions or tool descriptions that no code declared, **When** the next request is checked, **Then** the earlier reasoning is left out, the request is sent, and an error-level line with cause "undeclared" is logged.
2. **Given** an attachment whose access was revoked between two attempts, **When** the next attempt is checked, **Then** the revoked content is not sent, a boundary with cause "attachments" is recorded, and no error-level line is logged.
3. **Given** a request retried after an effort rejection, or moved to a fallback candidate, **When** that attempt is checked, **Then** the check runs on that attempt's final form, and only an attempt that produced an eligible reply becomes the comparison baseline.
4. **Given** a legitimate boundary (for example a tool load) and, in the same attempt, an unrelated change (for example a changed system prompt), **When** the attempt is checked, **Then** the boundary is recorded with its cause **and** the unrelated change is logged as undeclared at error level; a declared cause never excuses a change outside its scope.

### User Story 5: Hidden secrets and oversized arguments never travel with reasoning (P0)

When the model writes a secret into a tool call, or writes arguments over the size limit, Omnipus stores a redacted or shortened version. With this story, that reply's reasoning is never sent back. The redacted or shortened version is what every later request carries, and nothing is kept unredacted to save a signature.

The provider's request rules then decide what else can be sent (founder decision FD-8). The edited reply holds the open tool call of the next request, and it has no reasoning that may be sent:
- **Explicit effort:** the existing continuation guard (`pkg/providers/anthropic/provider.go::applyEffort` with `::currentLoopLacksThinkingBlocks`) withholds the thinking setting for that request, and the kept leave-out rule (hotfix `thinking_binding.go::bindReplayedThinking`, ADR D8) then leaves out **all** earlier reasoning of the turn. That is recorded as one `reasoning_left_out` boundary, counted and logged. The reply to that request is admitted in the new generation, and later requests send reasoning normally again.
- **Provider-default effort:** no thinking setting is withheld (`applyEffort` returns early when no effort is requested), so the earlier eligible reasoning is still sent and no boundary is recorded. Whether the real API accepts that request shape is ❓ Unknown (Ambiguity 4); if it refuses, the refusal is a 400 and goes to the configured fallback with the visible line (FD-2, FD-5), never a silent retry.

**Why this priority**: security and correctness. Without it, the very first replay is invalid.

**Independent Test**: a reply of the form reasoning → tool call with a secret → reasoning, under explicit and under default effort: the next request carries the redacted call and no reasoning from that reply; the earlier replies' reasoning is sent or left out exactly as the two bullets above say; the boundary list matches.

**Acceptance Scenarios**:
1. **Given** a reply whose tool arguments are redacted when stored, **When** the next request is sent, **Then** it carries none of that reply's reasoning, and the redacted arguments.
2. **Given** a reply with arguments over the size limit, **When** the next request is sent, **Then** it carries none of that reply's reasoning, and the shortened marker.
3. **Given** such a reply as reply 2 of a turn with **provider-default effort**, **When** requests 3 and 4 are sent, **Then** request 3 carries the reasoning of reply 1 and none of reply 2, request 4 carries the reasoning of replies 1 and 3, no boundary is recorded, and the strict stand-in reports no mismatch.
4. **Given** such a reply as reply 2 of a turn with an **explicit effort**, **When** requests 3 and 4 are sent, **Then** request 3 carries no reasoning at all and no thinking setting, one `reasoning_left_out` boundary is recorded and appears in the turn summary, and request 4 carries the reasoning of reply 3 (if reply 3 returned any).
5. **Given** any of the above, **When** the turn ends, **Then** no unredacted or full-length arguments exist anywhere in memory or storage for that reply.

### User Story 6: A refusal falls back to the configured model (P0, backend and frontend)

If the provider still refuses the request because of reasoning, the user must not see a dead turn or a silent retry. With this story, the refusal moves to the configured fallback model, and the chat shows the existing fallback line (FD-2, FD-5).

**Why this priority**: founder rule, and it is the visible safety net.

**Independent Test**: a stand-in provider refuses the main model once; the fallback model answers, and the line appears.

**Acceptance Scenarios**:
1. **Given** an agent with a fallback model, **When** the main model refuses the request because of reasoning, **Then** the fallback model answers, and the chat shows "Answered by the Fallback model (X) because Y rejected the request." (FD-6)
2. **Given** that refusal, **When** the next step of the turn runs, **Then** it goes back to the main model and carries no reasoning from before the refusal.
3. **Given** every candidate refuses, or no fallback is set, **When** the turn ends, **Then** the chat shows the existing rejected-request message, and the user's next message works.
4. **Given** a refusal, **When** it is handled, **Then** it is not treated as an effort problem, and effort is not switched off for later requests.

### User Story 7: Switching models and routes keeps reasoning correct (P1)

Fallback can move a turn to another Claude model, or to a model on another route (OpenRouter, an OpenAI-compatible host, Bedrock). With this story, a model change is not a boundary; the provider itself ignores reasoning the new model cannot read. Each route sends only its own kind of reasoning. OpenRouter is not claimed as covered until a real test passes (FD-4).

**Why this priority**: fallbacks are configured on many agents.

**Independent Test**: the stand-in provider sees main → fallback → main within one turn with no error, and the main model's reasoning is retained.

**Acceptance Scenarios**:
1. **Given** a turn that moves from the main Claude model to a fallback Claude model and back, **When** each request is sent, **Then** no boundary is recorded, no error occurs, and the main model's reasoning is sent on its return.
2. **Given** a fallback on another route, **When** it answers, **Then** no native reasoning is sent to it, and its own reasoning is not sent to the native route.
3. **Given** the OpenRouter acceptance row has not passed, **When** user documentation describes coverage, **Then** it does not claim OpenRouter reasoning is kept.
4. **Given** a fallback on a route or model with no native reasoning answers reply k with a tool call, **When** the turn returns to the main native model for request k+1, **Then** under an explicit effort request k+1 leaves out the earlier native reasoning and one `reasoning_left_out` boundary is recorded; under provider-default effort the earlier eligible native reasoning is sent and no boundary is recorded (same rule as US-5, ADR D8).

### User Story 8: The prompt cache covers the growing request (P2)

With notes no longer rebuilt, each request in a turn is a stable extension of the one before. With this story, the tail cache marker is placed on the last block that may carry one, so the next request can reuse it.

**Which block may carry the tail marker.** Anthropic's prompt-caching documentation (fetched on 2026-12-04 by the grill and again in this fix round) says thinking blocks cannot be marked directly and empty text blocks cannot be cached. The adapter's setter (`pkg/providers/anthropic/cache_marks.go::markCache`) supports text, image, document and tool-result blocks. So the tail marker goes on the **last block of a supported type (non-empty text, image, document or tool result) at a position where no tool call is pending**. If no such block exists, no tail marker is placed. The system and tools markers stay as today: placed only when the cache lifetime is one hour, and only if the request has a system prompt or tools.

**Why this priority**: cost, not correctness.

**Independent Test**: a marker-placement check on built requests, including thinking just before an open tool call, empty text and no eligible block.

**Acceptance Scenarios**:
1. **Given** a request ending with tool results and a note, **When** it is built, **Then** the tail marker is on the note, the final block.
2. **Given** a request where the last block before a pending tool call is a thinking block, **When** it is built, **Then** the tail marker is on the last supported, non-empty block before it, never on the thinking block.
3. **Given** two requests of one turn, with the prerequisites of U9 (prefix above the model's minimum cacheable length, the first request wrote the cache, same route, model and tools, under 5 minutes apart, no boundary between them), **When** the second completes, **Then** its usage line reports cache reads above zero.

### User Story 9: The operator can measure retention and loss (P1)

The founder asked to measure before deciding on cross-turn work (FD-1). With this story, every turn reports what reasoning was returned, sent, left out and why.

**Why this priority**: it is the input to the next founder decision.

**Independent Test**: a scripted turn's summary line matches the scenario's known counts.

**Acceptance Scenarios**:
1. **Given** logging at info, **When** a request is actually sent to the provider (including one the provider rejects), **Then** one `thinking_replay` line reports the session, turn, iteration and attempt, the outcome, how many reasoning blocks were sent and left out, and how many notes of each kind the request carried. A body built only to measure its size produces no line.
2. **Given** a finished turn, **When** the operator reads the log, **Then** one summary line, with the session and turn, reports the actual sends, the boundaries by cause, undeclared changes, refusals, fallbacks, notes added by kind, instruction renders and steering messages delivered.

### User Story 10: The user sees the fallback line live (P0, frontend)

When a refusal falls back, the user watching the chat sees the grey fallback line immediately, without reloading. It is the existing line, reused.

**Why this priority**: the visible half of FD-2.

**Independent Test**: an end-to-end browser test with a stand-in provider that refuses the main model.

**Acceptance Scenarios**:
1. **Given** a chat open in the browser, **When** a refusal falls back during a turn, **Then** the fallback line appears in the chat during that turn, naming both models.
2. **Given** a second refusal with the same pair of models in the same chat, **When** it falls back, **Then** no second line appears (the existing once-per-chat-per-pair rule).
3. **Given** a refusal fallback, **When** the answer streams, **Then** it appears once; no duplicate text and no duplicate tool call card.

### User Story 11: The fallback line survives a reload (P0, frontend)

A user who reloads or reconnects must still see that the answer came from the fallback model.

**Why this priority**: the founder rule requires a visible line, and a line that disappears on reload is not reliable evidence.

**Independent Test**: the browser test reloads after the fallback, and the line is still there, once.

**Acceptance Scenarios**:
1. **Given** a chat where a refusal fell back, **When** the user reloads the page, **Then** the same line appears once, at the same place in the conversation.
2. **Given** a reconnect during the turn, **When** the chat catches up, **Then** the line appears once.

### User Story 12: The user sees a clear message when no model can answer (P1, frontend)

If every candidate refuses, or no fallback is set, the user sees the existing rejected-request message and can simply send another message. Technical detail exists only if **Verbose chat was on when the error arrived**: the error handler reads the preference at delivery (`src/store/chat/slices/frames.ts`, error case), `src/lib/llm-error.ts::getLLMErrorDisplay` omits the detail when it is off, and a reloaded chat never carries detail (the replay carrier has no detail field). This is existing, documented behaviour (`docs/troubleshooting.md`); this story does not change it and does not store raw provider errors.

**Why this priority**: the visible outcome of the failure path.

**Independent Test**: a browser test with no fallback configured, once with Verbose chat on before the failure and once with it off.

**Acceptance Scenarios**:
1. **Given** no fallback model, **When** the main model refuses, **Then** the chat shows "We sent the model provider a request it rejected (HTTP 400: Bad Request; format). Open Verbose chat for technical details."
2. **Given** that message, **When** the user sends a new message, **Then** the new turn runs normally.
3. **Given** Verbose chat switched on **before** the failure, **When** the message arrives, **Then** a keyboard-operable "Technical details" disclosure is shown with it.
4. **Given** Verbose chat off when the failure arrives, **When** the user switches it on afterwards, or reloads the chat, **Then** no technical detail appears for that failure, and nothing broken is shown in its place.

### User Story 13: The fallback line names a rejection (P1, contract, backend and frontend) (FD-6)

A fallback caused by a rejected request says so, live, after reload and in paged history. The wire label is corrected in every carrier, so no validator drops or replaces the line.

**Why this priority**: founder decision FD-6; U12b is mandatory.

**Independent Test**: raw-frame and history-path tests on the new value, plus component and browser tests on the sentence, live and after reload.

**Acceptance Scenarios**:
1. **Given** a rejected-request fallback, **When** the line is shown live, **Then** it reads "Answered by the Fallback model (X) because Y rejected the request."
2. **Given** the same chat after a reload, and after scrolling back through paged history, **When** the line is shown, **Then** it reads the same sentence, once, and is not a malformed-item placeholder.
3. **Given** a rate-limit fallback, **When** the line is shown, **Then** it still reads "… because Y was unavailable."

---

## Behavioral Contract

Primary flows:
- When a turn runs several tool steps on a preserved-thinking model, the system sends each step all reasoning returned earlier in that turn, in received order.
- When a note's lifecycle (US-2 table) calls for it, the system adds a new note at the end and leaves earlier notes unchanged.
- When a new turn starts, the system sends no reasoning from earlier turns.
- When the main model refuses because of reasoning and a fallback exists, the system answers with the fallback and shows "… because Y rejected the request." live, after reload and in paged history.

Error flows:
- When no candidate can answer a refused request, the system shows the existing rejected-request message, and the next message starts clean.
- When a change happens that no code declared, the system leaves out the earlier reasoning, sends the request, logs an error-level line and counts it.
- When admission redacts or shortens a reply, the system never sends that reply's reasoning; with an explicit effort, the next request also leaves out the earlier reasoning and records one `reasoning_left_out` boundary (FD-8).
- When a declared boundary and an unrelated change happen together, the system records the boundary and also logs the unrelated change as undeclared.

Boundary conditions (timeline rule of US-3):
- When history is rewritten on purpose before request k, the system records exactly one boundary with its cause; request k carries no reasoning from before it; request k+1 carries the reasoning of reply k.
- When relief shrinks the history before request k, request k+1 still carries the reasoning of reply k, whatever the new positions are.
- When the model changes within a turn, the system records no boundary.

## Edge Cases

- Reasoning blocks with empty text: sent back unchanged (the documentation says such a block is complete).
- Two replies reusing one tool-call id: each reply's eligibility is its own.
- A boundary and an admission edit in the same step: one boundary; that reply's reasoning is not sent.
- A server tool call with no result yet in the previous reply: the note goes in the next user message. This is synthetic protocol-conformance coverage only (S-11): no production route that produces native server tool calls was found (`pkg/providers/anthropic/provider.go::translateTools` sends client tools only). It must not be used as a reason to add server-tool support.
- A thinking block immediately before an open tool call: the tail cache marker goes on the last supported, non-empty block before it; if there is none, no tail marker.
- A turn that ends with a graceful stop: the final request has no tools and one `graceful_stop` boundary; no tool runs afterwards.
- A forced (second) Stop: the turn ends stopped; no fallback is attempted.
- Two sessions running at once: independent eligibility and counters.
- Accumulated notes push the turn over budget: relief fires; its pre-relief cleanup removes the notes, ordinary relief then evicts history as today, and the notes are reseeded once each.
- The thinking setting is withheld for one request (explicit effort, open tool call without sendable reasoning): the blocks left out are never sent again, and the leave-out is one `reasoning_left_out` boundary only if at least one block was actually left out.
- A failed attempt (rejected, errored or cancelled) never becomes the comparison baseline; a request body built only to measure its size is not a send.
- A refusal during streaming: the request is refused before any output; nothing to de-duplicate.
- The clock crossing midnight: one note, as for any minute change.

---

## Explicit Non-Behaviors & Safeguards

### Qualitative prohibitions

- The system must not send reasoning from earlier turns, because the founder limited scope to within one turn (FD-1).
- The system must not ask the provider to drop mismatched reasoning (`drop_block`) in production, because the founder chose error mode and the documentation warns against hiding errors (FD-2).
- The system must not retry a refused request on the same provider with reasoning stripped, because that bypasses the configured fallback and its visible line (FD-2).
- The system must not send a reasoning block again after leaving it out once, because the provider then rejects the blocks after it.
- The system must not keep unredacted or oversized tool arguments to keep a signature, because that leaks secrets and bloats every request.
- The system must not reuse previously authorized attachment content when access has changed, because authorization must be checked on every attempt.
- The system must not persist turn notes or the ordered reply content to the session store, because within-turn scope does not need them and history would grow.
- The system must not translate reasoning from one route to another, because signatures belong to one route.
- The system must not use the Anthropic betas for mid-conversation tool changes or self-clearing system messages, because the founder deferred them (FD-3).
- The system must not claim OpenRouter reasoning coverage before U11 passes (FD-4).
- The system must not add a new screen or a new UI component; the existing fallback line and the existing error message and disclosure are reused. The only frontend production change is the live sentence for `request_rejected` (FD-6).
- The system must not let a declared boundary cause excuse a change outside that cause's scope (table below).
- The system must not store raw provider error bodies to make technical detail available after reload.
- The system must not log prompt text, reasoning signatures, tool arguments or raw provider error bodies in the new lines.
- The system must not keep a compatibility shim for the deleted request-only-note marker, because the founder rule deletes superseded code.
- The system must not freeze the tool list for a turn, because a loaded tool must be usable in the next step.
- The system must not resume a turn the user stopped.

### Machine-verifiable constraints

**Provider request (native Anthropic, preserved-thinking models):**
- Every request that carries reasoning has the beta header `thinking-binding-controls-2026-08-01` and `thinking.block_binding.prefix_mismatch_behavior` equal to `"error"`. No request carries `"drop_block"`.
- No request sends `block_binding` with thinking off.

**Refusal classification:**
- A provider response with HTTP 400, error type `invalid_request_error`, and a message containing "is bound to a different conversation" is classified as a reasoning refusal. Nothing else is.

**Declared causes and their scope.** A boundary cause excuses only the parts listed for it. The system prompt (frozen instructions, FR-008) is in no cause's scope: it stays byte-identical for the whole series. Any difference outside the scope of the declared causes since the baseline is an undeclared change, logged in addition to the boundary. One attempt raises the generation once, however many causes and undeclared parts it reports.

| Cause | Parts it may change |
|---|---|
| `tools` | Tool membership: definitions added or removed. The bytes of a definition present before and after must not change. |
| `relief`, `recall`, `rebuild`, `continuation_strip` | Messages: earlier messages removed, replaced or spliced; notes removed and reseeded. |
| `media_strip`, `attachments` | Messages: the affected image, PDF or attachment content and its replacement note. |
| `graceful_stop` | Tools (all removed) and messages (the stop note). |
| `binding_rejected`, `reasoning_left_out` | Nothing in the request content; reasoning eligibility only. |

**Correlation (every new line).** `session` (session id), `turn` (the turn id already used for the session's turn), `iteration` (the request iteration within the turn, from 1), and on per-send lines `attempt` (from 1 within the iteration: the first candidate is 1; an effort resend and each fallback candidate add one) and `model`. A preparation-only body (for example `pkg/agent/pdf_present.go::fitPDFRequestBytes`, which builds a body to measure it and stops before any network call) is not an attempt and produces no line.

**Log lines** (names are part of the contract; fields are numbers, fixed words and identifiers only):
- `replay_boundary`, level warn, one per cause per attempt: `cause` (from the table above), `session`, `turn`, `iteration`, `attempt`, `index`, `role`.
- `replay_undeclared_change`, level error, one per changed part per attempt: `session`, `turn`, `iteration`, `attempt`, `index`, `role`, `part` (one of `system`, `tools`, `messages`), and `alongside` (the declared causes of the same attempt, or `none`).
- `thinking_replay`, level info, **one per actual send**, written when the send ends: `provider`, `model`, `session`, `turn`, `iteration`, `attempt`, `outcome` (`ok`, `rejected`, `error` or `cancelled`), `sent` (reasoning blocks in the request body), `left_out` (eligible blocks not sent), `returned` (reasoning blocks in the response; 0 unless `ok`), `messages` (number of messages in the request body, so a relief shrink is visible), and note counts carried by this request: `notes_clock`, `notes_scratchpad`, `notes_goal_rubric`, `notes_manifest`, `notes_other_series` (notes whose private series marker is not the current series; must be 0).
- `replay_turn_summary`, level info, one per turn: `session`, `turn`, `sends` (actual sends), `sends_rejected`, `boundaries_<cause>` per cause, `undeclared`, `returned`, `sent_total`, `refusals`, `fallbacks`, `notes_added_<kind>` per note kind, `instruction_renders` (times the instruction content was rendered in this turn; 1 expected), `steering_delivered` (steering messages placed into a request for the first time).

**Clock note:** the time is rendered to the minute. Two requests within the same minute carry the same clock note and add none.

**Cache markers:** the tail marker sits on the last block of a supported type (non-empty text, image, document, tool result) at a position with no pending tool call; never on a thinking or empty text block; none if no such block exists. System and tools markers only with the one-hour lifetime, and only when the request has a system prompt or tools.

**Tests:** in automated tests the count of `undeclared` events is exactly 0 for every scenario that does not inject a change. A scenario that injects one asserts the exact expected `replay_undeclared_change` line (part and `alongside`) instead.

**Scope boundaries:** no new configuration key, no new REST route, no new WebSocket frame type. The only contract change is the `request_rejected` enum value in the three fallback carriers (FD-6; "Contract and data changes").

### Conservative type design

No user-visible nominal type is added. Private state (the replay stamp, the note marker, the ordered reply content) carries invariants (series, generation, immutability after admission), so private types are justified there.

---

## Contract and data changes (contract-first, FD-6)

**Public wire change: one enum value, three carriers.** The fallback condition `unavailable_code` exists in three places, and a saved note passes through all of them. Each gets the new value `request_rejected`:

| Carrier | Where it is defined | Who reads it | What fails if it is missed |
|---|---|---|---|
| Live frame `provider_fallback` | `contracts/components/schemas/ProviderFallbackFrame.yaml` and the inline `ProviderFallbackFrame` in `contracts/asyncapi.yaml` | `src/lib/ws.ts::parseFrameSafe` (generated Zod), then `src/store/chat/slices/provider-frames.ts::handleProviderFrame` | An invalid known frame is dropped: no line live. |
| Replay frame `replay_provider_fallback` | `contracts/components/schemas/ProviderFallbackNote.yaml` and the inline `ProviderFallbackNote` in `contracts/asyncapi.yaml` | `parseFrameSafe`, then the `replay_provider_fallback` case of `handleProviderFrame` | No line after reload. |
| REST history `Message` | `contracts/components/schemas/Message.yaml` (`unavailable_code`) | `pkg/gateway/history_page_prepare.go::historyWireMessage` (validates against the generated `Message`), then `src/lib/api/sessions.ts` (history projection) | The note becomes the malformed-item placeholder in paged history. |

The two inline AsyncAPI copies are maintained by hand next to the component files; no tool is known to keep them in step (❓ Unknown; not checked). Both must change.

**Contract-first order (root `CLAUDE.md`, Hard Constraint #8):**
1. `architect` fixes the shape (this section): add `request_rejected` to the three enums and the two inline copies; descriptions say "the primary's request was rejected (HTTP 400) and the chain moved to the fallback".
2. `backend-lead` edits the five places, runs `scripts/gen-contracts.sh`, and commits the spec change with the regenerated `pkg/api/generated/` and `src/lib/api/generated/` in one commit. `make verify-contracts` must pass.
3. Only then: `backend-lead` changes `fallbackUnavailableCode` and `fallbackNoteText`; `frontend-lead` changes `assembleFallbackNoteMessage`, using the generated types only.

**Backend mapping (`pkg/agent/fallback_note.go`), in this order of precedence:** bad model → `model_not_found` (unchanged); retired model → `model_retired` (unchanged); the primary attempt failed with an HTTP 400 rejection that moved the chain on (the binding refusal of FR-017, or any other 400 that FD-5 sends to the fallback) → `request_rejected` (new); anything else → `rate_limited` (unchanged). The saved sentence for `request_rejected` is "Answered by the Fallback model (X) because Y rejected the request." The exact classification symbol for "an HTTP 400 rejection" comes from the landed hotfix fix round (Ambiguity 5); the test author reads it before RED.

**Frontend mapping (`assembleFallbackNoteMessage`):** `request_rejected` → the same sentence, assembled from the frame's models; other codes unchanged. The replayed and paged-history line uses the backend's saved text, so both sides must produce identical sentences (test 27 compares them).

**Private data (unchanged boundary):** the replay stamp, the turn-note marker, the admitted ordered reply content, the baseline and the counters are in-memory and private (`json:"-"`), never on the wire, never in the session store (FR-007). Agent-tool parity does not apply: no user- or agent-settable property is added (grill round 1, parity table).

## UI states and user journey (existing components only)

| State | What the user sees | Where it comes from |
|---|---|---|
| Fallback pending (main model refused, fallback not yet answering) | The turn's normal working state; no extra line yet. | Existing turn indicator. |
| Fallback answered | "Answered by the Fallback model (X) because Y rejected the request." once per chat per model pair, then the answer, once. | `provider_fallback` frame → `ProviderFallbackNoteLine`. |
| No fallback, or every candidate refused | The existing `provider_request_rejected` message. With Verbose chat on at delivery: a "Technical details" disclosure. | Existing error frame and `ErrorDetailDisclosure`. |
| Stop pressed during the fallback | The turn ends in the stopped state (forced Stop) or with a summary (graceful Stop); no further candidate is called; a line already shown stays. | Existing Stop behaviour. |
| Reload or reconnect after a fallback | The same line once, at the same place; for a rejected-request message, the message without technical detail. | `replay_provider_fallback`; replayed error carries no detail. |
| Paged history (scrolling back) | The same line, not a placeholder. | REST `Message` → history projection. |
| A reply that was already streaming text when the failure came | Unchanged existing behaviour: the failure message replaces the unfinished reply. | `docs/troubleshooting.md` (existing). |

**Journey for diagnosis:** to see technical detail, switch on **Profile → Chat display → Verbose chat** *before* reproducing the failure, then send the message again. Switching it on afterwards, or reloading, does not bring back detail for an earlier failure (existing behaviour; raw provider errors are not stored).

## Accessibility and keyboard

- The fallback line is ordinary text in the message list, in reading order; its arrow icon is decorative (`aria-hidden`, verified in `src/components/chat/ProviderFallbackNoteLine.tsx`). No new announcement is added: the chat's polite live region (`src/components/chat/ChatScreen.tsx`) keeps announcing the completed reply as today, and the line is read when the user reads the conversation. Intended, not tested in a browser yet (❓ Unknown until test 28 and U12 run).
- The arrival of the fallback line or the rejected-request message never moves keyboard focus; the composer keeps focus.
- The Verbose chat switch and the "Technical details" disclosure are reachable and operable by keyboard alone (existing controls).
- Long model names wrap inside the line at a 320-pixel-wide viewport with no horizontal scrolling (the existing wrap test `src/components/chat/SystemMessageRows.provider-fallback-wrap.test.tsx` plus one browser check in test 28).

## Design-system catalogue review

Catalogue checked (`design-system/catalog.json`): the existing domain renderer `ProviderFallbackNoteLine`, the existing `ErrorDetailDisclosure`, and the catalogued `Switch` for Verbose chat cover every state above. No new component, token or style is introduced; nothing new is published. `Callout` is catalogued but not needed. If the frontend change touches files under `src/components/`, `frontend-lead` loads the `omnipus-design-system` skill first (root `CLAUDE.md`).

## Security and user promises

| Promise | Exact scope | Safeguard kept |
|---|---|---|
| A reply that admission changed is never sent back with its reasoning. | Only when admission actually redacts or elides the reply (`pkg/agent/loop_run_turn_response.go::recordToolCalls`). Secret filtering itself stays best-effort and can be switched off (`docs/security.md`); this feature does not detect secrets. | Redacted or elided arguments are what every later request carries; nothing unredacted or full-length is kept. |
| With an explicit effort, the earlier reasoning of that turn is left out too. | FD-8; counted and logged as `reasoning_left_out`. | The loss is never hidden; the configured fallback is never bypassed. |
| Attachments are authorized on every attempt. | Every attempt, including fallback candidates and resends (`prepareAttemptRequest`). | Revoked content is never re-sent from an earlier attempt. |
| New log lines carry no content. | All four lines. | No prompt text, reasoning, signatures, tool arguments or raw provider error bodies (SC-006). |
| Instruction files are fixed for a turn. | Placement and trust of those files are not decided here (FD-7, #2081). | No claim is made that system-prompt placement is safe or unsafe. |

---

## Prerequisites

- **Hardware / OS**: Linux, macOS or Windows (root `CLAUDE.md`, "Supported platforms").
- **Required runtimes**: Go at least the version in the checked-out `go.mod` `go` directive (no number copied here, because it moves; `go 1.27.4` at the time of grill round 1); live builds use the release-pinned toolchain. Node and npm for the SPA and Playwright.
- **Required services**: none beyond the gateway.
- **Network assumptions**: outbound HTTPS to `api.anthropic.com` for UAT rows U1 to U9; to `openrouter.ai` for U10 and U11 only with approval.
- **Accounts / credentials**: the founder's Anthropic API key for paid UAT, with run-specific approval; an OpenRouter key for U11 with separate approval. Automated tests need no account.

## Development Setup

1. Work in the feature worktree on the feature branch (one writer per worktree).
2. If `pkg/gateway/spa/` is missing, add the SPA embed stub (root `CLAUDE.md`, "SPA embed stub trap").
3. Run one narrow Go test at a time through the slot runner, with tags `goolm,stdjson` and `CGO_ENABLED=0` (root `CLAUDE.md`, "Build, test, and quality gates"). Never run the full suite locally.
4. Frontend: `npm run typecheck`, one `npx vitest run <file>` at a time, and one `npx playwright test <x>.spec.ts` at a time.

**Expected first-run behaviour**: the new tests fail red on the unchanged code (TDD order).
**Common first-run failures**: a missing build tag shows as "build constraints exclude all Go files in .../matrix" (not a defect).

## Tech Stack

| Category | Choice | Version / pin | Source |
|---|---|---|---|
| Language | Go; TypeScript | `go.mod`; `package.json` | repo |
| Provider SDK | `github.com/anthropics/anthropic-sdk-go` | v1.48.0 | `go.mod` |
| Datastore | file-based session archive (private codec) | — | `pkg/session/model_payload.go` |
| Test framework | `go test`; Vitest; Playwright | repo | root `CLAUDE.md` |
| Contracts | OpenAPI/AsyncAPI with generated types | — | `contracts/`, `scripts/gen-contracts.sh` |

## Deployment / Runtime

- **Target environment**: single Go binary with the embedded SPA (Hard Constraints #1 and #2).
- **Online / offline**: needs the model provider; nothing new.
- **Resource limits**: per running turn, one baseline reference, the stamps, the counters and a few note copies; well under the 10 MB budget.
- **Start / stop**: unchanged.
- **Logs / telemetry**: the four lines above, in `$OMNIPUS_HOME/logs/gateway.log`. Info lines need `gateway.log_level` set to `info` or `OMNIPUS_LOG_LEVEL=info` (`docs/operations/observability.md`). No telemetry leaves the machine.

## Integration Boundaries

### Anthropic Messages API (native)
- **Data in**: system, tools, messages including signed reasoning; beta header; error-mode setting.
- **Data out**: ordered content blocks (text, thinking, redacted thinking, tool calls), usage, and a 400 with `invalid_request_error` on a reasoning refusal.
- **Contract**: documented prefix check (ADR C.1).
- **On failure**: a refusal goes to the configured fallback (US-6); other errors keep their existing classification.
- **Development**: the strict fake (`anthropictest`) for all automated tests; the real API only in approved UAT.

### OpenRouter
- **Data in/out**: its own reasoning carrier (`reasoning_details`).
- **On failure**: existing fallback rules.
- **Development**: scripted in automated tests; real only for U11, with approval.

### OpenAI-compatible hosts and Amazon Bedrock
- **Data**: no signed reasoning is sent (Bedrock replays none today).
- **Development**: the scripted provider (`pkg/agent/testutil/scenario_provider.go::ScenarioProvider`).

### Gateway to SPA
- **Data out**: the existing `provider_fallback` frame (live), `replay_provider_fallback` (reload), the REST history `Message` (paged history), and the existing `provider_request_rejected` error.
- **Contract**: one new enum value, `request_rejected`, in all three carriers ("Contract and data changes").
- **Development**: Playwright with the pinned browser stand-in provider (Ambiguity 7; precedent `tests/e2e/provider-retry.spec.ts` and the `tests/e2e/fixtures/*-provider.ts` fixtures, which point `api_base` at a local server).

---

## BDD Scenarios

### Feature: Reasoning within a turn

#### Scenario S-01: Six-step turn keeps all reasoning
**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Happy Path
- **Given** an agent on a preserved-thinking model and the strict stand-in provider in error mode
- **And** a script of six tool steps, each returning reasoning
- **When** the turn runs
- **Then** request k carries every reasoning block returned by steps 1 to k-1, in order
- **And** the stand-in reports no mismatch and no drop
- **And** no boundary is recorded

#### Scenario S-02: Steering keeps reasoning
**Traces to**: User Story 1, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** a turn at step 3
- **When** a steering message arrives
- **Then** step 4's request carries the reasoning of steps 1 to 3
- **And** the steering message appears exactly once

#### Scenario S-03: New turn sends no earlier-turn reasoning
**Traces to**: User Story 1, Acceptance Scenario 3
**Category**: Happy Path
- **Given** a finished turn whose steps returned reasoning
- **When** the next turn's first request is sent
- **Then** it carries no reasoning block from the earlier turn

#### Scenario S-04: Interleaved reply replayed in received order
**Traces to**: User Story 1, Acceptance Scenario 4
**Category**: Edge Case
- **Given** a reply of text, reasoning, tool call, reasoning, tool call, with two separate text blocks
- **When** the next request is sent
- **Then** the reply's blocks appear in exactly that order, with the text blocks separate

#### Scenario S-05: Restart between turns
**Traces to**: User Story 1, Acceptance Scenario 5
**Category**: Alternate Path
- **Given** a conversation saved by a gateway that has since restarted
- **When** a new turn runs
- **Then** it completes, and its first request carries no earlier-turn reasoning

#### Scenario S-06: Empty-text reasoning blocks are kept
**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a reply with a reasoning block whose text is empty
- **When** the next request is sent
- **Then** that block is sent unchanged

### Feature: Notes

#### Scenario Outline S-07: Clock and scratchpad lifecycle
**Traces to**: User Story 2, Acceptance Scenarios 1 and 2
**Category**: Happy Path
- **Given** a turn with a controlled clock and scratchpad
- **When** the `<event>` happens before request `<n>`
- **Then** request `<n>` ends with `<added>` and earlier notes are byte-identical

**Examples**:

| event | n | added |
|---|---|---|
| none (same minute) | 2 | no new note |
| minute changes | 3 | one clock note |
| scratchpad set | 4 | one scratchpad note |
| scratchpad changed | 5 | one scratchpad note |
| scratchpad cleared | 6 | one withdrawal note |

#### Scenario S-08: Tool summary first appears at the first eligible request
**Traces to**: User Story 2, Acceptance Scenario 3
**Category**: Alternate Path
- **Given** a forced goal turn whose first request offers only the goal tools, with the compressed manifest on
- **When** the second request offers the full tools
- **Then** the first request has no tool summary, and the second has one
- **And** a boundary with cause "tools" is recorded on the widening
- **And** a later `ToolSearch` load in the same turn adds no new tool summary
- **And** in a turn that is not goal-narrowed, the tool summary appears on request 1 and never again

#### Scenario S-09: Notes do not carry into the next turn
**Traces to**: User Story 2, Acceptance Scenario 4
**Category**: Happy Path
- **Given** a turn that added notes
- **When** the next turn starts
- **Then** none of those notes are in its history, and the session store holds none of them

#### Scenario S-10: Instruction edit waits for the next turn
**Traces to**: User Story 2, Acceptance Scenario 5
**Category**: Alternate Path
- **Given** a tool that edits `AGENT.md` during a turn
- **When** the next step runs
- **Then** the instructions sent are byte-identical to turn start
- **And** the next turn sends the edited text

#### Scenario S-11: Note after an unanswered server tool call (synthetic protocol conformance)
**Traces to**: User Story 2, Acceptance Scenario 1
**Category**: Edge Case
**Scope**: adapter-level conformance with a hand-built message list only; no production route produces this case today, and no server-tool support is added for it.
- **Given** a reply holding a server tool call with no result yet
- **When** the clock changes
- **Then** the clock note goes into the next user message, not after that reply

### Feature: Boundaries

#### Scenario Outline S-12: One boundary per deliberate rewrite
**Traces to**: User Story 3, Acceptance Scenarios 1 and 3
**Category**: Happy Path
- **Given** a turn where `<rewrite>` takes effect before request 3
- **When** requests 3 and 4 are sent
- **Then** exactly one boundary with cause `<cause>` is recorded
- **And** request 3 carries no reasoning from replies 1 and 2
- **And** request 4 carries the reasoning of reply 3, and no block from replies 1 and 2

**Examples**:

| rewrite | cause |
|---|---|
| tool loaded via ToolSearch | tools |
| tool denied mid-turn | tools |
| recall of an older conversation | recall |
| image removed after a media refusal | media_strip |
| continuation chain resolved | continuation_strip |
| full rebuild after a timeout | rebuild |
| graceful stop | graceful_stop |

#### Scenario S-13: Relief that shrinks history keeps the newest reasoning
**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a turn with 100 history entries, three notes and a pending steering message
- **When** relief, before request k, first removes the notes (pre-relief cleanup), then evicts history as it does today, down to 20 entries
- **Then** one boundary with cause "relief" is recorded
- **And** request k carries the notes once each, at the end, and no reasoning from before the relief
- **And** the steering message is delivered exactly once
- **And** request k+1 carries the reasoning of reply k

#### Scenario S-14: Boundary counts in the turn summary
**Traces to**: User Story 3, Acceptance Scenario 4
**Category**: Happy Path
- **Given** a turn with one tools boundary and one relief boundary
- **When** the turn ends
- **Then** the summary line reports one boundary for "tools", one for "relief" and zero undeclared

#### Scenario S-15: Thinking withheld once, then restored, with explicit and default effort
**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a tools boundary before request 3, with effort `<effort>`
- **When** requests 3, 4 and 5 are sent
- **Then** the thinking setting is withheld on at most request 3
- **And** request 4 carries the reasoning of reply 3 and request 5 that of replies 3 and 4

**Examples**: `<effort>` = an explicit positive effort; the provider default.

### Feature: Final-attempt check

#### Scenario S-16: An undeclared change is caught
**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Error Path
- **Given** a test build that changes a tool description between requests 2 and 3 (an injected change)
- **When** request 3 is checked
- **Then** the earlier reasoning is left out, and the request succeeds
- **And** exactly one error-level `replay_undeclared_change` line with `part=tools` and `alongside=none` is logged (the scenario's expected diagnostic)
- **And** a separate probe run of the ordinary suite against this build fails on its zero-undeclared assertion (the expected failing probe, proving the check can see the change)

#### Scenario S-17: Revoked attachment is a declared boundary
**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** a PDF sent on step 1, whose access is revoked before step 2
- **When** step 2 is checked
- **Then** the step-2 request carries the access-denied note instead of the PDF
- **And** one boundary with cause "attachments" is recorded

#### Scenario S-18: Each attempt is checked in its final form
**Traces to**: User Story 4, Acceptance Scenario 3
**Category**: Alternate Path
- **Given** a primary attempt rejected for effort and resent, the resend failing with a non-binding error, then a fallback candidate that succeeds, with a PDF attachment and a request-size limit set
- **When** each attempt is prepared
- **Then** each attempt is checked after its own preparation and before its send
- **And** every actual HTTP send is captured (three sends), and each captured body equals the checked form
- **And** the failed attempts never become the comparison baseline; the next iteration's baseline is the fallback's successful attempt
- **And** the size measurements built while fitting the PDF produce no send, no `thinking_replay` line and no change to replay state
- **And** three `thinking_replay` lines are logged, with `attempt` 1, 2 and 3 and outcomes `rejected`, `error` and `ok`

#### Scenario S-19: A newer PDF displaces an older one under the budget
**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a turn where a new PDF pushes an older one out of the budget
- **When** the next attempt is checked
- **Then** one boundary with cause "attachments" is recorded, and no undeclared change

### Feature: Admission edits

#### Scenario Outline S-20: Edited reply sends no reasoning; explicit effort also leaves out earlier reasoning
**Traces to**: User Story 5, Acceptance Scenarios 1 to 5
**Category**: Error Path
- **Given** reply 1 returns reasoning R1 and a tool call; reply 2 returns reasoning → tool call with `<edit>` → reasoning; effort is `<effort>`
- **When** requests 3 and 4 are sent
- **Then** neither carries any reasoning from reply 2, and both carry the `<stored form>`
- **And** request 3 carries `<request 3 reasoning>` and request 4 carries `<request 4 reasoning>`
- **And** the boundary list is `<boundaries>`
- **And** the stand-in reports no mismatch
- **And** no unredacted or full-length arguments of reply 2 exist in memory or storage

**Examples**:

| edit | stored form | effort | request 3 reasoning | request 4 reasoning | boundaries |
|---|---|---|---|---|---|
| a secret in an environment override | the redacted arguments | provider default | R1 | R1, R3 | none |
| a secret in an environment override | the redacted arguments | explicit (high) | none, and no thinking setting | R3 | one `reasoning_left_out` before request 3 |
| arguments over the size limit | the "arguments elided over bound" marker | provider default | R1 | R1, R3 | none |
| arguments over the size limit | the "arguments elided over bound" marker | explicit (high) | none, and no thinking setting | R3 | one `reasoning_left_out` before request 3 |

### Feature: Refusal and fallback

#### Scenario S-21: Refusal falls back and shows the line
**Traces to**: User Story 6, Acceptance Scenario 1; User Story 10, Acceptance Scenario 1
**Category**: Error Path
- **Given** an agent with a fallback model, and a stand-in that refuses the main model's request with the documented 400
- **When** step 2 is sent
- **Then** the fallback model answers step 2
- **And** a `provider_fallback` frame is sent live, and the note is saved once
- **And** one boundary with cause "binding_rejected" is recorded

#### Scenario S-22: Next step returns to the main model, clean
**Traces to**: User Story 6, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** a fallback after a refusal at request 2
- **When** request 3 is sent
- **Then** it goes to the main model and carries no reasoning from replies before the refusal
- **And** this holds because a 400 rejection does not cool the main model down (`pkg/providers/fallback.go` at `b2ce84cfe` skips `MarkFailure` for `FailoverFormat`; re-checked on the landed hotfix SHA, Ambiguity 5)

#### Scenario S-23: No candidate can answer
**Traces to**: User Story 6, Acceptance Scenario 3; User Story 12, Acceptance Scenario 1
**Category**: Error Path
- **Given** `<setup>`
- **When** the main model refuses
- **Then** the turn ends with the `provider_request_rejected` message
- **And** the next user message starts a turn that completes

**Examples**: `<setup>` = no fallback configured; every candidate refuses.

#### Scenario S-24: Refusal is not an effort problem
**Traces to**: User Story 6, Acceptance Scenario 4
**Category**: Error Path
- **Given** a request with an explicit effort that is refused because of reasoning
- **When** it is handled
- **Then** it is not resent without effort
- **And** later requests still carry the effort

#### Scenario S-25: Stop during fallback
**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a fallback in progress
- **When** the user presses Stop twice
- **Then** the turn ends stopped, and no further candidate is called

### Feature: Transitions

#### Scenario S-26: Main → fallback → main keeps the main model's reasoning
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Happy Path
- **Given** request 2 answered by a fallback Claude model because of a non-binding 400 rejection (which does not cool the main model down)
- **When** request 3 returns to the main model
- **Then** no boundary is recorded
- **And** the main model's step-1 reasoning is sent, and the stand-in silently ignores blocks the model cannot read

#### Scenario S-27: Cross-route fallback sends only its own reasoning
**Traces to**: User Story 7, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** a fallback on the scripted OpenAI-compatible route
- **When** it is called
- **Then** its request carries no native reasoning, and the next native request carries none of its reasoning

#### Scenario S-28: Documentation does not claim OpenRouter coverage early
**Traces to**: User Story 7, Acceptance Scenario 3
**Category**: Error Path
- **Given** U11 has no PASS
- **When** the user documentation is audited
- **Then** no page states that OpenRouter keeps reasoning within a turn

### Feature: Cache

#### Scenario S-29: Tail marker on the last block
**Traces to**: User Story 8, Acceptance Scenario 1
**Category**: Happy Path
- **Given** a built request ending with tool results and a clock note, with lifetime `<lifetime>`
- **When** cache markers are placed
- **Then** the tail marker is on the clock note, the final block
- **And** the total number of markers is `<total>`

**Examples**: `<lifetime>` = 5 minutes, `<total>` = 1 (tail only); `<lifetime>` = one hour, with system and tools, `<total>` = 3.

#### Scenario S-30: No tail marker inside an open tool call
**Traces to**: User Story 8, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a built request whose last assistant message is `<content>` with the tool call still without a result
- **When** cache markers are placed
- **Then** the tail marker is on `<marked block>`, never on a thinking block or an empty text block

**Examples**:

| content | marked block |
|---|---|
| text "Checking", then tool call | the text "Checking" |
| thinking, then tool call (previous message ends with a tool result) | that earlier tool result |
| empty text, thinking, then tool call (previous message ends with a non-empty text) | that earlier text |

### Feature: Measurement

#### Scenario S-31: Per-request and per-turn lines
**Traces to**: User Story 9, Acceptance Scenarios 1 and 2
**Category**: Happy Path
- **Given** logging at info and a scripted turn with known counts, including one rejected send
- **When** the turn ends
- **Then** each actual send has exactly one `thinking_replay` line, with the right `iteration`, `attempt` and `outcome`, whose `sent` equals the oracle count and whose note counts equal the notes the stand-in received
- **And** one `replay_turn_summary` line, carrying the session and turn, matches the scenario's sends, boundaries, refusals, fallbacks, notes added, instruction renders (1) and steering delivered
- **And** no line contains prompt text, a signature or tool arguments

#### Scenario S-32: Two sessions at once
**Traces to**: User Story 9, Acceptance Scenario 2
**Category**: Edge Case
- **Given** two sessions running turns at the same time, one with a boundary, finishing within the same second
- **When** both end
- **Then** each summary carries its own `session` and `turn` and reports only its own boundaries
- **And** every `thinking_replay` line can be attributed to one session and turn by its fields alone

### Feature: Visible outcome (frontend)

#### Scenario S-33: Fallback line appears live
**Traces to**: User Story 10, Acceptance Scenario 1
**Category**: Happy Path
- **Given** a browser with the chat open, and the stand-in refusing the main model once
- **When** the user sends a message that triggers the refusal
- **Then** the fallback line appears during the turn, naming the fallback and the main model

#### Scenario S-34: One line per pair per chat
**Traces to**: User Story 10, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a chat that already shows a fallback line for a model pair
- **When** a second refusal with the same pair falls back
- **Then** the chat still shows exactly one line for that pair

#### Scenario S-35: No duplicate answer or tool card
**Traces to**: User Story 10, Acceptance Scenario 3
**Category**: Edge Case
- **Given** a refusal fallback during a tool step
- **When** the fallback model answers
- **Then** the answer text appears once, and each tool call card appears once

#### Scenario S-36: Line survives reload
**Traces to**: User Story 11, Acceptance Scenario 1
**Category**: Happy Path
- **Given** a chat that showed the fallback line
- **When** the user reloads the page
- **Then** the line appears once, between the same messages

#### Scenario S-37: Line survives reconnect
**Traces to**: User Story 11, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** the network drops during the turn
- **When** the chat reconnects and catches up
- **Then** the line appears once

#### Scenario S-38: Rejected-request message and recovery
**Traces to**: User Story 12, Acceptance Scenarios 1 and 2
**Category**: Error Path
- **Given** no fallback model, the stand-in refusing the main model, and Verbose chat switched on **before** the message is sent
- **When** the user sends a message
- **Then** the chat shows the existing rejected-request message with a "Technical details" disclosure that opens by keyboard
- **And** a second message completes normally

#### Scenario S-39: Rejection wording (FD-6)
**Traces to**: User Story 13, Acceptance Scenarios 1 to 3
**Category**: Happy Path
- **Given** a fallback caused by `<cause>`
- **When** the line is shown live, after a reload, and in paged history
- **Then** it reads `<sentence>` all three times

**Examples**:

| cause | sentence |
|---|---|
| rejected request | Answered by the Fallback model (X) because Y rejected the request. |
| rate limit | Answered by the Fallback model (X) because Y was unavailable. |
| model not found | Answered by the Fallback model (X) because Y was not found or is not offered by its provider. |

### Feature: Added in grill round 1

#### Scenario Outline S-40: A legitimate boundary never hides an unrelated change
**Traces to**: User Story 4, Acceptance Scenario 4
**Category**: Error Path
- **Given** a test build where `<legitimate>` and `<injected>` happen before the same request
- **When** that request is checked
- **Then** one `replay_boundary` with cause `<cause>` is logged
- **And** one `replay_undeclared_change` with `part=<part>` and `alongside=<cause>` is logged
- **And** the generation rises once, and the request is sent without earlier reasoning

**Examples**:

| legitimate | injected | cause | part |
|---|---|---|---|
| a tool loaded via ToolSearch | the system prompt regenerated with a new timestamp | tools | system |
| relief | a description of an already-present tool changed | relief | tools |
| a tool loaded via ToolSearch | a description of an already-present tool changed | tools | tools |

#### Scenario Outline S-41: A reply without native reasoning holds the open tool call
**Traces to**: User Story 7, Acceptance Scenario 4
**Category**: Edge Case
- **Given** reply 1 from the main native model returns reasoning R1 and a tool call; reply 2 comes from a fallback on the scripted OpenAI-compatible route (no native reasoning) with a tool call; effort is `<effort>`
- **When** request 3 returns to the main native model, and request 4 follows
- **Then** request 3 carries `<request 3 reasoning>`, request 4 carries `<request 4 reasoning>`, and the boundary list is `<boundaries>`

**Examples**:

| effort | request 3 reasoning | request 4 reasoning | boundaries |
|---|---|---|---|
| provider default | R1 | R1, R3 | none |
| explicit (high) | none, and no thinking setting | R3 | one `reasoning_left_out` before request 3 |

#### Scenario S-42: No supported block for the tail marker
**Traces to**: User Story 8, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a built request in which every block at a position with no pending tool call is a thinking block or an empty text block, with no system prompt and no tools
- **When** cache markers are placed
- **Then** no marker is placed at all, and the request is still sent

#### Scenario S-43: Technical detail depends on Verbose chat at delivery
**Traces to**: User Story 12, Acceptance Scenarios 3 and 4
**Category**: Edge Case
- **Given** no fallback model and the stand-in refusing the main model, with Verbose chat **off**
- **When** the rejected-request message arrives, and the user then switches Verbose chat on
- **Then** the message shows no "Technical details" for that failure
- **And** after a reload the message appears once, again with no technical detail and no broken element
- **And** no raw provider error body is stored in the session

#### Scenario S-44: `request_rejected` survives every carrier
**Traces to**: User Story 13, Acceptance Scenario 2
**Category**: Happy Path
- **Given** a saved fallback note with `unavailable_code = request_rejected`
- **When** it travels as a raw live frame through `parseFrameSafe`, as a raw replay frame through `parseFrameSafe`, and as a raw REST history page through `historyWireMessage` and the history projection
- **Then** each path accepts it, and each shows the sentence "Answered by the Fallback model (X) because Y rejected the request." once
- **And** none produces the malformed-item placeholder or a dropped-frame diagnostic

#### Scenario Outline S-45: Goal-authoring rubric lifecycle
**Traces to**: User Story 2, Acceptance Scenario 6
**Category**: Alternate Path
- **Given** a session with an active goal that has no criteria yet
- **When** `<event>` happens before request `<n>`
- **Then** request `<n>` ends with `<added>`, and earlier notes are byte-identical

**Examples**:

| event | n | added |
|---|---|---|
| turn starts | 1 | one goal-authoring rubric note |
| `set_goal` registration fails (criteria still empty) | 3 | nothing |
| goal narrowing escapes after failed attempts (criteria still empty) | 4 | nothing |
| `set_goal` registration succeeds (criteria present) | 5 | one rubric withdrawal note |
| no active goal at turn start | 1 | no rubric note |

#### Scenario S-46: Fallback line is accessible and does not steal focus
**Traces to**: User Story 10, Acceptance Scenario 1; User Story 13, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a 320-pixel-wide browser window, keyboard focus in the composer, and model names of 60 characters
- **When** a rejected-request fallback line arrives
- **Then** focus stays in the composer
- **And** the line wraps with no horizontal scrolling, and its icon is hidden from assistive technology
- **And** the Verbose chat switch and any "Technical details" disclosure can be reached and operated by keyboard alone

---

## Test-Driven Development Plan

All tests are written first and shown red on the unchanged code: a saved narrow failing run with command, exit code and failing assertion (ADR T2). One test author owns all test phases. CHECK is a different instance on a different model.

### Test hierarchy

| Level | Scope | Purpose |
|---|---|---|
| Unit | the strict fake; adapter serialization and markers; eligibility; note rendering; the check | Each rule in isolation |
| Integration | agent turn → Anthropic adapter → strict fake over HTTP | Scenario retention, keep-out and boundary lists |
| E2E | browser → gateway → local stand-in provider | Visible fallback outcome |

### Test implementation order

Tests that assert note or instruction content compare bytes **between requests** (identity, kind, count), not exact wording, so they do not depend on the note texts that `prometheus-prompt-engineer` pins before RED (Ambiguity 1). The browser rows use the pinned browser stand-in (Ambiguity 7); retention claims rest only on the Go strict fake (`anthropictest`), never on the browser stand-in.

| Order | Test name | Level | Traces to | Description |
|---|---|---|---|---|
| 1 | `anthropictest/TestFake_HonestReplayNoError` | Unit | S-01 | Instrument: append-only replay passes |
| 2 | `anthropictest/TestFake_CatchesEachKnownEdit` (table) | Unit | S-16, S-20 | Edited first message, gap, reorder, changed same-message text, changed tool, added tool, removed note, re-sent left-out block; each fails |
| 3 | `anthropictest/TestFake_ModelSwitchDropsSilently` | Unit | S-26 | Unreadable blocks dropped, no error |
| 4 | `anthropictest/TestFake_RuleMutationProbes` | Unit | all | Each rule disabled makes its named test fail |
| 5 | `anthropic/TestBuildParams_ReplaysReceivedOrder` | Unit | S-04, S-06 | Ordered blocks, empty-text thinking |
| 6 | `anthropic/TestBuildParams_ErrorModeAndBeta` | Unit | S-01 | `"error"`, header present, never `drop_block`, never with thinking off |
| 7 | `anthropic/TestClassify_BindingRefusal` | Unit | S-21, S-24 | Captured live bodies classify; other 400s do not |
| 8 | `anthropic/TestContinuationGuard_OpenToolCallOnly` | Unit | S-15, S-20, S-41 | Preserved models: only the open tool call counts; an open call whose reply has no sendable reasoning withholds the setting under explicit effort only |
| 9 | `anthropic/TestLeaveOutReported` | Unit | S-15, S-20, S-41 | Withheld or off reports the left-out count; zero carried blocks reports nothing |
| 10 | `anthropic/TestMarkCache_TailPlacement` (table) | Unit | S-29, S-30, S-42 | Supported non-empty block only; thinking before an open call; empty text; no eligible block; marker count by lifetime and by presence of system and tools |
| 11 | `agent/TestTurnNotes_Lifecycle` (table) | Unit | S-07, S-08, S-11, S-45 | Clock, scratchpad, goal-authoring rubric (registration success, failed registration, narrowing escape, no goal) and manifest (first eligible request only) |
| 12 | `agent/TestReplayStamp_Eligibility` | Unit | S-12, S-13 | Generation rules; history shrink; request/reply timeline |
| 13 | `agent/TestAttemptCheck_DeclaredVsUndeclared` | Unit | S-16, S-17, S-19, S-40 | Classification by cause scope; log level; `alongside` field |
| 14 | `agent/TestAdmission_EditedReplyNotReplayable` | Unit | S-20 | Redaction and elision make the whole reply ineligible; no unredacted copy retained |
| 15 | `agent/TestInstructionsFrozenPerSeries` | Unit | S-10 | Bytes equal within a series; `instruction_renders` = 1 |
| 16 | `agent/TestReplayIntegration_SixSteps` | Integration | S-01, S-02, S-03 | Oracle retention over HTTP bodies; steering delivered once |
| 17 | `agent/TestReplayIntegration_Boundaries` (table) | Integration | S-12, S-13, S-14, S-15 | One boundary per cause; retention after, per the timeline rule |
| 18 | `agent/TestReplayIntegration_Attachments` | Integration | S-17, S-19 | Revocation, displacement, fallback presentation |
| 19 | `agent/TestReplayIntegration_Admission` (table) | Integration | S-20 | Every row of the S-20 table: exact reasoning identities per request and exact boundary list, for both effort settings |
| 20 | `agent/TestReplayIntegration_RefusalFallback` | Integration | S-21, S-22, S-23, S-24, S-25 | Chain, frame (`request_rejected`), note, effort untouched, Stop |
| 21 | `agent/TestReplayIntegration_Transitions` (table) | Integration | S-26, S-27, S-41 | Model and route switches; non-native reply holding the open call, both efforts |
| 22 | `agent/TestReplayIntegration_Restart` | Integration | S-05, S-09 | New series after restart; no notes persisted |
| 23 | `agent/TestReplayIntegration_LogsAndCounters` | Integration | S-14, S-31, S-32 | Lines per actual send, correlation fields, note counts, no content leaks, two concurrent sessions |
| 24 | `agent/TestReplayMutants` | Integration | S-01, S-16, S-40 | Always-strip, per-request system timestamp, no admission rule, reordered blocks, re-sent left-out block, guard scanning all tool calls, undeclared logged as declared, a declared cause excusing an unrelated part, a failed attempt used as baseline, a measurement counted as a send: each makes a named test fail |
| 25 | `src/store/chat/slices/provider-frames.binding-fallback.test.ts` | Unit (Vitest) | S-33, S-34 | Frame → note message, dedupe per pair |
| 26 | `src/components/chat/SystemMessageRows.provider-fallback-binding.test.tsx` | Unit (Vitest) | S-33, S-36 | Live and replay rows render the line once |
| 27 | `src/store/chat/slices/provider-frames.request-rejected.test.ts` | Unit (Vitest) | S-39 | Sentence per code; the live sentence for `request_rejected` equals the backend's saved sentence (shared expected string from this spec, not read from either implementation) |
| 28 | `tests/e2e/reasoning-refusal-fallback.spec.ts` | E2E | S-33, S-35, S-36, S-37, S-39, S-46 | Stand-in refuses the primary; line live, reload, reconnect, paged history; no duplicates; focus, keyboard and 320-pixel wrap |
| 29 | `tests/e2e/reasoning-refusal-no-fallback.spec.ts` | E2E | S-23, S-38, S-43 | Rejected-request message; Verbose on before delivery shows the disclosure; Verbose off at delivery, enabled later and reload show none; next message works |
| 30 | docs-verifier audit of the user documentation | Review | S-28 | No OpenRouter claim before U11; FD-8 and Verbose wording correct |
| 31 | `agent/TestReplayIntegration_EveryActualSend` | Integration | S-18 | Effort rejection → resend → fallback with a PDF and a request-size limit: every actual HTTP send captured; checked form equals sent body; preparation before check; failed attempts never baseline; size measurements produce no send, no line and no state change |
| 32 | `agent/TestReplayIntegration_CompoundChanges` (table) | Integration | S-40 | Each S-40 row: boundary line plus undeclared line with the right `part` and `alongside` |
| 33 | `agent/TestFallbackNote_RequestRejected` | Unit | S-21, S-39 | `fallbackUnavailableCode` precedence (bad model, retired, 400 rejection, other) and the saved sentence |
| 34 | `gateway/TestHistoryWireMessage_ProviderFallbackCodes` (table) | Unit | S-44 | A raw saved note with each code goes through `historyWireMessage`: `request_rejected` accepted, not a placeholder; `model_not_found` row marked [rider] |
| 35 | `src/lib/ws.provider-fallback-codes.test.ts` and `src/lib/api/sessions.history-provider-fallback.test.ts` | Unit (Vitest) | S-44 | Raw JSON (not pre-typed objects) through `parseFrameSafe` for both frames, and a raw REST page through the history projection, each yielding the line once |

### Test datasets

#### Dataset: Refusal classification

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | 400, `invalid_request_error`, "… is bound to a different conversation …" (captured live body) | Happy | reasoning refusal | S-21 |
| 2 | 400, `invalid_request_error`, model not found | Other 400 | not a refusal (`bad_model` path) | S-21 |
| 3 | 400, `invalid_request_error`, effort unsupported | Other 400 | not a refusal | S-24 |
| 4 | 400 with empty body | Empty | not a refusal | S-21 |
| 5 | 429 | Other status | not a refusal | S-21 |
| 6 | 400, refusal text in a different letter case | Case | not a refusal (exact documented phrase) | S-21 |

#### Dataset: Notes

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | Same minute, 2 requests | Zero change | no clock note added | S-07 |
| 2 | 12:59 → 13:00 | Minute edge | one clock note | S-07 |
| 3 | 23:59 → 00:00 | Day edge | one clock note | S-07 |
| 4 | Scratchpad empty at start | Empty | no scratchpad note | S-07 |
| 5 | Scratchpad with unicode and emoji items | Unicode | copied byte for byte | S-07 |
| 6 | Scratchpad cleared | Empty after set | withdrawal note | S-07 |
| 7 | Goal-narrowed first request | Conditional | no tool summary | S-08 |
| 8 | Prior reply holds an unanswered server tool call (synthetic) | Ordering | note in next user message | S-11 |
| 9 | Active goal, criteria empty, at turn start | Predicate true | one rubric note on request 1 | S-45 |
| 10 | Registration fails, criteria still empty | Predicate unchanged | nothing added | S-45 |
| 11 | Narrowing escapes, criteria still empty | Predicate unchanged | nothing added | S-45 |
| 12 | Registration succeeds | Predicate false | one rubric withdrawal note | S-45 |
| 13 | No active goal | Predicate false from start | no rubric note | S-45 |
| 14 | Manifest on, not narrowed, mid-turn `ToolSearch` load | Not re-sent | one manifest on request 1 only | S-08 |

#### Dataset: History shape and eligibility

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | 1-step turn | Min | no replay needed | S-01 |
| 2 | 6-step turn | Normal | full retention | S-01 |
| 3 | 40-step turn | Large | full retention | S-01 |
| 4 | Relief 100 → 20 entries | Shrink | next fresh block sent | S-13 |
| 5 | Two replies reuse one tool-call id | Identity | independent eligibility | S-12 |
| 6 | Tools boundary and admission edit in the same reply, explicit effort | Combined | edited reply unsent; one `tools` boundary and one `reasoning_left_out` boundary only if any eligible block remained to leave out | S-20 |
| 7 | Reasoning block with empty text | Empty | sent unchanged | S-06 |
| 8 | Two concurrent sessions | Concurrency | independent | S-32 |

#### Dataset: Admission edits

| # | Input | Effort | Boundary type | Expected | Traces to |
|---|---|---|---|---|---|
| 1 | Environment override secret in arguments | default | Security | redacted; reply's reasoning unsent; earlier reasoning sent; no boundary | S-20 |
| 2 | Environment override secret in arguments | explicit | Security | redacted; reply's reasoning unsent; earlier reasoning left out; one `reasoning_left_out` | S-20 |
| 3 | Arguments exactly at the size bound | explicit | Max | stored unchanged; all reasoning sent; no boundary | S-20 |
| 4 | Arguments one character over the bound | default | Max+1 | elided; reply's reasoning unsent; earlier sent; no boundary | S-20 |
| 5 | Arguments one character over the bound | explicit | Max+1 | elided; earlier reasoning left out; one `reasoning_left_out` | S-20 |
| 6 | Arguments with keys reordered by marshalling | explicit | Key order | not an edit; reasoning sent; no boundary | S-20 |
| 7 | Edited reply is reply 1 (nothing earlier) | explicit | Min | setting withheld; zero blocks left out; **no** boundary | S-20 |

#### Dataset: Transitions

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | Sonnet 5.5 → Opus 5.5 → Sonnet 5.5 | Model switch | no boundary; no error | S-26 |
| 2 | Opus 5.5 → Sonnet 5.5 (cannot read) | Unreadable | silently ignored by stand-in | S-26 |
| 3 | Native → OpenAI-compatible | Route switch | no native reasoning sent | S-27 |
| 4 | Native → older Claude with budget thinking | Validity | provider leaves out and reports; agent records boundary | S-15 |
| 5 | Native → OpenAI-compatible tool reply → native, default effort | Non-native open call | earlier native reasoning sent; no boundary | S-41 |
| 6 | Native → OpenAI-compatible tool reply → native, explicit effort | Non-native open call | earlier native reasoning left out; one `reasoning_left_out` | S-41 |

#### Dataset: Request preparation and actual sends

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | One plain attempt | Min | 1 send, 1 line, baseline = it | S-18 |
| 2 | Effort rejection → resend succeeds | Resend | 2 sends; first `rejected`; baseline = resend | S-18 |
| 3 | Effort rejection → resend error → fallback succeeds | Chain | 3 sends; baseline = fallback | S-18 |
| 4 | PDF fitting measures the body 3 times, then one send | Dry builds | 1 send, 1 line; no state change from measurements | S-18 |
| 5 | Every candidate fails | No success | n sends, all non-`ok`; baseline unchanged from the previous iteration | S-18 |
| 6 | Stop during a send | Cancelled | 1 line with `cancelled`; never baseline | S-18 |

#### Dataset: Combined changes

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | Tool load + system timestamp change | Cross-part | `tools` boundary + undeclared `system` | S-40 |
| 2 | Relief + changed description of an existing tool | Cross-part | `relief` boundary + undeclared `tools` | S-40 |
| 3 | Tool load + changed description of another existing tool | Same part, outside scope | `tools` boundary + undeclared `tools` | S-40 |
| 4 | Tool load + relief | Two declared | two boundary lines; generation rises once; no undeclared | S-12, S-40 |

#### Dataset: Cache marker

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | Ends with tool results and a clock note | Normal | tail on the note | S-29 |
| 2 | Text then open tool call | Open call | tail on that text | S-30 |
| 3 | Thinking then open tool call | Unsupported | tail on the earlier supported block | S-30 |
| 4 | Empty text, thinking, open call | Empty | tail on the earlier non-empty text | S-30 |
| 5 | Only thinking and empty text, no system, no tools | None eligible | no marker | S-42 |
| 6 | One-hour lifetime with system and tools | Lifetime | 3 markers | S-29 |
| 7 | One-hour lifetime with no tools | Absent part | 2 markers (system, tail) | S-29 |

#### Dataset: UI and history

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | `request_rejected` through live, replay and REST history | New value | accepted on all three; one line each | S-44 |
| 2 | `model_not_found` through REST history | Existing gap [rider] | accepted only if the rider is confirmed | S-44 |
| 3 | Model names of 60 characters at 320 pixels | Long text | wraps, no horizontal scroll | S-46 |
| 4 | Verbose on before delivery | Detail present | disclosure shown | S-38 |
| 5 | Verbose off at delivery, on later | Detail absent | no disclosure for that failure | S-43 |
| 6 | Reload after a rejected-request message | Replay | message once, no detail | S-43 |

### Regression test requirements

| Existing behaviour | Existing test | New regression test needed | Notes |
|---|---|---|---|
| Relief, recall, truncation and goal-narrowing product behaviour | existing `pkg/agent` relief, recall, truncation and goal tests | No | Must pass unchanged, apart from dated spec-change notes where they asserted the request-only note |
| Fallback once per chat per pair; live and replay wording; paged history; wrapping | `src/test/history-paging.provider-fallback.test.tsx`, `src/components/chat/SystemMessageRows.provider-fallback-wrap.test.tsx` | Yes: tests 25, 26, 34, 35 | Reasoning-refusal path and the new code |
| Verbose-only technical detail; no detail on replay | existing `src/lib/llm-error.ts` and error-frame tests | Yes: test 29 | Behaviour unchanged; now asserted on this path |
| `bad_model` and retired-model fallback sentences and hint | existing fallback note tests | No | Unchanged |
| A 400 moves to the next candidate (hotfix) | `pkg/providers/fallback_format_ruling_test.go`, `pkg/agent/format_fallback_ruling_test.go` | No | Dependency |
| Non-Anthropic providers and Bedrock requests | existing provider tests | Yes: S-27 | No signed carrier leaks |
| Hotfix earlier-turn strip tests | `pkg/providers/anthropic/thinking_binding_test.go` | Replaced | Deleted with the code (founder rule: delete superseded code); the rule is covered by S-03 |

---

## Functional Requirements

| ID | Requirement | ADR |
|---|---|---|
| FR-001 | Within one turn, each request MUST carry every reasoning block returned earlier in that turn and not left out at a boundary or by admission, in received order. | D1, D2 |
| FR-002 | The system MUST NOT send reasoning from earlier turns. | D1, D2, FD-1 |
| FR-003 | A steering message MUST NOT end eligibility of earlier reasoning in the turn. | D2 |
| FR-004 | Eligibility MUST be independent of message positions: a history that shrinks MUST NOT block reasoning produced afterwards. | D2 |
| FR-005 | A block left out once MUST NOT be sent again in the same turn. | D2, D8 |
| FR-006 | Each turn note (clock, scratchpad, goal-authoring rubric, manifest) MUST follow its row of the US-2 lifecycle table exactly: the goal-authoring rubric uses the `goalTurnRecordState` predicate (active goal with no criteria yet); the manifest appears once, at the first eligible request, and is not re-sent on a mid-turn load. Copies already sent MUST NOT be rewritten or removed during ordinary operation. | D3 (with erratum) |
| FR-007 | Notes MUST NOT be written to the session store. | D3 |
| FR-008 | The instruction content MUST be rendered once per turn and reused byte for byte, including after a boundary. | D4 |
| FR-009 | At a relief boundary, the pre-relief cleanup MUST remove only notes; ordinary relief eviction then runs unchanged; the notes MUST be reseeded once each. Steering and continuation controls MUST stay protected. | D3 |
| FR-010 | Each reply MUST be stored once in received order as the single authority for replay; replies MUST be sent back in that order. | D5 |
| FR-011 | A reply changed by admission (redaction, elision) MUST NOT have any of its reasoning sent, and no unredacted or full-length copy of its arguments may be kept. | D5 |
| FR-012 | Every actual send (plain, effort resend, fallback candidate) MUST be checked after its own preparation and before sending, and the sent body MUST equal the checked form. A body built only to measure size is not a send. | D6 |
| FR-013 | The comparison baseline MUST be the attempt that produced the newest eligible reply; a rejected, errored or cancelled attempt MUST NOT become the baseline. | D6 |
| FR-014 | A declared rewrite MUST record one boundary per cause at warn level. A cause excuses only the parts in its scope (cause-scope table). | D6, D11 |
| FR-015 | Any difference outside the scope of the declared causes, including one in the same attempt as a legitimate boundary, MUST leave out earlier reasoning, still send the request, and log `replay_undeclared_change` at error level with `part` and `alongside`. The system prompt is in no cause's scope. | D6 |
| FR-016 | Native requests to preserved-thinking models carrying reasoning MUST use explicit `"error"` mode with the beta header, and MUST NEVER use `"drop_block"`. | D7, FD-2 |
| FR-017 | A reasoning refusal MUST be classified separately, MUST NOT be treated as an effort rejection, MUST end eligibility of current reasoning, and MUST enter the configured fallback chain. | D7, FD-2, FD-5 |
| FR-018 | After a refusal, the existing fallback frame and saved note MUST be produced; with no candidate able to answer, the existing `provider_request_rejected` outcome MUST be shown. | D7 |
| FR-019 | For preserved-thinking models, the continuation guard MUST consider only the open tool call. A leave-out of at least one eligible block (provider-side or by the kept leave-out rule) MUST be reported and recorded as one `reasoning_left_out` boundary; a leave-out of zero blocks records none. | D8 |
| FR-020 | A model change MUST NOT be a boundary. Each route MUST send only its own reasoning carrier. | D9 |
| FR-021 | OpenRouter coverage MUST NOT be claimed in any document until U11 passes. | D9, FD-4 |
| FR-022 | The tail cache marker MUST sit on the last block of a supported type (non-empty text, image, document, tool result) at a position with no pending tool call, never on a thinking or empty text block, and none if no such block exists; notes MUST NOT be skipped. System and tools markers keep today's rule (one-hour lifetime only, and only when present). | D10 (with erratum) |
| FR-023 | Each actual send MUST log one `thinking_replay` line, and each turn one `replay_turn_summary`, at info, with the correlation fields and note counts of the log contract, numbers, fixed words and identifiers only. | D13 |
| FR-024 | The SPA MUST show the existing fallback line live, once per chat per model pair, and again once after reload or reconnect, for a reasoning-refusal fallback. | D7 |
| FR-025 | The SPA MUST show the existing rejected-request message when no candidate answers, and the next message MUST work. | D7 |
| FR-026 | The `request_rejected` value MUST be added to all three fallback carriers (contract-first). The backend MUST map a 400-rejection fallback to it and save "Answered by the Fallback model (X) because Y rejected the request."; the frontend MUST assemble the same sentence live. The line MUST read that sentence live, after reload and in paged history. | FD-6 |
| FR-027 | The request-only note marker and its helpers MUST be deleted with no shim; the flat "thinking first" serializer MUST be deleted. | D3, D5 |
| FR-028 | Tests MUST use an independent oracle: the scenario's declared boundaries and the stand-in's records, never the guard's own log. | ADR T3 |
| FR-029 | The user-facing documentation pages in the documentation TODO list MUST be updated in the same change and audited by docs-verifier. | root `CLAUDE.md` DoD |
| FR-030 | Across a model switch within a turn, the system MUST send eligible reasoning unchanged and MUST NOT remove it per model, relying on the documented provider behaviour that blocks a model cannot read are ignored without error. U13 (a real native main → native fallback → main transition) is the live evidence; U1 to U3 on two models are not. | D9 |
| FR-031 | When the open tool call's reply has no sendable reasoning (admission edit, or a reply from a model with no native reasoning): with an explicit effort, the thinking setting MUST be withheld and all earlier reasoning of the turn left out, recorded as one `reasoning_left_out` boundary if at least one block was left out; with provider-default effort, earlier eligible reasoning MUST still be sent and no boundary recorded. The loss MUST never be hidden and the configured fallback MUST never be bypassed. | FD-8, D5, D8 |
| FR-032 | The SPA MUST show technical detail for a rejected-request message only when Verbose chat was on at delivery, and MUST show the message without detail, and without a broken element, when it was off or after reload. Raw provider errors MUST NOT be stored for this. | D7 |
| FR-033 | The fallback line and rejected-request message MUST NOT move keyboard focus, MUST wrap at a 320-pixel width without horizontal scrolling, and the Verbose switch and "Technical details" disclosure MUST be keyboard-operable. | root `CLAUDE.md` DoD |
| FR-034 | Note and steering accounting MUST be content-free: per-send note counts by kind, `notes_other_series` = 0, and per-turn `notes_added_<kind>`, `instruction_renders` and `steering_delivered`. | D3, D13 |

## Success Criteria

- **SC-001**: In integration tests, retention equals the oracle in 100% of requests across all scenarios, with zero undeclared events in every scenario that does not inject a change. Scenarios that inject one (S-16, S-40) log exactly their expected `replay_undeclared_change` lines, and the probe run in S-16 fails as specified.
- **SC-002**: Every mutant listed in test 24 makes at least one named test fail.
- **SC-003**: U1: on Claude Sonnet 5.5 and Claude Opus 5.5, in one turn with at least 6 sequential `thinking_replay` lines with `outcome=ok` and at least one with `returned > 0` before the last, `thinking_replay.sent` at each send equals the sum of `returned` over the earlier sends of that turn, with zero `replay_boundary` lines, zero fallback lines and zero 400 responses. A run where every `returned` is 0 or with fewer than 6 sends is "not demonstrated", never PASS.
- **SC-004**: U3: exactly one `replay_boundary cause=tools`, and on the two following sends, each with `returned > 0` on the first, `sent` equals the blocks returned since the boundary.
- **SC-005**: U12 and U12b: the line "Answered by the Fallback model (X) because Y rejected the request." is visible live, after reload and in paged history, exactly once, in a real browser.
- **SC-006**: Zero log lines contain prompt text, a signature, tool arguments or raw provider error bodies (scanned in test 23).
- **SC-007**: U9: with its prerequisites recorded as met, `llm_usage cache_read` is above zero on each send whose previous send wrote the cache with no boundary between them.
- **SC-008**: docs-verifier reports zero FALSE claims on the updated pages.
- **SC-009**: U13: within one turn, main → fallback → main on two native Claude models, with zero `replay_boundary` lines, zero 400 responses, and the return send's `sent` equal to the sum of `returned` over the earlier sends.

## Traceability Matrix (ADR decision → requirement → scenario → test → UAT row)

| ADR | Requirement | User story | Scenarios | Tests (order) | UAT |
|---|---|---|---|---|---|
| D1, D2 | FR-001, FR-002 | US-1 | S-01, S-03, S-05, S-06 | 1, 12, 16, 22 | U1, U2, U8 |
| D2 | FR-003 | US-1 | S-02 | 16 | U5 |
| D2 | FR-004 | US-3 | S-13 | 12, 17 | U7 |
| D2, D8 | FR-005 | US-3 | S-12, S-15 | 2, 9, 17, 24 | U3 |
| D3 | FR-006 | US-2 | S-07, S-08, S-11, S-45 | 11 | U4 |
| D3 | FR-007 | US-2 | S-09 | 22 | U2 |
| D4 | FR-008 | US-2 | S-10 | 15 | U2 (`instruction_renders`=1 only; the edit itself is automated only) |
| D3 | FR-009 | US-3 | S-13 | 17 | U7 |
| D5 | FR-010 | US-1 | S-04, S-06 | 5 | U1 |
| D5 | FR-011 | US-5 | S-20 | 14, 19 | (automated only; see Ambiguity 3) |
| D6 | FR-012 | US-4 | S-18 | 31 | U12 |
| D6 | FR-013 | US-4 | S-12, S-18 | 13, 17, 31 | U3 |
| D6, D11 | FR-014 | US-3 | S-12, S-14, S-17, S-19 | 13, 17, 18 | U3, U6, U7 |
| D6 | FR-015 | US-4 | S-16, S-40 | 13, 24, 32 | — (defect path) |
| D7 | FR-016 | US-6 | S-01 | 6 | U1 |
| D7 | FR-017 | US-6 | S-21, S-22, S-24 | 7, 20 | U12 |
| D7 | FR-018 | US-6 | S-21, S-23, S-25 | 20 | U12 |
| D8 | FR-019 | US-3 | S-15 | 8, 9, 17 | U3 |
| D9 | FR-020 | US-7 | S-26, S-27 | 3, 21 | U10, U13 |
| D9 | FR-021 | US-7 | S-28 | 30 | U11 |
| D10 | FR-022 | US-8 | S-29, S-30, S-42 | 10 | U9 |
| D13 | FR-023 | US-9 | S-14, S-18, S-31, S-32 | 23, 31 | U1 to U9 (evidence lines) |
| D7 | FR-024 | US-10, US-11 | S-33, S-34, S-35, S-36, S-37 | 25, 26, 28 | U12 |
| D7 | FR-025 | US-12 | S-23, S-38 | 29 | U12 |
| FD-6 | FR-026 | US-13 | S-39, S-44 | 27, 28, 33, 34, 35 | U12b |
| D3, D5 | FR-027 | US-2 | S-07 | 11, 5 | — |
| T3 | FR-028 | US-4 | S-16 | 1 to 4, 24 | — |
| DoD | FR-029 | US-7 | S-28 | 30 | — |
| D9 | FR-030 | US-7 | S-26 | 3, 21 | U13 |
| FD-8, D5, D8 | FR-031 | US-5, US-7 | S-20, S-41 | 8, 9, 19, 21 | U11 (b) (non-native fallback return, both efforts) |
| D7 | FR-032 | US-12 | S-38, S-43 | 29 | U12 (c), (d) |
| DoD | FR-033 | US-10, US-13 | S-46 | 28 | U12 (e) |
| D3, D13 | FR-034 | US-2, US-9 | S-31 | 23 | U2, U4, U5 |

Completeness check: every FR has at least one scenario and one test. Every scenario S-01 to S-46 appears in at least one row.

---

## Reachability

| Question | Answer | Evidence |
|---|---|---|
| Who invokes it? | Every agent turn whose model is a Claude model reached through the Anthropic provider; no setting, no new tool. | `callProviderOnce` → `runProviderAttempt` is on every turn's path (3 call sites). |
| New agent tool or policy entry? | None. No tool registration is needed. | Not a tool. |
| What the user sees | The existing fallback line in the chat (`SystemMessageRows` → `ProviderFallbackNoteLine`), now naming the rejection, live, after reload and in paged history; the existing rejected-request message; otherwise agents that no longer fail or lose reasoning. | `src/components/chat/SystemMessageRows.tsx`; `src/store/chat/slices/provider-frames.ts`; `src/lib/api/sessions.ts` |
| What the operator sees | `replay_boundary` (warn), `replay_undeclared_change` (error), `thinking_replay` and `replay_turn_summary` (info) in `$OMNIPUS_HOME/logs/gateway.log`. | FR-014, FR-015, FR-023 |
| Is the test plan executed? | No. Written at spec time; RED, GREEN and CHECK execute it; UAT runs on the exact candidate commit. | Process |

Delivery is reported in two separate lines: "code correct and tested", and "reachable by a user or agent" (U1, U12 and U12b evidence). The guarantee is scoped to the native Anthropic preserved-thinking route; the shared entry points do not certify other hosts or OpenRouter (FD-4).

---

## Spec-time UAT rows (hands-on, exact candidate commit)

**Common setup (every row):**
1. Build the exact candidate commit and start a standing UAT instance with `OMNIPUS_LOG_LEVEL=info`. Record the commit SHA. Paid rows (U1 to U9, U11, U13) also record the founder's approval receipt for that run; no paid route is implied by this spec.
2. Agent "UAT Append-only": provider `anthropic` with the founder's key, model `claude-sonnet-5-5` (a second run on `claude-opus-5-5` where a row says so). Reasoning effort set to an explicit level other than Off, unless the row says "default effort". Fallback models only where the row says so.
3. Tools, checked in the agent's Tools panel before the run: `read_file` is available from turn start (it is an always-sent tool, `pkg/tools/manifest.go`); `bash` is set to **Ask** for this agent and its "Never auto-approve" switch is on, so every `bash` step waits for the tester's approval. These approval prompts are the **synchronization points** used by U4 to U6.
4. The workspace holds files `a.txt` to `f.txt`, one line each, and for U7 the seed files named there.
5. Evidence: a screenshot with the workspace and agent visible, plus an extract of the named log lines from `$OMNIPUS_HOME/logs/gateway.log` (they carry no prompt text). Setup receipts are kept apart from the product verdict.
6. Tester and validator use separate instances and accounts and do not confer before ruling (root `CLAUDE.md`, "Hands-on pipeline").
7. **Browser stand-in** (U12, U12b) and **fault proxy** (U11, U13): `node tests/e2e/fixtures/anthropic-standin-provider.mjs --port <p> --mode <mode>`, the instance's `anthropic` provider `api_base` pointed at it (Ambiguity 7). Its request log (`GET /__standin/log`) is part of the evidence.
8. A row whose evidence is incomplete, or whose preconditions did not hold (for example no reasoning returned), is "not demonstrated", never PASS.

| Row | Steps | PASS when |
|---|---|---|
| U1 | New chat. Send: "Read a.txt, b.txt, c.txt, d.txt, e.txt and f.txt one at a time with separate read_file calls, waiting for each result before the next, then tell me all six lines." Repeat in a new chat on Opus 5.5. | SC-003: at least 6 sequential `thinking_replay` lines with `outcome=ok` in the turn; `returned > 0` on at least one send before the last; at each send, `sent` equals the sum of `returned` over the earlier sends of the turn. The answer lists the six lines. Zero `replay_boundary`, zero `replay_undeclared_change`, no fallback line, no 400 in the log. |
| U2 | In the U1 chat, send U1's prompt twice more, as two further turns. | Each turn meets U1's PASS. The first `thinking_replay` of each new turn shows `sent=0` and `notes_other_series=0`; every `thinking_replay` of the run shows `notes_other_series=0`; each `replay_turn_summary` shows `instruction_renders=1`. |
| U3 | New chat. Precondition: `list_skills` is Allow for this agent and is not an always-sent tool (it is loaded on demand). Send: "Use ToolSearch to load the list_skills tool, call it once, then read a.txt and b.txt with separate read_file calls." Run once with explicit effort and once with default effort. | In each run: exactly one `replay_boundary cause=tools`; a `ToolSearch` call is visible in the chat before the `list_skills` call; on the two read sends after the boundary, `returned > 0` on the first, and `sent` equals the blocks returned since the boundary; zero undeclared; no 400. |
| U4 | New chat. Send: "Run `cat a.txt` with bash, then `cat b.txt`, then `cat c.txt`, one command per step." Approve the first prompt at once. Wait at the second prompt until the system clock's minute changes, then approve. Approve the third prompt within the same minute. Record the clock time of each approval. | `replay_turn_summary.notes_added_clock` = 1 + the number of minute changes between consecutive sends, computed from the recorded approval times (expected 2). Each `thinking_replay.notes_clock` equals the number added so far. Zero boundaries, zero undeclared. |
| U5 | New chat. Send U4's prompt. At the approval prompt for `cat c.txt`, before approving, type "Also count the characters of each line." and send it; then approve. | The final answer includes the character counts; the steering text appears once in the chat; `replay_turn_summary.steering_delivered=1`; zero boundaries; `sent` keeps growing across the sends after the steering. |
| U6 | New chat. Send: "Run `sleep 20; cat c.txt` with bash, then `cat d.txt`." (a) Approve the first prompt and press Stop once while the sleep is running. (b) New chat, same prompt; approve, and press Stop twice while the sleep is running. | (a) The running command finishes or is shown as stopped; no tool card is created after the Stop press (the `cat d.txt` prompt never appears); a final summary arrives; one `replay_boundary cause=graceful_stop`. (b) The turn ends in the stopped state, with no fallback line and no further send in the log. |
| U7 | Agent with `context_window_override` set to the value recorded in the UAT runbook (owner: the implementing backend lead, who calibrates it before UAT so that the seed below triggers exactly one relief), and the default tool-result share. Seed files `big1.txt` to `big3.txt` of the sizes in the runbook. Send: "Read big1.txt, big2.txt and big3.txt one at a time, then read a.txt and b.txt, then summarise." While the second read runs, send the steering message "Also say which file was longest." | Exactly one `replay_boundary cause=relief`; the `messages` field of `thinking_replay` drops at the send after it (history actually shrank); the steering message is answered once (`steering_delivered=1`); on the two sends after the boundary, `sent` equals the blocks returned since the boundary; zero undeclared. Zero or two relief boundaries: "not demonstrated"; recalibrate and rerun. |
| U8 | Run U1. Restart the gateway between turns. Send U1's prompt again in the same chat. | The new turn completes; its first `thinking_replay` shows `sent=0`; no refusal. This is between-turn restart evidence only, not interrupted-turn evidence. |
| U9 | Run U1 on a prompt whose system prompt and tools exceed the model's minimum cacheable length (taken from Anthropic's prompt-caching page at run time and recorded), with sends under 5 minutes apart, the same model, route and tools, and no boundary. | The first send's `llm_usage` shows `cache_write > 0` (the cache was written); every later send whose previous send wrote the cache shows `cache_read > 0`. Any precondition not met: "not demonstrated". No growth-per-step claim. |
| U10 | Non-Anthropic regression. Default: automated with the scripted provider. A paid live route runs only with the founder's approval receipt for that run; DeepSeek additionally needs explicit consent. | Automated: test 21 green on the candidate. Live (only if approved): one tool turn completes, with no native reasoning sent to that route. |
| U11 | OpenRouter acceptance, paid, separately approved (FD-4). (a) Agent on OpenRouter's Claude Sonnet 5.5 model (exact id from the OpenRouter model list at run time, recorded); run U1's prompt. (b) Native Sonnet 5.5 as main and the OpenRouter model as fallback; the fault proxy in `inject-400` mode rejects the main model's second send with a non-binding 400; run U1's prompt once with explicit effort and once with default effort. (c) Outside the product, a scripted probe sends one captured OpenRouter conversation twice: verbatim, then with the system prompt changed. | (a) Each later send's captured request carries the earlier sends' reasoning details; zero errors. (b) Native → OpenRouter → native happens within the turn: the proxy log shows the injected 400, the fallback answers send 2, and send 3 goes back to native. Explicit effort: send 3 shows one `replay_boundary cause=reasoning_left_out` and no 400 from Anthropic. Default effort: send 3 shows no boundary; if Anthropic returns a 400 there, the fallback line appears (never silent) and the result is recorded as evidence for Ambiguity 4, not PASS. One fallback line per run. (c) Verbatim succeeds, and the changed one is refused or reports a drop. If (c) shows no check at all, the result is "OpenRouter: not applicable", not PASS. The documentation claims OpenRouter coverage only after PASS. |
| U12 | Unpaid. Browser stand-in in `refuse-main` mode (refuses every main-model request that carries reasoning with the documented binding 400; serves the fallback model normally). Fallback model configured. (a) Send U1's prompt. (b) Reload the page. (c) Remove the fallback model; switch Verbose chat **on**; send the prompt again. (d) Switch Verbose chat **off**; send the prompt again; after the message arrives switch Verbose on; then reload. (e) At a 320-pixel window width, with focus in the composer, repeat (a) in a new chat. | (a) "Answered by the Fallback model (X) because Y rejected the request." appears live, once; the answer appears once; one `replay_boundary cause=binding_rejected`. (b) After the reload, the same line once, in the same place. (c) "We sent the model provider a request it rejected (HTTP 400: Bad Request; format). Open Verbose chat for technical details." with a "Technical details" disclosure that opens by keyboard; restore the fallback and a second message completes. (d) The message shows no technical detail, neither after switching Verbose on nor after the reload, and nothing broken in its place. (e) Focus stays in the composer; the line wraps with no horizontal scrolling. |
| U12b | Unpaid, mandatory (FD-6). (a) As U12 (a). Then send short messages (stand-in `healthy` mode) until the line is no longer in the first loaded page of history (the tester confirms the line is absent after reopening the chat until scrolling back loads an earlier page); reopen the chat and scroll back to it. (b) New chat with the stand-in in `rate-limit-main` mode (main model answers 429); send a message. | (a) The line reads "Answered by the Fallback model (X) because Y rejected the request." live, after reopening, and when loaded by scrolling back, once each time, and never as a placeholder. (b) The line reads "… because Y was unavailable." (unchanged wording for other causes). |
| U13 | Paid, separately approved. Native Sonnet 5.5 main, native Opus 5.5 fallback, explicit effort. Fault proxy in `inject-400` mode rejects the main model's second send with a non-binding 400 (no cooldown follows a 400). Run U1's prompt. | SC-009: send 2 goes to the fallback and send 3 back to the main model within the turn (proxy log and `thinking_replay.model`); zero `replay_boundary`; zero 400 from Anthropic (the injected one is identified in the proxy log); send 3's `sent` equals the sum of `returned` over the earlier sends; one fallback line reading "… because Y rejected the request." |

---

## Documentation TODO (user-facing pages; drafted by the implementing lead, audited by docs-verifier)

| Page | Section | Change |
|---|---|---|
| `docs/operations/observability.md` | "Request layout" | Replace the hotfix text: notes follow their lifecycle and are kept for the turn; instructions are fixed per turn; earlier turns' reasoning is not sent; `"error"` mode replaces `"drop_block"`; boundary causes and their scope; an undeclared line can appear next to a boundary and is still a defect. The four lines with levels and fields, including the correlation fields (session, turn, iteration, attempt), that `thinking_replay` is written once per actual send including rejected ones and never for size measurements, and that note evidence is given as counts, never content. |
| `docs/operations/observability.md` | "Model-call cache accounting" | The tail cache marker sits on the last supported block (never thinking or empty text); the cache-hit conditions (minimum length, a prior write, 5-minute lifetime, same model, route and tools, no boundary); no growth promise. |
| `docs/providers-and-models.md` | the fallback rules ("A fallback is not used for every error", as edited by the hotfix) | A reasoning refusal is one of the rejected requests that move to the next Fallback model, and the line says "… because Y rejected the request."; afterwards the turn continues without the earlier reasoning. With an explicit effort, a fallback reply from a model without native reasoning also costs the earlier reasoning when the turn returns to the main model (counted). No OpenRouter claim (FR-021). |
| `docs/troubleshooting.md` | "The provider rejects your model requests" and the `HTTP 400 … format` row | What the user sees: the "rejected the request" fallback line live, after reload and in history, or the rejected-request message with no fallback. To see technical detail, switch on Verbose chat **before** reproducing the failure; it is not recovered afterwards or after reload. How to find `replay_boundary` and `replay_undeclared_change` in the log; an `undeclared` line is a defect to report. |
| `docs/tools.md` | "Loaded tools stay with the conversation" | One sentence: loading a tool mid-turn costs the reasoning before it in that turn (FD-3). Tool availability and permission checks are not frozen by this: a Deny or removal still applies on the next step. |
| `docs/security.md` | "Entering a secret from a chat" | One sentence, scoped: when admission redacts or shortens a tool call, that reply's reasoning is not sent back (and, with an explicit effort, nor is the earlier reasoning of that turn). Filtering itself stays best-effort and can be switched off, as the page already says. |
| `docs/agents.md` | where instruction files (`AGENT.md`) are described | Cross-reference: edits to instruction files take effect on the next turn, not mid-turn (link to the observability page). |
| Internal (not user-facing) | `docs/internal/specs/prompt-caching-spec.md` User Story 3; ADR "Context overflow …" and ADR-071 dated amendments; `docs/internal/architecture/AS-IS-architecture.md` | As listed in the ADR. |

---

## Ambiguity Warnings

| # | What's ambiguous | Likely agent assumption | Resolution |
|---|---|---|---|
| 1 | Exact wording of the minute clock, withdrawal and rubric-withdrawal notes | Invent short text | `prometheus-prompt-engineer` pins the wording **before RED**. Tests compare bytes between requests (identity, kind, count), not exact text, so the oracle does not depend on the wording. |
| 2 | The relief fixture for U7 | Guess a config value | Named: per-agent `context_window_override` plus seed files `big1.txt` to `big3.txt`. Owner: the implementing backend lead calibrates the value and sizes before UAT so that exactly one relief fires, and records them in the UAT runbook; team-lead checks the record before UAT. Until recorded, U7 is not executable. |
| 3 | A live UAT row for admission edits (secret in a tool call) | Skip it, or induce a real secret | Kept automated only (S-20, both efforts), because forcing a model to write a secret into a tool call is unreliable live and must not be induced with a real secret. The same open-call mechanism is exercised live by U11 (b) with a non-native fallback reply. |
| 4 | Whether the real API accepts (i) the explicit-effort request with the thinking setting withheld, and (ii) the default-effort request that sends earlier reasoning while the open tool call's reply has none | Assume always | ❓ Unknown. Evidence: U3 (both efforts, after a tools boundary) and U11 (b) (both efforts, after a non-native fallback reply). A refusal there goes to the fallback with a visible line (FR-017, FD-5) and is recorded as evidence, not PASS; a recurring refusal goes to the founder. |
| 5 | The hotfix fix round's final refusal classification, effort-resend error precedence, recovered-rejection warning, and the classification symbol for "an HTTP 400 rejection" that FD-6's mapping uses; also that a 400 still does not cool the main model down | Assume they match FR-017 and S-22 | Record the landed SHA; the test author re-reads those parts of the landed code before RED. This spec certifies none of the unfinished round. |
| 6 | OQ-1 and OQ-2 | — | Resolved: FD-6 and FD-7. |
| 7 | The runnable stand-in for the browser rows and the fault proxy | Reuse an e2e mock ad hoc | Pinned. One plain-JavaScript module, `tests/e2e/fixtures/anthropic-standin-provider.mjs`, written by the test author before RED. It exports a start function for tests 28 and 29 (in-process, like the other `tests/e2e/fixtures/*-provider.ts` fixtures) and runs from the command line for U11 to U13 (`node … --port <p> --mode <mode>`). It speaks the Anthropic Messages API: JSON for non-streamed calls and the documented server-sent-event sequence for streamed calls. Modes: `healthy` (scripted replies), `refuse-main` (documented binding 400 for main-model requests that carry reasoning), `rate-limit-main` (429 for the main model), `inject-400` (forwards to `https://api.anthropic.com` with the caller's key and answers the main model's Nth send with a non-binding 400; N set by `--nth`, default 2). Control: `POST /__standin/mode`, `POST /__standin/reset`, `GET /__standin/log` (per-request model, mode, outcome; never bodies). It does not enforce the prefix check; retention claims rest only on the Go strict fake. |

## Evaluation Scenarios (Holdout)

> For post-implementation evaluation only. Not used in the TDD plan or the traceability matrix.

- **Happy 1**: a 10-step refactoring task on a real repository with Opus 5.5. Expected: completes; every step after the first carries the earlier reasoning; no fallback line.
- **Happy 2**: a goal-driven turn that widens its tools after step 1. Expected: one tools boundary; the tool summary appears once.
- **Happy 3**: a 3-turn conversation on Sonnet 5.5 with a long tool loop in each. Expected: no refusals; each turn starts with no earlier reasoning.
- **Error 1**: a refusal forced by the stand-in with no fallback. Expected: the rejected-request message; the next message works.
- **Error 2**: a build with a deliberately injected per-request timestamp in the system prompt. Expected: an error-level undeclared line per request, and the test suite fails.
- **Edge 1**: a turn that crosses midnight during a long loop. Expected: one clock note at 00:00 and no boundary.
- **Edge 2**: two browser tabs on the same chat during a refusal fallback. Expected: one line in each tab, once.

## Assumptions

- The hotfix fix round lands before RED, with refusal classification and the effort-resend fix as FR-017 needs.
- The Anthropic documentation fetched on 2026-12-03 and 2026-12-04 is current when GREEN starts; the test author re-fetches the prefix-check page before RED.
- No cross-turn behaviour changes (FD-1).
- The browser stand-in and fault proxy are the pinned module of Ambiguity 7.
- A 400 rejection does not cool the main model down (verified at `b2ce84cfe`; re-checked on the landed SHA).
- Anthropic's prompt-caching rules (thinking blocks and empty text cannot carry a marker) are as fetched on 2026-12-04; the test author re-fetches the page before RED.

## Clarifications

### 2026-12-04
- Q: Scope of reasoning retention? → A: within one turn only (FD-1).
- Q: Production refusal behaviour? → A: error mode, then the configured fallback with the visible line (FD-2).
- Q: Tool-set changes? → A: accepted boundary, logged and counted; no beta now (FD-3).
- Q: OpenRouter? → A: real signed-replay and transition test first (FD-4).
- Q: Fallback line wording? → A: "Name the rejection." (FD-6; spec grill round 1, Q1.)
- Q: Editable instruction files in the system prompt? → A: "Separate issue." Filed as #2081 (FD-7; spec grill round 1, Q2.)
- Q: Extra reasoning loss after an edited tool reply when effort is set? → A: "Accept the extra loss." (FD-8; spec grill round 1, Q3.)

---

## Review resolution (spec grill round 1, `efc9222d5`)

All 9 MAJOR and 6 MINOR findings and the observation are accepted; none is disputed. Founder answers used: FD-6, FD-7, FD-8.

| Finding | Change | Section(s) |
|---|---|---|
| MAJ-001 admission vs continuation | Founder FD-8 applied. Explicit effort: the request after an edited reply leaves out all earlier reasoning as one counted `reasoning_left_out` boundary; default effort: earlier reasoning is still sent (code at `b2ce84cfe`: `applyEffort` returns early with no requested effort; `bindReplayedThinking` strips only when the setting is withheld, off or a budget). Non-native fallback reply covered by the same rule (ADR D8). Exact identities per request and effort; validity of both shapes stays Unknown with a visible fallback as the safety net. | FD-8; US-5; US-7 AS-4; S-20; S-41; FR-011, FR-019, FR-031; datasets "Admission edits" and "Transitions"; tests 8, 9, 14, 19, 21; Ambiguity 4; U3, U11 (b) |
| MAJ-002 goal note | Renamed to the goal-authoring rubric with the real predicate (`goalTurnRecordState`: active goal, no criteria yet); withdrawal on successful registration or goal end; nothing added on failed registration or narrowing escape. Manifest at the first eligible request, not "request 2". ADR D3 gets a dated erratum. | US-2 lifecycle table and AS-6; S-08; S-45; FR-006; dataset "Notes" rows 9 to 14; test 11 |
| MAJ-003 S-18 had no test | New test 31 captures every actual send in effort rejection → resend → fallback with a PDF and a size limit; checks preparation-before-check, body equality, failed attempts never baseline, size measurements never a send. | S-18; FR-012, FR-013; test 31; dataset "Request preparation and actual sends"; matrix |
| MAJ-004 boundary hides unrelated change | Cause-scope table; the system prompt is in no cause's scope; unrelated differences are logged as undeclared with `alongside`; compound cases added. | US-4 AS-4; machine-verifiable "Declared causes and their scope"; S-40; FR-014, FR-015; test 32; test 24 mutants; dataset "Combined changes" |
| MAJ-005 carriers and OQ-1 B | OQ-1 decided (FD-6), so the B condition is gone. Contract-first section covers all three carriers and both inline AsyncAPI copies, backend-lead ownership, regeneration and mapping precedence; raw-frame and history-path tests. The existing `model_not_found` gap is a rider proposal for team-lead. | "Contract and data changes"; "Rider proposal for team-lead"; US-13; S-39, S-44; FR-026; tests 27, 33, 34, 35; U12b |
| MAJ-006 logs cannot prove claims | Correlation fields (session, turn, iteration, attempt), one `thinking_replay` per actual send with `outcome`, size measurements excluded (AQ1 answered A), content-free note counts and `notes_other_series`, `instruction_renders`, `steering_delivered`, `messages`. U2 no longer infers note absence from a zero defect count. | Machine-verifiable "Correlation" and "Log lines"; US-9; S-31, S-32; FR-023, FR-034; U2, U4, U5, U7 |
| MAJ-007 cache marker on unsupported block | Tail marker on the last supported, non-empty block with no pending call; none if absent; marker count by lifetime and presence of system and tools (verified in `markCache`: system and tools only at one hour). Doc rule re-fetched. U9 prerequisites. ADR D10 gets a dated erratum. | US-8; S-29, S-30, S-42; FR-022; test 10; dataset "Cache marker"; U9; SC-007 |
| MAJ-008 UAT can pass without proof | U1 needs at least 6 sequential sends and nonzero reasoning; "not demonstrated" rule; real native → native → native transition in new U13 via the pinned fault proxy injecting a non-binding 400 (no cooldown follows a 400, verified at `b2ce84cfe`); U3 names `list_skills` and both efforts; approval prompts as synchronization points for U4 to U6; U7 fixture named with owner; FR-030 evidence moved to U13. | UAT common setup; U1 to U13; SC-003, SC-004, SC-009; FR-030; Ambiguity 2 and 7 |
| MAJ-009 detail already discarded | Verbose on before the diagnostic step; off-at-delivery, enabled-later and reload outcomes specified without storing raw errors; state and journey table. | US-12 AS-3, AS-4; "UI states and user journey"; S-38, S-43; FR-032; test 29; U12 (c), (d) |
| MIN-001 timing prose | Timeline rule (request k vs reply k) applied to US-3, the behavioural contract, S-12, S-13, S-15, S-20; notes-only removal scoped to the pre-relief cleanup. | US-3; Behavioural Contract; Edge Cases; FR-009 |
| MIN-002 manifest lifecycle | Note-by-note lifecycle table; manifest not re-sent on a mid-turn load. | US-2; FR-006; S-08 |
| MIN-003 SC-001 vs S-16 | SC-001 limited to non-injected scenarios; S-16 has an expected diagnostic and a separate expected failing probe. | SC-001; S-16; machine-verifiable "Tests" |
| MIN-004 security framing | OQ-2 removed (FD-7, #2081, no premise asserted); security doc promise scoped to an actual admission edit; new security and user-promises section. | FD-7; "Security and user promises"; Documentation TODO (`docs/security.md`) |
| MIN-005 accessibility and catalogue | Accessibility and keyboard section (no new announcement, no focus steal, keyboard path, 320-pixel wrap); catalogue review recording reuse. | "Accessibility and keyboard"; "Design-system catalogue review"; S-46; FR-033; test 28; U12 (e) |
| MIN-006 Go version | Refers to the checked-out `go.mod` directive instead of copying a number. | Prerequisites |
| OBS-001 server-tool case | S-11 labelled synthetic protocol conformance; no server-tool support to be added. | Edge Cases; S-11; dataset "Notes" row 8 |
| AQ2 fixtures | Answered A: one pinned runnable stand-in and fault proxy, with modes, streaming and reset controls. | Ambiguity 7; UAT common setup item 7 |
| Structural: riders | Rider confirmation recorded as Unknown; one rider proposed to team-lead. | Header; "Rider proposal for team-lead" |
| Docs refinements | Observability correlation and counting, Verbose-first in troubleshooting, scoped security sentence, tools sentence on permissions, `docs/agents.md` cross-reference. | Documentation TODO |
