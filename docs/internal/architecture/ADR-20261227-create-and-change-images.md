# ADR-20261227 — Create and change images

Author: architect, Claude Opus 5.6

- **Status:** Proposed; checked by the Chief Architect on 2026-12-27 at 14:47Z: fits, his two changes are in
- **Date:** 2026-12-27; amended on 2026-12-28 to record the assembly decisions
- **Epic:** [#2310](https://github.com/elicify-ai/omnipus/issues/2310), lane Feature
- **Code read at:** `100c0e569` (release tip). Read only: nothing was built or run.
- **Certainty:** the design and recorded provider trials are separate from implementation proof. The three direct key rows are from documentation and have not been tried with real accounts **[U]**.
- **Builds on:** "Two-layer tool-policy model" (ADR-077), "Token-Usage Tracking (tokens only, read-time aggregation)" (ADR-023), "Structured tool-failure family" (ADR-060), "Subscription login policy, provider deletion, the default model, and the provider UX at 190 providers" (ADR-068).

## Summary

One tool (`create_image`), one setting ("Image model"), two ways of calling. A picture is an ordinary file in the workspace, shown in the chat, and counted with its tokens on the Usage page. No money is shown and no price is read.

Existing code is reused, with small changes where it does not fit: a failed delivery erases the success, the web client stops at 120 seconds, chat accounting would touch the chat model's last use, Usage hides rows without tokens, and the agent is not told the path of a Library file attached from the chat.

## Context: already decided, not reopened

| Decision | Source |
|---|---|
| One tool, one setting, Images interface plus Google's own call, ordinary file, no automatic retry, "not in the first version" list | [Epic brief](https://github.com/elicify-ai/omnipus/issues/2310), 27 Dec 12:52Z |
| OpenRouter, OpenAI (key and ChatGPT sign-in), Google (key), MiniMax (key). Grok (#2391) and videos (#2329) are out | founder, same epic, 27 Dec 13:09Z and 13:11Z |
| Content decides the file ending; one common `quality`; the auto-approve rule | Chief Architect, 27 Dec 14:05Z |
| No question before a picture on a fresh install | founder, 27 Dec 14:07Z |
| No `size`; no warning for the old fields; "Change this picture" uses the existing attachment path; "Try again" only on the user's click | Chief Architect, 14:12Z |
| Waiting frame, "Change this picture" link, small row for two or more pictures | founder, 27 Dec 14:15Z |
| Tokens only, no money. From an answer take only the picture and the input, output and total tokens if reported. Missing stays missing | founder and Chief Architect, 27 Dec 14:16Z |
| One Usage row per bare model name, with `pictures` added; `MediaFrame.tool_call_id` plus a check that the call is `create_image`; one failure member `image_failed` with fixed reasons, and the link depends on the reason; the server announces the path of every attached Library file | Chief Architect, 27 Dec 14:27Z |
| No rule of our own for duplicates; the provider's error text goes into the log only; a Stop line for a finished picture (replaced at 15:10Z, see D7); the parallel map | Chief Architect, 14:47Z: `decisions/2026-12-27-ca-2310-parallel-map.md` in the coordination repo |
| Group chats show no money, and a picture does not touch the group chat cost. The visible cost line goes in a separate small fix | founder, 27 Dec 14:19Z; Chief Architect, 27 Dec 14:20Z |
| Apply a saved image model without reload. Report a save not in use as `saved_not_refreshed` | Chief Architect, 28 Dec 03:38Z |
| Keep the tool available under normal policy, and read the model each time | Chief Architect, 28 Dec 03:38Z |
| No waiting call starts after Stop, for any tool. Only created-picture media is withheld | Chief Architect, 28 Dec 03:53Z |
| Test address overrides are loopback-only, with no credential passed to the override | Chief Architect, 28 Dec 03:53Z |
| Mark `shown` at successful handover; one warning for a failed bus handover for any tool | Chief Architect, 28 Dec 04:13Z |
| Pass the turn’s Library read check as a required argument | Chief Architect, 28 Dec 04:13Z |
| Recheck that the ChatGPT sign-in is still the same account before sending | Chief Architect, 28 Dec 04:13Z |
| "Show them to people no problem finish everything possible": offer the three direct key rows in the first landing without waiting for real tests | founder, 28 Dec 04:25Z |
| Official documentation or a real recording can justify an image row | Chief Architect, 28 Dec 04:26Z |
| Use the documented or measured change capability; unknown stays unknown | Chief Architect, 28 Dec 04:26Z |
| Unexpected success answer: warn of a possible charge, no automatic retry, one safe end log | Chief Architect, 28 Dec 04:26Z |
| Real trials of the three direct key rows are follow-up work | founder, 28 Dec 04:27Z |
| Serve ordinary media on history pages, once and within the page byte limit | Chief Architect, 28 Dec 04:32Z |
| Group chats show pictures as ordinary attachments, not as picture cards | Chief Architect, 28 Dec 04:32Z |

Measured by the lead with OpenRouter: 6 to 7 seconds and 0.6 to 1.1 MB per picture, plus 0.8 to 1.4 MB of encrypted `image_edit_details` per answer. Measured with the ChatGPT sign-in on a Pro account, model `gpt-image-2`, one call each: created in 13.7 seconds (PNG, 1.7 MB, 363 tokens in total), changed in 20.3 seconds (PNG, 1.5 MB, 2,163 tokens in total). Both answers held the picture as data and `total_tokens`. Both times 1024 × 1024 and medium were asked; both came as 1536 × 1024, one low and one medium. So shape and quality are not promised. Measured with a MiniMax plan key, model `MiniMax-H3-Image`, one call each: created in 29.8 seconds (PNG, 1.3 MB, 6,374 tokens in total), changed in 18.1 seconds (PNG, 1.3 MB, 9,254 tokens in total). Both came as data and as 1024 × 1024, as asked.

### Origin of each connection row

| Connection | Origin | Source | Date (UTC) |
|---|---|---|---|
| `openrouter` | recorded | [Create and change recording](https://github.com/elicify-ai/omnipus-coordination/blob/b07ca7c36455f7746bb290a4020773acf9732d5a/issue-2310/lane-c/recorded-openrouter.jsonl) | 27 Dec 2026 |
| `openai-chatgpt` | recorded | [ChatGPT recording](https://github.com/elicify-ai/omnipus-coordination/blob/b07ca7c36455f7746bb290a4020773acf9732d5a/issue-2310/lane-c/recorded-chatgpt.log.txt) | 27 Dec 2026 |
| `minimax-coding-plan` | recorded | [MiniMax plan recording](https://github.com/elicify-ai/omnipus-coordination/blob/b07ca7c36455f7746bb290a4020773acf9732d5a/issue-2310/lane-c/recorded-minimax.log.txt) | 27 Dec 2026 |
| `openai` | from documentation | [OpenAI image generation guide](https://developers.openai.com/api/docs/guides/image-generation.md) | read 28 Dec 2026 |
| `google` | from documentation | [Google image generation guide](https://aistudio.google.com/docs/image-generation.md) | read 28 Dec 2026 |
| `minimax` | from documentation | [MiniMax H3 create](https://platform.minimax.io/docs/api-reference/image-generation-h3-generations.md) and [edit](https://platform.minimax.io/docs/api-reference/image-generation-h3-edits.md) | read 28 Dec 2026 |

A plan recording does not prove a normal key. These links establish the source of the row, not proof on the landing commit.

## Decisions

### D1. The tool and who can use it

**Decision.** `create_image` is a static builtin in `pkg/tools/create_image.go`, wired next to `send_file` in `loop_wire.go::registerHandoffAndSkills`.

| Item | Value |
|---|---|
| Global ceiling | `allow` |
| New Main and Worker agents, and the five ordinary built-in agents | `allow`, like `write_file` and `send_file` |
| Omnipus, Judge, PlanSupervisor | `deny` in their seeds |
| Auto-approve class | `AutoRuns` in `auto_approve.go::autoApproveClasses` |
| Starting visibility | Name and short description, as a one-line exception in `tool_visibility.go::nameAndDescriptionStartingTools`. #2388 makes this the default; the line then goes |

- **`allow` never asks,** with Auto-approve on or off (`loop_run_turn_tools.go::resolveAskPolicy`). So scheduled and other unattended agents can also make pictures without a question; the user guide says this in one sentence.
- **If the user sets `ask`:** with Auto-approve on there is no card. With it off a card appears, unless an earlier approval covers the call; unattended runs refuse instead of asking. Approvals given for one set of arguments do not cover another description (`loop_policy.go::checkStandingGrant`), so "ask once per chat" does not exist. God Mode works as for every tool today: a global Deny or Ask does not count then, an agent's own does (`compositor.go::resolveEffectivePolicyWith`). **Changed by #2305, 2 January 2027** (fewer-permission-questions-2305-spec.md): A task with its Auto on runs the call; with its Auto off it waits for a person. In God Mode an agent's own Ask is lifted too. An agent's own Deny still counts.
- **A saved Omnipus agent** has no entry for the new tool and follows the ceiling, so it could use it (Inferred). No code for this: there are no installations to carry over, and Omnipus may already write files and use a paid chat model. System agents get their policies again at every start (`seed_system.go::systemAgentSeed`).

**Parameters:** `prompt` (required), `images` (paths, optional), `shape` (square, landscape, portrait; default square), `quality` (low, medium, high; default medium), `name` (optional). No provider words.

### D2. Two ways of calling

**Decision.** A new package `pkg/providers/images`, outside the chat factory, because `TestFactory_NoVendorCases` forbids provider names there:

```go
type Request struct { Prompt string; Images []Input; Shape, Quality, Model string }
type Usage   struct { Input, Output, Total *int }          // nil = not reported
type Result  struct { Data []byte; Usage Usage }
type Caller  interface { Create(ctx context.Context, r Request) (Result, error) }
```

- `images_api.go` is the Images interface, `google.go` is Google's own call, `rows.go` is one table read as data.
- **A row holds** the provider id, list name and short sentence name, create and change addresses, sign-in, starting-picture limits and format, shape and quality translation, and a fixed model list where there is no live one. Use the names and limits in the spec’s connection table.
- **MiniMax:** the picture address stands in the row, not derived from the chat address, because that one is an Anthropic-style address: `https://api.minimax.io/v1/images/generations` and `/edits`, the same way of calling as OpenAI's Images interface. Model `MiniMax-H3-Image`; the older `image-01` only uses a person as a reference and is not offered. A size is always sent, because the default is about 16 megapixels. It has no quality setting. `minimax` and `minimax-coding-plan` share the call but are separate rows, with separate sources and list names. Both use "MiniMax" in sentences. The two minimax.cn rows stay out.
- **Check at call time, not only in the list:** just before sending, recheck provider, connection, key or sign-in, proxy and original address. Read a key only from the key store. Refuse a starting picture only for a model known to create but not change; if unknown, the provider decides. A tagged test may override only to loopback; the override sees provider and address, never a secret. Ordinary builds do not override the address.
- **ChatGPT** reuses `NewStoreOAuthTokenSource`, not `CodexProvider`. Read token and account together. The saved setting names a provider, not an account, but the account for a pending call must still be the same immediately before sending. A changed or missing account gives sign in again and no request. Check Stop again after the refresh.
- No fallback to another provider or from sign-in to a key.

### D3. The setting

1. New key `agents.defaults.image_creation_model` = `{provider, model}`. Not the old name: an old file holding text there would fail to load as a pair.
2. Remove `image_model`, `image_model_fallbacks`, the variable `OMNIPUS_AGENTS_DEFAULTS_IMAGE_MODEL` and every reader, without a warning or conversion. There are no installations to carry over.
3. `GET`, `PUT` and `DELETE /api/v1/providers/image-model`; `GET /api/v1/providers/image-models`. Both words join `rest_default_model.go::isReservedProviderPathSegment`, so no provider can take these names; no migration.
4. One check function for every way to write the pair: `PUT`, `set_config` and the general `PUT /api/v1/config`, for the whole pair, a single field, or all of `agents.defaults`. It runs on the resulting pair under the config lock and uses local facts only: row, account, address, and a model id that is not empty. No network call under the lock. It uses the image rows, because the chat catalog check can refuse image models.
5. Removing a provider clears the pair and reports the role `image`, which `ProviderDependent` already has.
6. OpenRouter has a live list; the other rows have fixed lists. ChatGPT has one entry, "ChatGPT images". A failed OpenRouter list allows a typed id. Scope each list to connected providers at their original addresses. A row from documentation has no origin badge or warning on the card.
7. Saving or clearing applies without reload. `saved_not_refreshed` means on disk but not in use. It names the changed keys and appears under pending restart as `apply_failed`. A successful save or restart applies the change; the tool reads the running pair each time. It is registered even without a pair. Only a change written by the dedicated routes emits their audit event.

**States on the card:** not chosen; chosen; signed out ("Sign in again, or choose another image model."); no longer available (provider missing, or address changed); "Not in OpenRouter's list. It may not work." (list loaded, model missing); not checked (list not loaded, or a provider without a list). "Can create and change pictures" appears only for a model from the list. No origin of the choice is stored, so a typed id and a model gone from the list look the same (Chief Architect, 27 Dec, 15:10Z). The live list is read for display, never for the write.

**Agent tools (parity).** An agent that holds `set_config` may do what the user can do:

| Property | User (screen, API) | Agent |
|---|---|---|
| Read the pair and the possible models | yes | `list_models` gains `image_model` and `image_models` |
| Set provider and model; clear | yes | `set_config` on the pair, one field or `agents.defaults`, with the same check; null on the pair clears it |

No seeded agent holds `set_config`, exactly as for the default chat model. An agent without it tells the user to open Settings, Providers, Image model. Both tool descriptions change. Test: new `TestImageModel_AgentAndRESTParity` in `pkg/sysagent/tools`, through the real tool registration.

### D4. Saving the file

**Before paying,** the tool checks everything that can fail without the provider:

| Check | Rule |
|---|---|
| Name | A file name, never a path; valid on Windows and macOS through the shared `pathsafe.SanitizeRules` |
| Folder | `images/` in the working folder (`resolvepath.go::ResolveTurnFSPolicy`). It is created, and a small test file is written and removed. If that fails, nothing is sent |
| Starting pictures | The same file rule as `send_file`; a path must still lead to the same file when read. PNG, JPEG or WebP, at most 4. Check sizes after opening all files, in bytes, without unpacking them or imposing a pixel limit. Apply the smaller of the connection’s and the product’s limits: OpenAI 14 MB each, Google 14 MB each and together, MiniMax 47 MB together before the product’s 40 MB cap, OpenRouter and ChatGPT use the product limits. Defaults and names are in the spec. No separate consent step |

**After the answer:**

| Topic | Rule |
|---|---|
| Limits, in this order | Cap on the whole answer: the encoded size of the largest allowed picture plus 16 MB for fields we drop (assumption; measured 1.4 MB). Then the picture itself (`GetMaxMediaSize`); then width and height, at most 16 megapixels; only then full decoding |
| Ending | From the content: PNG, JPEG, WebP. Asked for `boat.png` and a JPEG comes back: `boat.jpg`, and the result names the real type (`saved_as`) |
| Name taken | `boat (1).png`, the Library's form and its check that ignores upper and lower case (`transfer.go::CreateUnique`). The final name, with ending and number, is checked again; a name that became too long is shortened before the ending |
| Writing | New `PathHandle.WriteNew`: create the final name exclusively, so an existing file is never replaced; write, sync, close. If writing fails, remove only the file just created. Today's `WriteFile` replaces files |
| Shared check | `read_image.go::inspectionImageResult` is private and knows PNG and JPEG only; its check is moved out and gains WebP |

**Where it lands:** the turn's working folder decides. With a workspace that is the workspace; a chat without one normally uses the agent's own folder, but a turn moved into a team workspace saves there. A picture outside a Library shows in the chat, and the result says that it is not in a Library.

### D5. Showing it

**Decision.** Reuse the path of `send_file` (`ToolResult.Media`); its store-and-pin part becomes a shared helper. The picture also goes to the chat model as today (`loop_media.go::attachToolResultMedia`), when that model can read pictures and it fits. Reason: the agent can check and describe what it made. The result text always names the file path and says when the picture is already shown.

**Saved and delivered are two facts.** Today a failed `SendMedia` replaces the whole result with "failed to deliver attachment", so the model would think nothing was made and may pay again. One new internal field on `ToolResult`, a pointer to `CreateImageResult`, keeps the success. The loop sets `shown` where `SendMedia` or the bus handover succeeds, even if no web tab is open. It stays no for LINE and WeCom. A failed bus handover logs one warning for every tool and leaves a created picture a success without media. The loop writes the object as one line at the top of the text for the agent, and leaves out the "Local artifact paths" note; the app reads that line live and saved (Chief Architect, 27 Dec, 15:10Z; details in the spec).

| Chat | What the code does |
|---|---|
| Web chat, Telegram, Matrix, QQ, Weixin, Feishu (64-bit) | Picture |
| WeCom | Picture if its format and size fit (2 MB), otherwise a file. If the upload fails it sends **only a placeholder text** without an error |
| Discord, Slack | File upload; shown inline by the app (Inferred) |
| LINE | **Only the text** `[image: name]`, reported as success |
| DingTalk, Google Chat, IRC, WhatsApp, Feishu (32-bit) | Cannot send media: error |
| Group chat | Ordinary attachment, with no waiting frame or "Change this picture" |
| A chat app feeding an agent's Main conversation | Not sent out on purpose (`connector_egress.go::mainConnectorTurn`); the agent attaches it with `answer_request`, and the result says so |

For LINE and WeCom the result says "saved" and never claims that the picture arrived. Two real chat apps are tested.

**What the web chat needs, and which existing field carries it** (live, after a reconnect and after reopening):

| On screen | Carrier |
|---|---|
| Waiting frame in the right shape | `shape` in the tool call's parameters; absent means square. The frame keeps its height and the picture fits into it |
| Running, finished, stopped | The tool call's status |
| "This is a created picture" | `MediaFrame.tool_call_id`. The app looks up that call and checks that it is `create_image`; previews and browser screenshots never match |
| Small row | Two or more created pictures in one turn; while the turn is not known, only those in the same bubble. One picture is shown large. An opened picture has its own two actions in the existing viewer |
| Error line and its link | `image_failed` with its `kind` (below) |
| Path of the file; shown or not; other file type | `CreateImageResult`: `path`, `shown`, optional `library_ref` and `saved_as` (Chief Architect, 27 Dec, 14:52Z). Not in the result union, like `BashSessionResult`. A call ended by Stop has only its status; the app shows one line without a path |

- **History media:** build optional `ToolCall.media` from `buildMediaFrame` for ordinary pictures and files in pages and session detail. Do not include page thumbnails or put the field on the full-entry response. Count the bytes in the page limit. One file belongs to the earliest call on each page. The screen joins page, replay and live media instead of appending duplicates; loading a full entry keeps the page media. A created picture keeps its call id and link, including if also sent separately. The accepted live double from a separate `send_file` stays.
- **`image_failed` only means that no picture was made or saved.** Its `kind` is one of seven: not set up, sign in again, no credit, plan used up, refused, connection dropped, other. The link depends on `kind`, never on the text; the sentence for the person is in `reason`, the instruction for the agent in `message`; `reason` is what live and replay already lift into the error line (`parseStructuredToolFailure`, `applyPersistedFailureReason`). The spec goes through every point of the membership checklist in ADR-060, D1.
- **"Try again"** sends a normal chat message only on a click. It holds the original description, then the given Shape, Quality, Name and one Starting picture line per path. It does not repeat the whole turn. The spec gives the exact text.
- **No seconds counter:** the running tool line has none. Existing buttons, viewer and keyboard handling are reused; accessibility rows are in the spec.

**"Change this picture"** adds the picture to the message box with `addLibraryAttachment`. The chat address `/api/v1/media/<id>` is the stored reference `media://<id>` one to one, so a small helper turns it back. The link appears only when the picture has a Library location (`library_ref`).

**Which path the agent is told.** Today `loop_media.go::buildUploadAnnouncement` says nothing for such a reference. When the message is processed, the server looks up the file behind the reference and applies one rule, to a picture and a PDF alike:

| File behind the reference | What the agent gets |
|---|---|
| Regular file in the workspace of **this** chat, readable for this turn by the existing rules | The upload text with its existing path: `[user uploaded: images/boat.png]` |
| Recognized Library file missing or stranded, not a regular file, or unreadable by this turn | No path; ask the person to attach it again. A foreign reference refused before identification is open in the spec |
| In no Library, for example a photo sent through Telegram | As today: no path and no extra text |

The path comes from the file’s real place, never its name: no `.library/` guess and no copy. The resolver takes a required turn read-check argument. Only the real turn supplies that check; other callers pass none. For the turn, use the same file access rules as `read_file`. Real uploads keep their announcement.

### D6. Counting pictures and tokens

`prompt_cache_accounting.go::accountProviderCall` must not be used: it changes the chat model's last use and group chat cost.

- **One entry per picture call,** of a new type `image_call`, in the existing chat record: provider, image model, reported token numbers. No text, no price, no billing class. The loop gives the tool a recorder, which writes it with `AppendTranscriptStrict` as soon as the picture is valid, before saving.
- **One row per bare model name,** as today. A model used for chat and pictures shows its tokens and "3 pictures" in the same row; so does one reached through two providers. `ModelTokens` gains an optional number `pictures`; `total` stays required.
- **Numbers:** a reported total is taken as it is. Input **and** output without a total: their sum is the total, as `ModelTokens` defines it. Only one of them: it is kept in its own field and the total counts as not reported. Nothing is estimated.
- **Text on the row:** pictures above 0 and total 0 says "tokens not reported". Otherwise the number is the model's reported tokens, never "picture tokens". Page totals and `by_provider` get the reported tokens; `by_provider` gets no picture count.
- **Usage page:** keep a row if tokens or pictures are above 0 and add up pictures over the agents. It is empty only without both. If the page has pictures and total tokens are 0, show a dash on the top token cards and read it as "not reported".
- **`get_usage`** returns `pictures` for every grouping: per model from the row, per agent and per chat as the sum of its models.
- **Same guarantee as for chat calls, no more:** the entry is on disk at once; the sums are written at intervals and at an orderly stop, so a hard crash can lose the latest ones. If counting fails, the picture is still a success and the failure is logged.
- **Group chats:** count the picture in Usage, but do not change group cost. The picture is an ordinary attachment.

**Readers that must leave `image_call` out.** One shared function decides it, next to today's private types, before pages, the target of a cancel mark, recap and message count are worked out. The text sent to the chat model has its own record, so the entry never gets there; one test proves it.

| Reader | Effect |
|---|---|
| `transcript_effects.go::readTranscriptEffective` | Covers every caller of `ReadTranscript`: recap and its fallback count (`session_end.go`), goal checks, `inspect_session`, task views |
| `chat_history_reduce.go::historyReduceArchive` (`Eligible`) | Running history; replay and pages read from it |
| `chat_history_build.go::PrepareChatHistoryIndex` (group count) | Rebuilt history |
| `entry_stats.go::accumulateEntryStats` | Counts it by type, not as an assistant message; message count does not rise |

**Places that must carry `pictures`:** `daypartition.go` (`ModelTokens` and its merge of changes), `entry_stats.go::addEntryTokens`, `usage.go::AggregateUsage`, `rest_stats.go::toByModelCell` and `HandleTokenStats` (page total and per agent), `rest_sessions.go` (chat detail, through the same function), `diag.go` (`get_usage`), `UsageScreen.tsx`. The copies in `unified.go`, `unified_meta_files.go` and `unified_stats_flush.go` copy whole cells and need a test only.

### D7. Time, Stop, no repeat by our code

- **Own web client with 660 seconds** for the picture request; `common.NewHTTPClient` stops at 120. Refreshing a sign-in comes before it and is not part of it. The turn and the tool runner have no limit of their own, and the gateway's 30-second write limit concerns web requests only. "Typing" in chat apps ends after 5 minutes; accepted.
- **The line is: the complete answer has been read.**

| Moment | What happens |
|---|---|
| Before it | Stop wins. The request ends at today's hard cut, up to about 3 seconds after the click (`cancel.go`); an answer that is complete before that cut counts as "after it". No file, no entry |
| After it | Check and count in at most 10 seconds, with no further network and without cancellation by Stop. Always try saving. A stuck disk may take longer |
| Showing | No waiting call of any tool starts once Stop is accepted. For a call already running, only created-picture media is withheld from handover and the chat record. A picture handed over earlier stays. A call that finishes before the hard cut is a success and gets the "Saved, not shown" line. A call ended by Stop says: Stopped. The picture may still be charged. If it was finished and saved, it is in the folder "images". |
| Shutdown | The normal drain time applies; if it runs out, the picture can be lost |

- **Saving fails after a valid picture:** `image_failed`, kind "other". The person reads that it was made, may be charged and could not be saved; "Do not try again unless the user asks" stands only in `message`. The picture is counted.
- **No repeat by our code.** The tool uses neither the model fallback chain nor the OpenAI library. Go's client may repeat a request on a dead connection and follows 307 and 308 by sending the body again. So: a fresh connection per call, `GetBody` unset, redirects refused, and no `Idempotency-Key`, because Go reads that header as permission to repeat. A test counts requests at the server for a dropped connection, a timeout, 429, 500 and 307.
- **For the agent after a timeout (`message`):** "The picture may already be charged. Do not try again unless the user asks."
- **Restart:** no tool call is run again by itself (`session_recovery.go::RecoverOrphanedToolCalls`). Two existing mechanisms start the **work** again, so a new picture may be made: a delegated helper is continued (`boot_helper_resume.go::resumeRestartHelper`), and an interrupted one-time scheduled job is run again (`cron/service.go::initRunStateReplayingUnsafe`). Both stay as they are.

### D8. Trust boundary

- Decode only the picture and the three token numbers; drop everything else at once, unknown fields included. Token numbers must be whole, from 0 to 1 billion (assumption), otherwise they count as not reported. Test: a large extra field appears in no history, log or model call.
- **A web address instead of data** is refused and never fetched. ChatGPT and the MiniMax plan returned data in real trials; direct OpenAI documents base64. Google inline delivery and MiniMax normal-key answers have not been observed **[U]**.
- `common.GuardTransport` applies on the hosted edition.
- **Errors** use the seven kinds of D5. A timeout is "connection dropped"; too many requests, a provider error and an answer that is not a picture are "other", each with its own fixed sentence. If it is certain that nothing was sent, "not reached" always wins. No file name or other text from outside gets into `image_failed`, because the existing warning for suspicious text would break it. The log gets the kind, the status number and the provider's own error text: at most 300 characters, through the existing cleaning of secrets. That text never goes to the model or into the chat. Without it nobody could solve "other", for example an account that must be verified first.
- An unexpected success answer warns that the picture may have been charged. Never retry it automatically. Log one end line with connection, model, status, outcome and the missing or malformed fields, not the contents, key, picture or person’s text. A documented refusal, credit or key rejection gets its matching kind; an unknown error is `other`.

- Descriptions and starting pictures go to the image provider, which may differ from the chat provider. The Settings card says so.

### D9. ChatGPT sign-in

Its own recorded row and hands-on test. There is no hidden switch and no fallback to a key. Shape and quality are not promised; the agent is told when the result has a different shape. The network can fail while renewing a sign-in; the message may ask the person to sign in again even when the sign-in still works.

**Condition for landing:** an image row needs a recorded real answer or official documentation. Mark known create-only rows and leave an unknown change capability unset. On the frozen commit prove the recorded connections as in SC-01. The first landing also offers the three direct key rows using the documented tests; their real trials are follow-up work. Name every connection not tried for real and every refusal tested only from documentation in the landing request. Keep the hands-on test on the exact commit and the 5 USD proof limit. The cut PR uses `Closes #2310`.

## Where the brief and the code disagree

The brief counts on parts that cannot be reused unchanged: handing the picture to the chat (D5), "Change this picture" as a pure screen change (D5), the same usage display as a chat model (D6), `read_image.go` and `WriteFile` (D4), and the ordinary web client, which stops at 120 seconds and not 600 (D7). The old fields have more readers than the "what uses this provider" list (D3).

## Consequences

- **Positive:** no new dependency and no plug-in system; a further provider is one table row; a finished picture is saved and counted even if delivery fails; a picture can be changed from the chat with parts that exist.
- **Negative:** shared places in the agent loop change (failed delivery, Stop before showing, recorder, path of an attached Library file). Each picture may also go to the chat model and use input tokens there.
- **Neutral:** the product has no spending limit, and this epic adds none.

## Accepted limits

| Limit | Why accepted |
|---|---|
| Stop or a crash before the complete answer, or an answer without a usable picture, leaves no usage entry, although the provider may charge | A record before sending would need a journal for a rare case |
| The model may ask again, for example in a continued helper; an interrupted one-time scheduled job runs again and may make the picture again | Only our code's own repeats are prevented; the scheduler works like this for every job |
| After Stop, a picture finished and saved but not already handed over stays in `images/`, not in the chat. The Stop line names the folder, not the file. At shutdown or in a crash the picture can be lost | Stop ends the turn; no journal |
| If the agent also sends the same file with `send_file`, the picture can appear twice until the chat is reopened. A file sent again in a later reply disappears after reopening | Rare, and the second part is so today for every file; the result text tells the agent that the picture is already shown |
| For a few milliseconds a half-written file is visible; a crash in that moment can leave one | Simpler than publishing in two steps, and nothing is ever replaced |
| Two names that differ only in upper and lower case, made at the same moment on a case-sensitive disk, can both exist | Very rare, and no file is lost |
| If a file was replaced under the same name, "Change this picture" uses the current file | No checksum; the user sees that name in the Library |
| A row does not show which calls reported tokens; a reported 0 looks like "not reported" | One number per model, no second counter |
| A period counts whole chats by last use; picture input slightly lowers the cache-hit percentage | This is how Usage works for all tokens |
| A saved Omnipus agent can use the tool | See D1 |
| If the limit for tool texts is set below the length of the result line, or the model has almost no room left, the line can be missing after reopening; the file is still in "images" | The normal limit is 64,000 characters; no new code path (lead, 27 Dec) |

## Risks

| Risk | Answer |
|---|---|
| ChatGPT: creating and changing measured once each; address not documented; shape and quality not followed; codes for "plan used up" and "refused" Unmeasured | D9; the agent is told the real size (Chief Architect, 27 Dec, 16:00Z) |
| Real answers from direct OpenAI, Google and MiniMax normal key are unmeasured **[U]**. Google shows no complete picture answer, and MiniMax’s normal key may differ from a plan key | Test documented forms now. Treat unknown errors as `other`; do not fetch addresses or retry. Record real results in the follow-up |
| Live and reopened chats may put several pictures of one turn into different messages | Unmeasured; one spec row compares both |
| The frame may move the reading place | One spec row measures it |

## Overlaps with other epics

The dates and contents come from the plan, not from reading those branches.

| Epic | Lands | Shared area | Order |
|---|---|---|---|
| #2305 Fewer permission questions | Sat 2 Jan | `auto_approve.go`, possibly `defaults.go` and `seed.go`; its spec is on `teama/2305-spec` | Either order; whoever lands second takes the other in. One line `create_image: AutoRuns`, because a tool missing from the table asks. If #2305 turns that default around first, the line goes |
| #1604 Clear errors | Tue 29 Dec | Chat error lines | #1604 first; we use its parts |
| #2162 Model choice per chat | Tue 29 Dec | Agent loop | #2162 first; we merge on top |
| #2388 Starting visibility | open | `tool_visibility.go`, one line | Either; whoever is second removes our line |

## Files (input for the parallel map)

The Chief Architect's map (`decisions/2026-12-27-ca-2310-parallel-map.md`) decides the order and the owners: step 0 contracts and types, then lane A make, save, show, stop; lane B setting and counting; lane C providers; lane D screens.

| Side | Files |
|---|---|
| Contracts | `contracts/openapi.yaml`, `asyncapi.yaml` (`image_failed` inline and in the result union, `CreateImageResult` inline, text of `MediaFrame`); schemas: new `ImageModel.yaml`, `ImageModelUpdateRequest.yaml`, `ImageModelList.yaml`; `ModelTokens.yaml`, `MediaFrame.yaml`, `ToolCall.yaml`, `ErrorResponse.yaml`; all generated files, `pkg/gateway/inboundschemas/` |
| Calling | new `pkg/providers/images/` (`images.go`, `images_api.go`, `rows.go`, `chatgpt.go`, `google.go`) |
| Tool (`pkg/tools`) | new `create_image.go`; `send_file.go`, `send_file_answer.go`, `read_image.go`, `resolvepath.go`, `result.go`, `auto_approve.go`, `general_builtin_catalog.go` |
| Loop (`pkg/agent`) | `loop_wire.go`, `loop_run_turn_tools.go`, `hooks.go`, `loop_media.go`, one new small file for the recorder; check only: `session_end.go`, `upload_workpath.go` |
| Record (`pkg/session`) | `daypartition.go`, `entry_stats.go`, `usage.go`, `transcript_effects.go`, `chat_history_reduce.go`, `chat_history_build.go`; check only: `unified.go`, `unified_stats_flush.go`, `unified_meta_files.go` |
| Gateway (`pkg/gateway`) | `rest.go`, new `rest_image_model.go`, `rest_default_model.go`, `rest_config.go`, `provider_dependents.go`, `rest_providers_delete.go`, `rest_stats.go`, `webchat_channel.go`, `replay.go`, `history_page_media.go`; check only: `central_builtin_registry.go`, `rest_sessions.go`, `history_page_prepare.go`, `tool_result_store.go` |
| Setting and permission | `pkg/config/config.go`, `defaults.go`, `tool_visibility.go`; `pkg/coreagent/seed.go`, `role_policies_adr090.go`; `pkg/sysagent/tools/config.go`, `provider.go`, `diag.go` |
| Guard, old-field tests | `scripts/check-no-handwritten-wire-types.sh` (failure register); `provider_dependents_test.go`, `deps_restore_test.go` |
| Screens: settings, usage | new `src/components/settings/ImageModelCard.tsx`; `ProvidersSection.tsx`, `savePlanner.ts`, `RemoveProviderDialog.tsx`, `src/lib/api/providers.ts`, `UsageScreen.tsx` |
| Screens: chat | new `src/components/chat/tools/CreateImageToolUI.tsx`; `OmnipusRuntimeProvider.tsx`, `HistoricalToolCallBlock.tsx`, `toolResultSentinels.ts`, `GenericToolCall.tsx`, `ToolCallBadge.tsx`, `ChatScreen.tsx`, `toolVisibility.ts`, `AssistantMediaList.tsx`, `AssistantMediaItem.tsx`, `MediaLightbox.tsx`, `image-lightbox.tsx`, `src/store/ui.ts`, `previewGroups.ts`, `media-frames.ts` |
| Screens: change link | `src/lib/library-attachment.ts`, `ComposerMediaLibrary.tsx` |

## User documentation to change

| Page under `docs/` | What |
|---|---|
| `providers-and-models.md` | Choosing an image model; what each connection supports; the three direct key rows follow official documentation and have not been tried with real accounts |
| `settings.md` | The new card and its states, including saved but not in use; pictures in Usage, "tokens not reported" and dashes on the token cards |
| `tools.md`, `reference/built-in-tools.md` | The tool, its permission, and that unattended and scheduled agents can also make pictures without a question |
| `using-omnipus-ui.md` | Waiting frame, small row, "Change this picture"; group chats show an ordinary attachment, with no waiting frame or change link |
| `library.md` | The `images` folder; the agent is told the path of an attached Library file |
| `connectors.md` and the pages for LINE, WeCom, DingTalk, Google Chat, IRC, WhatsApp and Feishu | What arrives there |
| `security.md` | What is sent to the image provider |
| `operations/configuration.md`, `operations/observability.md` | New key, removed keys; how pictures and tokens are counted |
| `troubleshooting.md` | The error texts; charged but not saved; restart and one-time jobs |
