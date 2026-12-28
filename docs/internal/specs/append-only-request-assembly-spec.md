# Feature Specification: Append-only request assembly (keep Claude's reasoning within a turn)

**Created**: 2026-12-04
**Status**: Draft (grill rounds 1 and 2 fixed; updated 2026-12-25 with the ADR amendment, see "Update, 2026-12-25")
**Epic**: elicify-ai/omnipus#2079, "Epic: Anthropic reasoning replay and prompt caching (reliable long agent turns)" (P1). Related items there: #654, #943, #815, #1323, #1456, #2333 (Claude 5.6 fix) and #2081 (out of scope here, see FD-7). #750 and #2032 are closed.
**Input**:
- The ADR `docs/internal/architecture/ADR-20261203-append-only-request-assembly.md`, decisions D1 to D13, with its erratum of 2026-12-04 and its **amendment of 2026-12-25 (A1 to A10)**.
- The founder decisions of 2026-12-04 (table below).
- The ADR grill round on `96abad482` and the spec grill rounds on `efc9222d5` and `6e2ae5275`; every finding is answered in the "Review resolution" sections at the end.
- Code read at `release/v0.1.1` `f5fa94e1d` and the hotfix at `b2ce84cfe`; the parts named in the ADR amendment were re-read at `65a37d790` (2026-12-25).

