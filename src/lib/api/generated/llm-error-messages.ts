/**
 * This file was auto-generated from contracts/asyncapi.yaml
 * (components.schemas.LLMError → x-user-messages).
 * Do not make direct changes to the file.
 * Re-run: node scripts/_gen-asyncapi-types.mjs
 *
 * The user-facing copy and the fault attribution for every LLMError code are
 * contract data, not code. Edit the x-user-messages block in
 * contracts/components/schemas/LLMError.yaml (and its three sibling copies)
 * and re-run `make gen-contracts`. The Go half of this catalogue,
 * pkg/api/generated/llm_error_messages.gen.go, is emitted from the same block.
 */

import type { LLMError } from "./asyncapi-types"

/** Every wire-stable LLMError code, as a union. */
export type LLMErrorCode = LLMError["code"]

/**
 * Who owns the fault behind a code, so the UI (and a copy test) can tell an
 * upstream failure from one Omnipus caused.
 */
export type LLMErrorAttribution =
  | "model"
  | "provider"
  | "product"
  | "config"
  | "ambiguous"
  | "unknown"
  | "user"

/** The closed attribution vocabulary, in contract order. */
export const llmErrorAttributionValues = ["model", "provider", "product", "config", "ambiguous", "unknown", "user"] as const

/** Every LLMError code, in contract (enum) order. */
export const llmErrorCodes = ["media_unsupported", "media_too_large", "provider_rejected", "request_too_large", "provider_auth_failed", "rate_limited", "quota_billing", "network", "provider_stalled", "provider_empty_reply", "content_policy", "context_too_long", "tool_args", "tool_call_truncated", "schema", "agent_not_configured", "workspace_unavailable", "model_unavailable", "model_retired", "needs_provider", "model_unassigned", "turn_canceled", "turn_timed_out", "judge_time_limit", "judge_conclusion_failed", "delegated_task_limit", "context_window_unknown", "bad_model", "provider_request_rejected", "model_route_unavailable", "external_cli_invalid_args", "external_cli_model_unavailable", "external_cli_needs_signin", "external_cli_failed", "external_cli_turn_limit", "external_cli_upstream_refused", "provider_error", "agent_request_limit", "tool_assembly_duplicate", "transcript_save_failed", "goal_state_unavailable", "external_cli_not_found", "external_cli_invalid_config", "model_list_unavailable", "delegation_not_resumable", "unknown"] as const

/**
 * The sentence a user sees for each code. Exhaustive by construction: codegen
 * aborts if any code lacks an entry, and the `Record<LLMErrorCode, string>`
 * annotation makes a stale catalogue a `tsc -b --noEmit` failure.
 */
