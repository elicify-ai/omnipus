# Feature Specification: Append-only request assembly (keep Claude's reasoning within a turn)

**Created**: 2026-12-04
**Status**: Draft (before grill round 1 of 2)
**Epic**: elicify-ai/omnipus#2079, "Epic: Anthropic reasoning replay and prompt caching (reliable long agent turns)" (P1); sub-issues #750, #654, #943, #815, #1323, #1456.
**Input**:
- The corrected ADR `docs/internal/architecture/ADR-20261203-append-only-request-assembly.md` (branch `architect/append-only-request`, commit `8b2f6d7f8`). Its decisions are D1 to D13.
- The ADR grill report `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/reviews-append-only-adr/grill-adr-96abad482.md`.
- The founder decisions `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-coordination-staging/decisions/2026-12-04-founder-append-only-adr-questions.md`.
- Code read at `release/v0.1.1` `f5fa94e1d`, plus the hotfix `landing/anthropic-thinking-replay` at `b2ce84cfe`.

**Depends on:** the landed commit of the hotfix fix round on `landing/anthropic-thinking-replay` (refusal classification and the effort-resend error). That round was still in progress when this was written. The implementing lead records the landed SHA here before RED starts. No requirement below may be implemented on a base that lacks it.

**Process note:** the plan-spec skill's two confirmation gates (Phase 1 and Phase 5.5) are met by the process, not by this draft. The requirements come from the corrected ADR and the founder decisions. Everything still open is listed under "Open questions for the founder" or "Ambiguity Warnings" and is settled in the founder interviews after grill rounds 1 and 2.

## Founder decisions (recorded exactly; not reopened here)

| ID | Founder answer (verbatim where recorded) | Meaning for this spec |
|---|---|---|
| FD-1 (Q1) | "ok we go with option a for reasoning" | Within one turn only. Measure retention, boundary frequency and cost before any cross-turn work. |
| FD-2 (Q2) | "Error, then fallback" | Explicit error mode. A refusal updates which reasoning may be sent and enters the configured fallback flow, with the existing visible chat line. |
| FD-3 (Q3) | "i accept but check if we have issues about anthropic and caching, combine them into a new p1 epic" | Accept the deliberate boundary at tool-set changes; log and count it; no Anthropic beta now. Epic #2079 created. |
| FD-4 (Q4) | "Real OpenRouter test first" | Claim OpenRouter coverage only after a real signed-replay and transition test, run separately with paid-run approval. |
| FD-5 (standing) | "a provider 400 falls back to the configured fallback with a visible chat line; real-API test on the founder's live app after landing" | Every provider 400 that is not a refusal, overflow or Stop goes to the configured fallback with the chat line. |

## Open questions for the founder

Each question below has context, options and a recommendation. Nothing here is decided by this spec. Requirements that depend on an answer are marked **[depends on OQ-n]**.

### OQ-1: Should the fallback chat line say that the request was rejected?

**Context.** When the main model refuses a request and the configured fallback model answers, the chat shows a grey line. Today it reads "Answered by the Fallback model (X) because Y was unavailable." The same sentence appears for rate limits, outages and rejected requests. On the wire, a rejected request is currently labelled `rate_limited` (`pkg/agent/fallback_note.go::fallbackUnavailableCode` maps every unclassified error to that value; unchanged in the hotfix at `b2ce84cfe`). The label is not shown to the user, but it is wrong.

Naming the rejection needs a new contract value. backend-lead adds `request_rejected` to `ProviderFallbackFrame.unavailable_code` and regenerates. The saved note sentence changes in the backend, and the live sentence changes in the frontend (`src/store/chat/slices/provider-frames.ts::assembleFallbackNoteMessage`). That is a small change on both sides, covered by US-13 and U12b.

| Option | What the user sees | Cost |
|---|---|---|
| **A (recommended)** | "Answered by the Fallback model (X) because Y rejected the request." for every rejected-request fallback, including the reasoning case. The wire label becomes correct. | One contract value, two sentence changes, tests. |
| B | Keep "was unavailable"; add the contract value only, so the wire label is correct but the text is unchanged. | One contract value; no text change. |
| C | Change nothing; the wire label stays `rate_limited`. | None, but a wrong label stays. |

Recommendation: **A**. It is honest, the work is small, and it fixes a wrong label that otherwise stays.
Answer: "OQ-1 A", "OQ-1 B" or "OQ-1 C".

### OQ-2: Should instruction files in the system prompt become a separate issue?

**Context.** Anthropic's documentation advises sending files that other people can edit, such as `AGENTS.md` or `CLAUDE.md`, only inside a tool result, never in the system prompt. The reason is prompt injection: text in the system prompt is trusted as the operator's instructions. Omnipus puts the workspace's `AGENT.md` and each mount's `CLAUDE.md` and `AGENTS.md` into the system prompt (`pkg/agent/workspace_instructions.go::buildWorkspaceInstructionsNote`). This feature does not change that; it only fixes those files for the length of a turn (FR-008). Moving them is a security and product design question with its own trade-offs: who edits mount files, whether users expect the agent to obey them, and how a mid-conversation update is delivered.

| Option | Meaning |
|---|---|
| **A (recommended)** | team-lead proposes one new issue under epic #2079, "Decide where editable instruction files go (system prompt or tool result)", for an architect ADR plus security-lead review. Nothing is filed until the founder says yes. |
| B | Fold it into this feature now. |
| C | Record it only in the ADR, with no issue. |

