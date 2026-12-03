# ADR-20261203-append-only-request-assembly: Every request of a turn extends the one before it; a declared boundary is the only exception

- **Status:** Proposed. Three founder questions are open (end of this file). Nothing here is implemented.
- **Date:** 2026-12-03 (UTC; 2026-12-04 local)
- **Deciders:** Founder (Q1-Q3); architect (the rest)
- **Commissioned by:** team-lead (Mac squad), founder request of 2026-12-04, in parallel with the provider hotfix on `landing/anthropic-thinking-replay` (head `2470bd9fc`).
- **Source read:** `release/v0.1.1` at `f5fa94e1d` (worktree `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-wt/arch-append-only`), plus the hotfix commit `2470bd9fc` read with `git show`. Read only: no build, no test run, no paid model call.
- **Name:** minted with `scripts/new-adr-id.sh "append-only request assembly"` (exit 0). The script uses the UTC date, which was still 2026-12-03 when this was written; the brief asked for `20261204` (local date) and also for the house convention. The house convention wins here; see the report to team-lead.
- **API facts:** from current Anthropic documentation, never from memory: the live page *Prefix checks on thinking blocks* (`https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks`, fetched 2026-12-03), and the bundled `claude-api` skill references `shared/preserved-thinking-migration.md` and `shared/preserved-thinking-migration/causes.md`.

## Summary (plain English)

Newer Claude models (Opus 5.5, Sonnet 5.5, Haiku 5.5, Fable 5.x) sign each piece of their reasoning (a *thinking block*). The signature records everything that came before the block: the instructions, the tool list and every earlier message. When we send the reasoning back on the next request, the API checks that nothing before it changed. If something did, the API refuses the request or, with a special setting, throws the reasoning away.

Omnipus rebuilds parts of every request instead of only adding to the end. A clock note is added at the end of one request and removed from the next. Some instructions are re-read from disk before every request. Between turns, the instructions change. So the API found changed history and refused the second model call of every tool-using turn. The founder's Korn Ferry agents went down.

The provider hotfix keeps agents running by throwing reasoning away. This ADR fixes the cause instead:

| What changes | Effect |
|---|---|
| Inside one turn, every request is the previous request plus new messages at the end. Notes that used to be rebuilt are added once and then left in place. | The model keeps its reasoning from step to step inside a turn. The prompt cache also hits more often inside a turn. |
| The instructions and workspace instructions are fixed for the whole turn. | No hidden change in the middle of a turn. |
| When Omnipus really must rewrite history (context relief, recall, an image the model refused, a tool loaded mid-turn), that point is a *declared boundary*: the reasoning before it is left out on purpose, the same way on every later request. One check at the single send point finds every such point, so no site can be forgotten. | No refusals and no silent losses. Each deliberate loss is logged. |
| Reasoning from earlier turns is still left out, as the hotfix does today (Q1 asks whether to keep it instead). | Same behaviour across turns as the hotfix. |

## Context

### C.1 What the API checks (documentation, not memory)

| Rule | Source | Certainty |
|---|---|---|
| A thinking block's signature records `system`, `tools` and every earlier message; the API recomputes and compares them when the block is sent back. | *Prefix checks on thinking blocks*, "What must stay the same, and why" | ✅ Verified (fetched 2026-12-03) |
| "Changing, inserting, moving, or deleting an earlier message counts, whatever its role. So does changing text before a thinking block in its own message." | same page, "What counts as a change" | ✅ Verified |
| Thinking blocks must be an unbroken run: each block apart from the first must have the same previous thinking block as when it was produced. Leaving out the oldest, the newest, or all of them is allowed; leaving out one in between is not. | same page, "The thinking you send must be an unbroken run" | ✅ Verified |
| Not a change: `model`, `effort`, `max_tokens`, `tool_choice` and other parameters; JSON formatting or key order; `cache_control` markers; a `defer_loading: true` tool nothing referred to. | same page, "What doesn't count" | ✅ Verified |
| `thinking.block_binding.prefix_mismatch_behavior` takes `"error"` or `"drop_block"` under the beta header `thinking-binding-controls-2026-08-01`; with thinking off it is a 400. The page says "Don't send it on all your conversations to hide errors." | same page, "Set `prefix_mismatch_behavior`" and "Handle both cases" | ✅ Verified |
| Recommended append-only habits: send each assistant turn back exactly as returned; build `system` and `tools` once per conversation; put every update in a new message at the end and leave it there. | same page, three habits | ✅ Verified |
| A deliberate one-time drop, such as at a client-side compaction boundary, costs little; dropping on every turn costs more output tokens and can change quality. | `claude-api` skill `shared/preserved-thinking-migration/causes.md`, "Failure modes to avoid" | ✅ Verified (skill snapshot) |
| A per-turn reminder that is injected and then stripped is cause `reminder_stripped`; the no-beta append-only form is a text block after the `tool_result` blocks, with earlier copies left in place. | `shared/preserved-thinking-migration.md` Step 3 and `causes.md` table | ✅ Verified (skill snapshot) |
| The check runs on the Claude API and on Amazon Bedrock among other platforms. | page front matter `supportedPlatforms` | ✅ Verified |