export const llmErrorUserMessages: Record<LLMErrorCode, string> = {
  media_unsupported: "This model can't read this attachment. Send the file in another format, or switch to a model that reads it.",
  media_too_large: "An image in this conversation is too large for this model's size limit, even after I resized it. Send a smaller image, or switch to a model with a larger limit.",
  provider_rejected: "The model declined to answer. Rephrase the request, or switch model.",
  request_too_large: "The request was too large for this model. Shorten the message or attachments, or switch to a model with a larger limit.",
  provider_auth_failed: "The model provider rejected the API key. Update the key in Settings → Providers.",
  rate_limited: "The model provider is limiting requests. Retry in a moment, or switch model.",
  quota_billing: "The model provider says your account is out of credit. Top up the account, or switch to another provider.",
  network: "I couldn't reach the model provider. Fix: check your network or proxy.",
  provider_stalled: "The model provider stopped sending data, so I ended the call. Fix: retry; if it happens again, switch model.",
  provider_empty_reply: "The model provider ended its answer without sending anything. Retry — if it keeps happening, open Verbose chat for details.",
  content_policy: "The model provider blocked this request under its content policy. Rephrase the request.",
  context_too_long: "This conversation is too long for this model, even after I trimmed older turns. Start a new chat, shorten the message, or switch to a model with a larger context.",
  tool_args: "The model sent invalid input to a tool. Retry — if it repeats, try another model.",
  tool_call_truncated: "The model ran out of output space while writing a tool call, so the call was cut off. Ask for the work in smaller steps.",
  schema: "I sent the model provider a request it could not process — a bug on my side, not your input. Retry; if it repeats, please report it to the Omnipus.ai team.",
  agent_not_configured: "This agent isn't on any workspace team yet, so it has nowhere to work. Add it to a workspace team.",
  workspace_unavailable: "I couldn't open my working folder. Check disk space and folder permissions.",
  model_unavailable: "The requested model isn't available right now, so this reply used the previous model. Check the model in the agent's settings.",
  model_retired: "The model provider no longer offers this model. Pick a new model in the agent's settings.",
  needs_provider: "Your sign-in to this provider expired. Sign in again under Settings → Providers.",
  model_unassigned: "This agent has no model. Pick one in the agent's settings.",
  turn_canceled: "You stopped this reply.",
  turn_timed_out: "The model provider didn't answer in time, so I ended the call. Retry; if it repeats, try another model.",
  judge_time_limit: "The Judge ran out of time before it finished checking this work. Raise the Judge time limit in Settings, then check again.",
  judge_conclusion_failed: "I couldn't save the Judge's conclusion. Reload the chat; if it repeats, check disk space.",
  delegated_task_limit: "A delegated task stopped at one of its limits. Open the task to raise the limit or continue.",
  context_window_unknown: "The model provider didn't report how much context this model can hold. Set it under Settings → Limits → Model overrides → Context length.",
  bad_model: "The model provider doesn't offer this model. Pick a new model in the agent's settings.",
  provider_request_rejected: "The model provider rejected the request. Retry; if it repeats, please report it to the Omnipus.ai team.",
  model_route_unavailable: "I couldn't connect to the model provider with its saved settings, so nothing was sent. Check the API key and address in Settings → Providers.",
  external_cli_invalid_args: "I couldn't start {cli}: it rejected its own command line, so nothing ran. Check the worker's Additional CLI arguments setting.",
  external_cli_model_unavailable: "I couldn't run the task in {cli}: it couldn't use the model {model}. Set this worker's model to one {cli} supports, in the agent's settings.",
  external_cli_needs_signin: "{cli} is not signed in on the machine it runs on, so the run stopped. Sign in to {cli} there, then retry the task.",
  external_cli_failed: "I couldn't finish the run in {cli}: it stopped with an error I couldn't identify. Retry the task; if it keeps happening, check that {cli} works on its own.",
  external_cli_turn_limit: "I stopped the run in {cli}: it reached its limit of {n} turns for this task. Split the work into smaller steps, or raise the limit in the agent's settings.",
  external_cli_upstream_refused: "The model {cli} uses is limiting requests right now. Try the task again in a moment.",
  provider_error: "The model provider answered with an error. Fix: retry in a moment; if it repeats, switch model.",
  agent_request_limit: "I've reached my limit of model requests for this hour. I can continue in {minutes} minutes, or you can raise the limit in Settings.",
  tool_assembly_duplicate: "I couldn't get my tools ready because two of them have the same name, so this turn didn't run. We don't know why this happened; if it keeps happening, please report it to the Omnipus.ai team.",
  transcript_save_failed: "This turn finished, but I couldn't save its final state. Recent messages may be missing from your history; check the answer above before repeating anything.",
  goal_state_unavailable: "I couldn't read the goal for this conversation, so I didn't continue working on it. Try again in a moment.",
  external_cli_not_found: "I couldn't start {cli}: the program could not be launched. Check the CLI worker's program path in Settings.",
  external_cli_invalid_config: "I couldn't start {cli}: the program could not be launched. Check the CLI worker's program path in Settings.",
  model_list_unavailable: "PDF not sent: the model list is not loaded, so Omnipus cannot check whether this model reads PDFs. Restart Omnipus; if this persists, check the \"catalog\" error in the log.",
  delegation_not_resumable: "I couldn't continue this delegation in {cli}: its previous conversation can't be resumed. Start a new delegation.",
  unknown: "This reply failed with an error. Retry, or switch model if it repeats.",
}