Recommendation: **A**. It is a separate design decision. Folding it in would grow this feature beyond its founder-set scope (FD-1). Answer: "OQ-2 A", "OQ-2 B" or "OQ-2 C".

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
| `pkg/agent/fallback_note.go::queueProviderFallbackNote`, `::fallbackUnavailableCode`, `::fallbackNoteText` | calls; modifies only under OQ-1 A | The fallback frame and saved note. |
| `pkg/providers/fallback.go::FallbackChain.Execute`; `pkg/providers/types.go::FailoverError.IsRetriable` (hotfix) | calls | A 400 moves to the next candidate. |
| `pkg/providers/anthropic/provider.go::buildParams`, `::parseResponse`, `::applyEffort`, `::currentLoopLacksThinkingBlocks` | modifies | Serialization, block order, continuation guard. |
| `pkg/providers/anthropic/thinking_binding.go` (hotfix) | modifies / deletes | Earlier-turn strip (deleted); `drop_block` (replaced by `error`); leave-out rule (kept, reported). |
| `pkg/providers/anthropic/cache_marks.go::markCache` | modifies | Tail cache breakpoint. |
| `pkg/providers/effortdialect/encode.go::Report`, `::ReportOptionKey`, `Sent` | extends | The per-request report channel from adapter to agent. |
| `pkg/providers/bedrock/provider_bedrock.go::currentLoopHasToolCall` | modifies | Reads the note marker. |
| `pkg/providers/protocoltypes/types.go::Message` | extends | Private fields only (`json:"-"`). |
| `src/components/chat/ProviderFallbackNoteLine.tsx`; `src/components/chat/SystemMessageRows.tsx`; `src/store/chat/slices/provider-frames.ts::handleProviderFrame`, `::assembleFallbackNoteMessage` | calls; modifies only under OQ-1 A | Live and replayed fallback line. |
| `contracts/components/schemas/ProviderFallbackFrame.yaml` | modifies only under OQ-1 A | The `unavailable_code` enum. |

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

The feature spans the agent loop (`pkg/agent`), the providers (`pkg/providers`, mostly `anthropic`) and, for the visible outcome only, the chat UI (`src/components/chat`, `src/store/chat`). One backend owner holds both Go areas. Frontend work is tests only, unless OQ-1 is answered A, in which case one frontend owner changes the sentence assembly (root `CLAUDE.md`, "Feature ownership").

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

The clock, the agent's scratchpad (`set_todos`), the goal checklist and the tool summary change during a turn. Today they are removed and rebuilt on every request, which invalidates the model's reasoning. With this story, each is added at the end when it changes and is then left in place for the rest of the turn.

**Why this priority**: it caused the same-turn refusal in the live log.

**Independent Test**: a scripted turn with a controlled clock and scratchpad changes shows each note added exactly when it changes, and earlier copies left unchanged.

**Acceptance Scenarios**:
1. **Given** a turn running across two minute changes, **When** requests are sent, **Then** one new clock note is added after each minute change, and none in between.
2. **Given** a scratchpad that is empty, then set, then changed, then cleared, **When** requests are sent, **Then** the turn carries exactly three scratchpad notes: the set copy, the changed copy, and a withdrawal that says it is empty.
3. **Given** a goal turn whose first request offers only the goal tools, **When** the full tool set returns, **Then** the tool summary appears for the first time on that request, and not on the first.
4. **Given** a turn that ended, **When** the next turn starts, **Then** the notes of the previous turn are not in its history.
5. **Given** an agent's instruction file (`AGENT.md`) edited during a turn, **When** the turn continues, **Then** the instructions sent stay as they were at turn start, and the edit takes effect on the next turn.

### User Story 3: Deliberate history changes cost reasoning once, and are counted (P1)

Omnipus must sometimes change history mid-turn: context relief, recalling an old conversation, loading a new tool, removing an image the model refused, a changed attachment, or a graceful stop. With this story, each such point is a boundary. Reasoning before it is never sent again, and reasoning produced after it is sent normally. The operator can see each boundary and its cause.

**Why this priority**: it removes repeated loss and makes the remaining loss measurable (FD-1, FD-3).

**Independent Test**: one scripted turn per cause, each showing one boundary with that cause and full retention after it.

**Acceptance Scenarios**:
1. **Given** a turn where the agent loads a new tool at step 2, **When** steps 3 and 4 run, **Then** one boundary with cause "tools" is recorded, and steps 3 and 4 carry the reasoning produced from step 2 on.
2. **Given** a turn that needs context relief that shortens the history from 100 entries to 20, **When** the next request is sent, **Then** one boundary with cause "relief" is recorded, the newest reasoning is still sent, the notes appear once each at the end, and a pending steering message is still delivered exactly once.
3. **Given** any boundary, **When** later requests in the same turn are sent, **Then** no reasoning from before the boundary is ever sent again.
4. **Given** a turn with boundaries, **When** it ends, **Then** the operator's log shows the number of boundaries by cause for that turn.

### User Story 4: Unexpected changes are caught, not hidden (P0)

A future code change might again rewrite something before reasoning. With this story, every final request is checked just before it is sent. A change that no code declared is still handled safely: the reasoning is left out and the request succeeds. It is also logged as an error and makes tests fail.

**Why this priority**: without it, the outage can return silently.

**Independent Test**: a deliberately broken build that re-renders the system prompt on every request fails the test suite, even though every request succeeds.

**Acceptance Scenarios**:
1. **Given** a change to the instructions or tool descriptions that no code declared, **When** the next request is checked, **Then** the earlier reasoning is left out, the request is sent, and an error-level line with cause "undeclared" is logged.
2. **Given** an attachment whose access was revoked between two attempts, **When** the next attempt is checked, **Then** the revoked content is not sent, a boundary with cause "attachments" is recorded, and no error-level line is logged.
3. **Given** a request retried after an effort rejection, or moved to a fallback candidate, **When** that attempt is checked, **Then** the check runs on that attempt's final form.

### User Story 5: Hidden secrets and oversized arguments never travel with reasoning (P0)

When the model writes a secret into a tool call, or writes arguments over the size limit, Omnipus stores a redacted or shortened version. With this story, that reply's reasoning is never sent back. The redacted or shortened version is what every later request carries, and nothing is kept unredacted to save a signature.

**Why this priority**: security and correctness. Without it, the very first replay is invalid.

**Independent Test**: a reply of the form reasoning → tool call with a secret → reasoning: the next request carries the redacted call and no reasoning from that reply, and earlier and later replies keep theirs.

**Acceptance Scenarios**:
1. **Given** a reply whose tool arguments are redacted when stored, **When** the next request is sent, **Then** it carries none of that reply's reasoning, and the redacted arguments.
2. **Given** a reply with arguments over the size limit, **When** the next request is sent, **Then** it carries none of that reply's reasoning, and the shortened marker.
3. **Given** such a reply in the middle of a turn, **When** later steps run, **Then** reasoning from the replies before and after it is still sent, and the provider reports no mismatch.

### User Story 6: A refusal falls back to the configured model (P0, backend and frontend)

