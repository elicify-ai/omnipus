Status: Approved

ADR: [ADR-20261227 — Create and change images](../architecture/ADR-20261227-create-and-change-images.md)

Author: architect, Claude Opus 5.6

# Feature Specification: Create and change images

**Changed by #2305, 2 January 2027** (fewer-permission-questions-2305-spec.md): A task with its Auto on runs the call; with its Auto off it waits for a person. In God Mode an agent's own Ask is lifted too. An agent's own Deny still counts.

**Created**: 2026-12-27
**Input**: founder answers and Chief Architect rulings of 27 and 28 Dec 2026 (ADR, "Context: already decided"); the agreed wireframe "Pictures in Omnipus: screens"
**Epic**: [#2310](https://github.com/elicify-ai/omnipus/issues/2310)
**Parallel map**: Chief Architect, 27 Dec 2026 ("Building order")
**Riders**: none named in the parallel map
**Agent tool field table**: "Agent parity"

The ADR holds the design and its reasons; "ADR D5" means decision D5 there.

**Certainty.** OpenRouter, ChatGPT and MiniMax (plan key) have recorded real answers (ADR, "Context"). Direct OpenAI, Google and MiniMax (normal key) follow official documentation and have no recorded real answer **[U]**. Their stand-ins use documented forms. **[U]** means a real answer for that connection or case was not measured. It does not mean the row is hidden.

---

## Overview

A person picks one image model in Settings. Then agents with the permission can make or change a picture when asked in normal words. The picture appears in the chat and in the Library, and can be changed again with one click. Usage counts pictures and, where reported, tokens. No money is shown.

## Existing Codebase Context

No GitNexus index here, so the impact was read from the code: **Inferred**. Each developer runs `impact` before editing a symbol and reports HIGH or CRITICAL.

| Symbol | Role | Expected risk |
|---|---|---|
| `pkg/agent/loop_run_turn_tools.go::deliverToolOutput`, `::guardAndDispatch`, `::recordToolResult` | Changed: a failed handover keeps the picture success; no waiting tool starts after Stop; only a created picture is withheld and not saved as chat media; the result line | High |
| `pkg/agent/hooks.go::cloneToolResult` | Changed: the copy for hooks copies the result object too | High |
| `pkg/agent/loop_media.go::resolveMediaRefsForTurn` | Changed: one required argument for the turn’s Library file read check | High |
| `pkg/session/transcript_effects.go::readTranscriptEffective`, `chat_history_reduce.go::historyReduceArchive`, `chat_history_build.go::PrepareChatHistoryIndex` | Changed: leave `image_call` out | High |
| `pkg/session/entry_stats.go::accumulateEntryStats`, `usage.go::AggregateUsage` | Changed: count pictures | Medium |
| `pkg/tools/send_file.go::Execute` | Its store-and-pin part becomes a shared helper | Medium |
| `src/lib/library-attachment.ts::addLibraryAttachment` | Reused as it is | Low |

---

## Contract Changes

Step 0, one commit, before any other code; the Chief Architect sees it first.

| Schema | New / changed | File | Carries (required unless it says otherwise) |
|---|---|---|---|
| `ImageModel` | new | `contracts/components/schemas/ImageModel.yaml` | `provider`, `model`, `state` (`ready`, `unavailable`), and only with `unavailable` a `reason` (`provider_missing`, `not_connected`, `address_changed`). With two causes the first of this order counts. `provider_missing` also stands for a stored provider that cannot make pictures. No origin is stored |
| `ImageModelUpdateRequest` | new | `…/ImageModelUpdateRequest.yaml` | `provider`, `model`, both required and not empty; nothing else |
| `ImageModelList` | new | `…/ImageModelList.yaml` | `groups`, may be empty. Each: provider id, provider name, `list_failed` (yes: not loaded or failed; no: `models` is the complete list, even if empty), `models`. Each model: id, name, optional `can_change`. **Absent means unknown, never "no"** |
| `ModelTokens` | changed | `…/ModelTokens.yaml` | Optional whole number `pictures`, 0 or more. `total` stays required; its description changes: with pictures it need not be the sum of the parts (dataset "Tokens", rows 3, 4, 6). Usage, `/stats/tokens` and the chat details use it |
| `MediaFrame` | text only, **both places** | `…/MediaFrame.yaml` and inline in `contracts/asyncapi.yaml` | `tool_call_id` is also present on created pictures |
| `ToolCall` | changed | `…/ToolCall.yaml` | Optional `media`: a non-empty list of ordinary `MediaPart` entries for finished calls on history pages and in session detail. No page thumbnails, full-entry media or new live frame |
| `ImageFailed` | new | inline in `contracts/asyncapi.yaml` (ADR-060, D4) | `error` = `image_failed`, `kind`, `reason`, `message`, `tool`; all required, nothing else allowed |
| `CreateImageResult` | new | inline in `contracts/asyncapi.yaml`, not in the result union, like `BashSessionResult` | `path`, `shown` (yes or no). Optional: `library_ref` (the existing `LibraryRef`) if there is one; `saved_as` (`PNG`, `JPEG`, `WebP`), the real type, only if it differs from the asked one |
| Routes | new | `contracts/openapi.yaml` | The four of "API and Data", with every status and `ErrorResponse`. `ConfigView` is an open map and stays |
| Generated | regenerated in the same commit | `pkg/api/generated/`, `src/lib/api/generated/`, `pkg/gateway/inboundschemas/` | `scripts/gen-contracts.sh`, then `make verify-contracts` |

`kind` is one of the seven in "Error lines". `reason` is the sentence for the person, `message` the instruction for the agent, as in `PermissionDenied`.

**How `CreateImageResult` travels** (Chief Architect, 27 Dec, 15:10Z, 15:31Z). `ToolResult` in `pkg/tools/result.go` gets one internal field, a pointer to this object, which is not itself saved as JSON. The tool sets it as soon as the file is saved; a failing registration, pinning or sending can't replace it. If it is set, the loop

1. sets `shown` at the handover that succeeds, not when it writes the result line;
2. writes the object as one JSON line, ended by a line break, at the top of the text for the agent. The text is then cleaned and shortened like every tool text, which stays as it is; at the normal limit of 64,000 characters the line survives (accepted limit for a much lower one: ADR). The 64,000 characters count inside the agent. Through the gateway (live, reconnect, reopening and history pages) a result is shown whole only while its JSON form is at most 51,200 bytes, so the line is checked there up to that size; a larger result is shown as the usual shortened stand-in;
3. leaves out the "Local artifact paths" note. The text does not mention `send_file`;
4. ends the text with one line that says whether the person sees the picture. If `shown` is yes, the line is "The picture is already shown, answer in one short sentence." (lead, 28 Dec: agents wrote too much under a finished picture). The lines for `shown` no never say that the picture arrived (FR-30) and do not ask for a short answer. The first line stays the JSON line of point 2.

For a picture in a Library, in web chat, the tool's own text ends with the line `link: omnipus://file/<workspace>/<path>` that every file tool gives (chat-links spec, same function), so the agent uses this link and writes none of its own. The line is there whether the picture is shown or not, it stands before the last line of point 4, and the screen never shows it, because it reads only the JSON line.

The app opens a plain text or the `text` of a saved `{media,text}` and takes the **first line that is a valid `CreateImageResult`**, so a warning above or a note below does no harm. Today's `savedResultText` can't open that object.

- `shown` = yes: handed over for sending without an error, also with no tab open. Always no for LINE, WeCom, apps without media and a Main conversation fed by an app.
- If Stop or a handover error kept a created picture from being sent, the saved call holds no `media`, so it cannot reappear. A failed bus handover logs one warning for every tool. In a Main conversation fed by an app the picture stays visible in the web chat, as today.
- A call that Stop has ended is `cancelled` and has no result; the app shows the "Stopped" line. If the call finishes before the hard cut, up to about 3 seconds after the click, the code records a success, as today: then `shown` is no and the "Saved, not shown" line appears.

## API and Data

| Route | Answers |
|---|---|
| `GET /api/v1/providers/image-model` | 200 `ImageModel`; 404 `{"error":"no image model"}` when none is chosen |
| `PUT` same address | 200 `ImageModel`; 400 with `field` (texts under "Machine-Verifiable Constraints"); 500 if it was not saved (nothing changed) or saved but not in use yet (code `saved_not_refreshed`) |
| `DELETE` same address | 204, also when none was chosen; 500 as above |
| `GET /api/v1/providers/image-models` | 200 `ImageModelList`; a failed live list is `list_failed` in its group, not an error |

All four have the same access rules as `/api/v1/providers/default-model`: 401 without sign-in, 503 under dev-mode bypass, both before any provider is asked or anything is changed. A changed pair written or removed by these routes records `provider.image_model.changed`. Saving does not reload the gateway.

**Saved, not in use.** PUT and DELETE return 500 with code `saved_not_refreshed` and `details.keys` naming the changed setting fields. The text is "the change was saved, but it is not in use yet; save again or restart the gateway to apply it". GET `/api/v1/config/pending-restart` lists them as `apply_failed`. The old running pair stays until a successful save or restart; the next successful save of any setting clears the pending entry. Saving the same pair again applies a pending save without checking the provider again or adding an audit event. Otherwise an unchanged pair is returned as it is, also when signed out; it does not write or reload. A 500 without this code means nothing was saved.

**Writing in other ways** (`PUT /api/v1/config`, `set_config`): the pair is checked only if it changes, and then as a whole. The first time needs both fields. Null clears it. An unrelated save never fails because of the image model, also when its provider is signed out. As for every default, a `PUT` of the whole `agents.defaults` without the pair removes it.

**Stored:** the pair `agents.defaults.image_creation_model`; the picture file; one `image_call` entry per picture (provider, model, reported token numbers).

### Agent parity: who can set and read what

| Object and property | User | Agent | If different, why |
|---|---|---|---|
| Image model: provider, model | Settings card, `PUT` | `set_config` on the pair, on one field, or on `agents.defaults` | Needs `set_config`, which no seeded agent holds. A person grants it on the agent's **Tools** tab (`PUT /api/v1/agents/{id}/tools`) |
| Image model: clear | Settings card, "Remove", `DELETE` | `set_config` with null on the pair | Same |
| Image model: read, with its state | Settings card, `GET` | `list_models`, field `image_model` | Needs `list_models` on the agent |
| Possible models | Picker, `GET …/image-models` | `list_models`, field `image_models` | Same |
| Pictures and tokens per model | Usage page | `get_usage`, field `pictures`, for every grouping | `get_usage` also groups by agent and by chat |

Parity test: `TestImageModel_AgentAndRESTParity` (T-15). Tool descriptions change in the same commit.

---

## User Stories & Acceptance Criteria

### User Story 1 — Make a picture (Priority: P0)

Wireframe part 1.

**Why this priority**: the feature. **Independent Test**: one connection, one picture.

1. **Given** an image model is chosen, **When** the agent starts a picture, **Then** a frame in the asked shape shows "Making the picture…".
2. **Given** the frame is on screen, **When** the picture arrives, **Then** it fills the same space, with file name, "Open in Library" and "Change this picture", and nothing the person reads moves.
3. **Given** a fresh installation, **When** an agent makes a picture, **Then** nobody is asked for permission.
4. **Given** a phone, **When** the picture is shown, **Then** it fits the screen and every link can be tapped.
5. **Given** only a keyboard, **When** the person tabs, **Then** picture and links can be reached and used.
6. **Given** a finished picture, **When** the chat reopens, reconnects or reaches it on an older page, **Then** it looks the same and appears once. Group chats show it as an ordinary attachment, without a waiting frame or "Change this picture".

### User Story 2 — Change a picture (Priority: P0)

Wireframe part 2.

**Why this priority**: goal of the epic. **Independent Test**: change one file.

1. **Given** a created picture, **When** the person selects "Change this picture", **Then** it is attached to the message box and typed text stays.
2. **Given** the attached picture, **When** the person sends "Make the boat blue", **Then** a new file appears and the original file is unchanged.
3. **Given** a photo sent by the person or picked from the Library, **When** they ask for a change, **Then** it works the same way.
4. **Given** an attached Library file, picture or PDF, **When** the message is sent, **Then** the agent knows its real path; if the file can no longer be used, the agent is told to ask for it again.
5. **Given** a document preview, a screenshot, or a picture outside a Library, **When** it is shown, **Then** there is no "Change this picture".

### User Story 3 — Pictures as part of bigger work (Priority: P1)

Several pictures in one reply stay small (wireframe part 3).

**Why this priority**: comfort. **Independent Test**: a reply with two pictures.

1. **Given** a reply with two or more created pictures, **When** it is shown, **Then** they form one small row with "3 pictures" and "Open in Library"; opening one shows its own "Open in Library" and "Change this picture". One picture is shown large. One reply is one turn of the agent, however many bubbles it has.
2. **Given** the agent also sent the same file as an attachment, **When** the chat is reopened, **Then** the created picture is the one that remains, with its link.

### User Story 4 — Something goes wrong (Priority: P0)

One small line says what happened and what to do (wireframe part 4).

**Why this priority**: pictures cost money. **Independent Test**: a stand-in that fails in each way.

1. **Given** no picture could be made, **When** the reply is shown, **Then** the matching line from "Error lines" appears.
2. **Given** the connection dropped, **When** the person selects "Try again", **Then** a normal message asks for this one picture again.
3. **Given** the complete answer has not come before the request ends, **When** the person presses Stop, **Then** no file appears and the "Stopped" line is shown.
4. **Given** the complete answer came before the request has ended, **When** the person presses Stop, **Then** the picture is in "images" but never shown. Pictures shown before stay; waiting ones are not started.
5. **Given** the picture is saved but cannot be shown, **When** the reply ends, **Then** the line says so and leads to the Library.
6. **Given** a finished picture cannot be saved, **When** the reply ends, **Then** the line says it may be charged, and it is counted.
7. **Given** the provider sent another file type than asked, **When** the picture is shown, **Then** the line names the real file.
8. **Given** a model that is known to only create, **When** the person asks for a change, **Then** nothing is sent and the line leads to the setting; if nothing is known, the provider decides.

### User Story 5 — Choose the image model (Priority: P0)

Wireframe part 5.

**Why this priority**: nothing works without it. **Independent Test**: Settings only.

1. **Given** nothing is chosen, **When** Settings, Providers opens, **Then** the card "Image model" sits right below "Default model" and says that agents can't make pictures yet.
2. **Given** connected providers, **When** the list opens, **Then** it shows only those, only models that make pictures, and one entry "ChatGPT images" for the ChatGPT sign-in.
3. **Given** a chosen model, **When** its provider is signed out, **Then** the card says to sign in again; when it gets another address, that it can't be used any more; before a provider is removed, the person is warned; a model that is only missing from the list may still work.
4. **Given** OpenRouter's list can't be loaded, **When** the list opens, **Then** it says so and takes a typed model id for OpenRouter, shown as "Not checked".
5. **Given** a settings file from before, with the old image fields, **When** Omnipus starts, **Then** it starts normally and no image model is chosen.
6. **Given** a chosen model, **When** the person selects "Remove", **Then** the card says "Not chosen" and agents can't make pictures.
7. **Given** an agent that a person gave `set_config` and `list_models`, **When** it sets, reads or clears the image model, **Then** the result and the refusals are the same as on the screen.

### User Story 6 — Find and count pictures (Priority: P1)

Wireframe part 6.

**Why this priority**: trust. **Independent Test**: one picture.

1. **Given** created pictures, **When** the Library opens, **Then** they are in the folder "images" and can be downloaded.
2. **Given** pictures and reported tokens, **When** Usage opens, **Then** the model's row shows both, added up over all agents.
3. **Given** pictures but no reported tokens, **When** Usage opens, **Then** the model row stays and says "tokens not reported"; the top token cards show a dash read as "not reported", never 0.
4. **Given** pictures were made, **When** the person looks at chats and group chats, **Then** the number of messages and the group's cost are unchanged.

### User Story 7 — Chat apps and work without a person (Priority: P1)

**Why this priority**: same tool, other places. **Independent Test**: one app that shows pictures, one that can't.

1. **Given** an app that can receive pictures, **When** the picture is ready, **Then** it is sent into the conversation.
2. **Given** an app that can't, **When** the picture is ready, **Then** the agent says it is saved and never claims that it arrived.
3. **Given** a scheduled task, **When** it makes a picture, **Then** nobody is asked and the file is saved.

### User Story 8 — Choose and use every named connection (Priority: P0)

**Why this priority**: the founder named the connections. **Independent Test**: one connection at a time.

1. **Given** OpenRouter, ChatGPT sign-in, MiniMax Token Plan, OpenAI with a key, Google with a key or MiniMax with a normal key, **When** it is connected at its original address, **Then** its image models are offered. Test create and change against the row’s recorded or documented answer. A model known to only create refuses a change before sending. A documented stand-in is not real-account proof.
2. **Given** a provider with no image row, **When** the list opens, **Then** it is not offered.

---

## Error lines

Exact texts; the rest of this spec names them by their "When". `{provider}` is the short sentence name in the connection table, `{model}` the stored id, `{n}` the place in the list. Provider error text never gets into `image_failed`. The link depends on the kind only. "Choose an image model" opens `/settings?tab=providers&row=image-model`; "Open provider settings" opens `/settings?tab=providers`.

| Kind | When | Text for the person | Link |
|---|---|---|---|
| `not_set_up` | No model chosen | I can't make pictures yet: no image model is chosen. | Choose an image model |
| `not_set_up` | Provider removed | I can't make pictures with {provider}: it is no longer connected. | Choose an image model |
| `not_set_up` | No picture support: the stored provider is set up but has no image row (S-44, a pair written by hand); {provider} is then its stored id | I can't make pictures with {provider}: it doesn't offer image models. | Choose an image model |
| `not_set_up` | Own address | I can't make pictures with {provider}: it uses its own address, and pictures only work with the original one. | Choose an image model |
| `not_set_up` | Can only create: starting picture, model known to only create | {model} can only create pictures, not change them. Choose another image model. | Choose an image model |
| `sign_in_again` | ChatGPT sign-in ended | Your ChatGPT sign-in has ended, so I can't make pictures. Sign in again. | Open provider settings |
| `sign_in_again` | Signed out here: no sign-in or key stored, noticed before sending | {provider} is signed out in Omnipus, so no picture was made. Sign in or enter the key again. | Open provider settings |
| `sign_in_again` | Key rejected | {provider} did not accept the saved key, so I can't make pictures. Enter a new key. | Open provider settings |
| `no_credit` | Out of credit | {provider} says your account is out of credit. Top it up, or choose another image model. | Choose an image model |
| `plan_used_up` | Plan used up: the connection is a plan (ChatGPT, MiniMax) and the answer says so | Your {provider} plan has no pictures left for now. Wait, or choose another image model. | Choose an image model |
| `refused` | Content rules | {provider} declined this picture because of its content rules. Describe it differently and ask again. | none |
| `connection_dropped` | Not reached: certain that nothing was sent | I can't reach {provider}, so no picture was made. Check your network or proxy. | Try again |
| `connection_dropped` | Dropped: while or after sending, unclear whether it was sent, or the transfer breaks off before the answer is complete | The connection to {provider} dropped before the picture arrived. It may have been charged, so I didn't try again. | Try again |
| `connection_dropped` | Timeout | The complete picture from {provider} did not arrive within 11 minutes. It may have been charged, so I didn't try again. | Try again |
| `other` | Too many requests | {provider} is getting too many requests right now. Wait a moment, then ask again. | none |
| `other` | Provider error | {provider} answered with an error. The picture may have been charged, so I didn't try again. | none |
| `other` | Complete answer, but no usable picture | {provider} did not send a usable picture. It may have been charged, so I didn't try again. | none |
| `other` | Folder check failed | I can't save files in this folder, so I didn't ask for a picture. Check that the folder can be written to. | none |
| `other` | Starting picture, the only one | I can't use the starting picture: {reason}. | none |
| `other` | Starting picture, one of several | I can't use starting picture {n}: {reason}. | none |
| `other` | Starting pictures, too many or too large together | I can't use the starting pictures: {reason}. | none |
| `other` | Not saved | The picture was made and may be charged, but I couldn't save it. | none |

**Which row counts.** A failed check before sending has its own row. After that, "Not reached" always wins if it is certain that nothing was sent (address not found, or connection never opened), also at a timeout. A missing log line is no proof. The rows on key, sign-in, credit, plan, content rules and too many requests count only if the answer says so. In every other case it may have been charged.

`{reason}` is one of: "the file can't be opened", "it is not a PNG, JPEG or WebP picture", "it is larger than {limit} MB", "together they are larger than {limit} MB", "at most 4 are possible". Use the effective limit of the connection. A path the agent may not read gives `permission_denied`, as for `send_file`.

**Lines that are not failures** (small grey line, no `image_failed`):

| When | Text | Link |
|---|---|---|
| Stopped: every call that Stop has ended | Stopped. The picture may still be charged. If it was finished and saved, it is in the folder "images". | none |
| Saved, not shown: `shown` is no and this chat shows no picture of the call, whether a technical reason or Stop kept it from being shown (one sentence for both, no field tells them apart) | The picture is saved as {path}, but it isn't shown here, for example because you pressed Stop. It may be charged. | Open in Library, if it is in one |
| Other file type | The provider sent a {type}, so I saved it as {file}. | none |

**Unreadable picture result.** For a recognized `image_failed` result with an unknown kind and a readable `reason`, show that reason without a link. If the screen cannot read a result and has no safe reason, show "I couldn't read the picture result." with no link. Never show the raw result or the agent's `message`.

**For the agent** (`message`): after sending, "The picture may already be charged. Do not try again unless the user asks." Before sending, "No picture was requested. Tell the user what to do." For `not_set_up` it adds "Settings, Providers, Image model".

**Settings card.** The first row that fits counts:

| # | Case | Decided from | Text |
|---|---|---|---|
| 1 | No pair | the setting | Not chosen. Agents can't make pictures yet. |
| 2a | Signed out | `reason` `not_connected` | {provider} is signed out. Sign in again, or choose another image model. |
| 2b | Own address, provider missing | the other two values of `reason` | Can't be used any more. Choose another image model. |
| 3 | List failed or not loaded, or a provider without a list | `list_failed` | Not checked |
| 4 | List loaded, model not in it | `models` | Not in {provider}'s list. It may not work. |
| 5 | `can_change` yes | `models` | Can create and change pictures |
| 6 | `can_change` no or absent | `models` | Can create pictures. Absent does not mean that changing is refused |

Fixed lists (Google, MiniMax, OpenAI, ChatGPT) always count as loaded; otherwise the last load must have worked. Card and tool use this one source.

With a chosen model, always (also when the model is not ready): "Your descriptions and starting pictures are sent to this provider." While no model is chosen: "Your descriptions and starting pictures are sent to the provider you choose." List failure, inside the OpenRouter group: "Could not load OpenRouter's list. Enter a model id instead." A chosen model has the actions "Change" and "Remove".

---

## UI Screens and States

| Screen | Loading | Empty | Error | Partial | Success |
|---|---|---|---|---|---|
| Created picture | Frame with "Making the picture…" | – | One error line instead of the frame | "Saved, not shown" line | Picture, file name, links |
| Row of pictures | A frame per running picture | – | Finished pictures stay; the error line stands below the row | – | Thumbnails, "{n} pictures", "Open in Library" |
| Card "Image model" | As "Default model" | "Choose" | "Settings card" | "Settings card" | Provider, model, "Change", "Remove", what it can do |
| List of models | As "Default model" | Says to connect a provider first | List failure text and text field, in the OpenRouter group only | Other connections stay selectable | Groups per connection |
| Usage | As today | No tokens and no pictures | As today | "tokens not reported" | Tokens and "3 pictures" |

**Sizes.** Frame as in S-01, never wider than the message. The picture is not cut. Thumbnails are 92 × 92 px; the row wraps.

## User Journey

Choose the image model (US-5), ask for a picture (US-1), change it (US-2), find it in Library and Usage (US-6). If something fails, one line says what to do (US-4).

## Accessibility and Keyboard

- Tab order: picture, "Open in Library", "Change this picture". Enter opens or activates; Escape closes the enlarged picture and returns to it.
- The picture’s text alternative is its file name. Announce "Making the picture…" once when the live frame starts and "Picture ready." once when a picture is shown. If a failure, Stop or saved-only line is shown instead, announce that line once, not a second ending. Do not announce old messages.
- "Change this picture" closes the viewer, if open, and moves the focus to the message box; selecting it twice attaches the file once.
- Each thumbnail in a row is a button with its file name. It opens the existing viewer (`MediaLightbox.tsx`) and the focus goes into it; its toolbar gets "Open in Library" and "Change this picture" for this picture, only when the caller hands them in; opened from the Library, a diagram or preview pages it stays as it is. If the focus is on a picture when the row forms, it stays there; if a frame fails, it goes to the link of its error line, else to the next picture, else to the message box.
- Error links, model list, text field and "Remove" work with Tab and Enter. At 360 px width and at 200 % zoom nothing is cut off and nothing scrolls sideways.

## Design-System Components

No new catalogued component. The card reuses `Card`, `Button` and `ModelSelector` like `DefaultModelCard.tsx`. `ModelSelector` takes free text only for an empty list, so the card adds the existing `Input` and `Label` for OpenRouter. Picture, viewer, copy, share and download are those of `AssistantMediaItem.tsx`; error lines use the parts of #1604.

## Security and User Promises

- **For security-lead:** tool policy, stored keys and sign-in, starting pictures and announced paths, the new outgoing connection, provider text in the log.
- **Promise that changes:** descriptions and starting pictures go to the image provider, which can differ from the chat provider. The card and `docs/security.md` say so.
- **Promise that stays:** a key only goes to the provider's original address. `deny` and `ask` count as for every tool: with God Mode on, a **global** Deny or Ask does not count, an agent's own does.

---

## Behavioral Contract

Primary: FR-01, FR-19 to FR-23, FR-39. Errors: FR-29, FR-34, FR-35, FR-38. Boundaries: FR-21, FR-36, FR-37.

## Edge Cases

- What happens when no name is given? Expected: it comes from the description (lower case, hyphens, at most 40 characters); without usable letters it is "picture".
- What happens when the image model is changed while a picture is being made? Expected: the running one finishes with the old model.
- What happens when a row is split at the border of an older page? Expected: two rows until both pages are loaded (accepted limit).

All other accepted limits: ADR, "Accepted limits".

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not switch to another provider or key (FR-14), show, store or read any price (founder), replace a file (FR-21), open an address from a provider (FR-17) or give its error text to the chat or the model (FR-18).
- Not in this version: drawing on a picture, variants, a gallery, a model per agent, other providers, videos, a spending limit.

### Machine-Verifiable Constraints

**Requests to the provider:** 1 per tool call, 0 if a check fails or Stop comes before sending; never more.

**Error messages of the setting:** 400 with `field`: `provider` "provider is required", "provider not configured" (unknown), "provider not connected" (signed out), "provider cannot make pictures", "provider uses its own address"; `model` "model is required", "model must be at most 256 characters".

**Limits:**

| What | Limit |
|---|---|
| Whole picture request, the answer's content included, without the sign-in refresh | 660 s |
| Check, save and count after the answer | Check and count together for at most 10 s, no network. Always try saving; a stuck disk can take longer |
| Starting pictures | At most 4. Use the smaller of the connection’s limit below and `GetMaxMediaSize` (20 MB by default) per file, and the smaller of its total limit and 40 MB together. Check size in bytes after opening all files. There is no starting-picture pixel limit |
| Created picture | `GetMaxMediaSize`, and at most 16 megapixels (16,777,216 pixels, so 4096 × 4096 passes) |
| Whole answer | Encoded size of the largest allowed picture plus 16 MB |
| Token number | Whole, 0 to 1,000,000,000; anything else counts as not reported |
| Provider error text in the log | 300 characters, after the existing cleaning of secrets |
| Movement of the reading place | At most 1 px, as in the chat history spec |

**Connection names and limits.** Use the list name only in the picker. Use the short name in sentences. MB means 1,048,576 bytes.

| Connection | List name | Sentence name | Effective default limit: each / together |
|---|---|---|---|
| `openrouter` | OpenRouter | OpenRouter | 20 MB / 40 MB |
| `openai-chatgpt` | ChatGPT | ChatGPT | 20 MB / 40 MB |
| `minimax-coding-plan` | MiniMax Token Plan (minimax.io) | MiniMax | 20 MB / 40 MB (connection total 47 MB) |
| `openai` | OpenAI | OpenAI | 14 MB / 40 MB |
| `google` | Google | Google | 14 MB / 14 MB |
| `minimax` | MiniMax (minimax.io) | MiniMax | 20 MB / 40 MB (connection total 47 MB) |

## Integration Boundaries

- **Image providers.** Out: description, starting pictures, shape, quality, model. In: the picture and up to three token numbers. One row per connection (ADR D2). Development stand-ins use recorded answers or answer forms from official documentation.
- **Chat model.** Out: the tool result, and the picture if that model can read pictures.
- **Chat apps.** Out: the file, through the existing sending path.

---

## Ambiguity Warnings

C-1 to C-4 and C-6 are decided.

| # | What's ambiguous | Likely assumption | Question to resolve |
|---|---|---|---|
| C-5 | Error kinds and answer forms not verified in real calls **[U]** | A known case must match a recorded or documented answer; unknown errors are `other` | Confirm the unmeasured refusal, credit and plan cases in the follow-up. For an unexpected success answer, follow FR-22; never retry automatically |
| FR-32 | A foreign Library reference may be refused before the file is identified | Never announce a path | Settled, Chief Architect, 28 Dec 04:52Z: keep the existing unavailable notice (S-12) |
| FR-29 | The same file can appear under two references on two history pages | Dedupe on each page; join a matching live or replay item rather than appending it | Confirm how the client treats different references to the same file when both pages are open |

---

## BDD Scenarios

US-1.2 = User Story 1, Acceptance Scenario 2. "Stand-in" is a local server in the place of the provider.

### Feature: Make a picture

**S-01 Waiting frame in the asked shape** — US-1.1, Happy
- **Given** a chat with a chosen image model
- **When** the agent calls the tool with shape `<shape>`
- **Then** a frame of `<size>` with "Making the picture…" stays until the call ends

| shape | size |
|---|---|
| square, or none given | 300 × 300 px |
| landscape | 300 × 200 px |
| portrait | 200 × 300 px |

**S-02 The picture takes the frame's place and nothing moves** — US-1.2, Happy
- **Given** the person has scrolled up and the frame is above the line they read
- **When** the picture arrives
- **Then** the frame keeps its height, the line moves by at most 1 px, and file name, "Open in Library" and "Change this picture" are below the picture

**S-03 No question on a fresh installation** — US-1.3, Happy
- **Given** a new Main agent and a new Worker, Auto-approve on or off
- **When** each makes a picture
- **Then** no permission card appears and the file exists

**S-04 A stricter permission counts** — US-1.3, Alternate
- **Given** the permission `<policy>` and Auto-approve `<auto>`
- **When** the agent calls the tool
- **Then** `<result>`

| policy | auto | result |
|---|---|---|
| ask | on | no card, picture is made |
| ask | off | card; nothing is sent before the yes |
| ask, scheduled run | off | refused, nothing is sent |
| deny | on or off | the agent does not get the tool, nothing is sent |
| global deny, God Mode on, the agent itself allows | – | picture is made, as for every tool today |
| the agent's own deny, God Mode on | – | the agent does not get the tool |

**S-05 Phone** — US-1.4, Happy
- **Given** a screen 360 px wide with touch
- **When** a created picture and a row of three are shown
- **Then** nothing scrolls sideways and every link and thumbnail has a touch area of at least 44 × 44 px

**S-06 Keyboard** — US-1.5, Happy
- **Given** a created picture
- **When** the person uses only the keyboard
- **Then** it works as in "Accessibility and Keyboard"

**S-07 Same after reopening** — US-1.6, Alternate
- **Given** a reply with one created picture, a reply with three, a failed call and a stopped call
- **When** the chat is `<way>`
- **Then** each looks the same as live (way: reconnected, reopened, reached by scrolling up through older pages). Ordinary screenshots and sent files also come back once. Page thumbnails keep their existing path. The created picture keeps the same link. A group chat shows the picture like any file, without a waiting frame or a change link.

**S-48 Another shape than asked** — US-1.2, Edge
- **Given** the shape `<asked>` was asked, and the answer has 1536 × 1024 pixels
- **When** the picture is saved
- **Then** the text for the agent `<line>`, the screen shows the picture without a line about it, and no second picture is made

| asked | line |
|---|---|
| square | holds "The picture is 1536 × 1024, not square." |
| landscape | holds no such line |

### Feature: Change a picture

**S-08 "Change this picture" attaches the file** — US-2.1, Happy
- **Given** the text "for my card" is in the message box
- **When** the person selects "Change this picture"
- **Then** the file is attached once, the text stays, the box has the focus

**S-09 A change makes a new file** — US-2.2, Happy
- **Given** `images/red-boat.png`
- **When** the agent changes it and asks for the same name
- **Then** `images/red-boat (1).png` exists and `red-boat.png` is the same, byte by byte

**S-10 Photo sent by the person or from the Library** — US-2.3, Alternate
- **Given** a PNG, JPEG or WebP that was sent, or picked from the Library
- **When** the agent changes it
- **Then** the provider receives exactly its content and a new file is saved

**S-11 The agent is told the real path** — US-2.4, Happy
- **Given** `images/boat.png` or `documents/offer.pdf` in the Library of this chat's workspace
- **When** the person attaches it and sends the message
- **Then** the message for the agent holds `[user uploaded: <file>]` for either Library reference form and `read_file` of this turn can open that path

**S-12 A file that can't be used** — US-2.4, Error
- **Given** an attached Library file that is deleted, a folder, not readable for this turn, or in another workspace
- **When** the message is sent
- **Then** no path is announced. A file in the Library of this chat's workspace that is gone, stranded or cannot be read gets `[attached file can't be used: <name>. Ask the user to attach it again.]`. A file in another workspace's Library always gets `[attachment unavailable: <name>]`, whether it exists there or not, so the text gives nothing away. A reference to another workspace is refused before the file is looked up and gets the same text. If this turn may really read a file in another workspace, S-11 applies (Chief Architect, 28 Dec 04:52Z)

**S-13 No link where it does not belong** — US-2.5, Edge
- **Given** document preview pages, a browser screenshot, a file sent with `send_file`, or a created picture outside a Library
- **When** it is shown live and after reopening
- **Then** there is no "Change this picture" link

### Feature: Several pictures

**S-14 Row or large** — US-3.1, Happy
- **Given** a reply with `<n>` created pictures, live and after reopening
- **When** it is shown
- **Then** `<n>` = 1 is large; 2 and 3 are one row with "{n} pictures" and "Open in Library" (the folder); an opened thumbnail has both actions for its own picture; a screenshot in the same reply is not counted
- **And** with the calls finished, failed, finished and text between them, there is still one row of exactly those two pictures with one error line below it, and a picture of the next turn is not in it

**S-15 Created and also sent** — US-3.2, Edge
- **Given** the agent created a picture and also sent the same file
- **When** the chat is reopened
- **Then** the file is there once, as the created picture with "Change this picture"

### Feature: Something goes wrong

**S-16 One line per reason** — US-4.1, Error
- **Given** each case of the table in "Error lines"
- **When** the reply ends
- **Then** exactly that text and link appear, live and after reopening

**S-17 The link follows the kind, not the text** — US-4.1, Edge
- **Given** a failure of kind `refused` whose text contains "Try again" and "Choose an image model"
- **When** it is shown
- **Then** it has no link

**S-18 "Try again" asks for this one picture** — US-4.2, Alternate
- **Given** one picture was made and a second, with starting pictures, landscape, high quality and a name, was dropped
- **When** the person selects "Try again"
- **Then** one normal message goes to the failed picture’s chat. The first line is `Make this picture again:` and the second is the original description. Add only fields that were given, in this order: `Shape: `, `Quality: `, `Name: `, then one `Starting picture: ` line per path in its original order. Do not add a final newline or change the draft.
- **And** the agent reads it freely, like any message (accepted limit); a starting picture that is gone gives its error line
- **But** without the click nothing is sent

**S-19 No repeat by itself** — US-4.2, Error
- **Given** the stand-in answers with a drop before or in the middle of the answer, a timeout, 429, 500, or 307 and 308 to a second server
- **When** the agent makes one picture
- **Then** the stand-in has counted exactly 1 request, the second server 0
- **And** two calls one after the other use two different connections

**S-20 Stop before the complete answer** — US-4.3, Alternate
- **Given** the stand-in holds the last byte until after the hard cut
- **When** the person presses Stop
- **Then** there is no file, no counted picture, and the "Stopped" line

**S-21 Stop after the complete answer** — US-4.4, Edge
- **Given** the complete answer is there before Stop, or comes after it but before the hard cut
- **When** the person presses Stop
- **Then** the file exists and one picture is counted, but none is sent to the chat or the chat app, and none appears after reconnecting or reopening; the line is "Saved, not shown" if the call ended before the hard cut, otherwise "Stopped"
- **But** what was handed over for sending before Stop is not taken back

**S-22 Saved, not shown** — US-4.5, Error
- **Given** the picture is saved, and registering, pinning or sending fails
- **When** the reply ends, and again after reopening
- **Then** the call is a success, the "Saved, not shown" line appears with `images/red-boat.png` and "Open in Library", and the agent knows that the picture exists

**S-23 Finished, not saved** — US-4.6, Error
- **Given** a valid picture and a disk that is full when writing
- **When** the reply ends
- **Then** the "Not saved" line appears, one picture is counted and no part of a file is left

**S-24 Other file type** — US-4.7, Alternate
- **Given** the name `red-boat.png`
- **When** the answer is a JPEG
- **Then** the file is `red-boat.jpg` and the "Other file type" line names both

**S-25 A large extra field** — US-4.1, Edge
- **Given** a valid picture of 1 MB and an unknown extra field of 8 MB
- **When** the picture is made
- **Then** it succeeds, and nothing of the field is in the chat record, the log or a request to the chat model

**S-26 Checks before paying** — US-4.1, Error
- **Given** a row marked refused in the datasets "Names" and "Starting pictures", a folder that can't be written, no model, signed out, or an own address
- **When** the agent calls the tool
- **Then** the stand-in has counted 0 requests

**S-46 A model that can only create** — US-4.8, Error
- **Given** a chosen model for which `can_change` is `<known>`
- **When** the agent calls the tool `<call>`
- **Then** `<result>`

| known | call | result |
|---|---|---|
| no | without a starting picture | picture is made |
| no | with a starting picture | 0 requests, nothing counted, the "Can only create" line with its link, live and after reopening |
| absent, list not loaded yet, or the last load failed | with a starting picture | sent once; the provider decides |
| yes | with a starting picture | sent once |

**S-47 Stop with several pictures** — US-4.4, Edge
- **Given** one turn with three picture calls: the first is shown, the second is being made, the third waits; also try a waiting shell call
- **When** the person presses Stop
- **Then** the first stays, the second follows S-20 or S-21, and no waiting call starts. A waiting shell command does not run. Only created pictures are withheld from handover and the chat record if an already started call finishes after Stop.

### Feature: Choose the image model

**S-27 Card and choice** — US-5.1, Happy
- **Given** nothing is chosen
- **When** the person picks a model on the card, including a connected direct OpenAI, Google or MiniMax row, then restarts Omnipus
- **Then** the card, right below "Default model", was in case 1 before and shows provider and model after the save and restart. The next picture uses the new pair without any restart. No origin badge or warning appears on the card for a row from documentation.

**S-28 What the list shows** — US-5.2, Happy
- **Given** OpenRouter, both MiniMax connections and the ChatGPT sign-in connected, Google not, and OpenAI with an own address; then connect Google and OpenAI at their original addresses
- **When** the list opens
- **Then** the first list has OpenRouter, both MiniMax groups with their own list names, and the single entry "ChatGPT images", but neither Google nor OpenAI. The next list also offers Google and OpenAI.

**S-29 No longer available** — US-5.3, Error
- **Given** a chosen model
- **When** `<change>`
- **Then** the card shows `<case>` of "Settings card"

| change | case |
|---|---|
| the provider is removed | 1; the removal dialog named the image model |
| the provider is signed out, also while the list fails | 2a |
| the provider gets its own address | 2b |
| the list fails | 3 |
| a loaded list, also an empty one, lacks the model | 4 |
| sign-in and list are back, including a row from documentation | 5 or 6, without an origin warning |
| the change was written but is not in use (`saved_not_refreshed`) | not a successful apply; say how to apply the saved change. The old model stays in use |

**S-30 OpenRouter's list fails** — US-5.4, Error
- **Given** the live list can't be loaded and Google is connected
- **When** the person types a model id in the OpenRouter group and saves
- **Then** it is saved with provider OpenRouter without a call to the provider, the card is in case 3, and Google's models stay selectable

**S-31 Old settings file** — US-5.5, Edge
- **Given** a file with `image_model`, `image_model_fallbacks` and the old variable set
- **When** Omnipus starts
- **Then** it starts, no image model is chosen, all other settings are unchanged

**S-32 Same check for every writer** — US-5.7, Error
- **Given** an unknown provider, one without pictures, not connected or with an own address, an empty model, or only one field when none was chosen
- **When** it is written through the screen's address, the general settings address or `set_config` (pair, one field, whole section)
- **Then** each refuses with the same text, and the stored pair is unchanged
- **But** with a signed-out provider an unrelated setting can still be saved in each of these ways, and the pair can be cleared

**S-33 An agent sets, reads and clears** — US-5.6, US-5.7, Alternate
- **Given** an agent to which a person gave `set_config` and `list_models` on its Tools tab, and no image model was ever chosen
- **When** it sets, reads and clears the pair through its real tools
- **Then** the screen shows the same each time, and the agent reads what the person set or removed there
- **But** without `set_config` it can't write, and without `list_models` it can't read

### Feature: Find and count

**S-34 In the Library** — US-6.1, Happy
- **Given** a created picture in a workspace chat
- **When** the person selects "Open in Library"
- **Then** the Library opens at `images/red-boat.png` and the download has the same content

**S-35 Tokens and pictures in one row** — US-6.2, Happy
- **Given** agent A made 2 pictures and agent B 1 with a model that A also chats with
- **When** Usage opens
- **Then** the model has one row with all reported tokens and "3 pictures"

**S-36 Tokens not reported** — US-6.3, Edge
- **Given** the answers of dataset "Tokens"
- **When** Usage opens
- **Then** the row shows the dataset’s text; a page with only such pictures is not empty. When the page has pictures and no reported token total, its top token cards show a dash, read as "not reported".

**S-37 Nothing else counts it** — US-6.4, Edge
- **Given** a chat and a group chat with known message count, group cost and last-used model
- **When** a picture is made in each
- **Then** these are as after any other tool call, and recap, history pages and `inspect_session` show no extra entry

**S-38 The agent's usage tool** — US-6.2, Alternate
- **Given** the pictures of S-35
- **When** an agent asks `get_usage` by model, by agent and by chat
- **Then** `pictures` is 3 for the model, 2 and 1 for the agents, and adds up to 3 over the chats

**S-39 Counting fails** — US-6.2, Error
- **Given** the entry can't be written
- **When** a picture is made
- **Then** it is saved and shown as usual, and the log names the failure

### Feature: Chat apps, scheduled work, connections

**S-40 Apps that show it** — US-7.1, Happy
- **Given** a chat through Telegram or Discord
- **When** the picture is ready
- **Then** it is sent once to that conversation

**S-41 Apps that can't** — US-7.2, Error
- **Given** a chat through LINE, WeCom with a failed upload, or IRC, or a Main conversation fed by an app
- **When** the picture is ready
- **Then** the agent is told that it is saved and did not or may not have arrived, never that it is shown; for the Main conversation also how to send it

**S-42 Scheduled** — US-7.3, Alternate
- **Given** a scheduled task and Auto-approve off
- **When** it runs with nobody present
- **Then** no question is asked and the file is in "images" of the task's working folder

**S-43 Create and change with every connection** — US-8.1, Happy
- **Given** a recorded real answer for OpenRouter, ChatGPT and `minimax-coding-plan`, or official documentation for OpenAI key, Google key and `minimax` **[U]**
- **When** the stand-in receives a create request and, where supported, a change request
- **Then** address, method, sign-in, shape, quality and starting pictures match that row. The file is valid and any token numbers are read as reported. An unexpected success answer is not retried. It reports a possible charge and logs one end line without keys, pictures or the person’s text.

**S-44 No row, not offered** — US-8.2, Edge
- **Given** a provider with no image row based on a recorded real answer or official documentation
- **When** the list is opened, or the connection is written or used in another way
- **Then** it is not offered, and refused as "provider cannot make pictures"
- **But** a connection with a row is offered when connected at its original address. If measurement or documentation says it can only create, a starting picture is refused as in S-46. If the source is silent, leave `can_change` absent and let the provider decide.

**S-45 Provider text only in the log** — US-4.1, Error
- **Given** an error answer of 5,000 characters with harmless text, the saved key within the first 300, and a second key that crosses character 300
- **When** the call fails
- **Then** the log has at most 300 characters of it, with the harmless text and no part of a key, and neither chat nor chat model gets any of it

---

## Functional Requirements

**Tool and permission**
- **FR-01**: There MUST be one tool, `create_image`, with `prompt` (required), `images`, `shape`, `quality` and `name`. No shape means square, no quality means medium. An unknown value is refused before anything is sent.
- **FR-02**: The global ceiling MUST be `allow`. New Main and Worker agents and the five ordinary built-in agents get `allow`; Omnipus, Judge and PlanSupervisor get `deny`. The agent MUST see name and short description from the start of a chat.
- **FR-03**: Permissions MUST behave as in S-03, S-04 and S-42.

**Setting**
- **FR-04**: One pair of provider and model MUST apply to all agents. A successful save MUST take effect on the next picture without reload and survive a restart. `saved_not_refreshed` MUST follow "API and Data". With no pair or after removal, the tool remains available under its normal policy and reports "No model chosen" instead of sending a request.
- **FR-05**: Every writer MUST use the same check with the same texts, only when the pair changes, without a network call.
- **FR-06**: The old fields and the old variable MUST have no effect and MUST NOT stop the start; no code reads them.
- **FR-07**: Removing a provider MUST name the image model in the dialog and clear the pair.
- **FR-08**: Offer a connected provider at its original address only if it has an image row from a recorded real answer or official documentation. The first landing includes OpenAI with a key, Google with a key and MiniMax with a normal key even before real tests. `can_change` follows the evidence for that row; silent means unknown. Using a picture only as a reference to a person does not count as changing. The list, setting, tool and `set_config` use the same rows. OpenRouter’s list is live, the others are fixed, and ChatGPT is one entry. OpenRouter MUST list only models whose `supported_parameters` name `aspect_ratio`; if none remain, the list counts as failed. A failed list allows a typed id for OpenRouter only.
- **FR-09**: The card MUST follow "Settings card". "Remove" MUST clear the pair.
- **FR-10**: `image-model` and `image-models` MUST never be accepted as provider names.
- **FR-11**: An agent with `set_config` and `list_models` MUST be able to do what the table "Agent parity" says.

**Calling the provider**
- **FR-12**: Creating and, where supported, changing MUST follow the recorded or documented request and answer for each offered connection (S-43). A documented stand-in is not real-account proof.
- **FR-13**: Each row MUST translate `shape` and `quality` for its provider and leave out what it does not support. MiniMax always gets a size. No provider's result is promised: if the saved picture has another shape than asked, the text for the agent MUST say so in one line, as in S-48. Square means that the sides differ by at most 5 %.
- **FR-14**: One tool call MUST send at most one picture request: no repeat by the tool, redirect, `Idempotency-Key`, other provider or key; a new connection each time. OpenRouter may choose between its own hosts for the same model; that is not another provider in this sense.
- **FR-15**: The whole picture request, the answer's content included, MUST take at most 660 seconds.
- **FR-16**: Check provider, connection and address again just before sending. After refreshing a ChatGPT sign-in, check Stop and that the stored sign-in still belongs to the same account. A changed or missing account sends nothing and reports that the person must sign in again.
- **FR-17**: Only the picture and three token numbers MUST be taken from an answer. An address in it is never opened.
- **FR-18**: The provider’s error text MUST go only into the log, first cleaned of secrets, then cut to 300 characters. Log a complete request write (call id, connection, model, checksum of each starting picture as sent) and one end line. For an unexpected success answer, the end line gives connection, model, status, outcome and what was missing or malformed. Never log the key, picture or person’s text.

**Saving**
- **FR-19**: Name, folder and starting pictures MUST be checked before anything is sent. A starting picture for a model known to only create MUST be refused there; if unknown, it is sent. "Known" means: the last load of the list worked and says so ("Settings card"). No request is made just to find out.
- **FR-20**: The ending MUST come from the content (PNG, JPEG, WebP).
- **FR-21**: A file MUST never be replaced; a taken name gets a number, whatever the case of its letters (accepted limit for two such names at the same moment: ADR).
- **FR-22**: Refuse an over-limit or unusable answer without saving. For an unexpected success answer say it may have been charged and do not try again automatically. Use a known failure kind only when the answer supplies its documented or recorded reason; otherwise use the general error. Use "Dropped" only if the transfer breaks off before the answer is complete; a complete answer whose JSON is broken or followed by more data gets the general error.
- **FR-23**: The file MUST be saved in "images" of the turn's working folder. If that is not in a Library, the agent is told so.

**Showing**
- **FR-24**: In an ordinary chat, the waiting frame MUST have the asked shape, keep its height and not move the reading place. Where the screen names picture settings, name the shape first. No waiting frame in group chats.
- **FR-25**: Only created pictures in a Library, outside group chats, MUST have "Change this picture".
- **FR-26**: Two or more created pictures of one turn MUST be a row; one is large. A picture belongs to the turn of the bubble that holds its call (`ChatMessage.turnId`). While that turn is not known, only pictures in the same bubble are grouped, never across bubbles. This also covers a run without a person.
- **FR-27**: After reopening, a picture that was also sent MUST be there once, as the created one.
- **FR-28**: Phone, touch, zoom and keyboard MUST work as in "Accessibility and Keyboard".
- **FR-29**: A saved picture that cannot be shown MUST be a success with its path. Read its result line live, after reconnect, after reopening and in older pages. Build `ToolCall.media` from the saved media frame for every tool with ordinary pictures or files, not page thumbnails. History pages and session detail carry it; the single full-entry response does not. Count its bytes in the page limit and do not show it again when live or replay already supplied it.
- **FR-30**: Where `shown` is always no, the result MUST NOT claim that the picture arrived.

**Changing**
- **FR-31**: "Change this picture" MUST attach the file without losing text.
- **FR-32**: For an attached Library file the agent MUST get the real path only if this turn’s `read_file` can open it. For an unusable file, give no path and the notice in S-12. Pass the turn read check as a required argument to `resolveMediaRefsForTurn`; calls without a turn pass no check. Real uploads and chat-app photos keep their usual behavior.

**Failures and Stop**
- **FR-33**: `image_failed` MUST fulfil the ADR-060 D1 checklist (below).
- **FR-34**: Each case MUST show exactly the text and link of "Error lines", live and after reopening; the link depends on the kind only.
- **FR-35**: "Try again" MUST send one normal message for this one picture, to its chat, only on a click.
- **FR-36**: After Stop is accepted, a waiting call of any tool MUST NOT start. For an already started call, only a created picture is withheld: do not hand it over, or save `media` for it, after Stop. What was handed over before stays. Other tools keep their existing delivery behavior.
- **FR-37**: The request ends at today's hard cut (up to about 3 seconds after Stop), and its end MUST decide about the file. No complete answer by then: nothing saved or counted. Complete answer: check, count and save. Checking and counting take at most 10 seconds together. Saving is always tried; on a stuck disk it can take longer.
- **FR-38**: If saving fails, only the file just created MUST be removed, and the picture MUST be counted.

**Counting**
- **FR-39**: Each valid picture MUST be counted once, with its model and the tokens by dataset "Tokens"; if that fails, the picture is still a success.
- **FR-40**: The entry MUST NOT appear in history, recap, message count, `inspect_session`, the target of a cancel mark or a request to the chat model.
- **FR-41**: Usage MUST keep a row with tokens or pictures and add up over agents. A row with pictures and total 0 says "tokens not reported". When the page has pictures and total tokens are 0, the top token cards show a dash, read as "not reported".
- **FR-42**: `pictures` MUST survive a restart after an orderly stop and be the same in Usage, chat details and `get_usage`.
- **FR-43**: A picture MUST NOT change the group chat cost or the chat model’s last use. In group chats show it like any other file; no waiting frame and no "Change this picture".

### `image_failed` and the checklist of ADR-060, D1

| Point | What must exist | Test |
|---|---|---|
| 1 Inline schema | `ImageFailed` in `contracts/asyncapi.yaml` | T-34 |
| 2 Constant | `ImageFailedCode` in `pkg/tools/result.go`, in `AllStructuredFailureCodes` | T-34 |
| 3 One producer | `marshalWithinBudget`; `reason` is shortened before `message`, `kind` never | T-34 |
| 4 Register | `KNOWN_STRUCTURED_FAILURE_DISCRIMINATORS` in `scripts/check-no-handwritten-wire-types.sh` | T-35 |
| 5a Allow-list | From the constant list; its test needs a fixture | T-34 |
| 5b Result union | Entry in `ToolCallResultFrame.result`; refused without `kind` | T-34 |
| 5c Detector | `toolResultSentinels.ts`; an unknown `kind` shows the sentence without a link | T-36 |

---

## Test-Driven Development Plan

One test author for all lanes; writing, developing and auditing are on different models.

**Two rules for every row below.**

1. **"0", "nothing there" and "not in the log" count only after a control:** in the same set-up, one case that does arrive is shown first **at the place that is measured** (server, log, chat record, screen).
2. **Expected values are written in the test itself,** never read from the code that is tested.

### Test Hierarchy

| Level | Where |
|---|---|
| Unit and server | Go, with a stand-in provider passed through the constructor |
| Screen | Vitest in `src/components/{chat,settings,screens}/`, `src/lib/`, `src/store/` |
| Browser | `tests/e2e/create-image.spec.ts` (new; to be entered in `tests/e2e/shards.json`) with recorded messages |
| Hands-on | Below |

### Test packages per lane

| Lane | The gate runs |
|---|---|
| Step 0 | `pkg/api/generated`, `pkg/gateway` (tests named in T-34), `pkg/tools`; `make verify-contracts` and the guard script |
| A | `pkg/tools`, `pkg/agent`, `pkg/gateway`, `pkg/config`, `pkg/coreagent`; `pkg/channels/line`, `pkg/channels/wecom` unchanged and green |
| B | `pkg/config`, `pkg/gateway`, `pkg/session`, `pkg/sysagent/tools` |
| C | `pkg/providers/images`, `pkg/providers` (`TestFactory_NoVendorCases`) |
| D | CI groups `components-chat`, `components-agents-settings`, `components-misc`, `lib-store`; `typecheck`; `design-system-locks`; the new browser test in shard `ui-render` |

Whole packages and groups run in CI only.

### Test Implementation Order

Go packages are written without `pkg/`; "images" is `pkg/providers/images`. T-05, T-24, T-26, T-27 and T-45 also run with `-race`, three times. A row fails if one of its checks does not hold.

| Test | Lane, level | Requirement | Scenario | Checks |
|---|---|---|---|---|
| T-01 parameters | A, tools | FR-01 | S-01, S-26 | Defaults arrive as square and medium; `shape: "round"` is refused with 0 calls |
| T-02 who has the tool | A, coreagent, config | FR-02 | S-03, S-04 | Effective permission of each seeded agent through the real registration; tool in the first list the model sees |
| T-03 permission in the loop | A, agent | FR-03 | S-03, S-04, S-42 | Every row of S-04; count of cards and of requests |
| T-04 setting over REST | B, gateway | FR-04 | S-27, S-29 | All routes at the registered address: success, 404, then 401 and 503 with the file unchanged. Same registered tool with no pair, then a new pair without reload, then removed: not set up, uses the new pair, not set up. Read from a fresh file. PUT and DELETE: saved but not in use, exact code/text/changed keys and pending reason; old pair stays active, save again or restart applies it. Other 500: file unchanged |
| T-05 one check | B, gateway, sysagent/tools | FR-05 | S-32 | All values × all writers; stored file unchanged; 0 network calls; unrelated save and clearing while signed out succeed |
| T-06 old file | B, config, gateway | FR-06 | S-31 | Real loader, old fields as text and as list, variable set; other settings equal; a search finds no reader |
| T-07 provider removed | B, gateway | FR-07 | S-29 | Dependent with role `image`; pair gone from the file |
| T-08 list | B, gateway | FR-08 | S-28, S-30, S-44 | Exact groups and list names, including the three documented rows. An unlisted provider is refused by `PUT` and `set_config`; a create-only row is marked; unknown stays absent. A failed live list keeps the other groups; a cancelled load keeps the last list and the next call asks again. 401 and 503 before OpenRouter is asked. On the recorded list exactly the two models without `aspect_ratio` are missing |
| T-09 reserved names | B, gateway | FR-10 | S-32 | Both words refused wherever a provider id is taken; similar names still work |
| T-10 card | D, Vitest settings | FR-04, FR-08, FR-09 | S-27, S-28, S-29, S-30, S-33 | Position, every state, note on data; fixed lists visible without origin badges; picker and sentences use their own names. Typed id while Google stays selectable; keyboard Remove. `saved_not_refreshed` is not shown as applied, on both Choose and Remove |
| T-11 removal dialog | D, Vitest settings | FR-07 | S-29 | The dialog names "Image model" |
| T-12 call per connection | C, images | FR-12 | S-43 | All six rows separately. Recorded or documented answers for create and supported change: exact address, method, sign-in header, request fields, starting bytes, picture and reported tokens. Per documented row, cover refused, out of credit and wrong key from its sources; an unknown reason gives `other` |
| T-13 shape and quality | C, images | FR-13 | S-43 | 3 shapes × 3 qualities per row; unsupported field absent; MiniMax always with size. For Google, test the 1K/2K translation and that the lite model gets no `image_size` |
| T-14 no switch | C, A, images, tools | FR-14 | S-19 | ChatGPT fails while an OpenAI key exists: 0 requests with the key. Control: with OpenAI chosen, the key arrives |
| T-15 agent parity | B, sysagent/tools, gateway | FR-11 | S-33, S-32 | `TestImageModel_AgentAndRESTParity` through the real registration, with an ordinary Main agent that gets `set_config` and `list_models` by `PUT /api/v1/agents/{id}/tools`; controls: without the first it can't write, without the second it can't read. Set, one field, section, null, read, list, in both directions; also where never set before |
| T-16 request count | C, images | FR-14 | S-19 | Every fault of S-19: 1 request at the source, header absent, 0 at the separate target (control: a direct call reaches it). Two calls use two connections |
| T-17 time limit | C, images | FR-15 | S-16, S-19 | The constant is 660 s and the product's own constructor has no other limit. With a short limit: late first byte ends it, slow content ends it, a quick answer succeeds. When the call's context ends, reading ends at once |
| T-18 last check | A, C, tools, images | FR-16 | S-26, S-20 | Provider removed, signed out or address changed after choosing; Stop during sign-in refresh; ChatGPT account changes between refresh and send. All through the real call: 0 requests at old and new addresses; changed account gives sign in again. Control: the allowed address gets the request; token and account come from one read. Any test address override is loopback-only, receives no credentials and is absent from ordinary builds |
| T-19 only four things | C, A, images, agent | FR-17 | S-25 | A marker in the 8 MB field is in neither chat record, log nor chat request. Control, one per place: the file path in record and chat request, the call id in the log |
| T-20 address instead of picture | C, images | FR-17 | S-16 | A second server behind the address gets 0 requests (control: a direct call reaches it); kind `other` |
| T-21 error text | C, A, images, agent | FR-18 | S-45 | S-45 with made-up keys; kind and status in the log; live, saved and chat request without any of it. The "written out" line exists after a complete write, not after none or half a write; for each unexpected success form, check the one end log with its safe form/status and possible-charge line; 1 request, no repeat, and no key, picture or prompt in the log |
| T-22 checks before sending | A, tools, agent | FR-08, FR-19 | S-26, S-44, S-46 | A provider with no image row; datasets "Names" and "Starting pictures"; every row of S-46, also a list that worked first and failed later; count at the server; S-46's refusal through the real tool, live and saved, with kind |
| T-23 ending, shape | A, tools | FR-13, FR-20 | S-24, S-48 | PNG, JPEG, WebP under each wrong name; content readable. Both rows of S-48, count at the server 1; portrait asked and landscape received; sides that differ by 5 % and by 6 % |
| T-24 never replace | A, tools | FR-21 | S-09 | Original equal byte by byte; numbers 1 and 2; `Boat.png` exists and `boat.png` is asked: `boat (1).png`; name of 255 bytes; 8 calls at once give 8 files |
| T-25 output limits | C, A, images, tools | FR-22 | S-25, S-16 | Dataset "Created picture"; folder empty after a refusal |
| T-26 Stop before | A, agent | FR-36, FR-37 | S-20, S-47 | Stop once the stand-in has this call's request; the last byte comes after the hard cut: no file, no entry, connection closed, status `cancelled` ("Stopped"). Control: the same without Stop makes the picture. S-47: the waiting call never starts; also queue a shell command, prove it does not run, and run the existing named Stop tests |
| T-27 Stop after | A, agent, gateway | FR-36, FR-37 | S-21 | The last byte comes before Stop, or after it but before the hard cut. Saving ends before the cut: status success, "Saved, not shown". Saving held until after the cut: `cancelled`, "Stopped". In both: file, one entry, 0 handed over at the real destination, no picture after reconnect, reopening and in older pages. Control: without Stop it is handed over. A picture handed over just before Stop stays; an already started non-picture tool retains its normal delivery behavior |
| T-28 save fails | A, tools, agent | FR-38 | S-23 | Failing write: no rest of a file, neighbour files there, one entry, text for the agent, "Not saved" line; only if the call was `cancelled` by Stop: "Stopped" |
| T-29 where it is saved | A, tools, agent | FR-23 | S-34, S-13 | Workspace chat, chat without a workspace, turn moved into a team workspace |
| T-30 result line | A, agent, gateway | FR-29 | S-22 | The line is found and complete, live, after reconnect, reopening and in older pages: plain; warning above (a file name that sets it off); note below; a long text (inside the agent: over the normal limit of 64,000 characters; through the gateway: a result of up to 51,200 bytes); saved as `{media,text}`; no media. Registering, pinning and sending fail once each: success, path, `shown` no, no media saved. No tab open: `shown` yes. The text has no "Local artifact paths" and no "send_file". Changing the hook's copy does not change the original; check both the direct send and the bus; a bus failure logs once for every tool, and a created picture keeps its path and success with `shown` no |
| T-31 chat apps | A, agent | FR-30 | S-40, S-41 | Result per app of S-41, `shown` no; one that can show it is sent once |
| T-32 announced path | A, agent | FR-32 | S-11, S-12 | Picture and PDF: both reference forms give a path that opens through real `read_file`. No path for deleted, stranded, folder, denied or foreign files; check the attach-again notice for a recognized unusable file. Real uploads, non-Library missing files and Telegram photos stay as before; also check a resolver call without a turn |
| T-33 id and media on the picture | A, B, gateway | FR-25, FR-27, FR-29 | S-07, S-13, S-15 | Call id for created pictures live, in replay and pages, not for ordinary screenshots or sent files. History pages and detail get ordinary media in saved order, with link and caption; single full entry does not. Test all rows of "History media" |
| T-34 failure family | 0, tools, gateway, api/generated | FR-33 | S-16 | New fixture in `TestStructuredFailureDiscriminators_HaveSchemaAndBudgetBoundedProducer` and `…_ValidateThroughToolCallResultFrame`; `TestToolCallResultFrame_GenericResultShapes_StillValidate` stays; 7 kinds valid, an eighth and a missing one refused; a very long reason stays in the limit with the kind |
| T-35 guard | 0, `scripts/check-no-handwritten-wire-types.sh` | FR-33 | S-16 | Its self-check with an `image_failed` text passes, with an unknown one fails |
| T-36 lines | D, Vitest chat | FR-29, FR-33, FR-34 | S-16, S-17, S-20, S-21, S-22, S-24, S-46 | Every row of both tables of "Error lines", live and saved, in the ordinary chat view, also for each call status of T-26 and T-27. The text shapes of T-30 from the example file of step 0; unknown kind uses its readable reason without a link; unreadable result uses the fallback, never its raw payload or agent message |
| T-37 kind per case | A, C, tools, images, agent, gateway | FR-33, FR-34 | S-16 | Each "When" gives its kind and text; "Do not try again" only in `message`. The real registered tool through the loop, with a missing starting file named `return met.png` (sets off the existing warning): same object, sentence and kind live and saved. A timeout before sending gives "Not reached"; half a write gives "Dropped"; a refusal without a stated reason gives "Provider error" |
| T-38 "Try again" | D, Vitest chat | FR-35 | S-18 | One message with the exact text of S-18, to the failed picture's chat; two quick clicks send one; after a new failure a click sends again; without a click none, also after a reconnect; exact field labels and order, no final newline, draft unchanged |
| T-39 frame and picture | D, Vitest chat | FR-24, FR-25 | S-01, S-02, S-13 | Frame per shape; gone when finished, stopped or failed; links by the looked-up call; id of a `preview_document` or unknown call: no link; shape is named first; group chat has neither waiting frame nor change link, live or reopened |
| T-40 reading place | D, browser | FR-24 | S-02, S-07 | Reader scrolled up, picture above and below, 3 shapes, success and failure, row forming, and a square frame with a 1536 × 1024 picture: a marked line moves by at most 1 px. A frame of wrong height must fail the measurement |
| T-41 row | D, Vitest chat and `src/store` | FR-26, FR-27 | S-07, S-14, S-15 | Start, picture and result messages in their real order, no turn added by the test, also without text before the first call: finished, failed, finished, text between, then a new turn with one picture; a turn without a person; a message typed during the turn; a turn across a page border. The right ids in the row, one error below, every picture with its link. Same live, after catch-up and reopening; screenshot not counted; load older pages and merge with live and replay; each file and its link stay once; loading the full entry does not remove its media |
| T-42 phone and keyboard | D, browser | FR-28 | S-05, S-06 | Real Tab, Enter, Escape at 360 px and with the page laid out at 200 %. A picture, a row, an error link, the model list, "Remove"; in the row, after reopening, "Change this picture" for the **second** picture; focus when the row forms, a frame fails, or a lone picture fails without a link; one start announcement, one "Picture ready." or the actual ending line, none after reopening; a tap in the middle and near each edge hits its own target |
| T-43 change link | D, Vitest chat, `src/lib` | FR-31 | S-08 | Attached once after two clicks, text stays, focus; with two pictures the message holds exactly the reference of the clicked one's `MediaFrame`. With the real viewer, which gives the focus back when it closes: open a picture from a row, select "Change this picture", and at the end the message box has the focus. The viewer opened from the Library does not have the two actions |
| T-44 change, end to end | A, gateway | FR-31, FR-32, FR-12 | S-09, S-10, S-11 | Through the real gateway: the registered tool makes two different pictures; a person's message carries the reference from the second one's real `MediaFrame`; the scripted chat model uses only the announced path; the stand-in gets exactly the second picture. Controls: a sent photo and a Library file work; a dead reference gives 0 requests |
| T-45 entry and tokens | B, A, session, agent | FR-37, FR-39 | S-35, S-36, S-39 | Dataset "Tokens"; one entry per picture; written before saving ends; failed write keeps the success. If counting hangs, saving is still tried after the 10-second limit |
| T-46 invisible entry | B, A, session, agent, gateway | FR-40 | S-37 | The real readers on a stored file: with and without the entry the same visible items, neighbours at page borders, recap and its fallback, message count, cancel target and chat request; running and rebuilt history. Control: an ordinary added entry changes them |
| T-47 Usage screen | D, Vitest screens | FR-41 | S-35, S-36 | From the page as it opens, also with pictures only, to the model row with the keyboard. Tokens only, pictures only, both, neither; "1 picture", "3 pictures"; sum over two agents; pictures-only top token cards: dash with accessible "not reported"; a nonzero token total still shows numbers |
| T-48 same number everywhere | B, session, gateway, sysagent/tools | FR-42 | S-35, S-38 | Written, stopped in order, opened from disk: Usage, chat details, `get_usage` in three groupings; no picture count in `by_provider`; reported tokens in the page total |
| T-49 group cost, last use | A, agent | FR-43 | S-37 | Group cost, its unpriced count and the chat model's last use are equal before and after; group chat shows the ordinary attachment, without a waiting frame or a change action (also T-39) |

### Test Datasets

#### Dataset: Tokens (T-45, S-36)

| # | Reported (input, output, total) | Stored total | Text on Usage |
|---|---|---|---|
| 1 | 10, 20, 30 | 30 | 30 |
| 2 | 10, 20, none | 30 | 30 |
| 3 | 10, 20, 25 | 25 | 25 |
| 4 | 10, none, none | 0, input 10 kept | tokens not reported |
| 5 | none | 0 | tokens not reported |
| 6 | none, none, 500 | 500 | 500 |
| 7 | 0, 0, 0 | 0 | tokens not reported (accepted limit) |
| 8 | none, none, 1,000,000,000 | 1,000,000,000 | the number |
| 9 | none, none, 1,000,000,001 | 0 | tokens not reported |
| 10 | none, none, −1, or 1.5, or the text "12" | 0 | tokens not reported |
| 11 | none, on a model with 900 chat tokens | 900 | 900 and "1 picture" |

#### Dataset: Names (T-22, T-24)

| # | Asked name | Result |
|---|---|---|
| 1 | `red-boat.png` | `red-boat.png` |
| 2 | none, "A small red boat!" | `a-small-red-boat.png` |
| 3 | `red-boat` | `red-boat.png` |
| 4 | `boat.tar.png` | `boat.tar.png` |
| 5 | `../boat.png`, `a/b.png`, `a\b.png`, `/tmp/b.png` | refused, 0 requests |
| 6 | `CON.png`, `boat?.png`, `boat .` | refused, 0 requests |
| 7 | 255 bytes, name taken | shortened before the ending, number added |

#### Dataset: Starting pictures (T-22)

| # | Input | Result |
|---|---|---|
| 1 | 0, 1, 4 files | sent |
| 2 | 5 files | refused |
| 3 | Exactly the effective limit for one file: openrouter, ChatGPT and MiniMax 20 MB by default, direct OpenAI and Google 14 MB; also a lower configured limit | sent |
| 4 | One byte above each effective per-file limit | refused, 0 requests |
| 5 | Together 40 MB (14 MB for Google), and one byte more, each file within its own limit | sent; refused, 0 requests |
| 6 | GIF; text file named `.png`; PDF | refused |
| 7 | missing; folder; path outside the allowed folders | refused; the last as `permission_denied` |
| 8 | path leads to another file between check and reading | refused |
| 9 | a 48-megapixel starting photo below the byte limits | sent unchanged |
| 10 | first file too large, second file missing | missing file is named first, 0 requests |
| 11 | protected Omnipus file, by direct path or through a link | refused, 0 requests |

#### Dataset: Direct-key errors (T-12, T-21) [U]

These are stand-in cases from official documentation, not measurements. See the connection source links in the ADR.

| Connection | Wrong key | Out of credit | Content refusal |
|---|---|---|---|
| `openai` | 401 | 429 with `credit_balance_exhausted` | `moderation_blocked`; the status is not documented |
| `google` | 401 `authentication` | 402 `payment_required` | A documented content code, such as `image_safety`; the real status and answer location are not measured |
| `minimax` | 401 | 402 or code 1008 or 2053 | code 1026 or 1027 |

An unknown error goes to `other`. For an unexpected success answer, try empty, wrong type, no picture, an address instead of data, and an unreadable picture. Check one request, no address fetched, a possible-charge warning and one safe end log. A transfer that breaks off before the answer is complete is "Dropped"; a complete answer whose JSON is broken or followed by more data is `other`.

#### Dataset: Created picture (T-25)

| # | Answer | Result |
|---|---|---|
| 1 | valid PNG, JPEG, WebP | saved |
| 2 | exactly `GetMaxMediaSize`, and one byte more | saved; refused |
| 3 | 4096 × 4096, and 4097 × 4096 | saved; refused before full decoding |
| 4 | picture at the size limit plus extra field of 15 MB | saved |
| 5 | whole answer one byte over the cap | refused |
| 6 | complete answer with an empty picture, text, GIF, broken encoding or half a picture | refused, kind `other` |
| 7 | the transfer breaks off before the answer is complete | refused, kind `connection_dropped` |
| 8 | complete answer whose JSON is broken or followed by more data | refused, kind `other` |

#### Dataset: History media (T-33, T-41)

| # | Saved or live input | Expected history and display |
|---|---|---|
| 1 | Ordinary screenshot or sent file; several parts in one call | Older, newer and newest pages and session detail carry the same parts as replay, including order, Library ref and caption. Use the generated response schemas |
| 2 | No media, or a call still running, pending or parked; a page thumbnail | No field. A screenshot of that file still counts |
| 3 | Same file under two calls or refs on a page; duplicate call id in one entry | The first call owns the file per page; for the same call id in one entry, the last copy owns the field, as in replay |
| 4 | Unknown media ref or invalid saved part | Leave it out; still show the call and other valid parts. Warn for an invalid part |
| 5 | Page overlaps live/replay; full entry loaded afterward; scroll to an older page | Keep the same picture and link once across page/live/replay. A full-entry response has no `media` and does not erase the page’s media. For two refs to the same file on separate pages, see "Ambiguity Warnings" |
| 6 | Page near its byte limit | Media bytes are included in the limit |

### Regression Test Requirements

| Existing behaviour | Existing test | New test or change |
|---|---|---|
| "What uses this provider" lists the image model | `pkg/gateway/provider_dependents_test.go::TestProviderDependents` (row 10), `::TestProviderDependents_EnumeratesEveryModelField` | Row 10: new key `agents.defaults.image_creation_model`; name "Image model" and role `image` stay. Field list: `ImageModel` gets the new name, `ImageModelFallbacks` goes. **Yes of the Chief Architect, 14:52Z, for exactly this** |
| Config write operation keeps a removed key empty | `pkg/sysagent/tools/deps_restore_test.go::TestWithConfigOperation_ClearedOmitemptyScalarDoesNotSurvivePublication`, `::TestWithConfigOperation_PublicationKeepsRuntimeOnlyState` | `recap_model` as example in both; every check stays, also the control on `max_tokens`. The first is shown red once with the old value left in place. **Same yes** |
| A failed attachment of `send_file` is an error; uploads announced; preview pages stay a group | `pkg/tools/send_file_test.go`, `pkg/agent/loop_tool_media_test.go`, `loop_media_*_test.go`, `src/components/chat/AssistantMediaList.preview-groups.test.tsx` | Unchanged and green |
| `read_image` takes PNG and JPEG only | `pkg/tools/read_image*_test.go` | Unchanged, no WebP |
| Usage without pictures; no provider names in the chat factory | `UsageScreen*.test.tsx`, `rest_stats_test.go`, `get_usage_test.go`, `TestFactory_NoVendorCases` | Unchanged and green |

### Hands-on UAT rows (written at spec time)

**Set-up,** the same for tester and validator, each with an own instance, account and browser:

| What | Which |
|---|---|
| Version | The exact frozen commit; app name and version on top of both reports |
| Chat model | `deepseek/deepseek-v4.1-flash` on OpenRouter |
| Workspace | "Boat trips" with one Main agent "Mia", permissions as installed |
| Accounts | OpenRouter, ChatGPT sign-in and MiniMax coding plan for recorded rows. Direct OpenAI, Google and MiniMax (normal key) use stand-ins until real keys and an approved live run are available **[U]** |
| Chat apps | One Telegram and one Discord bot, bound to "Boat trips" and Mia. The report names each chat and whether it feeds Mia's Main conversation (H-17) or not (H-12) |
| Image model | `openrouter` with the saved id `openai/gpt-image-2.6-flare` (the list may show a shorter name), unless the row says otherwise. Quality low, asked for in the message and checked in the tool call; medium only where a price is published or measured |
| Files | `photo.jpg` (a real photo, under 5 MB), `logo.webp`, `offer.pdf` (2 pages with the word "Lighthouse"), an old settings file with `image_model: "old-model"`, `image_model_fallbacks: ["old-two"]` |
| Tester's list | One line per picture call: call id, connection, model, answer, **expected to be counted: yes or no, and why**, tokens by the provider's own page. OpenRouter's activity page shows them per request; where a provider shows none, the line says so and T-45 is the proof |

A row whose cause did not happen is **OPEN**, not passed. Every hands-on row has screenshots. For H-14, the validator checks the tester’s paid files, tool call and Usage row; no extra MiniMax or ChatGPT purchase is planned.

| Row | Acceptance | Steps | Seen and proven by | Validator does it again |
|---|---|---|---|---|
| H-01 | US-5.1, 5.2, 5.6 | New installation; open Settings, Providers; choose, remove and choose again | Card below "Default model"; only connected providers; documented rows selectable with connected test fixtures, no origin warning; case 1 after "Remove". Check the saved pair once | yes |
| H-02 | US-4.1 | Before H-01, ask Mia for a picture | "No model chosen" line; its link leads to the card | yes |
| H-03 | US-1.1 to 1.3, 1.6 | Ask for a small red boat; scroll up during the run, reload, and scroll back up to reach the older page | Frame, no question, picture with name and links; no jump; same picture and link once on the older page. Screen recording; file in "images"; model in log | yes |
| H-04 | US-2.1, 2.2 | With the keyboard only: "Change this picture" on H-03's picture, "Make the boat blue" | New file with the same scene and a blue boat; first file unchanged; its checksum equals the one in the log line of the request | yes |
| H-05 | US-2.3, 2.4 | Send `photo.jpg` and ask for a change; the same with `logo.webp` from the Library; attach `offer.pdf` from the Library and ask what it says | Two new pictures that still show the original's subject; the answer names "Lighthouse"; checksums of both starting files equal those in the log lines | yes |
| H-06 | US-3.1 | "Write a short text about our boat trips with three pictures" | One small row, "3 pictures", also after reload; the second picture opens with its own two actions | yes |
| H-07 | US-1.4, 1.5 | The chats of H-02, H-03, H-04 and H-06 at 360 px with touch and at 200 % zoom, with Tab and Enter | Nothing cut off; every picture and link reached and used; focus always visible. List of Tab stops | yes |
| H-08 | US-4.3 | Ask for a picture; press Stop as soon as the log shows this call's request; wait until the log shows the end of this call | "Stopped" line and no file, or, if the answer still came in time, the file and one picture counted, but not shown. For the same call, in this order: request line, Stop accepted (audit entry `turn.cancel.attempt`), end line. Any other order: repeat once, else OPEN | yes |
| H-09 | US-4.1 | Send the harmless request that the **image provider** declined when the lead tried it before | "Content rules" line; exactly 1 request line with its refusal. If the chat model itself declines: OPEN | no |
| H-10 | US-4.1, 4.2 | Keep chat on OpenRouter. Use a recorded image connection on a separate host, if available. The lead blocks just that image host on the test instance; ask for a landscape picture with a name; unblock and select "Try again" | "Not reached"; then one picture with that name. Check retry asks for landscape, one request after unblocking, and the block receipt. If no separate usable host, leave OPEN | yes |
| H-11 | US-6.1 to 6.4, US-1.6 | Note Usage before H-03. After H-06 make one picture in a group chat; reopen the group chat, Library and Usage | Group chat shows one ordinary attachment, no waiting frame, change link or money line. Files download; picture increase equals counted calls and tokens match where reported. For pictures only, the top token cards show a dash | yes |
| H-12 | US-7.1 | Ask for a picture in Telegram and in Discord | It arrives once in each; in Discord as an uploaded file. Opened in the real app, it shows the picture of the file | one named app; for the other he checks the evidence |
| H-13 | US-7.3 | Auto-approve off; schedule "Make a picture of a lighthouse" in two minutes; close the browser | No question; file in "images". Run list and file time | no |
| H-14 | US-8.1 | Try OpenRouter (H-03/H-04), ChatGPT and MiniMax Token Plan. Create a boat and change its color if supported. Check the three direct key rows in the picker with connected test fixtures and run T-12; try real accounts only if available and approved | Valid file and Usage; edit receives the exact original bytes; create-only gives S-46 and 0 change requests. Label each connection not tried with a real account **OPEN [U]** and name it in the landing request. Record width and height for any high-quality calls | for paid ChatGPT and MiniMax, check tester evidence; repeat picker check |
| H-15 | US-5.5 | Start the frozen commit with the old settings file | Normal start; case 1; other settings the same. File before and after | yes |
| H-16 | US-5.3 | Remove the provider of the image model; ask for a picture without restarting | Dialog names the image model; case 1; the next call says no image model is chosen and makes no request | no |
| H-17 | US-4.5 | From Telegram, ask an agent whose Main conversation is fed by that bot for a picture, without asking it to send it | In the agent's Main conversation in the web chat: the request, the picture, and a reply that it is saved, not sent; file in "images". Then no picture in that Telegram chat | no |

#### Pictures and cost of the proof

Limit 5.00 USD (founder); 0.13 USD used. Known prices, OpenRouter, **medium** quality, one call each (lead, 27 Dec): created with `openai/gpt-image-2.6-flare` 0.044, created with `google/gemini-nano-banana-3` 0.037, changed with the first 0.052 USD. All others are **Unknown**; ChatGPT uses the plan.

| Connection | Tester | Validator | Lead, before the build |
|---|---|---|---|
| OpenRouter | 14: H-03, H-04, H-05 (2), H-06 (3), H-08, H-09, H-11, H-12 (2), H-13, H-17 | 10: H-03, H-04, H-05 (2), H-06 (3), H-08, H-11, H-12 | at most 2, to find the refusal for H-09 |
| OpenAI key | No planned paid calls; document-only **[U]** | – | – |
| Google key | No planned paid calls; document-only **[U]** | – | – |
| ChatGPT sign-in | 2: H-14; up to 1 if used for H-10 | up to 1: H-10 | 2 recorded |
| `minimax-coding-plan` | 2: H-14; up to 1 if used for H-10 instead of ChatGPT | up to 1: H-10 instead of ChatGPT | 2 recorded |
| `minimax` | No planned paid calls; document-only **[U]** | – | – |
| Repeat of H-08, if needed | 1 | 1 | – |
| **Together** | At most 20, including at most one H-10 retry | At most 12, including at most one H-10 retry | 4 recorded here plus up to 2 OpenRouter refusal probes |

- **One shared list for all paid calls**, kept by the lead: both instances, recordings, refusal search, repeats, chat model.
- **Before each message is sent, the cost of everything it can cause is reserved,** all pictures (H-06: 3) and chat calls. Per picture: the provider's published price for that size and quality times two. Without a published price: twice the highest measured cost of the same kind of call, or 0.25 USD for a first low-quality call. The real cost replaces it afterwards. A reservation is planning, not a cap.
- The real protection is a spending limit at the provider, set wherever one exists. In any case: once used plus reserved would pass **4.00 USD**, no message is sent without the lead's yes, above 5.00 USD never; then the row is OPEN and the lead tells the founder.

Failures that can't be caused by hand: T-16, T-17, T-26 to T-28. Can later run automatically: H-01 to H-04, H-06 to H-08, H-11. For every row both reports answer: "Does it make sense to a person?"

## Success Criteria

- **SC-01**: On the frozen commit, prove create and supported change for recorded connections, with proof the original was sent. For direct OpenAI, Google and MiniMax (normal key), pass the documented stand-ins and prove the rows are offered; lack of real keys does not block this landing. Mark any untried real-account case OPEN **[U]**. The landing request names every connection not tried for real and any refusal mapping proved only by documentation. A later commit needs the proof again if it changes the provider path, tool or starting-picture handover. The cut PR uses `Closes #2310`.
- **SC-02**: Over all fault tests the stand-in counts 1 request per call for faults after sending, 0 where a check before sending fails.
- **SC-03**: Movement of the reading place is at most 1 px in all cases of T-40.
- **SC-04**: The increase on the Usage page equals the calls marked "counted: yes" in the tester's list, difference 0.
- **SC-05**: No test finds a price, a provider's error text or an unknown answer field in a chat or in a request to the chat model.
- **SC-06**: The proof costs at most 5 USD.

