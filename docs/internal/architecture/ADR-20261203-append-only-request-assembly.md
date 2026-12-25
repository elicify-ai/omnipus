# ADR-20261203-append-only-request-assembly: Every request of a turn extends the one before it; a declared boundary is the only exception

- **Status:** Proposed, revised after its one grill round. The founder decided all open questions on 2026-12-04 (see "Founder decisions"). No second grill runs on this revision. Nothing here is implemented.
- **Date:** 2026-12-03 (UTC; 2026-12-04 local). Revised 2026-12-04. Amended 2026-12-25 (see "Amendment, 2026-12-25"; the amendment wins over any older statement below it contradicts).
- **Deciders:** Founder (scope, fallback, tool-set boundaries, OpenRouter evidence); architect (the rest).
- **Epic:** elicify-ai/omnipus#2079, "Epic: Anthropic reasoning replay and prompt caching (reliable long agent turns)" (P1). Sub-issues: #750, #654, #943, #815, #1323, #1456.
- **Depends on** (amended 2026-12-25): the provider hotfix, which has landed on `release/v0.1.1` as `8b8a27ce7` (#2107) and `4d0192aa8` (#2122); the Claude 5.6 fix (#2333); and, for the shared loop files and the fallback line, the landed second part of #1604 (amendment A2, A7).
- **Source read:** `release/v0.1.1` at `f5fa94e1d`, plus the hotfix read with `git show` at `b2ce84cfe`; re-read for the amendment at `65a37d790` (2026-12-25). Read only: no build, no test run, no paid model call. GitNexus MCP tools were unavailable in both sessions; Read and grep were used.
- **Name:** minted with `scripts/new-adr-id.sh "append-only request assembly"` (exit 0, UTC date).
- **API facts:** from current Anthropic documentation, never from memory, fetched 2026-12-03 and 2026-12-04:
  - *Prefix checks on thinking blocks* (`https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks`);
  - *Change tools or instructions without failing the prefix check* (`.../preserved-thinking/change-tools-or-instructions`);
  - *Preserved thinking* (`.../preserved-thinking`);
  - the `claude-api` skill references `shared/preserved-thinking-migration.md` and `shared/preserved-thinking-migration/causes.md`.
- **Review:** one grill round on `96abad482` (REVISE: 9 MAJOR, 2 MINOR, 1 OBSERVATION), answered in "Review resolution". Founder decisions of 2026-12-04: see "Founder decisions" and "Founder amendments".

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

> **Founder amendments, 2026-12-04** (founder answers to spec grill round 1). These change the decisions; they are not factual corrections:
> - **FD-6, "Name the rejection."** A fallback caused by a rejected request carries a new `request_rejected` code in all three fallback carriers (live frame, replay frame, REST history message), and the line reads "… because Y rejected the request." live, after reload and in paged history. This supersedes every statement below that assumed no contract, wording or frontend change: the affected-documents row for `docs/providers-and-models.md` and `docs/troubleshooting.md` ("… because Y was unavailable."), the accidental-findings row that offered `request_rejected` as an option, and (list completed 2026-12-25) D13 ("there is no frontend code change"), the hard-constraint row #8 ("No byte crossing the gateway or SPA boundary changes") and Consequences, Neutral ("No UI code change"). D7 otherwise stands. Spec: "Contract and data changes", FR-026.
> - **FD-7, "Separate issue."** Placement and trust of workspace instruction files go to elicify-ai/omnipus#2081; D4 only keeps them fixed for a turn.
> - **FD-8, "Accept the extra loss."** The explicit-effort loss in erratum item 3 is accepted as a counted, logged `reasoning_left_out` boundary; no unredacted arguments are kept, the loss is never hidden, and the configured fallback stays. Spec: FR-031.

## Amendment, 2026-12-25

Why: the hotfix landed, Claude Opus 5.6 and Sonnet 5.6 went on sale, tool lists work differently since #1963, and the architecture review of 2026-12-04 asked for three changes. The review of the shared types on 2026-12-25 added A10; the review of this amendment on the same day corrected A3 and extended A10 (see "Review resolution (amendment, 2026-12-25)"). The core design (D1 to D13) stands. Code facts were read at `65a37d790`; API facts come from Anthropic's documentation fetched on 2026-12-25. Rows below that this amendment changes carry the mark "[A*n*]".

| # | Topic | Changes |
|---|---|---|
| A1 | Which models get the protection, and which may get a temperature | C.1, C.4, D7, D8, D12 |
| A2 | The hotfix has landed | Header, C.4, D7, D12 |
| A3 | Claude 5.6 | Summary, C.1, D8, D9, T4 |
| A4 | Tool lists since #1963 | C.3 row C5, D3 manifest row |
| A5 | New error handling, and one gap that is still open | D7, T4 |
| A6 | Every reader of the old note marker | D3, D10 |
| A7 | Work split: a shared-types commit, then two backend developers and one frontend developer | D13 |
| A8 | The "rejected the request" line after #1604 | D7, hard constraint #8, Consequences |
| A9 | Limits of the caching promise | D10 |
| A10 | Conditions from the architecture review of the shared types | D2, D4, D5, D8, D9 |

### A1. The older models are named; every other Claude model is protected

The release names the models that need the protection (`thinking_binding.go::preservedThinkingModels`). Each new Claude model is therefore unprotected until someone adds it, which is how Claude 5.6 was missed (#2333). The rule is turned around:

> On the native Anthropic endpoint, a model id that starts with `claude-` gets the preserved-thinking rule, **unless** it is on the list of older models that do not run the check.

**Checked against every Claude model on sale:** the rule holds; no model breaks it.

| Model id | Runs the check on replayed reasoning | `thinking: adaptive` | No `thinking` field means | On the list of older models |
|---|---|---|---|---|
| `claude-fable-5-2`, `claude-mythos-5-2`, `claude-mythos-5-1`, `claude-opus-5-6`, `claude-sonnet-5-6` | Yes; a failed check is a 400 | Accepted | Adaptive | No |
| `claude-fable-5-1`, `claude-opus-5-5`, `claude-sonnet-5-5`, `claude-haiku-5-5` | Yes; a failed check is a possible 400 | Accepted | Adaptive | No |
| `claude-fable-5`, `claude-mythos-5`, `claude-mythos-preview`, `claude-opus-5`, `claude-sonnet-5` | No | Accepted | Adaptive | **Yes** |
| `claude-opus-4-8`, `claude-opus-4-7`, `claude-opus-4-6`, `claude-sonnet-4-6` | No | Accepted, but it would switch thinking on | Off | **Yes** |
| `claude-opus-4-5` (`-20251101`), `claude-haiku-4-5` (`-20251001`) | No | **Refused with a 400** | Off | **Yes** |

Sources: [Prefix checks](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks), [Thinking configuration](https://platform.claude.com/docs/en/build-with-claude/thinking/reference/configuration), [Model deprecations](https://platform.claude.com/docs/en/about-claude/model-deprecations). The list also names `claude-sonnet-4-5`, because the shipped catalogue still has it; Anthropic retired it on 2026-11-30.

Rules for the implementation:

| Rule | Reason |
|---|---|
| The older list matches the **exact id**, the id plus a date (`-` and eight digits), or the id plus an `@` suffix. It must not reuse `thinking_binding.go::modelMatches`. | `modelMatches` accepts any `id-` prefix. With it, `claude-opus-5` would also match `claude-opus-5-5` and `claude-opus-5-6`, and those models would silently lose the protection. |
| A listed older model never receives `block_binding`, the beta header, or an adaptive setting added by this rule. Its request stays as today. | Opus 4.5 and Haiku 4.5 refuse adaptive thinking. On 4.6 to 4.8 it would turn on thinking nobody asked for. Whether the older models refuse `block_binding` itself is not documented (❓ Unknown), so it is not sent. |
| An unknown `claude-` id is protected. | A wrong guess is visible: at worst a 400 that goes to the configured fallback. The opposite wrong guess is today's failure. |
| The endpoint test (`::nativeEndpoint`) stays. | Bedrock and OpenRouter requests are not touched. |
| One table test covers every id above, dated forms, and invented future ids (for example `claude-opus-5-7`, `claude-sonnet-6`), which must be protected. | It fails if the prefix match returns or the list grows by mistake. |

Residual risk (🔶 Inferred, low): a future Claude model that refuses adaptive thinking would get a 400 and use the fallback until it is added to the list.

**The sampling settings (`temperature`, `top_p`, `top_k`) follow the same turned-around rule.** The release names the models that refuse them (`::samplingRejectedModels`), so a new family name such as `claude-opus-6` would be missed. New rule: a model id that starts with `claude-` never gets a configured sampling setting, unless it is on the list of older models that accept one. The adapter sends only `temperature` today; the rule covers all three so that a later addition is safe.

**The two sets are not the same, so there are two lists.** Source: [Thinking configuration](https://platform.claude.com/docs/en/build-with-claude/thinking/reference/configuration), "Sampling parameters", fetched 2026-12-25.

| Older models | Do not run the replay check | Accept sampling settings (thinking off) |
|---|---|---|
| `claude-opus-4-6`, `claude-sonnet-4-6`, `claude-opus-4-5`, `claude-haiku-4-5` | Yes | **Yes** |
| `claude-opus-4-7`, `claude-opus-4-8`, `claude-opus-5`, `claude-sonnet-5`, `claude-fable-5`, `claude-mythos-5`, `claude-mythos-preview` | Yes | **No**: a value other than the default is a 400 |
| `claude-sonnet-4-5` (retired, still in the shipped catalogue) | Yes | Kept as today; the current page no longer lists it (❓ Unknown) |

Every model that accepts sampling settings is also on the first list, but not the reverse. With one shared list, either seven models would get a `temperature` they refuse, or those seven would get the replay settings they do not need. So: two plain lists, one shared exact-match function, no further mechanism. `modelMatches` loses its last caller and is deleted.

| Detail | Rule |
|---|---|
| Endpoints | As today, the sampling rule applies on every endpoint this adapter serves, not only the native one. In the shipped catalogue, every Claude id on such an endpoint is named above. |
| With thinking on | Unchanged: `pkg/providers/anthropic/provider.go::applyEffort` already leaves the temperature out. |
| Models that are not Claude | Unchanged: their temperature is sent. |
| A wrong guess | An unlisted older id, for example a retired model on another host, loses its configured temperature. The request still works, and the existing debug line records it. |
| API version | This holds for version `2023-06-01`, which the adapter uses. Version `2026-10-21` accepts sampling settings on no model; moving to it would empty the second list. |

Order: #2333 adds the 5.6 ids to both of today's lists first. The adapter lane of this work then replaces both.

### A2. The hotfix has landed

`8b8a27ce7` (#2107) and `4d0192aa8` (#2122) are on the release branch. Re-read at `65a37d790`:
- C.4 describes the landed code correctly, except that the rule also applies to a named custom provider whose endpoint host is `api.anthropic.com`.
- A rejected request (400) moves to the next candidate, and it does not cool the main model down (`pkg/providers/fallback.go` skips `MarkFailure` for `FailoverFormat`). D7's "next iteration" row holds.
- #750 and #2032 are closed. The accepted answer for #2032 (a refused request property) is the visible fallback.

### A3. Claude Opus 5.6 and Sonnet 5.6

| Fact (documentation, 2026-12-25) | Effect here |
|---|---|
| A failed check is always a 400, not a "possible" one. | D7 is unchanged and matters more: without the protection every tool step after the first is refused. |
| Thinking cannot be switched off (`disabled` and budgets are a 400). | The "thinking off" case of D8 does not occur on 5.6 in normal use: the current model catalogue offers no Off switch for it. Withholding the thinking **field** (D8) stays valid; the model then thinks adaptively. |
| No earlier model reads 5.6 reasoning. Opus 5.6 reads Sonnet 5.6 and most earlier models, but **not** Fable 5.1, Mythos 5.1, Fable 5, Mythos 5 or Mythos Preview. Sonnet 5.6 does not read Opus 5.6. The full table is in the documentation: [Which model switches keep the reasoning](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking#which-model-switches-keep-reasoning). | D9 is unchanged: blocks are sent as they are and the API drops the unreadable ones without an error. A fallback from 5.6 to an earlier model answers without the earlier reasoning; back on 5.6 the blocks are read again. |
| Blocks of 5.6, 5.2, Sonnet 5.5 and Haiku 5.5 are bound to the account. | D9's "different account" row already covers it. |
| New stop reason `schema_enforcement_failed`. | Handled by #2333, not here. |

Which models are proven live is decided together with the paid-test approval and is open. The proposal is both 5.6 models plus one short 5.5 regression run (T4). Automated tests and rows on the local stand-in do not wait for that decision.

### A4. Tool lists since #1963

C.3 row C5 named a default in `pkg/config/defaults.go`. That is no longer how it works. `pkg/agent/tool_surface.go::readTurnToolSurface` reads the stored tool levels at turn start, and `::manifestCompressed` is true whenever a config is loaded, so the "More tools" block is the normal case. Definitions a chat has already received stay in that chat (`::recordAdvertisedToolsLocked`, `::retainedTools`) until a Deny removes them (`::pruneAdvertisedTools`).

Effect: a changed tool **level** no longer changes the list in the middle of a turn. A `ToolSearch` load, a Deny, a disconnect, goal narrowing and the graceful stop still do, and stay `tools` or `graceful_stop` boundaries (D6). In D3, "the compressed manifest is on" means `manifestCompressed` is true.

### A5. Error handling: what exists, and the gap this work must close

| Code at `65a37d790` | Effect here |
|---|---|
| `pkg/agent/effort_request.go::effortResendFailure`: when a resend without effort also fails, a stopping error of the resend wins; otherwise the original error is reported and the chain moves on. | D7 relies on it unchanged. |
| `pkg/agent/fallback_note.go::logRecoveredRejections`: one warning for each rejected attempt a fallback recovered from. | Kept. It is a second operator signal beside `binding_rejected`. |
| `pkg/agent/effort_request.go::isEffortRejection` still answers yes to **every** 400 and 422. | **Correction:** D7 said the hotfix owns the effort-resend part. It does not cover this. The agent-loop lane must exclude the typed binding refusal from `isEffortRejection`; otherwise a refused request with an explicit effort is sent a second time to the same model. |

The typed binding error wraps the original provider error, so status, failover reason (`FailoverFormat`, status 400) and logging stay as they are.

A **non-binding** 400 on a request with an explicit effort is still resent once without effort, on the same model, before the fallback is asked. Tests and live rows that inject a 400 to force a fallback must reject that resend too, or use provider-default effort.

### A6. Every reader of `Message.Volatile`

D3 lists four readers. Three were missing: `pkg/providers/common/cache_messages.go::markCacheMessages` (cache mark on OpenAI-compatible and OpenRouter routes), `pkg/agent/loop_media.go::turnUserMessageIndex` and `pkg/providers/anthropic/thinking_binding.go::currentLoopStart` (the last one is deleted by D12). The first follows D10's rule: a kept note is no longer skipped. The second treats a note as "not the user's message", as today.

### A7. Work split

D13's "one backend owner … no frontend code change" is replaced:

1. **Shared types first, as one small commit** without any behaviour. It is read in an architecture review before anything builds on it. Content:

| Shared type | Where |
|---|---|
| Replay stamp (series, generation, "not replayable" mark), the admitted ordered block list, and the note-kind marker, as private fields (`json:"-"`) on `Message`; the private kind of a system block | `pkg/providers/protocoltypes/types.go` |
| `LLMResponse.ReplyBlocks`: the reply in received order, on its way from the adapter to the agent loop; private (`json:"-"`). Added and approved in the review of the shared types [A10] | `pkg/providers/protocoltypes/types.go` |
| The typed binding refusal, wrapping the original provider error | `pkg/providers/protocoltypes` |
| The count of left-out reasoning blocks on the per-request report | `pkg/providers/effortdialect/encode.go::Sent` |

   `Volatile` stays in this commit so that both sides keep compiling.
2. **Then two backend developers side by side**, never in the same file: the *agent loop* (`pkg/agent`, `pkg/session`, the contract edits, `pkg/agent/fallback_note.go`) and the *adapter* (`pkg/providers/anthropic`, the marker readers in `pkg/providers/common/cache_messages.go` and `pkg/providers/bedrock`, `pkg/providers/effortdialect`). The adapter developer owns the shared types afterwards.
3. **One frontend developer** for the live fallback line (A8).
4. **They land together.** Either side alone does not keep reasoning. `Volatile` is deleted in the combined branch once its last reader has moved; the landed code has no shim.

The adapter and the agent loop's new files need not wait for #1604. The shared loop files (`pkg/agent/loop_run_turn*.go`), `fallback_note.go`, the contracts and the frontend start from the landed #1604.

### A8. The "rejected the request" line after #1604

#1604 makes the server send the finished sentence in the live frame (`text`) and can add the provider's own words. This work therefore:
- adds the code `request_rejected` in all carriers (FD-6);
- lets the **server** write "Answered by the Fallback model (X) because Y rejected the request.";
- adds **no provider quote** when the cause is a reasoning refusal: the text is technical and gives the user nothing to act on. Operators still get the logged warning. Other rejected requests follow #1604's quote rule;
- leaves the frontend only what #1604 leaves: the regenerated types and the code-to-sentence map for a frame without `text`.

### A9. Limits of the caching promise

- Today's changing note sits after the last cache marker, so caching inside a turn already works. The main gain of this ADR is kept reasoning; the extra caching gain is probably smaller (🔶 Inferred; U9 measures it).
- Between turns the conversation is **not** append-only, by founder decision Q1: the earlier turn's reasoning is removed. The cache is probably lost from the first removed block on (🔶 Inferred). The counters of D13 measure it.
- Cache measurement for other providers is not part of this ADR. It has its own lane in epic #2079.

### A10. Conditions from the review of the shared types

The shared types were approved with three conditions. Two more points came up while the types were written, and three more in the review of this amendment (rules 6 to 8). All are requirements with tests in the spec (FR-037 to FR-043).

| # | Rule | Side | Why |
|---|---|---|---|
| 1 | **Complete or nothing.** The adapter returns `ReplyBlocks` only when it can represent every block of the reply. A block kind it does not know, an ordinary text block without any text, or tool arguments that are not a JSON object, means: no `ReplyBlocks`, and one warning. | Adapter | A reply with a silent hole would be sent back as if it were complete, and every later signature check would fail for a reason nobody can see. |
| 2 | **One function stores a reply.** It produces `Content`, `ToolCalls`, `ThinkingBlocks` and the stored `ReplyBlocks` together. Every change to the reply (redacted arguments, shortened arguments, removed tool-call markup) happens there, once, for all four. | Agent loop | With two places, one of the four can keep the original. |
| 3 | **Only replies and turn notes get a stamp.** Never tool results, user messages or recalled messages. | Agent loop | `pkg/agent/window_groups.go::recallBlockPosition` finds the recalled messages by comparing them whole (`reflect.DeepEqual`). A stamp on them would make them impossible to find, and relief would lose track of them. |
| 4 | **The relief notice carries its label.** It is a system message without blocks today, so it gets one block of kind `relief_notice`. | Agent loop | Without the label, the check counts a normal relief as an undeclared change. |
| 5 | **The left-out count survives extra settings.** `effortdialect.ApplyExtraBody` builds a new `Sent` when an operator's extra settings override the effort; it must keep `ReasoningLeftOut`. | Adapter | The loss of reasoning would go unreported. The Anthropic adapter does not call this function today, so this is a safeguard. |
| 6 | **An extension cannot lose or misuse the private data.** (Extensions are the hooks of `docs/hooks/README.md`.) Omnipus keeps the private replay data on its own side and gives an extension a copy without it. What the extension left unchanged gets its private data back. A reply whose text or tool calls it changed is a changed reply (rule 2). | Agent loop | An extension in its own process returns JSON, and the private fields are not in it: a reply that was only looked at would lose its reasoning. A built-in extension can change the text while the ordered list still holds the old one. |
| 7 | **The size limit measures the text that is kept**, in one place: the function of rule 2. | Agent loop | The limit measures a re-encoded copy today. The provider's own text can be much longer, for example through white space or repeated keys, and would pass. |
| 8 | **The loss is counted with its cause:** `redacted`, `shortened`, `markup_removed` or `extension`, in the existing `replay_turn_summary` line. | Agent loop | Once the blocks are gone, no later request can report them as left out. |

Details of rule 1:
- A tool call without arguments (`{}`) is a valid object and changes nothing.
- Arguments that the adapter accepts today although they are not an object (`null`, or an object wrapped in a JSON string) still run the tool as today. Only the ordered list is missing.
- Arguments that already fail the call today (broken JSON, a list, a number) fail it as before: there is no reply at all.
- Without the list, the reply is sent back as text and tool calls without reasoning (D5), and D8 decides about the thinking setting.
- **An ordinary text block without any text** cannot be sent back: the API's request schema asks for at least one character. Sending the reply without that block could fail the signature check, and the documentation does not say whether it would. Without the list there is no signature of this reply to check, so neither problem can stop the person's turn. The cost is this reply's reasoning. ❓ **Open for the live check (#2274):** does the API return such blocks at all, and is leaving one out safe? If it is safe, the reasoning can be kept later.
- A *thinking* block without text is different: with its signature it is complete, and it is sent back unchanged.

Details of rule 2:
- Arguments that need no change keep the provider's own JSON text. When a value is hidden, the other values keep their exact value; a large number is never rounded.
- **Size.** The limit applies to the JSON text that would be stored, after hiding values, counted in characters. At the limit it is kept. One character over, the whole argument text is replaced by today's marker (`arguments_elided_over_bound`), the same marker in `ToolCalls` and in `ReplyBlocks`. Nothing is ever cut in the middle, and a signed block is never shortened: it goes as a whole. The check that decides whether the tool may run stays separate and unchanged. So a call whose text is too long only through white space still runs, and history shows the marker.
- A signed reasoning block cannot be edited, and it can repeat the value that was removed. So a reply that was changed keeps no signed reasoning block, neither in `ThinkingBlocks` nor in `ReplyBlocks`. This means **signed reasoning only**: the thinking text a person can see stays as it is today.
- What the model loses is its own earlier thinking for that step. It may think again, which can cost time and tokens. What the next request may still carry is decided by D8 and founder decision FD-8 (spec FR-031), unchanged: with an explicit effort and an open tool call, the earlier reasoning of the turn is left out once, as one counted `reasoning_left_out` boundary; with the default effort only the changed reply loses its reasoning. Storing a changed reply adds no boundary of its own.
- When the adapter returned no list, none is stored. The function never builds one from the other three fields.

Details of rule 6:
- **After the reply.** The comparison is made once, after the last extension: same text, and the same tool calls in the same order (id, name, argument value). If both are the same, the private data and the provider's argument text are put back, and any other visible change (for example the token usage) is kept. If not, the reply is stored with the extension's change, without signed reasoning and without an ordered list, with the cause `extension`. A completely new reply is the same case. Omnipus cannot know where a new text belongs between the signed blocks, so it does not build a list.
- **The two forms of a tool call.** A tool call has two forms: `Name` with `Arguments`, and `Function` with its JSON text. Both are filled and equal before the first extension. After each extension, for the name and for the arguments, the form that this extension changed counts; if it changed both, `Name` and `Arguments` count; a form missing from what comes back counts as not changed. The other form is then brought in line, before the next extension, before storing and before running.
  - *Why both must be filled:* the Anthropic adapter fills only `Name` and `Arguments`, and a process hook sees only `Function`. `Function` gets the provider's own JSON text, so an unchanged call keeps its text and exact numbers.
  - *Why `Arguments` counts when both were changed:* it is what the tool gets today (`NormalizeToolCall`: a filled map wins). So storing now follows running, and running does not change.
  - *What "changed" is compared with:* the call this extension was given, found by its id, or by its position when the id is new. "Missing" means no map, or no `Function` text; an empty map `{}` is a value. JSON text is compared by value with exact numbers. If the text that counts is not a JSON object, the tool gets no arguments and an error is logged, as today, and `{}` is stored.
  - The one comparison with the received reply stays after the last extension. The same rule holds for tool calls inside the messages of a request.
- **Before the request.** The returned messages are matched with Omnipus's own, in order. A message that is equal in everything the extension can see is Omnipus's own message again, with its stamp, note mark, block labels and ordered list. A message that was changed, added, or moved in front of one already matched has no private data and counts as an ordinary message. The check of D6 then sees the difference like any other undeclared change: the request is sent, the earlier reasoning is left out, and one error line is logged. Its yes/no field `extension_changed` says that an extension changed the request, so nobody looks for the fault in Omnipus.
- An extension that adds the same text at the same position, counted from the start, in every request of the turn changes nothing between two requests, so it costs nothing. One that puts a text at the end of every request costs the earlier reasoning every time, because the text moves. The hook documentation must say so.
- A `before_tool` hook is not part of this: it runs after the reply is stored and changes only what the tool gets, as today.
- No new hook type, setting or public field.

## Summary (plain English)

Newer Claude models (Opus and Sonnet 5.6, Opus, Sonnet and Haiku 5.5, Fable and Mythos 5.1 and 5.2) sign each piece of their reasoning, called a *thinking block*. The signature records everything that came before the block when it was written. When we send the reasoning back, the API checks that nothing before it changed. If something did, the request is refused, or, with a special setting, the reasoning is thrown away.

Omnipus rebuilds parts of every request instead of only adding to the end. So the API refused the second model call of every tool-using turn, and live agents went down. The provider hotfix keeps them running by throwing reasoning away. This ADR fixes the cause, **within one turn** (founder decision):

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
| [A1, A3] Nine models run it: Fable and Mythos 5.1 and 5.2, Opus and Sonnet 5.5 and 5.6, Haiku 5.5. A failed check is a 400 on Fable 5.2, Mythos 5.1 and 5.2, Opus 5.6 and Sonnet 5.6, and a possible 400 on the others. Other models, "such as Claude Opus 5", do not run it on the Claude API. | *Prefix checks*, fetched 2026-12-25 | ✅ Verified |

### C.2 The live failure

The captured log of the live failure holds two failure shapes on `claude-sonnet-5-5`:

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
| C5 | `pkg/agent/loop_run_turn.go::prepareToolSurface`, `pkg/agent/prompt_cache_sessions.go::cacheToolSurface` | The tool list changes: a `ToolSearch` load (the compressed manifest is the normal case, `pkg/agent/tool_surface.go::manifestCompressed` [A4]), a deny or disconnect, goal narrowing on the first request of an ADR-088 forced turn, and `tools = nil` on the graceful stop. | Within a turn | ✅ Verified |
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

### C.4 What the hotfix does now (`b2ce84cfe`; landed as `8b8a27ce7` and `4d0192aa8` [A2])

| Hotfix rule | Symbol | Note |
|---|---|---|
| Applies only to the native endpoint and the listed preserved-thinking models | `thinking_binding.go::preservedThinkingModels`, `::nativeEndpoint`, `::bindsThinking` | The endpoint test stays. The model list is replaced by the list of older models [A1]. |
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
| What gets a stamp [A10] | Assistant replies produced in this series, and turn notes (their series only). Never tool results, user messages or recalled messages: `pkg/agent/window_groups.go::recallBlockPosition` compares recalled messages with `reflect.DeepEqual`. |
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
| Manifest (`injectManifestNote`) | Appended at the **first eligible attempt**: the compressed manifest is on (`tool_surface.go::manifestCompressed` [A4]) and the request is not goal-narrowed. Goal narrowing (ADR-088 layer 1) still suppresses it. | Not re-sent: a mid-turn load is reported by the `ToolSearch` result. | No withdrawal: the only later ineligible request is the graceful stop, which sends no tools at all. |

Further rules:
- The wording of the minute-resolution clock and of the withdrawal notes is product prompt text and is fixed before the failing tests are written.
- If the previous assistant turn holds a server tool call with no result yet, the note goes into the next user message instead (*Change tools or instructions*, "Your user's words … in a tool loop"). Applicability to native web search: 🔶 Inferred.
- **Marker:** `providers.Message.Volatile` and its helpers (`withoutVolatileNotes`, `consolidateVolatileNotes`) are deleted, not shimmed. Every reader moves to the new marker: `pkg/providers/anthropic/cache_marks.go::markCache` (D10), `pkg/providers/anthropic/provider.go::currentLoopLacksThinkingBlocks` (D8), `pkg/providers/bedrock/provider_bedrock.go::currentLoopHasToolCall` and `pkg/agent/window_normalize.go::normalizeWindowMessages`; three more readers are named in A6. A note is never treated as a real user message.
- **Relief (fixes MAJ-005):** turn notes have no archive address, so `mapWindowMessages` gives them `-1` and `slideOldest` refuses to cut across them. At a relief boundary, the turn first removes **only** its turn-note messages, runs relief, then appends one fresh copy of each applicable note at the end. Steering messages and continuation controls are not notes and stay protected (`protectWindowControls`, `protectedWindowMessage`). Relief is already a boundary, so no extra reasoning is lost.
- **Budget:** turn notes count against the mid-turn budget like any message. Growth is bounded: at most one clock copy a minute, plus one copy per scratchpad or goal change. When the budget is exceeded, relief fires and collapses the notes to one copy each.

### D4. Fixed instructions per series (answers A1)

A1 answer: **option A.** The **instruction content** is rendered once at series start and reused byte for byte for every attempt of the series, **including after a boundary**. It consists of:
- the static prompt;
- the dynamic-context lines;
- the active skills;
- the workspace-instructions note;
- the web-rendering note.

The **history projections** (the breadcrumb and the relief notice) change only at a declared relief boundary. Site-2 and Site-3 rebuilds reuse the frozen instruction content and re-render only the projections and the window. The relief notice becomes a system message with one block of kind `relief_notice` [A10]. An `AGENT.md` edit made during a turn takes effect on the next turn.

The tool list is not frozen. A change in tool membership is a boundary (D6). Founder decision Q3: accept it, log it, count it, and do not use the Anthropic beta for now.

Observation for epic #2079, not decided here: the documentation advises sending files other people can edit (`AGENTS.md`, `CLAUDE.md`) only in a `tool_result`, never in `system` (*Change tools or instructions*, "Text that other people can edit"). Omnipus puts them in `system` (C2). That is a prompt-injection design question for a later ADR.

### D5. One authoritative admitted reply (answers A2, fixes MAJ-002, OBS-001)

A2 answer: **option A.**

| Rule | Detail |
|---|---|
| Authority | The Anthropic adapter returns a reply's content as an ordered list of blocks. **Admission** (`recordToolCalls`, the final-answer path in `pkg/agent/loop_run_turn_iterations.go`, and the continuation path) turns it once into the **admitted ordered block list**, which is the single authority for replay. `Content`, `ToolCalls` and `ThinkingBlocks` are views derived at admission. The message is not edited afterwards; any replacement goes through admission again. |
| Complete or nothing [A10] | The adapter returns the ordered list only when it can represent every block. An unknown block kind, an ordinary text block without text, or tool arguments that are not a JSON object, means no list and one warning (model, reason, block kind or tool name; never the arguments). |
| One function [A10] | `Content`, `ToolCalls`, `ThinkingBlocks` and the stored list come from one function when the reply is stored. Redaction, shortening and markup removal happen there, once, for all four. The size limit measures the text that is stored. |
| Extensions [A10] | A reply whose text or tool calls an extension changed is an admission edit with the cause `extension`. A reply it left unchanged keeps its private data. |
| Admission edits | Redaction replaces the replayed tool arguments; over-size elision does too. If **any** block of the reply is changed by admission, **none** of that reply's thinking is replayable. Thinking before the edit cannot be kept either, because the documentation's secret rule says to drop thinking after the first appearance, and a model may have reasoned about the secret before the call. This is the simplest safe rule and it is rare. Redacted or oversized arguments are never kept to save a signature. Removing unparseable tool-call markup from the text (`pkg/agent/loop_truncation.go::stripOrphanToolCallMarkup`) is an edit too [A10]. |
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
| Setting | Native requests to preserved-thinking models (every Claude model that is not on the list of older models [A1]) set `prefix_mismatch_behavior: "error"` explicitly under the beta. |
| Classification | The provider returns a typed binding error for an `invalid_request_error` 400 whose message says the block "is bound to a different conversation". A test built on the captured live bodies pins this discriminator. The error is never an effort rejection: `pkg/agent/effort_request.go::callWithEffort` neither resends it nor caches it. [A5] The landed hotfix does not do this; this work does. |
| Eligibility | In the agent's per-candidate run function, the typed error raises the generation (cause `binding_rejected`) before control returns to the chain. Every later attempt, the next candidate included, sends no earlier reasoning. |
| Fallback | The existing chain moves to the next configured candidate (`26ce72189`: a 400 is retriable, with no cooldown). The line names the rejection, without a provider quote [A8]. The existing fallback success path, `pkg/agent/fallback_note.go::queueProviderFallbackNote`, emits the `provider_fallback` frame and the persisted note line, rendered by `src/components/chat/ProviderFallbackNoteLine.tsx`. It stays visible after a reload. No new recovery path exists. |
| All candidates refuse, or no fallback is configured | The existing visible `provider_request_rejected` outcome. Because the generation was raised, the user's next message starts clean. |
| Cancellation | Unchanged: Stop during the fallback ends the turn as today. |
| No duplicates | A binding 400 rejects the request before any output, so no partial text and no tool call exist to duplicate. 🔶 Inferred (high): an HTTP status error arrives before any stream event. |
| Next iteration | Starts again from the primary (no cooldown on a format rejection), with the raised generation. |

### D8. Continuation guard and provider-side leave-outs (fixes MAJ-004)

| Rule | Detail |
|---|---|
| Guard for preserved-thinking destinations | `currentLoopLacksThinkingBlocks` withholds the thinking setting only when the **latest** assistant tool-call message, the open tool call, carries no replayable thinking. Earlier tool calls left out by a boundary or by admission are a documented front-run omission (C.1) and do not count. The setting is therefore withheld on at most the first request after a boundary or an admission edit. Fresh thinking produced from then on is replayed. |
| Guard for the older Claude models on A1's list | Unchanged (not bound; existing behaviour). |
| Provider leave-outs are reported | When the adapter leaves out replayable reasoning on its own (thinking off, budget or withheld; the hotfix's request-validity rule), it reports a count through the existing per-request report option (`pkg/providers/effortdialect/encode.go::Report`, `::ReportOptionKey`, `Sent`, already filled by the Anthropic adapter). The agent records cause `reasoning_left_out` and raises the generation, so blocks left out once are never sent again ("once out, keep out"). `::ApplyExtraBody` keeps the count when it builds a new `Sent` [A10]. |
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
| Primary → fallback (a different Claude model) | Eligible reasoning is sent unchanged; the API drops blocks the fallback cannot read, with no error (C.1). No earlier model reads 5.6 reasoning [A3]. A model change is **not** a boundary. |
| Fallback → primary (next iteration) | Eligible reasoning of both models is sent unchanged. The primary reads its own blocks and those it can read, and the API drops the rest. |
| Primary → a fallback on another route (OpenRouter, OpenAI-compatible, Bedrock) | Each route serializes only its own carrier; a native signature is never translated to another route, or the reverse. |
| Primary → a non-thinking fallback | Its reply has no reasoning; the primary's reasoning stays eligible. |
| Any → a model reached with thinking off | The provider leave-out rule (D8) applies and is recorded. The adapter sends no thinking budget any more, so a budget is not a case of its own [A10]. |
| Different attachment presentation per candidate | The check sees an `attachments` difference, which is a boundary. This is conservative and rare. |
| Same model with a different account (multi-key) | The API drops blocks from another account with no error (C.1); it is not a boundary. |

### D10. Cache breakpoint (fixes MIN-001)

`markCache` now places the tail breakpoint on the **last block of the request** where no tool call is pending. The old exception that skipped a trailing volatile or clock note is deleted, because notes are now stable and form part of the next request's prefix. The tools and system breakpoints are unchanged (three breakpoints in total). No promise is made that cache reads grow on every call. A cache hit needs:
- a request above the model's minimum cacheable length;
- a cache entry still alive (5 minutes on the tail);
- the same model and route;
- no boundary in between.

The same rule applies to `pkg/providers/common/cache_messages.go::markCacheMessages` [A6]. A unit test proves where the breakpoint goes; live savings are measured only in approved runs (U9).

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
| `nativeEndpoint`, the beta header | **Stay.** |
| `preservedThinkingModels` | **Replaced** by the list of older models that do not run the check [A1]. |
| `samplingRejectedModels`, `modelMatches` | **Replaced** by the list of older models that accept sampling settings, with one exact-match function for both lists [A1]. |
| 400 → configured fallback (`26ce72189`) | **Stays.** D7 builds on it. |
| The leave-out and drop log lines | Stay at `warn` level with the review fixes; after this ADR any API-side drop or refusal is a defect signal. |

### D13. Size, route and measurement

This is a feature-size change (root `CLAUDE.md`, "Change sizes and the review gate"). It runs as spec, RED, GREEN and CHECK, then the 5-reviewer gate, then hands-on UAT on the exact candidate commit (it touches `pkg/agent`). ~~One backend owner holds `pkg/agent` and `pkg/providers`; there is no frontend code change, because the fallback line already exists.~~ Superseded by FD-6 and A7: a shared-types commit, then two backend developers and one frontend developer, landing together.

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

Paid runs need the founder's approval for that run. [A3] Rows U1 to U9 run with the beta header present, on the models named in that approval. The choice is open; proposed are `claude-sonnet-5-6` and `claude-opus-5-6`, plus U1 once on `claude-sonnet-5-5` as a regression check. Automated tests and rows on the local stand-in do not wait for it. Where the spec's rows differ from this table, the spec wins.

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
| U11 | OpenRouter acceptance (founder Q4), paid, approved separately | (a) On an OpenRouter-routed Claude model named in the approval, a 6-step tool turn sends each step's `reasoning_details` back on later steps, with zero errors. (b) Transitions native → OpenRouter → native complete with no error. (c) A separate scripted probe, outside the product, sends one captured conversation twice: verbatim (success), then with `system` changed (a binding 400 or a reported drop). If (c) shows no check, the OpenRouter guarantee is recorded as "not applicable", not as passed. Until U11 passes, no document claims OpenRouter coverage. |
| U12 | Visible fallback: a UAT instance whose provider `anthropic` points at the strict fake in always-refuse mode, with a configured fallback | The live chat shows "Answered by the Fallback model …"; it is still there after a reload; with no fallback, the rejected-request message shows; Stop during the fallback works |

Stable rows become automated end-to-end tests over time (root `CLAUDE.md`, "Hands-on pipeline").

## Hard constraints and affected documents

| Constraint (root `CLAUDE.md`) | How it is met |
|---|---|
| #1 single binary, #2 pure Go | No new dependency; the existing Anthropic SDK carries the beta. |
| #3 footprint | Per turn: one baseline snapshot (references to the request's messages), stamps, counters, and at most a few note copies. |
| #8 contract-first | ~~No byte crossing the gateway or SPA boundary changes.~~ Superseded by FD-6 and A8: one enum value in the fallback carriers, contract first. The fallback frame and note already exist (`contracts/components/schemas/ProviderFallbackFrame.yaml`). New fields are private (`json:"-"`) and stay out of the disk codec. |
| Size budgets | `pkg/agent/context.go` (2,128 lines) and `pkg/agent/loop_run_turn.go` (1,767) receive nothing new; new logic goes in new files. |
| Retired surfaces | None touched; `Volatile` is deleted outright. |

| Document | Change (documentation TODOs) |
|---|---|
| `docs/operations/observability.md`, "Request layout" (user-facing) | Notes are added once and kept for the turn; instructions are fixed per turn; earlier turns' reasoning is not sent; boundary causes and log levels; the `undeclared` error line; the counters. |
| `docs/hooks/README.md`, the LLM hooks (user-facing) [A10] | An extension that only looks costs nothing. One that changes a reply's text or tool calls costs that reply's reasoning. One that adds a new text to every request costs the earlier reasoning each time. Built-in extensions no longer see the signed reasoning blocks. Where the count is. |
| `docs/providers-and-models.md` and `docs/troubleshooting.md` (user-facing; the hotfix already edits them) | Add that a refused reasoning replay follows the same fallback path. The user sees "Answered by the Fallback model (X) because Y rejected the request." (FD-6) live and after a reload, or the rejected-request message when no fallback answers. The turn then continues without the earlier reasoning. |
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
- ~~No UI code change.~~ Superseded by FD-6 and A8: a small frontend change to the live fallback line.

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

## Accidental findings (not fixed here)

| Finding | Evidence | Certainty |
|---|---|---|
| Every 400 or 422 on a request carrying effort is treated as an effort rejection, resent without effort, and possibly cached for the life of the process. The live binding 400s were logged this way. [A5] Still so at `65a37d790`. | `pkg/agent/effort_request.go::isEffortRejection`, `::callWithEffort`; log lines 1174443 and 1174456 | ✅ Verified |
| After `26ce72189`, a fallback caused by a rejected request is labelled `unavailable_code: rate_limited` on the wire, because `fallbackUnavailableCode` maps every other error to that code. The chat sentence says "was unavailable". If the founder wants it named, the contract shape is a new enum value `request_rejected` on `ProviderFallbackFrame.unavailable_code`, with the note text "… because Y rejected the request." Decided since: FD-6 and A8. | `pkg/agent/fallback_note.go::fallbackUnavailableCode` (identical at `b2ce84cfe`), `::fallbackNoteText`; `contracts/components/schemas/ProviderFallbackFrame.yaml` | ✅ Verified |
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

## Review resolution (amendment, 2026-12-25)

Review of the amendment and of the spec update. Every finding was checked against the code and the documentation. All are accepted; two were solved differently from the proposal (F5, F6).

| Finding | Resolution |
|---|---|
| F1 extensions lose or misuse the private data | A10 rules 6 and 8, "Details of rule 6"; D5 row "Extensions"; hook documentation |
| F2 the size limit measured another text than the one kept | A10 rule 7, "Size" under rule 2; D5 row "One function" |
| F3 expected results too general | Spec only (S-50, S-51, test 40) |
| F4 "Opus 5.6 reads every listed model" was wrong | A3 corrected and linked to the documentation. D9 does not depend on it and is unchanged |
| F5 user text after a tool result | No change here: D2 already says it does not end the turn. The adapter's own input has one form for it; both request forms are tested on the strict fake (spec tests 1, 8, 9) |
| F6 empty ordinary text block | A10 rule 1: no ordered list. Open for the live check (#2274) |
| O1 the loss was not counted | A10 rule 8 |
| Budget row in the transition table | D9: the adapter sends no budget |
| Second check, N1: a tool call has two forms, and the rule did not say which counts | A10, "The two forms of a tool call" |
| Second check, N2 and N3: two cases without a test | Spec only (S-56, S-58; tests 46, 23) |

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
| Amendment: which models run the check, and what each accepts | *Prefix checks*, *Thinking configuration*, *Model deprecations*, fetched 2026-12-25 | Verified (documentation; no live call) |
| Amendment: the two sets of older models differ | *Thinking configuration*, "Sampling parameters", fetched 2026-12-25; `thinking_binding.go::samplingRejectedModels` | Verified (documentation; no live call) |
| Amendment A10: the readers and writers named there | `pkg/agent/window_groups.go::recallBlockPosition`, `::mapWindowMessages`; `pkg/agent/context_relief_notice.go::injectContextReliefNotice`; `pkg/providers/effortdialect/encode.go::ApplyExtraBody`; `pkg/agent/loop_truncation.go::stripOrphanToolCallMarkup`; `pkg/providers/common/common.go::DecodeToolCallArguments`; `pkg/providers/anthropic/provider.go::parseResponse`, read at `00cc250dc` | Verified (source) |
| Amendment A10: extensions get and return the reply before it is stored | `pkg/agent/hook_process.go::ProcessHook.BeforeLLM`, `::AfterLLM`; `pkg/agent/hooks.go::cloneLLMResponse`, `::cloneProviderMessages`; `pkg/agent/loop_run_turn.go::prepareLLMRequest`; `pkg/agent/loop_run_turn_response.go::handleProviderResponse`, read at `00cc250dc` | Verified (source) |
| Amendment A10: the two forms of a tool call can differ, a filled map wins when running, and JSON carries only `Function` | `pkg/providers/protocoltypes/types.go::ToolCall`; `pkg/providers/toolcall_utils.go::NormalizeToolCall`; `pkg/providers/anthropic/provider.go::parseResponse`; `pkg/agent/hooks.go::HookManager.AfterLLM`, `::cloneProviderToolCalls` | Verified (source) |
| Amendment A10: the size limit measures a re-encoded copy today | `pkg/agent/loop_run_turn_response.go::recordToolCalls`; `pkg/agent/user_message_bound.go::serialisedToolArgsChars` | Verified (source) |
| Amendment A10: an ordinary text block needs at least one character; a signed thinking block may be empty | *Create a Message*, `TextBlockParam.text`, `minLength: 1`; *Thinking blocks*; both fetched 2026-12-25 | Verified (documentation); what the live API does: Unknown |
| Amendment A3: which model reads which reasoning | *Preserved thinking*, "Which model switches keep the reasoning" and "Earlier models", fetched 2026-12-25 | Verified (documentation; no live call) |
| Amendment: code state at `65a37d790` | `thinking_binding.go::modelMatches`, `effort_request.go::isEffortRejection`, `::effortResendFailure`, `tool_surface.go::manifestCompressed`, `pkg/providers/fallback.go` (`FailoverFormat` skips `MarkFailure`); grep for `.Volatile` in `pkg` | Verified |
| Epic | `gh issue view 2079`: OPEN, "Epic: Anthropic reasoning replay and prompt caching (reliable long agent turns)" | Verified |
| No in-process turn recovery | grep for `func .*recover[A-Za-z]*Turn` and `func .*[Rr]esume[A-Za-z]*Turn` in `pkg`: no match | Verified (by search) |
