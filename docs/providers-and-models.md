# Providers and models

Providers connect Omnipus to the services that run its models. This page helps you connect one, choose a tool-capable model, and plan for provider failures.

## What it is

A provider supplies access to one or more models. Omnipus ships with a catalog of supported providers and their known models. The live catalog appears when you open **Settings → Providers**, select **Connect a provider**, and choose a provider.

The catalog includes cloud services, local model servers, and custom endpoints. These are the main choices.

| Provider choice | How you connect | What to expect |
|---|---|---|
| Popular cloud providers | Enter an application programming interface (API) key or use **Sign in** when offered | The catalog supplies the known model list |
| ChatGPT (subscription) | Use **Sign in** with your OpenAI account | Uses your ChatGPT plan; this is where OpenAI sign-in lives |
| Other catalog providers | Search under **All providers** and enter the requested credential | Unsupported entries are disabled with a reason |
| Ollama and other local providers | Select the local provider and confirm its endpoint | Omnipus asks the local server which models are installed |
| Custom endpoint | Choose **Custom endpoint** and provide an ID, base URL, protocol, and API key | You add model names yourself when no live list is available |

## When you would use it

Connect a provider before assigning one of its models to an [agent](agents.md). Add another provider when you want a different model family, a local option, or a fallback if the first service is unavailable.

Use a fallback chain when an agent must keep working through temporary failures. A fallback chain is an ordered list: Omnipus tries the main model first, then each fallback in the order you set.

## How to add a provider

1. Open **Settings**, then select **Providers**.
2. Select **Connect a provider**. You see popular choices, recent choices, search, **All providers**, and **Custom endpoint**.
3. Choose a provider. If it has variants, choose the plan, region, and authentication method shown.
4. Enter the API key, or select **Sign in** when the provider offers it. Sign-in is offered only where Omnipus can actually sign you in. For OpenAI, that is the **ChatGPT (subscription)** provider; the plain **OpenAI** provider takes an API key only. A list of sign-in methods to choose from appears only when a company offers more than one. Today each company offers at most one, so no such list appears.
5. Select **Continue**, then complete the connection step. The provider appears in your configured provider list.
6. Choose a model in the **Default model** card, or open an agent and choose its model there.