### C.2 The live failure

`/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-scratch/anthropic-thinking/log-excerpt.txt` holds two failure shapes on `claude-sonnet-5-5` (agent `korn-ferry-training-designer`, 2026-12-03 23:25 to 23:29 local):

| Iteration | API text | Meaning |
|---|---|---|
| 2 (same turn) | "Content that preceded this block when it was created is missing from this request, starting at `messages.29.content.0`." | The clock note sent after the history on request 1 was removed on request 2 (cause C1 below). |
| 1 (new turn) | "The `system` prompt and the earlier `messages` both differ from when this block was created." | A block from an earlier turn was replayed after the system prompt changed between turns (cause C3). |

The same excerpt shows each binding 400 first logged as `effort setting rejected; resending once without effort` (see "Accidental findings").

### C.3 Every place the request prefix changes today

"Within a turn" means between two requests of one tool loop. "Across turns" means between the last request of one turn and the first of the next. The API word is the cause name used in the documentation.

| # | Where (file::symbol) | What changes | When | Scope | API word | Certainty |
|---|---|---|---|---|---|---|
| C1 | `pkg/agent/prompt_cache_tail.go::buildVolatileContext`, `::appendVolatileNote`, `::withoutVolatileNotes`, `::consolidateVolatileNotes`; called from `pkg/agent/loop_run_turn.go::prepareCallMessages` and `pkg/agent/context.go::BuildMessagesForSession` | One request-only user message after the history holding the clock (with seconds, `buildVolatileContext`), the scratchpad (`pkg/agent/loop.go::buildScratchpadNote`), the tool-summary manifest (`pkg/agent/tool_manifest.go::buildToolManifestNote` via `::injectManifestNote`) and the goal checklist (`pkg/agent/goal_compile_llm.go::injectGoalRubricNote`). `prepareCallMessages` first removes the previous copy (`withoutVolatileNotes`), then appends a fresh one. | Every request | Within a turn | `reminder_stripped` | ✅ Verified (code and live error, iteration 2) |
| C2 | `pkg/agent/workspace_instructions.go::buildWorkspaceInstructionsNote`, `::injectWorkspaceInstructions`, called from `prepareCallMessages` | The workspace's `AGENT.md` and every live mount's root `CLAUDE.md`/`AGENTS.md` are re-read from disk before every request and inserted as a `system` message, which `pkg/providers/anthropic/provider.go::buildParams` merges into the top-level `system`. An edit to those files, including one made by the agent itself mid-turn, changes `system` mid-turn. | Every request (changes only when the files change) | Within and across turns | `system_rerendered` | ✅ Verified (code); frequency ❓ Unknown |
| C3 | `pkg/agent/context.go::buildDynamicContextFor` and `::BuildMessagesForSession` | The system message is rebuilt at turn start: runtime line; channel and chat id; the "User watching" line (`userWatchingLine`); current sender; delegation block (`delegationInjector`); working directory (`workingDirInjector`); live channels snapshot (`channelsInjector`); mode note (`modeNoteInjector`, God Mode); active skills (`buildActiveSkillsContext`); breadcrumb and expiry note. The static part (`BuildSystemPromptWithCacheForWorkspace`: identity, bootstrap files, long-term memory) is rebuilt when its source files change. `pkg/agent/prompt_cache_sessions.go::freezeSessionSkillMenu` freezes only the skills menu and says so ("Instructions, memory, permissions, active skills and clock are not frozen"). | Each turn | Across turns | `system_rerendered` | ✅ Verified (code and live error, iteration 1). Which component changed in the live case: ❓ Unknown |
| C4 | `pkg/agent/web_rendering_note.go::buildWebRenderingNote`, `::injectWebRenderingNote` | A fixed web-chat note, present only when the turn comes from web chat. | Only when one conversation alternates between surfaces | Across turns | `system_rerendered` | 🔶 Inferred (low frequency) |
| C5 | `pkg/agent/loop_run_turn.go::prepareToolSurface`, `pkg/agent/prompt_cache_sessions.go::cacheToolSurface` | The tool list grows when `ToolSearch` loads a lazy tool (compressed manifest is on by default: `pkg/config/defaults.go`, `Manifest: ManifestConfig{Compressed: true}`); shrinks on a deny, a removed assignment or a disconnect; is narrowed to the goal tools on the first request of an ADR-088 forced turn (`goalForce.layer1`); and is set to nil for the graceful-interrupt final request (`prepareCallMessages`, `gracefulTerminal`). | When a tool is loaded or withdrawn, on goal narrowing, on a graceful stop | Within a turn | `tool_set_changed` | ✅ Verified (code); per-turn frequency ❓ Unknown |
| C6 | `pkg/agent/midturn_budget.go::midTurnWindowCheck` → `pkg/agent/window_checkpoint.go::checkpointWindow`; `pkg/agent/window_relief.go::slideOldest`, `::shortenNext`, `::shortenResult`, `::rebuildBreadcrumb`; `pkg/agent/context_relief_notice.go::injectContextReliefNotice` / `::stripContextReliefNotice` | Mid-turn context relief (ADR titled "Context overflow — the sliding window extended mid-turn, tool results emptied with a recall mark, and a per-result cap at the door"): evicts the oldest steps, shortens tool results that were already sent, rewrites the breadcrumb inside `system`, and inserts a relief notice as a `system` message at index 1 that is stripped again. | Only when over the context budget | Within a turn | `rolling_truncation`, `tool_results_rewritten`, `system_rerendered` | ✅ Verified (code) |
| C7 | `pkg/agent/window_trim_checked.go::trimWindowChecked`; the "Site-2" proactive rebuild in `pkg/agent/loop_run_turn.go` and the "Site-3" post-timeout rebuild in `pkg/agent/loop_run_turn_response.go`, both through `pkg/agent/loop_window.go::assembleMessages`; switch-time compression `pkg/agent/loop_window.go::handleModelSwitch` | Whole old turns leave the window; Site-3 rebuilds the whole message list, including a fresh system prompt, in the middle of a turn. | Turn start; mid-turn only after a timeout or overflow | Within and across turns | `rolling_truncation`, `system_rerendered` | ✅ Verified (code) |
| C8 | `pkg/agent/recall_injection.go::spliceRecallSpan` (called from `pkg/agent/tool_result_checkpoint.go`); `pkg/agent/loop_window.go::assembleMessages` | A recalled span is inserted after the pinned core and before the live window, in the middle of history. | When `recall_conversation` runs | Within a turn | `block_inserted` | ✅ Verified (code) |
| C9 | `pkg/agent/media_downgrade.go::stripRejectedImageMedia` | Images in earlier messages are removed for a retry after a media rejection. | Rare (once per turn at most) | Within a turn | `media_stripped` | ✅ Verified (code) |
| C10 | `pkg/agent/loop_truncation.go::continuationChainMessages`, `::stripContinuationChain` (called from `pkg/agent/loop_run_turn_iterations.go`) | Truncated replies are appended for a continuation request and stripped when the final answer is synthesized (ADR titled "Truncation is an outcome, not a silence", D6.7). | Only on truncation | Within a turn | `blocks_removed` | ✅ Verified (code) |
| C11 | `pkg/providers/anthropic/provider.go::parseResponse` and `::buildParams` | The assistant reply is stored flattened: all text blocks joined into one string, thinking blocks in their own list, tool calls in their own list. It is replayed as all thinking blocks first, then one text block, then the tool calls. A reply whose blocks were interleaved (for example text, then thinking; or thinking, tool call, thinking, tool call) comes back in a different order, which changes "text before a thinking block in its own message". | Every reply that interleaves | Within a turn | `reserialized` / `predecessor_reordered` | ✅ Verified that the order is lost. 🔶 Inferred (medium) that 5.5 models return interleaved replies in practice: the skill says Opus 5.5 returns text between tool calls as progress-update thinking blocks |
| C12 | `pkg/agent/msg_normalize.go::normalizeMessagesForProvider` (Rule B) and `pkg/agent/window_normalize.go::normalizeWindowMessages` | Consecutive plain same-role messages are merged with `"\n"`; `normalizeWindowMessages` moves every `Volatile` message to the end and merges all `system` messages into one. Stable for a list that only grows at the end, but a message appended directly after a plain message of the same role rewrites that message. | Edge cases | Within a turn | `blocks_modified` | 🔶 Inferred (low) |
| C13 | Hotfix `2470bd9fc`: `pkg/providers/anthropic/thinking_binding.go::currentLoopStart` | The "current loop" starts after the last real user message. A steering message admitted mid-turn (`admitSteeringInput` in `pkg/agent/loop_run_turn.go`) is a real user message, so the hotfix starts a new "loop" there and leaves out the turn's earlier reasoning. Legal, but a needless loss. | Each steering message | Within a turn | (legal front drop) | ✅ Verified (code) |
| C14 | Model switch or fallback (`pkg/agent/loop_window.go::selectCandidates`, provider fallback chain) | A different model reads the history. | Fallback, routing | Within and across turns | `model_binding_mismatch` (a separate check, not a prefix edit) | ✅ Verified (documentation) |