If the provider still refuses the request because of reasoning, the user must not see a dead turn or a silent retry. With this story, the refusal moves to the configured fallback model, and the chat shows the existing fallback line (FD-2, FD-5).

**Why this priority**: founder rule, and it is the visible safety net.

**Independent Test**: a stand-in provider refuses the main model once; the fallback model answers, and the line appears.

**Acceptance Scenarios**:
1. **Given** an agent with a fallback model, **When** the main model refuses the request because of reasoning, **Then** the fallback model answers, and the chat shows "Answered by the Fallback model (X) because Y was unavailable." **[wording depends on OQ-1]**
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

### User Story 8: The prompt cache covers the growing request (P2)

With notes no longer rebuilt, each request in a turn is a stable extension of the one before. With this story, the cache marker is placed so the next request can reuse it.

**Why this priority**: cost, not correctness.

**Independent Test**: a marker-placement check on built requests.

**Acceptance Scenarios**:
1. **Given** a request ending with tool results and a note, **When** it is built, **Then** the last cache marker is on its final block.
2. **Given** two requests of one turn under 5 minutes apart, above the minimum cacheable length, with no boundary between them, **When** the second completes, **Then** its usage line reports cache reads above zero.

### User Story 9: The operator can measure retention and loss (P1)

The founder asked to measure before deciding on cross-turn work (FD-1). With this story, every turn reports what reasoning was returned, sent, left out and why.

**Why this priority**: it is the input to the next founder decision.

**Independent Test**: a scripted turn's summary line matches the scenario's known counts.

**Acceptance Scenarios**:
1. **Given** logging at info, **When** a request is sent, **Then** one line reports how many reasoning blocks were sent and how many were left out.
2. **Given** a finished turn, **When** the operator reads the log, **Then** one summary line reports the boundaries by cause, undeclared changes, refusals and fallbacks.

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

If every candidate refuses, or no fallback is set, the user sees the existing rejected-request message, can open Verbose chat for detail, and can simply send another message.

**Why this priority**: the visible outcome of the failure path.

**Independent Test**: a browser test with no fallback configured.

**Acceptance Scenarios**:
1. **Given** no fallback model, **When** the main model refuses, **Then** the chat shows "We sent the model provider a request it rejected (HTTP 400: Bad Request; format). Open Verbose chat for technical details."
2. **Given** that message, **When** the user sends a new message, **Then** the new turn runs normally.

### User Story 13: The fallback line names a rejection (P2, frontend and contract) [depends on OQ-1 = A]

If the founder chooses OQ-1 A, a fallback caused by a rejected request says so.

**Why this priority**: wording only; conditional.

**Independent Test**: component and browser tests on the new sentence, live and after reload.

**Acceptance Scenarios**:
1. **Given** a rejected-request fallback, **When** the line is shown live, **Then** it reads "Answered by the Fallback model (X) because Y rejected the request."
2. **Given** the same chat after a reload, **When** the line is shown, **Then** it reads the same sentence.
3. **Given** a rate-limit fallback, **When** the line is shown, **Then** it still reads "… because Y was unavailable."

---

## Behavioral Contract

Primary flows:
- When a turn runs several tool steps on a preserved-thinking model, the system sends each step all reasoning returned earlier in that turn, in received order.
- When the clock, scratchpad, goal checklist or tool summary changes, the system adds a new note at the end and leaves earlier notes unchanged.
- When a new turn starts, the system sends no reasoning from earlier turns.
- When the main model refuses because of reasoning and a fallback exists, the system answers with the fallback and shows the fallback line live and after reload.

Error flows:
- When no candidate can answer a refused request, the system shows the existing rejected-request message, and the next message starts clean.
- When a change happens that no code declared, the system leaves out the earlier reasoning, sends the request, logs an error-level line and counts it.
- When admission redacts or shortens a reply, the system never sends that reply's reasoning.

Boundary conditions:
- When history is rewritten on purpose, the system records exactly one boundary with its cause, never sends earlier reasoning again, and sends later reasoning normally.
- When relief shrinks the history, the system still sends the newest reasoning on the next request.
- When the model changes within a turn, the system records no boundary.

## Edge Cases

- Reasoning blocks with empty text: sent back unchanged (the documentation says such a block is complete).
- Two replies reusing one tool-call id: each reply's eligibility is its own.
- A boundary and an admission edit in the same step: one boundary; that reply's reasoning is not sent.
- A server tool call (native web search) with no result yet in the previous reply: the note goes in the next user message.
- A turn that ends with a graceful stop: the final request has no tools and one `graceful_stop` boundary; no tool runs afterwards.
- A forced (second) Stop: the turn ends stopped; no fallback is attempted.
- Two sessions running at once: independent eligibility and counters.
- Accumulated notes push the turn over budget: relief fires and collapses the notes to one copy each.
- The thinking setting is withheld for one request after a boundary: blocks the provider left out are never sent again.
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
- The system must not add a new screen or a new UI component; the existing fallback line is reused. The only frontend change is a sentence, and only if OQ-1 is A.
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

**Log lines** (names are part of the contract; fields are numbers and identifiers only):
- `replay_boundary`, level warn: `cause`, one of `relief`, `recall`, `rebuild`, `media_strip`, `continuation_strip`, `graceful_stop`, `binding_rejected`, `reasoning_left_out`, `tools`, `attachments`; also `session`, `turn`, `iteration`, `index`, `role`.
- `replay_undeclared_change`, level error: `session`, `turn`, `iteration`, `index`, `role`, `part` (one of `system`, `tools`, `messages`).
- `thinking_replay`, level info, one per completed request (written after the response): `provider`, `model`, `session`, `call`, `sent` (reasoning blocks in the request body), `left_out` (blocks not sent because ineligible), `returned` (reasoning blocks in this response).
- `replay_turn_summary`, level info, one per turn: `boundaries_<cause>` per cause, `undeclared`, `returned`, `sent_total`, `refusals`, `fallbacks`.

**Clock note:** the time is rendered to the minute. Two requests within the same minute carry the same clock note and add none.

**Tests:** in automated tests the count of `undeclared` events is exactly 0 for every scenario that does not inject one.

**Scope boundaries:** no new configuration key, no new REST route, no new WebSocket frame type. The only possible contract change is the `request_rejected` enum value, and only under OQ-1 A.

### Conservative type design