---

## Building order

One landing, one branch, no second writer in a file.

| Step or lane | Owner | Content | Files that need special care |
|---|---|---|---|
| **0a** | Backend 3 | `images.go`: the types, and one error with the failure kind and the provider's text for the log only | Alone and first, from 27 Dec; does not wait for #1604 |
| **0** | Backend 1 | Contracts and generated files, link from the kinds in `images.go` to the contract, recorder interface, the one field in `result.go`, example file of the result line for A and D | After #1604 has landed |
| **A** Make, save, show, stop | Backend 1 | Tool, loop, result line, media in the chat, permission | `hooks.go`; `auto_approve.go`: one line `create_image: AutoRuns`, never in the list that asks. Whoever lands second, this or #2305, takes the other in; from 1 Jan 18:00Z #2305 goes first |
| **B** Setting and counting | Backend 2 | Setting, removal, Usage, `pkg/session`, `pkg/sysagent/tools` | The function that writes the entry is named in step 0 |
| **C** Providers | Backend 3 | `images_api.go`, `rows.go`, `google.go`, `chatgpt.go` | One owner for `rows.go`. A row needs a recorded answer or official documentation. Lane C loads the OpenRouter list; lane B decides when to load it and keeps the last result |
| **D** Screens | Frontend | Settings and Usage, then the chat; reads the result line | Chat part after #1604 |

