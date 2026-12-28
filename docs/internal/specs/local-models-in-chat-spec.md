# Local models picked in the chat

Status: Approved

Ready to build, 28 Dec 2026. Part of #2366. Size: Feature (contract and `pkg/agent` change), one small landing.
Sources: brief of Team C and rulings of the Chief Architect, both 28 Dec 2026.

## Problem

Someone runs models on their own computer (Ollama, LM Studio). The picker next to the message box asks the local program and offers every installed model. A model that is not written in the provider's settings is then refused in the chat: "The model you picked isn't available." The same model works when it is set on the agent.

Three places use three rules today:

| Place | Rule for a local provider |
|---|---|
| Picker (`pkg/gateway/rest_providers_catalog.go::providerModelList`) | everything the local program reports |
| Message in the chat (`pkg/modelresolve/resolve.go::Pair`, rule 1b) | only the row's `model` or its `models` list |
| Model set on the agent (`pkg/agent/provider_routes.go::candidateProviderRows`) | any model, as long as the provider has a row |

## Requirements

- **FR-1** When a message names both a provider and a model, and the provider is local and set up, the chat accepts the model. The call goes to that provider with that model.
- **FR-2** "Local" is the existing single rule, `catalog.DeriveLocality`: the built-in local providers, and self-added providers whose address is on the own computer or a private network. There is no second definition.
- **FR-3** With several rows of the same provider, the order is the one of `candidateProviderRows`: a row with exactly this model, then a row that lists it, then the other rows of the provider. Inside each step the first row that can be used wins: its key reference resolves, its address is well formed, and a client can be built for it (on the hosted edition this includes that the address is allowed). This is the order the chat had before, unchanged. The choice is made in one place: the approval of the picked model, the chat request and the context length question (FR-13) use the same row, and one shared check decides whether a row can be used; no request is sent for it. A model that no row names is approved only when that row is local; otherwise it is refused as before and nothing is sent. Not part of this: when the same model is saved in two rows, the client of the default model still rotates between them as before.
- **FR-4** A local provider that is not set up stays refused.
- **FR-5** A model named without a provider resolves as today. It does not match a local provider that doesn't list it. `ProviderOffers` is unchanged.
- **FR-6** Cloud providers and self-added providers on the internet are unchanged: an unknown model is refused before any call.
- **FR-7** Omnipus asks the local program no extra question per message. If the program doesn't have the model, the person gets an error, and no other model answers in its place without a word. The sentence is today's general one ("This turn didn't finish, and we can't tell why. ..."), because Omnipus treats a plain 404 as an unknown cause. A sentence of its own for this case isn't part of this landing (Chief Architect, 28 Dec 2026, 02:39Z); it is on the list of side findings. The same general sentence appears when the question for the context length (FR-12) is itself answered with "model not found" (404): the advice to set a context length would not help there.
- **FR-8** `get_agent` reports a local model of a provider that is set up as offered, because the agent can use it. A model name without a provider is reported as today.
- **FR-9** When the turn is refused and there is no reply, the person reads exactly: "The model you picked isn't available. Check the model in Settings." The code stays `model_unavailable`. The sentence is a variant `no_reply` of that code in `contracts/components/schemas/LLMError.yaml`.
- **FR-10** When the turn goes on with the agent's own model, the sentence of today stays: "The model you picked isn't available. Any reply here came from the agent's own model. Check the model in Settings."
- **FR-11** The person sees the sentence of FR-9 in the chat live and after a reload, and their message is kept.
- **FR-12** The first message to a local model is not refused only because the answer about its context length is still on its way. Where a turn is refused today for an unknown context length, it first waits if a lookup for that model is running, at most until that lookup's own time limit, and then calculates once more. It ends at once when the person stops the turn, and it starts no second lookup. This holds for a picked model and for a model set on the agent. If no lookup is running and none can be started, there is no wait. A lookup ends in one of three ways besides a context length, and they are told apart: Known limit: when two chats ask at the same moment and the second asks again before the first has read its result, the first can name a missing context length instead of the real cause. Its next message names the right one.
  - **Nobody answered** (no connection, or the time limit passed): the message is refused with the existing sentence of the code `network` ("We couldn’t reach the model provider. ..."), not with the advice to set a context length. The next message of a person or a task asks again at once and waits as above. There is no timer in the background, and several chats at the same time share one question.
  - **The server says the model does not exist** (404): the general sentence of FR-7. As after no answer, the next message asks again at once and waits, so a model that was installed meanwhile is found.
  - **The server answered without a context length, or refused**: the refusal of today (`context_window_unknown`). Only in this last case Omnipus does not ask again about that model at that address for 15 minutes; messages in that time are refused at once with the same sentence. This pause belongs to the connection as it was saved: a corrected key or password at the same address ends it, and the next message asks again. Other places that show or use the context length do not wait.
- **FR-13** For a local provider of the catalog (Ollama, LM Studio, vLLM) the context length is asked at the address saved in Settings, the same address the chat request goes to; without a saved address, at the catalog's address. If the provider is set up twice, the size comes from the connection the turn uses. The question carries only the key of the connection it goes to, or none; never the key of another connection. This also holds for a model set on the agent. Address and key come from the same saved settings, also while new settings are being applied. The question follows no redirect. On the hosted edition a saved address that the chat refuses is not asked, and its key is not read. When the provider has saved connections and none of them can be used, nothing is asked, also not at the provider's default address, and the refusal is the one of the unusable connection. Nothing secret in a saved address (user name, password, query values) is written to the log, an error text or the cache file. Cloud providers stay as they are. The size belongs to the address and the model: two connections with the same address that differ only in the sign-in share one remembered size. If a server gives a model another size for another sign-in, the person sets the context length under Settings, Limits.

