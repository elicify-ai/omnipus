Status: In review

ADR: [ADR-20261227 — Create and change images](../architecture/ADR-20261227-create-and-change-images.md)

Author: architect, Claude Opus 5.6

# Feature Specification: Create and change images

**Created**: 2026-12-27
**Input**: founder answers and Chief Architect rulings of 27 Dec 2026 (listed in the ADR, "Context: already decided"); the agreed wireframe "Pictures in Omnipus: screens"
**Epic**: [#2310](https://github.com/elicify-ai/omnipus/issues/2310)
**Parallel map**: Chief Architect, 27 Dec 2026, step 0 and lanes A to D (see "Building order")
**Riders**: none named in the parallel map
**Agent tool field table**: see "Agent parity" below

The ADR holds the design and its reasons. This spec says what must be true and how it is proven. "ADR D5" means decision D5 there.

**Certainty.** OpenRouter answers were measured (ADR, "Context"). Everything about answers from **OpenAI, Google, MiniMax and ChatGPT pictures is Unmeasured** and marked **[U]**. Tests for those rows are written against recorded answers from one real call, never against an invented shape.

---

## Overview

A person picks one image model in Settings. From then on, any agent can make a picture or change one when asked in normal words. The picture appears in the chat, is an ordinary file in the Library, and can be changed again with one click. The Usage page counts pictures and, where the provider reports them, tokens. No money is shown.

It is for people without technical knowledge: ask, get a picture, ask for a change.

## Existing Codebase Context

There is no GitNexus index in this worktree, so the impact was read from the code (ADR, both attack rounds), not computed: **Inferred**. Each developer runs `impact` before the first edit of a symbol below and reports HIGH or CRITICAL.

| Symbol | Role | Expected risk |
|---|---|---|
| `pkg/agent/loop_run_turn_tools.go::deliverToolOutput`, `::guardAndDispatch` | Changed: a failed delivery keeps the success; nothing is shown after Stop | High: every tool with media |
| `pkg/gateway/websocket_forward_hub.go::hubToolExecEnd`, `pkg/agent/started_tool_outcome.go::cancel`, `::complete`, `pkg/gateway/replay.go::buildResultFrame` | Changed: a success sends only text today, and a stopped call is closed without a result; both must carry `CreateImageResult` | High: every tool result |
| `pkg/agent/loop_media.go::buildUploadAnnouncement` | Changed: path of an attached Library file | High: every message with a file |
| `pkg/session/transcript_effects.go::readTranscriptEffective`, `chat_history_reduce.go::historyReduceArchive`, `chat_history_build.go::PrepareChatHistoryIndex` | Changed: leave `image_call` out | High: every chat history |
| `pkg/session/entry_stats.go::accumulateEntryStats`, `usage.go::AggregateUsage` | Changed: count pictures | Medium |
| `pkg/tools/send_file.go::Execute` | Its store-and-pin part becomes a shared helper | Medium |
| `src/lib/library-attachment.ts::addLibraryAttachment` | Reused as it is | Low |

Files and owners: "Building order" below.

---

## Contract Changes

Step 0, one owner, one commit, before any other code. The Chief Architect sees the difference before anybody builds on it.

| Schema | New / changed | File | Carries (required unless it says otherwise) |
|---|---|---|---|
| `ImageModel` | new | `contracts/components/schemas/ImageModel.yaml` | `provider`, `model`, `state` (`ready`, `unavailable`), and only with `unavailable` a `reason` (`provider_missing`, `not_connected`, `address_changed`). It holds no "checked" mark: the screen compares with the list |
| `ImageModelUpdateRequest` | new | `…/ImageModelUpdateRequest.yaml` | `provider`, `model`, both required and not empty; nothing else |
| `ImageModelList` | new | `…/ImageModelList.yaml` | `groups`, may be empty. Each: provider id, provider name, `list_failed` (yes or no), `models` (may be empty). Each model: id, name, optional `can_change`. **Absent means unknown, never "no"** |
| `ModelTokens` | changed | `…/ModelTokens.yaml` | Optional whole number `pictures`, 0 or more. `total` stays required; its description changes: with pictures it is the provider's own total and need not be the sum of the parts (dataset "Tokens", rows 3, 4 and 6) |
| `MediaFrame` | text only, **both places** | `…/MediaFrame.yaml` and inline in `contracts/asyncapi.yaml` | `tool_call_id` is also present on created pictures |
| `ImageFailed` | new | inline in `contracts/asyncapi.yaml` (ADR-060, D4) | `error` = `image_failed`, `kind`, `reason`, `message`, `tool`; all required, nothing else allowed |
| `CreateImageResult` | new | inline in `contracts/asyncapi.yaml`, not in the result union, like `BashSessionResult` | `path`, `shown` (yes or no). Optional: `library_ref` if there is one; `saved_as` (`PNG`, `JPEG`, `WebP`), the real type, only if it differs from the asked one |
| Routes | new | `contracts/openapi.yaml` | The four of "API and Data", with every status and `ErrorResponse` |
| Generated | regenerated in the same commit | `pkg/api/generated/`, `src/lib/api/generated/`, `pkg/gateway/inboundschemas/` | `scripts/gen-contracts.sh`, then `make verify-contracts` |

`kind` is one of `not_set_up`, `sign_in_again`, `no_credit`, `plan_used_up`, `refused`, `connection_dropped`, `other`. `reason` is the sentence for the person. `message` is the instruction for the agent, as in `PermissionDenied`. "Do not try again" stands only in `message`.

**How `CreateImageResult` travels.** The tool hands it over in a field of its own, separate from the text the model reads, because the loop adds notes to that text. Live it is the `result` of the tool call's message. In the saved call it stands under its own key, next to `media` and `text`, and reconnect, reopening and older pages send the same object. It holds no ready-made sentence: the app writes the lines.

- `shown` = yes: published without an error for the chat that was addressed, also with no tab open. It does not mean that somebody saw it. Always no for LINE, WeCom, apps without media and a Main conversation fed by an app: there it did not arrive, or nobody can tell.
- If publishing failed, or the call was stopped before it, the saved call holds **no** `media`. Otherwise the picture would come back after reopening.
- Finished before Stop has no field: the call's status is `cancelled` and the result has a `path`.

## API and Data

| Route | Answers |
|---|---|
| `GET /api/v1/providers/image-model` | 200 `ImageModel`; 404 `{"error":"no image model"}` when none is chosen |
| `PUT` same address | 200 `ImageModel`; 400 with `field` (texts under "Machine-Verifiable Constraints"); 500 if it was saved but reloading failed, as for the default model |
| `DELETE` same address | 204, also when none was chosen; 500 as above |
| `GET /api/v1/providers/image-models` | 200 `ImageModelList`; a failed live list is `list_failed` in its group, not an error |

All four have the same access rules as `/api/v1/providers/default-model`: 401 without sign-in, 503 under dev-mode bypass, both before any provider is asked or anything is changed. The general `PUT /api/v1/config` can also write the pair and uses the same check. A change writes an audit event like the default model does. It counts from the next picture on.

**Stored:** the pair `agents.defaults.image_creation_model`; the picture file; one `image_call` entry per picture call (provider, model, reported token numbers). Never stored in a chat: price, provider error text, unknown answer fields.

### Agent parity: who can set and read what

| Object and property | User | Agent | If different, why |
|---|---|---|---|
| Image model: provider, model | Settings card, `PUT` | `set_config` on the pair, on one field, or on `agents.defaults` | Same check. Needs `set_config`, which no seeded agent holds, as for the default chat model. A person grants it on the agent's **Tools** tab (`PUT /api/v1/agents/{id}/tools`); an agent can't grant it to a new agent |
| Image model: clear | Settings card, "Remove", `DELETE` | `set_config` with null on the pair | Same |
| Image model: read, with its state | Settings card, `GET` | `list_models`, field `image_model` | Same |
| Possible models | Picker, `GET …/image-models` | `list_models`, field `image_models` | Same |
| Pictures and tokens per model | Usage page | `get_usage`, field `pictures`, for every grouping | Usage shows them per model; `get_usage` also per agent and per chat, as the sum of the models |

Parity test: `TestImageModel_AgentAndRESTParity` (T-15). Both tool descriptions change in the same commit.

---

## User Stories & Acceptance Criteria

### User Story 1 — Make a picture (Priority: P0)

A person asks for a picture in normal words and gets it in the chat (wireframe part 1).

**Why this priority**: it is the feature. **Independent Test**: one connection, one chat, one picture.

1. **Given** an image model is chosen, **When** the agent starts a picture, **Then** a frame in the asked shape shows "Making the picture…".
2. **Given** the frame is on screen, **When** the picture arrives, **Then** it fills the same space, with its file name and the links "Open in Library" and "Change this picture", and what the person was reading does not move.
3. **Given** a fresh installation, **When** an agent makes a picture, **Then** nobody is asked for permission.
4. **Given** a phone, **When** the picture is shown, **Then** it fits the screen and every link can be tapped.
5. **Given** only a keyboard, **When** the person tabs through the reply, **Then** picture and links can be reached and used.
6. **Given** a finished picture, **When** the chat is reopened or the connection comes back, **Then** it looks the same.

### User Story 2 — Change a picture (Priority: P0)

A person changes a created picture, a photo they sent, or one from the Library. The original always stays (wireframe part 2).

**Why this priority**: named in the goal of the epic. **Independent Test**: change one existing file.

1. **Given** a created picture, **When** the person selects "Change this picture", **Then** it is attached to the message box, text already typed stays, and typing can start at once.
2. **Given** the attached picture, **When** the person sends "Make the boat blue", **Then** a new file appears and the original file is unchanged.
3. **Given** a photo sent by the person or picked from the Library, **When** they ask for a change, **Then** it works the same way.
4. **Given** an attached Library file, picture or PDF, **When** the message is sent, **Then** the agent knows its real path; if the file can no longer be used, the agent is told to ask for it again.
5. **Given** a document preview, a browser screenshot, or a picture outside a Library, **When** it is shown, **Then** there is no "Change this picture" link, also after reopening.

### User Story 3 — Pictures as part of bigger work (Priority: P1)

Several pictures in one reply do not push the conversation away (wireframe part 3).

**Why this priority**: comfort, not function. **Independent Test**: a reply with two pictures.

1. **Given** a reply with two or more created pictures, **When** it is shown, **Then** they form one small row with "3 pictures" and "Open in Library"; one picture is shown large. One reply is everything between one message of the person and the next, however many bubbles it has.
2. **Given** the agent also sent the same file as an attachment, **When** the chat is reopened, **Then** the created picture is the one that remains, with its link.

### User Story 4 — Something goes wrong (Priority: P0)

One small line says what happened and what to do. A picture is never made a second time by itself (wireframe part 4).

**Why this priority**: each picture costs money. **Independent Test**: a stand-in provider that fails in each way.

1. **Given** no picture could be made, **When** the reply is shown, **Then** the matching line from "Error lines" appears, with the link its kind has.
2. **Given** the connection dropped, **When** the person selects "Try again", **Then** a normal message asks for this one picture again, with everything that was asked; without the click nothing is sent.
3. **Given** the picture is being made, **When** the person presses Stop before the complete answer is there, **Then** no file appears and the line says it may still be charged.
4. **Given** the complete answer is there, **When** the person presses Stop, **Then** the file is kept, nothing more is shown, also after reopening, and the line names the file. Pictures shown before stay, and pictures still waiting are not started.
5. **Given** the picture is saved but cannot be shown, **When** the reply ends, **Then** the line says so and leads to the Library.
6. **Given** a finished picture cannot be saved, **When** the reply ends, **Then** the line says it may be charged, and it is counted.
7. **Given** the provider sent another file type than asked, **When** the picture is shown, **Then** the line names the real file.
8. **Given** a model that is known to only create, **When** the person asks for a change, **Then** nothing is sent and the line leads to the setting; if nothing is known, the provider decides.

### User Story 5 — Choose the image model (Priority: P0)

A person picks one image model for all agents (wireframe part 5).

**Why this priority**: nothing works without it. **Independent Test**: Settings only.

1. **Given** nothing is chosen, **When** Settings, Providers opens, **Then** the card "Image model" sits right below "Default model" and says that agents can't make pictures yet.
2. **Given** connected providers, **When** the list opens, **Then** it shows only those, only models that make pictures, and one entry "ChatGPT images" for the ChatGPT sign-in.
3. **Given** a chosen model, **When** its provider is signed out or gets another address, **Then** the card says it can't be used any more; when the provider is removed, the person is warned first and the card then says "Not chosen"; when the model is only missing from the list, it says "Not checked".
4. **Given** OpenRouter's list can't be loaded, **When** the list opens, **Then** it says so and takes a typed model id for OpenRouter, shown as "Not checked".
5. **Given** a settings file from before, with the old image fields, **When** Omnipus starts, **Then** it starts normally and no image model is chosen.
6. **Given** a chosen model, **When** the person selects "Remove", **Then** the card says "Not chosen" and agents can't make pictures.
7. **Given** an agent that a person gave `set_config`, **When** it sets, reads or clears the image model, **Then** the result and the refusals are the same as on the screen.

### User Story 6 — Find and count pictures (Priority: P1)

Pictures are ordinary files and appear on the Usage page (wireframe part 6).

**Why this priority**: trust in what was used. **Independent Test**: one chat with one picture.

1. **Given** created pictures, **When** the Library opens, **Then** they are in the folder "images" and can be downloaded.
2. **Given** pictures and reported tokens, **When** Usage opens, **Then** the model's row shows both, added up over all agents.
3. **Given** a provider that reports no tokens, **When** Usage opens, **Then** the row stays and says "tokens not reported", never 0.
4. **Given** pictures were made, **When** the person looks at chats and group chats, **Then** the number of messages and the group's cost are unchanged.

### User Story 7 — Chat apps and work without a person (Priority: P1)

**Why this priority**: same tool, other places. **Independent Test**: one app that shows pictures, one that can't.

1. **Given** an app that can receive pictures, **When** the picture is ready, **Then** it is sent into the conversation.
2. **Given** an app that can't, **When** the picture is ready, **Then** the agent says it is saved and never claims that it arrived.
3. **Given** a scheduled task, **When** it makes a picture, **Then** nobody is asked and the file is saved.

### User Story 8 — Every named connection works (Priority: P0)

**Why this priority**: the founder named the connections. **Independent Test**: one connection at a time.

1. **Given** OpenRouter, OpenAI (key), OpenAI (ChatGPT sign-in), Google (key) or MiniMax (key), **When** a person creates and then changes a picture, **Then** both work with a real account.
2. **Given** a connection for which this is not proven, **When** the list opens, **Then** it is not offered.

---

## Error lines

Exact texts. `{provider}` is the provider's real name. The link depends on the kind only. Links go to Settings, Providers (`/settings?tab=providers`); "Choose an image model" also moves to the card "Image model".

| Kind | When | Text for the person | Link |
|---|---|---|---|
| `not_set_up` | No model chosen | I can't make pictures yet: no image model is chosen. | Choose an image model |
| `not_set_up` | Provider removed | I can't make pictures with {provider}: it is no longer connected. | Choose an image model |
| `not_set_up` | Own address | I can't make pictures with {provider}: it uses its own address, and pictures only work with the original one. | Choose an image model |
| `not_set_up` (kind **open until the Chief Architect objects**) | Starting picture, but the model is known to only create | {model} can only create pictures, not change them. Choose another image model. | Choose an image model |
| `sign_in_again` | ChatGPT sign-in ended | Your ChatGPT sign-in has ended, so I can't make pictures. Sign in again. | Open provider settings |
| `sign_in_again` | Key rejected | {provider} did not accept the saved key, so I can't make pictures. Enter a new key. | Open provider settings |
| `no_credit` | Out of credit | {provider} says your account is out of credit. Top it up, or choose another image model. | Choose an image model |
| `plan_used_up` | ChatGPT plan | Your ChatGPT plan has no pictures left for now. Wait, or choose another image model. | Choose an image model |
| `refused` | Content rules | {provider} declined this picture because of its content rules. Describe it differently and ask again. | none |
| `connection_dropped` | Not reached, and it is certain that nothing was sent | I can't reach {provider}, so no picture was made. Check your network or proxy. | Try again |
| `connection_dropped` | Dropped while or after sending, unclear whether it was sent, or the answer is cut off | The connection to {provider} dropped while the picture was being made. It may have been charged, so I didn't try again. | Try again |
| `connection_dropped` | Timeout | {provider} did not answer within 11 minutes. The picture may have been charged, so I didn't try again. | Try again |
| `other` | Too many requests | {provider} is getting too many requests right now. Wait a moment, then ask again. | none |
| `other` | Provider error | {provider} answered with an error. The picture may have been charged, so I didn't try again. | none |
| `other` | Complete answer, but no usable picture | {provider} did not send a usable picture. It may have been charged, so I didn't try again. | none |
| `other` | Folder check failed | I can't save files in this folder, so I didn't ask for a picture. Check that the folder can be written to. | none |
| `other` | Starting picture | I can't use {file} as a starting picture: {reason}. | none |
| `other` | Not saved | The picture was made and may be charged, but I couldn't save it. | none |

**Charged or not.** "No picture was made" needs proof that nothing was sent: the address was not found or the connection was never opened. In every unclear case the text says "may have been charged".

`{reason}` is one of: "the file can't be opened", "it is not a PNG, JPEG or WebP picture", "it is larger than {limit}", "all starting pictures together are larger than 40 MB", "at most 4 are possible". A path the agent may not read gives the existing `permission_denied`, as for `send_file`.

**Lines that are not failures** (small grey line, no `image_failed`):

| When | Text | Link |
|---|---|---|
| Stop before the complete answer | Stopped. The picture may still be charged. | none |
| Stop after it, file saved | Stopped. The picture was already finished and is saved as {path}. | none |
| `shown` is no and this chat shows no picture of the call | The picture is ready, but I could not show it here. It is saved as {file}. | Open in Library, if it is in one |
| Other file type | The provider sent a {type}, so I saved it as {file}. | none |

**For the agent** (`message`): after sending, "The picture may already be charged. Do not try again unless the user asks." Before sending, "No picture was requested. Tell the user what to do." For `not_set_up` it adds "Settings, Providers, Image model".

**Settings card.** The first row that fits counts:

| Case | Text |
|---|---|
| No pair | Not chosen. Agents can't make pictures yet. |
| `unavailable`: signed out, own address, provider missing | Can't be used any more. Choose another image model. |
| Model not in the loaded list, or the list could not be loaded | Not checked |
| In the list, `can_change` yes | Can create and change pictures |
| In the list, `can_change` no or absent | Can create pictures |

Always: "Your descriptions and starting pictures are sent to this provider." List failure, inside the OpenRouter group: "Could not load OpenRouter's list. Enter a model id instead." A chosen model has the actions "Change" and "Remove".

---

## UI Screens and States

| Screen | Loading | Empty | Error | Partial | Success |
|---|---|---|---|---|---|
| Created picture in the chat | Frame with picture sign and "Making the picture…" | – | Frame goes, one error line stays | "Saved, not shown" line | Picture, file name, links |
| Row of pictures | A frame per running picture | – | Finished pictures stay; the error line stands below the row | – | Thumbnails, "{n} pictures", "Open in Library" |
| Card "Image model" | Same as "Default model" | "Not chosen. Agents can't make pictures yet." and "Choose" | "Can't be used any more. Choose another image model." | "Not checked" | Provider, model, "Change", "Remove", and what it can do |
| List of models | Same as the default model's list | No usable connection: the card says to connect a provider first | "Could not load OpenRouter's list. Enter a model id instead." with a text field in that group only; the provider is fixed to OpenRouter | Other connections stay selectable | Groups per connection |
| Usage, list of models | As today | Empty only if there are neither tokens nor pictures | As today | "tokens not reported" | Tokens and "3 pictures" |

**Sizes.** The longer side of the frame is 300 px: square 300 × 300, landscape 300 × 200, portrait 200 × 300, and never wider than the message. The picture fits inside without being cut. Thumbnails in a row are 92 × 92 px and the row wraps.

## User Journey

1. Settings, Providers, card "Image model", choose one (US-5).
2. In a chat: "Make a picture of a small red boat at sunrise" (US-1).
3. "Change this picture", type "Make the boat blue", send (US-2).
4. Open the Library, folder "images", download (US-6).
5. Usage shows two pictures (US-6). If something fails, one line says what to do (US-4).

## Accessibility and Keyboard

- Order with Tab: picture, "Open in Library", "Change this picture". Enter opens or activates; Escape closes the enlarged picture and returns to it.
- The picture's text alternative is its file name. The frame is announced once, as "Making the picture"; its end is announced once. No counter.
- After "Change this picture" the focus is in the message box. Selecting it twice attaches the file once.
- In the row, each thumbnail is a button of its own with its file name. If the focus is on a picture when the row forms, it stays on that picture; if a frame fails, the focus goes to its error line's link, or to the next picture. It never falls back to the page.
- Error links, the model list, its text field and "Remove" work with Tab and Enter.
- On touch screens every link and thumbnail has the touch area the design system asks for. At 360 px width and at 200 % zoom nothing is cut off and nothing scrolls sideways.

## Design-System Components

No new catalogued component. The card and its list reuse what `DefaultModelCard.tsx` uses (`Card`, `Button`, `ModelSelector`), fed with the image groups. `ModelSelector` takes free text only for an empty list and then gives no provider, so the text field for OpenRouter is a small one of the card itself. The picture, viewer, copy, share and download are the existing ones of `AssistantMediaItem.tsx`; error lines use the parts of #1604. `CreateImageToolUI.tsx` and `ImageModelCard.tsx` are ordinary feature components, not design-system parts.

## Security and User Promises

- **For security-lead:** tool policy and Auto-approve class (`pkg/config`, `pkg/coreagent`, `auto_approve.go`), use of stored keys and the ChatGPT sign-in, reading starting pictures and announcing paths, the new outgoing connection, and provider text in the log.
- **Promise that changes:** descriptions and starting pictures go to the image provider, which can be another one than the chat provider. The card and `docs/security.md` say so.
- **Promise that stays:** `deny` always wins; `ask` still asks when Auto-approve is off; a key only goes to the provider's original address.

---

## Behavioral Contract

Primary flows:
- When a person asks for a picture and a model is chosen, the system saves one new file in "images" and shows it in the chat.
- When starting pictures are given, the system makes a changed copy and leaves the originals as they are.
- When a picture call was answered with a valid picture, the system counts exactly one picture.

Error flows:
- When no picture could be made, the system shows one line with one of seven kinds and sends nothing more to the provider.
- When the picture is saved but cannot be shown, the system reports a success and says where the file is.

Boundary conditions:
- When Stop comes before the complete answer, nothing is saved and nothing is counted. When it comes after, the file is saved and counted but not shown. Calls still waiting are not started; the calls of one turn run one after the other today.
- When a file name is taken, the new file gets a number.

## Edge Cases

- What happens when no name is given? Expected: the name comes from the description (lower case, words joined by hyphens, at most 40 characters); without usable letters it is "picture".
- What happens when `Boat.png` exists and `boat.png` is asked for? Expected: `boat (1).png`.
- What happens when the starting picture is replaced or removed between attaching and changing? Expected: the current file under that name is used (accepted limit); if there is none, the agent asks to attach it again.
- What happens when the model answers with an address instead of a picture? Expected: "did not send a usable picture"; the address is never opened.
- What happens when the image model is changed while a picture is being made? Expected: the running one finishes with the old model.
- What happens when the agent also sends the file as an attachment? Expected: live it can appear twice (accepted limit); after reopening once, with its link.
- What happens when a picture is sent again in a later reply? Expected: after reopening the later copy is gone, as for every file today.
- What happens when a one-time scheduled job is interrupted by a restart? Expected: it runs again as today and may make the picture again (accepted limit, Chief Architect, 27 Dec).

All other accepted limits: ADR, "Accepted limits".

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not repeat a picture request by itself, switch to another provider, or go from the ChatGPT sign-in to a key, because each picture costs money the person did not agree to.
- The system must not show, store or read any price, because the founder decided so.
- The system must not replace or change an existing file.
- The system must not open an address that a provider sends.
- The system must not put the provider's own error text into the chat or give it to the model.
- The system must not claim that a picture arrived when the app only got a text.
- Not in this version: drawing on a picture, several variants per call, a gallery, a model per agent, other providers, videos, a spending limit.

### Machine-Verifiable Constraints

**Requests to the provider:** exactly 1 per tool call, whatever happens. 0 if a check before sending fails.

**Error messages of the setting:** 400 with `field`: `provider` "provider not configured", "provider cannot make pictures", "provider uses its own address"; `model` "model is required".

**Limits:**

| What | Limit |
|---|---|
| Whole picture request, the answer's content included | at most 660 s; the sign-in refresh before it is not part of it |
| Check, save and count after the answer | 10 s, no network |
| Starting pictures | At most 4; each up to `GetMaxMediaSize` (20 MB by default); together 40 MB |
| Created picture | `GetMaxMediaSize`, and at most 16 megapixels (16,777,216 pixels, so 4096 × 4096 passes) |
| Whole answer | Encoded size of the largest allowed picture plus 16 MB |
| Token number | Whole, 0 to 1,000,000,000; anything else counts as not reported |
| Provider error text in the log | 300 characters, after the existing cleaning of secrets |
| Movement of the reading place | At most 1 px, the same limit as in the chat history spec (SC-003 there) |

## Integration Boundaries

### Image providers

- **Data out**: description, starting pictures, shape, quality, model. **Data in**: the picture and up to three token numbers.
- **Contract**: one row per connection (ADR D2). OpenRouter measured; the others **[U]**.
- **On failure**: "Error lines". An error answer is read only to choose the kind and to write the log line.
- **Development**: a local stand-in server in Go tests, with answers recorded from one real call per connection. Real calls in the hands-on test.

### Chat model

- **Data out**: the tool result, and the picture if that model can read pictures. **On failure**: as today.

### Chat apps

- **Data out**: the file, through the existing sending path. **On failure**: "saved, not shown". Two real apps in the hands-on test.

---

## Ambiguity Warnings

| # | What's ambiguous | Likely assumption | Question to resolve |
|---|---|---|---|
| C-1 to C-3 | **Decided** by the Chief Architect, 27 Dec: total from two parts, repeated one-time job, `CreateImageResult` | – | Closed, see "Clarifications" |
| C-4 | Whether OpenRouter's list says that a model can also change pictures | Showing "create and change" for every model | Wording **decided** (Chief Architect, 14:52Z): without that information the card says only "Can create pictures", and a change is still sent |
| C-5 | Which status or code means "no credit", "plan used up" or "refused" at OpenAI, Google, MiniMax and ChatGPT **[U]** | Guessing from the number alone | Each row maps only what a real or documented answer shows; the rest is `other` |
| C-6 | Kind of the "can only create" refusal | `other`, which has no link | Proposed at 14:53Z: `not_set_up`, because the link depends on the kind only. **Open until the Chief Architect objects** |

---

## BDD Scenarios

Each line names the scenario, the acceptance scenario it traces to (US-1.2 = User Story 1, Acceptance Scenario 2) and its category. "Stand-in" is a local server in the place of the provider.

### Feature: Make a picture

**S-01 Waiting frame in the asked shape** — US-1.1, Happy Path
- **Given** a chat with a chosen image model
- **When** the agent calls the tool with shape `<shape>`
- **Then** a frame of `<size>` with "Making the picture…" is on screen until the call ends

| shape | size |
|---|---|
| square, or none given | 300 × 300 px |
| landscape | 300 × 200 px |
| portrait | 200 × 300 px |

**S-02 The picture takes the frame's place and nothing moves** — US-1.2, Happy Path
- **Given** the frame is above the line the person is reading, and the person has scrolled up
- **When** the picture arrives
- **Then** the frame keeps its height and the line moves by at most 1 px
- **And** the file name, "Open in Library" and "Change this picture" are below the picture

**S-03 No question on a fresh installation** — US-1.3, Happy Path
- **Given** a new Main agent, a new Worker and Auto-approve `<auto>`
- **When** each makes a picture
- **Then** no permission card appears and the file exists (auto: on, off)

**S-04 A stricter permission counts** — US-1.3, Alternate Path
- **Given** the permission `<policy>` and Auto-approve `<auto>`
- **When** the agent calls the tool
- **Then** `<result>`

| policy | auto | result |
|---|---|---|
| ask | on | no card, picture is made |
| ask | off | card; nothing is sent before the yes |
| ask, scheduled run | off | refused, nothing is sent |
| deny | on or off | the agent does not get the tool, nothing is sent |

**S-05 Phone** — US-1.4, Happy Path
- **Given** a screen 360 px wide with touch
- **When** a created picture and a row of three are shown
- **Then** nothing scrolls sideways and every link and thumbnail has a touch area of at least 44 × 44 px

**S-06 Keyboard** — US-1.5, Happy Path
- **Given** a created picture and only a keyboard
- **When** the person presses Tab from the reply's start
- **Then** picture, "Open in Library" and "Change this picture" get the focus in this order, each works with Enter, and Escape closes the enlarged picture and returns to it

**S-07 Same after reopening** — US-1.6, Alternate Path
- **Given** a reply with one created picture, a reply with three, a failed call, and a call stopped after its picture was finished
- **When** the chat is `<way>`
- **Then** each looks the same as live (way: reconnected, reopened, reached by scrolling up through older pages)

### Feature: Change a picture

**S-08 "Change this picture" attaches the file** — US-2.1, Happy Path
- **Given** the text "for my card" is in the message box
- **When** the person selects "Change this picture"
- **Then** the file is attached once, the text is still there and the focus is in the message box

**S-09 A change makes a new file** — US-2.2, Happy Path
- **Given** `images/red-boat.png`
- **When** the agent changes it and asks for the name `red-boat.png`
- **Then** `images/red-boat (1).png` exists and the content of `red-boat.png` is the same, byte by byte

**S-10 Photo sent by the person or from the Library** — US-2.3, Alternate Path
- **Given** a starting picture of type `<type>` that was sent, or picked from the Library
- **When** the agent changes it
- **Then** the provider receives exactly its content and a new file is saved (type: PNG, JPEG, WebP)

**S-11 The agent is told the real path** — US-2.4, Happy Path
- **Given** `<file>` in the Library of this chat's workspace
- **When** the person attaches it and sends the message
- **Then** the message for the agent holds `[user uploaded: <file>]` and the agent can open that path (file: `images/boat.png`, `documents/offer.pdf`)

**S-12 A file that can't be used** — US-2.4, Error Path
- **Given** an attached Library file that is `<state>`
- **When** the message is sent
- **Then** no path is announced and the agent is told to have it attached again (state: deleted, a folder, not readable for this turn, in another workspace)

**S-13 No link where it does not belong** — US-2.5, Edge Case
- **Given** `<media>` in a chat
- **When** it is shown live and after reopening
- **Then** there is no "Change this picture" link (media: document preview pages, browser screenshot, file sent with `send_file`, created picture outside a Library)

### Feature: Several pictures

**S-14 Row or large** — US-3.1, Happy Path
- **Given** a reply with `<n>` created pictures, live and after reopening
- **When** it is shown
- **Then** `<n>` = 1 is large; 2 and 3 are one row with "{n} pictures" and "Open in Library"; a screenshot in the same reply is not counted
- **And** with the calls finished, failed, finished and text between them, there is still one row of exactly those two pictures with one error line below it, and a picture of the next reply is not in it

**S-15 Created and also sent** — US-3.2, Edge Case
- **Given** a reply in which the agent created a picture and also sent the same file
- **When** the chat is reopened
- **Then** the file is there once, as the created picture with "Change this picture"

### Feature: Something goes wrong

**S-16 One line per reason** — US-4.1, Error Path
- **Given** the stand-in or the set-up causes `<case>`
- **When** the reply ends
- **Then** the exact text and link of that row in "Error lines" appear, live and after reopening (case: every row of that table)

**S-17 The link follows the kind, not the text** — US-4.1, Edge Case
- **Given** a failure of kind `refused` whose text contains "Try again" and "Choose an image model"
- **When** it is shown
- **Then** it has no link

**S-18 "Try again" asks for this one picture** — US-4.2, Alternate Path
- **Given** a reply in which one picture was made and a second, with starting pictures, landscape, high quality and a name, was dropped
- **When** the person selects "Try again"
- **Then** one normal message goes to the chat of that failed picture: "Make this picture again:" with the second one's description and, each on its own line and only if it was given, shape, quality, name and starting paths
- **And** the usual checks of paths and files apply again; a starting picture that is gone gives its error line, never another picture
- **But** without the click nothing is sent

**S-19 No repeat by itself** — US-4.2, Error Path
- **Given** the stand-in answers with `<fault>`
- **When** the agent makes one picture
- **Then** the stand-in has counted exactly 1 request (fault: dropped before the answer, dropped in the middle, timeout, 429, 500, 307 and 308 to itself)
- **And** two calls one after the other use two different connections

**S-20 Stop before the complete answer** — US-4.3, Alternate Path
- **Given** the stand-in has sent all but the last byte
- **When** the person presses Stop
- **Then** there is no file, no counted picture, and "Stopped. The picture may still be charged."

**S-21 Stop after the complete answer** — US-4.4, Edge Case
- **Given** the complete answer was read and saving is held
- **When** the person presses Stop and saving goes on
- **Then** the file exists and one picture is counted
- **And** no picture is sent to the chat or the chat app, none appears after reconnecting or reopening, and the line is "Stopped. The picture was already finished and is saved as images/boat.png."

**S-22 Saved, not shown** — US-4.5, Error Path
- **Given** the picture is saved and showing it fails
- **When** the reply ends, and again after reopening
- **Then** the tool call is a success, "The picture is ready, but I could not show it here. It is saved as red-boat.png." appears with "Open in Library", and the agent is told that the picture exists

**S-23 Finished, not saved** — US-4.6, Error Path
- **Given** a valid picture and a disk that is full when writing
- **When** the reply ends
- **Then** the "Not saved" line appears, one picture is counted and no part of a file is left

**S-24 Other file type** — US-4.7, Alternate Path
- **Given** the name `red-boat.png` and an answer that is a JPEG
- **When** it is saved
- **Then** the file is `red-boat.jpg` and the line "The provider sent a JPEG, so I saved it as red-boat.jpg." appears

**S-25 A large extra field** — US-4.1, Edge Case
- **Given** a valid picture of 1 MB and an unknown extra field of 8 MB
- **When** the picture is made
- **Then** it succeeds and no part of the field is in the chat record, the log or a request to the chat model

**S-26 Checks before paying** — US-4.1, Error Path
- **Given** `<problem>`
- **When** the agent calls the tool
- **Then** the stand-in has counted 0 requests (problem: every row of datasets "Names" and "Starting pictures" marked refused, a folder that can't be written, no model, signed out, own address)

**S-46 A model that can only create** — US-4.8, Error Path
- **Given** a chosen model for which `can_change` is `<known>`
- **When** the agent calls the tool `<call>`
- **Then** `<result>`

| known | call | result |
|---|---|---|
| no | without a starting picture | picture is made |
| no | with a starting picture | 0 requests, nothing counted, "{model} can only create pictures, not change them. Choose another image model." |
| absent, or list not loaded in this process | with a starting picture | sent once; the provider decides |
| yes | with a starting picture | sent once |

**S-47 Stop with several pictures** — US-4.4, Edge Case
- **Given** one turn with three picture calls: the first is shown, the second is being made, the third waits
- **When** the person presses Stop
- **Then** the first stays, the second follows S-20 or S-21, and the third is never sent

### Feature: Choose the image model

**S-27 Card and choice** — US-5.1, Happy Path
- **Given** nothing is chosen
- **When** the person opens Settings, Providers, picks a model and restarts Omnipus
- **Then** the card is right below "Default model", first with "Not chosen…", then with provider and model, also after the restart

**S-28 What the list shows** — US-5.2, Happy Path
- **Given** OpenRouter and MiniMax connected, Google not connected, ChatGPT signed in, and OpenAI with an own address
- **When** the list opens
- **Then** it shows OpenRouter, MiniMax and ChatGPT with the single entry "ChatGPT images", and neither Google nor OpenAI

**S-29 No longer available** — US-5.3, Error Path
- **Given** a chosen model
- **When** its provider `<change>`
- **Then** `<card>`

| change | card |
|---|---|
| is removed | the removal dialog named the image model; the card says "Not chosen" |
| is signed out | "Can't be used any more. Choose another image model." |
| gets its own address | the same |
| no longer lists the model | "Not checked", also after a restart |

- **And** when the list or the sign-in is back, the card says again what the model can do

**S-30 OpenRouter's list fails** — US-5.4, Error Path
- **Given** the live list can't be loaded and Google is connected
- **When** the person types a model id in the OpenRouter group and saves
- **Then** provider OpenRouter and this id are saved without a call to the provider, the card says "Not checked", and Google's models can still be selected

**S-31 Old settings file** — US-5.5, Edge Case
- **Given** a file with `image_model`, `image_model_fallbacks` and the old variable set
- **When** Omnipus starts
- **Then** it starts, no image model is chosen, and all other settings are unchanged

**S-32 Same check for every writer** — US-5.7, Error Path
- **Given** `<value>` written through the screen's address, the general settings address and `set_config` (pair, one field, whole section)
- **When** it is written
- **Then** each refuses with the same text, and the stored pair is unchanged (value: unknown provider, provider without pictures, not connected, own address, empty model)

**S-33 An agent sets, reads and clears** — US-5.6, US-5.7, Alternate Path
- **Given** an agent to which a person gave `set_config` on its Tools tab, and an installation where no image model was ever chosen
- **When** it sets, reads and clears the pair through its real tools
- **Then** the screen shows the same each time, and the agent reads what the person set or removed on the screen
- **But** a new agent without that permission does not get the tool

### Feature: Find and count

**S-34 In the Library** — US-6.1, Happy Path
- **Given** a created picture in a workspace chat
- **When** the person selects "Open in Library"
- **Then** the Library opens at `images/red-boat.png` and the download has the same content

**S-35 Tokens and pictures in one row** — US-6.2, Happy Path
- **Given** agent A made 2 pictures and agent B 1 with the same model, which A also uses for chatting
- **When** Usage opens
- **Then** the model has one row with the sum of the reported tokens and "3 pictures"

**S-36 Tokens not reported** — US-6.3, Edge Case
- **Given** the answers of dataset "Tokens"
- **When** Usage opens
- **Then** the row shows the text of the dataset, and a page with only such pictures is not empty

**S-37 Nothing else counts it** — US-6.4, Edge Case
- **Given** a chat and a group chat with known message count, group cost and last-used model
- **When** a picture is made in each
- **Then** these are the same as after any other tool call, and recap, history pages and `inspect_session` show no extra entry

**S-38 The agent's usage tool** — US-6.2, Alternate Path
- **Given** the pictures of S-35
- **When** an agent asks `get_usage` by model, by agent and by chat
- **Then** `pictures` is 3 for the model, 2 and 1 for the agents, and adds up to 3 over the chats

**S-39 Counting fails** — US-6.2, Error Path
- **Given** the entry can't be written
- **When** a picture is made
- **Then** it is saved and shown as usual, and the log names the failure

### Feature: Chat apps, scheduled work, connections

**S-40 Apps that show it** — US-7.1, Happy Path
- **Given** a chat through Telegram or Discord
- **When** the picture is ready
- **Then** it is sent once as an image to that conversation

**S-41 Apps that can't** — US-7.2, Error Path
- **Given** a chat through `<app>`
- **When** the picture is ready
- **Then** the agent is told that it is saved and did not arrive or may not have arrived, never that it is shown (app: LINE, WeCom with a failed upload, IRC; Main conversation fed by an app: with the way to send it)

**S-42 Scheduled** — US-7.3, Alternate Path
- **Given** a scheduled task "make a picture of the week" and Auto-approve off
- **When** it runs with nobody present
- **Then** no question is asked and the file is in the workspace's "images"

**S-43 Create and change with every connection** — US-8.1, Happy Path
- **Given** connection `<c>` with a recorded real answer
- **When** a picture is created and then changed
- **Then** the request has the address, method, sign-in, shape, quality and starting picture that the test itself lists for this connection, and the file is valid (c: OpenRouter; OpenAI key **[U]**; ChatGPT **[U]**; Google **[U]**; `minimax` **[U]**; `minimax-coding-plan` **[U]**)

**S-44 Not proven, not offered** — US-8.2, Edge Case
- **Given** a connection without a real create and a real change of its own in the proof file (`minimax` does not prove `minimax-coding-plan`)
- **When** the list of the landing commit is read
- **Then** the connection is not in it

**S-45 Provider text only in the log** — US-4.1, Error Path
- **Given** an error answer of 5,000 characters with harmless text, the saved key within the first 300, and a second key that crosses character 300
- **When** the call fails
- **Then** the log line has at most 300 characters of it, with the harmless text and no part of a key, and neither the chat nor the chat model gets any of it

---

## Functional Requirements

**Tool and permission**
- **FR-01**: There MUST be one tool, `create_image`, with `prompt` (required), `images`, `shape`, `quality` and `name`. No shape means square, no quality means medium. An unknown value is refused before anything is sent.
- **FR-02**: The global ceiling MUST be `allow`; new Main and Worker agents and the five ordinary built-in agents get `allow`; Omnipus, Judge and PlanSupervisor get `deny`. The agent MUST see name and short description from the start of a chat.
- **FR-03**: `allow` MUST never ask, also in scheduled runs. `ask` and `deny` MUST behave as in S-04.

**Setting**
- **FR-04**: The image model MUST be one pair of provider and model for all agents, changed as in "API and Data", kept over a restart, and used from the next picture on.
- **FR-05**: Every way to write the pair MUST use the same check with the same texts and make no network call.
- **FR-06**: The old fields and the old variable MUST have no effect and MUST NOT stop the start. No code reads them.
- **FR-07**: Removing a provider MUST name the image model in the dialog and clear the pair.
- **FR-08**: The list MUST show only usable, proven connections: OpenRouter live, others fixed, ChatGPT as one entry. A failed OpenRouter list MUST allow a typed id for OpenRouter only.
- **FR-09**: The card MUST show the texts of "Settings card" by its order, and the note on what is sent to the provider. "Remove" MUST clear the pair. It MUST say "create and change" only when the list says so.
- **FR-10**: `image-model` and `image-models` MUST never be accepted as provider names.
- **FR-11**: An agent with `set_config` MUST be able to do what the table "Agent parity" says.

**Calling the provider**
- **FR-12**: Creating and changing MUST work with each offered connection.
- **FR-13**: Each row MUST translate `shape` and `quality` into the provider's own words and leave out what it does not support. MiniMax MUST always get a size.
- **FR-14**: One tool call MUST send at most one picture request: no repeat, no redirect, no `Idempotency-Key`, no other provider or key, a new connection for each call.
- **FR-15**: The whole picture request, the answer's content included, MUST take at most 660 seconds. It ends earlier with the answer, an error or Stop. No shorter limit of the ordinary web client applies.
- **FR-16**: Provider, account and address MUST be checked again right before sending; Stop MUST be checked again after a sign-in was refreshed.
- **FR-17**: Only the picture and three token numbers MUST be taken from an answer. An address instead of a picture is refused and never opened.
- **FR-18**: The provider's error text MUST go only into the log, first cleaned of secrets, then cut to 300 characters. When a connection is open and a picture request really goes out, the log MUST name the call id, connection and model, never the description.

**Saving**
- **FR-19**: Name, folder and starting pictures MUST be checked before anything is sent. A starting picture for a model known to only create MUST be refused there; if unknown, it is sent. Known means: the row's fixed list, or for OpenRouter the last list loaded in this process. No request is made just to find out.
- **FR-20**: The ending MUST come from the content: PNG, JPEG or WebP.
- **FR-21**: A file MUST never be replaced; a taken name gets a number, without regard to upper and lower case.
- **FR-22**: An answer over a limit, or that is not a picture, MUST be refused without saving.
- **FR-23**: The file MUST be saved in "images" of the turn's working folder. If that is not in a Library, the agent is told so.

**Showing**
- **FR-24**: The waiting frame MUST have the asked shape, keep its height and move the reading place by at most 1 px.
- **FR-25**: Only created pictures in a Library MUST have "Change this picture", live and after reopening.
- **FR-26**: Two or more created pictures in one reply MUST be a row; one is large. One reply is all bubbles from one message of the person to the next. A picture belongs to the reply of its call.
- **FR-27**: After reopening, a picture that was also sent MUST remain once, as the created one.
- **FR-28**: Phone, touch, zoom and keyboard MUST work as in "Accessibility and Keyboard".
- **FR-29**: A saved picture that can't be shown MUST be a success with its path, for the agent and on the screen. `CreateImageResult` MUST be the same live, after a reconnect, after reopening and in older pages.
- **FR-30**: For LINE, WeCom, apps without media and the Main conversation fed by an app, the result MUST NOT claim that the picture arrived.

**Changing**
- **FR-31**: "Change this picture" MUST attach the file to the message box without losing text.
- **FR-32**: For every attached Library file, picture or PDF, the agent MUST get the real path, or none and a clear text, by the rule in ADR D5.

**Failures and Stop**
- **FR-33**: `image_failed` MUST fulfil every point of the ADR-060 D1 checklist (table below).
- **FR-34**: Each case MUST show exactly the text and link of "Error lines", live and after reopening; the link depends on the kind only.
- **FR-35**: "Try again" MUST send one normal message with everything that was asked for this one picture, to its chat, only on a click.
- **FR-36**: Stop before the complete answer was read MUST end the request, save nothing and count nothing. Calls of the turn that still wait MUST NOT start.
- **FR-37**: After it, checking, saving and counting MUST finish within 10 seconds, nothing MUST be shown or sent, no `media` MUST be saved for the call, and the line MUST name the file. Pictures shown before Stop stay. If the turn is already cut off, the line may be missing (accepted limit).
- **FR-38**: If saving fails, only the file just created MUST be removed, the picture MUST be counted, and the agent MUST be told not to try again.

**Counting**
- **FR-39**: Each valid picture MUST be counted once, with its model and the tokens by dataset "Tokens". If counting fails, the picture is still a success.
- **FR-40**: The entry MUST NOT appear in history, recap, message count, `inspect_session`, the target of a cancel mark or a request to the chat model.
- **FR-41**: Usage MUST keep a row with tokens or pictures, add up pictures over agents, and show "tokens not reported" only for pictures above 0 with total 0.
- **FR-42**: `pictures` MUST survive a restart after an orderly stop and be the same in Usage, chat details and `get_usage`.
- **FR-43**: The group chat cost and the chat model's last use MUST NOT change through a picture.

### `image_failed` and the checklist of ADR-060, D1

| Point | What must exist | Test |
|---|---|---|
| 1 Inline schema | `ImageFailed` in `contracts/asyncapi.yaml`, nothing else allowed, `error` fixed | T-34 |
| 2 Constant | `ImageFailedCode` in `pkg/tools/result.go`, in `AllStructuredFailureCodes` | T-34 |
| 3 One producer | Through `marshalWithinBudget`; `reason` is shortened before `message`, `kind` never | T-34 |
| 4 Register | `KNOWN_STRUCTURED_FAILURE_DISCRIMINATORS` in `scripts/check-no-handwritten-wire-types.sh` | T-35 |
| 5a Allow-list | Comes from the constant list; its test needs a fixture | T-34 |
| 5b Result union | Entry in `ToolCallResultFrame.result`; a payload without `kind` is refused | T-34 |
| 5c Detector on the screen | Next to the others in `toolResultSentinels.ts`; an unknown `kind` shows the sentence without a link | T-36 |

---

## Test-Driven Development Plan

One test author for all lanes, on another model than the developers. The audit of the tests is done by a third (Chief Architect's map).

**Two rules for every row below.**

1. **"0 requests", "nothing there" and "not in the log" count only after a control:** in the same set-up one case that does arrive is shown first (model, made-up key and picture content seen at the stand-in). Then one thing is changed and the check runs again, at the allowed and the forbidden address.
2. **Expected values are written in the test itself,** never read from the row table or the constant that is being tested.

### Test Hierarchy

| Level | Where | Purpose |
|---|---|---|
| Unit and server | Go tests in the packages below, with a stand-in provider passed through the constructor | Rules, limits, request count, records |
| Screen | Vitest in `src/components/{chat,settings,screens}/`, `src/lib/`, `src/store/` | What is shown, from generated types and recorded messages |
| Browser | `tests/e2e/create-image.spec.ts` (new; it must be entered in `tests/e2e/shards.json`) with recorded messages, because a changed provider address is refused | Pixels, focus, phone width |
| Hands-on | Below | The real thing |

### Test packages per lane

| Lane | The gate runs |
|---|---|
| Step 0 | `pkg/api/generated`, `pkg/gateway` (tests named in T-34), `pkg/tools`; `make verify-contracts` and the guard script |
| A | `pkg/tools`, `pkg/agent`, `pkg/gateway`, `pkg/config`, `pkg/coreagent`; `pkg/channels/line`, `pkg/channels/wecom` unchanged and green |
| B | `pkg/config`, `pkg/gateway`, `pkg/session`, `pkg/sysagent/tools` |
| C | `pkg/providers/images`, `pkg/providers` (`TestFactory_NoVendorCases`) |
| D | CI groups `components-chat`, `components-agents-settings`, `components-misc`, `lib-store`; `typecheck`; `design-system-locks`; the new browser test in shard `ui-render` |

On the pod only the test named by the row runs; whole packages and groups run in CI.

### Test Implementation Order

Names are placeholders. T-05, T-24, T-26, T-27 and T-45 also run with `-race`, three times.

| Test | Lane, level | Requirement | Scenario | Checks | Fails if |
|---|---|---|---|---|---|
| T-01 parameters | A, `pkg/tools` | FR-01 | S-01, S-26 | Defaults reach the caller as square and medium; `shape: "round"` is refused with 0 calls | a default changes or an unknown value is passed on |
| T-02 who has the tool | A, `pkg/coreagent`, `pkg/config` | FR-02 | S-03, S-04 | Effective permission of each seeded agent through the real registration; tool in the first list the model sees | the tool is registered but not allowed, or a system agent gets it |
| T-03 permission in the loop | A, `pkg/agent` | FR-03 | S-03, S-04, S-42 | Every row of S-04; count of cards and of requests | Auto-approve or a scheduled run is treated wrongly |
| T-04 setting over REST | B, `pkg/gateway` | FR-04 | S-27 | `GET`, `PUT`, `DELETE` at the registered address, not through the handler: success, 404, then 401 and 503 with file unchanged; read again from a newly loaded file; next call uses the new pair | the pair lives only in memory, or a route lacks the guard |
| T-05 one check | B, `pkg/gateway`, `pkg/sysagent/tools` | FR-05 | S-32 | All values × all writers; stored file unchanged; 0 network calls | one writer goes past the check |
| T-06 old file | B, `pkg/config`, `pkg/gateway` | FR-06 | S-31 | Real loader with text and list in the old fields and the variable set; other settings equal; a search finds no reader | the old text is read as a pair, or the start fails |
| T-07 provider removed | B, `pkg/gateway` | FR-07 | S-29 | Dependent with role `image`; pair gone from the file | the pair stays and points to nothing |
| T-08 list | B, `pkg/gateway` | FR-08 | S-28, S-30, S-44 | At the registered address: the set of S-28 exactly; a failed list keeps the other groups; `can_change` absent stays absent; 401 and 503 before OpenRouter is asked | a connection without account, or with own address, is offered, or a stranger can start the request |
| T-09 reserved names | B, `pkg/gateway` | FR-10 | S-32 | Both words refused at each place that takes a provider id; similar names still work | one place forgets the check |
| T-10 card | D, Vitest settings | FR-04, FR-08, FR-09 | S-27, S-28, S-29, S-30, S-33 | Position, every row of "Settings card" in its order, note on data; typed id with OpenRouter while Google stays selectable; list back after a failure; "Remove" with the keyboard, "Not chosen" after reload | a state is mixed up, a claim is invented, or the pair can't be removed |
| T-11 removal dialog | D, Vitest settings | FR-07 | S-29 | The dialog names "Image model" | the person is not warned |
| T-12 call per connection | C, `pkg/providers/images` | FR-12 | S-43 | Against recorded real answers, create and change separately, each connection by itself: address, method, sign-in, field and content of the starting picture, picture and tokens read | a row has a wrong address or answer shape, or drops the starting picture. **[U]** rows can't be written before the real call |
| T-13 shape and quality | C, `pkg/providers/images` | FR-13 | S-43 | 3 shapes × 3 qualities per row; unsupported field absent; MiniMax always with size | a value is lost or a wrong field is sent |
| T-14 no switch | C, A, `pkg/providers/images`, `pkg/tools` | FR-14 | S-19 | ChatGPT fails while an OpenAI key exists: 0 requests with the key | the key is used silently |
| T-15 agent parity | B, `pkg/sysagent/tools`, `pkg/gateway` | FR-11 | S-33, S-32 | `TestImageModel_AgentAndRESTParity` through the real registration. The grant is made as a person does it, `PUT /api/v1/agents/{id}/tools`; control: a new agent does not get `set_config`. Set, one field, section, null, read, list, in both directions; also where never set before | a field the person can set has no way for the agent, or the test invents a permission |
| T-16 request count | C, `pkg/providers/images` | FR-14 | S-19 | Every fault of S-19; count at the server is 1; header absent; redirect target gets 0; two calls use two connections | Go or our code sends again |
| T-17 time limit | C, `pkg/providers/images` | FR-15 | S-16, S-19 | The constant is 660 s, and the client of the product's own constructor has no other limit. The same constructor with a short limit: late first byte ends it, slow content ends it, Stop ends it at once, a quick answer succeeds at once | the ordinary client with 120 s is used, or only a test timer is measured |
| T-18 last check | A, C, `pkg/tools`, `pkg/providers/images` | FR-16 | S-26, S-20 | Provider removed, signed out, address changed after choosing, Stop during sign-in refresh: 0 requests; token and account from one read | the key goes to another address |
| T-19 only four things | C, A, `pkg/providers/images`, `pkg/agent` | FR-17 | S-25 | A marker in the 8 MB field is searched in chat record, log and chat request. Control, one per place: the file path in the record and the chat request, the call id in the log. The log need not hold the description | unknown fields are kept, or the search sees nothing |
| T-20 address instead of picture | C, `pkg/providers/images` | FR-17 | S-16 | A second server behind the address gets 0 requests; kind `other` | the address is opened |
| T-21 error text | C, A, `pkg/providers/images`, `pkg/agent` | FR-18 | S-45 | S-45 with made-up keys: harmless text there, no part of either key, at most 300 characters, kind and status there; live, saved and chat request without any of it; line of a sent request there | the text leaks, half a key stays at the cut, or the log line is missing |
| T-22 checks before sending | A, `pkg/tools` | FR-19 | S-26, S-46 | Datasets "Names" and "Starting pictures", every row of S-46; count at the server | money is spent on a request that can't succeed, or an unknown model is blocked |
| T-23 ending | A, `pkg/tools` | FR-20 | S-24 | PNG, JPEG, WebP under each wrong name; content readable | the asked ending wins |
| T-24 never replace | A, `pkg/tools` | FR-21 | S-09 | Original equal byte by byte; numbers 1 and 2; `Boat.png`; name of 255 bytes; 8 calls at once give 8 files | a file is lost |
| T-25 output limits | C, A, `pkg/providers/images`, `pkg/tools` | FR-22 | S-25, S-16 | Dataset "Created picture"; folder empty after a refusal | a limit is missing or counts the extra field |
| T-26 Stop before | A, `pkg/agent` | FR-36 | S-20, S-47 | Stop only once the stand-in has this call's request and holds the last byte: no file, no entry, connection closed, status `cancelled`. Same set-up without Stop makes the picture. S-47: done, running, waiting | Stop waits, a half picture is used, or nothing had been sent |
| T-27 Stop after | A, `pkg/agent`, `pkg/gateway` | FR-37 | S-21 | Saving held: file, one entry, nothing sent also in the first 3 seconds; path in the stopped result; no picture after reconnect, reopening and in older pages; path only if saving worked; longer than 10 s ends | Stop loses a paid picture, or it is shown now or later |
| T-28 save fails | A, `pkg/tools`, `pkg/agent` | FR-38 | S-23 | Failing write: no rest of a file, neighbour files there, one entry, text for the agent | a paid picture vanishes without a word |
| T-29 where it is saved | A, `pkg/tools`, `pkg/agent` | FR-23 | S-34, S-13 | Workspace chat, chat without a workspace, turn moved into a team workspace | the chat's label decides instead of the working folder |
| T-30 saved, not shown | A, `pkg/agent`, `pkg/gateway` | FR-29 | S-22 | One call each: sending fails; sent with a tab open; sent with none. Status, `path`, `shown`, `saved_as` are the same object live, after reconnect, replay and in older pages, also when the loop added a note to the model's text | the failure replaces the result, or the object is lost in the text or on reopening |
| T-31 chat apps | A, `pkg/agent` | FR-30 | S-40, S-41 | Result per app of S-41; one that can show it is sent once | "shown" is claimed for LINE |
| T-32 announced path | A, `pkg/agent` | FR-32 | S-11, S-12 | Picture **and** PDF: the announced path is opened with `read_file`; each state of S-12; real upload and Telegram photo as before | the path is guessed from the name, or another workspace's path is told |
| T-33 id on the picture | A, `pkg/gateway` | FR-25, FR-27 | S-07, S-13, S-15 | Call id on created pictures live, replay and pages; not on screenshots and sent files; created and sent: one remains, with id | the link disappears after reopening |
| T-34 failure family | 0, `pkg/tools`, `pkg/gateway`, `pkg/api/generated` | FR-33 | S-16 | New fixture in `TestStructuredFailureDiscriminators_HaveSchemaAndBudgetBoundedProducer` and `…_ValidateThroughToolCallResultFrame`; `TestToolCallResultFrame_GenericResultShapes_StillValidate` stays; 7 kinds valid, an eighth and a missing kind refused; very long reason stays in the limit with the kind | a point of the checklist is forgotten |
| T-35 guard | 0, `scripts/check-no-handwritten-wire-types.sh` | FR-33 | S-16 | Its self-check with an `image_failed` text passes, with an unknown one fails | the register is not extended |
| T-36 error lines | D, Vitest chat | FR-33, FR-34 | S-16, S-17, S-20, S-21, S-22, S-24 | Every row of both tables: exact text and link target, from a live message and from a saved one | a text differs, or the link is read from the text |
| T-37 kind per case | A, C, `pkg/tools`, `pkg/providers/images`, `pkg/agent`, `pkg/gateway` | FR-33, FR-34 | S-16 | Each case gives its kind and text: nothing sent for sure, unclear, content cut, complete but no picture, not saved. "Do not try again" only in `message`. One failure of the real registered tool through the loop: the same object, sentence and link kind live and saved, with a quote and a line break in {file} | a refusal looks like a network fault, or the chat shows raw data |
| T-38 "Try again" | D, Vitest chat | FR-35 | S-18 | One message with the exact text of S-18, to the failed picture's chat; two quick clicks send one; a later click after a new failure sends again; without a click none, also after a reconnect | the whole turn is repeated, or shape, quality or name is lost |
| T-39 frame and picture | D, Vitest chat | FR-24, FR-25 | S-01, S-02, S-13 | Frame per shape; gone when finished, stopped or failed; links by the looked-up call; id of a `preview_document` or unknown call: no link | a preview gets the link |
| T-40 reading place | D, browser | FR-24 | S-02, S-07 | Reader scrolled up, picture above and below, 3 shapes, success and failure, row forming: position of a marked line before and after differs by at most 1 px; a control with a frame of wrong height must fail the measurement | the chat jumps |
| T-41 row | D, Vitest chat and `src/store` | FR-26, FR-27 | S-14, S-15 | Real start, picture and result messages for finished, failed, finished, text between, then a new turn with one picture: exactly the two ids in the row, one error below. Same live, after catch-up, reopening and in older pages; screenshot not counted | live and reopened group differently, or two replies are mixed |
| T-42 phone and keyboard | D, browser | FR-28 | S-05, S-06 | Real Tab, Enter, Escape at 360 px and with the page laid out at 200 % (not only a sharper screen). One picture, a row, an error link, the model list, "Remove"; focus when the row forms and when a frame fails; one announcement per call, none for old ones; a tap in the middle and near each edge hits its own target | a link can't be reached, two targets overlap, or the focus is lost |
| T-43 change link | D, Vitest chat, `src/lib` | FR-31 | S-08 | Attached once after two clicks, text stays, focus; with two pictures on screen the message sent holds exactly the reference of the clicked one's `MediaFrame` | a new kind of attachment, the wrong picture or lost text |
| T-44 change, end to end | A, `pkg/gateway` | FR-31, FR-32, FR-12 | S-09, S-10, S-11 | One flow through the real gateway: the registered tool makes two different pictures; the reference is taken from the `MediaFrame` that really went out for the second; a person's message carries it; the scripted chat model uses only the announced path; the stand-in gets exactly the second picture's content. Controls: a sent photo and a Library file work; a reference that leads nowhere gives 0 requests | the parts work alone but not together, or the wrong picture is changed |
| T-45 entry and tokens | B, A, `pkg/session`, `pkg/agent` | FR-39 | S-35, S-36, S-39 | Dataset "Tokens"; one entry per picture; written before saving ends; failed write keeps the success | tokens are estimated, or counted twice |
| T-46 invisible entry | B, A, `pkg/session`, `pkg/agent`, `pkg/gateway` | FR-40 | S-37 | Same chat with and without the entry gives equal pages, page borders, recap and its fallback, message count, cancel target, chat request; running and rebuilt history | one reader is forgotten |
| T-47 Usage screen | D, Vitest screens | FR-41 | S-35, S-36 | Tokens only, pictures only, both, neither; "1 picture", "3 pictures"; sum over two agents; page with pictures only | rows without tokens are dropped |
| T-48 same number everywhere | B, `pkg/session`, `pkg/gateway`, `pkg/sysagent/tools` | FR-42 | S-35, S-38 | Written, stopped in order, opened from disk: Usage, chat details, `get_usage` in three groupings; no picture count in `by_provider`; reported tokens in the page total | a copy drops the field |
| T-49 group cost, last use | A, `pkg/agent` | FR-43 | S-37 | Group cost, its unpriced count and the chat model's last use are equal before and after | the chat accounting is used |

### Test Datasets

#### Dataset: Tokens (T-45, S-36)

| # | Reported (input, output, total) | Boundary | Stored total | Text on Usage |
|---|---|---|---|---|
| 1 | 10, 20, 30 | normal | 30 | 30 |
| 2 | 10, 20, none | no total | 30 | 30 |
| 3 | 10, 20, 25 | total differs from sum | 25 | 25 |
| 4 | 10, none, none | one part | 0, input 10 kept | tokens not reported |
| 5 | none | nothing | 0 | tokens not reported |
| 6 | none, none, 500 | total only | 500 | 500 |
| 7 | 0, 0, 0 | zero | 0 | tokens not reported (accepted limit) |
| 8 | none, none, 1,000,000,000 | highest | 1,000,000,000 | the number |
| 9 | none, none, 1,000,000,001 | one above | 0 | tokens not reported |
| 10 | none, none, −1, or 1.5, or the text "12" | not a whole number | 0 | tokens not reported |
| 11 | none, on a model with 900 chat tokens | mixed row | 900 | 900 and "1 picture" |

#### Dataset: Names (T-22, T-24)

| # | Asked name | Boundary | Result |
|---|---|---|---|
| 1 | `red-boat.png` | normal | `red-boat.png` |
| 2 | none, "A small red boat!" | default | `a-small-red-boat.png` |
| 3 | `red-boat` | no ending | `red-boat.png` |
| 4 | `boat.tar.png` | two dots | `boat.tar.png` |
| 5 | `../boat.png`, `a/b.png`, `a\b.png`, `/tmp/b.png` | a path | refused, 0 requests |
| 6 | `CON.png`, `boat?.png`, `boat .` | not valid on Windows | refused, 0 requests |
| 7 | 255 bytes, name taken | longest | shortened before the ending, number added |

#### Dataset: Starting pictures (T-22)

| # | Input | Boundary | Result |
|---|---|---|---|
| 1 | 0, 1, 4 files | allowed | sent |
| 2 | 5 files | one too many | refused |
| 3 | exactly `GetMaxMediaSize` | limit | sent |
| 4 | one byte more | above | refused |
| 5 | together 40 MB, and one byte more | limit | sent; refused |
| 6 | GIF; text file named `.png`; PDF | wrong content | refused |
| 7 | missing; folder; path outside the allowed folders | not readable | refused; the last as `permission_denied` |
| 8 | path leads to another file between check and reading | swapped | refused |

#### Dataset: Created picture (T-25)

| # | Answer | Boundary | Result |
|---|---|---|---|
| 1 | valid PNG, JPEG, WebP | normal | saved |
| 2 | exactly `GetMaxMediaSize`, and one byte more | limit | saved; refused |
| 3 | 4096 × 4096, and 4097 × 4096 | 16 megapixels | saved; refused before full decoding |
| 4 | picture at the size limit plus extra field of 15 MB | whole answer | saved |
| 5 | whole answer one byte over the cap | above | refused |
| 6 | complete answer with an empty picture, text, GIF, broken encoding or half a picture | not usable | refused, kind `other` |
| 7 | the answer itself is cut off | dropped | refused, kind `connection_dropped` |

### Regression Test Requirements

| Existing behaviour | Existing test | New test or change |
|---|---|---|
| "What uses this provider" lists the image model | `pkg/gateway/provider_dependents_test.go::TestProviderDependents` (row 10), `::TestProviderDependents_EnumeratesEveryModelField` | Row 10: new key `agents.defaults.image_creation_model`; name "Image model" and role `image` stay. Field list: `ImageModel` gets the new name, `ImageModelFallbacks` goes. **Written yes of the Chief Architect, 27 Dec, 14:52Z, for exactly this** |
| Config write operation keeps a removed key empty | `pkg/sysagent/tools/deps_restore_test.go::TestWithConfigOperation_ClearedOmitemptyScalarDoesNotSurvivePublication`, `::TestWithConfigOperation_PublicationKeepsRuntimeOnlyState` | `recap_model` as example in both; every check stays, also the control on `max_tokens`. The first is shown red once with the old value left in place. **Same yes** |
| A failed attachment of `send_file` is an error | `pkg/tools/send_file_test.go`, `pkg/agent/loop_tool_media_test.go` | Unchanged and green |
| Real uploads are announced; PDFs, resizing | `pkg/agent/loop_media_*_test.go` | Unchanged and green |
| Pages of a document preview stay a group | `pkg/gateway`, `src/components/chat/AssistantMediaList.preview-groups.test.tsx` | Unchanged and green |
| `read_image` takes PNG and JPEG only | `pkg/tools/read_image*_test.go` | Unchanged: WebP is new in the shared check, not in `read_image` |
| Usage without pictures | `UsageScreen*.test.tsx`, `rest_stats_test.go`, `get_usage_test.go` | Unchanged and green |
| No provider names in the chat factory | `TestFactory_NoVendorCases` | Unchanged and green |

### Hands-on UAT rows (written at spec time)

**Set-up, the same for tester and validator, on two separate instances with their own account and browser:**

| What | Which |
|---|---|
| Version | The exact frozen commit; app name and version on top of both reports |
| Chat model | `deepseek/deepseek-v4.1-flash` on OpenRouter |
| Workspace | "Boat trips" with one Main agent "Mia", permissions as installed |
| Accounts and keys | OpenRouter, OpenAI and Google key, MiniMax key (normal and coding plan), the founder's ChatGPT sign-in |
| Chat apps | One Telegram and one Discord bot, bound to "Boat trips" and Mia. The report names each chat and whether it feeds Mia's Main conversation (H-17) or not (H-12); the tester checks this before asking |
| Image model | Provider `openrouter`, saved model id `openai/gpt-image-2.6-flare` (the list may show a shorter name), unless the row says otherwise. The saved pair and the model in the log line are noted in H-01 and H-03. Quality low, asked for in the message, except one medium picture per connection (H-03, and the created one in H-14) |
| Files | `photo.jpg` (a real photo, under 5 MB), `logo.webp`, `offer.pdf` (2 pages with the word "Lighthouse"), and an old settings file with `image_model: "old-model"`, `image_model_fallbacks: ["old-two"]` |
| Cost | "Pictures and cost of the proof" below. Each report lists connection, model, number of pictures and the provider's own cost page |
| Tester's list | One line per picture call: call id, connection, model, answer (picture, refused, stopped, none), **expected to be counted: yes or no, and why**, tokens in the provider's answer |

A row whose cause did not happen (no request went out, no refusal came) is **OPEN**, not passed. The person using the ChatGPT account and the founder agree on the time first. MiniMax pictures are made once, by the tester; the validator checks their files, tool call and Usage row.

| Row | Acceptance | Steps | Seen | How it is proven | Area | Validator does it again |
|---|---|---|---|---|---|---|
| H-01 | US-5.1, 5.2, 5.6 | New installation; open Settings, Providers; choose the image model; "Remove" it and choose it again | Card below "Default model"; only connected providers; then provider and model; "Not chosen" in between | Screenshots; saved pair read once | setting | yes |
| H-02 | US-4.1 | Before H-01, ask Mia for a picture | "no image model is chosen", link leads to the card | Screenshot of the line and of the page it opens | errors | yes |
| H-03 | US-1.1 to 1.3, 1.6 | "Make a picture of a small red boat at sunrise", scroll up while it runs; reload the page | Frame, no question, picture with name and links, nothing jumps; same after reload | Screen recording; screenshot after reload; file in "images" | chat | yes |
| H-04 | US-2.1, 2.2 | With the keyboard only: "Change this picture" on H-03's picture, "Make the boat blue" | New file: the same scene with a blue boat; first picture unchanged | Checksum of the first file before and after; both side by side; the tool call shows its path | change, access | yes |
| H-05 | US-2.3, 2.4 | Send `photo.jpg` and ask for a change; attach `logo.webp` from the Library and ask for a change; attach `offer.pdf` from the Library and ask what it says | Two new pictures that still show the original's subject; the answer names "Lighthouse" | Files; tool call shows the real paths | change, path | yes |
| H-06 | US-3.1 | "Write a short text about our boat trips with three pictures" | One small row, "3 pictures"; click enlarges | Screenshots live and after reload | row | no |
| H-07 | US-1.4, 1.5 | No new picture: open the chats of H-03, H-04, H-06 and the error line of H-02 at 360 px with touch, and at 200 % zoom; go through them with Tab and Enter | Nothing cut off; every picture, link and error link reached and used; focus always visible | Screenshots; list of Tab stops | access | yes |
| H-08 | US-4.3 | Ask for a picture; press Stop as soon as the log shows that this call's request went out | "Stopped. The picture may still be charged."; no file; no new picture after 2 minutes | Screenshot; log line with the call id before the time of Stop; exactly 1 such line; folder list. If the picture was finished first, repeat once, else OPEN | Stop | yes |
| H-09 | US-4.1 | Send the request that the lead tried before and that the **image provider** declines, nothing offensive | The "declined" line, no second attempt | Screenshot; exactly 1 log line of a sent request and its refusal. If the chat model itself declines, the row is OPEN | errors | no |
| H-10 | US-4.1, 4.2 | Image model: OpenAI with key, because the chat model needs OpenRouter. The lead blocks OpenAI's address on this test machine only; ask for a landscape picture with a name; unblock; select "Try again" | "can't reach" line; then one picture, landscape and with that name | Screenshots; the log shows no sent request before and one after; one file; note of the block and its removal | errors | yes |
| H-11 | US-6.1 to 6.4 | After H-03 to H-06 open Library and Usage; make one picture in a group chat | Files downloadable. Usage, view by model: increase since the first note equals the "yes" lines of the tester's list, tokens equal the answers' numbers. No money for pictures | Usage noted before H-03 and now; tester's list; the provider's page is for cost only | Usage | yes |
| H-12 | US-7.1 | Ask for a picture in Telegram and in Discord | The picture arrives once in each; in Discord as an uploaded file that the app shows | The attachment is opened in the real app and compared with the file in "images"; log line per call | chat apps | one of the two |
| H-13 | US-7.3 | Auto-approve off; schedule "Make a picture of a lighthouse" in two minutes; close the browser | No question; file in "images" | Run list and file time | scheduled | no |
| H-14 | US-8.1 | With OpenAI key, ChatGPT, Google, MiniMax, MiniMax coding plan, one after the other: create "a small red boat at sunrise, a white lighthouse on the left", then change it: "make the boat blue" | Per connection: a good picture, then the same scene with a blue boat and the lighthouse still there | Per connection: checksum of the original; record of the change request without keys (address, model, checksum of the picture sent, equal to the original's); both pictures; Usage row; cost page or plan display | connections | OpenAI key and Google; the others from the evidence |
| H-15 | US-5.5 | Start the frozen commit with the old settings file | Normal start; "Not chosen"; other settings the same | Settings file before and after; screenshot | upgrade | yes |
| H-16 | US-5.3 | Remove the provider of the image model | Dialog names the image model; card says "Not chosen" | Screenshots | setting | no |
| H-17 | US-4.5 | From Telegram, ask an agent whose Main conversation is fed by that bot for a picture, without asking it to send the picture | The reply says it is saved and does not claim it was sent; no picture in Telegram | Kind of conversation noted; screenshot of both sides; file in "images" | chat apps | no |

#### Pictures and cost of the proof

Limit 5.00 USD for everything (founder). Prices only where a source exists: with OpenRouter at **medium** quality a created picture cost 0.044 and a changed one 0.037 and 0.052 USD (lead's measurement, 27 Dec). Everything else is **Unknown: measure with the first call**.

| Connection | Tester | Validator | Highest expected per picture | Together |
|---|---|---|---|---|
| OpenRouter | 14: H-03, H-04, H-05 (2), H-06 (3), H-08, H-09, H-11, H-12 (2), H-13, H-17 | 7: H-03, H-04, H-05 (2), H-08, H-11, H-12 | 0.052 USD | 1.10 USD |
| OpenAI key | 3: H-10, H-14 (2) | 3: the same | Unknown | Unknown |
| Google key | 2: H-14 | 2: the same | Unknown | Unknown |
| ChatGPT sign-in | 2: H-14 | – | Unknown; expected from the plan **[U]** | Unknown |
| `minimax`, `minimax-coding-plan` | 2 each: H-14 | – | Unknown | Unknown |
| Recorded answers for T-12, by the lead | 2 for each connection above except OpenRouter, 10 together | – | Unknown | Unknown |

That is 25 calls for the tester, 12 for the validator and 10 recordings. Used: 0.13 USD. Reserve for repeats and the chat model: 1.00 USD, only with the lead's yes. So 2.77 USD remain for everything marked Unknown.

- **Before each paid call:** used so far + highest expected cost of this call must stay under 4.00 USD, or under 5.00 USD with the lead's yes. If not, the call is **not made**, the row stays OPEN and the lead tells the founder.
- **Unknown price:** the first call uses low quality and one picture. Its cost on the provider's page, rounded up, is then the highest expected cost for low quality; the first medium call is treated as unknown again.

**Later automatic:** H-01 to H-04, H-06 to H-08 and H-11 with recorded messages in the browser test; the rest needs real accounts. Failures that can't be caused by hand (full disk, Stop after the answer, timeout) are proven by T-26 to T-28, T-16 and T-17. For every row both reports answer: "Does it make sense to a person?"

## Success Criteria

- **SC-01**: For each offered connection the proof file holds one real created and one real changed picture, made on the frozen commit, with proof that the original was sent. All five named connections have both, or the founder has decided otherwise.
- **SC-02**: Over all fault tests the stand-in counts exactly 1 request per call.
- **SC-03**: Movement of the reading place is at most 1 px in all cases of T-40.
- **SC-04**: The increase on the Usage page equals the calls marked "counted: yes" in the tester's list, difference 0.
- **SC-05**: No test finds a price, a provider's error text or an unknown answer field in a chat or in a request to the chat model.
- **SC-06**: The proof costs at most 5 USD.

---

## Building order

One landing, one branch, no second writer in a file (Chief Architect's parallel map, 27 Dec 2026). His step 0 and lanes replace the ADR's earlier steps 1 to 3.

| Step or lane | Owner | Content | Files that need special care |
|---|---|---|---|
| **0** | Backend 1 | Contracts and generated files, `images.go`, recorder interface, "saved, but not shown" flag | After #1604 has landed; difference to the Chief Architect |
| **A** Make, save, show, stop | Backend 1 | Tool, loop, media in the chat, permission | `auto_approve.go` on top of #2305 |
| **B** Setting and counting | Backend 2 | Setting, removal, Usage, `pkg/session`, `pkg/sysagent/tools` | The function that writes the entry is named in step 0 |
| **C** Providers | Backend 3, or backend 2 after B | `images_api.go`, `rows.go`, `google.go`, `chatgpt.go` | One owner for `rows.go` from the start |
| **D** Screens | Frontend | First settings and Usage, then the chat | Chat part after #1604 |

---

## Reachability

- **Tool registration**: new tool `create_image`, registered in `pkg/agent/loop_wire.go::registerHandoffAndSkills`, listed in `pkg/tools/general_builtin_catalog.go`. Policy entries: `pkg/config/defaults.go` (ceiling), `pkg/coreagent/seed.go` and `role_policies_adr090.go` (agents). Visibility: `pkg/config/tool_visibility.go`. Auto-approve class: `pkg/tools/auto_approve.go`. T-02 proves it through the real registration.
- **Screens**: workspace chat (`CreateImageToolUI.tsx`), Settings, Providers (`ImageModelCard.tsx`), Usage (`UsageScreen.tsx`), Library (as it is).
- **Test plan execution**: failing tests by the test author before each lane; the gate runs the packages of "Test packages per lane"; the audit follows; H-01 to H-17 run on the frozen commit.

## User-facing documentation

The owner of a lane writes its pages; `docs-verifier` checks them.

| TODO | Lane | Page | What changes |
|---|---|---|---|
| DOC-01 | B | `docs/providers-and-models.md` | New section "Choosing an image model": which connections, what each can do, ChatGPT uses the plan, own addresses are not supported |
| DOC-02 | B | `docs/settings.md` | Card "Image model", its states and "Remove"; pictures in Usage, "tokens not reported" |
| DOC-03 | A | `docs/tools.md`, `docs/reference/built-in-tools.md` | The tool and its permission. One sentence: scheduled and other agents working alone can also make pictures without a question |
| DOC-04 | D | `docs/using-omnipus-ui.md` | Section "The chat area": waiting frame, row, "Change this picture", "Try again", and what Stop does to a finished, a running and a waiting picture |
| DOC-05 | A | `docs/library.md` | Folder "images" of the workspace; a chat without a workspace saves in the agent's own folder, which is not in the Library and has no "Change this picture"; the agent is told the path of an attached file |
| DOC-06 | A | `docs/connectors.md` and `docs/connectors/` pages `line`, `wecom`, `dingtalk`, `google-chat`, `irc`, `whatsapp_native`, `feishu` | What arrives there, and that the picture is saved in "images" of the workspace the chat works in, also when the app can't show it |
| DOC-07 | A | `docs/security.md` | What is sent to the image provider |
| DOC-08 | B | `docs/operations/configuration.md`, `docs/operations/observability.md` | New key, removed keys and variable; entry type `image_call`, how pictures and tokens are counted |
| DOC-09 | A | `docs/troubleshooting.md` | The error lines and what to do, also "can only create pictures"; "no picture was made" against "may have been charged"; charged but not saved; saved but not shown; provider text is in the log |
| DOC-10 | A | `docs/calendar.md` | One sentence: a one-time job that a restart interrupts runs again, and may make and charge a picture again |

## Traceability Matrix

| Requirement | User story | Scenarios | Tests | Documentation |
|---|---|---|---|---|
| FR-01 | US-1, US-4 | S-01, S-26 | T-01 | DOC-03 |
| FR-02 | US-1 | S-03, S-04 | T-02 | DOC-03 |
| FR-03 | US-1, US-7 | S-03, S-04, S-42 | T-03 | DOC-03 |
| FR-04 | US-5 | S-27, S-28, S-29, S-30, S-33 | T-04, T-10 | DOC-01, DOC-02 |
| FR-05 | US-5 | S-32 | T-05 | none: same refusals, shown on the card |
| FR-06 | US-5 | S-31 | T-06 | DOC-08 |
| FR-07 | US-5 | S-29 | T-07, T-11 | DOC-02 |
| FR-08 | US-5, US-8 | S-27, S-28, S-29, S-30, S-33, S-44 | T-08, T-10 | DOC-01, DOC-02 |
| FR-09 | US-5 | S-27, S-28, S-29, S-30, S-33 | T-10 | DOC-02, DOC-07 |
| FR-10 | US-5 | S-32 | T-09 | none: internal names |
| FR-11 | US-5 | S-32, S-33 | T-15 | DOC-03 |
| FR-12 | US-2, US-8 | S-09, S-10, S-11, S-43 | T-12, T-44 | DOC-01 |
| FR-13 | US-8 | S-43 | T-13 | none: values a person does not see |
| FR-14 | US-4 | S-19 | T-14, T-16 | DOC-09, DOC-10 |
| FR-15 | US-4 | S-16, S-19 | T-17 | DOC-09 |
| FR-16 | US-4 | S-20, S-26 | T-18 | DOC-07 |
| FR-17 | US-4 | S-16, S-25 | T-19, T-20 | DOC-07 |
| FR-18 | US-4 | S-45 | T-21 | DOC-08 |
| FR-19 | US-4 | S-26, S-46 | T-22 | DOC-07 |
| FR-20 | US-4 | S-24 | T-23 | DOC-05 |
| FR-21 | US-2 | S-09 | T-24 | DOC-05 |
| FR-22 | US-4 | S-16, S-25 | T-25 | DOC-09 |
| FR-23 | US-2, US-6 | S-13, S-34 | T-29 | DOC-05 |
| FR-24 | US-1, US-2 | S-01, S-02, S-07, S-13 | T-39, T-40 | DOC-04 |
| FR-25 | US-1, US-2, US-3 | S-01, S-02, S-07, S-13, S-15 | T-33, T-39 | DOC-04 |
| FR-26 | US-3 | S-14, S-15 | T-41 | DOC-04 |
| FR-27 | US-1, US-2, US-3 | S-07, S-13, S-14, S-15 | T-33, T-41 | DOC-04 |
| FR-28 | US-1 | S-05, S-06 | T-42 | DOC-04 |
| FR-29 | US-4 | S-22 | T-30 | DOC-06, DOC-09 |
| FR-30 | US-7 | S-40, S-41 | T-31 | DOC-06 |
| FR-31 | US-2 | S-08, S-09, S-10, S-11 | T-43, T-44 | DOC-04 |
| FR-32 | US-2 | S-09, S-10, S-11, S-12 | T-32, T-44 | DOC-05 |
| FR-33 | US-4 | S-16, S-17, S-20, S-21, S-22, S-24 | T-34, T-35, T-36, T-37 | none: carrier of FR-34 |
| FR-34 | US-4 | S-16, S-17, S-20, S-21, S-22, S-24 | T-36, T-37 | DOC-09 |
| FR-35 | US-4 | S-18 | T-38 | DOC-09 |
| FR-36 | US-4 | S-20, S-47 | T-26 | DOC-04 |
| FR-37 | US-4 | S-21 | T-27 | DOC-04 |
| FR-38 | US-4 | S-23 | T-28 | DOC-09 |
| FR-39 | US-6 | S-35, S-36, S-39 | T-45 | DOC-08 |
| FR-40 | US-6 | S-37 | T-46 | none: nothing visible changes |
| FR-41 | US-6 | S-35, S-36 | T-47 | DOC-02 |
| FR-42 | US-6 | S-35, S-38 | T-48 | DOC-08 |
| FR-43 | US-6 | S-37 | T-49 | none: nothing visible changes |

**Completeness check** (counted by script): 43 requirements, 47 scenarios, 49 test rows. Every requirement has at least one test row, every scenario is used, every acceptance scenario has a scenario.

---

## Assumptions

- #1604, #2162 and #2305 land before the lanes that touch the same files. Their changes were not read.
- Keys for OpenAI and Google and five minutes with the founder's ChatGPT account are there before 4 Jan.
- ChatGPT pictures work as the epic's sources describe **[U]**. If not, the founder decides (ADR D9).
- The numbers 4 pictures, 40 MB, 16 megapixels, 16 MB and 10 seconds are assumptions of the ADR, not measurements.
- The recorded answers for the **[U]** rows of T-12 need one real call per connection first. The lead makes these calls before lane C writes the row. They are not the proof for landing.
- No template section was removed.

## Clarifications

### 2026-12-27

- Q: Price or tokens? → A: Only pictures and tokens, no money (founder and Chief Architect, 14:16Z).
- Q: C-1, is input plus output the total? → A: Yes, it is a sum, not an estimate (Chief Architect's check).
- Q: C-2, a one-time job that runs again? → A: Accepted limit, one sentence in the guide (same).
- Q: The same file created and sent? → A: No rule live; after reopening the created one stays (same).
- Q: Provider's error text? → A: Log only, 300 characters, cleaned (same).
- Q: Text for Stop when the picture was finished? → A: As in "Error lines" (same).
- Q: C-3, C-4 and `message`? → A: Yes to `CreateImageResult`, `reason` plus `message` and the card texts; a model known to only create is refused before sending (Chief Architect, 14:52Z).
- Q: A chosen model that is missing from the list? → A: "Not checked" (lead, after attack round 1; for the Chief Architect to see, because ADR D3 said otherwise).
- Small choices made in this spec, open to objection: the log line for a sent request; `shown` is always no for WeCom, also after a successful upload; frame shapes 3:2 and 2:3; default file name from the description; 16 megapixels counted as 16,777,216; `message` next to `reason` in `image_failed`; audit event for a changed image model, as for the default model; "can't reach" without the sentence about charging, because nothing was sent.