**Depends on:**
1. The hotfix. **Landed** on `release/v0.1.1`: `8b8a27ce7` (#2107) and `4d0192aa8` (#2122).
2. #2333, the Claude 5.6 fix, in the same adapter files. It lands first.
3. **The landed second part of #1604**, for the fallback carriers (`contracts/`), `pkg/agent/fallback_note.go`, `pkg/agent/loop_run_turn*.go` and `src/store/chat/slices/provider-frames.ts`. The remaining build starts after #1604 and #1969 have landed. The adapter half already exists on its own branch and is not started again. Failing tests may be written before, except the ones named next. The test author reads the landed #1604 before writing tests 25 to 28 and 33 to 35; where it differs from this text on those files, the landed code wins and this spec is corrected.

**Work-package riders:** one, approved on 2026-12-04: the REST `Message` enum gains `model_not_found` in the same contract edit as `request_rejected` ("Rider: `model_not_found` in the REST history enum"). No other rider is in this package.

**Process note:** the plan-spec skill's two confirmation gates (Phase 1 and Phase 5.5) are met by the process, not by this draft. The requirements come from the corrected ADR and the founder decisions. Anything still open would be listed under "Open questions for the founder" (none after this round) or "Ambiguity Warnings", and is settled in the founder interview after grill round 2.

## Update, 2026-12-25

What this update changed; the reasons are in the ADR amendment.

| Topic | Changed here |
|---|---|
| Claude 5.6, and "the older models are named, every other Claude model is protected" (A1, A3) | Term below; FR-016, FR-035; S-48; tests 6, 37; dataset "Model classes" and "Transitions"; the choice of live models stays open; SC-003; U1, U11, U13 |
| Hotfix landed; one gap stays open: every 400 with an effort is still resent (A2, A5) | Dependencies; symbols table; FR-017; S-22, S-24, S-26, S-41; Ambiguity 5 and 7; U11, U13 |
| Sampling settings: the older models that accept them are named, every other Claude model never gets them; a second, shorter list (A1) | Symbols table; FR-036; S-49; test 38; dataset "Sampling settings" |
| Tool lists since #1963 (A4) | US-2 manifest row |
| All readers of the old note marker (A6) | Symbols table; FR-022; test 10 |
| Shared types first, then two backend developers and one frontend developer (A7) | "Cluster placement"; "Contract and data changes" |
| The fallback line after #1604: server sentence, no provider quote for a reasoning refusal, one line per turn and model pair (A8) | US-10, US-13; UI states; S-34, S-39, S-44; tests 25, 27, 33; FR-024, FR-026; U13 |
| Conditions from the review of the shared types, and two points found while writing them (A10) | "Cluster placement"; US-5; FR-037 to FR-041; S-50 to S-54; tests 39 to 43; datasets "Reply conversion" and "One function, four views" |
| The review of this update: extensions, the size limit, empty text blocks, the count of lost reasoning (A10) | US-5; FR-037, FR-038, FR-042, FR-043; S-50, S-51, S-55 to S-58; tests 39, 40, 44 to 46; datasets "Reply conversion", "One function, four views", "Extensions"; "Review resolution (update of 2026-12-25)" |

**Term.** A **preserved-thinking model** (also "protected model") in this spec is, on the native Anthropic endpoint, every model whose id starts with `claude-` and that is not on the list of older models in ADR amendment A1.

## Change of 2026-12-28: notes stay in the conversation

This change wins over the older sentences it names. Reason: when notes leave at the end of a turn, the first request of the next turn differs from the last request before it at the place of that turn's first note, and the provider can reuse nothing after that place. Example with 20 tool results of 5,000 tokens each in one turn: up to 100,000 tokens are read again at full price on the next message.

A **model-only entry** is an entry of the conversation archive with view membership `model` (`session.ViewMembershipModel`, written through `session.ModelAppend` with its model payload, `pkg/session/model_payload.go`). It is sent to the model at its stored place on every later request and is not part of the chat, the history pages, search or a text export. The same kind of entry carries loaded tools and skill texts in `loaded-tools-keep-the-start-spec.md`. There is no second storage for notes.

| # | Rule | Replaces or extends |
|---|---|---|
| N1 | A note stays at its place in the conversation, in later turns too. It is saved as a model-only entry with its note kind. The replay stamp is not saved. | FR-007; US-2 scenario 4; S-09; the prohibition on persisting notes (ordered reply content stays unsaved); "Private data" |
| N2 | A note is for the model only: not in the chat, the history pages, search or a text export. | new; test 53 |
| N3 | A note is added only when something changed: its text differs from the newest note of its kind in the conversation. The clock is added at most once per minute, so a new turn inside the same minute adds none. An unchanged scratchpad, rubric or tool summary is not repeated in a later turn. | US-2 lifecycle table ("first request of the turn" now means: first request where N3 holds) |
| N4 | Shortening the chat removes the notes that stand in the removed part, like every other message there; notes in the part that stays keep their place. The current state is added once afterwards, one note per kind that has something to say. | FR-009 and S-13: there is no separate cleanup of notes before the shortening any more |
| N5 | The first request of a new turn begins exactly like the last request before it: instructions, tools and every message, in the same process and after a restart. On Claude the comparison leaves out the reasoning of earlier turns. The instructions are part of this only while nothing they read has changed between the two turns (FR-008 renders per turn); the full promise for the start is R1 of `loaded-tools-keep-the-start-spec.md`. | new; test 52 |
| N6 | FR-002 and FR-003 stay: Claude's reasoning goes back only within one turn. Exactly one function in the agent loop makes that cut for every provider; no adapter holds a second copy of the rule. | FR-002 |
| N7 | `ThinkingBlocks` is never filled from the ordered list: it holds only what the adapter itself returned in it. The equality "its reasoning blocks equal `ThinkingBlocks`" holds only then. | "Machine-verifiable constraints"; FR-038 |
| N8 | A reply whose ordered list holds reasoning is not joined with its neighbour, and the size estimate counts the reasoning in the list. | new; test 55 |
| N9 | Pictures are attached per attempt. Each case where that changes an earlier result (access withdrawn, the attempt's model takes no pictures, the limit of 20 page pictures, the budget) is an announced rewrite with cause `attachments`. | US-4; S-17, S-19; test 56 |
| N10 | Test 47 is split: the adapter's refusal of an unsendable part is an adapter test, and the visible stop is a loop test with a stand-in adapter. No test door in product code. | test 47 |
| N11 | `notes_other_series` is still reported but no longer has to be 0: notes of earlier turns are in the request by design. | FR-034; U2 |

Not changed by this: FR-001, FR-005, FR-006 (copies already sent are never rewritten), FR-008, FR-010 to FR-013.

## Founder decisions (recorded exactly; not reopened here)

| ID | Founder answer (verbatim where recorded) | Meaning for this spec |
|---|---|---|
| FD-1 (Q1) | "ok we go with option a for reasoning" | Within one turn only. Measure retention, boundary frequency and cost before any cross-turn work. |
| FD-2 (Q2) | "Error, then fallback" | Explicit error mode. A refusal updates which reasoning may be sent and enters the configured fallback flow, with the existing visible chat line. |
| FD-3 (Q3) | "i accept but check if we have issues about anthropic and caching, combine them into a new p1 epic" | Accept the deliberate boundary at tool-set changes; log and count it; no Anthropic beta now. Epic #2079 created. |
| FD-4 (Q4) | "Real OpenRouter test first" | Claim OpenRouter coverage only after a real signed-replay and transition test, run separately with paid-run approval. |
| FD-5 (standing) | "a provider 400 falls back to the configured fallback with a visible chat line; real-API test on the founder's live app after landing" | Every provider 400 that is not a refusal, overflow or Stop goes to the configured fallback with the chat line. |
| FD-6 (spec grill r1, Q1; was OQ-1) | "Name the rejection." Record: "Correct the internal label. The chat line says '... because <model> rejected the request', live and after reload, including paged history. A small contract change." | A new `request_rejected` value in every fallback carrier (live frame, replay frame, REST history message). The chat line reads "Answered by the Fallback model (X) because Y rejected the request." live, after reload and in paged history. In scope: contract, backend, frontend, docs, UAT row U12b (mandatory). See "Contract and data changes". |
| FD-7 (spec grill r1, Q2; was OQ-2) | "Separate issue." Filed as elicify-ai/omnipus#2081, "Decide request placement for workspace instruction files by trust (follow-up from #2079)", a sub-issue of #2079. | Out of scope for this spec. Where instruction files are placed, and how much they are trusted, is decided in #2081 (a design plus a security review). This spec only keeps them fixed for the length of a turn (FR-008). |
| FD-8 (spec grill r1, Q3) | "Accept the extra loss." Record: "It is a counted, logged boundary; the spec and its tests are corrected to say so." Grill option text: "Accept the validity-first omission as an explicit, counted boundary in these cases; correct the promise and tests accordingly." The grill also states that neither option permits keeping unredacted arguments, hiding the loss, or bypassing the configured fallback. | With an explicit effort, when the reply holding the open tool call has no reasoning that may be sent because admission redacted or shortened its tool call, the request leaves out all earlier reasoning of the turn. That is one `reasoning_left_out` boundary: counted and logged, never hidden. No unredacted arguments are kept, and the configured fallback stays. The same mechanism already applies under ADR D8 when that reply came from a model with no native reasoning (for example a fallback on another route); the spec now states both cases plainly. US-5, US-7, S-20, S-41 and FR-031. |

## Open questions for the founder

None. The earlier questions were answered (FD-6, FD-7, FD-8), and grill round 2 states that its findings need no new founder decision.

### Rider: `model_not_found` in the REST history enum (approved 2026-12-04)

**Context.** The REST history `Message` schema (`contracts/components/schemas/Message.yaml`, `unavailable_code`) allows only `rate_limited` and `model_retired`, while the live and replay fallback schemas also allow `model_not_found`. The history projection validates that enum, and a value that fails it becomes the malformed-item placeholder (`pkg/gateway/history_page_prepare.go::historyProviderFallbackProfile`, comment "whatever fails it degrades through the D4 malformed-item placeholder"). So a model-not-found fallback line can turn into a placeholder in paged history. That is an existing defect, found by the grill, not caused by this feature. FD-6 edits the same enum line.

**Decision:** ride along (2026-12-04, after spec grill round 2). The backend owner adds `model_not_found` to `Message.yaml` `unavailable_code` in the same edit and regeneration as `request_rejected`; test 34 covers both values, and S-39's "model not found" example is therefore required through all three carriers.

---

## Available Reference Patterns

`docs/reference/go-implementation/00-overview.md` is not in this tree. No reference pattern applies.

## Existing Codebase Context

GitNexus MCP tools were unavailable in this session. The tables come from Read and grep at `f5fa94e1d` and from `git show` of the hotfix at `b2ce84cfe`. Every impact entry is **Inferred** from a caller search, not from a GitNexus impact run. Each developer re-runs a GitNexus impact analysis before editing.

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
| `pkg/agent/effort_request.go::isEffortRejection`, `::callWithEffort` | modifies | Effort resend. At `65a37d790` `isEffortRejection` answers yes to every 400 and 422, so it would resend a binding refusal; this work excludes it (FR-017). `::effortResendFailure` stays. |
| `pkg/agent/fallback_note.go::queueProviderFallbackNote`, `::fallbackUnavailableCode`, `::fallbackNoteText` | modifies (FD-6) | The fallback frame and saved note. `fallbackUnavailableCode` maps every error that is not bad-model or retired-model to `rate_limited`; `fallbackNoteText` builds the saved sentence (verified at `b2ce84cfe`). #1604 changes this file first: one sentence for the live frame and the saved note, with the provider's own words where present. |
| `pkg/agent/goal_loop_forcing.go::goalTurnRecordState`, `::evaluateGoalForcing`; `pkg/agent/goal_compile_llm.go::buildGoalRubricInjectionNote`, `::injectGoalRubricNote` | calls / modifies | The goal-authoring rubric: holds while the session's active goal has no criteria yet (`len(g.Criteria) == 0`). |
| `pkg/agent/pdf_present.go::fitPDFRequestBytes`; `pkg/providers/pdf_wire.go::SerializedRequestBytes` | constrains | Builds a request body only to measure its size; never sent. Must not count as a send. |
| `pkg/gateway/history_page_prepare.go::historyWireMessage`, `::validateHistorySourceFrame`, `::historyProviderFallbackProfile` | calls (validated against regenerated types) | Paged history validates the saved fallback note against the generated `Message` schema; a failure becomes the malformed-item placeholder. |
| `src/lib/ws.ts::parseFrameSafe`; `src/lib/api/sessions.ts` (history projection of `providerFallbackNote`) | calls (validated against regenerated types) | Live and replayed frames are validated with the generated Zod schemas; paged history is projected from the REST `Message`. |
| `src/components/chat/ErrorDetailDisclosure.tsx`; `src/lib/llm-error.ts::getLLMErrorDisplay`; `src/store/chat/slices/frames.ts` (error case) | calls (unchanged) | "Technical details" appear only if Verbose chat was on when the error arrived; replay carries no detail. |
| `pkg/providers/fallback.go::FallbackChain.Execute`; `pkg/providers/types.go::FailoverError.IsRetriable` (hotfix) | calls | A 400 moves to the next candidate. |
| `pkg/providers/anthropic/provider.go::buildParams`, `::parseResponse`, `::applyEffort`, `::currentLoopLacksThinkingBlocks` | modifies | Serialization, block order, continuation guard. |
| `pkg/providers/anthropic/thinking_binding.go` (landed) | modifies / deletes | Earlier-turn strip and `::currentLoopStart` (deleted); `drop_block` (replaced by `error`); leave-out rule (kept, reported); `::preservedThinkingModels` and `::samplingRejectedModels` (replaced by two lists of older models, ADR A1); `::modelMatches` (deleted, replaced by one exact match). |
| `pkg/providers/anthropic/cache_marks.go::markCache`; `pkg/providers/common/cache_messages.go::markCacheMessages` | modifies | Tail cache breakpoint; both skip the old note marker today. |
| `pkg/agent/loop_media.go::turnUserMessageIndex` | modifies | Reads the note marker to find the user's own message. |
| `pkg/agent/tool_surface.go::readTurnToolSurface`, `::manifestCompressed`, `::retainedTools` | calls (unchanged) | Tool levels and the definitions a chat keeps (#1963). |
| `pkg/providers/effortdialect/encode.go::Report`, `::ReportOptionKey`, `Sent` | extends | The per-request report channel from adapter to agent. |
| `pkg/providers/effortdialect/encode.go::ApplyExtraBody` | modifies | Builds a new `Sent` when an operator's extra settings override the effort, which drops every other field (FR-041). Called by the OpenAI-compatible adapter only. |
| `pkg/agent/context_relief_notice.go::injectContextReliefNotice` | modifies | Adds the relief notice as a system message without blocks, so it has no place for a label (FR-040). |
| `pkg/agent/loop_truncation.go::stripOrphanToolCallMarkup` | modifies | Removes unparseable tool-call markup from the reply's text before the reply is stored (FR-038). |
| `pkg/agent/window_groups.go::recallBlockPosition` | constrains | Finds the recalled messages with `reflect.DeepEqual` (FR-039). |
| `pkg/agent/hooks.go::HookManager.BeforeLLM`, `::HookManager.AfterLLM`, `::cloneLLMResponse`, `::cloneProviderMessages`; `pkg/agent/hook_process.go::ProcessHook.BeforeLLM`, `::ProcessHook.AfterLLM` | constrains | Give an extension a copy and take over what it returns. A process hook returns JSON, which has no private fields (FR-042). |
| `pkg/agent/loop_run_turn.go::prepareLLMRequest`; `pkg/agent/loop_run_turn_response.go::handleProviderResponse` | modifies | Adopt the messages and the reply an extension returned (FR-042). |
| `pkg/agent/user_message_bound.go::toolArgumentsBound`, `::serialisedToolArgsChars` | constrains | The limit, and the separate check before a tool runs, which measures the parsed arguments and stays as it is (FR-038). |
| `pkg/providers/bedrock/provider_bedrock.go::currentLoopHasToolCall` | modifies | Reads the note marker. |
| `pkg/providers/protocoltypes/types.go::Message`, `::LLMResponse` | extends | Private fields only (`json:"-"`). |
| `src/components/chat/ProviderFallbackNoteLine.tsx`; `src/components/chat/SystemMessageRows.tsx`; `src/store/chat/slices/provider-frames.ts::handleProviderFrame`, `::assembleFallbackNoteMessage` | calls; `assembleFallbackNoteMessage` modifies (FD-6) | Live and replayed fallback line. Today the live sentence is assembled in the frontend from the code. After #1604 the live frame carries the server's sentence and the frontend assembles one only for a frame without it. |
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

HIGH risk is flagged. Each developer runs GitNexus `impact` on each before editing and reports the result.

### Relevant execution flows

| Flow | Relevance |
|---|---|
| Agent turn: iteration → tool surface → call messages → provider call → response admission → tool dispatch | Every decision applies here. |
| Fallback chain: candidate → attempt → classify → next candidate → fallback note | FD-2 recovery path. |
| Mid-turn relief: budget check → checkpoint → relief → retained window | Boundaries and note reseeding. |
| Gateway → SPA: `provider_fallback` frame live; `replay_provider_fallback` on reload | Visible outcome (frontend). |

### Cluster placement

The feature spans the agent loop (`pkg/agent`), the providers (`pkg/providers`, mostly `anthropic`), the gateway history check (regenerated types only), the contracts and, for the visible outcome, the chat UI (`src/components/chat`, `src/store/chat`, `src/lib`). The contract lands before its users; the frontend consumes generated types only.

**Work split (ADR amendment A7).** Shared types first, then two backend developers side by side, plus one frontend developer. No file has two writers.

| Order | Part | Files |
|---|---|---|
| 1 | **Shared types**, one small commit without behaviour, read in an architecture review before anything builds on it | `pkg/providers/protocoltypes/types.go` (private fields: replay stamp, ordered blocks, note kind, system-block kind; `LLMResponse.ReplyBlocks`, which carries the ordered reply from the adapter to the agent loop; the typed binding refusal), `pkg/providers/effortdialect/encode.go::Sent` (left-out count) |
| 2a | **Agent loop** (backend developer A) | `pkg/agent/**` except `pkg/agent/effort_request.go`, `pkg/session/model_payload.go`; all of it is built after #1604 and #1969 have landed (dependency 3). These files follow the landed #1604: `pkg/agent/loop_run_turn*.go`, `pkg/agent/fallback_note.go`, `contracts/**` with the regenerated types |
| 2b | **Adapter** (backend developer B; owns the shared types after step 1). Already built on its own branch; not started again | `pkg/providers/anthropic/**` without the test fake, `pkg/providers/common/cache_messages.go`, the marker reader in `pkg/providers/bedrock/provider_bedrock.go`, `pkg/providers/effortdialect/**`, and the refusal order in `pkg/agent/effort_request.go` (FR-017): the check for a reasoning refusal comes before the check for a rejected effort |
| 3 | **Live fallback line** (frontend developer), after the contract edit | `src/store/chat/slices/provider-frames.ts` |
| — | **Extensions** (FR-042): part of 2a, the agent loop. The adapter is not touched | `pkg/agent/hooks.go`, `pkg/agent/hook_process.go`, `pkg/agent/loop_run_turn*.go` |
| — | **Tests** (test author) | `pkg/providers/anthropic/anthropictest`, the test files below, `tests/e2e/**` |

All parts land together: the agent loop without the adapter, or the reverse, does not keep reasoning. `Message.Volatile` stays until its last reader has moved and is deleted before landing (FR-027).

---

## User Stories & Acceptance Criteria

Actors:
- **User**: a person chatting with an agent in the web chat.
- **Operator**: the person who runs the Omnipus instance and reads its logs.
- **Agent**: the model working through tools.
- **Test author / reviewer**: the person or agent who must be able to detect regressions.

### User Story 1: The agent keeps its reasoning between the steps of one turn (P0)

A user asks an agent on a newer Claude model to do a multi-step job with tools. Today the model loses its reasoning at every step, and before the hotfix the second step was refused outright. With this story, every step of the turn sends the model all the reasoning it produced earlier in the same turn. The model does not restart its thinking, and the turn does not fail.

**Why this priority**: it caused a live outage. Agents on these models are the main workload.

**Independent Test**: with a strict stand-in for the provider that enforces the documented check, a six-step turn completes, and every request carries every block returned earlier in the turn.

**Acceptance Scenarios**:
1. **Given** an agent on a preserved-thinking model, **When** it runs a turn of six tool steps, **Then** each request carries all reasoning blocks returned by the earlier steps of that turn, in order, and the provider reports no mismatch.
2. **Given** a turn in progress, **When** the user sends a steering message, **Then** the earlier reasoning of the turn is still sent on the next request.
3. **Given** a conversation with earlier turns that produced reasoning, **When** a new turn starts, **Then** no reasoning from earlier turns is sent (founder decision FD-1).
4. **Given** a reply whose blocks arrived interleaved (text, reasoning, tool call, reasoning, tool call), **When** it is sent back, **Then** its blocks are in the order received, and separate text blocks stay separate.
5. **Given** the gateway restarts between two turns, **When** the next turn runs, **Then** it completes and sends no earlier-turn reasoning.

### User Story 2: Changing context is added, never rewritten (P0)

The clock, the agent's scratchpad (`set_todos`), the goal-authoring rubric and the tool summary (the manifest) are request-time notes. Today they are removed and rebuilt on every request, which invalidates the model's reasoning. With this story, each note follows its own lifecycle (table below): it is added at the end when its rule says so, and copies already sent are left in place, in later turns too (changed 2026-12-28, N1 and N3).

**Note lifecycle** (corrects ADR D3 for the goal note and keeps D3 for the others; see the ADR erratum of 2026-12-04):

| Note | First appears | Later changes | Withdrawal |
|---|---|---|---|
| Clock | On the first request of the conversation, rendered to the minute; in a later turn only if the minute differs from the newest clock note (N3). | A new copy on the first request after the minute changes; none within the same minute. | None. |
| Scratchpad (`pkg/agent/loop.go::buildScratchpadNote`) | On the first request where the session's active scratchpad has items. | A new full copy on the first request after the items change. | A withdrawal note ("the scratchpad is now empty") on the first request after it is cleared. |
| Goal-authoring rubric (`pkg/agent/goal_compile_llm.go::buildGoalRubricInjectionNote`) | On the first request where `pkg/agent/goal_loop_forcing.go::goalTurnRecordState` holds: the session has an active goal **with no criteria yet**. | None: the rubric text depends only on the channel, which is fixed for the turn. A failed registration leaves the predicate true and adds nothing. Goal narrowing escaping after failed attempts leaves the predicate true and adds nothing. | A withdrawal note on the first request after the predicate stops holding (successful registration adds criteria, or the goal ends). |
| Manifest (`pkg/agent/tool_manifest.go::injectManifestNote`) | On the **first eligible request**: the compressed manifest is on (`pkg/agent/tool_surface.go::manifestCompressed`, true whenever a config is loaded) and the request is not goal-narrowed. That may be request 1, 2 or later. | Not re-sent: a mid-turn tool load is reported by the `ToolSearch` result. | None (the graceful stop sends no tools at all). |

**Why this priority**: it caused the same-turn refusal in the live log.

**Independent Test**: a scripted turn with a controlled clock, scratchpad changes and goal registration shows each note added exactly when its lifecycle says, and earlier copies byte-identical.

**Acceptance Scenarios**:
1. **Given** a turn running across two minute changes, **When** requests are sent, **Then** one new clock note is added on the first request after each minute change, and none in between.
2. **Given** a scratchpad that is empty, then set, then changed, then cleared, **When** requests are sent, **Then** the turn carries exactly three scratchpad notes: the set copy, the changed copy, and a withdrawal that says it is empty.
3. **Given** a goal turn whose first request offers only the goal tools, **When** the full tool set returns, **Then** the tool summary appears for the first time on that request, and not on the first.
4. **Given** a turn that ended, **When** the next turn starts, **Then** the notes of the previous turn stand unchanged at their places, the first request begins exactly like the last request before it (N5), and a note is added only if its text differs from the newest note of its kind (changed 2026-12-28).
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

**Independent Test**: a deliberately broken build that re-renders the instruction content on every request fails the test suite, even though every request succeeds.

**Acceptance Scenarios**:
1. **Given** a change to the instructions or tool descriptions that no code declared, **When** the next request is checked, **Then** the earlier reasoning is left out, the request is sent, and an error-level line with cause "undeclared" is logged.
2. **Given** an attachment whose access was revoked between two attempts, **When** the next attempt is checked, **Then** the revoked content is not sent, a boundary with cause "attachments" is recorded, and no error-level line is logged.
3. **Given** a request retried after an effort rejection, or moved to a fallback candidate, **When** that attempt is checked, **Then** the check runs on that attempt's final form, and only an attempt that produced an eligible reply becomes the comparison baseline.
4. **Given** a legitimate boundary (for example a tool load) and, in the same attempt, an unrelated change (for example a changed instruction block in the system field), **When** the attempt is checked, **Then** the boundary is recorded with its cause **and** the unrelated change is logged as undeclared at error level; a declared cause never excuses a change outside its scope.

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
6. **Given** a reply that was changed when it was stored, **When** its text, tool calls, reasoning blocks and ordered list are read, **Then** all four show the changed version, and none holds the original value (FR-038).
7. **Given** a reply that an extension changed, **When** it is stored, **Then** it keeps the extension's change and has no signed reasoning, and the turn summary counts it under `extension`. A reply an extension only looked at keeps everything (FR-042, FR-043).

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
1. **Given** a turn that moves from the main Claude model to a fallback Claude model on the same provider connection and back, **When** each request is sent, **Then** no boundary is recorded, no error occurs, and the main model's reasoning is sent on its return.
2. **Given** a fallback on another route, **When** it answers, **Then** no native reasoning is sent to it, and its own reasoning is not sent to the native route.
3. **Given** the OpenRouter acceptance row has not passed, **When** user documentation describes coverage, **Then** it does not claim OpenRouter reasoning is kept.
4. **Given** a fallback on a route or model with no native reasoning answers reply k with a tool call, **When** the turn returns to the main native model for request k+1, **Then** under an explicit effort request k+1 leaves out the earlier native reasoning and one `reasoning_left_out` boundary is recorded; under provider-default effort the earlier eligible native reasoning is sent and no boundary is recorded (same rule as US-5, ADR D8).
5. **Given** two configured providers that both use the Anthropic adapter, **When** a turn moves from one to the other and back, **Then** reasoning only goes back to the provider connection it came from (the configured provider, not the model): the other connection treats that reply like one without native reasoning (AS-4), and back on the first connection its own reasoning counts again.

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
2. **Given** a second refusal with the same pair of models in the same turn, **When** it falls back, **Then** no second line appears; in a later turn of the same chat, that turn shows its own line (the once-per-turn-and-pair rule #1604 introduces; before it, once per chat and pair).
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
3. **Given** a rate-limit fallback, **When** the line is shown, **Then** it still says "… because Y was unavailable" (with or without the provider's words, as #1604 lands it).
4. **Given** a fallback caused by a **reasoning refusal**, **When** the line is shown, **Then** it carries no quote of the provider's words.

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

- A reply with a block kind the adapter does not know, with an ordinary text block without any text, or with tool arguments that are `null` or a JSON string holding an object: the reply is used as today, but it is sent back as text and tool calls without reasoning, and a warning is logged (FR-037).
- Reasoning blocks with empty text and a signature: sent back unchanged (the documentation says such a block is complete). An *ordinary* text block with empty text is the case above (Ambiguity 8).
- Tool arguments whose text is over the size limit only because of white space or repeated keys: the tool runs as today, and the stored reply shows the shortened marker (FR-038).
- An extension adds a new text to every request, or the same text at the end of every request: each request differs from the one before, so the earlier reasoning is left out every time, with an error line each time. An extension that adds the same text at the same position, counted from the start, costs nothing.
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
- The system must not persist the ordered reply content, because within-turn scope does not need it. Turn notes are saved as model-only entries and nowhere else (changed 2026-12-28, N1).
- The system must not quote the provider's words in the fallback line of a reasoning refusal, because the text is technical and gives the user nothing to act on.
- The system must not send the binding setting, its beta header or an added adaptive setting to a model on the list of older models, because some of them refuse it (ADR A1).
- The system must not translate reasoning from one route to another, because signatures belong to one route.
- The system must not use the Anthropic betas for mid-conversation tool changes or self-clearing system messages, because the founder deferred them (FD-3).
- The system must not claim OpenRouter reasoning coverage before U11 passes (FD-4).
- The system must not add a new screen or a new UI component; the existing fallback line and the existing error message and disclosure are reused. The only frontend production change is the live sentence for `request_rejected` in a frame without the server's text (FD-6).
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
- A model id gets this treatment if the endpoint is the native one, the id starts with `claude-`, and the id is not on the list of older models. That list matches the exact id, the id plus a date (`-` and eight digits), or the id plus an `@` suffix; never another prefix.

**Reply conversion (adapter):**
- `LLMResponse.ReplyBlocks` is either the complete reply in received order or nil. It is nil if the reply holds a block kind other than text, thinking, redacted thinking and tool call, an ordinary text block without any character, or a tool call whose arguments are not a JSON object.
- Each such reply logs exactly one warning with the model, the reason (`unknown_block`, `empty_text` or `tool_arguments_not_object`) and the block kind or tool name. The arguments are never logged.

**Stored reply (agent loop):**
- The joined text blocks of the stored `ReplyBlocks` equal `Content`; its reasoning blocks equal `ThinkingBlocks` when the adapter itself returned `ThinkingBlocks` (N7: that view is never filled from the list); its tool calls equal `ToolCalls` in id, name, order and arguments. This holds whenever a list is stored.
- The size limit counts the characters of the argument text that would be stored, after hiding values. At the limit the text is kept. Over it, the whole text is replaced by the existing marker `arguments_elided_over_bound`, whose `size_chars` is the length of the text it replaces, in `ToolCalls` and in `ReplyBlocks` alike. The check before a tool runs keeps its own measure.
- "Signed reasoning" means `ThinkingBlocks` and the reasoning entries of `ReplyBlocks`. The reasoning text shown to a person is not part of it and stays as today.
- The copy given to an extension holds none of: signed reasoning, ordered list, replay stamp, turn-note mark, system-block kind.
- Only assistant replies and turn notes carry a stamp.

**Refusal classification:**
- A provider response with HTTP 400, error type `invalid_request_error`, and a message containing "is bound to a different conversation" is classified as a reasoning refusal. Nothing else is. The typed error wraps the provider's error; it is never an effort rejection.

**Declared causes and their scope.** A boundary cause excuses only the parts listed for it. The native request's top-level system field holds two different kinds of content (ADR D4), and the check keeps them apart:
- **Instructions** (`instructions`): the static prompt, dynamic-context lines, active skills, workspace-instructions note and web-rendering note, rendered once per series. They are in **no** cause's scope and stay byte-identical for the whole series (FR-008).
- **History projections** (`projections`): the relief breadcrumb (a part of the leading system message, rewritten by `pkg/agent/window_relief.go::rebuildBreadcrumb`) and the relief notice (a system-role message placed by `pkg/agent/context_relief_notice.go::injectContextReliefNotice`, refreshed by `::refreshNotice`). The Anthropic adapter lifts both into the top-level system field (`pkg/providers/anthropic/provider.go::buildParams`, `case "system"`). They may change only under `relief` or `rebuild`.

Each system block carries a private kind (`instructions`, `breadcrumb`, `relief_notice`) set by the code that renders it; the check compares the instruction blocks and the projection blocks separately and never infers a kind from text. The relief notice is a system message with exactly one block, of kind `relief_notice`. A block without a kind is compared as strictly as `instructions`. Any difference outside the scope of the declared causes since the baseline is an undeclared change, logged in addition to the boundary. One attempt raises the generation once, however many causes and undeclared parts it reports.

| Cause | Parts it may change |
|---|---|
| `tools` | Tool membership: definitions added or removed. The bytes of a definition present before and after must not change. |
| `relief`, `rebuild` | Messages (earlier messages removed, replaced or spliced; notes removed and reseeded) and the history projections (breadcrumb, relief notice). Never the instructions. |
| `recall`, `continuation_strip` | Messages: earlier messages removed, replaced or spliced; notes removed and reseeded. |
| `media_strip`, `attachments` | Messages: the affected image, PDF or attachment content and its replacement note. |
| `graceful_stop` | Tools (all removed) and messages (the stop note). |
| `binding_rejected`, `reasoning_left_out` | Nothing in the request content; reasoning eligibility only. |

**Correlation (every new line).** `session` (session id), `turn` (the turn id already used for the session's turn), `iteration` (the request iteration within the turn, from 1), and on per-send lines `attempt` (from 1 within the iteration: the first candidate is 1; an effort resend and each fallback candidate add one) and `model`. A preparation-only body (for example `pkg/agent/pdf_present.go::fitPDFRequestBytes`, which builds a body to measure it and stops before any network call) is not an attempt and produces no line.

**Log lines** (names are part of the contract; fields are numbers, fixed words and identifiers only):
- `replay_boundary`, level warn, one per cause per attempt: `cause` (from the table above), `session`, `turn`, `iteration`, `attempt`, `index`, `role`.
- `replay_undeclared_change`, level error, one per changed part per attempt: `session`, `turn`, `iteration`, `attempt`, `index`, `role`, `part` (one of `instructions`, `projections`, `tools`, `messages`), `alongside` (the declared causes of the same attempt, or `none`), and `extension_changed` (`true` if an extension changed the messages or tools of this request or of the request it is compared with, otherwise `false`).
- `thinking_replay`, level info, **one per actual send**, written when the send ends: `provider`, `model`, `session`, `turn`, `iteration`, `attempt`, `outcome` (`ok`, `rejected`, `error` or `cancelled`), `sent` (reasoning blocks in the request body), `left_out` (eligible blocks not sent), `returned` (reasoning blocks in the response; 0 unless `ok`), `messages` (number of messages in the request body, so a relief shrink is visible), and note counts carried by this request: `notes_clock`, `notes_scratchpad`, `notes_goal_rubric`, `notes_manifest`, `notes_other_series` (notes whose private series marker is not the current series; must be 0).
- `replay_turn_summary`, level info, one per turn: `session`, `turn`, `sends` (actual sends), `sends_rejected`, `boundaries_<cause>` per cause, `undeclared`, `returned`, `sent_total`, `refusals`, `fallbacks`, `notes_added_<kind>` per note kind, `instruction_renders` (times the instruction content was rendered in this turn; 1 expected), `steering_delivered` (steering messages placed into a request for the first time), `reasoning_lost_<cause>` for the causes `redacted`, `shortened`, `markup_removed` and `extension` (replies that had signed reasoning and lost it when they were stored; a reply with two causes counts under both). These four are not boundary causes and write no line of their own.

**Clock note:** the time is rendered to the minute. Two requests within the same minute carry the same clock note and add none.

**Cache markers:** the tail marker sits on the last block of a supported type (non-empty text, image, document, tool result) at a position with no pending tool call; never on a thinking or empty text block; none if no such block exists. System and tools markers only with the one-hour lifetime, and only when the request has a system prompt or tools.

**Tests:** in automated tests the count of `undeclared` events is exactly 0 for every scenario that does not inject a change. A scenario that injects one asserts the exact expected `replay_undeclared_change` line (part and `alongside`) instead.

**Scope boundaries:** no new configuration key, no new REST route, no new WebSocket frame type. The only contract change is the `request_rejected` enum value in the three fallback carriers (FD-6; "Contract and data changes").

### Conservative type design

No user-visible nominal type is added. Private state (the replay stamp, the note marker, the ordered reply content) carries invariants (series, generation, provider connection, immutability after admission), so private types are justified there.

**Provider connection in the replay stamp.** `ReplayStamp` gets one new field, `Provider string`.

| Point | Rule |
|---|---|
| Value | The configured provider's id: `FallbackCandidate.Provider` of the candidate that answered. It is the same value as `provider` in the configuration. Not the model, the address or the key |
| Set | Once, together with the series and the generation, when the reply is stored. Never rewritten. A turn note leaves it empty |
| Compared | For each candidate, before its request is checked and sent: exactly, with the id of the candidate about to be called. An empty id (an older configuration without a provider name) equals only an empty id |
| Not equal | The request to that candidate carries the reply as text and tool calls without its reasoning. The stored reply and its stamp stay as they are. This is not a change of the request (FR-015), not lost reasoning (FR-043) and not counted as left out |
| Same id | Counts as one connection, also if several configuration entries use that id. Known limit, accepted: two entries with one id and different addresses are not told apart. That is only possible by editing the configuration file by hand, and both addresses belong to the user |
| Address or key edited | A running turn keeps the client it started with, so its connection does not change. The next turn uses the new values and starts a new series, which sends no earlier reasoning |

---

## Contract and data changes (contract-first, FD-6)

**Public wire change: one enum value, three carriers.** The fallback condition `unavailable_code` exists in three places, and a saved note passes through all of them. Each gets the new value `request_rejected`:

| Carrier | Where it is defined | Who reads it | What fails if it is missed |
|---|---|---|---|
| Live frame `provider_fallback` | `contracts/components/schemas/ProviderFallbackFrame.yaml` and the inline `ProviderFallbackFrame` in `contracts/asyncapi.yaml` | `src/lib/ws.ts::parseFrameSafe` (generated Zod), then `src/store/chat/slices/provider-frames.ts::handleProviderFrame` | An invalid known frame is dropped: no line live. |
| Replay frame `replay_provider_fallback` | `contracts/components/schemas/ProviderFallbackNote.yaml` and the inline `ProviderFallbackNote` in `contracts/asyncapi.yaml` | `parseFrameSafe`, then the `replay_provider_fallback` case of `handleProviderFrame` | No line after reload. |
| REST history `Message` (also gains `model_not_found`, the approved rider) | `contracts/components/schemas/Message.yaml` (`unavailable_code`) | `pkg/gateway/history_page_prepare.go::historyWireMessage` (validates against the generated `Message`), then `src/lib/api/sessions.ts` (history projection) | The note becomes the malformed-item placeholder in paged history. |

The two inline AsyncAPI copies are maintained by hand next to the component files; no tool is known to keep them in step (❓ Unknown; not checked). Both must change.

**Contract-first order (root `CLAUDE.md`, Hard Constraint #8):**
1. The shape is fixed here: add `request_rejected` to the three enums and the two inline copies, and `model_not_found` to the REST `Message` enum (the approved rider); descriptions say "the primary's request was rejected (HTTP 400) and the chain moved to the fallback".
2. On the landed #1604, the agent-loop developer edits the five places, runs `scripts/gen-contracts.sh`, and commits the spec change with the regenerated `pkg/api/generated/` and `src/lib/api/generated/` in one commit. `make verify-contracts` must pass.
3. Only then: the agent-loop developer changes `fallbackUnavailableCode` and `fallbackNoteText`; the frontend developer changes `assembleFallbackNoteMessage`, using the generated types only.

**Backend mapping (`pkg/agent/fallback_note.go`), in this order of precedence:** bad model → `model_not_found` (unchanged); retired model → `model_retired` (unchanged); the primary attempt failed with an HTTP 400 rejection that moved the chain on (the binding refusal of FR-017, or any other 400 that FD-5 sends to the fallback) → `request_rejected` (new); anything else → `rate_limited` (unchanged). The saved sentence for `request_rejected` is "Answered by the Fallback model (X) because Y rejected the request." "An HTTP 400 rejection" is the typed binding refusal, or a `*providers.FailoverError` with `Reason == FailoverFormat` and `Status == 400` (read at `65a37d790`; a content-policy refusal never reaches a fallback line).

**Quote rule.** #1604 can add the provider's own words before the closing period and in the frame field `provider_says`. For a **reasoning refusal** the server adds neither. Other rejected requests follow #1604's rule, for example: Answered by the Fallback model (X) because Y rejected the request: "…".

**Frontend mapping.** The live line shows the server's sentence (`text`) when the frame has one. `assembleFallbackNoteMessage` gets one new case, `request_rejected`, for a frame without it; other codes are unchanged. The saved note and the live frame carry the same server sentence, so live, reload and paged history match (test 27).

**Private data (unchanged boundary):** the replay stamp, the admitted ordered reply content, the baseline and the counters are in-memory and private (`json:"-"`), never on the wire, never in the session store. The turn-note kind is private too, but since 2026-12-28 it is saved with its note in a model-only entry (FR-007). Agent-tool parity does not apply: no user- or agent-settable property is added (grill round 1, parity table).

## UI states and user journey (existing components only)

| State | What the user sees | Where it comes from |
|---|---|---|
| Fallback pending (main model refused, fallback not yet answering) | The turn's normal working state; no extra line yet. | Existing turn indicator. |
| Fallback answered | "Answered by the Fallback model (X) because Y rejected the request." once per turn and model pair, then the answer, once. | `provider_fallback` frame → `ProviderFallbackNoteLine`. |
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

Catalogue checked (`design-system/catalog.json`): the existing domain renderer `ProviderFallbackNoteLine`, the existing `ErrorDetailDisclosure`, and the catalogued `Switch` for Verbose chat cover every state above. No new component, token or style is introduced; nothing new is published. `Callout` is catalogued but not needed. If the frontend change touches files under `src/components/`, the frontend developer loads the `omnipus-design-system` skill first (root `CLAUDE.md`).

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
- **Network assumptions**: outbound HTTPS to `openrouter.ai` for UAT rows U2 to U11, only with approval (changed 2026-12-28: no test request goes to `api.anthropic.com`).
- **Accounts / credentials**: none for automated tests and unpaid rows (U12, U12b), which use a fixed dummy key against the local stand-in ("Test setups: unpaid and paid"). An Anthropic API key only for paid rows, with run-specific approval; an OpenRouter key for U11 with separate approval.

## Development Setup

1. Work in the feature worktree on the feature branch (one writer per worktree).
2. If `pkg/gateway/spa/` is missing, add the SPA embed stub (root `CLAUDE.md`, "SPA embed stub trap").
3. Run one narrow Go test at a time through the slot runner, with tags `goolm,stdjson` and `CGO_ENABLED=0` (root `CLAUDE.md`, "Build, test, and quality gates"). Never run the full suite locally.
4. Frontend: `npm run typecheck`, one `npx vitest run <file>` at a time, and one Playwright spec at a time. Tests 28 and 29 run without any live key through the keyless configuration: `npx playwright test -c playwright.standin.config.ts tests/e2e/reasoning-refusal-fallback.spec.ts` (and the same for the no-fallback spec). See "Test setups: unpaid and paid".

**Expected first-run behaviour**: the new tests fail red on the unchanged code (TDD order).
**Common first-run failures**: a missing build tag shows as "build constraints exclude all Go files in .../matrix" (not a defect).

## Test setups: unpaid and paid

Two setups exist, and they never share an instance, a credential or a stand-in process. Every row and test names which one it uses.

### Unpaid setup (automated tests 28 and 29; hands-on rows U12 and U12b)

| Requirement | Contract |
|---|---|
| Runner | A keyless Playwright configuration, `playwright.standin.config.ts`, written by the test author: **no `globalSetup`** (so neither `tests/e2e/global-setup.ts::preflightCheck` with `requireLiveModelKeys` nor live onboarding runs; precedent: `playwright.design-system.config.ts` has no `globalSetup`), `testMatch` limited to the two stand-in specs. Invocation: `npx playwright test -c playwright.standin.config.ts <spec>`. The two specs stay discoverable by the default configuration too, so CI (which has the keys) runs them like the existing isolated mock-provider specs (`tests/e2e/provider-retry.spec.ts`). |
| Instance | Automated: an isolated `tests/e2e/fixtures/gateway-process.ts::GatewayProcess` (own data folder, port, admin account and browser context). The test author adds an Anthropic option to its mock path, which today onboards an OpenAI-compatible provider (`::onboardAndLogin`). Hands-on: a standing UAT instance with a fresh data folder, built from the exact candidate. |
| Credentials | A fixed dummy key only (for example `standin-dummy-key`, like the existing `MOCK_PROVIDER_KEY`). No real key is ever entered in this setup. |
| Onboarding order | Start the stand-in **first**. Then onboard provider `anthropic` with the dummy key and `endpoint` = the stand-in URL (`POST /api/v1/onboarding/complete` with `provider.endpoint`, the `OnboardingProviderApiKey.endpoint` field the existing mock path already uses). The key check then probes the stand-in (`GET {endpoint}/v1/models`, `pkg/providers/validate.go`), which answers with the main and fallback model ids. Then set the agent's fallback model to the stand-in's fallback model id through the agent settings. Loopback endpoints are accepted the same way the existing mock gateways' are (🔶 Inferred from the working mock path; mechanism not re-read). |
| Network | Unpaid stand-in modes open no outbound connection at all; the stand-in refuses to start a forwarding mode without the paid flags below. |
| Trigger arming | The stand-in starts **disarmed**. Setup traffic (the key probe and anything before arming) never triggers a fault and is marked `armed=false` in its log. The tester or test calls `POST /__standin/reset`, then `POST /__standin/arm`, immediately before the target turn. |

### Paid setup (U1 to U9, U11, U13; each run separately approved)

**Changed 2026-12-28:** real-model runs for Claude go over OpenRouter only; no request is sent to the native address for a test. **OpenRouter setup** (rows U2 to U9 and U11 (a)): a separate instance with a fresh data folder, onboarded with an approved OpenRouter key, provider `openrouter`, a Claude model whose exact id is taken from the OpenRouter model list at run time and recorded. Rows U1 and U13 and the row parts about native reasoning counts are in the group "Automated test only, not tried with the real model" under the hands-on rows. The paragraph below describes the earlier native setup; it is used by no row now; U11 (b) is in that group too.

A separate instance with a fresh data folder, onboarded with an approved Anthropic key, with the founder's approval receipt for that run recorded before onboarding. U11 and U13 additionally start the stand-in in its forwarding mode, which requires `--forward https://api.anthropic.com` and `--paid-approved <receipt id>`; it forwards every request, including the key probe, with the caller's key, and injects only when armed. An unpaid instance is never switched to paid, or the reverse.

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
- **Then** step 4's request carries the reasoning of steps 1 to 3, whether the text stands in the same user message as the tool result or in the next one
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

#### Scenario S-09: Notes stay at their place in the next turn (changed 2026-12-28)
**Traces to**: User Story 2, Acceptance Scenario 4
**Category**: Happy Path
- **Given** a turn that added notes
- **When** the next turn starts
- **Then** every one of those notes is at its place, byte for byte, also after a restart
- **And** the conversation archive holds each as a model-only entry, and the chat, the history pages, search and a text export show none
- **And** the new turn adds a clock note only if the minute changed, and no copy of an unchanged note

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
- **And** the breadcrumb and the relief notice in the system field differ from the baseline, and **no** `replay_undeclared_change` line is logged (they are in the `relief` scope)
- **And** the instruction blocks of the system field are byte-identical to the baseline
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
- **And** this holds because a 400 rejection does not cool the main model down (`pkg/providers/fallback.go` skips `MarkFailure` for `FailoverFormat`; read at `65a37d790`)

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
- **Then** it is not resent without effort (the main model receives exactly one request for this step), the configured fallback is called next, and the model is not remembered as refusing effort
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
- **Given** request 2 answered by a fallback Claude model on the same provider connection because of a non-binding 400 rejection with provider-default effort (which does not cool the main model down, and causes no effort resend)
- **When** request 3 returns to the main model
- **Then** no boundary is recorded
- **And** the main model's step-1 reasoning is sent, and the stand-in silently ignores blocks the model cannot read

#### Scenario S-27: Cross-route fallback sends only its own reasoning
**Traces to**: User Story 7, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** a fallback on the scripted OpenAI-compatible route
- **When** it is called
- **Then** its request carries no native reasoning, and the next native request carries none of its reasoning

#### Scenario Outline S-59: Reasoning goes back only to its own provider connection
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Edge Case
- **Given** two configured providers X and Y with different ids, both using the Anthropic adapter, each with its own stand-in; the main model is on X, the fallback on Y; effort is `<effort>` on both
- **And** reply 1 from X returns reasoning R1 and a tool call; X then rejects request 2 with a non-binding 400 (with an explicit effort also the one resend without effort), and Y answers it with reasoning R2 and a tool call
- **When** request 3 returns to X, which answers with reasoning R3 and a tool call, and request 4 goes to X as well
- **Then** request 2 to Y carries `<request 2 to Y>`, request 3 carries `<request 3 to X>`, request 4 carries `<request 4 to X>`, and the boundary list is `<boundaries>`
- **And** Y never receives R1, X never receives R2, and no `replay_undeclared_change` is logged

**Examples**:

| effort | request 2 to Y | request 3 to X | request 4 to X | boundaries |
|---|---|---|---|---|
| provider default | no reasoning | R1 | R1, R3 | none |
| explicit (high) | no reasoning, and no thinking setting | none, and no thinking setting | R3 | none before request 2 (nothing of Y's own is left out); one `reasoning_left_out` with one block before request 3 |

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

#### Scenario S-34: One line per pair per turn
**Traces to**: User Story 10, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a turn that already shows a fallback line for a model pair
- **When** a second refusal with the same pair falls back in the same turn, and another one in the next turn
- **Then** each of the two turns shows exactly one line for that pair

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
| reasoning refusal (the provider sent its own words) | Answered by the Fallback model (X) because Y rejected the request. |
| another rejected request, no provider words | Answered by the Fallback model (X) because Y rejected the request. |
| rate limit, no provider words | Answered by the Fallback model (X) because Y was unavailable. |
| model not found, no provider words | Answered by the Fallback model (X) because Y was not found or is not offered by its provider. |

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
| a tool loaded via ToolSearch | an instruction block regenerated with a new timestamp | tools | instructions |
| relief (breadcrumb and relief notice change legitimately) | an instruction block regenerated with a new timestamp | relief | instructions |
| a tool loaded via ToolSearch | the relief notice changed without any relief | tools | projections |
| relief | a description of an already-present tool changed | relief | tools |
| a tool loaded via ToolSearch | a description of an already-present tool changed | tools | tools |

#### Scenario Outline S-41: A reply without native reasoning holds the open tool call
**Traces to**: User Story 7, Acceptance Scenario 4
**Category**: Edge Case
- **Given** reply 1 from the main native model returns reasoning R1 and a tool call; reply 2 comes from a fallback on the scripted OpenAI-compatible route (no native reasoning) with a tool call, after a non-binding 400 from the main model (with an explicit effort the stand-in also rejects the one resend without effort); effort is `<effort>`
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

#### Scenario S-47: Live cache reuse within a turn (approved paid run only)
**Traces to**: User Story 8, Acceptance Scenario 3
**Category**: Happy Path
**Scope**: live acceptance only (U9, SC-007); no automated or fake cache-savings assertion substitutes for it.
- **Given** the paid setup with U9's prerequisites recorded as met (prefix above the model's minimum cacheable length, the first send wrote the cache, same route, model and tools, sends under 5 minutes apart, no boundary)
- **When** the turn's later sends complete
- **Then** each send whose previous send wrote the cache reports `cache_read > 0` in its `llm_usage` line
- **And** if any prerequisite is not met, the result is "not demonstrated", never PASS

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
- **Given** a fallback note of a reasoning refusal with `unavailable_code = request_rejected` (the live frame also carries #1604's required `text`)
- **When** it travels as a raw live frame through `parseFrameSafe`, as a raw replay frame through `parseFrameSafe`, and as a raw REST history page through `historyWireMessage` and the history projection
- **Then** each path accepts it, and each shows the sentence "Answered by the Fallback model (X) because Y rejected the request." once
- **And** none produces the malformed-item placeholder or a dropped-frame diagnostic

#### Scenario Outline S-48: Which Claude models get the protection
**Traces to**: User Story 1, Acceptance Scenario 1; User Story 7, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a request on `<endpoint>` to `<model>` that replays reasoning of this turn, with provider-default effort
- **When** the body is built
- **Then** the binding setting, the beta header and the stated adaptive thinking are `<present or absent>`

**Examples**: every row of the dataset "Model classes".

#### Scenario Outline S-49: Which Claude models may get a configured temperature
**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a configured temperature of 0.3, provider-default effort, no replayed reasoning, and a request to `<model>` on `<endpoint>`
- **When** the body is built
- **Then** the temperature is `<sent or left out>`, and a left-out one is recorded in the existing debug line

**Examples**: every row of the dataset "Sampling settings".

#### Scenario Outline S-50: A reply is recorded completely or not at all
**Traces to**: User Story 1, Acceptance Scenario 4
**Category**: Error Path
- **Given** a provider reply that holds reasoning, text, a tool call and `<special part>`, received with or without streaming
- **When** the adapter converts it
- **Then** the ordered list is `<list>` and the number of warnings is `<warnings>`
- **And** in rows 1 to 6 and 8, text, tool calls and reasoning reach the agent as today
- **And** in rows 3 to 6 and 8, where the list is missing, the next request carries the reply as text and tool calls without reasoning
- **And** in row 7 there is no reply and no tool runs; the call fails with today's error

**Examples**: every row of the dataset "Reply conversion".

#### Scenario Outline S-51: One function stores all four views of a reply
**Traces to**: User Story 5, Acceptance Scenario 6
**Category**: Error Path
- **Given** a reply of reasoning, text, tool call, where `<change needed>`
- **When** the reply is stored, on each path that stores replies (tool step, final answer, continuation, answer kept before a steering message)
- **Then** text, tool calls, reasoning blocks and the ordered list are `<result>`, and they agree with each other
- **And** in rows 2, 3, 4, 7 and 10, a search for the removed value in all four finds nothing
- **And** in the other rows, the original text is still there, unchanged

**Examples**: every row of the dataset "One function, four views".

#### Scenario S-52: Recalled messages stay findable
**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a turn with a stamped reply, a tool result, a turn note, a steering message and a block of recalled messages
- **When** the stamps are read and relief looks for the recalled block
- **Then** only the reply and the note carry a stamp
- **And** the recalled block is found at its place

#### Scenario S-53: The relief notice carries its label
**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a turn in which relief adds, and later refreshes, the relief notice
- **When** the next requests are checked
- **Then** the notice is one system block of kind `relief_notice`, with the same text as today in the request
- **And** the check reports one `relief` boundary per relief and no undeclared change
- **And** the instruction blocks keep the kind `instructions` after the messages are normalized

#### Scenario S-54: The left-out count survives extra settings
**Traces to**: User Story 9, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a report that counts 3 left-out reasoning blocks, and extra settings that `<override or not>` the effort
- **When** the extra settings are applied
- **Then** the report still counts 3

**Examples**: `<override or not>` = override; do not override.

#### Scenario Outline S-55: An extension sees or changes a reply
**Traces to**: User Story 5, Acceptance Scenario 7
**Category**: Alternate Path
- **Given** a reply of signed reasoning, text and a tool call, default effort, and `<extension>`
- **When** the reply is stored and the next request is sent
- **Then** the stored text and tool calls are `<visible>`, and the signed reasoning and ordered list are `<private>`
- **And** the tool runs with the name and arguments that are stored
- **And** the next request carries the same, and `reasoning_lost_extension` is `<count>`

**Examples**: rows 1 to 5 and 10 to 12 of the dataset "Extensions".

#### Scenario Outline S-56: An extension sees or changes a request
**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Alternate Path
- **Given** request 3 of a turn, with two replies, a turn note and labelled system blocks, and `<extension>`
- **When** the request is sent
- **Then** the messages the extension left alone still have their stamp, note mark, block labels and ordered list
- **And** the reasoning sent and the lines logged are `<result>`

**Examples**: rows 6 to 9 and 13 of the dataset "Extensions".

#### Scenario S-57: A note is not the user's message on Bedrock
**Traces to**: User Story 2, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a Claude model on Amazon Bedrock, effort `high`, a tool call with its result, and a turn note after it
- **When** the request is built
- **Then** no effort is sent and the report says `continuation`, exactly as without the note

#### Scenario S-58: Lost reasoning is counted with its cause
**Traces to**: User Story 9, Acceptance Scenario 2
**Category**: Happy Path
- **Given** a turn with default effort in which one reply is redacted, one is shortened, one has markup removed and one is changed by an extension, each with signed reasoning, and one more redacted reply without any
- **When** the turn ends
- **Then** the summary line shows 1 for each of the four causes
- **And** no `replay_boundary` line is logged
- **And** in another turn, one reply with two signed reasoning blocks has its text changed by an extension and two values in its arguments redacted: the summary line shows `reasoning_lost_extension` 1 and `reasoning_lost_redacted` 1, the other two 0, and no `replay_boundary` line is logged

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

Tests that assert note or instruction content compare bytes **between requests** (identity, kind, count), not exact wording, so they do not depend on the note texts that are pinned before RED (Ambiguity 1). The browser rows use the pinned browser stand-in (Ambiguity 7); retention claims rest only on the Go strict fake (`anthropictest`), never on the browser stand-in.

| Order | Test name | Level | Traces to | Description |
|---|---|---|---|---|
| 1 | `anthropictest/TestFake_HonestReplayNoError` | Unit | S-01 | Instrument: append-only replay passes. Includes user text after a tool result, in the same user message and in the next one: neither ends the turn |
| 2 | `anthropictest/TestFake_CatchesEachKnownEdit` (table) | Unit | S-16, S-20 | Edited first message, gap, reorder, changed same-message text, changed tool, added tool, removed note, re-sent left-out block; each fails |
| 3 | `anthropictest/TestFake_ModelSwitchDropsSilently` | Unit | S-26 | Unreadable blocks dropped, no error |
| 4 | `anthropictest/TestFake_RuleMutationProbes` | Unit | all | Each rule disabled makes its named test fail |
| 5 | `anthropic/TestBuildParams_ReplaysReceivedOrder` | Unit | S-04, S-06 | Ordered blocks, empty-text thinking |
| 6 | `anthropic/TestBuildParams_ErrorModeAndBeta` | Unit | S-01 | `"error"`, header present, never `drop_block`, never with thinking off; run on 5.6 and 5.5 ids |
| 7 | `anthropic/TestClassify_BindingRefusal` | Unit | S-21, S-24 | Captured live bodies classify; other 400s do not, nor does a body whose words a proxy changed |
| 8 | `anthropic/TestContinuationGuard_OpenToolCallOnly` | Unit | S-02, S-15, S-20, S-41 | Preserved models: only the open tool call counts; an open call whose reply has no sendable reasoning withholds the setting under explicit effort only. User text after the tool result does not end the turn; a new user message after a full answer does |
| 9 | `anthropic/TestLeaveOutReported` | Unit | S-02, S-15, S-20, S-41 | Withheld or off reports the left-out count; zero carried blocks reports nothing; the same with user text after the tool result |
| 10 | `anthropic/TestMarkCache_TailPlacement` (table) | Unit | S-29, S-30, S-42 | Supported non-empty block only; thinking before an open call; empty text; no eligible block; marker count by lifetime and by presence of system and tools; also `common.markCacheMessages`: a kept note is no longer skipped |
| 11 | `agent/TestTurnNotes_Lifecycle` (table) | Unit | S-07, S-08, S-11, S-45 | Exact clock-note counts under a controlled clock (the only exact clock proof; U4 is a live sanity check), scratchpad, goal-authoring rubric (registration success, failed registration, narrowing escape, no goal) and manifest (first eligible request only) |
| 12 | `agent/TestReplayStamp_Eligibility` | Unit | S-12, S-13 | Generation rules; history shrink; request/reply timeline |
| 13 | `agent/TestAttemptCheck_DeclaredVsUndeclared` | Unit | S-13, S-16, S-17, S-19, S-40 | Classification by cause scope, with instruction and projection blocks compared separately; relief changing only projections is not undeclared; log level; `alongside` field |
| 14 | `agent/TestAdmission_EditedReplyNotReplayable` | Unit | S-20 | Redaction and elision make the whole reply ineligible; no unredacted copy retained |
| 15 | `agent/TestInstructionsFrozenPerSeries` | Unit | S-10 | Bytes equal within a series; `instruction_renders` = 1 |
| 16 | `agent/TestReplayIntegration_SixSteps` | Integration | S-01, S-02, S-03 | Oracle retention over HTTP bodies; steering delivered once |
| 17 | `agent/TestReplayIntegration_Boundaries` (table) | Integration | S-12, S-13, S-14, S-15 | One boundary per cause; retention after, per the timeline rule |
| 18 | `agent/TestReplayIntegration_Attachments` | Integration | S-17, S-19 | Revocation, displacement, fallback presentation |
| 19 | `agent/TestReplayIntegration_Admission` (table) | Integration | S-20 | Every row of the S-20 table and rows 8 to 10 of "Admission edits", on the combined branch, over the real request bodies: exact reasoning identities per request and exact boundary list, for both effort settings |
| 20 | `agent/TestReplayIntegration_RefusalFallback` | Integration | S-21, S-22, S-23, S-24, S-25 | Chain, frame (`request_rejected`), note, effort untouched, Stop |
| 21 | `agent/TestReplayIntegration_Transitions` (table) | Integration | S-26, S-27, S-41 | Model and route switches; non-native reply holding the open call, both efforts |
| 22 | `agent/TestReplayIntegration_Restart` | Integration | S-05, S-09 | New series after restart; the notes are read back at their places (changed 2026-12-28) |
| 23 | `agent/TestReplayIntegration_LogsAndCounters` | Integration | S-14, S-31, S-32, S-58 | Lines per actual send, correlation fields, note counts, no content leaks, two concurrent sessions, lost reasoning by cause. One reply with two causes: each count exactly 1, although several blocks and values are affected; no boundary |
| 24 | `agent/TestReplayMutants` | Integration | S-01, S-16, S-40 | Always-strip, per-request system timestamp, no admission rule, reordered blocks, re-sent left-out block, guard scanning all tool calls, undeclared logged as declared, a declared cause excusing an unrelated part, a failed attempt used as baseline, a measurement counted as a send: each makes a named test fail |
| 25 | `src/store/chat/slices/provider-frames.binding-fallback.test.ts` | Unit (Vitest) | S-33, S-34 | Frame → note message, one per turn and pair |
| 26 | `src/components/chat/SystemMessageRows.provider-fallback-binding.test.tsx` | Unit (Vitest) | S-33, S-36 | Live and replay rows render the line once |
| 27 | `src/store/chat/slices/provider-frames.request-rejected.test.ts` | Unit (Vitest) | S-39 | Written against the landed #1604. A frame with `text`: the line is exactly that text, for every code. A frame without `text`: the assembled sentence for `request_rejected` equals the shared expected string from this spec (not read from either implementation) |
| 28 | `tests/e2e/reasoning-refusal-fallback.spec.ts` | E2E | S-33, S-35, S-36, S-37, S-39, S-46 | Stand-in refuses the primary; line live, reload, reconnect, paged history; no duplicates; focus, keyboard and 320-pixel wrap |
| 29 | `tests/e2e/reasoning-refusal-no-fallback.spec.ts` | E2E | S-23, S-38, S-43 | Rejected-request message; Verbose on before delivery shows the disclosure; Verbose off at delivery, enabled later and reload show none; next message works |
| 30 | Audit of the user documentation against the code | Review | S-28 | No OpenRouter claim before U11; FD-8 and Verbose wording correct |
| 31 | `agent/TestReplayIntegration_EveryActualSend` | Integration | S-18 | Effort rejection → resend → fallback with a PDF and a request-size limit: every actual HTTP send captured; checked form equals sent body; preparation before check; failed attempts never baseline; size measurements produce no send, no line and no state change |
| 32 | `agent/TestReplayIntegration_CompoundChanges` (table) | Integration | S-40 | Each S-40 row: boundary line plus undeclared line with the right `part` and `alongside` |
| 33 | `agent/TestFallbackNote_RequestRejected` | Unit | S-21, S-39 | `fallbackUnavailableCode` precedence (bad model, retired, 400 rejection, other) and the saved sentence; a binding refusal with a provider message yields no quote and no `provider_says` |
| 34 | `gateway/TestHistoryWireMessage_ProviderFallbackCodes` (table) | Unit | S-39, S-44 | A raw saved note with each code goes through `historyWireMessage`: `request_rejected` and `model_not_found` (rider) accepted, not a placeholder; an unknown code still becomes the placeholder |
| 35 | `src/lib/ws.provider-fallback-codes.test.ts` and `src/lib/api/sessions.history-provider-fallback.test.ts` | Unit (Vitest) | S-44 | Raw JSON (not pre-typed objects) through `parseFrameSafe` for both frames, and a raw REST page through the history projection, each yielding the line once |
| 36 | Live acceptance U9 (approved paid run; not an automated test) | UAT | S-47 | Real `llm_usage` cache reads under the recorded prerequisites; no fake substitute |
| 37 | `anthropic/TestProtectedModels_OlderListOnly` (table) | Unit | S-48 | Every row of "Model classes". Fails if the older list matches by plain prefix (`claude-opus-5` swallowing `claude-opus-5-6`) or if an unknown Claude id is unprotected. Existing adapter tests use the invented id `claude-m`, which now counts as protected; the test author checks them before RED |
| 38 | `anthropic/TestSamplingSettings_OlderListOnly` (table) | Unit | S-49 | Every row of "Sampling settings". Fails if one list serves both rules (row 3) or if a new family name gets a temperature (rows 4 and 5). The existing `temperature_sampling_test.go` stays green unchanged |
| 39 | `anthropic/TestReplyBlocks_CompleteOrNone` (table) | Unit | S-50 | Every row of "Reply conversion", with and without streaming, through the adapter's public calls. Fails if an unknown block is skipped silently, if the warning is missing or holds the arguments, if a tool call without arguments loses the list, or if a reply with an empty text block gets one |
| 40 | `agent/TestAdmission_OneSourceForFourViews` (table) | Unit | S-51 | Every row of "One function, four views" on every path that stores a reply. Searches all four views for the original value and for the changed one, as each row says. Fails if the views disagree, if the limit measures another text than the stored one, or if a number changes its value. That only one function does this is checked in the code review, not by this test |
| 41 | `agent/TestReplayStamp_OnlyRepliesAndNotes` | Unit | S-52 | Stamps on replies and notes only; `recallBlockPosition` still finds the recalled block. Fails if a recalled message or a tool result gets a stamp |
| 42 | `agent/TestReliefNotice_LabelledBlock` | Unit | S-53 | One block of kind `relief_notice` after adding, refreshing and normalizing; no undeclared change; request text as today |
| 43 | `effortdialect/TestApplyExtraBody_KeepsLeftOutCount` | Unit | S-54 | Count kept with and without an override; value and reason as today |
| 44 | `bedrock/TestTurnNote_IsNotTheUsersMessage` | Unit | S-57 | Same body and report with and without the note |
| 45 | `agent/TestExtensionReply_PrivateData` (table) | Integration | S-55 | Rows 1 to 5 and 10 to 12 of "Extensions", with a built-in and a process hook where the row says so. Checks the arguments the tool really gets, the stored reply, the next real request body and the count. Fails if an unchanged reply loses its reasoning, if signed blocks are sent with changed text, or if a changed argument is lost in running, storing or sending |
| 46 | `agent/TestExtensionRequest_PrivateData` (table) | Integration | S-56 | Rows 6 to 9 and 13 of "Extensions". Fails if a note becomes a user message, if a label is lost, if an added message inherits a stamp, or if `extension_changed` is not `true` in rows 7 to 9 and 13. Control: an undeclared change without an extension logs `false` |
| 47a | `anthropic/TestAssistantBlocks_UnsendablePartIsRefused` | Unit | S-03 | (2026-12-28, N10) A list with a part of unknown kind, and one with an unreadable reasoning part: the adapter returns its error and builds no request. Planted fault: skip the part |
| 47 | `agent/TestUnsendableListPart_StopsVisibly` | Integration | S-03 | (2026-12-28, N10: with a stand-in adapter that answers the second request of a turn with the adapter's error for an unsendable part; no test door in product code.) The request is not sent again; the user sees an error; the log names the reason and not the content (search for a marker word). The next message in the same chat works and is sent without the list |
| 48 | `agent/TestReplayIntegration_ConnectionSwitch` (table) | Integration | S-59 | Rows 7 to 10 of "Transitions", over the real request bodies of both stand-ins. Fails if reasoning reaches the other connection, if the first connection's own reasoning is missing on the return under default effort, if a boundary is recorded before request 2, or if the count before request 3 is not 1. Control: the same turn with a second Claude model on one connection keeps R1 |
| 49 | `agent/TestReasoningRefusal_OneCallThenFallback` | Integration | S-24 | Belongs to the adapter part (2b). A reasoning refusal with an explicit effort: the main model gets exactly one call, then the configured fallback is called. The pair is not remembered as refusing effort. Control: another 400 with an explicit effort is still resent once without it |
| 50 | `agent/TestRedaction_NoViewNoNextRequest` | Integration | S-20, S-51 | Rows 1 and 2 of "Admission edits", with the secret in the arguments and repeated in the reasoning. The secret appears in none of the four stored views and not in the body of the next request, whether it goes to the same connection or to a fallback on another one |

Added 2026-12-28:

| Order | Test name | Level | Traces to | Description |
|---|---|---|---|---|
| 51 | `agent/TestNotes_StayAcrossTurns` | Integration | S-09 | Three turns with a controlled clock and scratchpad: the notes of turn 1 are byte-identical at their places in turns 2 and 3; a turn inside the same minute adds no clock note; an unchanged scratchpad and tool summary are not repeated. Planted fault: remove the notes at turn end; add a clock note at every turn start |
| 52 | `agent/TestNewTurn_BeginsLikeLastRequest` (table: same process, after restart; Claude and ChatGPT stand-in) | Integration | S-09 | The last request of turn 1 is the exact beginning of the first request of turn 2 (instructions, tools, messages); on Claude after the reasoning parts of turn 1 are taken out of the older body. Planted fault: do not save the notes (restart rows fail); rebuild one note |
| 53 | `agent/TestNotes_ModelOnly` | Integration | S-09 | A marker word in a scratchpad note is in the model request and in none of: chat view, history pages, search result, text export. Planted fault: save the note with chat membership |
| 54 | `agent/TestNotes_AfterShortening` | Integration | S-12 | Chat shortened in turn 3: no earlier note is left; each kind with content is added exactly once afterwards; the next turn adds none again. Planted fault: keep the old notes; add twice |
| 55 | `agent/TestStoredReply_ListReasoningStaysInList` | Unit | S-51 | A reply with reasoning only in its ordered list: stored `ThinkingBlocks` stays empty and the archive holds no reasoning; the reply is not joined with a plain neighbour; the size estimate grows by the list's reasoning. Planted fault: copy the list's reasoning into `ThinkingBlocks`; join |
| 56 | `agent/TestAttachments_LimitOfTwenty_AnnouncedOnce` | Integration | S-17, S-19 | One long turn, real loop, strict stand-in: steps add page pictures until the request holds 20; the next step brings the 21st. Exactly one boundary with cause `attachments` at that step, no `replay_undeclared_change`, reasoning before it left out once, later steps keep theirs. Planted fault: remove the announcement (the undeclared-change line must appear) |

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
| 7 | 400, `invalid_request_error`, the refusal reworded by a proxy | Rewritten | not a refusal; handled as an ordinary rejected request | S-21 |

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
| 8 | Tool-call markup removed from a text that stands between two reasoning blocks | default | Changed text | the cleaned text; none of that reply's reasoning, before or after the text; earlier reasoning sent; no boundary | S-20 |
| 9 | The same | explicit | Changed text | as row 8, but the earlier reasoning is left out; one `reasoning_left_out` | S-20 |
| 10 | A text of markup only, before a reasoning block and a tool call, so the stored text becomes empty | default | Changed to empty | no empty text block in the request; the tool call sent; reasoning as in row 8 | S-20 |

#### Dataset: Transitions

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | Sonnet 5.6 → Opus 5.6 → Sonnet 5.6 | Model switch | no boundary; no error | S-26 |
| 2 | Opus 5.6 → Sonnet 5.6, and Opus 5.5 → Sonnet 5.5 (cannot read) | Unreadable | silently ignored by stand-in | S-26 |
| 2a | Opus 5.6 → Opus 5.5 → Opus 5.6 (no earlier model reads 5.6 reasoning) | Unreadable, then back | no boundary; no error; the 5.6 blocks are sent and read again on the return | S-26 |
| 2b | Fable 5.1 → Opus 5.6 (cannot read) | Unreadable | silently ignored by stand-in; no boundary | S-26 |
| 3 | Native → OpenAI-compatible | Route switch | no native reasoning sent | S-27 |
| 4 | Native → Haiku 5.5 with thinking switched off | Validity | the adapter leaves the reasoning out and reports the count; the agent records one boundary | S-15 |
| 5 | Native → OpenAI-compatible tool reply → native, default effort | Non-native open call | earlier native reasoning sent; no boundary | S-41 |
| 6 | Native → OpenAI-compatible tool reply → native, explicit effort | Non-native open call | earlier native reasoning left out; one `reasoning_left_out` | S-41 |
| 7 | Connection X → connection Y, both on the Anthropic adapter, default effort | Connection switch | X's reasoning is not sent to Y; no boundary | S-59 |
| 8 | As row 7, explicit effort | Connection switch | X's reasoning is not sent to Y; no thinking setting; nothing left out, no boundary | S-59 |
| 9 | X → Y tool reply → X, default effort | Connection switch, then back | X's own reasoning sent again, Y's not; no boundary | S-59 |
| 10 | X → Y tool reply → X, explicit effort | Connection switch, then back | no reasoning sent, no thinking setting; one `reasoning_left_out` that counts X's own block only | S-59 |

#### Dataset: Model classes

| # | Model id | Endpoint | Binding setting, beta, stated adaptive | Traces to |
|---|---|---|---|---|
| 1 | `claude-opus-5-6`, `claude-sonnet-5-6`, `claude-opus-5-5`, `claude-sonnet-5-5`, `claude-haiku-5-5`, `claude-fable-5-1`, `claude-fable-5-2`, `claude-mythos-5-1`, `claude-mythos-5-2` | Native | Present | S-48 |
| 2 | Row 1 ids with a date suffix (`-20270101`) | Native | Present | S-48 |
| 3 | Invented future ids: `claude-opus-5-7`, `claude-sonnet-6`, `claude-newfamily-1` | Native | Present | S-48 |
| 4 | `claude-fable-5`, `claude-mythos-5`, `claude-mythos-preview`, `claude-opus-5`, `claude-sonnet-5`, `claude-opus-4-8`, `claude-opus-4-7`, `claude-opus-4-6`, `claude-sonnet-4-6`, `claude-opus-4-5`, `claude-sonnet-4-5`, `claude-haiku-4-5` | Native | Absent; request as today | S-48 |
| 5 | Dated older ids: `claude-opus-4-5-20251101`, `claude-haiku-4-5-20251001`, `claude-opus-5-20270101` | Native | Absent | S-48 |
| 6 | An id that does not start with `claude-` | Native | Absent | S-48 |
| 7 | `claude-opus-5-6` | An Anthropic-compatible endpoint that is not Anthropic's, under a provider id other than `anthropic` (that id always counts as native) | Absent | S-48 |
| 8 | `claude-opus-5-6` on a named custom provider whose host is `api.anthropic.com` | Native | Present | S-48 |
| 9 | `claude-opus-4-5@20251101`, `claude-opus-5@20270101` | Native | Absent | S-48 |
| 10 | `claude-opus-5-6@20270101` | Native | Present | S-48 |
| 11 | An older id with a suffix that is not a date of eight digits: `claude-opus-5-2027010`, `claude-opus-5-202701011`, `claude-opus-5-2027010x`, `claude-opus-4-5-latest` | Native | Present (not on the list, so protected) | S-48 |
| 12 | Retired Claude 3 names: `claude-3-haiku-20240307`, `claude-3-5-haiku-20241022`, `claude-3-7-sonnet-20250219` | Native | Present (no entry on the list) | S-48 |

#### Dataset: Sampling settings

| # | Model id | Endpoint | Temperature | Traces to |
|---|---|---|---|---|
| 1 | `claude-opus-4-6`, `claude-sonnet-4-6`, `claude-opus-4-5`, `claude-haiku-4-5`, `claude-sonnet-4-5` | Native | Sent | S-49 |
| 2 | Dated and `@` forms: `claude-haiku-4-5-20251001`, `claude-opus-4-5@20251101` | Native | Sent | S-49 |
| 3 | `claude-opus-4-7`, `claude-opus-4-8`, `claude-opus-5`, `claude-sonnet-5`, `claude-fable-5`, `claude-mythos-5`, `claude-mythos-preview` | Native | Left out (these are on the first list only) | S-49 |
| 4 | The ids of "Model classes" rows 1 to 3 (protected, dated and invented future ids) | Native | Left out | S-49 |
| 5 | `claude-opus-4-7` and `claude-opus-6` | An Anthropic-compatible endpoint that is not Anthropic's | Left out | S-49 |
| 6 | An id that does not start with `claude-` | An Anthropic-compatible endpoint | Sent | S-49 |
| 7 | Retired Claude 3 names, as in "Model classes" row 12 | Native, and an Anthropic-compatible endpoint | Left out | S-49 |

#### Dataset: Reply conversion

| # | Special part of the reply | Boundary type | Ordered list | Warnings | Traces to |
|---|---|---|---|---|---|
| 1 | None: thinking, redacted thinking, text, tool call | Happy | Complete, in received order | 0 | S-50 |
| 2 | A tool call without arguments (`{}`) | Empty | Complete; arguments `{}` | 0 | S-50 |
| 3 | A `server_tool_use` block between text and tool call | Unknown kind | Missing | 1, `unknown_block` | S-50 |
| 4 | A block of an invented kind (`future_block`) | Unknown kind | Missing | 1, `unknown_block` | S-50 |
| 5 | Tool arguments `null` | Not an object | Missing; the tool runs with empty arguments as today | 1, `tool_arguments_not_object` | S-50 |
| 6 | Tool arguments that are a JSON string holding an object | Not an object | Missing; the tool runs with that object as today | 1, `tool_arguments_not_object` | S-50 |
| 7 | Tool arguments that are broken JSON, a list or a number | Refused today | No reply; the call fails with today's tool-arguments error | — | S-50 |
| 8 | An ordinary text block without any text, between thinking and tool call | Empty | Missing | 1, `empty_text` | S-50 |

#### Dataset: One function, four views

| # | Change needed | Text | Tool calls and ordered list | Reasoning blocks | Traces to |
|---|---|---|---|---|---|
| 1 | None | As received | As received, with the provider's own argument text | As received | S-51 |
| 2 | An environment override value in the arguments, repeated in the reasoning | As received | The redacted arguments, the same in both | None | S-51 |
| 3 | Argument text one character over the size limit | As received | The shortened marker, the same in both | None | S-51 |
| 4 | Unparseable tool-call markup in the text | Cleaned, the same in the text blocks | As received | None | S-51 |
| 5 | None, and the adapter returned no ordered list | As received | Tool calls as received; no ordered list | As received | S-51 |
| 6 | None: argument text exactly at the size limit | As received | As received | As received | S-51 |
| 7 | Argument text over the limit only through white space, and once through repeated keys; the parsed object is small | As received | The shortened marker, the same in both; the tool still runs with its real arguments | None | S-51 |
| 8 | None: non-ASCII argument text at the limit in characters, above it in bytes | As received | As received | As received | S-51 |
| 9 | None: arguments with the number `9007199254740993` | As received | As received, the number exact | As received | S-51 |
| 10 | An environment override value beside the number `9007199254740993` | As received | The redacted arguments, the same in both, the number exact | None | S-51 |

#### Dataset: Extensions

"Built-in" is a hook inside Omnipus, "process" one in its own process that returns JSON.

| # | Extension | Boundary type | Text and tool calls | Signed reasoning, ordered list | Expected in the log | Traces to |
|---|---|---|---|---|---|---|
| 1 | After the reply, process: returns the reply unchanged | Happy | As received | Kept | Count 0 | S-55 |
| 2 | After the reply, built-in: adds a word to the text | Changed text | The changed text | None | Count 1 | S-55 |
| 3 | After the reply, process: adds a word to the text | Changed text | The changed text | None | Count 1 | S-55 |
| 4 | After the reply, process: changes one tool argument | Changed call | The changed arguments | None | Count 1 | S-55 |
| 5 | After the reply, process: returns a completely new reply | New reply | The new reply | None | Count 1 | S-55 |
| 6 | Before the request, process: returns the messages unchanged, with another model name | Happy | As sent | Kept and sent | No boundary, nothing undeclared | S-56 |
| 7 | Before the request, process: adds one message in front of reply 1, in this request only | Added | As sent, plus the message | Not sent | One undeclared change, `messages`, `extension_changed=true` | S-56 |
| 8 | Before the request, process: changes the text of a message in front of reply 1 | Changed | As sent, with the change | Not sent | One undeclared change, `messages`, `extension_changed=true` | S-56 |
| 9 | Before the request, process: swaps two messages in front of reply 1 | Reordered | As sent, in the new order | Not sent | One undeclared change, `messages`, `extension_changed=true` | S-56 |
| 10 | After the reply, two in a row: a built-in changes only the map `Arguments`, with `Function` filled; then a process hook returns everything unchanged | Changed call, two forms | The new arguments; the tool runs with them | None | Count 1 | S-55 |
| 11 | After the reply, process: returns the reply unchanged; the reply has the form of the Anthropic adapter (`Name` and `Arguments` filled, no `Function`) | Happy, one form | As received, with the provider's argument text; the tool runs with its name and arguments | Kept | Count 0 | S-55 |
| 12 | After the reply, built-in: changes `Arguments` and the `Function` text to different values | Changed call, conflict | The arguments of the map; the tool runs with them | None | Count 1 | S-55 |
| 13 | Before the request, process: adds one message in front of reply 1 in request 2 only, and returns request 3 unchanged | Earlier request changed | Request 3 as sent, without that message | Not sent | For request 3: one undeclared change, `messages`, `extension_changed=true` | S-56 |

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
| 1 | Tool load + instruction timestamp change | Cross-part | `tools` boundary + undeclared `instructions` | S-40 |
| 1a | Relief alone, breadcrumb and relief notice change | In scope | `relief` boundary; **no** undeclared | S-13 |
| 1b | Relief + instruction timestamp change | Cross-part | `relief` boundary + undeclared `instructions` | S-40 |
| 1c | Tool load + relief notice change without relief | Out of scope | `tools` boundary + undeclared `projections` | S-40 |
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
| 2 | `model_not_found` through REST history | Existing gap, fixed by the rider | accepted, not a placeholder | S-39, S-44 |
| 3 | Model names of 60 characters at 320 pixels | Long text | wraps, no horizontal scroll | S-46 |
| 4 | Verbose on before delivery | Detail present | disclosure shown | S-38 |
| 5 | Verbose off at delivery, on later | Detail absent | no disclosure for that failure | S-43 |
| 6 | Reload after a rejected-request message | Replay | message once, no detail | S-43 |

### Regression test requirements

| Existing behaviour | Existing test | New regression test needed | Notes |
|---|---|---|---|
| Relief, recall, truncation and goal-narrowing product behaviour | existing `pkg/agent` relief, recall, truncation and goal tests | No | Must pass unchanged, apart from dated spec-change notes where they asserted the request-only note |
| Fallback line once per turn and pair (as #1604 lands it); live and replay wording; paged history; wrapping | `src/test/history-paging.provider-fallback.test.tsx`, `src/components/chat/SystemMessageRows.provider-fallback-wrap.test.tsx` | Yes: tests 25, 26, 34, 35 | Reasoning-refusal path and the new code |
| Verbose-only technical detail; no detail on replay | existing `src/lib/llm-error.ts` and error-frame tests | Yes: test 29 | Behaviour unchanged; now asserted on this path |
| `bad_model` and retired-model fallback sentences and hint | existing fallback note tests | No | Unchanged |
| A 400 moves to the next candidate (hotfix) | `pkg/providers/fallback_format_ruling_test.go`, `pkg/agent/format_fallback_ruling_test.go` | No | Dependency |
| Non-Anthropic providers and Bedrock requests | existing provider tests | Yes: S-27 | No signed carrier leaks |
| Hotfix earlier-turn strip tests | `pkg/providers/anthropic/thinking_binding_test.go` | Replaced | Deleted with the code (founder rule: delete superseded code); the rule is covered by S-03 |

---

## Functional Requirements

| ID | Requirement | ADR |
|---|---|---|
| FR-001 | Within one turn, each request MUST carry every reasoning block returned earlier in that turn and not left out at a boundary or by admission, in received order; to another provider connection FR-020 applies. | D1, D2 |
| FR-002 | The system MUST NOT send reasoning from earlier turns. Exactly one function in the agent loop makes this cut, for every provider (N6). | D1, D2, FD-1 |
| FR-003 | A steering message MUST NOT end eligibility of earlier reasoning in the turn. | D2 |
| FR-004 | Eligibility MUST be independent of message positions: a history that shrinks MUST NOT block reasoning produced afterwards. | D2 |
| FR-005 | A block left out once MUST NOT be sent again in the same turn. Reasoning that is only withheld from another provider connection (FR-020) is not left out in this sense. | D2, D8 |
| FR-006 | Each turn note (clock, scratchpad, goal-authoring rubric, manifest) MUST follow its row of the US-2 lifecycle table exactly: the goal-authoring rubric uses the `goalTurnRecordState` predicate (active goal with no criteria yet); the manifest appears once, at the first eligible request, and is not re-sent on a mid-turn load. Copies already sent MUST NOT be rewritten or removed during ordinary operation. | D3 (with erratum) |
| FR-007 | (Changed 2026-12-28.) Notes MUST stay at their place in the conversation across turns and restarts, saved as model-only entries and in no second storage; they MUST NOT appear in the chat, the history pages, search or a text export; a note MUST be added only when its text differs from the newest note of its kind, the clock at most once per minute (N1 to N5). | D3 |
| FR-008 | The instruction content MUST be rendered once per turn and reused byte for byte, including after a boundary. The history projections (breadcrumb, relief notice) are not instruction content and MAY change only under a `relief` or `rebuild` boundary. | D4 |
| FR-009 | At a relief boundary, the pre-relief cleanup MUST remove only notes; ordinary relief eviction then runs unchanged; the notes MUST be reseeded once each. Steering and continuation controls MUST stay protected. | D3 |
| FR-010 | Each reply MUST be stored once in received order, for every provider that returns it as an ordered list, as the single authority for replay; replies MUST be sent back in that order. A part of the list that can't be sent is a fault in Omnipus: the request stops with a visible error, the reason goes to the log without content, and the next message starts without the list. | D5 |
| FR-011 | A reply changed by admission (redaction, elision) MUST NOT have any of its reasoning sent, and no unredacted or full-length copy of its arguments may be kept. | D5 |
| FR-012 | Every actual send (plain, effort resend, fallback candidate) MUST be checked after its own preparation and before sending, and the sent body MUST equal the checked form. A body built only to measure size is not a send. | D6 |
| FR-013 | The comparison baseline MUST be the attempt that produced the newest eligible reply; a rejected, errored or cancelled attempt MUST NOT become the baseline. | D6 |
| FR-014 | A declared rewrite MUST record one boundary per cause at warn level. A cause excuses only the parts in its scope (cause-scope table). | D6, D11 |
| FR-015 | Any difference outside the scope of the declared causes, including one in the same attempt as a legitimate boundary, MUST leave out earlier reasoning, still send the request, and log `replay_undeclared_change` at error level with `part` and `alongside`. The instruction blocks of the system field are in no cause's scope; the projection blocks are in the scope of `relief` and `rebuild` only. | D4, D6 |
| FR-016 | Native requests to preserved-thinking models (see "Term" under "Update, 2026-12-25") carrying reasoning MUST use explicit `"error"` mode with the beta header, and MUST NEVER use `"drop_block"`. | D7, FD-2 |
| FR-017 | A reasoning refusal MUST be classified separately, MUST NOT be treated as an effort rejection (`isEffortRejection` excludes it, so it is never resent to the same model), MUST end eligibility of current reasoning, and MUST enter the configured fallback chain. One temporary exception (2026-12-28), which applies once the loaded-tools part is in: when the refused request carried a tool appended as deferred, R21 of `loaded-tools-keep-the-start-spec.md` sends one second try to the same model first; this rule applies if that try is refused too. Only the exact documented words count. A 400 whose words a proxy changed MUST be handled as an ordinary rejected request, with its visible outcome. | D7, FD-2, FD-5 |
| FR-018 | After a refusal, the existing fallback frame and saved note MUST be produced; with no candidate able to answer, the existing `provider_request_rejected` outcome MUST be shown. | D7 |
| FR-019 | For preserved-thinking models, the continuation guard MUST consider only the open tool call. A leave-out of at least one eligible block (provider-side or by the kept leave-out rule) MUST be reported and recorded as one `reasoning_left_out` boundary; a leave-out of zero blocks records none. | D8 |
| FR-020 | A model change MUST NOT be a boundary. Each route MUST send only its own reasoning carrier. Native reasoning MUST only go back to the provider connection it came from: the configured provider, not the model. For another connection the reply MUST count as one without native reasoning (FR-031 and its count apply unchanged); on the first connection its own reasoning counts again. | D9 |
| FR-021 | OpenRouter coverage MUST NOT be claimed in any document until U11 passes. | D9, FD-4 |
| FR-022 | The tail cache marker MUST sit on the last block of a supported type (non-empty text, image, document, tool result) at a position with no pending tool call, never on a thinking or empty text block, and none if no such block exists; notes MUST NOT be skipped, on the OpenAI-compatible and OpenRouter cache marks (`markCacheMessages`) either. System and tools markers keep today's rule (one-hour lifetime only, and only when present). | D10 (with erratum) |
| FR-023 | Each actual send MUST log one `thinking_replay` line, and each turn one `replay_turn_summary`, at info, with the correlation fields and note counts of the log contract, numbers, fixed words and identifiers only. | D13 |
| FR-024 | The SPA MUST show the existing fallback line live, once per turn and model pair, and again once after reload or reconnect, for a reasoning-refusal fallback. | D7 |
| FR-025 | The SPA MUST show the existing rejected-request message when no candidate answers, and the next message MUST work. | D7 |
| FR-026 | The `request_rejected` value MUST be added to all three fallback carriers (contract-first). The backend MUST map a 400-rejection fallback to it and save "Answered by the Fallback model (X) because Y rejected the request."; the live frame MUST carry that same sentence, and the frontend MUST show it, assembling the same sentence only for a frame without it. For a reasoning refusal the sentence and the frame MUST NOT carry the provider's words. The line MUST read that sentence live, after reload and in paged history. | FD-6 |
| FR-027 | The request-only note marker and its helpers MUST be deleted with no shim; the flat "thinking first" serializer MUST be deleted. | D3, D5 |
| FR-028 | Tests MUST use an independent oracle: the scenario's declared boundaries and the stand-in's records, never the guard's own log. | ADR T3 |
| FR-029 | The user-facing documentation pages in the documentation TODO list MUST be updated in the same change and audited against the code. | root `CLAUDE.md` DoD |
| FR-030 | Across a model switch within a turn on the same provider connection, the system MUST send eligible reasoning unchanged and MUST NOT remove it per model, relying on the documented provider behaviour that blocks a model cannot read are ignored without error. U13 (a real native main → native fallback → main transition) is the live evidence; U1 to U3 on two models are not. | D9 |
| FR-031 | When the open tool call's reply has no sendable reasoning (admission edit, or a reply from a model with no native reasoning): with an explicit effort, the thinking setting MUST be withheld and all earlier reasoning of the turn left out, recorded as one `reasoning_left_out` boundary if at least one block was left out; with provider-default effort, earlier eligible reasoning MUST still be sent and no boundary recorded. The loss MUST never be hidden and the configured fallback MUST never be bypassed. | FD-8, D5, D8 |
| FR-032 | The SPA MUST show technical detail for a rejected-request message only when Verbose chat was on at delivery, and MUST show the message without detail, and without a broken element, when it was off or after reload. Raw provider errors MUST NOT be stored for this. | D7 |
| FR-033 | The fallback line and rejected-request message MUST NOT move keyboard focus, MUST wrap at a 320-pixel width without horizontal scrolling, and the Verbose switch and "Technical details" disclosure MUST be keyboard-operable. | root `CLAUDE.md` DoD |
| FR-034 | Note and steering accounting MUST be content-free: per-send note counts by kind, `notes_other_series` (reported; not required to be 0 since 2026-12-28, N11), and per-turn `notes_added_<kind>`, `instruction_renders` and `steering_delivered`. | D3, D13 |
| FR-035 | On the native endpoint, every model id that starts with `claude-` MUST get the preserved-thinking rule unless it is on the list of older models. The list MUST match exact ids, dated ids and `@` forms only. A listed model MUST NOT receive the binding setting, its beta header or an added adaptive setting. Claude 3 names get no entry on either list, because all are retired (ADR A1). | A1 |
| FR-036 | A model id that starts with `claude-` MUST NOT receive a configured `temperature`, `top_p` or `top_k` on any endpoint the Anthropic adapter serves, unless it is on the list of older models that accept them. That list is separate from FR-035's and uses the same exact match. With thinking on, and for models that are not Claude, today's behaviour stays. | A1 |
| FR-037 | The Anthropic adapter MUST return the ordered list of a reply completely or not at all. A block kind it does not know, an ordinary text block without any text, or tool arguments that are not a valid JSON object, MUST give no list and one warning without the arguments. A reply with a missing part MUST NOT be sent back as complete. A thinking block without text but with a signature MUST be kept unchanged. | D5, A10 |
| FR-038 | Text, tool calls, signed reasoning blocks and the stored ordered list of a reply MUST come from one function when the reply is stored. Redaction, shortening and markup removal MUST happen there, once, for all four. A changed reply MUST keep no signed reasoning block; the reasoning text a person can see stays as today, and FR-031 (FD-8) alone decides what else the next request leaves out. Unchanged arguments MUST keep the provider's JSON text, and a redaction MUST NOT change any other value, large numbers included. The size limit MUST measure the argument text that would be stored; over the limit the whole text MUST be replaced by the same marker in both places, never cut. No list MUST be built when the adapter returned none. In a changed reply, the reasoning after a changed text is dropped as well. A stored text that became empty MUST NOT be sent as an empty block; the other parts keep their order. | D5, A10 |
| FR-039 | Only assistant replies and turn notes MUST carry a replay stamp; tool results, user messages and recalled messages MUST NOT. | D2, A10 |
| FR-040 | The relief notice MUST be a system message with one block of kind `relief_notice`. | D4, A10 |
| FR-041 | The count of left-out reasoning MUST survive when an operator's extra settings override the effort report. | D8, A10 |
| FR-042 | Extensions (`before_llm`, `after_llm`) MUST NOT be able to lose or misuse private replay data. Omnipus MUST keep that data on its own side and put it back on every message, and on a reply, whose visible content came back unchanged. A reply whose text or tool calls an extension changed MUST be stored as a changed reply (FR-038), with the extension's change and without an ordered list. A tool call has two forms: `Name` with `Arguments`, and `Function` with its JSON text. Both MUST be filled and equal before the first extension. After each extension, for the name and for the arguments, the form that this extension changed MUST count; if it changed both, `Name` and `Arguments` MUST count; a form missing from what comes back counts as not changed. The other form MUST then be brought in line, before the next extension, before storing and before running. Whether the reply was changed MUST be decided once, after the last extension. A message that an extension changed, added or moved MUST be treated as an ordinary message, and the check of FR-015 applies; its `replay_undeclared_change` line MUST say with `extension_changed` whether an extension changed the request. | D5, D6, A10 |
| FR-043 | A reply that had signed reasoning and lost it when it was stored MUST be counted in `replay_turn_summary` under its cause: redacted, shortened, markup removed or extension. This count MUST NOT create a boundary. | D13, A10 |

## Success Criteria

- **SC-001**: In integration tests, retention equals the oracle in 100% of requests across all scenarios, with zero undeclared events in every scenario that does not inject a change. Scenarios that inject one (S-16, S-40) log exactly their expected `replay_undeclared_change` lines, and the probe run in S-16 fails as specified.
- **SC-002**: Every mutant listed in test 24 makes at least one named test fail.
- **SC-003**: U11 (a), conversation E: in one turn with three tool steps and the answer, all four sends end with `outcome=ok`, and sends 2, 3 and 4 carry the reasoning of 1, 2 and 3 earlier replies. The native form of the same rule is proven by the automated tests named in the group "Automated test only, not tried with the real model", not by a real-model run.
- **SC-004**: U3: exactly one `replay_boundary cause=tools`, and on the two following sends, each with `returned > 0` on the first, `sent` equals the blocks returned since the boundary. The one boundary is also shown with a real model over OpenRouter (row U3); the `sent` count after it is proven only by the automated tests named in the group "Automated test only, not tried with the real model".
- **SC-005**: U12 and U12b: the line "Answered by the Fallback model (X) because Y rejected the request." is visible live, after reload and in paged history, exactly once, in a real browser.
- **SC-006**: Zero log lines contain prompt text, a signature, tool arguments or raw provider error bodies (scanned in test 23).
- **SC-007**: U9: with its prerequisites recorded as met, `llm_usage cache_read` is above zero on each send whose previous send wrote the cache with no boundary between them.
- **Goal, not a pass condition:** from the second message of a chat on, answered within 5 minutes, at least 90 % of the input tokens come from the cache. It is counted on a live instance after the landing. No test and no hands-on row fails on this figure.
- **SC-008**: the documentation audit finds zero false claims on the updated pages.
- **SC-009**: U13: within one turn, main (1, 1) → injected 400 at (2, 1) → fallback (2, 2) → main (3, 1) on two native Claude models, with zero `replay_boundary` lines, exactly one 400 in the turn (the injected one, identified in the proxy log) and zero 400 responses originating from Anthropic, and the `sent` of (3, 1) equal to the sum of `returned` over the earlier `ok` sends. Proven by the automated tests named in the group "Automated test only, not tried with the real model".

## Traceability Matrix (ADR decision → requirement → scenario → test → UAT row)

| ADR | Requirement | User story | Scenarios | Tests (order) | UAT |
|---|---|---|---|---|---|
| D1, D2 | FR-001, FR-002 | US-1 | S-01, S-03, S-05, S-06 | 1, 12, 16, 22 | U1, U2, U8 |
| D2 | FR-003 | US-1 | S-02 | 1, 8, 9, 16 | U5 |
| D2 | FR-004 | US-3 | S-13 | 12, 17 | U7 |
| D2, D8 | FR-005 | US-3 | S-12, S-15 | 2, 9, 17, 24 | U3 |
| D3 | FR-006 | US-2 | S-07, S-08, S-11, S-45 | 11 | U4 |
| D3 | FR-007 | US-2 | S-09 | 22, 51 to 54 | U2 |
| D4 | FR-008 | US-2 | S-10 | 15 | U2 (`instruction_renders`=1 only; the edit itself is automated only) |
| D3 | FR-009 | US-3 | S-13 | 17 | U7 |
| D5 | FR-010 | US-1 | S-03, S-04, S-06 | 5, 47 | U1 |
| D5 | FR-011 | US-5 | S-20 | 14, 19 | (automated only; see Ambiguity 3) |
| D6 | FR-012 | US-4 | S-18 | 31 | U12 |
| D6 | FR-013 | US-4 | S-12, S-18 | 13, 17, 31 | U3 |
| D6, D11 | FR-014 | US-3 | S-12, S-14, S-17, S-19 | 13, 17, 18 | U3, U6, U7 |
| D6 | FR-015 | US-4 | S-16, S-40 | 13, 24, 32 | — (defect path) |
| D7 | FR-016 | US-6 | S-01 | 6 | U1 |
| D7 | FR-017 | US-6 | S-21, S-22, S-24 | 7, 20, 49 | U12 |
| D7 | FR-018 | US-6 | S-21, S-23, S-25 | 20 | U12 |
| D8 | FR-019 | US-3 | S-15 | 8, 9, 17 | U3 |
| D9 | FR-020 | US-7 | S-26, S-27, S-59 | 3, 21, 48 | U10, U13 |
| D9 | FR-021 | US-7 | S-28 | 30 | U11 |
| D10 | FR-022 | US-8 | S-29, S-30, S-42, S-47 | 10, 36 | U9 |
| D13 | FR-023 | US-9 | S-14, S-18, S-31, S-32 | 23, 31 | U1 to U9 (evidence lines) |
| D7 | FR-024 | US-10, US-11 | S-33, S-34, S-35, S-36, S-37 | 25, 26, 28 | U12 |
| D7 | FR-025 | US-12 | S-23, S-38 | 29 | U12 |
| FD-6 | FR-026 | US-13 | S-39, S-44 | 27, 28, 33, 34, 35 | U12b |
| D3, D5 | FR-027 | US-2 | S-07, S-57 | 11, 5, 44 | — |
| T3 | FR-028 | US-4 | S-16 | 1 to 4, 24 | — |
| DoD | FR-029 | US-7 | S-28 | 30 | — |
| D9 | FR-030 | US-7 | S-26 | 3, 21 | U13 |
| FD-8, D5, D8 | FR-031 | US-5, US-7 | S-20, S-41, S-59 | 8, 9, 19, 21, 48 | U11 (b) (non-native fallback return, both efforts) |
| D7 | FR-032 | US-12 | S-38, S-43 | 29 | U12 (c), (d) |
| DoD | FR-033 | US-10, US-13 | S-46 | 28 | U12 (e) |
| D3, D13 | FR-034 | US-2, US-9 | S-31 | 23 | U2, U4, U5 |
| A1 | FR-035 | US-1, US-7 | S-48 | 6, 37 | U1 |
| A1 | FR-036 | US-1 | S-49 | 38 | (automated only) |
| D5, A10 | FR-037 | US-1 | S-50 | 39 | (automated only) |
| D5, A10 | FR-038 | US-5 | S-20, S-51 | 19, 40, 50 | (automated only) |
| D2, A10 | FR-039 | US-3 | S-52 | 41 | (automated only) |
| D4, A10 | FR-040 | US-3 | S-53 | 42 | U7 |
| D8, A10 | FR-041 | US-9 | S-54 | 43 | (automated only) |
| D5, D6, A10 | FR-042 | US-4, US-5 | S-55, S-56 | 45, 46 | (automated only) |
| D13, A10 | FR-043 | US-5, US-9 | S-55, S-58 | 23, 45 | (automated only) |

Completeness check: every FR has at least one scenario and one test. Every scenario S-01 to S-59 appears in at least one row.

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

**Live models: open.** Which models are proven live is decided together with the paid-test approval. The 5.6 and 5.5 names in U1 to U13 are the proposal and change with that decision. Automated tests and the stand-in rows (U12, U12b) do not wait for it.

**Common setup (every row):**
1. Use the setup the row names ("Test setups: unpaid and paid"). Build the exact candidate commit, start the instance with `OMNIPUS_LOG_LEVEL=info`, and record the commit SHA. Paid rows (U2 to U9 and U11, over OpenRouter since 2026-12-28) record the founder's approval receipt for that run before onboarding; no paid route is implied by this spec. Unpaid rows (U12, U12b) use only the dummy key and the stand-in.
2. Agent "UAT Append-only". Paid (changed 2026-12-28): the OpenRouter setup, provider `openrouter` with an approved OpenRouter key and the cheapest Claude model on its list that supports reasoning; no row from U2 to U9 needs a larger one, because they prove behaviour of the agent loop. The agent offers only the tools the rows use.

   The rows are run in six conversations, A to F; U2 to U9 share A to D, and one conversation proves several rows: **A** (U2, U8, U9): three turns of the six reads, with a gateway restart before the third. **B** (U3 with explicit effort, U4, U5, U6 a): the tool load, then U4's prompt with U5's steering text, then Stop once. **C** (U3 with default effort, U6 b): the tool load in a fresh chat, then Stop twice. **D** (U7): the shortening, with one rerun after recalibration. **E** (U11 a): its own short conversation on the largest Claude model on the list (proposed: `anthropic/claude-opus-5.6`), one prompt with three tool steps and the answer, a short agent and one tool, so that the body stays small. **F** (model change; no row of its own, its pass rule stands here): three messages in one chat on the candidate, the first on one Claude model, the second on another, the third back on the first within 5 minutes. The short conversation of the starting measurement is run again separately, without a change of model. PASS: no error and no fallback line; the first request after the change back reads more than 0 tokens from the cache (the number is reported, there is no pass limit for it); no `replay_boundary` line is caused by the change (FR-020). Each row is judged on its own turn's log lines; "new chat" in a row means a new turn where the row shares a conversation. Unpaid: provider `anthropic` with the dummy key and the stand-in's model ids. Reasoning effort set to an explicit level other than Off, unless the row says "default effort". Fallback models only where the row says so.
3. Tools, checked in the agent's Tools panel before the run: `read_file` is available from turn start (it is an always-sent tool, `pkg/tools/manifest.go`); `bash` is set to **Ask** for this agent and its "Never auto-approve" switch is on, so every `bash` step waits for the tester's approval. These approval prompts are the **synchronization points** used by U5 and U6. They are not clock evidence.
4. The workspace holds files `a.txt` to `f.txt`, one line each, and for U7 the seed files named there.
5. Evidence: a screenshot with the workspace and agent visible, plus an extract of the named log lines from `$OMNIPUS_HOME/logs/gateway.log` (they carry no prompt text). Setup receipts are kept apart from the product verdict.
6. Tester and validator use separate instances and accounts and do not confer before ruling (root `CLAUDE.md`, "Hands-on pipeline").
7. Rows that use the stand-in or the forwarding proxy finish setup first (onboarding, agent settings, fallback configuration), then call `POST /__standin/reset` and `POST /__standin/arm` immediately before the target turn. Requests before arming, including the key probe, never count. The stand-in log is part of the evidence.
8. Sends are identified by `(iteration, attempt)` from `thinking_replay`, never by a running "send number".
9. A row whose evidence is incomplete, or whose preconditions did not hold (for example no reasoning returned), is "not demonstrated", never PASS.

| Row | Steps | PASS when |
|---|---|---|
| U2 | OpenRouter setup. New chat. Send three times, as three turns: "Read a.txt, b.txt, c.txt, d.txt, e.txt and f.txt one at a time with separate read_file calls, waiting for each result before the next, then tell me all six lines." | Each turn lists the six lines, with at least 6 sequential `thinking_replay` lines with `outcome=ok`, zero `replay_boundary`, zero `replay_undeclared_change`, no fallback line, no 400 in the log. `notes_other_series` is above 0 from the second turn on and never falls inside a turn (N11). The usage line of the first request of each new turn shows `cache_read > 0` when the last request before it read or wrote the cache; otherwise "not demonstrated". Each `replay_turn_summary` shows `instruction_renders=1`. |
| U3 | OpenRouter setup. New chat. Precondition: `list_skills` is Allow for this agent and is not an always-sent tool (it is loaded on demand). Send: "Use ToolSearch to load the list_skills tool, call it once, then read a.txt and b.txt with separate read_file calls." Run once with explicit effort and once with default effort. | In each run: exactly one `replay_boundary cause=tools` (this route keeps the tool list that grows on a load; on routes where `loaded-tools-keep-the-start-spec.md` adds the tool in the conversation there is none); a `ToolSearch` call is visible in the chat before the `list_skills` call; both reads complete; zero undeclared; no 400. |
| U4 | OpenRouter setup. New chat. Send: "Run `sleep 70; cat a.txt` with bash, then `sleep 70; cat b.txt`, then `cat c.txt`, one command per step." Approve each prompt when it appears. | Live sanity only; the exact clock-note count is proven by the controlled-clock automated test 11, not here. PASS: the log times of the turn's first and last `thinking_replay` lines are at least 3 minutes apart; `replay_turn_summary.notes_added_clock` is at least 2 and at most the number of sends; across consecutive sends `notes_clock` never decreases and rises by at most 1; zero boundaries, zero undeclared. |
| U5 | OpenRouter setup. New chat. Send U4's prompt. At the approval prompt for `cat c.txt`, before approving, type "Also count the characters of each line." and send it; then approve. | The final answer includes the character counts; the steering text appears once in the chat; `replay_turn_summary.steering_delivered=1`; zero boundaries; zero undeclared. |
| U6 | OpenRouter setup. New chat. Send: "Run `sleep 20; cat c.txt` with bash, then `cat d.txt`." (a) Approve the first prompt and press Stop once while the sleep is running. (b) New chat, same prompt; approve, and press Stop twice while the sleep is running. | (a) The running command finishes or is shown as stopped; no tool card is created after the Stop press (the `cat d.txt` prompt never appears); a final summary arrives; one `replay_boundary cause=graceful_stop`. (b) The turn ends in the stopped state, with no fallback line and no further send in the log. |
| U7 | OpenRouter setup. Agent with `context_window_override` set to the value recorded in the UAT runbook (owner: the agent-loop developer, who calibrates it for the OpenRouter model before UAT so that the seed below triggers exactly one relief), and the default tool-result share. Seed files `big1.txt` to `big3.txt` of the sizes in the runbook. Send: "Read big1.txt, big2.txt and big3.txt one at a time, then read a.txt and b.txt, then summarise." While the second read runs, send the steering message "Also say which file was longest." | Exactly one `replay_boundary cause=relief`; the `messages` field of `thinking_replay` drops at the send after it (history actually shrank); the steering message is answered once (`steering_delivered=1`); zero undeclared. Zero or two relief boundaries: "not demonstrated"; recalibrate and rerun. |
| U8 | OpenRouter setup. Run one turn of U2. Restart the gateway. Send the same prompt again in the same chat. | The new turn completes and lists the six lines; no refusal, no fallback line; its first `thinking_replay` shows `notes_other_series` above 0 (the notes of the first turn were read back at their places); zero boundaries, zero undeclared. This is between-turn restart evidence only, not interrupted-turn evidence. |
| U9 | OpenRouter setup. Run one turn of U2 on a prompt whose system prompt and tools exceed the model's minimum cacheable length (taken from the provider's prompt-caching page at run time and recorded), with sends under 5 minutes apart, the same model, route and tools, and no boundary. | The first send's `llm_usage` shows `cache_write > 0` (the cache was written); every later send whose previous send wrote the cache shows `cache_read > 0`. Any precondition not met, or a route that reports no cache counts: "not demonstrated". No growth-per-step claim. This shows the cache mark of the OpenRouter route (`pkg/providers/common/cache_messages.go::markCacheMessages`), not the native one. |
| U10 | Non-Anthropic regression. Default: automated with the scripted provider. A paid live route runs only with the founder's approval receipt for that run; DeepSeek additionally needs explicit consent. | Automated: test 21 green on the candidate. Live (only if approved): one tool turn completes, with no native reasoning sent to that route. |
| U11 | Paid setup, separately approved (FD-4). Since 2026-12-28 only (a) is run with a real model, as conversation E: one prompt, "Read a.txt, b.txt and c.txt one at a time with separate read_file calls, then tell me the three lines." PASS for (a): four sends with `outcome=ok`; at sends 2, 3 and 4 the number of earlier replies in the request that carry reasoning details is 1, 2 and 3, counted outside the product without reading content; zero errors, no fallback line. (c) only if separately asked for; (b) is in the group "Automated test only" below. (b) Native Sonnet 5.6 as main through the forwarding proxy, the OpenRouter model as fallback. After setup, reset and arm `forward-inject-400` with `--nth 2 --count 2`; run U1's prompt once with explicit effort (the second injection rejects the one resend without effort); reset, re-arm with `--nth 2 --count 1` and run it again in a new chat with default effort. (c) Outside the product, a scripted probe sends one captured OpenRouter conversation twice: verbatim, then with the system prompt changed. | (a) Each later send's captured request carries the earlier sends' reasoning details; zero errors. (b) Default effort: (iteration 1, attempt 1) native, `ok`; (2, 1) native, `rejected`, marked injected in the proxy log; (2, 2) OpenRouter fallback, `ok`; (3, 1) native again. Explicit effort: the same, with one more injected rejection at (2, 2), the resend, and the fallback at (2, 3). Explicit effort: (3, 1) is preceded by one `replay_boundary cause=reasoning_left_out` and gets no 400 from Anthropic. Default effort: no boundary at (3, 1); if Anthropic returns a 400 there, the fallback line appears (never silent) and the result is recorded as evidence for Ambiguity 4, not PASS. One fallback line per run. (c) Verbatim succeeds, and the changed one is refused or reports a drop. If (c) shows no check at all, the result is "OpenRouter: not applicable", not PASS. The documentation claims OpenRouter coverage only after PASS. |
| U12 | Unpaid setup; stand-in in `refuse-main-once`; agent fallback set to the stand-in's fallback model. Each subcase starts in a new chat, after `reset` and `arm`, from the stated state. (a) Fallback configured: send "Read a.txt and tell me its line." (b) Reload the page after (a). (c) New state: remove the agent's fallback model and confirm it is gone in the agent settings; switch Verbose chat **on**; send the same message. Then, with the stand-in reset and not re-armed, send "Hello." (d) New state, independent of (c): fallback removed (confirm in the agent settings), Verbose chat **off**; send the same message; after the message arrives, switch Verbose chat on; then reload. (e) New state: fallback configured again; window 320 pixels wide; focus in the composer; send the same message. | (a) Stand-in log: exactly one refusal and one fallback request. "Answered by the Fallback model (X) because Y rejected the request." appears live, once; the answer appears once; exactly one `replay_boundary cause=binding_rejected`. (b) The same line once, in the same place. (c) The rejected-request message "We sent the model provider a request it rejected (HTTP 400: Bad Request; format). Open Verbose chat for technical details." actually arrives (stand-in log: one refusal, no fallback request) with a "Technical details" disclosure that opens by keyboard; "Hello." then completes normally. (d) The rejected-request message actually arrives (stand-in log: one refusal, no fallback request); it shows no technical detail, neither after switching Verbose on nor after the reload, and nothing broken in its place. (e) As (a), and focus stays in the composer and the line wraps with no horizontal scrolling. |
| U12b | Unpaid setup, mandatory (FD-6). (a) As U12 (a). Then reset the stand-in (now `healthy` behaviour, unarmed) and send short messages until the line is no longer in the first loaded page of history (the tester confirms the line is absent after reopening the chat until scrolling back loads an earlier page); reopen the chat and scroll back to it. (b) New chat, stand-in switched to `rate-limit-main` and armed; send a message. | (a) The line reads "Answered by the Fallback model (X) because Y rejected the request." live, after reopening, and when loaded by scrolling back, once each time, and never as a placeholder. (b) The line says "… because Y was unavailable" (other causes keep their wording, including any quote #1604 adds). |

### Automated test only, not tried with the real model

These rows and row parts are about the native Anthropic adapter (signed reasoning sent back, error mode with its header, native cache marks). The OpenRouter route does not use that adapter: it goes through `pkg/providers/openai_compat/provider.go::buildRequestBody` with its own reasoning carrier (`reasoning_details`, `pkg/providers/common/common.go::SerializeOpenRouterMessages`) and its own cache mark. So a run over OpenRouter cannot prove them, and no request is sent to the native address for a test. They are proven by the automated tests named here, which use the local stand-in. A stand-in test never counts as tried with a real model: for these points the first real-model evidence is the log lines and token counts of a live instance after the landing. SC-003, SC-009 and the `sent` part of SC-004 are in this group.

| Row | What it says | Why not over OpenRouter | Proven by |
|---|---|---|---|
| U1 | New chat. Send: "Read a.txt, b.txt, c.txt, d.txt, e.txt and f.txt one at a time with separate read_file calls, waiting for each result before the next, then tell me all six lines." Repeat in a new chat on Opus 5.6, and once more on Sonnet 5.5 as a regression check. PASS was the earlier form of SC-003 (SC-003 now names conversation E with four sends): at least 6 sequential `thinking_replay` lines with `outcome=ok` in the turn; `returned > 0` on at least one send before the last; at each send, `sent` equals the sum of `returned` over the earlier sends of the turn. The answer lists the six lines. Zero `replay_boundary`, zero `replay_undeclared_change`, no fallback line, no 400 in the log. | The `sent` and `returned` counts are counts of native reasoning blocks; error mode and its header exist only on the native adapter | Tests 5, 6, 16, 24, 37 |
| U13 | Paid setup, separately approved. Native Sonnet 5.6 main through the forwarding proxy, native Opus 5.6 fallback, **default effort** (with an explicit effort the injected 400 would be resent once to the main model and no fallback would happen). After setup, reset and arm `forward-inject-400` with `--nth 2` (a 400 does not cool the main model down). Run U1's prompt. PASS was: SC-009. Sends: (iteration 1, attempt 1) main, `ok`; (2, 1) main, `rejected`, marked injected in the proxy log; (2, 2) fallback, `ok`; (3, 1) main again. Zero `replay_boundary`; exactly one 400 in the turn, the injected one, and no 400 from Anthropic; the `sent` of (3, 1) equals the sum of `returned` over the earlier `ok` sends; one fallback line saying "… because Y rejected the request" (this injected 400 is not a reasoning refusal, so the provider's words may follow). | Needs two native models and the forwarding proxy in front of the native address | Tests 21, 31 |
| U11 (b) | Native main model through the forwarding proxy, OpenRouter model as fallback, with injected 400s, both efforts | Needs the native address | Tests 21, 48 |
| U2, part | The first request of a new turn carries no reasoning of earlier turns (`sent=0`), and begins exactly like the last request before it (N5) | Native reasoning counts; byte comparison needs captured requests | Tests 16, 22, 52 |
| U3, part | After the `tools` boundary, `sent` equals the blocks returned since the boundary | Native reasoning counts | Tests 12, 17 |
| U5, part | `sent` keeps growing across the sends after the steering message | Native reasoning counts | Tests 8, 16 |
| U7, part | After the `relief` boundary, `sent` equals the blocks returned since the boundary | Native reasoning counts | Tests 12, 17 |
| U8, part | After a restart the first request of the new turn shows `sent=0` | Native reasoning counts | Test 22 |
| U9, part | Place of the native cache marks, and real cache reads on the native address (S-47; test-order row 36 stays "no fake substitute": it is simply not tried before the landing) | Native adapter only | Test 10 for the place; real reads: live instance afterwards |

---

## Documentation TODO (user-facing pages; drafted by the developer of the change, then audited against the code)

| Page | Section | Change |
|---|---|---|
| `docs/operations/observability.md` | "Request layout" | Replace the hotfix text: notes follow their lifecycle and are kept for the turn; instructions are fixed per turn; earlier turns' reasoning is not sent; `"error"` mode replaces `"drop_block"`; boundary causes and their scope; an undeclared line can appear next to a boundary and is still a defect. The four lines with levels and fields, including the correlation fields (session, turn, iteration, attempt), that `thinking_replay` is written once per actual send including rejected ones and never for size measurements, and that note evidence is given as counts, never content. The four `reasoning_lost_<cause>` counts and what they mean. |
| `docs/hooks/README.md` | the LLM hooks (`before_llm`, `after_llm`) | An extension that only looks costs nothing. Changing a reply's text or tool calls costs that reply's reasoning. Changing or adding a message costs the earlier reasoning of the turn when the request then differs from the one before. Built-in extensions no longer see the signed reasoning blocks. |
| `docs/operations/observability.md` | "Model-call cache accounting" | The tail cache marker sits on the last supported block (never thinking or empty text); the cache-hit conditions (minimum length, a prior write, 5-minute lifetime, same model, route and tools, no boundary); no growth promise. |
| `docs/providers-and-models.md` | the fallback rules ("A fallback is not used for every error", as edited by the hotfix) | A reasoning refusal is one of the rejected requests that move to the next Fallback model, and the line says "… because Y rejected the request."; afterwards the turn continues without the earlier reasoning. With an explicit effort, a fallback reply from a model without native reasoning also costs the earlier reasoning when the turn returns to the main model (counted). No OpenRouter claim (FR-021). |
| `docs/troubleshooting.md` | "The provider rejects your model requests" and the `HTTP 400 … format` row | What the user sees: the "rejected the request" fallback line live, after reload and in history, without the provider's words when the cause is a reasoning refusal, or the rejected-request message with no fallback. To see technical detail, switch on Verbose chat **before** reproducing the failure; it is not recovered afterwards or after reload. How to find `replay_boundary` and `replay_undeclared_change` in the log; an `undeclared` line is a defect to report. |
| `docs/tools.md` | "Loaded tools stay with the conversation" | One sentence: loading a tool mid-turn costs the reasoning before it in that turn (FD-3). Tool availability and permission checks are not frozen by this: a Deny or removal still applies on the next step. |
| `docs/security.md` | "Entering a secret from a chat" | One sentence, scoped: when admission redacts or shortens a tool call, the model's signed reasoning of that reply is neither kept nor sent back (and, with an explicit effort, nor is the earlier reasoning of that turn sent). The thinking text shown in the chat stays as it is. Filtering itself stays best-effort and can be switched off, as the page already says. |
| `docs/agents.md` | where instruction files (`AGENT.md`) are described | Cross-reference: edits to instruction files take effect on the next turn, not mid-turn (link to the observability page). |
| Internal (not user-facing) | `docs/internal/specs/prompt-caching-spec.md` User Story 3; ADR "Context overflow …" and ADR-071 dated amendments; `docs/internal/architecture/AS-IS-architecture.md` | As listed in the ADR. |

---

## Ambiguity Warnings

| # | What's ambiguous | Likely agent assumption | Resolution |
|---|---|---|---|
| 1 | Exact wording of the minute clock, withdrawal and rubric-withdrawal notes | Invent short text | The wording is pinned **before RED**. Tests compare bytes between requests (identity, kind, count), not exact text, so the oracle does not depend on the wording. |
| 2 | The relief fixture for U7 | Guess a config value | Named: per-agent `context_window_override` plus seed files `big1.txt` to `big3.txt`. Owner: the agent-loop developer calibrates the value and sizes before UAT so that exactly one relief fires, and records them in the UAT runbook; the record is checked before UAT. Until recorded, U7 is not executable. |
| 3 | A live UAT row for admission edits (secret in a tool call) | Skip it, or induce a real secret | Kept automated only (S-20, both efforts), because forcing a model to write a secret into a tool call is unreliable live and must not be induced with a real secret. The same open-call mechanism is exercised live by U11 (b) with a non-native fallback reply. |
| 4 | Whether the real API accepts (i) the explicit-effort request with the thinking setting withheld, and (ii) the default-effort request that sends earlier reasoning while the open tool call's reply has none | Assume always | ❓ Unknown. Evidence: U3 (both efforts, after a tools boundary) and U11 (b) (both efforts, after a non-native fallback reply). A refusal there goes to the fallback with a visible line (FR-017, FD-5) and is recorded as evidence, not PASS; a recurring refusal goes to the founder. |
| 5 | What the landed hotfix does (was open while its last fix round ran) | Assume it matches FR-017 and S-22 | Resolved by reading `65a37d790`: a 400 does not cool the main model down; `effortResendFailure` lets a stopping resend error win; `logRecoveredRejections` logs each recovered rejection; the 400 predicate is stated under "Backend mapping". **Not** covered by the hotfix: `isEffortRejection` still resends every 400 that carried an effort, a binding refusal included. FR-017 and S-24 close that. |
| 6 | OQ-1 and OQ-2 | — | Resolved: FD-6 and FD-7. |
| 7 | The runnable stand-in for the browser rows and the fault proxy | Reuse an e2e mock ad hoc | Pinned. One plain-JavaScript module, `tests/e2e/fixtures/anthropic-standin-provider.mjs`, written by the test author before RED. It exports a start function for tests 28 and 29 (in-process, like the other `tests/e2e/fixtures/*-provider.ts` fixtures) and runs from the command line for U11 to U13 (`node … --port <p> --mode <mode>`). It speaks the Anthropic Messages API: `GET /v1/models` (answers the configured main and fallback model ids; setup traffic, never a trigger), JSON for non-streamed calls and the documented server-sent-event sequence for streamed calls. **Unpaid modes** (no outbound connection): `healthy`; `refuse-main-once` (after arming, the first main-model request that carries reasoning gets the documented binding 400, exactly once); `rate-limit-main` (after arming, every main-model request gets 429 until reset). In unpaid modes replies follow one fixed script: main iteration 1 returns reasoning and one `read_file a.txt` call; main iteration 2 and later return reasoning and a final text; the fallback model always returns a final text with no tool call, so a fallback ends the turn and the refusal count is deterministic. **Paid mode** `forward-inject-400` (only with `--forward https://api.anthropic.com --paid-approved <receipt id>`): forwards everything with the caller's key; after arming, answers the main model's Nth request (`--nth`, default 2, counted from arming) and the next `--count` minus 1 main-model requests (default `--count 1`) with a non-binding 400 (`invalid_request_error`, message "standin: injected rejection") without forwarding them, then disarms itself. The stand-in's main model id starts with `claude-` and is not an older model, so the protection applies to it. Control: `POST /__standin/reset` (disarms, clears counters), `POST /__standin/arm`, `GET /__standin/log` (per request: sequence, path, model, armed, outcome, injected; never bodies or keys). It does not enforce the prefix check; retention claims rest only on the Go strict fake. |
| 8 | What to do with an ordinary text block without any text in a reply | Send it back unchanged, or skip it silently | Neither. The API's request schema asks for at least one character, so sending it back may be refused. Leaving it out may fail the signature check; the documentation does not say. The rule taken (FR-037) sends no signature of that reply, so it cannot stop the turn; it costs that reply's reasoning. ❓ Open for the live check (#2274): do such blocks occur (the `empty_text` warning shows it), and may one be left out safely? |

## Evaluation Scenarios (Holdout)

> For post-implementation evaluation only. Not used in the TDD plan or the traceability matrix.

- **Happy 1**: a 10-step refactoring task on a real repository with Opus 5.6. Expected: completes; every step after the first carries the earlier reasoning; no fallback line.
- **Happy 2**: a goal-driven turn that widens its tools after step 1. Expected: one tools boundary; the tool summary appears once.
- **Happy 3**: a 3-turn conversation on Sonnet 5.6 with a long tool loop in each. Expected: no refusals; each turn starts with no earlier reasoning.
- **Error 1**: a refusal forced by the stand-in with no fallback. Expected: the rejected-request message; the next message works.
- **Error 2**: a build with a deliberately injected per-request timestamp in the instruction content. Expected: an error-level undeclared line per request, and the test suite fails.
- **Edge 1**: a turn that crosses midnight during a long loop. Expected: one clock note at 00:00 and no boundary.
- **Edge 2**: two browser tabs on the same chat during a refusal fallback. Expected: one line in each tab, once.

## Assumptions

- #1604's second part lands before the remaining build starts (dependency 3; the adapter half already exists), with a server sentence in the live fallback frame. If it does not, the frontend part and test 27 go back to the shape on the release at that time.
- The Anthropic documentation fetched on 2026-12-03, 2026-12-04 and 2026-12-25 is current when GREEN starts; the test author re-fetches the prefix-check page before RED.
- No cross-turn behaviour changes (FD-1).
- The browser stand-in and fault proxy are the pinned module of Ambiguity 7.
- A 400 rejection does not cool the main model down (verified at `65a37d790`).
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
| MAJ-005 carriers and OQ-1 B | OQ-1 decided (FD-6), so the B condition is gone. Contract-first section covers all three carriers and both inline AsyncAPI copies, one backend owner, regeneration and mapping precedence; raw-frame and history-path tests. The existing `model_not_found` gap is a rider proposal. | "Contract and data changes"; the rider section; US-13; S-39, S-44; FR-026; tests 27, 33, 34, 35; U12b |
| MAJ-006 logs cannot prove claims | Correlation fields (session, turn, iteration, attempt), one `thinking_replay` per actual send with `outcome`, size measurements excluded (AQ1 answered A), content-free note counts and `notes_other_series`, `instruction_renders`, `steering_delivered`, `messages`. U2 no longer infers note absence from a zero defect count. | Machine-verifiable "Correlation" and "Log lines"; US-9; S-31, S-32; FR-023, FR-034; U2, U4, U5, U7 |
| MAJ-007 cache marker on unsupported block | Tail marker on the last supported, non-empty block with no pending call; none if absent; marker count by lifetime and presence of system and tools (verified in `markCache`: system and tools only at one hour). Doc rule re-fetched. U9 prerequisites. ADR D10 gets a dated erratum. | US-8; S-29, S-30, S-42; FR-022; test 10; dataset "Cache marker"; U9; SC-007 |
| MAJ-008 UAT can pass without proof | U1 needs at least 6 sequential sends and nonzero reasoning; "not demonstrated" rule; real native → native → native transition in new U13 via the pinned fault proxy injecting a non-binding 400 (no cooldown follows a 400, verified at `b2ce84cfe`); U3 names `list_skills` and both efforts; approval prompts as synchronization points for U4 to U6; U7 fixture named with owner; FR-030 evidence moved to U13. Note of 2026-12-28: SC-003 was changed after this answer; it now names conversation E with four sends, and U1 is in the group of automated tests only. | UAT common setup; U1 to U13; SC-003, SC-004, SC-009; FR-030; Ambiguity 2 and 7 |
| MAJ-009 detail already discarded | Verbose on before the diagnostic step; off-at-delivery, enabled-later and reload outcomes specified without storing raw errors; state and journey table. | US-12 AS-3, AS-4; "UI states and user journey"; S-38, S-43; FR-032; test 29; U12 (c), (d) |
| MIN-001 timing prose | Timeline rule (request k vs reply k) applied to US-3, the behavioural contract, S-12, S-13, S-15, S-20; notes-only removal scoped to the pre-relief cleanup. | US-3; Behavioural Contract; Edge Cases; FR-009 |
| MIN-002 manifest lifecycle | Note-by-note lifecycle table; manifest not re-sent on a mid-turn load. | US-2; FR-006; S-08 |
| MIN-003 SC-001 vs S-16 | SC-001 limited to non-injected scenarios; S-16 has an expected diagnostic and a separate expected failing probe. | SC-001; S-16; machine-verifiable "Tests" |
| MIN-004 security framing | OQ-2 removed (FD-7, #2081, no premise asserted); security doc promise scoped to an actual admission edit; new security and user-promises section. | FD-7; "Security and user promises"; Documentation TODO (`docs/security.md`) |
| MIN-005 accessibility and catalogue | Accessibility and keyboard section (no new announcement, no focus steal, keyboard path, 320-pixel wrap); catalogue review recording reuse. | "Accessibility and keyboard"; "Design-system catalogue review"; S-46; FR-033; test 28; U12 (e) |
| MIN-006 Go version | Refers to the checked-out `go.mod` directive instead of copying a number. | Prerequisites |
| OBS-001 server-tool case | S-11 labelled synthetic protocol conformance; no server-tool support to be added. | Edge Cases; S-11; dataset "Notes" row 8 |
| AQ2 fixtures | Answered A: one pinned runnable stand-in and fault proxy, with modes, streaming and reset controls. | Ambiguity 7; UAT common setup item 7 |
| Structural: riders | Rider confirmation recorded as Unknown; one rider proposed. | Header; the rider section |
| Docs refinements | Observability correlation and counting, Verbose-first in troubleshooting, scoped security sentence, tools sentence on permissions, `docs/agents.md` cross-reference. | Documentation TODO |

## Review resolution (spec grill round 2, `6e2ae5275`, final)

All five findings are accepted; none is disputed. No founder decision was needed (grill round 2, "Questions for the founder").

| Finding | Change | Section(s) |
|---|---|---|
| R2-MAJ-001 freezing the whole system field breaks relief | Restored ADR D4's split: instruction blocks stay byte-identical for the series and are in no cause's scope; the history projections (breadcrumb from `rebuildBreadcrumb`, relief notice from `injectContextReliefNotice` / `refreshNotice`, both lifted into the system field by `buildParams`) may change only under `relief` or `rebuild`. Blocks carry a private kind; `part` now distinguishes `instructions` and `projections`. Relief alone: boundary, no undeclared (S-13, dataset row 1a). Relief plus an instruction change: boundary and undeclared `instructions` (S-40, row 1b). A projection change without relief: undeclared `projections` (S-40, row 1c). | "Declared causes and their scope"; log `part`; FR-008, FR-015; S-13; S-40; dataset "Combined changes"; test 13 |
| R2-MAJ-002 "unpaid" path needs live keys | New "Test setups: unpaid and paid": keyless `playwright.standin.config.ts` with no `globalSetup` (so no `preflightCheck` / `requireLiveModelKeys` and no live onboarding); isolated instance; dummy key only; stand-in started first and onboarded as provider `anthropic` with `endpoint`, so the key probe (`GET /v1/models`) hits the stand-in; unpaid modes open no outbound connection; the forwarding proxy is a separate paid setup that needs `--forward` and `--paid-approved`. | "Test setups: unpaid and paid"; Prerequisites; Development Setup; UAT common setup 1, 2, 7; Ambiguity 7 |
| R2-MAJ-003 UAT contradictions | U12: each subcase starts from a stated state in a new chat; (c) and (d) confirm the fallback is removed and assert that the rejected-request message actually arrived; `refuse-main-once` plus a terminating fallback script makes the refusal count exactly one. U11 and U13: sends named by `(iteration, attempt)`. SC-009: exactly the injected 400, zero from Anthropic. Faults are armed only after setup; setup probes never count. U4: approval times are no longer clock evidence; exact clock counts stay in controlled-clock test 11, and U4 is a bounded live sanity check. | U4, U11, U12, U12b, U13; SC-009; UAT common setup 3, 7, 8; Ambiguity 7; test 11 |
| R2-MIN-001 rider inconsistency | Rider approved (2026-12-04); every reference is now unconditional (header, rider section, contract steps and carrier table, test 34, UI/history dataset row 2, S-39). | Header; "Rider: `model_not_found` …"; "Contract and data changes"; test 34; dataset "UI and history" |
| R2-MIN-002 live cache reuse not in BDD | New S-47 (approved paid run only) traces US-8 AS-3 to U9 and SC-007; test-order row 36 names it as live acceptance, with no fake substitute. | S-47; test 36; matrix FR-022 |
| ADR addition "not purely factual" | Split into "Dated erratum (factual)" (D3, D10, D5/D11 scope wording) and "Founder amendments, 2026-12-04" (FD-6, FD-7, FD-8, citing the decision record and naming the two statements FD-6 supersedes). The three rows added to the ADR's founder table last round were moved into the amendments; no decision text changed. | ADR header block |

## Review resolution (update of 2026-12-25)

Review of the update at the top of this document. Verdict: revise; two major findings, four minor ones and one observation. Each was checked against the code and the provider's documentation. All are accepted. Two were solved differently from the proposal, with the reason given.

| Finding | Change | Section(s) |
|---|---|---|
| F1 (major): extensions lose or misuse the private replay data | Confirmed: a process hook returns JSON without the private fields, and a built-in hook can change the text beside an old ordered list. Omnipus keeps the data and puts it back where nothing visible changed. A reply whose text or tool calls changed is a changed reply. Added, changed and moved messages are ordinary messages. Part of the agent loop. | FR-042; US-5 AS-7; S-55, S-56; tests 45, 46; dataset "Extensions"; symbols; "Cluster placement"; hook documentation |
| F2 (major): the size limit measured another text than the one kept | Confirmed: the limit measures a re-encoded copy. It now measures the text that would be stored, in characters. Over it, the same marker goes into both places. The check before a tool runs is separate and unchanged. Numbers keep their exact value. | FR-038; "Stored reply"; S-51; test 40; dataset "One function, four views" rows 3 and 6 to 10 |
| F3 (minor): expected results contradicted single rows | Results are stated per row. "Only one function does this" is a criterion for the code review, not something a test can prove from outside. | S-50, S-51; test 40 |
| F4 (minor): "Opus 5.6 reads every listed model" | Wrong, corrected in ADR A3 with a link to the documentation. The behaviour does not change. One control added. | ADR A3; dataset "Transitions" row 2b |
| F5 (minor): user text after a tool result | The documentation settles it: a tool loop is one turn until the model gives its full answer. FR-003 already said so. Added to the tests. **Different from the proposal:** the adapter's input knows one form only (a tool result, then a user message), so both request forms are checked on the strict fake (test 1) and the one input form in tests 8 and 9. | S-02; tests 1, 8, 9 |
| F6 (minor): an ordinary text block without text | A rule was missing. **The simplest safe one:** the reply gets no ordered list, so its text and tool calls are sent without its reasoning. Neither sending the block back nor leaving it out is confirmed by the documentation. Open for the live check (#2274). | FR-037; test 39; dataset "Reply conversion" row 8; Ambiguity 8 |
| O1: the loss was not counted | Four counts in the existing summary line, one for each cause. No new boundary. Only signed reasoning is meant; the visible thinking text stays. | FR-043; "Log lines"; S-58; test 23 |
| Remarks on the tests | Model names: `@` forms, malformed dates, and a provider that is really not Anthropic's. "Transitions" row 4 named a thinking budget, which the adapter no longer sends. The Bedrock note test got its number. | Datasets "Model classes" rows 7 and 9 to 11, "Transitions" row 4; S-57; test 44 |

### Second check of FR-037, FR-038, FR-042 and FR-043

F2 is closed. One major and two minor findings, all checked and accepted.

| Finding | Change | Section(s) |
|---|---|---|
| N1 (major): a tool call has two forms, and FR-042 did not say which counts | Confirmed in the code: a filled map wins when a tool runs, a process hook sees only the JSON form, and the Anthropic adapter fills only the other one. So a change by one extension could be lost at the next. The form the extension changed counts, `Name` and `Arguments` if it changed both, and the other one is brought in line after each extension. No new type; FR-038 is unchanged. | FR-042; ADR A10; S-55; test 45; dataset "Extensions" rows 10 to 12 |
| N2 (minor): no test where only the earlier request was changed | Row added. | S-56; test 46; dataset "Extensions" row 13 |
| N3 (minor): no test for one reply with two causes | Case added: one per reply and cause, never per block or value. | S-58; test 23 |

### Addition while the adapter was built (2026-12-25)

No new requirement; existing ones are extended.

| Point | Change | Section(s) |
|---|---|---|
| What happens to a list part that cannot be sent | It is a fault in Omnipus and stops the request visibly; FD-8 has no exception. A first version that sent the request anyway was taken back. | FR-010; ADR D5; test 47 |
| Which refusal counts | Confirmed: only the exact documented words. | FR-017; test 7; dataset "Refusal classification" row 7 |
| Claude 3 names | Confirmed: no entry, all are retired. | FR-035, ADR A1; tests 37, 38; datasets "Model classes" row 12, "Sampling settings" row 7 |
| Reasoning after a changed text, including a text that became empty | Stated and given a test on the combined branch. | FR-038; test 19; dataset "Admission edits" rows 8 to 10 |

### Addition after the review of the adapter (2026-12-26)

No new requirement; existing ones are extended.

| Point | Change | Section(s) |
|---|---|---|
| Where reasoning may go back to | Only to the provider connection it came from. One new field in the replay stamp, `Provider`. No new boundary cause. | US-7 AS-5; FR-001, FR-005, FR-020, FR-030; "Conservative type design"; S-59; test 48; dataset "Transitions" rows 7 to 10 |
| A reasoning refusal is checked before a rejected effort | The rule was there; its own test was added, and `effort_request.go` now belongs to the adapter part. | FR-017; S-24; test 49; "Work split" |
| Redaction | The rule was there; one test now follows the secret from the stored views to the next request. | FR-038; test 50 |