## Tests

| # | Row | Requirement |
|---|---|---|
| 1 | Built-in local provider, row lists only model A; the message names this provider and model B: accepted, the call goes to that provider's address with model B | FR-1 |
| 2 | The same with a self-added provider on the own computer, and one on a private network address | FR-1, FR-2 |
| 3 | Two rows of the same local provider, the second lists B: the second row's address is used. A row with exactly B wins over a row that lists it | FR-3 |
| 4 | Local provider without a row: refused, no call | FR-4 |
| 5 | Model B without a provider: not resolved. `TestResolveModelCfg_LocalRowUsesItsManualList` unchanged and green | FR-5 |
| 6 | Cloud provider with an unknown model: refused, no call | FR-6 |
| 7 | Self-added provider on the internet, model not in its list: refused, no call | FR-6 |
| 8 | The local program answers "model not found": the person gets exactly one error, today's general one, without raw text from the program; no call to any other provider or model without a visible note | FR-7 |
| 9 | `get_agent` reports the local model as offered, without a warning | FR-8 |
| 10 | Refused turn, with a picked model that names its provider and is **not** local (a local one is let through by FR-1): exact sentence of FR-9 in the live event and in the stored entry, no request to any model, no reply, the message is kept | FR-6, FR-9, FR-11 |
| 11 | The screen shows the sentence of FR-9 live and after a reload | FR-11 |
| 12 | A failed switch without a named provider keeps the sentence of FR-10 | FR-10 |
| 13 | Cold cache, local provider reports a context length: the FIRST message is answered by the model, for a picked model and for a model set on the agent; the size is asked once, not twice; a history too long for the new size is shortened before the request | FR-12 |
| 14 | Two chats pick the same new local model at the same time: both are answered, one lookup | FR-12 |
| 15 | The server answers the lookup without a context length, or refuses it: one refusal `context_window_unknown`, no chat request, the message is kept; within the 15 minutes the next message is refused without waiting and without a new question | FR-12 |
| 16 | The person stops the turn while it waits for the lookup: the turn ends at once, no chat request; closing the app while a turn waits does not hang | FR-12 |
| 17 | Ollama saved with an address other than the catalog's: size and chat request both go to the saved address, nothing goes to the catalog's; for a picked model and for a model set on the agent; provider set up twice with different addresses and keys: the size is asked at the connection the turn uses, with that connection's key; without a key of its own, no key is sent | FR-13 |
| 18 | Control: a cloud provider's lookup address is unchanged, also when its row has an `api_base` of its own | FR-13 |
| 19 | Nobody answers the lookup (connection refused, and separately the time limit): one refusal with the sentence of `network`, no chat request, the message is kept. The local program is then started: the NEXT message asks again at once, waits and is answered. Two chats at once share one question; no timer asks in between | FR-12 |
| 20 | The lookup is answered with 404 "model not found": exactly the general sentence of FR-7, live and stored, no chat request, the message is kept. The model is then installed: the NEXT message asks again at once, waits and is answered | FR-7, FR-12 |
| 21 | Provider saved twice, the first row cannot be used (key reference does not resolve): approval, context length question and chat request all use the second row, with its key only. The same when the first row's client can't be built. Same provider id saved first on the internet and second on a private address, neither lists model B: B is refused as before, no context length question and no chat request go out. The other way round (first private, second internet): B is approved and goes to the private row in all three places. Control: a cloud model that neither row lists but the provider's catalog offers still goes to the first usable row, as before | FR-3, FR-13 |
| 22 | New address with a new key saved while the app runs: the first context length question after the save carries the new key, and the first message is answered without a restart | FR-13 |
| 23 | Hosted edition, saved address not on the allow list: no context length question to that address and its key is not read; the question follows no redirect (a 302 answer counts as an answer without a context length) | FR-13 |

By hand: a real local program with two installed models, only one of them in the settings. First on a version without this change (fault visible), then with it. Pick each model in the chat, reload once. Then pick a model that has been removed from the program.

## Decisions after the reviews (28 Dec 2026)

| Time (UTC) | Authority | Decision |
|---|---|---|
| 06:49Z | Chief Architect | A context length question answered with "model not found" (404) shows the general sentence of FR-7; a timeout or an answer without a context length keeps the context length sentence |
| 06:49Z | Chief Architect | The connection is chosen once and used for the approval, the chat request and the context length question |
| 06:51Z | Chief Architect | If nobody answered the last question, the next message asks again at once and waits; the 15-minute pause stays only when the server did answer. No background timer; chats share one question; the refusal says that the provider can't be reached |
| 07:07Z | Chief Architect | Which row the chat uses does not change: exact, listed, then the first usable other row. Approval and context length question use that row; a model nobody lists is approved only if that row is local |
| 07:11Z | Chief Architect | A row whose client can't be built is skipped in all three places; one shared function decides it |
| 07:11Z | Chief Architect | The rotation between two rows of the same model stays as it is |
| 07:07Z | Chief Architect | After "model not found" (404) the next message asks again at once, as after no answer. Only an answer without a context length, or a refusal, keeps the 15 minutes |

## Not part of this

- No change to the picker, to how a chat keeps its model (#2162) or to the model set on an agent.