---

## Reachability

- **Tool registration**: `pkg/agent/loop_wire.go::registerHandoffAndSkills`, `pkg/tools/general_builtin_catalog.go`; ceiling `pkg/config/defaults.go`; agents `pkg/coreagent/seed.go`, `role_policies_adr090.go`; visibility `pkg/config/tool_visibility.go`; Auto-approve `pkg/tools/auto_approve.go`. T-02 proves it.
- **Screens**: `CreateImageToolUI.tsx` (chat), `ImageModelCard.tsx` (Settings), `UsageScreen.tsx`.

## User-facing documentation

The owner of a lane writes its pages; `docs-verifier` checks them.

| TODO | Lane | Page | What changes |
|---|---|---|---|
| DOC-01 | B | `docs/providers-and-models.md` | How to choose an image model, quality and shape limits, no own addresses. Say: "The direct connections to OpenAI, Google and MiniMax with a key follow the providers' documentation and haven't been tried with a real account yet." Put this in the guide, not on the card |
| DOC-02 | B | `docs/settings.md` | Card "Image model"; when a saved change is not in use; pictures in Usage, "tokens not reported" and the dash on the token cards |
| DOC-03 | A | `docs/tools.md`, `docs/reference/built-in-tools.md` | Only the new tool: what it does, its permission, and that agents working alone can make pictures without a question |
| DOC-04 | D | `docs/using-omnipus-ui.md` | "The chat area": waiting frame, row, "Change this picture", "Try again", the "Stopped" line. In group chats a picture appears like any file, without a waiting frame or change link |
| DOC-05 | A | `docs/library.md` | Folder "images" of the working folder; no link for a picture outside a Library; the agent gets the path of an attached file |
| DOC-06 | A | `docs/connectors.md`, `docs/connectors/` pages `line`, `wecom`, `dingtalk`, `google-chat`, `irc`, `whatsapp_native`, `feishu` | What arrives there, and that the picture is always saved in "images" of the working folder |
| DOC-07 | A | `docs/security.md` | What is sent to the image provider. With OpenRouter: it decides which host makes the picture, and the description and the starting pictures go to that host |
| DOC-08 | B | `docs/operations/configuration.md`, `docs/operations/observability.md` | New key, removed keys and variable; entry type `image_call` |
| DOC-09 | A | `docs/troubleshooting.md` | The lines of "Error lines" and what to do; provider text is in the log |
| DOC-10 | A | `docs/calendar.md` | A one-time job that a restart interrupts runs again, and may make and charge a picture again |

