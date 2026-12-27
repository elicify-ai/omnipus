# ADR-20261227 — Create and change images

Author: architect, Claude Opus 5.6

- **Status:** Proposed
- **Date:** 2026-12-27, corrected the same day after attack round 1
- **Epic:** [#2310](https://github.com/elicify-ai/omnipus/issues/2310), lane Feature
- **Code read at:** `100c0e569` (release tip). Read only: nothing was built or run.
- **Certainty:** statements about today's code with a `file::symbol` are **Verified** by reading. Decisions are not built yet. Anything else is marked Inferred, Unmeasured or Unknown.
- **Builds on:** "Two-layer tool-policy model" (ADR-077), "Token-Usage Tracking (tokens only, read-time aggregation)" (ADR-023), "Structured tool-failure family" (ADR-060), "Subscription login policy, provider deletion, the default model, and the provider UX at 190 providers" (ADR-068).

## Summary

One tool (`create_image`), one setting ("Image model"), two ways of calling. A picture is an ordinary file in the workspace, shown in the chat, and counted with its tokens on the Usage page. No money is shown and no price is read.

Existing code is reused, but five places need a small change: a failed delivery erases the success, the web client stops at 120 seconds, chat accounting would mix pictures with chat calls, Usage hides rows without tokens, and the agent is not told the path of a picture attached again from the chat.

## Context: already decided, not reopened

| Decision | Source |
|---|---|
| One tool, one setting, Images interface plus Google's own call, ordinary file, no automatic retry, "not in the first version" list | [Epic brief](https://github.com/elicify-ai/omnipus/issues/2310), 27 Dec 12:52Z |
| OpenRouter, OpenAI (key and ChatGPT sign-in), Google (key), MiniMax (key). Grok (#2391) and videos (#2329) are out | Founder, same epic, 13:09Z and 13:11Z |
| Content decides the file ending; one common `quality`; the auto-approve rule | [Chief Architect, 14:05Z](https://discord.com/channels/1554243476504191036/1562043990717501513/1586746894661722225) |
| No question before a picture on a fresh install | [Founder, 14:07Z](https://discord.com/channels/1554243476504191036/1586731841958969476/1586747391854247968) |
| No `size`; no warning for the old fields; "Change this picture" uses the existing attachment path; "Try again" only on the user's click | Chief Architect, 14:12Z |
| Waiting frame, "Change this picture" link, small row for two or more pictures | Founder, 14:15Z |
| Tokens only, no money. From an answer take only the picture and the input, output and total tokens if reported. Missing stays missing | Founder and Chief Architect, 14:16Z |
| Group chats show no money, and a picture does not touch the group chat cost at all. The visible cost line goes in a separate small fix | Founder, 14:19Z; Chief Architect, 14:20Z |

Measured by the lead with OpenRouter: 6 to 7 seconds and 0.6 to 1.1 MB per picture, plus 0.8 to 1.4 MB of encrypted `image_edit_details` per answer. ChatGPT sign-in pictures are **Unmeasured**.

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
- **If the user sets `ask`:** a card appears when Auto-approve is off and none when it is on. Approvals given for one set of arguments do not cover another description (`loop_policy.go::checkStandingGrant`), so "ask once per chat" does not exist. `deny` always wins.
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
- **A row holds** the provider id, complete create and change addresses, way of calling, sign-in kind, how starting pictures are sent, how `shape` and `quality` translate (to quality, resolution or pixels, or left out), and a fixed model list where there is no live one.
- **MiniMax:** the picture address stands in the row, not derived from the chat address, because that one is an Anthropic-style address. `minimax` and `minimax-coding-plan` both get a row; the two minimax.cn rows stay out.
- **Check at call time, not only in the list:** immediately before sending, the tool checks again that the row exists, the account is connected, and `api_base` is unchanged. A provider entry with its own address is refused, because its key could go to a host it was not meant for. Tests pass the address through the constructor.
- **ChatGPT** reuses the token source (`NewStoreOAuthTokenSource`), not `CodexProvider`, whose fields are private. Refreshing the token does not listen to Stop, so the tool checks for Stop again after the token is there and before sending.
- No fallback to another provider or from sign-in to a key.

### D3. The setting

**Decision.**

1. New key `agents.defaults.image_creation_model` = `{provider, model}`. Not the old name: an old file holding text there would fail to load as a pair.
2. Remove `image_model`, `image_model_fallbacks`, the variable `OMNIPUS_AGENTS_DEFAULTS_IMAGE_MODEL` and every reader, without a warning or conversion. There are no installations to carry over.
3. `GET`, `PUT` and `DELETE /api/v1/providers/image-model`; `GET /api/v1/providers/image-models`. Both words join `rest_default_model.go::isReservedProviderPathSegment`, so no provider can take these names; no migration.
4. `PUT` checks row, account, address and model under the config lock, in the same step as the write. The check uses the image rows, because the chat catalog check can refuse image models missing from a provider's own list.
5. Removing a provider clears the pair and reports the role `image`, which `ProviderDependent` already has.
6. Model list: OpenRouter live, others from the row, ChatGPT one entry "ChatGPT images". If the live list fails, the screen says so and allows a typed model id.

**States on the card:** not chosen; chosen; no longer available (provider removed, signed out, address changed, or model gone from the list). "Can create and change pictures" appears only for a model from the list. A typed id shows "not checked".

**Agent tools (parity).** An agent that holds `set_config` may do what the user can do:

| Property | User (screen, API) | Agent |
|---|---|---|
| Read the pair and the possible models | yes | `list_models` gains `image_model` and `image_models` |
| Set provider and model; clear | yes | `set_config` on the new key or on `agents.defaults`, with the same check as `PUT`; null clears it |

No seeded agent holds `set_config`, exactly as for the default chat model. Such an agent tells the user to open Settings, Providers, Image model. Test: new `TestImageModel_AgentAndRESTParity` in `pkg/sysagent/tools`.

### D4. Saving the file

**Before paying,** the tool checks everything that can fail without the provider:

| Check | Rule |
|---|---|
| Name | A file name, never a path; valid on Windows and macOS through the shared `pathsafe.SanitizeRules` |
| Folder | `images/` in the working folder (`resolvepath.go::ResolveTurnFSPolicy`); it is created and a temporary file is opened in it. If that fails, nothing is sent |
| Starting pictures | The same file rule as `send_file` (`resolveAutoCheckedPath`), read as its answer path does: the path must still lead to the same file. PNG, JPEG, WebP; at most 4 (assumption). No separate consent step: sending follows the tool's permission |

**After the answer:**

| Topic | Rule |
|---|---|
| Limits, in this order | Cap on the answer body; cap on the picture (`GetMaxMediaSize`, 20 MB by default); width and height read first, at most 16 megapixels; only then full decoding |
| Ending | From the content: PNG, JPEG, WebP. Asked for `boat.png` and a JPEG comes back: `boat.jpg`, and the result says so |
| Writing | New `PathHandle.WriteNew`: write the temporary file completely, then publish it under a name that must not exist. `os.Root.Link` refuses an existing name. Where the disk has no hard links, claim the name first and then rename onto the claimed file (Inferred; tested on all three platforms) |
| Name taken | `boat (1).png`, the Library's form and its check that ignores upper and lower case (`transfer.go::CreateUnique`) |

Existing `WriteFile` replaces files, so it cannot be used. `read_image.go::inspectionImageResult` is private and accepts PNG and JPEG only, so its check is moved out and shared.

**A chat outside a workspace** saves in the agent's own folder. The picture shows in the chat but is not in a Library; the result says so.

### D5. Showing it

**Decision.** Reuse the path of `send_file` (`ToolResult.Media`); its store-and-pin part becomes a shared helper. The picture also goes to the chat model as today (`loop_media.go::attachToolResultMedia`), when that model can read pictures and it fits. Reason: the agent can check and describe what it made, and a second rule for one tool would cost more than it saves. The result text always names the file path, and says the picture is already shown.

**Saved and delivered are two facts.** Today a failed `SendMedia` replaces the whole result with "failed to deliver attachment", so the model would think nothing was made and may pay again. A new internal flag on `ToolResult` keeps the success and adds "saved as …, but could not be sent to this chat".

| Chat | What the code does |
|---|---|
| Web chat, Telegram, Matrix, QQ, Weixin, Feishu (64-bit) | Picture |
| WeCom | Picture if its format and size fit (2 MB), otherwise a file. If the upload fails it sends **only a placeholder text** and reports success |
| Discord, Slack | File upload; shown inline by the app (Inferred) |
| LINE | **Only the text** `[image: name]`, reported as success |
| DingTalk, Google Chat, IRC, WhatsApp, Feishu (32-bit) | Cannot send media: error |
| A chat app feeding an agent's Main conversation | Not sent out on purpose (`connector_egress.go::mainConnectorTurn`); the agent attaches it with `answer_request`, and the result says so |

For LINE and WeCom the result says "saved" and never claims that the picture arrived. Two real chat apps are tested.

**What the web chat needs, and which existing field carries it** (live and after reopening):

| On screen | Carrier |
|---|---|
| Waiting frame in the right shape | `shape` in the tool call's parameters; absent means square. The frame keeps its height and the picture fits into it |
| Running, finished, stopped | The tool call's status |
| "This is a created picture" | `MediaFrame.tool_call_id`, today only sent for page thumbnails, now also for `create_image`, live and in replay. Its contract text changes |
| Small row | Two or more created pictures in one reply; one picture is shown large |
| Error line and its link | A new member `image_failed` of the structured failure family, with a fixed `kind` and a sentence. Live and replay already read that family (`parseStructuredToolFailure`, `applyPersistedFailureReason`) |

- **Trap:** `media-identity.ts::mediaDedupKey` includes the tool call id. If the agent then calls `send_file` for the same file, the picture would appear twice. The id may count in that key only for page thumbnails.
- **No seconds counter:** no counter was found in the running tool line, so "0:12" is left out, as the Chief Architect decided.
- Existing buttons, picture viewer and keyboard handling are reused; the accessibility rows are in the spec.

**"Change this picture"** adds the picture to the message box with `addLibraryAttachment`. No new kind of attachment:

1. The chat address `/api/v1/media/<id>` is the stored reference `media://<id>` one to one, so a small helper turns it back. Sending accepts such a reference today (`websocket_chat.go::collectAcceptedMedia`), and it stays valid because `send_file` pins it.
2. **Missing today:** the agent would get the picture but not its path (`loop_media.go::buildUploadAnnouncement` returns nothing for such a reference), and `images` needs a path. So for a user's attachment that lies in the current workspace, the server adds its workspace path to the message.
3. The link appears only when the picture has a Library location (`library_ref`). In a chat without a workspace it is left out.

### D6. Counting pictures and tokens

`prompt_cache_accounting.go::accountProviderCall` must not be used: it changes the chat model's last use and group chat cost.

**Decision.**

- **One entry per picture call,** of a new type `image_call`, in the existing chat record: provider, image model, reported token numbers. No text, no price, no billing class. The loop gives the tool a recorder; it writes the entry directly with `AppendTranscriptStrict` when the provider answers with a valid picture. The entry is not a chat message: replay, history pages and the text sent to the model leave it out, and the message count does not rise.
- **Contract:** `ModelTokens` gains an optional number `pictures`. `total` stays required. Pictures above 0 and total 0 means "tokens not reported". If a provider reports input or output but no total, `total` is the sum of what it did report.
- **No silent mixing:** in `by_model`, pictures get their own key, built by one function as `provider: model`, for example `openrouter: openai/gpt-image-2.6-flare`. Today's keys are bare model ids (`entry_stats.go`), so the same model used for chat, or through two providers, would otherwise merge. `by_provider` gets the tokens only.
- **Picture tokens count in the page totals.** `usage.go::AggregateUsage` calculates the "(unknown)" rest as total minus the model rows; leaving pictures out of one side would make that number wrong.
- **Usage page:** a table "Image model, Pictures, Tokens"; rows with `pictures` above 0 go there and not into the chat model list. Today the page drops rows without tokens and shows itself as empty when the total is 0 (`UsageScreen.tsx`); both conditions change.
- **Agent parity:** `get_usage` (`diag.go`) returns the same `pictures` number.
- **Group chats:** not touched.

### D7. Time, Stop, no repeat by our code

- **Own web client with 660 seconds.** `common.NewHTTPClient` stops at 120 seconds. The turn and the tool runner have no limit of their own, and the gateway's 30-second write limit concerns web requests only. "Typing" in chat apps ends after 5 minutes; accepted.
- **Stop before the answer** ends the request, after up to about 3 seconds (`cancel.go`). The tool call is saved as cancelled, so the chat shows "Stopped. The picture may still be charged." live and later.
- **Stop after a valid picture has arrived:** checking, saving and the usage entry finish anyway, on a context that Stop does not cancel. The turn still ends, so that picture is not shown in the chat; it is in `images/`.
- **No repeat by our code.** The tool uses neither the model fallback chain nor the OpenAI library. Go's client may repeat a request on a dead connection and follows 307 and 308 by sending the body again. So: a fresh connection per call, `GetBody` unset, redirects refused, and no `Idempotency-Key`, because Go reads that header as permission to repeat. A test counts requests at the server for a dropped connection, a timeout, 429, 500 and 307.
- **Text after a timeout:** "The picture may already be charged. Do not try again unless the user asks." "Try again" on screen works only on the user's click.
- **Restart:** no tool call is run again by itself. `session_recovery.go::RecoverOrphanedToolCalls` marks it and removes it from what the model sees. A delegated helper is continued automatically, though (`boot_helper_resume.go::resumeRestartHelper`), so its model may ask again: see "Accepted limits".

### D8. Trust boundary

- Decode only the picture and the three token numbers; drop everything else at once, unknown fields included. Token numbers must be whole, 0 or more, otherwise they count as not reported. Test: a large extra field appears in no history, log or model call.
- **A web address instead of data** is refused and never fetched. That OpenAI, MiniMax and ChatGPT always return data is Unmeasured; one that does not needs a new decision.
- `common.GuardTransport` applies on the hosted edition.
- **Error kinds:** no model chosen, sign in again, out of credit, plan used up, too many requests, refused by content rules, connection dropped, timed out, provider error, not a picture, could not be saved. The log gets only the kind and the status number. The provider's own text goes nowhere.
- Descriptions and starting pictures go to the image provider, which may differ from the chat provider. The Settings card says so.

### D9. ChatGPT sign-in

Its own row and its own test. If the lead's measurement fails, or it cannot create **and** change, the lead asks the founder. Leaving it out is his decision, because he named it for the first version. No hidden switch and no fallback to the key.

**Condition for landing:** a real create and a real change on each of the five connections, and the hands-on test on the exact commit. The founder's limit for all proof is 5 USD; it is tracked in the proof file, not in the product.

## Where the brief and the code disagree

1. **"The tool also hands the picture to the chat":** not in a Main conversation fed by a chat app, not on LINE, and four chat apps cannot send media (D5).
2. **Delivery cannot be reused unchanged:** a failure erases the success (D5).
3. **"Change this picture" is not only a screen change:** the agent needs the path (D5).
4. **"Same display as a chat model":** chat accounting cannot be reused, and Usage hides rows without tokens (D6).
5. **`read_image.go` and `WriteFile` cannot be reused unchanged** (D4).
6. **More than the "what uses this provider" list reads the old fields:** provider removal, a variable and tests do too (D3).
7. **The ordinary web client stops at 120 seconds,** not 600 (D7).

## Consequences

**Positive:** no new dependency and no plug-in system; a further provider is one table row; a finished picture is saved and counted even if delivery fails; a picture can be changed from the chat with parts that exist.

**Negative:** shared places in the agent loop change (failed delivery, recorder, path of a user's attachment). Each picture may also go to the chat model and use input tokens there.

**Neutral:** the product has no spending limit, and this epic adds none.

## Accepted limits

| Limit | Why accepted |
|---|---|
| A crash or Stop before the answer, or an answer without a usable picture, leaves no usage entry, although the provider may charge | A record before sending would need a journal for a rare case; the page counts pictures, and there is none |
| The model may call the tool again, for example a delegated helper continued after a restart | Only our code's own repeats are prevented; the texts tell the model not to repeat |
| After Stop, a finished picture is in `images/` but not in the chat | Stop ends the turn; the file is not lost |
| If only some calls report tokens, the row shows the reported sum; a reported 0 looks like "not reported" | One number per model, no second counter |
| A period counts whole chats by last use | This is how Usage works for all tokens today |
| Picture input tokens slightly lower the cache-hit percentage | Same totals for everything |
| A saved Omnipus agent can use the tool | See D1 |

## Risks

| Risk | Answer |
|---|---|
| ChatGPT pictures Unmeasured, address not documented | D9 |
| OpenAI, Google and MiniMax answers Unmeasured, including which token numbers they report | Build against recorded answers; no landing without real calls |
| Live and reopened chats may group several pictures differently | Unmeasured; one spec row compares both |
| The frame may move the reading place | One spec row measures it |

## Overlaps with other epics

The dates and contents come from the plan, not from reading those branches.

| Epic | Lands | Shared area | Order |
|---|---|---|---|
| #2305 Fewer permission questions | Sat 2 Jan | `auto_approve.go`, possibly `defaults.go` and `seed.go`; its spec is on `teama/2305-spec` | #2305 first; we add one entry on top |
| #1604 Clear errors | Tue 29 Dec | Chat error lines | #1604 first; we use its parts |
| #2162 Model choice per chat | Tue 29 Dec | Agent loop | #2162 first; we merge on top |
| #2388 Starting visibility | open | `tool_visibility.go`, one line | Either; whoever is second removes our line |

## Files per building step (input for the parallel map)

**Step 1: tool, setting, saving, showing, counting, OpenRouter.** Contracts first, one owner.

| Side | Files |
|---|---|
| Contracts | `contracts/openapi.yaml`, `asyncapi.yaml` (`image_failed`, text of `MediaFrame`); schemas: new `ImageModel.yaml`, `ImageModelUpdateRequest.yaml`, `ImageModelList.yaml`; `ModelTokens.yaml`, `MediaFrame.yaml`; all generated files, `pkg/gateway/inboundschemas/` |
| Calling | new `pkg/providers/images/` (`images.go`, `images_api.go`, `rows.go`) |
| Tool (`pkg/tools`) | new `create_image.go`; `send_file.go`, `send_file_answer.go`, `read_image.go`, `resolvepath.go`, `result.go`, `auto_approve.go`, `general_builtin_catalog.go` |
| Loop (`pkg/agent`) | `loop_wire.go`, `loop_run_turn_tools.go`, `loop_media.go`, one new small file for the recorder |
| Record (`pkg/session`) | `daypartition.go`, `entry_stats.go`, `usage.go`, `chat_history_reduce.go`, `chat_history_build.go`; check only: `unified.go`, `unified_stats_flush.go`, `unified_meta_files.go` |
| Gateway (`pkg/gateway`) | `rest.go`, new `rest_image_model.go`, `rest_default_model.go`, `provider_dependents.go`, `rest_providers_delete.go`, `rest_stats.go`, `webchat_channel.go`, `replay.go`; check only: `rest_sessions.go`, `history_page_prepare.go`, `tool_result_store.go` |
| Setting and permission | `pkg/config/config.go`, `defaults.go`, `tool_visibility.go`; `pkg/coreagent/seed.go`, `role_policies_adr090.go`; `pkg/sysagent/tools/config.go`, `provider.go`, `diag.go` |
| Old-field tests | `provider_dependents_test.go`, `deps_restore_test.go` |
| Screens: settings, usage | new `src/components/settings/ImageModelCard.tsx`; `ProvidersSection.tsx`, `savePlanner.ts`, `RemoveProviderDialog.tsx`, `src/lib/api/providers.ts`, `UsageScreen.tsx` |
| Screens: chat | new `src/components/chat/tools/CreateImageToolUI.tsx`; `OmnipusRuntimeProvider.tsx`, `HistoricalToolCallBlock.tsx`, `ToolCallBadge.tsx`, `ChatScreen.tsx`, `toolVisibility.ts`, `AssistantMediaList.tsx`, `AssistantMediaItem.tsx`, `previewGroups.ts`, `media-identity.ts`, `media-frames.ts` |
| Screens: change link | `src/lib/library-attachment.ts`, `ComposerMediaLibrary.tsx` |

**Step 2: OpenAI key, MiniMax, ChatGPT sign-in.** `rows.go`, `images_api.go`, new `chatgpt.go`, their tests. No screen files.

**Step 3: Google.** New `google.go`, one row in `rows.go`, tests. No screen files.

`rows.go` is the only production file shared by steps 2 and 3; give it one owner.

## User documentation to change

| Page under `docs/` | What |
|---|---|
| `providers-and-models.md` | Choosing an image model; what each connection supports |
| `settings.md` | The new card and its states; the picture table under Usage |
| `tools.md`, `reference/built-in-tools.md` | The tool, its permission, and that unattended and scheduled agents can also make pictures without a question |
| `using-omnipus-ui.md` | Waiting frame, small row, "Change this picture" |
| `library.md` | The `images` folder |
| `connectors.md` and the pages for LINE, WeCom, DingTalk, Google Chat, IRC, WhatsApp and Feishu | What arrives there |
| `security.md` | What is sent to the image provider |
| `operations/configuration.md`, `operations/observability.md` | New key, removed keys; how pictures and tokens are counted |
| `troubleshooting.md` | The error texts |