No user-visible nominal type is added. Private state (the replay stamp, the note marker, the ordered reply content) carries invariants (series, generation, immutability after admission), so private types are justified there.

---

## Prerequisites

- **Hardware / OS**: Linux, macOS or Windows (root `CLAUDE.md`, "Supported platforms").
- **Required runtimes**: Go per `go.mod` (`go 1.26.9` minimum); Node and npm for the SPA and Playwright.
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
- **Data out**: the existing `provider_fallback` frame (live), `replay_provider_fallback` (reload), and the existing `provider_request_rejected` error.
- **Contract**: unchanged, except the OQ-1 A enum value.
- **Development**: Playwright with a local HTTP stand-in provider (precedent `tests/e2e/provider-retry.spec.ts`, which points `api_base` at a mock server).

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

#### Scenario Outline S-07: Note lifecycle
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
| goal checklist removed | 7 | one withdrawal note |

#### Scenario S-08: Tool summary first appears after goal narrowing
**Traces to**: User Story 2, Acceptance Scenario 3
**Category**: Alternate Path
- **Given** a forced goal turn whose first request offers only the goal tools
- **When** the second request offers the full tools
- **Then** the first request has no tool summary, and the second has one
- **And** a boundary with cause "tools" is recorded on the widening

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

#### Scenario S-11: Note after an unanswered server tool call
**Traces to**: User Story 2, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a reply holding a server tool call with no result yet
- **When** the clock changes
- **Then** the clock note goes into the next user message, not after that reply

### Feature: Boundaries

#### Scenario Outline S-12: One boundary per deliberate rewrite
**Traces to**: User Story 3, Acceptance Scenarios 1 and 3
**Category**: Happy Path
- **Given** a turn where `<rewrite>` happens before step 3
- **When** steps 3 and 4 run
- **Then** exactly one boundary with cause `<cause>` is recorded
- **And** steps 3 and 4 carry the reasoning returned from step 3 on
- **And** no block returned before the boundary is sent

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
- **When** relief reduces the history to 20 entries
- **Then** one boundary with cause "relief" is recorded
- **And** the notes appear once each, at the end
- **And** the steering message is delivered exactly once
- **And** the reasoning returned by the next step is sent on the step after

#### Scenario S-14: Boundary counts in the turn summary
**Traces to**: User Story 3, Acceptance Scenario 4
**Category**: Happy Path
- **Given** a turn with one tools boundary and one relief boundary
- **When** the turn ends
- **Then** the summary line reports one boundary for "tools", one for "relief" and zero undeclared

#### Scenario S-15: Thinking withheld once, then restored, with explicit and default effort
**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a tools boundary at step 2, with effort `<effort>`
- **When** steps 3, 4 and 5 run
- **Then** the thinking setting is withheld on at most step 3
- **And** steps 4 and 5 carry the reasoning returned from step 3 on

**Examples**: `<effort>` = an explicit positive effort; the provider default.

### Feature: Final-attempt check

#### Scenario S-16: An undeclared change is caught
**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Error Path
- **Given** a test build that changes a tool description between steps
- **When** step 3 is checked
- **Then** the earlier reasoning is left out, and the request succeeds
- **And** one error-level `replay_undeclared_change` line is logged
- **And** the test fails on the undeclared count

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
- **Given** a primary attempt rejected for effort and resent, then a fallback candidate
- **When** each attempt is prepared
- **Then** each is checked after its own preparation
- **And** the captured HTTP bodies match what was checked

#### Scenario S-19: A newer PDF displaces an older one under the budget
**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a turn where a new PDF pushes an older one out of the budget
- **When** the next attempt is checked
- **Then** one boundary with cause "attachments" is recorded, and no undeclared change

### Feature: Admission edits

#### Scenario Outline S-20: Edited reply sends no reasoning
**Traces to**: User Story 5, Acceptance Scenarios 1 to 3
**Category**: Error Path
- **Given** step 2 returns reasoning → tool call with `<edit>` → reasoning
- **When** steps 3 and 4 are sent
- **Then** they carry no reasoning from step 2, and carry the `<stored form>`
- **And** they carry the reasoning of steps 1 and 3
- **And** the stand-in reports no mismatch

**Examples**:

| edit | stored form |
|---|---|
| a secret in an environment override | the redacted arguments |
| arguments over the size limit | the "arguments elided over bound" marker |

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
- **Given** a fallback after a refusal at step 2
- **When** step 3 is sent
- **Then** it goes to the main model and carries no reasoning returned before the refusal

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
- **Given** step 2 answered by a fallback Claude model because of a non-refusal error
- **When** step 3 returns to the main model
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
- **Given** a built request ending with tool results and a clock note
- **When** cache markers are placed
- **Then** the tail marker is on the final block, and three markers exist in total

#### Scenario S-30: No tail marker inside an open tool call
**Traces to**: User Story 8, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a built request whose last assistant message has a tool call without a result
- **When** cache markers are placed
- **Then** the tail marker is on the last block before that tool call

### Feature: Measurement

#### Scenario S-31: Per-request and per-turn lines
**Traces to**: User Story 9, Acceptance Scenarios 1 and 2
**Category**: Happy Path
- **Given** logging at info and a scripted turn with known counts
- **When** the turn ends
- **Then** each request has one `thinking_replay` line whose `sent` equals the oracle count
- **And** one `replay_turn_summary` line matches the scenario's boundaries, refusals and fallbacks
- **And** no line contains prompt text, a signature or tool arguments

#### Scenario S-32: Two sessions at once
**Traces to**: User Story 9, Acceptance Scenario 2
**Category**: Edge Case
- **Given** two sessions running turns at the same time, one with a boundary
- **When** both end
- **Then** each summary reports only its own boundaries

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
- **Given** no fallback model, and the stand-in refusing the main model
- **When** the user sends a message
- **Then** the chat shows the existing rejected-request message, and Verbose chat shows the technical detail
- **And** a second message completes normally

#### Scenario S-39: Rejection wording [depends on OQ-1 = A]
**Traces to**: User Story 13, Acceptance Scenarios 1 to 3
**Category**: Happy Path
- **Given** a fallback caused by `<cause>`
- **When** the line is shown live and after a reload
- **Then** it reads `<sentence>` both times

**Examples**:

| cause | sentence |
|---|---|
| rejected request | Answered by the Fallback model (X) because Y rejected the request. |
| rate limit | Answered by the Fallback model (X) because Y was unavailable. |
| model not found | Answered by the Fallback model (X) because Y was not found or is not offered by its provider. |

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

| Order | Test name | Level | Traces to | Description |
|---|---|---|---|---|
| 1 | `anthropictest/TestFake_HonestReplayNoError` | Unit | S-01 | Instrument: append-only replay passes |
| 2 | `anthropictest/TestFake_CatchesEachKnownEdit` (table) | Unit | S-16, S-20 | Edited first message, gap, reorder, changed same-message text, changed tool, added tool, removed note, re-sent left-out block; each fails |
| 3 | `anthropictest/TestFake_ModelSwitchDropsSilently` | Unit | S-26 | Unreadable blocks dropped, no error |
| 4 | `anthropictest/TestFake_RuleMutationProbes` | Unit | all | Each rule disabled makes its named test fail |
| 5 | `anthropic/TestBuildParams_ReplaysReceivedOrder` | Unit | S-04, S-06 | Ordered blocks, empty-text thinking |
| 6 | `anthropic/TestBuildParams_ErrorModeAndBeta` | Unit | S-01 | `"error"`, header present, never `drop_block`, never with thinking off |
| 7 | `anthropic/TestClassify_BindingRefusal` | Unit | S-21, S-24 | Captured live bodies classify; other 400s do not |
| 8 | `anthropic/TestContinuationGuard_OpenToolCallOnly` | Unit | S-15 | Preserved models: only the open tool call counts |
| 9 | `anthropic/TestLeaveOutReported` | Unit | S-15 | Withheld or off reports the left-out count |
| 10 | `anthropic/TestMarkCache_TailOnLastBlock`, `_OpenToolCall` | Unit | S-29, S-30 | Marker placement |
| 11 | `agent/TestTurnNotes_Lifecycle` (table) | Unit | S-07, S-08, S-11 | Note lifecycle rows |
| 12 | `agent/TestReplayStamp_Eligibility` | Unit | S-12, S-13 | Generation rules; history shrink |
| 13 | `agent/TestAttemptCheck_DeclaredVsUndeclared` | Unit | S-16, S-17, S-19 | Classification and log level |
| 14 | `agent/TestAdmission_EditedReplyNotReplayable` | Unit | S-20 | Redaction and elision |
| 15 | `agent/TestInstructionsFrozenPerSeries` | Unit | S-10 | Bytes equal within a series |
| 16 | `agent/TestReplayIntegration_SixSteps` | Integration | S-01, S-02, S-03 | Oracle retention over HTTP bodies |
| 17 | `agent/TestReplayIntegration_Boundaries` (table) | Integration | S-12, S-13, S-14, S-15 | One boundary per cause; retention after |
| 18 | `agent/TestReplayIntegration_Attachments` | Integration | S-17, S-19 | Revocation, displacement, fallback presentation |
| 19 | `agent/TestReplayIntegration_Admission` | Integration | S-20 | Edited replies |
| 20 | `agent/TestReplayIntegration_RefusalFallback` | Integration | S-21, S-22, S-23, S-24, S-25 | Chain, frame, note, effort untouched, Stop |
| 21 | `agent/TestReplayIntegration_Transitions` | Integration | S-26, S-27 | Model and route switches |
| 22 | `agent/TestReplayIntegration_Restart` | Integration | S-05, S-09 | New series after restart; no notes persisted |
| 23 | `agent/TestReplayIntegration_LogsAndCounters` | Integration | S-14, S-31, S-32 | Lines, counts, no content leaks, concurrency |
| 24 | `agent/TestReplayMutants` | Integration | S-01, S-16 | Always-strip, per-request system timestamp, no admission rule, reordered blocks, re-sent left-out block, guard scanning all tool calls, undeclared logged as declared: each makes a named test fail |
| 25 | `src/store/chat/slices/provider-frames.binding-fallback.test.ts` | Unit (Vitest) | S-33, S-34 | Frame → note message, dedupe per pair |
| 26 | `src/components/chat/SystemMessageRows.provider-fallback-binding.test.tsx` | Unit (Vitest) | S-33, S-36 | Live and replay rows render the line once |
| 27 | `src/store/chat/slices/provider-frames.request-rejected.test.ts` [OQ-1 A] | Unit (Vitest) | S-39 | Sentence per code |
| 28 | `tests/e2e/reasoning-refusal-fallback.spec.ts` | E2E | S-33, S-35, S-36, S-37 | Stand-in provider refuses the primary; line live, reload, reconnect; no duplicates |
| 29 | `tests/e2e/reasoning-refusal-no-fallback.spec.ts` | E2E | S-23, S-38 | Rejected-request message, Verbose chat, next message works |
| 30 | docs-verifier audit of the user documentation | Review | S-28 | No OpenRouter claim before U11 |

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
| 8 | Prior reply holds an unanswered server tool call | Ordering | note in next user message | S-11 |

#### Dataset: History shape and eligibility

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | 1-step turn | Min | no replay needed | S-01 |
| 2 | 6-step turn | Normal | full retention | S-01 |
| 3 | 40-step turn | Large | full retention | S-01 |
| 4 | Relief 100 → 20 entries | Shrink | next fresh block sent | S-13 |
| 5 | Two replies reuse one tool-call id | Identity | independent eligibility | S-12 |
| 6 | Boundary and admission edit in one step | Combined | one boundary; edited reply unsent | S-20 |
| 7 | Reasoning block with empty text | Empty | sent unchanged | S-06 |
| 8 | Two concurrent sessions | Concurrency | independent | S-32 |

#### Dataset: Admission edits

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | Environment override secret in arguments | Security | redacted; reply's reasoning unsent | S-20 |
| 2 | Arguments exactly at the size bound | Max | stored unchanged; reasoning sent | S-20 |
| 3 | Arguments one character over the bound | Max+1 | elided; reasoning unsent | S-20 |
| 4 | Arguments with keys reordered by marshalling | Key order | not an edit; reasoning sent | S-20 |

#### Dataset: Transitions