**OpenRouter.** If an agent can't find some of its tools, check its permissions first. If your OpenRouter workspace offers **Tool search**, try turning it off and test in a new chat. See [An agent on OpenRouter says it can't find its tools](troubleshooting.md#an-agent-on-openrouter-says-it-cant-find-its-tools).

For device-code sign-in, Omnipus shows the provider's verification link and a short code. Open the link and approve the code with the provider; Omnipus then checks for completion. The sign-in API identifies this flow with `method: "device_code"`.

**Omnipus's model.** Omnipus, the system agent that creates and changes your agents, uses a model like any agent. If none works, it cannot plan — fix it without a chat: open **Settings → System agents**, choose **Edit** on Omnipus and pick a model from a connected provider. Saving works even while no model works, because it is a settings change, not a chat with the model.

For a custom endpoint, choose either the `openai-compatible` or `anthropic` protocol. Give it an ID that is not already the ID of a listed provider, for example `my-azure` rather than `azure`. Once the provider list has loaded, the form refuses a listed provider's ID. Enter the exact model names that the endpoint accepts. Omnipus cannot discover a custom endpoint's catalog for you.

## Picking a model when two providers offer it

The model pickers — next to the chat message box, on an agent's profile, and on the **Default model** card — list every model offered by your connected and signed-in providers, grouped under the provider that serves it.

The same model name can appear under more than one provider, for example when a local proxy serves models that a subscription provider also offers. When that happens, the check mark appears only under the provider whose row you actually picked — by mouse or by keyboard — and picking the same model under a different provider moves the check mark to that provider's row.

### Long model names

The same rules apply to every model picker: next to the chat message box, on an agent's profile (main model and **Add fallback**), on the **Default model** card, in **Memory & recaps**, in **Remove provider** and during onboarding.

- **Width.** The list is at least as wide as the button that opened it, and never narrower than 18 rem (about 250 pixels at the default text size; more with a larger text size). The picker next to the chat message box is wider: never narrower than 28 rem (about 390 pixels at the default text size), so almost every name shows in full. A list is never wider than the screen.
- **The current model.** When a picker opens, its list scrolls to the model that is currently chosen, so that model's row and its check mark are in view.
- **Where a name is shortened.** A name too long for its row is shortened at its **start**, so the end that tells similar models apart stays visible. For example, `anthropic/claude-opus-4.8-fast` can read `…claude-opus-4.8-fast`, and the provider part is the one hidden. Characters keep their order: a name that starts with `~` or ends with `)` reads the same as the model's name.
- **The full name.** With a mouse, point at a row to see the whole name. Screen readers read the whole name.
- **Recommended models.** On the **Default model** card the name keeps at least half of the row, and the **Recommended** label is shortened first.

One limit: two models from different vendors with the same long model name, for example `vendor-a/some-very-long-model-name` and `vendor-b/some-very-long-model-name`, can look the same when the vendor part is hidden. With a mouse, point at the row to see the full name before you pick it.

### The model a chat keeps

The chat's model picker remembers the model you picked **for that one conversation**. Leave the conversation and come back, switch to another chat and back, or reload the browser — the picker shows the model you last chose there. This browser remembers the choice until you change or clear it. The next message carries your choice. When it starts a new reply, that model is the first choice, not a guarantee of which model will answer. Picking a model while the agent is still answering doesn't change that answer. If your message joins the answer in progress, that answer keeps its model. If the message starts a separate reply, the new choice can apply there. Chat loops (`/loop`) and scheduled runs use the model set for the agent, not the one you picked in the chat. If a background result starts a reply in the same chat, it uses the choice last saved with a message there, not a choice you haven't sent. If no choice was saved, it uses the agent's settings. A result shown only as a notice doesn't use a model. A message that is refused because too many are waiting does not change the model for replies that are still to come. A native helper uses its own model settings until you send a message with a model in the helper's own chat.

If you haven't picked a model, the box shows the agent's default and the agent decides which model to use. This is true for new and old chats, whichever model wrote the earlier answers. If the agent's model changes while the chat is open, the picker shows the new one once the browser has loaded the change. In web chat, `/model` opens the picker; the name you type after it does not switch the model. Another limit: if your configuration sends simple messages to a light model, that model can answer a message for which you picked nothing, while the picker shows the agent's model. If your pick is available and the message starts a new answer, Omnipus tries it first.

You can choose an effort level without picking a model. This browser remembers the effort and sends it with your message without picking a model. If Omnipus knows what effort the model supports, it can adjust or omit the level; if it doesn't, whether the level is sent depends on the provider. See [Using the Omnipus interface](using-omnipus-ui.md) for more about effort.

Pick a listed **Default** row to keep that model and provider for this chat. If several rows are marked, check the provider in the agent's settings first. Picking a row saves that specific model and provider for this chat. One row works differently. Once both lists load without an error, the agent's model appears first, above the provider names, with a **Default** chip if there are other models to pick but its provider doesn't list it (or no provider lists it if the agent has no saved provider). Picking that row saves nothing: it removes this chat's model choice and its effort level, and the chat follows the agent's model again, also when the agent's model changes later. If Omnipus cannot load the provider or agent list, open the picker and press **Retry**. If no models are listed, choose **Enter manually** to type a model name instead. Press Enter or move focus outside the manual-entry area to use the name; Escape or **Back to catalogue picker** discards your edit. If the model list comes back while you're typing, it replaces the field and the unfinished name is lost. To clear a saved model name, delete it from the manual field and press Enter.

The picker also marks the conversation agent's **default model**: the row that carries the **Default** chip is the model the agent uses when you have not picked one. The chip follows the provider too: when the agent's default was saved together with a provider, only that provider's row for the model carries the chip — the same model name under a second provider is not marked. If the agent's model was saved without a provider, the chip marks the model name under every provider that offers it. To go back to the default, pick the **Default**-marked row deliberately; the conversation then keeps that choice like any other, unless it is the first row described above, which removes the choice instead.

The remembered choice is a per-browser convenience, not a server-side setting, and it covers **every** chat — workspace chats and unfiled chats (a chat outside any workspace, opened by link) alike. If you choose a model before a new chat has been saved, the first message is sent using that model. You can choose a different model in the same chat while delivery is still awaiting confirmation: the first request stays unchanged, and the newer choice applies to the next message. When delivery is confirmed with a conversation ID, Omnipus saves the latest choice made in that pending chat, even if you have since opened another chat. Opening an existing chat while that first message is pending restores the existing chat's own model; it does not copy the draft's choice into that chat. You do not need to wait for an answer before reloading once delivery has been confirmed. A browser with no choice of its own follows the agent.

If browser storage fails, a warning explains whether Omnipus could not **save** or **read** your model choices; damaged saved data is reported as invalid rather than treated as no choice. Choices made in the current page are still kept when you switch chats and return, but may be lost on reload. Check your browser's storage space and permissions. After fixing storage, select the model again to save it. The warning stays until you dismiss it, and does not stop you from using the selected model.

Two things to know:

- Some older saved values have no provider record, including recap models saved before Omnipus recorded `recap_provider`. New selections in **Settings → Memory & recaps** save the provider with the model. A model name you typed yourself has none either. With no saved provider, the picker marks a unique match. In chat, if the name matches the agent's model, the picker can use the agent's saved provider to mark its row.
- When you pick a model from the list in the chat, your message carries both the model and its provider, and Omnipus uses that provider. With a provider that runs on your own computer or private network, such as Ollama or LM Studio, you can pick any model the list shows, even one that isn't written in the provider's settings. If Omnipus can't set up that provider, for example because it was removed, it shows an error, stops before asking a model and keeps your message in the chat. Pick a working model and provider so the next reply can use it. If the provider rejects the request, a configured backup model may still answer. If you typed a name without a provider and Omnipus can't switch to it, it shows an error and tries the agent's configured models. A model it can match to one provider can be used directly. A request the provider rejects is a different error. The agent profile, the **Default model** card, and fallback entries also save the chosen provider. There is no create form in the app: new agents are created by asking Omnipus or through the REST API (see [agents](agents.md)).

### Keeping a chat on a local model

Set the local model as the agent's own model **and** as the **Default model** under **Settings → Providers**. The default model does most of the work beside the chat, so a cloud model there still receives words from it.

These can send words from the chat to another model or service:

- **The recap.** Auto recap is on by default on a new install. After the chat has been idle, it sends your recent messages to the recap model, or to the default model when no recap model is set. It does not use the model of the chat. Turn off Auto recap in **Settings → Memory & recaps**, or choose a local recap model there and remove cloud models from its fallbacks.
- **Other agents.** A helper, a teammate in a group chat, the Judge that checks goals and the Plan Supervisor each use their own model, or the default model when they have none.
- **Fallback models.** If the local model fails, the agent's fallback models are asked. A new agent has none; look under **Fallback models** in the agent's profile.
- **A second browser.** A model you pick in a chat is remembered only in the browser where you picked it. In another browser the box shows the agent's own model, and that model answers. With the local model set as the agent's own model, the chat stays local there too.
- **A light model.** If your configuration sends simple messages to a light model, that model can answer a message for which you picked nothing.
- **Voice messages.** If a voice service is set up, it receives the recording. A Groq provider with a key is used for this too.
- **Tools.** A web search sends the search words to the search service, and a page the agent opens receives what the agent types there. Connected apps and MCP servers receive what the agent sends them.

**Ollama cloud models are not local.** Ollama can also offer models that run [on Ollama's own servers](https://docs.ollama.com/cloud). You use them through the Ollama program on your computer, but your messages go to Ollama. Omnipus does not mark these models yet. To allow only models that run on your computer, [turn off Ollama's cloud features](https://docs.ollama.com/faq) in Ollama.

Chat titles, shortening a long chat and searching the memory run without a model.

## Choosing an image model

Agents make and change pictures with one image model that all of them share. It is separate from the models agents chat with. Choose it in **Settings → Providers**, on the **Image model** card below **Default model**. Until you choose one, agents can't make pictures.

The list shows only providers that are connected and that Omnipus can make pictures with:

| Provider | What you can choose | What to expect |
|---|---|---|
| OpenRouter | The image models OpenRouter lists right now that let Omnipus ask for a shape | Some models can only create pictures, not change them. The card says which |
| ChatGPT (subscription) | One entry, **ChatGPT images** | Creates and changes pictures. Uses your ChatGPT plan. ChatGPT may choose another shape or quality than the agent asked for |
| MiniMax (coding plan) | `MiniMax-H3-Image` | Creates and changes pictures |
| MiniMax (key without a plan) | `MiniMax-H3-Image` | Creates and changes pictures |
| OpenAI (key) | `gpt-image-2.6-flare`, `gpt-image-2.6-sunburst`, `gpt-image-2.5-flare` or `gpt-image-2.5-sunburst` | Creates and changes pictures. OpenAI may ask you to verify your organization first |
| Google (key) | Nano Banana 3, Nano Banana 2.1, Nano Banana 2 Lite or Nano Banana Pro | Creates and changes pictures |

The direct connections to OpenAI, Google and MiniMax with a key follow the providers' documentation and haven't been tried with a real account yet.

- **Own addresses.** A provider that you set to its own address (base URL) is not offered. If you change the address of the provider you chose, the image model can't be used any more.
- **Quality.** Agents can ask for low, medium or high quality. Not every model has this setting. With some models, low and medium give the same picture size.
- **When OpenRouter's list can't be loaded.** You can enter a model id for OpenRouter instead. Omnipus saves it without checking it.
- **Size of starting pictures.** An agent can use at most 4 pictures, together at most 40 MB. For OpenAI with a key, each can be at most 14 MB. For Google, all together can be at most 14 MB.
- **What is sent.** The descriptions and starting pictures go to the provider of the image model, which can be another one than your chat provider. Pictures are sent as they are, including data stored in them, such as the place where a photo was taken.

Removing the provider also removes the image model, and the confirmation says so. Signing out keeps it, but it can't be used until you sign in again.

**With an agent.** An agent can do the same if you give it two tools on its **Tools** tab. `set_config` sets `agents.defaults.image_creation_model` to an object with `provider` and `model`, or to null to remove it. `list_models` shows the chosen image model, whether it can be used, and what can be chosen.

**With a script.** `GET`, `PUT` and `DELETE /api/v1/providers/image-model` read, choose and remove it, and `GET /api/v1/providers/image-models` lists what can be chosen. `PUT /api/v1/config` works too, but it replaces the whole `agents.defaults` block: leaving out `image_creation_model` removes the image model.

## Model requirements

- **Minimum:** a model with a context window of at least **16,384 tokens (16k)**. Omnipus's built-in instructions need this much room.
- **Recommended:** **256,000 tokens or more** for long conversations, delegation and goals.

Choose models that meet these requirements for both the main model and its fallbacks. A context-length override cannot enlarge a model's actual window.

## Models known to support tools

Omnipus sends tool definitions with every model request. A model without tool use fails instead of continuing as a text-only model.

The following short list contains examples marked as tool-capable in the shipped catalog. Model availability still depends on your provider and account.

| Provider | Tool-capable model | Catalog model name |
|---|---|---|
| Anthropic | Claude Haiku 4.5 | `claude-haiku-4-5` |
| Anthropic | Claude Sonnet 4.6 | `claude-sonnet-4-6` |
| DeepSeek | DeepSeek Chat | `deepseek-chat` |
| Google | Gemini 2.5 Flash | `gemini-2.5-flash` |
| Mistral | Mistral Large | `mistral-large-latest` |
| OpenAI | GPT-4.1 | `gpt-4.1` |
| OpenAI | GPT-5 | `gpt-5` |
| xAI | Grok 4.3 | `grok-4.3` |

For any other model, check the provider's documentation for **tool use**, **tool calling**, or **function calling** for that exact model name. Do not assume every model from a supported provider can use tools. The model picker shows the live list but does not currently show the catalog's tool-use marker.

Some providers cannot be enumerated from a published catalog. Ollama and other local providers depend on what is installed on your machine, so Omnipus requests their live list. A custom endpoint has no catalog to enumerate; you maintain its model names under **Models** in that provider's settings.

Editing a custom endpoint's model names keeps its saved base URL and protocol; you do not need to enter them again. You only enter both when you first add the endpoint. If a save is refused, Settings shows the reason and keeps your unsaved model names in the editor so you can fix the problem and save again. If the endpoint was removed or changed while you were saving, the save fails and asks you to reload.

## What the provider check proves

When Omnipus configures a provider with `configure_provider`, it checks the saved entry straight away: the configured endpoint (your own address if you set one, otherwise the catalog's) is asked for its model list over that provider's protocol, with the saved key. A local provider such as Ollama is checked without a key. The result is `working` when the list comes back and `saved but not working` with the reason otherwise — a refused key, an unreachable address, or a protocol that has no model list. A passing check does not prove that a particular model runs, that you have quota, or that the model supports tools.

### The key check when you save a key in Settings

Saving an API key in **Settings → Providers**, the **Test** button, and the key step of onboarding (in the web app and in the CLI wizard) check the key with a very small chat request (usually one; if the provider says the model is not found, Omnipus tries up to two more models, or first asks the provider for its model list). The request goes to the same address, in the same format, that your chats use: an `anthropic`-protocol provider (Anthropic, MiniMax and other providers whose catalog entry uses that protocol, and a custom endpoint saved with `anthropic`) is asked at `/v1/messages` with the key in the `x-api-key` header; Amazon Bedrock is checked through its own Converse request; every other provider is asked at `/chat/completions` with the key sent as a bearer key (and in the `X-Api-Key` header), as before. A provider saved with one of its other listed protocols is checked over that protocol, also when you only change its key later.

When you add a built-in provider without choosing a model, Omnipus checks the key with, and saves, a real model from that provider's catalog entry (the first recommended chat model, or the first catalog chat model that supports tools when none is recommended). Before, it saved and checked the placeholder model `default`, which no provider offers. A provider whose catalog entry lists no model at all (a custom endpoint, for example) still saves the placeholder `default`; the key check never sends that placeholder as the model, and picks its test model the usual way instead.

The main results:

| Result | When | What happens |
|---|---|---|
| The key works | The provider accepted the request, or answered a bad request without naming the key as the problem | Saved, no warning |
| `The API key was rejected by <provider>…` | The provider said the key is wrong or revoked. This now also covers Google's and xAI's way of saying so, which used to be read as a working key | Not saved |
| `<provider> answered, but the address or model was not found. Check the address and the model name. …` | The provider was reached but answered "not found" (HTTP 404, 405, 410 or 422) — a wrong address or a model the provider does not offer, including a model a local server such as Ollama has not pulled | Saved with this warning |
| `Couldn't reach <provider> to check the key — check your internet connection. …` | No answer at all (no connection, time-out), the provider was busy or failing (rate limit, server error), or its answer could not be read | Saved with this warning |
| `Couldn't reach <provider> — the local server doesn't seem to be running. …` | The same for a provider on this computer (`localhost`) that did not answer | Saved with this warning |

Before this change, a provider that answered "not found" was reported as an internet problem, or for a local server as "not running".

`configure_provider` also has a dry run (`dry_run`): it checks the provider id, the key's shape and the address's shape, saves nothing and contacts nobody.

`list_models` lists models through each configured provider's saved endpoint the same way. Asking it for a provider that is not configured is an error that says so, instead of an empty list. `list_providers` shows each provider's effective endpoint (`api_base`), protocol and the name of its saved key reference (`api_key_ref`, never the key), and `test_provider` accepts every provider `list_providers` shows.

## Limits and things to watch

A fallback is not used for every error. Omnipus moves to the next model after temporary failures such as timeouts, connection drops, overload, or rate limits, after a `bad_model` answer when a backup model is configured, and after the provider rejects the request (see below). It skips a model that is cooling down after recent failures. A model whose plan is used up is asked once, without a retry, and the next model answers; see [Troubleshooting](troubleshooting.md#the-model-provider-cant-be-reached-or-is-busy). After a lost connection (for example an internet outage), the pause is one minute. Repeated rate limits and other errors make it longer in steps, up to one hour. An error that arrives while a model is already paused does not change the pause. A successful request clears that model's cooldown.

If a provider connection drops before a response starts streaming, Omnipus may retry within the same chat turn. In web chat, that recovery does not create a separate completed assistant reply: the chat stays active and **Stop** remains available until the turn genuinely finishes. Provider rate-limit countdowns and fallback notices are separate from this transport recovery.

Authentication and billing failures also move to the next model. So does a `bad_model` failure — an HTTP 400 response that specifically says the model was not found or is not offered: Omnipus tries the next model, and a fallback notice names both models and says plainly that the first was not found or not offered by its provider. A request the provider rejects (an HTTP 400 such as an invalid request format or an image-size error) also moves to the next model, and the fallback notice reads "Answered by the Fallback model (…) because … was unavailable." A rejection does not put the model in a cooldown: the next request tries it first again. Context overflow, a recognised content-policy refusal, and cancellation prevent switching to another model. A context overflow enters the history-shortening path when further shortening is possible; a recognised refusal is never sent to another provider to get around it. An error Omnipus cannot classify also stops the chain. If an attempt has already shown part of its reply, a later failure ends that attempt without switching to another model. A refusal is recognised by one rule. First, the provider's own documented refusal code or type decides, whatever its message says: `content_policy_violation` or `refusal` (OpenRouter, including its `error_type` field), `content_filter` (Azure OpenAI), and `moderation_blocked`, `image_content_policy_violation`, `misalignment_policy_violation` or `bio_policy` (OpenAI). Second, without such a code, Omnipus checks the error message for supported refusal wording, such as "blocked by content filter", "flagged as violating our usage policy" or "the model refused to answer". Merely naming a policy service does not establish a refusal: for example, a 403 saying "this API key cannot use the content filtering service" remains an authentication failure.

A directly negated phrase such as "the request was not blocked by our content filter" does not establish a refusal either. If there is no other refusal evidence, the error follows its ordinary classification; an HTTP 400 rejection can therefore move to the next eligible fallback. An unrelated "no" or "cannot" elsewhere in the message does not cancel a matched refusal: "No response: blocked by the content filter" and "The request cannot be completed without violating our usage policy" both stop the chain.

This is a limited wording check, not a general understanding of English. In particular, "without" does not cancel a match: even "processed without violating our usage policies" is treated as a refusal. This conservative limitation keeps genuine "cannot … without violating …" refusals from being sent to another provider.

Third, a few statuses keep their own meaning even when the error looks like a refusal: payment required (402) and rate limit (429) still move to the next model as billing and rate-limit failures, and a server error (5xx) is never a refusal. Any other client-error status follows the evidence: OpenRouter, for example, sends its refusals and guardrail blocks as HTTP 403, and that 403 stops the chain, while a 403 about the key or account still moves to the next model. An error reported inside a streamed reply follows the same rule, with its numeric code standing in for the status — for an OpenAI-compatible stream (OpenRouter's `metadata.error_type`) and for an Anthropic-protocol stream (its `error.error_type`, whether or not usage arrived first); there, a code that itself names one of those exceptions (such as `insufficient_quota`, `rate_limit_exceeded` or `server_error`) keeps its meaning the same way. A tool or parameter name that merely contains such a word (for example `mcp_review_refusal` or `content_policy_check`) is not a refusal. If Omnipus does not recognise the refusal wording, the error follows its other evidence. An ordinary HTTP 400 rejection can move to the next eligible model, but an unrecognised streamed error code can stop the turn without a fallback. A refusal is never turned into another answer: if its text also says the model cannot view an image, the chat shows the refusal, not the "I can't view images" advice. A context overflow is recognised the same way whether the provider sends it as an HTTP error or as an error inside a streamed reply, including a streamed error whose overflow is given only in OpenRouter's `error_type` field, and a name such as `lookup_context_length_exceeded` is not one, in an HTTP error or a streamed one. When the rejected request carried a reasoning-effort setting, Omnipus first resends it once to the same model without that setting, as before. How the resend ends decides what happens next: if it fails with an error that would normally move to the next model (a timeout, a rate limit, another rejection), the original rejection is kept and the next model takes over; if it is refused for content policy, the chain stops; if it overflows the context, the conversation is shortened instead; if it fails with an error Omnipus cannot classify, or the request is canceled, the turn stops and the next model is not asked. Each rejection a fallback recovered from is recorded in the gateway log at warning level as `provider rejected the request; the fallback answered`, with the model, the status, the provider's error code and the turn, never the request or the provider's error text. If every eligible model fails or is cooling down, the request fails with the recorded attempts. The chat keeps the applicable error explanation: an otherwise unclassified HTTP 400 produces the provider-request-rejected notice, while a specific cause such as an oversized image keeps its own message. A `bad_model` that no backup could absorb — no other model is configured, or every model in the chain was rejected this way — tells you to choose a model offered by that provider in the agent's settings.

A native conversation turn uses the selected provider's configured connection even if the agent has only one model candidate. It never substitutes the global-default connection for a missing named route. If the provider's saved credentials or endpoint settings cannot produce a usable connection, the turn stops before sending a request for that pair, with a `model_route_unavailable` notice naming the provider and model. Fix those settings, then send the request again. When several rows name the same pair, usable rows are tried in configured order; a missing credential reference or invalid endpoint does not override a working row. A light model keeps its own resolved connection, including when it shares a provider name with the main model but uses another endpoint. Cloud-model lookup also checks the full catalog, not just the saved model pick list.

A model name can be offered by more than one connected provider. For example, `gpt-5.4` is offered by both **OpenAI** and **ChatGPT (subscription)**. If you pick such a model from the list in the chat, Omnipus uses the provider you picked it under. The name is ambiguous only when no provider is known, for example because you typed it by hand. Omnipus then does not guess which account to bill: an error appears in the chat, the reply uses the agent's own model, and the server log says `model "gpt-5.4" is offered by several providers (openai, openai-chatgpt); choose the provider`.

An agent whose model was saved without a provider is resolved differently when the agent starts. If its model name is ambiguous, it can start on the default provider instead of asking. Pin every agent's model to a provider: choose the model together with its provider in the agent's model setting.

When an agent's model was saved without a provider, its context window now comes from the provider the model actually runs on. Before, it came from a 128,000-token fallback. For example, `z-ai/glm-5.3` on OpenRouter now gets its catalog window of 1,048,576 tokens. An agent that runs an external command-line tool manages its own context, so it has no Omnipus context window.

You set fallbacks per agent. Open the agent's profile and use **Fallback models** on the **Basics** tab. Their order matters. A fallback should use a tool-capable model and a provider with valid credentials; otherwise it cannot rescue the request.

Every fallback is a provider and a model together. Saving a fallback without a provider is refused, and the error names the entry. Omnipus never guesses a provider for a fallback. A fallback saved without a provider before this change is not used: the agent runs on its main model and its complete fallbacks, and the server log names the incomplete entry each time the agent loads. In the agent's profile that fallback is marked **Incomplete — choose a provider or remove it**: pick its provider, or remove it. Until every fallback has a provider, other changes to the profile still save, but changes to the fallback list do not. The fallback picker only offers models listed by a connected provider, so a new fallback always has both.

**Where fallbacks come from.** Each agent has its own fallback list, set under **Fallback models** on its profile's **Basics** tab, each entry a provider and a model. An agent without fallbacks of its own runs on its main model only; nothing is inherited, and Omnipus never guesses a provider. A `config.json` key `agents.defaults.model_fallbacks` is not a setting: Omnipus starts normally, ignores it, and logs this warning once at load: `removed setting, ignored: agents.defaults.model_fallbacks — set fallbacks per agent as provider/model pairs`.

**When a provider address is refused.** If the SSRF guard (`sandbox.ssrf`) is on, saving a provider address checks where it leads, with or without an API key in the same save. An address that leads to a loopback, private or metadata address is refused with HTTP 422 and the message "The provider address points at an internal network, which is not reachable from here. Use the provider's public address." An address whose host name does not resolve gets its own message: "The provider address was not found: its host name did not resolve. Check the address for typos." These replace the earlier texts "provider endpoint not allowed (SSRF guard)" and "endpoint not allowed"; the status codes are unchanged. For a custom provider, if the address itself is allowed but redirects the key check to a refused address, the save is refused the same way, with HTTP 422 and the internal-network message, and neither the provider nor its key is saved. A local provider such as Ollama on `localhost` is not refused on a local install, and its model list still loads. Whether a built-in provider counts as local comes from the catalog, not from the connection type in the request. A save that names a connection type the built-in provider does not offer is refused with HTTP 400 and the message "This provider does not support the connection type that was sent. To use a different type, add it as a custom provider." and nothing is saved.

On the hosted edition the check is always on, even when `sandbox.ssrf` is off. A built-in provider keeps its own address: an address on one is refused unless the operator's allow list names its host, and a local provider address is refused too. The allow list can be changed only by the operator. If a saved address on a built-in provider is not the provider's own, Omnipus does not use it and starts in limited mode, or tells the person in chat that the request was not sent. The owner fixes this by saving that provider again in **Settings → Providers**; the save resets the address to the provider's own. To use a different address, add a custom provider instead.

The catalog changes over time. Use the provider and model lists in **Settings → Providers** as the live list. Treat the examples on this page as a starting point, not a complete inventory.

## Related pages

- [Agents](agents.md) — choose the main model and fallback models for each agent.
- [Settings](settings.md) — find the Providers tab and other installation controls.
- [Custom endpoint](custom-endpoint.md) — connect Azure OpenAI or another unlisted service in the setup wizard.
- [Tools](tools.md) — understand the tools sent with every model request.
- [Troubleshooting](troubleshooting.md) — diagnose connection and credential failures.