**Other providers.**

| Provider | Replays signed thinking? | Consequence | Certainty |
|---|---|---|---|
| Amazon Bedrock (`pkg/providers/bedrock/provider_bedrock.go`) | **No.** `parseResponse` keeps only text and tool calls; `buildAssistantContent` sends only those; `pkg/providers/effortdialect/encode.go::EncodeBedrock` sends no thinking setting inside a tool loop. | No binding failure is possible today. Reasoning is not carried between steps on Bedrock by construction. Out of scope here. | ✅ Verified (code). This corrects the brief, which said Bedrock replays Claude thinking. |
| OpenRouter (`ReasoningDetails` in `pkg/providers/protocoltypes/types.go`, replayed by the OpenRouter route) | Replays OpenRouter's reasoning items losslessly. | If OpenRouter forwards Anthropic signatures when it routes to a 5.5 model, the same check would apply there. This ADR's fix is in the agent, so it covers that route too. | ❓ Unknown: OpenRouter's forwarding behaviour was not tested. UAT row U11. |
| OpenAI-compatible (`reasoning_content`) | Unsigned text. | No binding check. | ✅ Verified (code: no signature field) |

### C.4 What the hotfix does (`2470bd9fc`, `pkg/providers/anthropic/thinking_binding.go`)

| Hotfix rule | Symbol | Cost |
|---|---|---|
| Leave out earlier turns' thinking on the native API | `withoutEarlierTurnThinking`, `currentLoopStart` | Reasoning from earlier turns is lost. Legal (a front run). |
| Send the current loop's thinking with `block_binding.prefix_mismatch_behavior: "drop_block"` | `bindReplayedThinking` | Because C1 changes every request, the API drops the previous step's reasoning on every step: the model loses its reasoning between steps of one turn, which the documentation calls the costly case. Drops are logged at info only (review report `REPORT-sfh.md` finding 1). |
| With thinking off or withheld, leave out the loop's thinking | `bindReplayedThinking` default branch | A request-validity rule (block_binding is a 400 with thinking off), unrelated to the prefix. |