/** The fault attribution for each code. Exhaustive by construction. */
export const llmErrorUserAttributions: Record<LLMErrorCode, LLMErrorAttribution> = {
  media_unsupported: "model",
  media_too_large: "model",
  provider_rejected: "model",
  request_too_large: "product",
  provider_auth_failed: "config",
  rate_limited: "provider",
  quota_billing: "config",
  network: "ambiguous",
  provider_stalled: "provider",
  provider_empty_reply: "provider",
  content_policy: "provider",
  context_too_long: "product",
  tool_args: "model",
  tool_call_truncated: "model",
  schema: "product",
  agent_not_configured: "config",
  workspace_unavailable: "config",
  model_unavailable: "config",
  model_retired: "config",
  needs_provider: "user",
  model_unassigned: "config",
  turn_canceled: "user",
  turn_timed_out: "provider",
  judge_time_limit: "config",
  judge_conclusion_failed: "ambiguous",
  delegated_task_limit: "config",
  context_window_unknown: "config",
  bad_model: "config",
  provider_request_rejected: "product",
  model_route_unavailable: "config",
  external_cli_invalid_args: "config",
  external_cli_model_unavailable: "config",
  external_cli_needs_signin: "user",
  external_cli_failed: "ambiguous",
  external_cli_turn_limit: "config",
  external_cli_upstream_refused: "ambiguous",
  provider_error: "provider",
  agent_request_limit: "config",
  tool_assembly_duplicate: "ambiguous",
  transcript_save_failed: "ambiguous",
  goal_state_unavailable: "ambiguous",
  external_cli_not_found: "config",
  external_cli_invalid_config: "config",
  model_list_unavailable: "product",
  delegation_not_resumable: "ambiguous",
  unknown: "unknown",
}

/**
 * The templated variant of the sentence for codes that carry one (the optional
 * `provider_message` sibling in x-user-messages, provider-messages spec §6).
 * A code absent from this map has no template — the catalogue message is the
 * only copy. Slots come from the closed vocabulary enforced by codegen. The
 * Go half is LLMErrorProviderMessages in llm_error_messages.gen.go.
 */
export const llmErrorProviderMessages: Partial<Record<LLMErrorCode, string>> = {
  media_unsupported: "{model} can't read this attachment. Send the file in another format, or switch to a model that reads it.",
  provider_rejected: "{model} declined to answer. Rephrase the request, or switch model.",
  request_too_large: "The request was too large for {model}. Shorten the message or attachments, or switch to a model with a larger limit.",
  provider_auth_failed: "{provider} rejected the API key. Update the key in Settings → Providers.",
  rate_limited: "{provider} is limiting requests. Retry in a moment, or switch model.",
  quota_billing: "{provider} says your account is out of credit. Top up your {provider} account, or switch to another provider.",
  content_policy: "{provider} blocked this request under its content policy. Rephrase the request.",
  context_too_long: "This conversation is too long for {model}, even after I trimmed older turns. Start a new chat, shorten the message, or switch to a model with a larger context.",
  tool_args: "{model} sent invalid input to a tool. Retry — if it repeats, try another model.",
  tool_call_truncated: "{model} ran out of output space while writing a tool call, so the call was cut off. Ask for the work in smaller steps.",
  schema: "I sent {provider} a request it could not process — a bug on my side, not your input. Retry; if it repeats, please report it to the Omnipus.ai team.",
  model_retired: "{provider} no longer offers {model}. Pick a new model in the agent's settings.",
  needs_provider: "Your sign-in to {provider} expired. Sign in again under Settings → Providers.",
  turn_timed_out: "{provider} didn't answer in time, so I ended the call. Retry; if it repeats, try another model.",
  context_window_unknown: "{provider} didn't report how much context {model} can hold. Set it under Settings → Limits → Model overrides → Context length.",
  bad_model: "{provider} doesn't offer the model {model}. Pick a new model in the agent's settings.",
  provider_request_rejected: "{provider} rejected the request for {model}. Retry; if it repeats, please report it to the Omnipus.ai team.",
  model_route_unavailable: "I couldn't connect to {provider} with its saved settings, so nothing was sent. Check the API key and address in Settings → Providers.",
  model_list_unavailable: "PDF not sent: the model list is not loaded, so Omnipus cannot check whether {model} reads PDFs. Restart Omnipus; if this persists, check the \"catalog\" error in the log.",
}

/**
 * The quoted form for codes that carry one: the sentence used when the
 * provider's own message (provider_says) was received (notifications spec
 * §13.2). Always carries {provider_says}. The Go half is
 * LLMErrorProviderMessagesQuoted in llm_error_messages.gen.go.
 */