| # | Input | Boundary type | Expected | Traces to |
|---|---|---|---|---|
| 1 | Sonnet 5.5 → Opus 5.5 → Sonnet 5.5 | Model switch | no boundary; no error | S-26 |
| 2 | Opus 5.5 → Sonnet 5.5 (cannot read) | Unreadable | silently ignored by stand-in | S-26 |
| 3 | Native → OpenAI-compatible | Route switch | no native reasoning sent | S-27 |
| 4 | Native → older Claude with budget thinking | Validity | provider leaves out and reports; agent records boundary | S-15 |

### Regression test requirements

| Existing behaviour | Existing test | New regression test needed | Notes |
|---|---|---|---|
| Relief, recall, truncation and goal-narrowing product behaviour | existing `pkg/agent` relief, recall, truncation and goal tests | No | Must pass unchanged, apart from dated spec-change notes where they asserted the request-only note |
| Fallback once per chat per pair; live and replay wording | `src/test/history-paging.provider-fallback.test.tsx`, `src/components/chat/SystemMessageRows.provider-fallback-wrap.test.tsx` | Yes: tests 25 and 26 | Reasoning-refusal path |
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
| FR-006 | The clock, scratchpad, goal checklist and tool summary MUST be added as new notes when they change, follow the lifecycle in S-07 and S-08, and never be rewritten or removed during ordinary operation. | D3 |
| FR-007 | Notes MUST NOT be written to the session store. | D3 |
| FR-008 | The instruction content MUST be rendered once per turn and reused byte for byte, including after a boundary. | D4 |
| FR-009 | At a relief boundary, only notes MAY be removed and reseeded once each. Steering and continuation controls MUST stay protected. | D3 |
| FR-010 | Each reply MUST be stored once in received order as the single authority for replay; replies MUST be sent back in that order. | D5 |
| FR-011 | A reply changed by admission (redaction, elision) MUST NOT have any of its reasoning sent. | D5 |
| FR-012 | Every final attempt (plain, effort resend, fallback candidate) MUST be checked after its own preparation and before sending. | D6 |
| FR-013 | The comparison baseline MUST be the attempt that produced the newest eligible reply. | D6 |
| FR-014 | A declared rewrite MUST record one boundary with its cause at warn level. | D6, D11 |
| FR-015 | An undeclared change MUST leave out earlier reasoning, still send the request, and log `replay_undeclared_change` at error level. | D6 |
| FR-016 | Native requests to preserved-thinking models carrying reasoning MUST use explicit `"error"` mode with the beta header, and MUST NEVER use `"drop_block"`. | D7, FD-2 |
| FR-017 | A reasoning refusal MUST be classified separately, MUST NOT be treated as an effort rejection, MUST end eligibility of current reasoning, and MUST enter the configured fallback chain. | D7, FD-2, FD-5 |
| FR-018 | After a refusal, the existing fallback frame and saved note MUST be produced; with no candidate able to answer, the existing `provider_request_rejected` outcome MUST be shown. | D7 |
| FR-019 | For preserved-thinking models, the continuation guard MUST consider only the open tool call. A provider-side leave-out MUST be reported and recorded as a boundary. | D8 |
| FR-020 | A model change MUST NOT be a boundary. Each route MUST send only its own reasoning carrier. | D9 |
| FR-021 | OpenRouter coverage MUST NOT be claimed in any document until U11 passes. | D9, FD-4 |
| FR-022 | The tail cache marker MUST sit on the last block with no open tool call; notes MUST NOT be skipped. | D10 |
| FR-023 | Each request MUST log `thinking_replay`, and each turn `replay_turn_summary`, at info, with numbers and identifiers only. | D13 |
| FR-024 | The SPA MUST show the existing fallback line live, once per chat per model pair, and again once after reload or reconnect, for a reasoning-refusal fallback. | D7 |
| FR-025 | The SPA MUST show the existing rejected-request message when no candidate answers, and the next message MUST work. | D7 |
| FR-026 | **[depends on OQ-1 = A]** The fallback frame MUST carry `request_rejected` for a rejected-request fallback, and the line MUST read "… because Y rejected the request." live and after reload. | OQ-1 |
| FR-027 | The request-only note marker and its helpers MUST be deleted with no shim; the flat "thinking first" serializer MUST be deleted. | D3, D5 |
| FR-028 | Tests MUST use an independent oracle: the scenario's declared boundaries and the stand-in's records, never the guard's own log. | ADR T3 |
| FR-029 | The user-facing documentation pages in the documentation TODO list MUST be updated in the same change and audited by docs-verifier. | root `CLAUDE.md` DoD |
| FR-030 | Across a model switch within a turn, the system MUST send eligible reasoning unchanged and MUST NOT remove it per model, relying on the documented provider behaviour that blocks a model cannot read are ignored without error. U1 to U3 on two real models confirm it. | D9 |

## Success Criteria

- **SC-001**: In integration tests, retention equals the oracle in 100% of requests across all scenarios, with zero undeclared events.
- **SC-002**: Every mutant listed in test 24 makes at least one named test fail.
- **SC-003**: U1: on Claude Sonnet 5.5 and Claude Opus 5.5, in a 6-step turn, `thinking_replay.sent` at step k equals the number of reasoning blocks returned in steps 1 to k-1, with zero `replay_boundary` lines, zero fallback lines and zero 400 responses.
- **SC-004**: U3: exactly one `replay_boundary cause=tools`, and full retention on the two following steps.
- **SC-005**: U12: the fallback line is visible live and after reload, exactly once, in a real browser.
- **SC-006**: Zero log lines contain prompt text, a signature, or tool arguments (scanned in test 23).
- **SC-007**: U9: `llm_usage cache_read` is above zero on steps 2 and later under the stated conditions.
- **SC-008**: docs-verifier reports zero FALSE claims on the updated pages.

## Traceability Matrix (ADR decision → requirement → scenario → test → UAT row)