The five hotfix reviews (`/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-scratch/anthropic-review/REPORT-*.md`) were read. Their findings that bear on this design: the drop log is invisible at the shipped `warn` level (`REPORT-sfh.md` 1); a custom provider id at the native host skips the fix (`REPORT-sfh.md` 2); the fake omits the predecessor rule and same-message prefix rule (`REPORT-pta.md` F2); provider-default adaptive thinking can be sent to a fallback model that rejects it (`REPORT-cr.md` 1). The last is a provider concern and stays with the hotfix.

### C.5 Why now

A preserved-thinking model running a tool loop is exactly what the founder's agents do. The hotfix restores service but loses reasoning on every step and can mask future history edits. The founder's standing rule is "simplest design first"; the decision below is the smallest change that makes the normal path append-only and turns every unavoidable rewrite into one recorded, logged event.

## Decision

### D1. The unit is a request series

A **request series** is the provider requests that one turn makes in one process, from its first request to its last. Inside a series, request *k+1* is request *k* plus messages appended at the end, with the same `system` and the same tool definitions, unless request *k+1* is a declared boundary (D6). A process restart, a recovered turn, or the next turn starts a new series.

This is phase 1: within a turn. Keeping reasoning across turns (phase 2) is founder question Q1.

### D2. The agent owns a replay floor

The **replay floor** is a message index. Thinking blocks on messages before the floor are never sent to any provider; the agent removes them before the request leaves `pkg/agent`, so the rule is the same for every provider route (including the OpenRouter case in C.3).

| Event | Floor |
|---|---|
| Series start | The history length when the first request is built. Everything from earlier turns is below it, as the hotfix's rule 1 does today. |
| Declared boundary (D6) or a binding failure (D7) | Moves to the current end of the history, so every thinking block already in the history is left out from then on. |
| Steering message, new tool result, note | Does not move. This fixes C13. |

The floor only moves forward. It lives in turn state and is never persisted: a restart starts a new series with a new floor, which strips the same blocks deterministically. An assistant message left with no text, no tool call and no thinking is dropped by the same rule on every request, so the result is a pure function of the history and the floor.

Leaving out a front run, or all, of the thinking blocks is allowed by the API (C.1). Every strip is recorded in the turn state and logged (D6), so it is never silent.

### D3. Turn-scoped notes replace the rebuilt tail (fixes C1)

| Rule | Detail |
|---|---|
| Rendered at series start | The clock, scratchpad, manifest and goal-checklist notes are rendered once and appended after the turn's user message, as today's single user-role text message. |
| Re-rendered mid-series, appended only on change | Before each later request, each note kind is rendered again. If its text differs from the last copy of that kind sent in this series, the new copy is appended after the latest tool results. Otherwise nothing is added. |
| Never rewritten, never removed inside the series | Every copy already sent stays where it was, byte for byte, for the rest of the series. This is the documented append-only form of a per-turn reminder (C.1). |
| Not written to the session store | Notes vanish at the end of the series. That is allowed because the next series' floor (D2) is above them: nothing replayed later was minted after them. History does not grow by one note per turn. |
| Clock resolution | The clock is rendered to the minute (today the UTC line carries seconds), so a fast loop adds no clock copies and a long one adds about one small copy per minute. The wording is product prompt text: `prometheus-prompt-engineer` authors the format change. |
| Manifest note | Series start only. Its size grows with the tool catalogue (hundreds of tools with many MCP servers, `pkg/agent/loop_window.go::sentToolSurfaceTokens` comment), and a tool loaded mid-turn is already reported by the `ToolSearch` result. |
| Marker | Notes get their own marker, distinct from `providers.Message.Volatile`. `Volatile` and its helpers (`withoutVolatileNotes`, `consolidateVolatileNotes`) are deleted, not kept as shims. Every reader of `Volatile` is moved to the new marker: `pkg/providers/anthropic/cache_marks.go`, `pkg/providers/anthropic/provider.go::currentLoopLacksThinkingBlocks`, `pkg/providers/bedrock/provider_bedrock.go::currentLoopHasToolCall`, `pkg/agent/window_normalize.go::normalizeWindowMessages`. A note is never mistaken for a real user message. |

