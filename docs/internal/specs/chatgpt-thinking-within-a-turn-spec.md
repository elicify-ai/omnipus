# ChatGPT sign-in: thinking kept within one turn, and all system messages kept (#1456)

Status: draft for review. Part of the epic "thinking and caching" (#2079, #2309). Lands together with the append-only work. If the loaded-tools part (`loaded-tools-keep-the-start-spec.md`) is not ready and lands directly after it, the change of the test helper `decodeTurnPrefix` (section 4) moves to that part.

A **turn** is one request of a person, with every model step and tool call until the answer. **Reasoning item** is OpenAI's name for the model's private notes; in encrypted form Omnipus cannot read them.

This spec covers the whole issue: part A is the thinking, part B the system messages: all of them are kept, and on the ChatGPT sign-in they are sent as the first message of the conversation. It adds no setting, no screen, no contract change and no new type.

**Depends on both halves of the append-only work of #2079** (spec `append-only-request-assembly-spec.md`):

- the adapter half with the shared types: the ordered list of a reply's parts (`LLMResponse.ReplyBlocks`, `Message.ReplyBlocks`) and the stamp (`Message.Replay`, with the provider connection in `Provider`);
- the agent-loop half: it stores the ordered list on the reply, stamps it, and decides at every request which replies still carry their list (this turn, this connection, unchanged reply, nothing earlier rewritten). It also stops rewriting the trailing note at every step.

Part A is built after the agent-loop half and tested with a real model only then. Part B has no dependency, except R18, which needs the kinds of system blocks from the adapter half; its rules R14 to R18 land only if the hands-on check accepts them. Both parts are built after the agent-loop half and land with it in one landing; "no dependency" describes the code only.

## 1. What a person notices

Nothing new on the screen. In a request with several tool steps, a model used through the ChatGPT sign-in gets its own earlier notes back at each step instead of starting to think again.

| Claim | How sure |
|---|---|
| OpenAI documents for its public API that returned reasoning items "let the model continue reasoning after a tool call" | Documented (public API only) |
| OpenAI reported about 3 % better results on one coding benchmark in its own test (2025, public API) | Documented, not ours, not repeated |
| The same holds for the ChatGPT sign-in | **Hope.** That route has no public documentation. Its own command-line client asks for the items and sends them back (source read) |
| Answers get better or faster in Omnipus | **Hope.** Not measured. Cheaper or more cached requests are **not** claimed and are not a reason for this change |
| The provider uses what we send | **Unknown.** For GPT-6.2 and later the public API drops returned reasoning when anything before it in the request changed. That is why this part needs the append-only work first |

## 2. Rules

One way for all providers: the ChatGPT adapter fills the same ordered list as the Claude adapter and sends back what the agent loop hands it. Every rule about *which* reply may still carry its reasoning is the #2079 rule and is not repeated in code here.

**Part A: thinking within a turn**

- **R1 Ask.** Every request on the ChatGPT sign-in route carries `include: ["reasoning.encrypted_content"]` and, as today, `store: false`.
- **R2 Keep.** When a reply holds at least one reasoning item with a non-empty `encrypted_content`, the adapter returns the reply's parts in received order in `ReplyBlocks`: each such reasoning item as kind `reasoning` with the item exactly as received, byte for byte, in `Reasoning`; the text as kind `text`; each tool call as kind `tool_call` with its id, name and argument text as received. A reply without such an item returns no list, as today, and is no error. There is no size limit of our own.
- **R3 Where it lives.** In memory only, on the running turn's reply. The list is never written to the archive, a chat view or a log (existing property of the shared type), so nothing survives a restart of Omnipus.
- **R4 Send back.** For a reply that carries its list, the request holds the parts in list order: a `reasoning` part as the stored item, unchanged; a `text` part as the assistant message; a `tool_call` part as `function_call`. The `function_call_output` items follow where they are today. A reply without a list is sent as today.
- **R5 Which replies.** Decided by #2079, unchanged: only replies of this turn; only to the provider connection that produced them (another connection gets the reply as one without reasoning, and its own count again on return); not a reply whose arguments were redacted or shortened; not after earlier content was rewritten. After a model change on the same connection the items are still sent; the provider itself drops what no longer fits (documented for the public API, no error described).
- **R6 Other adapters.** The Claude adapter never receives a ChatGPT item: under R5 the reply reaches it without a list. The Azure adapter never asks (`include` absent), so it gets and sends none.
- **R7 Damaged.** A `reasoning` part that is not a JSON object is left out and counted; the rest of the reply and the request are sent.
- **R8 Refused.** No hidden second try. A request the provider refuses takes today's path: the configured fallback model answers and the chat says so; without a fallback the existing rejected-request message appears. The next message of the person works, because nothing from an earlier turn is sent (R5).
- **R9 Stop, restart, helper agents, shortened history.** No own rule: a stopped turn ends; after a restart the lists are gone (R3); a helper agent's run is its own turn with its own replies; history shortened in the middle of a turn follows #2079's rule for rewritten content.
- **R10 Size.** The measured request (`SerializedRequestBytes`) is built by the same function as the sent one and includes `include` and the items.
- **R11 Log.** One info line per request really sent (not per measurement), component `provider.codex`, message `reasoning items`, fields `model`, `sent` (items in this request), `kept` (items kept from this reply), `left_out` (R7). No line ever holds item content or item ids.

**Part B: system messages**

- **R12** `TranslateMessages` joins the text of all system messages in their order with one blank line between them (`"\n\n"`). Other messages stay in place and in order.
- **R13** A system message with empty text adds nothing and no separator. A single message is passed through byte for byte, without trimming. When all are empty the result is empty: the Azure route omits the field as today; for the ChatGPT route see R14.
- **R14 ChatGPT sign-in: instructions as the first message.** The joined text of R12 is sent exactly once, as the first item of `input`: `{"role":"developer","content":TEXT}`, byte for byte the joined text. It is no longer sent in the field `instructions`. This holds for every model of this sign-in, with no switch by model version. Empty joined text: no such message.
- **R15 The field `instructions`.** One of two forms, chosen once by the hands-on check (section 5) and then the only one in the code: (a) the field is absent; (b) if the sign-in refuses a request without it, the field holds one short neutral line, the same on every request (proposed: "Follow the developer message."; final wording per the product voice guide). The line "You are Codex, a coding assistant." is removed in both cases.
- **R16 Other routes.** The Azure route keeps the field `instructions` with the joined text, as today.
- **R17 If the sign-in refuses the first-message form,** R14 and R15 are dropped and the text stays in `instructions`; R12 and R13 land anyway. The existing one resend without the effort setting after a refused request stays as it is.
- **R18 Summary of a shortened chat.** The summary of removed history and the notice that text was removed (system blocks of kind `breadcrumb` and `relief_notice`) are not part of the first developer message. `buildCodexParams` takes them out of the joined text through one helper in `responses_common.go` and sends each as its own item `{"role":"developer","content":TEXT}` directly after the first developer message, where the removed history stood. So shortening the chat leaves the first message byte-identical. A system message without kinds is instructions as a whole. The Azure route keeps everything in `instructions`.

Why R14: counted on one live instance on ordinary requests since 12 December, the newest model family left a median of 11,568 input tokens per request outside the cache (never fewer than 10,050), the family before it 680. OpenAI documents the cause for its public API: "In the Responses API, models starting with GPT-6.2 append top-level `instructions` after `input` and bill those tokens at the uncached input rate, even on a cache hit. Put reusable instructions in the first `developer` message in `input`." That the sign-in behaves the same is inferred from the count, not documented.

Tool definitions: the same guide names only top-level `instructions` in this billing rule and lists "tool definitions" among what a reusable beginning can include, so they are not affected according to the documentation; for the sign-in this is unknown and the hands-on figure in section 5 shows it. Together with `loaded-tools-keep-the-start-spec.md` the request then reads: the field `tools` (fixed), the developer message as first item of `input` (fixed), the conversation, and an `additional_tools` item directly after the search result that found a tool. Nothing fixed stands behind the conversation any more.

## 3. Where the code changes

| File::function | Change | Lines (about) |
|---|---|---|
| `pkg/providers/openai_responses_common/responses_common.go::TranslateMessages` | R12, R13; R4, R7 (assistant reply with a list) | 45 |
| same file `::parseResponse` | R2 | 25 |
| `pkg/providers/codex_provider.go::buildCodexParams`, `CodexProvider.Chat` | R1, R11; R14, R15, R18 (developer message first; summary and notice as own items; both default-text constants removed) | 50 |
| `pkg/providers/protocoltypes/types.go::ReplyBlock.Reasoning` | Comment only: the payload is the provider's own opaque item, signed (Claude) or encrypted (ChatGPT) | 2 |

About 120 lines. No new kind or field is needed: `ReplyBlock.Reasoning` is an opaque string and carries the item unchanged. Not touched: `contracts/`, generated types, `pkg/agent`, `pkg/session`, `pkg/providers/anthropic`, `pkg/providers/azure/provider.go`, the screens.

## 4. Tests

Expected values come from OpenAI's documentation and this spec, never from the code. Provider tests use a local stand-in that speaks the Responses stream; no paid call.

| Rule | Test | Proves | Planted fault that must turn it red |
|---|---|---|---|
| R1 | `TestCodexRequest_AsksForEncryptedReasoning` | Body has `include` with exactly that one value and `store` false, with and without an effort | Remove `include` |
| R2 | `TestResponsesReply_OrderedList` (table) | Stream with item, text, two calls / item, call, item, call / no item: list in received order, `Reasoning` equal to the sent bytes, argument text as received; no item: no list, no error; a 300,000-byte item is kept | Re-encode the item; sort by kind; cut at a size |
| R3 | `TestReasoning_NotArchived` | After the reply is stored, the item's canary is in no archive file and no chat projection | Copy the list into the stored payload |
| R4 | `TestReasoning_WireOrder` (table) | Exact item sequence in the request for the R2 shapes; items equal the stored bytes; outputs follow; reply without list: body as before this change | All items first; items after their call |
| R5 | `TestAgentLoop_TwoToolSteps_ChatGPT` | Real loop and stand-in, three requests, then a second message: request 2 holds reply 1's items, request 3 those of replies 1 and 2; the second message's request holds none | Drop the list when the loop stores the reply; keep it across turns |
| R5, R6 | `TestReasoning_OtherConnectionGetsNone` | Real loop: ChatGPT → fallback on the Claude adapter → ChatGPT. The Claude request builds without error and holds no trace of the item; step 3 holds the first reply's items again | Pass the list to the other connection (expected failure: "stored reply cannot be sent back") |
| R6 | `TestAzureRequest_NoInclude` | Azure body: no `include`, no reasoning item | Set `include` in the shared code |
| R7 | `TestReasoning_DamagedIsLeftOut` | Part with broken JSON: absent, `left_out` 1, the reply's call and the request still sent | Return an error; send the broken text |
| R8 | `TestCodex_RefusalIsNotRetriedHere` | Stand-in answers 400: the adapter sends exactly one request and returns the error | Send again without items |
| R10 | `TestCodexMeasure_EqualsSentBody` | Measured bytes equal the captured body length with items present | Measure a body built without the list |
| R11 | `TestCodexLog_CountsOnly` | Exactly one info line per send with the three counts right; canaries in item content and item id appear in no log line; no line for a measurement | Log the item id; log on measurement |
| R12 | `TestTranslateMessages_JoinsSystemMessages` | Two and three system messages, a user message between: `first\n\nsecond\n\nthird`; user item in place | Keep only the last |
| R13 | `TestTranslateMessages_SystemEdgeCases` | Empty before, between, after: no extra separator; all empty: empty; one message with spaces and multi-byte text: identical bytes | Trim; add a separator for empty text |
| R12, R14 | `TestCodexRequest_InstructionsOnceAsFirstMessage` | Two requests, same system messages, different user text: the joined text stands exactly once in the body, as `input[0]` with role `developer`, identical in both; `instructions` is absent (form a) or equals the neutral line (form b); no system text: no developer item | Also keep the text in `instructions`; put the message after the first user message; sort or deduplicate the messages |
| R18 | `TestCodexRequest_ShorteningKeepsFirstMessage` | Two requests, the second after a shortening that adds a summary and a notice: `input[0]` identical in both; the summary and the notice are `input[1]` and `input[2]` with role `developer`; their text stands nowhere else | Join every system block into the first message |
| R15 | `TestCodexRequest_NoCodexLine` | The old default line appears in no request, with and without system text | Keep the old constant as fallback |
| R16 | `TestAzureRequest_InstructionsFieldKept` | Azure body: `instructions` equals the joined text, no developer item | Move the shared code path |

Existing tests that expect the text in `instructions` on the ChatGPT route (line numbers of the release this spec was written on; "form" as in R15):

| Test | Line | Expects today | Expects after |
|---|---|---|---|
| `pkg/providers/codex_provider_test.go::TestBuildCodexParams_BasicMessage` | 29 to 33 | `Instructions` set and equal to the old default line | form a: not set; form b: the neutral line |
| same file `::TestBuildCodexParams_SystemAsInstructions` | 46 to 50 | `Instructions` equals "You are helpful" | first input item has role `developer` and that text; `Instructions` per form |
| same file `::TestCodexProvider_ChatRoundTrip_TokenSourceFallbackAccountID` | 474 to 479 | stand-in refuses a body without a non-empty `instructions` | form a: stand-in refuses a body that has the key; form b: unchanged |
| same file `::TestCodexProvider_ChatRoundTrip_ModelFallbackFromUnsupported` | 558 | `instructions` equals the old default line | form a: key absent; form b: the neutral line |
| `pkg/agent/pdf_fix5_codex_request_test.go::TestPDF_CodexFactoryWholeRequestLimit` | 127 | `instructions` contains "whole-body-instruction" | `input[0]` (role `developer`) contains it |
| `pkg/agent/prompt_cache_tool_search_test.go::decodeTurnPrefix` (shared helper of the failing-first tests of `loaded-tools-keep-the-start-spec.md`, ChatGPT rows) | whole helper | `instructions` is present, not empty, and identical before and after | The field `instructions` and the first developer message are compared separately, each identical to the byte before and after (an absent field equals an absent field). One known sentence from the real instructions is found in exactly one of the two places, exactly once. "Not empty" alone is not enough: the neutral line of form b would satisfy it. Planted fault: keep the text in `instructions` as well; send only the neutral line |

Unchanged, because they drive the Azure route: `pkg/agent/cw_slide_r1_adapters_test.go` (family "responses") and `pkg/agent/chat_pdf_1968_fixture_test.go::TestPDF1968ResponsesHarness`. `responses_common_test.go::TestTranslateMessages_SystemExtractedAsInstructions` stays: the shared function still returns the joined text.

If `TestReasoning_OtherConnectionGetsNone` is red on the combined build, the fix belongs where the stamp is applied, not in an adapter.

## 5. Hands-on check with a real model

Required before the landing, on a build that holds both halves of #2079. Needs a test instance signed in under **ChatGPT (subscription)** with a real ChatGPT plan. An API key cannot stand in: the sign-in route is a different service. The check must show that this route accepts the items.

1. Agent on a reasoning model of that provider, effort set (for example medium), a fallback model configured. Log level info.
2. Send one request that needs at least four tool steps (for example: read three named files one after another, then compare them).
3. In the chat: the answer arrives as before, from the main model; no fallback line, no error.
4. In the log: one `reasoning items` line per step; `kept` above 0 on tool steps; `sent` above 0 from the second step and growing; `left_out` 0.
5. Send a second message: its first line shows `sent` 0.

**Part B (R14, R15), checked on the same build as part A and landing with it:** (i) send one ordinary message on the newest model family with the field `instructions` absent. Refused with an error that names the field: build form b and repeat. Refused again, or the agent visibly ignores its instructions (ask it for its name and one rule from its instructions): R17 applies. (ii) Send three ordinary messages; from the second on, the per-call usage line must show input minus cache read well under 2,000 tokens (before: above 10,000). A figure still near the size of the tool list means tool definitions fall under the same billing rule; report it, it is not fixed here. (iii) Repeat (ii) on the family before it: no worse than before.

If step 3 shows the fallback line at the second step, the route refuses the items: this part does not land. What a pass proves: asked, kept, sent back, accepted. It does **not** prove that the provider used the items. Cost: about five model steps on the plan's allowance, no extra bill; the plan reports tokens, not money. All checks on the ChatGPT sign-in for this epic together stay at about 20 messages.

## 6. Not included, and docs

- Thinking from earlier messages of a conversation. Any change to caching, and any cache measurement. A request fingerprint log. A size limit. A retry without the items. The plain OpenAI API-key provider and Azure. Summaries of the thinking on screen (unchanged).
- **User docs:** no user page changes: nothing a person sees or sets changes. `docs/operations/observability.md` gets one paragraph beside the Anthropic one: the log line of R11 and its three counts.

## Sources (read 2026-12-28)

- OpenAI, Prompt caching: <https://developers.openai.com/api/docs/guides/prompt-caching> (the sentence quoted under R17; also "To make reusable instructions eligible for caching, put them in a `developer` message at the beginning of `input`.").

- OpenAI, Reasoning guide: <https://developers.openai.com/api/docs/guides/reasoning>. Stateless mode (`store: false`) returns `encrypted_content`; the `include` value is still accepted; pass reasoning items back with tool outputs "in their original order"; items are removed, with no error described, after a model-family change or a changed earlier history (GPT-6.2 and later).
- OpenAI, Function calling guide: <https://developers.openai.com/api/docs/guides/function-calling>. "any reasoning items returned in model responses with tool calls must also be passed back with tool call outputs."
- OpenAI, Keep the prefix unchanged: <https://developers.openai.com/api/docs/guides/keep-prefix-unchanged.md>.
- OpenAI cookbook, Reasoning items (2025): <https://developers.openai.com/cookbook/examples/responses_api/reasoning_items>.
- OpenAI's command-line client, request builder: <https://github.com/openai/codex/blob/main/codex-rs/core/src/client.rs> (`include` with `reasoning.encrypted_content`, `store: false`).

**Documented only for the public API, unknown for the ChatGPT sign-in:** that `include` is accepted on every model; that items are accepted unchanged with their `id`; that an item which no longer fits is dropped silently instead of refused; whether and when items are used. Section 5 answers the first two before the landing.