| ADR | Requirement | User story | Scenarios | Tests (order) | UAT |
|---|---|---|---|---|---|
| D1, D2 | FR-001, FR-002 | US-1 | S-01, S-03, S-05, S-06 | 1, 12, 16, 22 | U1, U2, U8 |
| D2 | FR-003 | US-1 | S-02 | 16 | U5 |
| D2 | FR-004 | US-3 | S-13 | 12, 17 | U7 |
| D2, D8 | FR-005 | US-3 | S-12, S-15 | 2, 9, 17, 24 | U3 |
| D3 | FR-006 | US-2 | S-07, S-08, S-11 | 11 | U4 |
| D3 | FR-007 | US-2 | S-09 | 22 | U2 |
| D4 | FR-008 | US-2 | S-10 | 15 | U2 |
| D3 | FR-009 | US-3 | S-13 | 17 | U7 |
| D5 | FR-010 | US-1 | S-04, S-06 | 5 | U1 |
| D5 | FR-011 | US-5 | S-20 | 14, 19 | (automated only; see Ambiguity 3) |
| D6 | FR-012 | US-4 | S-18 | 18, 20 | U12 |
| D6 | FR-013 | US-4 | S-12, S-18 | 13, 17 | U3 |
| D6, D11 | FR-014 | US-3 | S-12, S-14, S-17, S-19 | 13, 17, 18 | U3, U6, U7 |
| D6 | FR-015 | US-4 | S-16 | 13, 24 | — (defect path) |
| D7 | FR-016 | US-6 | S-01 | 6 | U1 |
| D7 | FR-017 | US-6 | S-21, S-22, S-24 | 7, 20 | U12 |
| D7 | FR-018 | US-6 | S-21, S-23, S-25 | 20 | U12 |
| D8 | FR-019 | US-3 | S-15 | 8, 9, 17 | U3 |
| D9 | FR-020 | US-7 | S-26, S-27 | 3, 21 | U10 |
| D9 | FR-021 | US-7 | S-28 | 30 | U11 |
| D10 | FR-022 | US-8 | S-29, S-30 | 10 | U9 |
| D13 | FR-023 | US-9 | S-14, S-31, S-32 | 23 | U1 to U9 (evidence lines) |
| D7 | FR-024 | US-10, US-11 | S-33, S-34, S-35, S-36, S-37 | 25, 26, 28 | U12 |
| D7 | FR-025 | US-12 | S-23, S-38 | 29 | U12 |
| OQ-1 | FR-026 | US-13 | S-39 | 27 | U12b |
| D3, D5 | FR-027 | US-2 | S-07 | 11, 5 | — |
| T3 | FR-028 | US-4 | S-16 | 1 to 4, 24 | — |
| DoD | FR-029 | US-7 | S-28 | 30 | — |
| D9 | FR-030 | US-7 | S-26 | 3, 21 | U1 to U3 |

Completeness check: every FR has at least one scenario and one test. Every scenario S-01 to S-39 appears in at least one row.

---

## Reachability

| Question | Answer | Evidence |
|---|---|---|
| Who invokes it? | Every agent turn whose model is a Claude model reached through the Anthropic provider; no setting, no new tool. | `callProviderOnce` → `runProviderAttempt` is on every turn's path (3 call sites). |
| New agent tool or policy entry? | None. No tool registration is needed. | Not a tool. |
| What the user sees | The existing fallback line in the chat (`SystemMessageRows` → `ProviderFallbackNoteLine`), live and after reload; the existing rejected-request message; otherwise agents that no longer fail or lose reasoning. | `src/components/chat/SystemMessageRows.tsx`; `src/store/chat/slices/provider-frames.ts` |
| What the operator sees | `replay_boundary` (warn), `replay_undeclared_change` (error), `thinking_replay` and `replay_turn_summary` (info) in `$OMNIPUS_HOME/logs/gateway.log`. | FR-014, FR-015, FR-023 |
| Is the test plan executed? | No. Written at spec time; RED, GREEN and CHECK execute it; UAT runs on the exact candidate commit. | Process |

Delivery is reported in two separate lines: "code correct and tested", and "reachable by a user or agent" (U1 and U12 evidence).

---

## Spec-time UAT rows (hands-on, exact candidate commit)

**Common setup (every paid row):**
1. Build the exact candidate commit and start a standing UAT instance with `OMNIPUS_LOG_LEVEL=info`.
2. Record the commit SHA and the founder's run approval in the evidence folder.
3. Use provider `anthropic` with the founder's key. Use agent "UAT Append-only" with model `claude-sonnet-5-5`, with a second run on `claude-opus-5-5` for U1 to U3. Set the agent's reasoning effort to an explicit level other than Off, except where a row says otherwise. Add one fallback model where a row says so.
4. The workspace holds files `a.txt` to `f.txt`, one line each.
5. Evidence: a screenshot with the workspace and agent visible, plus an extract of the log lines named in the row, from `$OMNIPUS_HOME/logs/gateway.log`, with no prompt text.
6. Tester and validator use separate instances and accounts and do not confer before ruling (root `CLAUDE.md`, "Hands-on pipeline").