### D4. One rendering of `system` per series (fixes C2 within a turn)

The workspace-instructions note (`buildWorkspaceInstructionsNote`) and the web-rendering note are rendered once at series start and reused byte for byte for every request of the series. An edit to `AGENT.md` or a mount's instruction file during a turn takes effect on the next turn. The system message built by `assembleMessages` at series start is already reused today; the only per-request re-render was C2.

The tool list is not frozen: the agent keeps computing it as today. A change in it is detected by D6 and becomes a boundary (Q3 asks whether to add an Anthropic-only append-only form).

### D5. Assistant replies are replayed exactly as received (fixes C11)

The Anthropic adapter keeps the full ordered content of each assistant reply (every block, in order; text blocks kept separate) in private model history, next to today's `ThinkingBlocks`, and replays that order. The text and tool calls the rest of Omnipus reads keep their current fields. The new field is private: `json:"-"` on `providers.Message` and an explicit member of the private disk codec `pkg/session/model_payload.go`, which "MUST NEVER cross the gateway/SPA boundary" (its own header). If an agent-side rewrite of the reply (for example `arguments_elided_over_bound` in `pkg/agent/loop_run_turn_response.go`) happens before the reply is first sent back, the stored order carries the rewritten value; it is sent that way from the first replay on, so it is not an edit.

Messages stored before this change have no ordered content and are replayed as today; they sit below the floor of any new series anyway (greenfield ruling: no migration).

### D6. One append-only guard at the single send point

Before every provider request (the choke point is `pkg/agent/loop_run_turn.go::callProviderOnce`, which every fallback and retry path reaches), the agent compares the request with the previous request of the series:

| Compared | Equal means |
|---|---|
| The rendered `system` (content and parts) | Byte-identical |
| The tool definitions, as a name-keyed set (name, description, schema) | Identical set; order ignored, as the API does |
| The previous request's message list | An exact prefix of this request's message list, compared after the floor strip |

If all three hold, the request is append-only. If not, the request is a **declared boundary**: the floor moves to the end of the current history (D2), the thinking blocks are stripped, and one `warn` line records the series, the iteration and the first difference (`system`, `tools`, or the first changed message index and its role). No text, schema or message content is logged.