export const llmErrorProviderMessagesQuoted: Partial<Record<LLMErrorCode, string>> = {
  media_unsupported: "{model} can't read this attachment. {provider} said: \"{provider_says}\". Send the file in another format, or switch to a model that reads it.",
  provider_rejected: "{model} declined to answer: \"{provider_says}\". Rephrase the request, or switch model.",
  request_too_large: "The request was too large for {model}. {provider} said: \"{provider_says}\". Shorten the message or attachments, or switch to a model with a larger limit.",
  provider_auth_failed: "{provider} rejected the API key: \"{provider_says}\". Update the key in Settings → Providers.",
  rate_limited: "{provider} is limiting requests: \"{provider_says}\". Retry in a moment, or switch model.",
  quota_billing: "{provider} says your account is out of credit: \"{provider_says}\". Top up your {provider} account, or switch to another provider.",
  content_policy: "{provider} blocked this request under its content policy: \"{provider_says}\". Rephrase the request.",
  context_too_long: "This conversation is too long for {model}, even after I trimmed older turns. {provider} said: \"{provider_says}\". Start a new chat, shorten the message, or switch to a model with a larger context.",
  schema: "I sent {provider} a request it could not process — a bug on my side, not your input. {provider} said: \"{provider_says}\". Retry; if it repeats, please report it to the Omnipus.ai team.",
  model_retired: "{provider} no longer offers {model}: \"{provider_says}\". Pick a new model in the agent's settings.",
  bad_model: "{provider} doesn't offer the model {model}: \"{provider_says}\". Pick a new model in the agent's settings.",
  provider_request_rejected: "{provider} rejected the request for {model}: \"{provider_says}\". Retry; if it repeats, please report it to the Omnipus.ai team.",
  unknown: "This reply failed with an error. {provider} said: \"{provider_says}\". Retry, or switch model if it repeats.",
}

/**
 * Fix key → the Fix sentence that fills the closed {fix} slot (notifications
 * spec §13.2). Codegen rejects any value outside the spec's closed list. The
 * Go half is LLMErrorFixes in llm_error_messages.gen.go.
 */
export const llmErrorFixes: Record<string, string> = {
  api_final: "retry in a moment; if it repeats, switch model.",
  network_dns: "check your network or the provider's address in Settings → Providers.",
  network_other: "check your network or proxy.",
  network_tls: "check your proxy or certificate settings.",
  stalled_final: "retry; if it happens again, switch model.",
}

/**
 * Catalogue variants (#1857, notifications spec §13.8): variant key → sentence
 * for the codes whose instance classes need different sentences. A code absent
 * from this map has only its catalogue message. Sentences may carry slots
 * from the one closed vocabulary (§13.2). The Go half is
 * LLMErrorMessageVariants in llm_error_messages.gen.go.
 */
export const llmErrorMessageVariants: Partial<Record<LLMErrorCode, Record<string, string>>> = {
  network: {
    final: "I couldn't reach {provider} ({host}): {reason}. Fix: {fix}",
    final_bare: "I couldn't reach {provider}. Fix: {fix}",
    final_no_host: "I couldn't reach {provider}: {reason}. Fix: {fix}",
    final_no_reason: "I couldn't reach {provider} ({host}). Fix: {fix}",
    retrying: "I can't reach {provider}: {reason}.",
    retrying_no_cause: "I can't get a reply from {provider} yet.",
  },
  provider_stalled: {
    final: "{provider} ({host}) stopped sending data for {minutes} min, so I ended the call. Fix: {fix}",
    final_no_host: "{provider} stopped sending data for {minutes} min, so I ended the call. Fix: {fix}",
  },
  external_cli_failed: {
    start: "I couldn't start {cli}: the program could not be launched. Check the CLI worker's program path in Settings.",
    stream_read: "I couldn't finish the run in {cli}: reading its output failed. Retry the task; if it keeps happening, check that {cli} works on its own.",
  },
  external_cli_upstream_refused: {
    out_of_credit: "{cli}'s model provider account is out of credit. Top up that account to run tasks with {cli}.",
  },
  provider_error: {
    final: "{provider} ({host}) answered with an error: \"{provider_says}\". Fix: {fix}",
    final_no_host: "{provider} answered with an error: \"{provider_says}\". Fix: {fix}",
    final_no_host_no_quote: "{provider} answered with an error. Fix: {fix}",
    final_no_quote: "{provider} ({host}) answered with an error. Fix: {fix}",
    retrying: "{provider} answered with an error: \"{provider_says}\".",
    retrying_no_quote: "{provider} answered with an error.",
  },
  tool_assembly_duplicate: {
    mcp: "I couldn't get my tools ready: two tools have the same name, and one comes from a connected MCP server. Check this agent's tools and MCP servers.",
  },
  external_cli_invalid_config: {
    no_program: "I couldn't start the coding program: its settings for this agent are missing or invalid. Check the agent's coding program settings.",
  },
  delegation_not_resumable: {
    no_cli: "I couldn't continue this delegation: its previous conversation can't be resumed. Start a new delegation.",
  },
}