## Traceability Matrix

| Requirement | Tests (their rows name the scenarios) | Documentation |
|---|---|---|
| FR-01 | T-01 | DOC-03 |
| FR-02 | T-02 | DOC-03 |
| FR-03 | T-03 | DOC-03 |
| FR-04 | T-04, T-10 | DOC-01, DOC-02 |
| FR-05 | T-05 | none |
| FR-06 | T-06 | DOC-08 |
| FR-07 | T-07, T-11 | DOC-02 |
| FR-08 | T-08, T-10, T-22 | DOC-01, DOC-02 |
| FR-09 | T-10 | DOC-02, DOC-07 |
| FR-10 | T-09 | none |
| FR-11 | T-15 | DOC-03 |
| FR-12 | T-12, T-44 | DOC-01 |
| FR-13 | T-13, T-23 | DOC-01 |
| FR-14 | T-14, T-16 | DOC-09, DOC-10 |
| FR-15 | T-17 | DOC-09 |
| FR-16 | T-18 | DOC-07 |
| FR-17 | T-19, T-20 | DOC-07 |
| FR-18 | T-21 | DOC-08 |
| FR-19 | T-22 | DOC-07 |
| FR-20 | T-23 | DOC-05 |
| FR-21 | T-24 | DOC-05 |
| FR-22 | T-25 | DOC-09 |
| FR-23 | T-29 | DOC-05 |
| FR-24 | T-39, T-40 | DOC-04 |
| FR-25 | T-33, T-39 | DOC-04 |
| FR-26 | T-41 | DOC-04 |
| FR-27 | T-33, T-41 | DOC-04 |
| FR-28 | T-42 | DOC-04 |
| FR-29 | T-30, T-33, T-36, T-41 | DOC-04, DOC-06, DOC-09 |
| FR-30 | T-31 | DOC-06 |
| FR-31 | T-43, T-44 | DOC-04 |
| FR-32 | T-32, T-44 | DOC-05 |
| FR-33 | T-34, T-35, T-36, T-37 | none |
| FR-34 | T-36, T-37 | DOC-09 |
| FR-35 | T-38 | DOC-09 |
| FR-36 | T-26, T-27 | DOC-04 |
| FR-37 | T-26, T-27, T-45 | DOC-04 |
| FR-38 | T-28 | DOC-09 |
| FR-39 | T-45 | DOC-08 |
| FR-40 | T-46 | none |
| FR-41 | T-47 | DOC-02 |
| FR-42 | T-48 | DOC-08 |
| FR-43 | T-39, T-49 | DOC-04 |