The guard is stricter than the API (it compares the previous request, not each block's own record): a false positive costs reasoning, never a failed request. It replaces enumerating sites: C5 to C10 and C12 need no per-site wiring, and a future rewrite cannot slip through unseen. This follows the documentation's advice to keep a client-side digest of the bound parts so the request where it changed can be found (`shared/preserved-thinking-migration.md` Step 2.3).

### D7. A binding refusal that still happens is retried once, never hidden

Production choice is founder question Q2. The recommended option:

- The native Anthropic request sets `prefix_mismatch_behavior: "error"` explicitly under the beta header (an unset value means different things per model and account, C.1).
- The provider classifies the refusal as its own typed error, distinct from an effort rejection, so `pkg/agent/effort_request.go::callWithEffort` does not treat it as one (see "Accidental findings").
- The agent moves the floor to the end of the history (D2) and retries once. This is the documented strip-and-retry, recorded so later requests send the same stripped history. It is logged at `warn` with the API's diagnosis path, as a defect: after D3 to D6 it should never fire.

### D8. Compaction and other history rewriting

Omnipus has no summarizing compaction; its history rewriting is the sliding window and context relief (C6, C7), recall (C8), media downgrade (C9) and continuation chains (C10).

| Rewrite | Rule after this ADR | Reasoning kept |
|---|---|---|
| Whole-turn eviction before a turn (`trimWindowChecked`) | Happens before the series' first request, below the floor. Nothing to strip. | Unchanged from today |
| Mid-turn relief, recall splice, Site-2/Site-3 rebuild, media strip, continuation strip, graceful stop with tools removed | Declared boundary by D6: the floor moves to the end of history; reasoning minted before it is left out from then on, deterministically. Reasoning minted after it verifies. | Lost once at that point (the documented "one-time drop made on purpose") |
| A future summarizing compaction | Must be a declared boundary in the shape the documentation calls simple compaction: the summary plus the new turn, nothing older replayed. Keep-tail compaction is allowed only with the thinking of the kept turns below the floor. | Lost at the boundary |

The ADR on context overflow named above, the ADR titled "Truncation is an outcome, not a silence" and the ADR titled "Work-first goal flow: instant activation, agent-authored goal record, forced two-door first move, steering instead of confirmation, keeper repairs" keep their product behaviour: their rewrites stay, and each becomes a boundary. Only where reasoning survives changes.

### D9. Across turns: unchanged for now (Q1)

Earlier turns' thinking stays left out (D2 series-start floor). The system prompt may keep changing between turns. Preserving earlier-turn reasoning needs the system prompt and tool definitions fixed per conversation with every change of C3 delivered as an appended message, a persisted floor, and a recorded strip at every eviction. That is a much larger change; Q1 asks whether to do it now.

### D10. What happens to the hotfix

| Hotfix rule | After this ADR lands |
|---|---|
| Leave out earlier turns' thinking (`withoutEarlierTurnThinking`, `currentLoopStart`) | **Retired.** Replaced by the agent's floor (D2), which has the same effect at a turn boundary, is correct across steering (C13) and covers mid-turn boundaries the provider cannot see. Deleted outright, no shim. |
| `drop_block` on every replaying request (`bindReplayedThinking`) | **Q2.** Recommended: replaced by `"error"` plus the one retry of D7. Option B keeps `drop_block` with the drop line raised to `warn`. |
| Thinking off or withheld: leave out the loop's thinking | **Stays.** It keeps the request valid (block_binding is a 400 with thinking off, C.1). |
| Native-endpoint detection (`nativeThinkingBinding`) and the drop log (`logDroppedThinking`) | **Stay**, with the review fixes (`REPORT-sfh.md` 1 to 3) applied in the hotfix's own round. Any drop or refusal after this ADR is a defect signal. |

Sequencing: the hotfix lands first, because agents are down. This ADR is a follow-up feature on its own branch.

### D11. Size and route

Feature size (root `CLAUDE.md`, "Change sizes and the review gate"): it is structural and crosses `pkg/agent` and `pkg/providers`. It runs spec, RED, GREEN and CHECK, the 5-reviewer gate, and hands-on UAT on the exact candidate commit (it touches `pkg/agent`). One backend owner holds both areas (root `CLAUDE.md`, "Feature ownership"); there is no frontend work.

## Test strategy

### T1. A strict fake of the binding check

One reusable test helper, an HTTP fake of the Messages API in `pkg/providers/anthropic` (test files only), shared by provider tests and agent-loop integration tests (agent → Claude provider → fake). It implements the documented rules, not the implementation's:

| Rule the fake enforces | Source |
|---|---|
| At mint time, record for each returned thinking block a digest of: canonical `system`; tools as a name-keyed set of full definitions, skipping `defer_loading` tools nothing referenced; every earlier message; the content before the block in its own message; the identity of the previous thinking block; the model. | C.1 |
| On replay, recompute; a mismatch is the documented 400 in `"error"` mode and a drop with an `input_transformations` entry (`type`, `path`, `reason`) in `"drop_block"` mode. | C.1 |
| Ignore what the API ignores: parameters outside `system`/`tools`/`messages`, JSON key order, `cache_control`, a string versus a single text block. | C.1 |
| Kept blocks must be an unbroken run of the minted sequence: a front or back drop is fine; a gap or a reorder fails the block after it. | C.1 |
| Changed thinking text is its own 400. | `causes.md`, `thinking_modified` |
| `block_binding` without the beta header, or with thinking off, is a 400. | C.1 |

**Instrument checks (the fake must be shown able to fail):** an honest append-only replay gives `[]`; each of these known edits is caught: first user message edited, a block removed from the middle, a block reordered, text before a block in its own message changed, a tool description changed, a tool added, a note removed. Each rule gets a mutation probe: disable the rule in the fake and show that the named test fails. This closes `REPORT-pta.md` F2 for the new fake.

CI runs the fake in `"error"` mode, so any new prefix edit fails the build (the documentation's "error belongs in CI").

### T2. Red before green

On the pre-change code, the fake in `"error"` mode reproduces both live failures of C.2 (the iteration-2 note removal and the iteration-1 system change), shown red on a tests-only commit before any production change.

### T3. Agent-level scenarios (each: zero `prefix_binding_mismatch` in `"error"` mode; every strip is a logged boundary; the floor never moves back)

| Scenario | Expected |
|---|---|
| 6-step tool loop, clock crosses a minute, scratchpad changes twice | Append-only throughout; two scratchpad copies and one extra clock copy appended; every step's thinking replayed |
| Interleaved reply (text, thinking, tool call, thinking, tool call) and parallel tool calls | Replayed in the received order (D5) |
| `ToolSearch` loads a tool on step 2 | One boundary, cause `tools`; later steps append-only |
| Mid-turn relief, recall splice, media downgrade, continuation chain, Site-3 rebuild, graceful stop | One boundary each, cause named |
| `AGENT.md` edited by a tool mid-turn | No change inside the series; the new text appears on the next turn |
| Steering message mid-turn | No boundary; earlier steps' thinking still replayed |
| Next turn after a turn with thinking | Earlier-turn thinking left out; no refusal |
| Fake returns a binding 400 once | One floor move, one retry, one `warn` line; `callWithEffort` does not resend without effort |
| Non-Anthropic route (OpenAI-compatible fake) | Same note placement; no thinking field sent; behaviour otherwise unchanged |
| Property test over recorded series | For every pair of consecutive requests, the earlier is a prefix of the later, except where a boundary is logged |

### T4. Hands-on UAT rows (real Anthropic, exact candidate commit)

Spend on the founder's Anthropic account needs the founder's OK. The beta header is sent and `input_transformations` is logged at `warn` for the run. Rows U1 to U9 run on `claude-sonnet-5-5` and `claude-opus-5-5`.

| Row | Steps | Pass when |
|---|---|---|
| U1 | One turn of 6+ tool steps (read files, summarize) | The turn completes; no 400; no `prefix_binding_mismatch` entry |
| U2 | Three turns with tools in one conversation | Each turn completes; no refusal; no unexpected drop |
| U3 | A turn that loads a tool with `ToolSearch` and calls it | One boundary log line naming `tools`; no API drop |
| U4 | A tool loop that runs past a minute | One appended clock copy; no API drop |
| U5 | Send a steering message during a tool loop | The loop continues; no boundary; no API drop |
| U6 | Stop (graceful) during a tool loop | The final summary arrives; one boundary line; no 400 |
| U7 | A small context budget configured so mid-turn relief fires | One boundary line naming the relief; the turn completes |
| U8 | Restart the gateway between two turns | The next turn completes; no refusal |
| U9 | Read the per-call accounting line on steps 2 and later of one turn | `cache_read` covers the previous request's prefix and grows step by step |
| U10 | The UAT default route (`openrouter` + `deepseek/deepseek-v4.1-flash`): one tool turn | Unchanged behaviour |
| U11 | Claude Sonnet 5.5 through OpenRouter (if an account exists) | Records whether OpenRouter forwards signatures; any refusal is filed |

Stable rows become automated end-to-end tests over time (root `CLAUDE.md`, "Hands-on pipeline").

## Hard constraints and affected documents

| Constraint (root `CLAUDE.md`) | How this design meets it |
|---|---|
| #1 single binary, #2 pure Go | No new dependency; the Anthropic SDK already in `go.mod` carries the beta header and extra fields (as the hotfix does). |
| #3 footprint | Notes and the floor live in turn state for one series; bounded by note changes per turn. |
| #4 graceful degradation | Not affected (no kernel feature). |
| #8 contract-first | No byte crossing the gateway/SPA boundary changes. Provider request bodies are not that boundary. The new ordered-content member is private (`json:"-"`) and stored only in the private codec `pkg/session/model_payload.go`. No UI change, so no contract change. If a later change shows boundary counts in the UI, it needs a contract first. |
| Size budgets | `pkg/agent/context.go` is 2,128 lines (over the 2,000 warning) and `pkg/agent/loop_run_turn.go` is 1,767: new logic goes in new files (for example a request-series file for D2/D3/D6), not into either. |
| Retired surfaces | None touched. `Volatile` is deleted outright, not deprecated. |

| Document | Change |
|---|---|
| `docs/operations/observability.md`, "Request layout" (user-facing) | Rewrite: notes are added once per turn and left in place; instructions are fixed for a turn; earlier turns' reasoning is not sent again; the boundary and retry log lines and their level. The implementing lead drafts it; `docs-verifier` audits it. |
| `docs/internal/specs/prompt-caching-spec.md`, User Story 3 and the scenario "Volatile notes sit behind the conversation" | Amendment: the notes are turn-scoped appended messages, not one request-only block. |
| The ADR titled "Context overflow — the sliding window extended mid-turn, tool results emptied with a recall mark, and a per-result cap at the door" | Dated amendment: mid-turn relief and the recall splice are declared boundaries. |
| ADR-071, "Tool manifest tier redesign" | Dated amendment: the manifest note is rendered at series start only. |
| `pkg/agent/workspace_instructions.go::injectWorkspaceInstructions` comment, "Call-order contract" | Stale today (the manifest note no longer goes to index 1); corrected with D4. |
| `docs/internal/architecture/AS-IS-architecture.md` | Request-assembly description updated after landing. |

## Consequences

**Positive**

- Inside a turn, the model keeps its reasoning from step to step, except at a logged boundary. The hotfix's per-step loss (C.4) ends.
- The prompt cache prefix inside a turn covers the previous request, notes included; today the rebuilt tail cuts it at the user message.
- One guard catches every rewrite, current and future; deliberate losses are recorded, not inferred from API drops.
- The fix lives in the agent, so it holds for any route that replays signed thinking.
- `"error"` in CI turns any regression into a red build.

**Negative**

- Inside a long turn, a few extra note copies are sent (one per scratchpad change, about one clock line per minute).
- Each declared boundary still costs the reasoning before it; in compressed-manifest mode a `ToolSearch` load early in a turn is a boundary (Q3).
- An `AGENT.md` edit made during a turn is seen only on the next turn.
- Earlier-turn reasoning remains lost (Q1).
- Medium change across two areas: estimated 600 to 900 production lines plus tests. 🔶 Inferred (estimate from the symbols listed in C.3).

**Neutral**

- Bedrock is unaffected (no thinking replay).
- Product behaviour of relief, recall, truncation and goal narrowing is unchanged.

## Alternatives considered

| Option | Why rejected |
|---|---|
| Leave the provider workaround alone | Loses reasoning on every tool step (C.4); the documentation calls `drop_block` on every turn a stopgap and says not to send it on every conversation to hide errors; future edits stay invisible. |
| Persist every note to the session store | Turns a request-only note into permanent history: one copy per turn for the life of the conversation, including a manifest whose size grows with the tool catalogue. Not needed because the floor is at the series start. |
| Deliver notes as mid-conversation `role: "system"` messages with `clear_at` (Anthropic beta `mid-conversation-system-clear-at-2026-08-21`) | Anthropic-only and beta; the user-role text form is equally append-only on every provider (C.1). Can be added later inside the Anthropic adapter. |
| Freeze the system prompt and tools per conversation now (phase 2) | Correct but much larger (every C3 component becomes an appended delta, a persisted floor, a recorded strip at each eviction). Offered as Q1, not chosen by default under "simplest design first". |
| Enumerate every rewrite site and strip there | Fragile: the repo has a record of documented but unwired signals; one missed site is a refusal. The single guard (D6) costs about the same code and cannot miss a site. |
| Freeze the tool list for the turn; loaded tools usable next turn | Breaks the compressed manifest's point (load, then call in the next step). |
| `drop_block` as the permanent production setting | Q2 option B; hides defects the documentation asks us to see. |

## Accidental findings (for team-lead; not fixed here)

| Finding | Evidence | Certainty |
|---|---|---|
| Every HTTP 400 or 422 on a request that carried effort is treated as an effort rejection and resent once without effort; if the resend succeeds, the pair is remembered as rejecting effort for the process lifetime. The live binding 400s were first logged as `effort setting rejected; resending once without effort`. | `pkg/agent/effort_request.go::isEffortRejection` (`case 400, 422: return true`), `::callWithEffort` (`rt.al.effortRejected.remember`); `log-excerpt.txt` lines 1174443, 1174456 | ✅ Verified (code and log) |
| The "Call-order contract" comment on `injectWorkspaceInstructions` still says the manifest note is inserted at index 1; `injectManifestNote` now appends to the tail. | `pkg/agent/workspace_instructions.go` header comment vs `pkg/agent/tool_manifest.go::injectManifestNote` | ✅ Verified |

## Questions for the founder

**Q1 — Should Omnipus keep the model's reasoning across turns too?**
Context: after this ADR, the model keeps its reasoning within a turn. Between turns it is still left out, as with the hotfix. Keeping it means fixing the instructions for the whole conversation and sending every change (who is watching, channel status, God Mode, memory, skills) as a new message. It is a much bigger change, and its benefit is not measured yet.
- **A (recommended):** not now. Land this ADR, record for a week how often the instructions change between turns, then decide.
- **B:** do it now as part of this feature.
Answer: "Q1 A" or "Q1 B".

**Q2 — When the API still refuses changed history, what should production do?**
Context: after this ADR the refusal should not happen. If a bug brings it back, we can either fail the request and retry it once without the old reasoning (loud, logged), or always tell the API to drop what it cannot verify (quiet; the hotfix's current choice). Anthropic's documentation says not to use the quiet setting everywhere to hide errors.
- **A (recommended):** "error", with one automatic retry without the old reasoning, logged as a warning.
- **B:** keep "drop_block" on every request, with the drop line raised to a warning.
Answer: "Q2 A" or "Q2 B".

**Q3 — When an agent loads a new tool in the middle of a turn, is losing the earlier steps' reasoning acceptable?**
Context: with the compressed tool list (on by default), an agent often loads a tool in its first step. Adding a tool changes what the reasoning was based on, so the reasoning from before the load is left out once. Anthropic has a newer, beta-only way to add a tool without that loss, which would work only on the direct Anthropic connection.
- **A (recommended):** accept it now, count how often it happens in UAT and in the logs, decide later.
- **B:** build the beta-only form now for the direct Anthropic connection.
Answer: "Q3 A" or "Q3 B".

## Evidence

| Claim | Evidence | Certainty |
|---|---|---|
| Live failure shapes | `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-scratch/anthropic-thinking/log-excerpt.txt`, read in full | Verified |
| API binding rules | WebFetch of the *Prefix checks on thinking blocks* page, 2026-12-03; skill `shared/preserved-thinking-migration.md` and `causes.md` read in full | Verified |
| C1 to C14 sites | Each `file::symbol` in C.3 read at `f5fa94e1d` in this task (Read/grep; GitNexus MCP tools were not available in this session) | Verified as cited; frequencies Unknown where marked |
| Bedrock does not replay thinking | `pkg/providers/bedrock/provider_bedrock.go::parseResponse`, `::buildAssistantContent`; `pkg/providers/effortdialect/encode.go::EncodeBedrock`; grep for `thinking`/`reasoning` in the bedrock package returned no match | Verified |
| Hotfix rules | `git show origin/landing/anthropic-thinking-replay:pkg/providers/anthropic/thinking_binding.go` at `2470bd9fc` | Verified |
| Review findings referenced | `/Users/danielpiatkowski/AI-Agent-Workspace/omnipus-scratch/anthropic-review/REPORT-{cr,sfh,pta,chk,dv}.md`, read in full | Verified |
