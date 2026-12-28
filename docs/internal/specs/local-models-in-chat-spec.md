# Local models picked in the chat

Status: ready to build, 28 Dec 2026. Part of #2366. Size: Feature (contract and `pkg/agent` change), one small landing.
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
- **FR-3** With several rows of the same provider, the order is the one of `candidateProviderRows`: a row with exactly this model, then a row that lists it, then the first other local row.
- **FR-4** A local provider that is not set up stays refused.
- **FR-5** A model named without a provider resolves as today. It does not match a local provider that doesn't list it. `ProviderOffers` is unchanged.
- **FR-6** Cloud providers and self-added providers on the internet are unchanged: an unknown model is refused before any call.
- **FR-7** Omnipus asks the local program no extra question per message. If the program doesn't have the model, the person reads an understandable error. No other model answers in its place without a word.
- **FR-8** `get_agent` reports a local model of a provider that is set up as offered, because the agent can use it. A model name without a provider is reported as today.
- **FR-9** When the turn is refused and there is no reply, the person reads exactly: "The model you picked isn't available. Check the model in Settings." The code stays `model_unavailable`. The sentence is a variant `no_reply` of that code in `contracts/components/schemas/LLMError.yaml`.
- **FR-10** When the turn goes on with the agent's own model, the sentence of today stays: "The model you picked isn't available. Any reply here came from the agent's own model. Check the model in Settings."
- **FR-11** The person sees the sentence of FR-9 in the chat live and after a reload, and their message is kept.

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
| 8 | The local program answers "model not found": the person gets an error, no call to any other provider or model without a visible note | FR-7 |
| 9 | `get_agent` reports the local model as offered, without a warning | FR-8 |
| 10 | Refused turn: exact sentence of FR-9 in the live event and in the stored entry, no reply, the message is kept | FR-9, FR-11 |
| 11 | The screen shows the sentence of FR-9 live and after a reload | FR-11 |
| 12 | A failed switch without a named provider keeps the sentence of FR-10 | FR-10 |

By hand: a real local program with two installed models, only one of them in the settings. First on a version without this change (fault visible), then with it. Pick each model in the chat, reload once. Then pick a model that has been removed from the program.

## Not part of this

- No change to the picker, to how a chat keeps its model (#2162) or to the model set on an agent.
