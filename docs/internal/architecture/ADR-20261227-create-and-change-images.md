# ADR-20261227 — Create and change images

Author: architect, Claude Opus 5.6

- **Status:** Proposed
- **Date:** 2026-12-27
- **Epic:** [#2310](https://github.com/elicify-ai/omnipus/issues/2310), lane Feature
- **Code read at:** `100c0e569` (release tip). Read only: nothing was built or run.
- **Certainty:** claims about code with a `file::symbol` are **Verified** by reading. Anything else is marked Inferred, Unmeasured or Unknown.

## Summary

One tool (`create_image`), one setting ("Image model"), two ways of calling. The Chief Architect's shape holds. Four things in the code need a small change first, or the feature loses money or pictures: a failed delivery replaces the tool result, the 120-second web limit, accounting that ignores the provider's price, and old text settings that would break loading if their name were reused.

## Context: already decided, not reopened

| Decision | Source |
|---|---|
| One tool `create_image`; one "Image model" pair; Images interface plus Google's own call; ordinary file; no automatic retry; the "not in the first version" list | [Epic brief](https://github.com/elicify-ai/omnipus/issues/2310), comment of 27 Dec 12:52Z |
| OpenRouter, OpenAI (key and ChatGPT sign-in), Google (key), MiniMax (key). Grok (#2391) and videos (#2329) are out | Founder, same epic, 13:09Z and 13:11Z |
| R1. From a provider answer take only the picture and the price; drop the rest at once, unknown fields included | [Chief Architect, 14:05Z](https://discord.com/channels/1554243476504191036/1562043990717501513/1586746894661722225) |
| R2. File ending follows the content; asked for `boat.png` and a JPEG comes back: save `boat.jpg` and say so | same |
| R3. One common `quality`; each provider row translates it, or leaves it out if the model has none | same |
| R4. Auto-approve on: no question. Off: the tool's normal permission applies | same |
| R5. No question on a fresh install | [Founder, 14:07Z](https://discord.com/channels/1554243476504191036/1586731841958969476/1586747391854247968) |

Measured by the lead on 27 Dec with OpenRouter: 6 to 7 seconds, 0.037 to 0.052 USD, 0.6 to 1.1 MB per picture. Each answer also held 0.8 to 1.4 MB of encrypted `image_edit_details`. The price is in `usage.cost`. ChatGPT sign-in pictures are **Unmeasured**.

## Decisions

### D1. The tool: where it lives and who can use it

**Today.** A tool needs all of these to be reachable: the catalog (`pkg/tools/general_builtin_catalog.go::GeneralBuiltinMetadata`), the global ceiling (`pkg/config/defaults.go::defaultToolPoliciesGeneral`), the name list and agent seeds (`pkg/coreagent/seed.go::allStaticToolNames`, `NewCustomAgentToolsCfg`), and the live instance (`pkg/agent/loop_wire.go::registerHandoffAndSkills`). Seeds deny every tool they do not name (`denyAllThenOverride`), so a ceiling entry alone gives new agents nothing.

**Decision.** `create_image` is a static builtin in `pkg/tools/create_image.go`, wired next to `send_file`.

| Item | Value |
|---|---|
| Ceiling | `allow` (R5) |
| New Main and Worker agents, and the five ordinary built-in agents | `allow`, like `write_file` and `send_file` |
| Omnipus, Judge, PlanSupervisor | `deny` |
| Auto-approve class | `AutoRuns` in `pkg/tools/auto_approve.go::autoApproveClasses` |
| Starting visibility | Name and short description (`pkg/config/tool_visibility.go::nameAndDescriptionStartingTools`); the default "Hidden" would work against "the tool has to be found" |

**Does `allow` ask?** No, with Auto-approve on or off: `loop_run_turn_tools.go::resolveAskPolicy` returns before any question unless the policy is `ask`. This also holds for scheduled runs, so they can spend money unattended.

**If the user sets `ask`.** With Auto-approve off, a card appears. With it on, there is no card, but only because of the class entry: a tool missing from that table asks even then (`ClassifyAutoApprove`). A user who wants a card every time must also turn Auto-approve off for that chat or agent. Unattended runs refuse an `ask` tool when Auto-approve is off (`autoDenyHeadlessAsk`). `deny` always wins.

**Not possible today:** "ask once per chat". A remembered approval is looked up with the call's arguments (`loop_policy.go::checkStandingGrant`), so each new description would ask again.

**Existing installs.** `ReconcileToolPolicyCeiling` adds missing entries, so upgraded installs also get `allow`. `SeedConfig` gives core agents their policies only when it creates them, so saved agents, including a saved Omnipus, have no entry and follow the ceiling (Inferred). System agents such as the Judge get their policies again at every start, so they get the `deny`. No money can be spent until someone picks an image model. The spec tests both cases.

**Parameters:** `prompt` (required), `images` (paths, optional), `shape` (square, landscape, portrait), `size` (small, medium, large), `quality` (low, medium, high; default medium), `name` (optional). No provider names (R3). A size is always sent where the model accepts one.

### D2. Two ways of calling

**Today.** No image call exists. Chat clients come from `factory_provider.go::CreateProviderFromConfig`; `TestFactory_NoVendorCases` forbids provider names there.

**Decision.** A new package, `pkg/providers/images`, outside that factory:

```go
type Request struct { Prompt string; Images []Input; Shape, Size, Quality, Model string }
type Result  struct { Data []byte; PriceUSD *float64 }   // nil = provider gave no price
type Caller  interface { Create(ctx context.Context, r Request) (Result, error) }
```

- `images_api.go`: the Images interface. `google.go`: Google's own call. `rows.go`: one table, read as data.
- **A row holds** provider id, complete create and change addresses, way of calling, sign-in kind, how starting pictures are sent, quality and size translation, and a fixed model list where there is no live one.
- **MiniMax:** the picture address stands in the row, never derived from the chat address, which is `https://api.minimax.io/anthropic/v1` in `providers_catalog.json`. The catalog has two rows at minimax.io: `minimax` and `minimax-coding-plan`. Both get an image row, because the brief speaks of plan allowance. The two minimax.cn rows stay out.
- **Own address:** a provider entry with a changed `api_base` is not offered for pictures. Otherwise its key could go to a host it was not meant for. Tests inject the address through the constructor.
- **Keys:** `config.ModelConfig.APIKey()` of the configured row.
- **ChatGPT:** `NewStoreOAuthTokenSource("openai-chatgpt", DefaultCredentialStore, …)`, which returns token and account and refreshes them. `CodexProvider` keeps its own fields private, so we reuse the token source, not the provider. Headers follow `newCodexProviderWithBaseURL`. An expired sign-in gives `ErrProviderNeedsSignIn`.
- No fallback to another provider or to the API key.

### D3. The setting

**Today.** `image_model` (text) and `image_model_fallbacks` (list) sit in `pkg/config/config.go::AgentDefaults`. Production uses: `provider_dependents.go`, `rest_providers_delete.go`, and the variable `OMNIPUS_AGENTS_DEFAULTS_IMAGE_MODEL`. Tests use them in `provider_dependents_test.go` and `pkg/sysagent/tools/deps_restore_test.go`.

**Decision.**

1. New key `agents.defaults.image_creation_model` = `{provider, model}`. **Not** the old name: an old file holding text there would fail to load as a pair.
2. Remove both old fields, the variable and every reader. An old value is ignored with one warning at load, like `migration.go::warnRemovedModelFallbacks`. No conversion: it meant something else.
3. Contracts, written first: `ImageModel.yaml`, `ImageModelUpdateRequest.yaml`, `ImageModelList.yaml`; `GET` and `PUT` and `DELETE /api/v1/providers/image-model`; `GET /api/v1/providers/image-models`. Both path words become reserved, like `default-model`. `DELETE` clears the setting: the way to turn the feature off.
4. The write follows `rest_default_model.go::putDefaultModel` but checks the image rows, not the chat catalog. `providers.ResolveDefaultModelRow` would refuse `openai/gpt-image-2.6-flare`: the built-in list does not contain it.
5. Removing a provider clears the pair and still reports the role `image`, which `ProviderDependent` already has.
6. Model list: OpenRouter live (`/api/v1/images/models`), others from the row, ChatGPT one entry "ChatGPT images". If the live list fails, say so and allow a typed model id.

**Agent tools (parity).**

| Property | User (screen, API) | Agent |
|---|---|---|
| Read the current pair and possible models | yes | `list_models` gains `image_model` and `image_models` |
| Set provider and model; clear | yes | `set_config` on the new key, with the same check as the `PUT`; null clears it |

No seeded agent may call `set_config`: it is a management tool, denied by the custom-agent seed and absent from `role_policies_adr090.go::omnipusSupportedTools`. The default chat model has the same limit. Decision: keep it and document it as the deliberate difference; granting it would open far more than this setting. The agent then tells the user to open Settings, Providers, Image model. Parity test: a new `TestImageModel_AgentAndRESTParity` in `pkg/sysagent/tools`.

### D4. Saving the file

**Today.** `resolvepath.go::ResolveTurnFSPolicy` gives the working folder: the workspace's, or the agent's own home if it has none. `PathHandle.WriteFile` replaces an existing file, and there is no "create only if new" method. The image check in `read_image.go::inspectionImageResult` is private, returns a tool result and accepts PNG and JPEG only.

**Decision.**

| Topic | Rule |
|---|---|
| Folder | `images/` in the working folder; `name` is a file name, never a path |
| Name taken | `boat (2).png`, the form the Library uses (`pkg/library/transfer.go`); new `PathHandle.WriteNew` creates only if absent, so two calls at once cannot overwrite each other |
| Ending | from the content (R2); PNG, JPEG and WebP accepted |
| Size | `AgentDefaults.GetMaxMediaSize` (20 MB by default) and 16 megapixels; the answer body is capped before decoding |
| Check | the picture must decode; extract the check from `read_image.go` and share it |
| Starting pictures | the same read check as `send_file` (`resolveAutoCheckedPath`); PNG, JPEG, WebP; HEIC refused with a clear text; at most 4 (assumption) |
| Chat outside a workspace | the agent's own folder, `images/`. The picture appears in the chat but is **not** in a Library; the result says so |

Uploaded pictures are already reachable as `.library/<name>` (`upload_workpath.go::LibraryDirName`). `pkg/media/resize` is not used: its limits belong to chat models.

### D5. Showing it

**Today.** `ToolResult.Media` leads to `SendMedia` or the web chat, and the picture also goes to the chat model (`loop_media.go::attachToolResultMedia`).

**Decision.** Reuse that path. Move the store-and-pin part of `send_file` into a shared helper. The result names the file and adds the Library link on web chat (`LinkLine`).

**Must change: a paid picture must survive a failed delivery.** When `SendMedia` fails, the loop replaces the whole result with "failed to deliver attachment". The model would think that nothing was made and may pay again. A new internal flag on `ToolResult` keeps the success and adds "saved as …, but could not be sent to this chat".

| Chat | What the code does |
|---|---|
| Web chat | picture |
| Telegram | photo; as a file if Telegram refuses the dimensions |
| Matrix, QQ, Weixin, Feishu (64-bit) | picture message |
| WeCom | picture up to 2 MB, otherwise a file |
| Discord, Slack | file upload; shown inline by the app (Inferred) |
| LINE | **only the text** `[image: name]`, reported as success |
| DingTalk, Google Chat, IRC, WhatsApp | cannot send media: error |
| Feishu on 32-bit | error |

**Main conversations are different.** If a chat app feeds an agent's Main conversation, the file is deliberately **not** sent out (`connector_egress.go::mainConnectorTurn`, `mainConnectorMediaNote`). The agent must attach it with `answer_request`. We keep that rule; the result text tells the agent. For LINE, the result says the picture itself was not delivered.

### D6. Money

**Today.** `prompt_cache_accounting.go::accountProviderCall` calculates the price from the catalog (`promptcache.Price`) and has no place for a reported price. It also calls `SetLastUsage`, which describes the chat model's last call. An image call must not go through it.

**Decision.**

- The tool reports each paid call through a recorder that the loop puts into the tool's context. It fires **when the provider answers**, before saving, delivery or Stop can drop the result. An aborted turn returns early in `loop_run_turn_tools.go`, so a field on the result would be lost.
- New `turnState.accountImageCall` writes one invisible transcript entry, adds to turn and group-chat cost, and leaves last-usage alone.

| Case | Class (`promptcache/price.go`) | Text |
|---|---|---|
| Price reported | `priced`, exact | "0.04 USD" |
| No price, or the wait was stopped or timed out | `unpriced` | "price unknown", never 0 |
| ChatGPT sign-in | `subscription` | "part of your ChatGPT plan" |

- New stored facts: a mark for "price reported by the provider", and a count of unpriced **calls**. Today only unpriced tokens are counted, so a picture without tokens would silently look free.
- Group chats: `roomCallCost` prefers an installed price calculator over the call's own price; a reported price must win.
- R1 also drops token counts, so pictures do not appear in token totals. For OpenAI, Google and MiniMax this means "price unknown". See Q2.

**Where cost is visible today.** Confirmed: only group chats show dollars (`RoomHeader.tsx`, `ParticipantsPanel.tsx`). `sessionCost` is kept in the chat store but no screen shows it. `UsageScreen.tsx` shows tokens, and `/stats/tokens` promises "No dollar estimates". `docs/settings.md` is right.

**What showing it would need** (open, Q1):

| Place | Work |
|---|---|
| Usage page | cost, unpriced-call count and plan-call count in `TokenUsageSummary.yaml`, `AgentTokenEntry.yaml` and `ModelTokens.yaml`; `session.ModelTokens` has no cost field yet; a column and total on the page. Chat costs there are catalog estimates and picture prices are exact: show pictures as their own line |
| Chat | cost and class on the tool result in `asyncapi.yaml` and in stored history; one line under the picture |

### D7. Time, Stop, no second payment

| Layer | Today | Decision |
|---|---|---|
| Turn, tool runner | no time limit (`loop_run_turn.go` uses only a cancel; `registry.go` has none) | none |
| Web client | `common.NewHTTPClient`: 120 seconds in total | own client, 660 seconds |
| Gateway write limit, 30 seconds | web requests only; the picture is made inside the turn | no change |
| "Typing" in chat apps | ends after 5 minutes (`manager.go::typingStopTTL`) | accept; not extended |

- **Stop:** `cancel.go::RequestCancel` first asks gently, then cancels the turn after 3 seconds (`requestHardAbort`). That ends the request, so Stop can take about 3 seconds. The provider may still charge.
- **While waiting:** the web chat shows the running tool. The tool description tells the agent to announce a wait first. No new progress message.
- **No repeat by our code.** The tool does not use the model fallback chain or the OpenAI library. Go's web client may repeat a request on a dead connection or a refused stream, and follows 307/308 redirects by sending the body again. So: a fresh connection per call, `GetBody` unset, redirects refused, and **no** `Idempotency-Key` header, because Go treats that header as permission to repeat. A test counts requests on the server for a dropped connection, a timeout, 429, 500 and 307.
- **What remains:** the model can call the tool again, and a restarted task run could ask again (`task_run_loop.go`). After a timeout the text says: "The picture may already be charged. Do not try again unless the user asks."

### D8. Trust boundary

- Decode only `b64_json` and `usage.cost` (Google: the picture part). Test R1: a large extra field must appear in no history, log or model call. The raw body is never logged.
- **A web address instead of data:** refused, never fetched. No server-side request to a foreign address is possible. Every row asks for data; that OpenAI, MiniMax and ChatGPT honour this is Unmeasured, and a connection that returns only an address needs a new decision.
- `common.GuardTransport` still applies on the hosted edition.
- **Errors** become fixed texts: not set up, sign in again, no credit, too many requests, refused by content rules, timed out, provider error, answer was not a picture. The provider's own error message goes to the log only, shortened to 300 characters and with secrets removed; it never reaches the model.
- The price must be a finite number of 0 or more; otherwise "price unknown".
- Descriptions and starting pictures go to the image provider, which may differ from the chat provider. The Settings text says so.

### D9. ChatGPT sign-in: what lands if it does not work

It is its own row and its own test. If the lead's measurement fails, or it cannot create **and** change, the row and its Settings entry are left out and the other four connections land. No hidden switch and no fallback to the API key. The founder is told, because he named it for the first version.

## Where the brief and the code disagree

1. **"The tool also hands the picture to the chat"**: not in a Main conversation fed by a chat app, not on LINE, and four chat apps cannot send media at all (D5).
2. **Delivery is not safe to reuse as it is:** a failed delivery erases the success of a paid call (D5).
3. **`accountProviderCall` cannot be reused:** it ignores reported prices and changes last-usage (D6).
4. **"Same cost display as a chat model"**: there is none outside group chats (D6). So the proof "cost in the chat compared with the bill" cannot be done as written.
5. **`read_image.go` and `pkg/media/resize` are not ready to reuse** (D4).
6. **"Only the 'what uses this provider' list still reads them"**: provider removal, an environment variable and a restore test also use the old fields (D3).
7. **"Chosen like the default model"**: the picker can be reused, its server check cannot (D3).
8. **The ordinary web client stops at 120 seconds**, not 600 (D7).

## Consequences

**Positive:** no new dependency and no plug-in system; a further provider is one table row; paid pictures are saved and counted even if delivery fails.

**Negative:** three shared places in the agent loop change (delivery failure, recorder, cost entry), so the hands-on test on the exact commit is mandatory. Each picture also goes to the chat model and adds input cost there. Four of the five connections report no price.

**Neutral:** no spending limit exists in the product, and this epic adds none.

## Open founder questions

- **Q1. Where is the price shown?** Usage page only (he leans this way), in the chat, or both. The data is stored either way.
- **Q2 (Chief Architect).** R1 drops token counts too. Keep it (recommended: simple, but such pictures leave no trace on a tokens-only Usage page), or also keep the token total?

## Risks

| Risk | Answer |
|---|---|
| ChatGPT pictures Unmeasured; address not documented | D9 |
| OpenAI and Google keys come later; MiniMax calls also unmeasured | build against recorded shapes; no landing without a real create and change on each |
| Quality and size differ per model | the row leaves out what a model does not know; OpenRouter lists it per model |
| Upgraded installs give a saved Omnipus the tool | test in the spec (D1) |

## Overlaps with other epics

- **#2305 Fewer permission questions:** no spec yet. Likely `auto_approve.go`, `defaults.go`, `seed.go` (Inferred).
- **#2162:** its GitHub text is about a missing effort chip when a chat opens, not model choice in general. Little overlap (Inferred).
- **#1604:** its GitHub text is the notifications epic, not model or connection errors. Possible overlap in chat error lines only (Inferred).

## Files per building step (input for the parallel map)

**Step 1: tool, setting, saving, showing, OpenRouter.** Contracts first, one owner.

| Side | Files |
|---|---|
| Contracts | `contracts/openapi.yaml`, new `ImageModel*.yaml` schemas, generated files |
| Server: calling | new `pkg/providers/images/` (`images.go`, `images_api.go`, `rows.go`) |
| Server: tool | new `pkg/tools/create_image.go`; `send_file.go`, `read_image.go`, `resolvepath.go`, `result.go`, `auto_approve.go`, `general_builtin_catalog.go` |
| Server: loop and cost | `pkg/agent/loop_wire.go`, `loop_run_turn_tools.go`, `prompt_cache_accounting.go`, `room_request.go`; `pkg/session/daypartition.go`, `entry_stats.go` |
| Server: setting and permission | `pkg/config/config.go`, `migration.go`, `defaults.go`, `tool_visibility.go`; `pkg/coreagent/seed.go`, `role_policies_adr090.go`; `pkg/gateway/rest.go`, new `rest_image_model.go`, `provider_dependents.go`, `rest_providers_delete.go`; `pkg/sysagent/tools/config.go`, `provider.go` |
| Screens | new `src/components/settings/ImageModelCard.tsx`; `ProvidersSection.tsx`, `savePlanner.ts`, `RemoveProviderDialog.tsx`; `src/lib/api/providers.ts`; the tool's label in the chat |
| If Q1 says so | Usage: `rest_stats.go`, `UsageScreen.tsx`, three token schemas. Chat: `asyncapi.yaml`, the tool result line |

**Step 2: OpenAI key, MiniMax, ChatGPT sign-in.** `rows.go`, `images_api.go`, new `chatgpt.go` for the sign-in, their tests. No screen files.

**Step 3: Google.** New `google.go`, one row in `rows.go`, tests. No screen files.

`rows.go` is the only production file shared by steps 2 and 3; give it one owner.

## User documentation to change

`docs/providers-and-models.md` (choosing an image model, what each connection supports), `docs/settings.md` (the new card; the Usage text if Q1 changes it), `docs/tools.md` and `docs/reference/built-in-tools.md` (the tool and its permission), `docs/library.md` (the `images` folder), `docs/connectors.md` with the LINE, DingTalk, Google Chat, IRC and WhatsApp pages (what arrives there), `docs/security.md` (what is sent to the image provider), `docs/operations/configuration.md` (new key, removed keys), `docs/troubleshooting.md` (error texts).