| Row | Steps | PASS when |
|---|---|---|
| U1 | New chat. Send: "Read a.txt, b.txt, c.txt, d.txt, e.txt and f.txt one at a time with separate tool calls, then tell me all six lines." | The answer lists the six lines. For each step k ≥ 2, `thinking_replay.sent` equals the sum of `thinking_replay.returned` over the earlier steps of this turn. Zero `replay_boundary`, zero `replay_undeclared_change`, no fallback line, no 400 in the log. Repeat on Opus 5.5. |
| U2 | In the same chat, send U1's prompt twice more, as two further turns. | Each turn completes. The first `thinking_replay` of each new turn shows `sent=0`. Within each turn, as U1. No notes from earlier turns appear in later requests (`replay_turn_summary` shows zero undeclared). |
| U3 | New chat. Send: "Use ToolSearch to find and load a tool you have not used yet in this chat, use it once, then read a.txt and b.txt with separate calls." | Exactly one `replay_boundary cause=tools`. On the two read steps after it, `sent` equals the blocks returned since the boundary. Zero undeclared. |
| U4 | New chat. Send: "Read a.txt, wait by reading each file again slowly one per step until at least two minutes have passed by the clock in your context, then report the times you saw." | The number of clock notes (`replay_turn_summary` or request extract) equals the observed minute changes plus one. Zero boundaries and zero undeclared. |
| U5 | Start U1's prompt. During step 3, type "Also count the characters of each line." and send it. | The final answer includes the character counts, and the steering text appears once in the chat. Zero boundaries. `sent` keeps growing after the steering step. |
| U6 | (a) Start U1's prompt and press Stop once during step 3. (b) Repeat, and press Stop twice. | (a) A final summary arrives, no tool runs after the Stop (no new tool card), and one `replay_boundary cause=graceful_stop` is logged. (b) The turn ends in the stopped state, with no fallback line. |
| U7 | Use an agent with a small context budget fixture (the implementing lead documents the exact setting in the runbook). Start U1's prompt with a pending steering message sent during step 2. | Exactly one `replay_boundary cause=relief`. The steering text is answered once. On the next two steps, `sent` equals the blocks returned since the boundary. Zero undeclared. |
| U8 | Run U1. Restart the gateway. Send U1's prompt again in the same chat. | The new turn completes. Its first `thinking_replay` shows `sent=0`. No refusal. |
| U9 | Run U1 with steps under 5 minutes apart. | `llm_usage cache_read` is above 0 on steps 2 and later. No claim about growth on every step. |
| U10 | Non-Anthropic regression: automated with the scripted provider. A paid live route runs only with the founder's approval receipt for that run; DeepSeek needs explicit consent. | Automated: test 21 green on the candidate. Live (if approved): one tool turn completes, with no reasoning lines for a native route. |
| U11 | OpenRouter acceptance, paid, separately approved (FD-4). (a) Agent on OpenRouter's Claude Sonnet 5.5 model (exact id taken from the OpenRouter model list at run time and recorded), run U1's prompt. (b) Configure native Sonnet 5.5 with the OpenRouter model as fallback, force one fallback, and continue the turn. (c) Outside the product, a scripted probe sends one captured OpenRouter conversation twice: verbatim, then with the system prompt changed. | (a) Each later step's captured request carries the earlier steps' reasoning details, with zero errors. (b) The turn completes with no error and one fallback line. (c) Verbatim succeeds, and the changed one is refused or reports a drop. If (c) shows no check at all, the result is recorded as "OpenRouter: not applicable", not as PASS. The documentation claims OpenRouter coverage only after PASS. |
| U12 | Unpaid. A UAT instance whose provider `anthropic` has `api_base` pointing at the strict stand-in in "refuse main model" mode; the fallback model is a second model served by the stand-in. (a) Send U1's prompt. (b) Reload the page. (c) Remove the fallback model and send it again. | (a) The line "Answered by the Fallback model (X) because Y was unavailable." **[or the OQ-1 A sentence]** appears live, once; the answer appears once; one `replay_boundary cause=binding_rejected`. (b) After the reload, the same line appears once, in the same place. (c) The chat shows "We sent the model provider a request it rejected (HTTP 400: Bad Request; format). Open Verbose chat for technical details."; Verbose chat shows the technical detail; a second message completes once the fallback is restored. |
| U12b | **[only if OQ-1 = A]** As U12 (a) and (b). | The line reads "… because Y rejected the request." live and after reload. |

---

## Documentation TODO (user-facing pages; drafted by the implementing lead, audited by docs-verifier)

| Page | Section | Change |
|---|---|---|
| `docs/operations/observability.md` | "Request layout" | Replace the hotfix text: notes are added once and kept for the turn; instructions are fixed per turn; earlier turns' reasoning is not sent; `"error"` mode replaces `"drop_block"`; boundary causes; the four new lines with levels and fields. |
| `docs/operations/observability.md` | "Model-call cache accounting" | One sentence on the tail cache marker and the cache-hit conditions (no growth promise). |
| `docs/providers-and-models.md` | the fallback rules ("A fallback is not used for every error", as edited by the hotfix) | A reasoning refusal is one of the rejected requests that move to the next Fallback model; afterwards the turn continues without the earlier reasoning. No OpenRouter claim (FR-021). |
| `docs/troubleshooting.md` | "The provider rejects your model requests" and the `HTTP 400 … format` row | What the user sees: the fallback line live and after reload, or the rejected-request message with no fallback; how to find `replay_boundary` and `replay_undeclared_change` in the log; an `undeclared` line is a defect to report. |
| `docs/tools.md` | "Loaded tools stay with the conversation" | One sentence: loading a tool mid-turn costs the reasoning before it in that turn (FD-3). |
| `docs/security.md` | "Entering a secret from a chat" | One sentence: a reply whose tool call carried a secret is not sent back with its reasoning. |
| Internal (not user-facing) | `docs/internal/specs/prompt-caching-spec.md` User Story 3; ADR "Context overflow …" and ADR-071 dated amendments; `docs/internal/architecture/AS-IS-architecture.md` | As listed in the ADR. |

---

## Ambiguity Warnings

| # | What's ambiguous | Likely agent assumption | Question to resolve |
|---|---|---|---|
| 1 | Exact wording of the minute clock and the withdrawal notes | Invent short text | Authored by `prometheus-prompt-engineer`; recorded before GREEN. |
| 2 | The small-budget fixture for U7 | Guess a config value | The implementing lead names the setting in the UAT runbook; team-lead checks it before UAT. |
| 3 | A live UAT row for admission edits (secret in a tool call) | Skip it | Kept automated only (S-20), because forcing a model to write a secret into a tool call is unreliable live. Team-lead may confirm at the founder interview. |
| 4 | Whether the explicit-effort withheld request after a boundary is ever refused by the real API | Assume never | U3 on two real models is the evidence; a refusal there goes to the fallback (FR-017) and fails U3. |
| 5 | The hotfix fix round's final refusal classification and effort-resend changes | Assume they match FR-017 | Record the landed SHA; the test author re-reads that code before RED. |
| 6 | OQ-1 and OQ-2 | Pick defaults | Founder interview after grill round 1. |
| 7 | How U12 runs the strict stand-in as a server (the Go stand-in is a test-support package, not a program) | Reuse the e2e Node mock | The test author provides one runnable stand-in for tests 28 and 29 and U12 (Node mock as in `tests/e2e/provider-retry.spec.ts`, or a test-only Go command), named before RED. |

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
- The e2e stand-in provider follows the precedent of `tests/e2e/provider-retry.spec.ts`.

## Clarifications

### 2026-12-04
- Q: Scope of reasoning retention? → A: within one turn only (FD-1).
- Q: Production refusal behaviour? → A: error mode, then the configured fallback with the visible line (FD-2).
- Q: Tool-set changes? → A: accepted boundary, logged and counted; no beta now (FD-3).
- Q: OpenRouter? → A: real signed-replay and transition test first (FD-4).
- Q: Fallback line wording? → open as OQ-1.
- Q: Editable instruction files in the system prompt? → open as OQ-2.