**Completeness check** (counted by script): 43 requirements, 48 scenarios, 49 test rows. The numbered rows are unchanged. None = nothing changes that a person reads about.

---

## Assumptions

- #1604 and #2162 land before the lanes that touch the same files. #2305 may land before or after this work (Project Manager, 27 Dec).
- Direct OpenAI, Google and MiniMax normal keys are not prerequisites for the first landing. Real-account proof is a follow-up; do not mark it passed based on stand-ins. Agree any paid hands-on time and keys before making real calls.
- 4 pictures, 40 MB, 16 megapixels, 16 MB and 10 seconds are assumptions, not measurements.
- Before landing, the Chief Architect reads the permission, provider connection file, the waiting-call Stop check (L2) and the created-picture handover check (L3).

## Clarifications

### 2026-12-28 — Decision table

| Time (UTC) | Authority | Decision |
|---|---|---|
| 03:38Z | Chief Architect | Settings apply without reload. A saved change not in use is `saved_not_refreshed` |
| 03:38Z | Chief Architect | The tool is offered under its normal policy with or without a setting. It reads the current pair at each call |
| 03:53Z | Chief Architect | Keep the permission and starting visibility. Review them, the connection file and both Stop checks before landing |
| 03:53Z | Chief Architect | No waiting call starts after Stop, for every tool. Withhold media only for a created picture |
| 03:53Z | Chief Architect | The provider test address is loopback-only in a tagged build and receives no key or token |
| 03:53Z | Chief Architect | The screen names the shape first. Keep the existing warning test T-37 |
| 04:13Z | Chief Architect | Set `shown` where the handover succeeds. A bus failure logs once for every tool |
| 04:13Z | Chief Architect | The Library read check is a required argument; announce only a path the turn can read |
| 04:13Z | Chief Architect | Just before sending with ChatGPT, require the same account |
| 04:25Z | founder | "Show them to people no problem finish everything possible". Direct OpenAI, Google and MiniMax normal key are visible in the first landing even without a real test |
| 04:26Z | Chief Architect | A row may be based on a recording or official documentation; write its origin in the ADR |
| 04:26Z | Chief Architect | Use the recorded or documented `can_change`; if silent, leave it unknown |
| 04:26Z | Chief Architect | An unexpected success answer warns of a possible charge, logs once and never retries. Keep keys on the original address |
| 04:27Z | founder | Finish the first landing; plan real OpenAI, Google and MiniMax normal-key trials as follow-up |
| 04:32Z | Chief Architect | Ordinary media belongs on history pages, without duplicates or page thumbnails, and counts toward the byte limit |
| 04:32Z | Chief Architect | In group chats, a picture is an ordinary attachment: no waiting frame or change link |
| 04:52Z | Chief Architect | A file in another workspace's Library always gets `[attachment unavailable: <name>]`, existing or not. "Ask the user to attach it again" is only for a file in the turn's own workspace |
| 06:26Z | Chief Architect | The result line survives 64,000 characters inside the agent. Through the gateway it is checked up to 51,200 bytes; no code change |
| 06:26Z | Chief Architect | A test-only stop just before the picture file is written (`s1seams` tag, call id only); a normal build has nothing of it |
| 13:16Z | Chief Architect | "Dropped" only if the transfer breaks off before the answer is complete. A complete but broken answer is `other`: it may be charged and has no "Try again". The agent never repeats the request by itself in either case |

**Assembly details.** The 03:35Z chat handoff fixes the retry text, the live end announcement and the unreadable-result line. The assembly list also requires a dash for unreported tokens on the top Usage cards.

### 2026-12-27

- Worked in: founder and Chief Architect 14:16Z; Chief Architect 14:47Z, 14:52Z, 15:09Z, 15:10Z, 15:31Z, and his check of 15:44Z (fits with three changes: signed-out card, viewer, SC-01). After the ChatGPT measurement, 16:00Z: S-48, and shape and quality are not promised. 16:04Z: a connection that can only create stays and is marked so (FR-08, S-44, US-8.1, H-14).
- Q: Saving failed after Stop? → A: "If it was finished and saved" (lead, after attack round 2).

Small choices made here, open to objection: two log lines per request; `shown` is always no for WeCom, also after a successful upload; the "Signed out here" and "Starting pictures" lines; the text "provider not connected"; frame shapes 3:2 and 2:3; default file name from the description; 16 megapixels counted as 16,777,216; audit event for a changed image model; reserving twice a measured cost.
