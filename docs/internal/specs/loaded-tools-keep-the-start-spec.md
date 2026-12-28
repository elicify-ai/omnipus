# Loaded tools and skills keep the start of the request (#654)

Status: draft for review. Part of the epic "thinking and caching" (#2079, #2309). Built after the agent-loop half of the append-only work (`append-only-request-assembly-spec.md`), which it needs for notes that stay in place. Changes `prompt-caching-spec.md` (dated change of 2026-12-28 there). Lands together with the append-only work. If this part is not ready, it lands directly after it; until then R21 and the exception in FR-017 are not in the code, the dated change in `prompt-caching-spec.md` does not yet apply, and the change of the test helper `decodeTurnPrefix` moves to this part.

**Why.** A provider reuses a request only while its beginning is identical. Counted on one live instance over 16 days: right after a tool search, 76 % of the ChatGPT requests and 19 of 19 Claude requests reused nothing (normal: about 5 %); together about 55 million tokens not reused (all three routes together: ChatGPT, Claude and OpenRouter). Cause read in the code: a loaded tool is sorted into the tool list, which stands before everything else. The count shows the link, not a recorded request.

**The rule.** What stands before the conversation is fixed when the conversation starts. Everything loaded later is added at its place in the conversation.

A **model-only entry** is an entry of the conversation archive with view membership `model` (`session.ViewMembershipModel`, written through `session.ModelAppend` with its model payload, `pkg/session/model_payload.go`). It is sent to the model at its stored place on every later request and is not part of the chat, the history pages, search or a text export. The notes of `append-only-request-assembly-spec.md` (change of 2026-12-28) use the same kind of entry.

**One mechanism for tools, skills and tools of connected servers:** each is stored in the conversation archive at the place where it was loaded and sent again at that place on every later request. They differ only in what the entry holds: for a tool the name (its definition is taken from the tool registry at send time and each adapter writes it in its provider's form), for a skill the text itself as it was when loaded.

## 1. What a person notices

Nothing new on the screen; no setting. After the agent finds a tool or a skill is started, the next step should start faster and cost less on Claude and on the ChatGPT sign-in, because the provider can reuse the conversation so far.

| Claim | How sure |
|---|---|
| A load changes the start of the request today | Verified in the code |
| The missed requests come from that | Counted link, cause inferred |
| Claude keeps its thinking after a load in the new form | Documented (section 3) |
| Claude reuses the start after a load in the new form | Inferred from the documentation (section 3), not measured before the landing: documented for a deferred tool that was in the list from the start, not for one appended later. It shows in the token counts of a live instance afterwards |
| ChatGPT does the same | Documented for the public API only; unknown for the ChatGPT sign-in. The hands-on test decides (section 6) |
| How many of the 55 million tokens (all three routes together) come back | Unknown until measured after the landing |

## 2. Rules

**The start**

- **R1 Fixed start.** For one conversation the instructions, the skill menu, the list of tools sent as callable from the first request (levels "full" and the search tools), and the "More tools" text are fixed at its first request. Loading a tool, a skill or a server's tool changes none of them.
- **R2 "More tools" text.** It lists every tool the agent may find, loaded or not, and its text does not change on a load. It is kept for the conversation like the skill menu.
- **R3 A server that connects later.** Its tool names come once as a short note at the end of the conversation ("New tools can be found: …", wording per the product voice guide), not into the "More tools" text. The note is a turn note of kind `manifest` under `append-only-request-assembly-spec.md`, saved as a model-only entry like every note, so the model reads one list, not two.

**Tools (also tools of connected servers)**

- **R4 The entry.** When our tool search loads tools, the stored result message of that search carries their names in its model payload (`Message.LoadedTools`, field `loaded_tools`), which only the model view reads. A tool is loaded exactly while such an entry is part of the conversation as sent and the agent is still allowed the tool. There is no second list in memory.
- **R5 Claude (native Anthropic address, models the provider lists for tool search).** `tools` holds the fixed callable tools, unchanged, then only the loaded tools, each with `"defer_loading": true`, in the order they were loaded (order of the entries in the conversation, then order inside an entry; a tool loaded twice stands at its first place). A tool that is not loaded is not sent. The cache mark sits on the last tool that is not deferred. In the request that first carries a loaded tool, the tool is both appended and referred to. The search result with an entry is sent as
  `{"type":"tool_result","tool_use_id":ID,"content":[{"type":"tool_reference","tool_name":NAME},…]}`, one reference per loaded name, in stored order. Tools of a server that connects later are handled the same way, with nothing special.
- **R6 ChatGPT sign-in.** `tools` holds only the fixed callable tools and never grows. Directly after the `function_call_output` of the search with an entry comes
  `{"type":"additional_tools","role":"developer","tools":[{"type":"function","name":…,"description":…,"parameters":…},…]}` with the loaded tools in stored order.
- **R7 Every other provider and model.** As today: loaded tools are sorted into `tools`; the one miss at load time stays.
- **R8 Calling.** Unchanged: only a loaded tool can be run; permission and approval are checked at every call.
- **R9** (not used).

**Skills**

- **R10 Loaded by the agent.** Unchanged: the text is the result of the Skill tool call and stays there.
- **R11 Started by a person with `/name`.** After the existing permission check, the skill text is stored as a model-only entry directly after the person's message, and stays for the rest of the conversation. Its heading keeps the words "active for this request". The chat shows what it shows today. The text is no longer written into the instructions; that code path is deleted, with no second way.
- **R12 Later changes to a skill.** A stored entry keeps the text as it was. Editing or removing the skill changes nothing already in a conversation; the next `/name` or load stores the new text, or gets today's "not found" answer.

**The three allowed changes to earlier content** (each may cost one missed request; for Claude the kept thinking before it is left out once and counted, as #2079 rules for a rewritten request)

- **R13 Forbidden.** When a tool is denied or its assignment removed, it disappears from the next request: its definition, and its name in every entry (Claude: the reference; ChatGPT: the tool in the `additional_tools` item; an emptied item or result falls back to the plain result text). Never is a reference sent without its definition. The remaining loaded tools keep their order among themselves.
- **R14 Shortened chat.** Entries inside the removed part go with it: such a tool is no longer loaded and can be found again; such a skill text is gone and can be started again. Nothing is copied forward.
- **R15 Settings changed by the person** (levels, policy, skills, instructions): the start is fixed again at the next request.

**Other situations**

- **R16 Restart.** Entries are stored, so the request after a restart is built the same way and loaded tools stay loaded, in the same order, because the order is read from the stored entries and from nothing else. The "More tools" text and the fixed tool list are taken again from the then-current state.
- **R17 Helper agent.** Its run is its own conversation with its own start and its own entries; nothing is inherited either way.
- **R18 Change of model or provider, and fallback.** Entries are neutral. Each request is written in the form of the provider it goes to (R5, R6 or R7), so a tool loaded under one provider is loaded under the next. A tool loaded in an earlier turn is handled like one loaded in this turn.
- **R19 Limit.** Claude needs at least one tool that is not deferred. Our own search tool is one whenever something can be loaded, so no code is needed beyond a test.
- **R20 Unreachable server:** its tools stay in the request; a call returns the existing error. Only R13 removes them.
- **R21 Second try when Claude refuses the new form (temporary).**
  - **When.** Only if all three hold: the provider answers with HTTP status 400; no part of the answer has begun (no stream event was received); the refused request really carried the new form, that is at least one tool with `defer_loading` in `tools`.
  - **What.** The request is sent once more, exactly one second try, to the same model, in the form of R7: loaded tools sorted into `tools`, no `defer_loading`, the search results as plain result text.
  - **Through the path for a changed earlier part.** The second try is a declared rewrite with cause `tools` (`append-only-request-assembly-spec.md`, FR-014 and the cause-scope table): one boundary is recorded, and the kept thinking before it is left out once and not sent again in that turn (FR-005); otherwise the second try would be refused as well. It goes through the one function of the agent loop that declares a rewrite before a request is checked (FR-012); that function is built with the append-only work and has no name in the code yet. No second way to leave thinking out is added.
  - **Order with the other rules for a refused request.** This try comes first, also when the 400 is a refusal of kept thinking (FR-017 there) or the request carried an effort setting. Today's handling starts only after the second try was refused too, and then for the first refusal as if R21 did not exist.
  - **Outcome.** If the second try succeeds, the conversation stays in the form of R7 from then on. If it is refused too, the cause was something else: the error path of today runs unchanged, and the conversation keeps the new form.
  - **Remembered** in memory only, per conversation. After a restart the new form is tried again. No setting. Nothing is shown to the person. Apart from the one resend without effort, this is the only case in which a refused request is answered by the same model and not by the fallback model.
  - **Log.** One warn line per first refusal, component `agent`, message `loaded tool form refused`, fields `provider`, `model`, `status`, `error_type` (the provider's error type), `refusal` (`kept_thinking` when the 400 is the documented refusal of kept thinking, FR-017 of the append-only spec, else `other_400`), `second_try` (`accepted` or `refused`). No text from the request and none of the provider's message text.
  - **Removal.** R21, its code and its tests are removed by the team that owns this spec once a live instance shows that the new form works. Counted one week after the landing: at least 20 real requests to native Claude sent right after a tool search, at most 2 of them reusing nothing (before: 19 of 19), and not one `loaded tool form refused` line. If such a line appears, R21 stays and the design of R5 is looked at again.

## 3. Answers the design depends on

| Question | Answer | Source |
|---|---|---|
| Does Claude's kept thinking survive a newly added tool? | Yes in this form. "A tool with `defer_loading: true` stays out of Claude's context and the prefix check until a message or tool search result refers to it. Until then, adding, updating, or removing it isn't a change. Afterward it is." A plain addition to `tools` "makes the thinking already in the conversation invalid". For a tool learned later: "Add the tool to the end of `tools` with `defer_loading: true`, which isn't a change, then offer it by name." | Anthropic, [change tools or instructions](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/change-tools-or-instructions) |
| Does the cache also survive a tool appended as deferred? | **Inferred, not measured.** Two sources. (1) [Change tools or instructions](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/change-tools-or-instructions): "Add the tool to the end of `tools` with `defer_loading: true`, which isn't a change". That page speaks about kept thinking and has no word on caching. (2) [Tool use with prompt caching](https://platform.claude.com/docs/en/agents-and-tools/tool-use/tool-use-with-prompt-caching): "Deferred tools are not included in the system-prompt prefix. When the model discovers a deferred tool through tool search, the definition is appended inline as a `tool_reference` block in the conversation history. The prefix is untouched, so prompt caching is preserved." That sentence is written for a deferred tool that was in the list from the first request. That it also holds for a tool appended later is our inference from the two together. The cache order is tools, then instructions, then messages, so if the provider did count an appended tool, every load would miss as today. Before the landing the proof is the byte comparison in our tests (section 5); the real effect is an open point and shows in the token counts of a live instance afterwards. If those show a miss after loads, Claude stays under R7. | both pages |
| Can a forbidden tool that was referred to earlier break the request? | Yes, if only the definition is removed: HTTP 400 "Tool reference 'unknown_tool' not found in available tools". Hence R13 removes both. | Anthropic, tool search tool |
| Limits | "At least one tool must have defer_loading=false." "A tool with `defer_loading: true` can't also carry `cache_control`: the API returns a 400." | same |
| Works with our own search? | Yes: "return a standard `tool_result` with `tool_reference` blocks in the content array"; "Every tool referenced must have a corresponding tool definition in the top-level `tools` parameter". | same |
| ChatGPT form | "Tools in an `additional_tools` item become available only after that item appears in the input. … preserve the item's position". To take a tool away: "remove it from the … item you supplied. Changing the list invalidates the model's cache from that point on." `additional_tools` items take no cache breakpoint. | OpenAI, tool search; prompt caching |

**Unknown:** whether the ChatGPT sign-in accepts `additional_tools`; whether Claude accepts a text block beside the references in one result (this spec sends references only).

**The beta header in the first source.** The sentence on appending a deferred tool stands in a list item that names a beta header. That header belongs to offering the tool by a system message (`tool_addition`). This spec does not offer a tool that way: it refers to it in the result of our own search, and for that way the second source counts, which names no header (neither does the tool search page). Whether the provider accepts such a request is still not checked against it before the landing. If it refuses, R21 applies: one second try in the form of R7, and the conversation stays there.

## 4. Where the code changes

| File::function | Change | Lines (about) |
|---|---|---|
| `pkg/providers/protocoltypes/types.go::Message`, `ToolDefinition` | `LoadedTools []string`; `Deferred bool` (never serialized) | 8 |
| `pkg/session/model_payload.go::EncodeModelPayload`, `DecodeModelPayload` | store `loaded_tools` | 8 |
| `pkg/agent/loop_wire.go::registerToolSearch`, `loop_run_turn_tools.go::recordToolResult` | put accepted names on the result message (R4) | 30 |
| `pkg/agent/loop_search.go`, `prompt_cache_sessions.go::pruneLoadedTools`, `restoreLoadedToolRetention`, `cacheToolSurface` | loaded set read from the conversation; fixed start (R1, R4, R13, R14) | 60 |
| `pkg/agent/tool_manifest.go::buildCompressedToolDefs`, `buildToolManifestNote`; `tool_surface.go::manifestLoadedTools` | three forms by provider, load order from the entries; fixed "More tools" text; late-server note (R2, R3, R5 to R7) | 45 |
| `pkg/providers/anthropic/provider.go::translateTools`, `anthropicToolResult`; `cache_marks.go::markCache` | R5 | 35 |
| `pkg/providers/openai_responses_common/responses_common.go::TranslateMessages`, `TranslateTools` | R6 | 35 |
| `pkg/agent/context.go::buildActiveSkillsContext` (deleted), `loop_slash.go::activeSkillNames`, `loop_run_turn.go` (two callers) | R11 | 45 |
| `pkg/agent/loop_run_turn.go::callProviderOnce` (before `effort_request.go::callWithEffort` handles the refusal), `prompt_cache_sessions.go::sessionPromptCache` (one flag per conversation, memory only) | R21, temporary | 65 |

About 330 lines, 65 of them temporary (R21). No contract file, no screen. The stored format gains one private field.

## 5. Tests

Expected values come from the provider documentation quoted above and this spec.

**Failing-first tests that exist.** They are red on the code before this change and stay red until the repair is in; they are not changed to fit the code.

| File | Test | Proves | Does not cover |
|---|---|---|---|
| `pkg/agent/prompt_cache_tool_search_test.go` | `TestToolSearchDoesNotChangeBytesBeforeConversation` (native Claude, ChatGPT sign-in) | R1 and R2 for a tool load in one turn: tool list, instructions and "More tools" text identical on the requests before and after the search. For Claude the comparison leaves out tools sent with `defer_loading`, so the appended loaded tool of R5 is allowed; a search result made of `tool_reference` blocks counts as a successful load. For ChatGPT the whole `tools` array is compared and further items in `input` are allowed, so the item of R6 fits | The exact shapes of R5 and R6, R3, R4, R7, R12 to R20 |
| same file | `TestOrdinaryToolCallDoesNotChangeBytesBeforeConversation` | Control: an ordinary tool call changes nothing before the conversation. Green before and after | |
| `pkg/agent/prompt_cache_slash_skill_test.go` | `TestSlashSkillStaysAfterInitiatingMessageWithoutChangingPrefix` (native Claude, three turns) | R11 and R1 for `/name`: tool list and instructions identical on all three turns; the skill text exactly once, with "active for this request", after the person's message and before the reply; unmoved on the following turn; the chat shows the three messages of the person unchanged and no skill text | ChatGPT; the refused permission check; R12; R14 |

The shared helper `decodeTurnPrefix` of these tests changes when `chatgpt-thinking-within-a-turn-spec.md` (R14, R15) is built: for ChatGPT it then compares the field `instructions` and the first developer message separately; the rule is in that spec's table of changed tests.

**Existing tests that get a new expectation** (same text, new place):

| Test | Expects today | Expects after |
|---|---|---|
| `pkg/agent/loop_test.go::TestProcessMessage_SkillCommandLoadsRequestedSkill` | `/name` with text puts the skill into the first system message | The skill text stands exactly once in the request, directly after the person's message, with "active for this request", and not in the instructions |
| same file `::TestProcessMessage_SkillTokenAloneRunsSkill` | `/name` alone puts the skill into the first system message | The same |
| `pkg/agent/turn_assembly_skills_test.go::TestTurnAssembly_LoadedSkillPresentThisTurnOnly` | The instructions hold the heading and the text on the starting turn and drop both on the next | The instructions are the same before, during and after. A later message does not add the text again; the earlier one stays at its place. A chat that never used the skill has no trace of it |

`pkg/gateway/full_skills_page_size_fields_red_test.go::TestFullSkills_PageSizeFields` stays untouched: it checks the always-on skills in the instructions, which this spec does not change.

Tests still to write:

| Rule | Test | Proves | Planted fault that must turn it red |
|---|---|---|---|
| R1, R2 | `TestStart_UnchangedAfterLoad` (table: tool, server tool, skill by agent, skill by `/name`) | Bytes of instructions, tool list and "More tools" text equal on the requests before and after | Remove the loaded tool's line from "More tools"; sort the tool into `tools` |
| R3 | `TestLateServer_NoteAtEnd` | Names appear once in a note after the conversation; "More tools" bytes equal | Rebuild "More tools" from the registry |
| R4 | `TestLoadEntry_StoredAndOnlySource` | Entry survives the archive round trip; with the entry removed from the history the tool is not loaded | Keep a second list in memory |
| R5 | `TestClaudeRequest_DeferredAndReferenced` | Before a load `tools` holds no deferred tool; after loads of z then a: fixed tools byte-identical, then z, a, both deferred; mark on the last non-deferred tool; result holds exactly the references; a server tool the same | Sort the loaded tools by name; send every findable tool; send the definition without `defer_loading`; reference a tool missing from `tools` |
| R6 | `TestChatGPTRequest_AdditionalTools` | `tools` equal to the first request; item with exact shape directly after the search output; second load makes a second item | Append to `tools`; put the item at the end of the input |
| R7 | `TestOtherProviders_AsToday` | Request for an OpenAI-compatible provider and for a non-native Anthropic address equals today's | Send `defer_loading` to them |
| R10, R11 | `TestSlashSkill_TextFollowsMessage` | Instructions equal before, during and after the turn; text with "active for this request" directly after the person's message, also on the next turn; absent from the chat projection; not stored when the permission check refuses | Write the text into the instructions; drop it after the turn |
| R12 | `TestSkillEntry_KeepsLoadedText` | After edit and after removal the stored text is unchanged; a new `/name` stores the new text | Re-read the skill at send time |
| R13 | `TestForbiddenTool_GoneEverywhere` | Next request: no definition, no reference, no `additional_tools` entry; call refused; other loaded tools in their old order | Remove only the definition; re-sort the rest |
| R14 | `TestShortenedChat_EntriesGoWithIt` | After shortening: tool not loaded, findable again; skill text absent | Copy entries forward |
| R15 | `TestSettingsChange_NewStart` | Level change: the next request has the new start, later requests are stable again | Keep the old start |
| R16 | `TestRestart_SameRequest` | Fresh process, same archive: request bytes equal, `tools` in the same load order; tool callable | Keep entries or their order only in memory |
| R17 | `TestHelper_OwnStartOwnEntries` | Helper request holds none of the parent's entries and the reverse | Share the loaded set by agent |
| R18 | `TestProviderSwitch_SameEntriesOtherForm` | Same history sent to Claude, ChatGPT and a third provider gives R5, R6 and R7; a tool loaded in an earlier turn included | Decide the form once per conversation |
| R19 | `TestClaudeRequest_SearchToolNotDeferred` | With loaded tools present, our search tool is in `tools` without `defer_loading` | Defer every tool |
| R20 | `TestUnreachableServer_ToolsStay` | Server down between two requests: request bytes equal; a call returns the existing error | Drop the tools of a server that does not answer |
| R21 | `TestClaudeFormRefused_ThenAccepted` | Stand-in answers 400 to the first request that carries a deferred tool and accepts the next: exactly two requests for that step; the second has no `defer_loading`, no `tool_reference`, the loaded tool sorted in, and no thinking from before; one boundary with cause `tools`; the person gets the answer and no fallback line; the next load in this conversation is sent in the form of R7 with one request; a new process on the same archive tries the new form again; one log line with status 400, the error type, `refusal=other_400` (and `kept_thinking` in a second case where the stand-in answers with the documented words) and `second_try=accepted`, and a marker word from the request in no log line | Do not try again; try again in the same form; keep the thinking in the second try; save the remembered form |
| R21 | `TestClaudeFormRefused_Twice` | Stand-in answers 400 to both: exactly two requests, then the same visible outcome as the same refusal gives without R21 (fallback line, or the rejected-request message); `second_try=refused`; the next load in this conversation uses the new form again | Remember the form of R7 after a refused second try; send a third time |
| R21 | `TestClaudeFormRetry_OnlyItsCase` (table) | No second try in the form of R7 for: status 429, 500 and 529 on a request with the new form; a 400 on a request without any deferred tool; an error that arrives after the answer began; a 400 on the ChatGPT sign-in. No `loaded tool form refused` line in any row | Try again on any error; on any 400; without looking at the request |
| R21 | `TestOrdinaryConversation_OneRequestPerStep` | A conversation with a load that the stand-in accepts: exactly one request per step, no boundary, no log line of R21 | Always send in both forms; send a probe first |
| Scenario | `TestLoadedTool_NoMissOnClaudeAndChatGPT` (stand-in that reports reuse by comparing the beginning with the request before) | The changed scenario in `prompt-caching-spec.md`: no miss for Claude and ChatGPT, one miss elsewhere | Any change before the conversation on a load |

## 6. Hands-on test with real models

Run on a build that holds the append-only work, on the ChatGPT sign-in; log level info, reading the existing per-call usage line. Real-model runs for Claude go over OpenRouter only, which is not the native address and therefore gets the form of R7.

1. One agent with at least 20 findable tools and one connected tool server. Start a chat; send two short messages (the second must show reuse).
2. Ask for something that needs a tool not yet loaded. The request right after the search must show reuse like the one before, and the tool must run.
3. Start a skill with `/name`; the next request must show reuse and the answer follows the skill. Then send a second message about something else: the model must not go on applying the skill only because its text is still in the conversation. If it does, the heading ("active for this request") needs clearer words before the landing.
4. Connect a second tool server; send a message; reuse must hold. Ask for one of its tools.
5. Deny a loaded tool; the next request may miss once, must not fail, and the tool is refused.

- **Claude:** the form is R5 as written, with no choice between forms. No request is sent directly to Claude before the build. The proof before the landing is the byte comparison in our tests: `TestToolSearchDoesNotChangeBytesBeforeConversation` and `TestClaudeRequest_DeferredAndReferenced`. The real effect on the cache is not measured before the landing; it is an open point and shows in the token counts of a live instance afterwards (requests right after a tool search, compared with the counts in "Why"). Over OpenRouter the steps above are run once to show that nothing breaks under R7; the one miss at step 2 is expected there. At most 1 USD. The landing request states in one sentence that the effect of R5 on the native route was not measured with a real model.
- **ChatGPT sign-in** (a test instance signed in under "ChatGPT (subscription)"; an API key cannot stand in): if step 2 is refused or shows no reuse, R6 is switched off and ChatGPT stays under R7; that is a result, not a failure of the landing. No extra bill; the plan reports tokens. All checks on the ChatGPT sign-in for this epic together stay at about 20 messages.

## 7. Not included, and docs

- A change for providers without such a form. Sending every allowed tool from the first turn (that prohibition stays as it is). The provider's own search tools. The goal-setting step that narrows the tool list (stays as specified). Rereading of workspace instructions at every request. Any change to permissions.
- **User docs:** `docs/skills.md`: one sentence that a skill started with `/name` applies from that message on and can be started again in a long chat. `docs/tools.md`: one sentence that a found tool may have to be found again after a long chat was shortened. `docs/operations/observability.md`: nothing new. No screen changes.

## Sources (read in full 2026-12-28)

- Anthropic, Tool search tool: <https://platform.claude.com/docs/en/agents-and-tools/tool-use/tool-search-tool>
- Anthropic, Tool use with prompt caching: <https://platform.claude.com/docs/en/agents-and-tools/tool-use/tool-use-with-prompt-caching>
- Anthropic, Change tools or instructions (sections on tools and `defer_loading`): <https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/change-tools-or-instructions>
- OpenAI, Prompt caching: <https://developers.openai.com/api/docs/guides/prompt-caching>
- OpenAI, Tool search (sections "Advanced usage"): <https://developers.openai.com/api/docs/guides/tools-tool-search>
