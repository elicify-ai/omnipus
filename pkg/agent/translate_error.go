// translate_error.go — Provider-capability-aware LLM error translation (ADR-051).
//
// Wave 1 fix pass: classifier gaps, retry-guard hoist, error-provenance
// hardening, rate-limit dedup correctness. Every site that surfaces a
// provider/LLM error to the user (or persists one to the transcript) MUST
// route through translateLLMError so raw provider text never reaches the
// wire and never lands on disk.
//
// The classifier is pure (no I/O, no logging) and consumed at TWO choke
// points: appendErrorTranscript (write) and the WS-forwarder EventKindError
// case (live). Both choke points share the same input (pe *ProviderError, plus
// an already-friendly message when pe==nil) and emit the same LLMError shape.

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// LLMErrorCode is the canonical, machine-readable code for a translated
// LLM error. These values are wire-stable (AsyncAPI contracts/components/
// schemas/LLMError.yaml) — changing one is an API break.
type LLMErrorCode string

const (
	// CodeBadModel is an operator-fixable model/provider mismatch, never an outage.
	CodeBadModel LLMErrorCode = "bad_model"
	// CodeProviderRequestRejected describes an otherwise unclassified terminal400.
	// Recovery still sees CodeUnknown, allowing the existing media strip-retry.
	CodeProviderRequestRejected LLMErrorCode = "provider_request_rejected"
	// CodeModelRouteUnavailable is a pre-request named-client refusal.
	CodeModelRouteUnavailable LLMErrorCode = "model_route_unavailable"
	// CodeModelListUnavailable ends a turn whose request holds a PDF while no
	// catalogue document is loaded (issue #1968 FR-3): the PDF capability of
	// the model cannot be checked, so no provider call is made.
	CodeModelListUnavailable LLMErrorCode = "model_list_unavailable"
)

// #1857 (notifications spec §13.8): failure kinds the server knows a safe
// reason for. The external_cli_* codes come only from the CLI-only
// classifier (cli_failure_kinds.go, R-2) — classifyByMessage never yields
// them, and the CLI path never yields a provider or network code.
const (
	// CodeExternalCLIInvalidArgs: the CLI rejected its own command line (C1).
	CodeExternalCLIInvalidArgs LLMErrorCode = "external_cli_invalid_args"
	// CodeExternalCLIModelUnavailable: the CLI could not use or route the
	// model (C2, OpenCode's structured error.type provider.no-route).
	CodeExternalCLIModelUnavailable LLMErrorCode = "external_cli_model_unavailable"
	// CodeExternalCLINeedsSignin: the CLI is not signed in on its machine (C3).
	CodeExternalCLINeedsSignin LLMErrorCode = "external_cli_needs_signin"
	// CodeExternalCLIFailed: the CLI run failed with no recognised cause (C4),
	// its output could not be read (C6) or it could not start (C7).
	CodeExternalCLIFailed LLMErrorCode = "external_cli_failed"
	// CodeExternalCLITurnLimit: the CLI worker reached its turn cap (C5).
	CodeExternalCLITurnLimit LLMErrorCode = "external_cli_turn_limit"
	// CodeExternalCLIUpstreamRefused: the CLI's own model provider refused
	// (rate limit or out of credit) — never Omnipus's providers (C9).
	CodeExternalCLIUpstreamRefused LLMErrorCode = "external_cli_upstream_refused"
	// CodeProviderError is the terminal-presentation name of a residual
	// dispatched-provider failure (A4/A5, R-4): an HTTP status above 400
	// whose body matched nothing, or a 200 stream that ended with an
	// unrecognised error. Never returned by TranslateLLMError — the recovery
	// classification stays CodeUnknown so the media strip-retry still fires.
	CodeProviderError LLMErrorCode = "provider_error"
	// CodeAgentRequestLimit: Omnipus's own per-agent hourly model-request
	// limit (SEC-26) refused the iteration (B3) — never the provider's.
	CodeAgentRequestLimit LLMErrorCode = "agent_request_limit"
	// CodeToolAssemblyDuplicate: the agent's tool set held two tools with the
	// same name, so the request was not sent (B10).
	CodeToolAssemblyDuplicate LLMErrorCode = "tool_assembly_duplicate"
	// CodeTranscriptSaveFailed: a record of the conversation could not be
	// saved (B25: the settlement after an ordinary wake).
	CodeTranscriptSaveFailed LLMErrorCode = "transcript_save_failed"
	// CodeReplyNotSaved: the sender's own message could not be saved (B7).
	CodeReplyNotSaved LLMErrorCode = "reply_not_saved"
	// CodeGoalStateUnavailable: the goal state could not be read (B26).
	CodeGoalStateUnavailable LLMErrorCode = "goal_state_unavailable"
	// CodeExternalCLINotFound: the configured CLI program path is missing or
	// fails its check, so the run was refused (C8).
	CodeExternalCLINotFound LLMErrorCode = "external_cli_not_found"
	// CodeExternalCLIInvalidConfig: the CLI worker's executor settings cannot
	// be used — no executor config, no CLI, a driver that could not be built
	// (B16-config) or an unusable turn cap (B17b).
	CodeExternalCLIInvalidConfig LLMErrorCode = "external_cli_invalid_config"
	// CodeDelegationNotResumable: a delegated external-CLI helper's previous
	// CLI conversation is gone (released at the end of its episode, or lost
	// in a gateway restart), so it cannot continue (B16a). Selected only by
	// errExternalResumeUnavailable's identity, never by text or call site.
	CodeDelegationNotResumable LLMErrorCode = "delegation_not_resumable"
)

const (
	// CodeMediaUnsupported: provider rejected a media block (image or PDF).
	// Either capability-absence (model has no vision) or format-rejection
	// (model has vision, but the supplied format is not acceptable).
	CodeMediaUnsupported LLMErrorCode = "media_unsupported"

	// CodeMediaTooLarge (issue #1435): the provider rejected an IMAGE for
	// its SIZE — OpenAI's "requires 38560 patches … exceeding the limit of
	// 30000" 400, or an image-specific HTTP 413. This is its own cause,
	// never media_unsupported: the model accepts the format, the payload is
	// just too big, and Omnipus resizes automatically before sending. The
	// media strip-retry must NOT fire for this code (a size failure strips
	// the image and then mislabels the cause as unsupported-format); both
	// TryMediaDowngrade trigger paths only fire for CodeMediaUnsupported /
	// CodeUnknown, which this code deliberately is not.
	CodeMediaTooLarge LLMErrorCode = "media_too_large"

	// CodeProviderRejected: a genuine model refusal — the model declined to
	// answer for a reason that is neither media, policy, size, nor auth.
	//
	// ⚠️ NO CLASSIFIER PRODUCES THIS CODE TODAY, AND THAT IS DELIBERATE.
	// It used to be the catch-all for three unrelated fault owners: HTTP 413
	// (ours — we built an oversized request) and HTTP 401/403 (the operator's
	// — bad credentials). Those are now CodeRequestTooLarge and
	// CodeProviderAuthFailed, which leaves this code with no producer, because
	// the "genuine refusal" case it is NAMED for was never routed here in the
	// first place — a residual 4xx we cannot attribute falls to CodeUnknown
	// (see that constant for why it must keep doing so).
	//
	// The code is retained, NOT dead: session.TranscriptEntry.ErrorCode
	// persists it to the session JSONL (pkg/session/daypartition.go), so every
	// transcript written before this split still replays it and both message
	// catalogues must keep rendering copy for it. Re-arming it for a real
	// refusal shape needs evidence of what such a response looks like on the
	// wire — do not point residual 4xx at it to "give it a producer".
	CodeProviderRejected LLMErrorCode = "provider_rejected"

	// CodeRequestTooLarge: HTTP 413 — the request payload exceeded what the
	// model will accept. OUR fault, not the user's and not the provider's: we
	// assembled the oversized request. Distinct from CodeContextTooLong, which
	// is about the conversation exceeding the context window; here the model
	// never got as far as considering the conversation.
	CodeRequestTooLarge LLMErrorCode = "request_too_large"

	// CodeProviderAuthFailed: HTTP 401 / 403 — the provider rejected our
	// credentials. The operator's fault and the operator's fix: an API key in
	// Settings. Not retryable; retrying with the same key fails identically.
	CodeProviderAuthFailed LLMErrorCode = "provider_auth_failed"

	// CodeRateLimited: 429 / quota / overloaded. Two producers share this
	// name and must not be collapsed: Omnipus's own SEC-26 limiter emits
	// EventKindRateLimit (RateLimitFrame); an upstream provider 429 emits
	// EventKindError and MUST be forwarded as an error frame. The forwarder
	// used to drop the latter on the false premise that the former covered
	// it — it does not.
	CodeRateLimited LLMErrorCode = "rate_limited"

	// CodeQuotaBilling (C-5, provider-messages spec §7.3): the provider
	// rejected the request because the account is out of credit — an
	// explicit 402, the structured insufficient_quota error code, or a
	// C-5 vocabulary phrase (billingPhrases). Billing takes precedence
	// over rate_limited on a 429 (quota EXHAUSTION is not "too many
	// requests") and never fires on a >=500 status. Not retryable: the
	// same request fails identically until the operator tops up the
	// account. Attribution `config` — the operator's fix in Settings.
	CodeQuotaBilling LLMErrorCode = "quota_billing"

	// CodePlanUsedUp (issue #2548): the plan's usage limit is used up until it
	// resets, often hours later (common.IsPlanUsedUp). Not CodeRateLimited:
	// trying again in a moment does not help, so the model is called once. Not
	// CodeQuotaBilling: no credit is missing. Not retryable for the same
	// reason; the person can still send the message again, which makes one call.
	CodePlanUsedUp LLMErrorCode = "plan_used_up"

	// CodeModelRetired (C-24, provider-messages spec §7.3): the provider
	// answered 404 AND the body carries one of the three retirement
	// phrases (modelRetiredPhrases) — the model has been withdrawn.
	// User-side copy ONLY: the routing classifier (pkg/providers) never
	// reads a retirement verdict (D12 — 404 routes FailoverUnknown, so
	// the fallback chain still answers), and the media strip-retry
	// fallback gate (outcomeFallbackEligible) is NOT re-pointed —
	// near-misses stay CodeUnknown byte-identically. Not retryable under
	// this code's copy; the operator picks a new model in the agent's
	// settings.
	CodeModelRetired LLMErrorCode = "model_retired"

	// CodeNetwork: no answer from the provider — a timeout, a refused or
	// dropped connection, DNS or TLS. Retryable. (408 and 5xx answers are
	// CodeProviderError since notifications spec §7.4.)
	CodeNetwork LLMErrorCode = "network"

	// CodeProviderStalled (founder decision 2026-09-14, UAT E-15c): a
	// STREAMING provider call was aborted because nothing at all — no
	// content, tool-call, reasoning, or keep-alive bytes — arrived for the
	// silence limit (`model_list[].stream_stall_timeout`, default 300 s).
	// Distinct from CodeNetwork (we HAD a connection; it just went mute) and
	// from CodeTurnTimedOut (no wall clock is involved — a stream that keeps
	// delivering, however slowly, is never cut). Carried by
	// common.ErrStreamStalled. Attribution `provider`, retryable.
	CodeProviderStalled LLMErrorCode = "provider_stalled"

	// CodeProviderEmptyReply (issue #1664, founder decision 2026-11-07 Q3 A):
	// a STREAMING provider call ended its stream with no finish_reason, no
	// content and no tool call on every attempt the loop made (the silent-call
	// attempt rule). Carried by common.ErrEmptyStream. Distinct from the
	// FR-006 empty-response path (a stream that DID finish with "stop" but
	// said nothing). Attribution `provider`, retryable.
	CodeProviderEmptyReply LLMErrorCode = "provider_empty_reply"

	// CodeContentPolicy: provider flagged content moderation / safety.
	CodeContentPolicy LLMErrorCode = "content_policy"

	// CodeContextTooLong: body indicates window exceeded (substring match).
	// HTTP 413 is NOT this code — that is CodeRequestTooLarge.
	CodeContextTooLong LLMErrorCode = "context_too_long"

	// CodeToolArgs: tool-call argument format error (FR-018 / ADR-051
	// Rev 4). Pinned body substring: "invalid tool arguments". Excluded
	// from the outcome-based strip-retry fallback so a malformed
	// tool-call is not mis-labeled as media_unsupported. Status
	// codes that already map to a specific code (401/403/413) still
	// win over the body substring — the body substring is a SECONDARY
	// detector, the status-code path is the PRIMARY gate.
	CodeToolArgs LLMErrorCode = "tool_args"

	// CodeToolCallTruncated (ADR-087 D5): a tool call's arguments could not
	// be decoded AND the evidence says why — the generation was cut off at
	// the output-token cap before the call finished, not the model naming
	// its arguments wrong. Distinct from CodeToolArgs, which stays for a
	// genuinely malformed/wrong-shaped payload (e.g. `42` where an object
	// belongs) with no truncation evidence behind it. Both codes share the
	// same underlying sentinel (common.ErrToolArgumentsUndecodable) —
	// common.ToolArgumentsError.Truncated is what tells them apart; see
	// TranslateTurnError's *common.ToolArgumentsError branch. Attribution
	// `model`, not retryable: the identical request truncates identically.
	CodeToolCallTruncated LLMErrorCode = "tool_call_truncated"

	// CodeSchema: JSON-schema validation error (FR-018 / ADR-051 Rev 4).
	// Pinned body substring: "schema validation". Excluded from the
	// outcome-based strip-retry fallback for the same reason as
	// CodeToolArgs. Status-code backstop applies identically.
	CodeSchema LLMErrorCode = "schema"

	// CodeAgentNotConfigured: the acting agent belongs to no workspace, so
	// resolveTurnWorkDirOrRefuse refused the turn before any LLM call
	// (ErrAgentNotWorkspaceMember). Not a provider failure at all — an
	// operator-fixable setup gap, and not retryable: the agent has to be added
	// to a workspace team first.
	CodeAgentNotConfigured LLMErrorCode = "agent_not_configured"

	// CodeWorkspaceUnavailable: the agent IS on a workspace, but its working
	// folder could not be opened (disk, permissions, invalid id, or a
	// system-agent home that could not be created). Distinct from
	// CodeAgentNotConfigured — adding the agent to a team will not help.
	CodeWorkspaceUnavailable LLMErrorCode = "workspace_unavailable"

	// CodeModelUnavailable: the caller asked for a different model and the
	// switch failed. The turn continues on the previous model; this code
	// is how we say so instead of "we can't tell why".
	CodeModelUnavailable LLMErrorCode = "model_unavailable"

	// CodeNeedsProvider (ADR-068 FR-046, T068-32): a device-code provider's
	// (openai-chatgpt, xai) stored sign-in could not be refreshed — nothing
	// is stored, or a refresh attempt failed. Attribution `user` (a routine
	// re-auth prompt, not an operator setup gap — see the x-user-messages
	// catalog entry's note on the still-unreconciled ADR-067 pre-turn-gate
	// producer for this same wire code). Produced by TranslateTurnError
	// recognizing providers.ErrProviderNeedsSignIn in the error chain.
	//
	// CodeNeedsProvider (ADR-067 FR-016/FR-031/FR-038): the agent's PRIMARY
	// provider id is neither a catalog id nor a constructible custom row (an
	// id that differs only by case is exact-compared and therefore unknown —
	// FR-036), so the turn was refused before any provider call and zero
	// upstream requests were made. Attribution `config`: the copy points at
	// Settings → Providers, the one place the operator can fix it. Raised by
	// runTurn's pre-turn gate (FIRST, ahead of model_unassigned and
	// context_window_unknown) via ErrAgentNeedsProvider. When ADR-068's
	// derived needs_model is also true, this copy wins (FR-031) — a provider
	// must exist before a model can.
	CodeNeedsProvider LLMErrorCode = "needs_provider"

	// CodeTurnCanceled (ADR-066 D7, FR-034): the turn's context was cancelled
	// — Stop button, session interrupt, shutdown — before the provider
	// finished. Attribution `user`: the SPA renders it as a neutral notice,
	// not an error toast. Not retryable: the user chose to stop.
	//
	// Produced by runTurn's typed exits (see typedTurnExit in loop.go) and by
	// TranslateTurnError for any error chain carrying context.Canceled or
	// ErrTurnCanceled.
	CodeTurnCanceled LLMErrorCode = "turn_canceled"

	// CodeTurnTimedOut (ADR-066 D7, FR-034): a provider request timed out —
	// the per-network-call request timeout (model request_timeout / the HTTP
	// client's Timeout), whose error satisfies errors.Is(err,
	// context.DeadlineExceeded). Turns themselves have no deadline any more
	// (issue #1306), so this never means "the turn ran too long".
	// Attribution `provider`; retryable.
	CodeTurnTimedOut LLMErrorCode = "turn_timed_out"

	// CodeJudgeTimeLimit (issue #1306): the Judge's own verification turn
	// reached its configured check time limit (judge.timeout_sec). Not a
	// provider fault and not retryable as-is — the operator raises the limit.
	// Distinct from CodeTurnTimedOut, which now means only a provider request
	// timeout.
	CodeJudgeTimeLimit LLMErrorCode = "judge_time_limit"

	// CodeJudgeConclusionFailed (issue #1306, SFH R2-3): a controller-authored
	// operational notice that the Judge's Not-verified conclusion could not be
	// fully saved or delivered (transcript, goal record, unreadable audience,
	// missing channel route, outbound publish). It ends no turn. Not
	// retryable, never a trusted provider message: the SPA shows the
	// catalogue copy, and the raw cause stays in the Verbose-only detail.
	CodeJudgeConclusionFailed LLMErrorCode = "judge_conclusion_failed"

	// CodeDelegatedTaskLimit identifies a controller-authored notice for a
	// delegated task that reached max_tool_iterations (there is no
	// timeout_seconds limit any more, issue #1306).
	// Unlike CodeTurnTimedOut, this is not a provider error. Its only variable
	// fields are normalized task correlation identifiers and the limit; its
	// producers must never include child output or file contents.
	CodeDelegatedTaskLimit LLMErrorCode = "delegated_task_limit"

	// CodeModelUnassigned (ADR-068 FR-014/FR-015, MAJ-008): the agent has no
	// model to send the request to — it pins no primary model and
	// `agents.defaults.default_model` names none either, or the model it
	// pins routes through a provider that is not configured. The turn is
	// refused before any provider call and zero upstream requests are made.
	// Attribution `config`: the copy points at the agent's own settings, the
	// one place the operator assigns a model.
	//
	// Raised by runTurn's pre-turn gate (SECOND, after needs_provider and
	// before context_window_unknown) via ErrAgentModelUnassigned.
	// `agent_not_configured` is deliberately NOT reused: its copy and
	// attribution describe workspace membership, not a missing model.
	CodeModelUnassigned LLMErrorCode = "model_unassigned"

	// CodeContextWindowUnknown (ADR-066 D3, FR-008): the agent's provider is
	// a `locality: local` endpoint that reported no context window and no
	// operator override exists, so the turn was refused before any provider
	// call — never run on a guessed window. Attribution `config`: the copy
	// names the exact field to set (Settings → Limits → Model overrides →
	// Context length) and must not invite a retry. Raised by runTurn's
	// pre-turn gate (third, after needs_provider and model_unassigned) via
	// ErrContextWindowUnknown. D8 is NOT adopted: nothing is ever learned
	// from provider error text — the context-overflow vocabulary
	// (common.IsContextOverflowMessage) only classifies.
	CodeContextWindowUnknown LLMErrorCode = "context_window_unknown"

	// CodeUnknown: unclassified — the residual/inconclusive verdict.
	//
	// ⚠️ LOAD-BEARING BEYOND ITS NAME. This code does double duty: it means
	// "we could not attribute this failure" AND it is the gate value for the
	// FR-017 media strip-retry fallback. pkg/agent/media_downgrade.go's
	// outcomeFallbackEligible fires ONLY when the classifier returns exactly
	// CodeUnknown, and TryMediaDowngrade re-runs classifyByProviderError
	// itself — so this classifier's verdict IS that gate's input.
	//
	// Concretely: a residual 4xx (a 4xx whose body matches no pinned shape,
	// e.g. the Gemini 400 "Unsupported MIME type: image/svg+xml" row) must
	// keep returning CodeUnknown. Re-pointing it at any more specific code —
	// CodeProviderRejected being the tempting one — silently disables media
	// strip-retry for every turn carrying an attachment. Silently: no error,
	// no failing test in the obvious places, just a retry that stops
	// happening. If you change the residual-4xx verdict, change
	// outcomeFallbackEligible in the same commit.
	CodeUnknown LLMErrorCode = "unknown"
)

// LLMErrorAttribution names who owns the fault behind a code — the model, the
// hosting provider, Omnipus itself ("product"), an operator-fixable setting
// ("config"), or neither/unknown. The vocabulary and the per-code tags are
// contract data (contracts/components/schemas/LLMError.yaml's
// x-user-message-attributions / x-user-messages), not a Go-side judgement call.
//
// Aliased rather than redeclared so there is exactly one set of attribution
// constants in the binary.
type LLMErrorAttribution = generated.LLMErrorAttribution

// LLMError is the structured, wire-stable shape produced by the classifier.
// All four fields are required for the wire shape; Code/Message/Retryable
// must always be populated. Detail is computed live at the forwarder
// (never persisted); only the WS path surfaces it, behind Verbose Chat.
//
// Field-by-field contract:
//   - Code: one of the constants above. Use translateLLMError; never hand-pick.
//   - Message: user-facing copy. Generic over server text — no provider
//     identity, no raw body substring, no model name.
//   - Retryable: true when the operator can safely retry. False for
//     capability, content, and auth rejections.
//   - Detail: opaque diagnostic for Verbose Chat. May include provider
//     identity / model / status / body preview; NEVER persisted; NEVER
//     rendered outside Verbose Chat; every registered credential scrubbed
//     out of it (buildDetail).
type LLMError struct {
	Code      LLMErrorCode
	Message   string
	Retryable bool
	Detail    string

	// Provider-messages spec §7.3 (MAJ-001/C-14): the failing attempt's
	// identity and captured request id, plus the assembled-sentence flag.
	// Provider/Model come from the per-candidate attempt (MAJ-110) via the
	// *ProviderError; RequestID from the boundary's request-id candidates.
	// ProviderMessage marks Message as the §6 assembled sentence (a §6
	// template applied with real identity); the transcript persists the
	// sentence when this is true, replay round-trips it.
	Provider        string
	Model           string
	RequestID       string
	ProviderMessage bool

	// Notifications spec §7.4 facts of the failing attempt: Host is the
	// endpoint's host name (no port, user name or password; persisted),
	// HTTPStatus the answer's status (live-only, technical details), and
	// ProviderSays the provider's own words, extracted and masked (§13.3).
	Host         string
	HTTPStatus   int
	ProviderSays string
	// FailureClass is the §7.4/§14.1 class of the provider failure,
	// "network" or "api"; "" for a failure that did not come from a
	// provider call and for the unknown class. Persisted.
	FailureClass string

	// NeutralMessage is Message in the neutral voice (#1857 design note
	// D-B B1), Go-only and never on the wire: set by a known-cause producer
	// that rendered both voices from the same facts, for surfaces outside a
	// chat (turnErrorUserText). "" when the producer rendered only Message.
	NeutralMessage string
}

// userMessages maps each code to its generic user-facing message. Generic
// over server text by design — the message must NOT carry provider
// identity, model names, or raw body substrings. Operators see the same
// copy regardless of which upstream rejected the request.
//
// GENERATED CONTENT — the strings live in the contract, not here. Edit the
// x-user-messages block in contracts/components/schemas/LLMError.yaml (and its
// three sibling copies) and re-run `make gen-contracts`. The SPA's catalogue
// (src/lib/api/generated/llm-error-messages.ts, consumed by
// src/lib/llm-error.ts) is emitted from the SAME block, which is what keeps the
// chat bubble and the persisted transcript in one voice — previously two
// hand-written maps that had to be edited in lockstep.
//
// Attribution is written into each sentence rather than carried by a blanket
// "From the model:" prefix. The prefix mechanism was deleted: it mis-attributed
// every fault upstream, including the ones Omnipus causes (an oversized request
// we built) and the ones an operator fixes in Settings (a bad API key). Each
// code now carries a machine-readable attribution tag alongside its copy — see
// AttributionForCode.
var userMessages = buildUserMessages()

// buildUserMessages converts the generated catalogue's string-keyed map into
// the LLMErrorCode-keyed map this package uses. The generator guarantees an
// entry for every code in the contract enum (codegen aborts on a gap), so this
// map is exhaustive over the wire enum by construction.
func buildUserMessages() map[LLMErrorCode]string {
	out := make(map[LLMErrorCode]string, len(generated.LLMErrorUserMessages))
	for code, message := range generated.LLMErrorUserMessages {
		out[LLMErrorCode(code)] = message
	}
	return out
}

// AttributionForCode returns the fault attribution for code — who owns the
// failure the user is looking at. Returns the CodeUnknown attribution for an
// unrecognised code, mirroring UserMessageForCode's fallback.
//
// Consumed by the copy-rule tests (a `product`/`config` message must never tell
// the user to switch models, rephrase their content, or — for `config` — retry)
// and available to any renderer that wants to style the bubble by fault owner
// rather than by code.
func AttributionForCode(code LLMErrorCode) LLMErrorAttribution {
	if attribution, ok := generated.LLMErrorUserAttributions[string(code)]; ok {
		return attribution
	}
	return generated.LLMErrorUserAttributions[string(CodeUnknown)]
}

// defaultUserMessage returns the canonical user-facing message for code.
// Falls back to CodeUnknown when an unrecognized code slips through (e.g. a
// future code added in another package without an entry here) so callers
// always have a non-empty, generic message to emit.
func defaultUserMessage(code LLMErrorCode) string {
	if msg, ok := userMessages[code]; ok && msg != "" {
		return msg
	}
	// Unrecognized code — log a warning so the operator knows a code is
	// slipping through without a user-facing message (SFH-W1-02). This is
	// NOT a silent fallback; the warning provides observability for any
	// code added in the future without a matching userMessages entry.
	//
	// logger.WarnCF (not stdlib log.Printf): nothing in this project
	// redirects stdlib log output, so a bare log.Printf call writes to raw
	// stderr and never reaches gateway.log — every other WARN in this
	// package goes through the project's structured logger.
	logger.WarnCF("agent", "unrecognized LLM error code — using generic fallback",
		map[string]any{"code": string(code)})
	return userMessages[CodeUnknown]
}

// UserMessageForCode returns the canonical user-facing message for code.
// Exported for tests (and any external caller that needs to look up the
// generic copy without running the full classifier). Falls back to the
// CodeUnknown copy when code is unrecognized.
func UserMessageForCode(code LLMErrorCode) string {
	return defaultUserMessage(code)
}

// IsRetryableCode reports whether code's user-facing condition is one the
// caller can safely retry without changing inputs. Thin exported wrapper
// around isRetryable (mirrors the UserMessageForCode/defaultUserMessage
// pattern above) for callers outside this package that already have an
// LLMErrorCode in hand — e.g. the WS forwarder (pkg/gateway/websocket.go)
// deriving Retryable from an ErrorPayload.Code it is using verbatim,
// without re-running the full TranslateLLMError classification.
func IsRetryableCode(code LLMErrorCode) bool {
	return isRetryable(code)
}

// BuildDetail composes the Verbose-Chat-only detail string for a (possibly
// curated) ProviderError/message pair. Thin exported wrapper around
// buildDetail (mirrors IsRetryableCode's existing pattern) for callers
// outside this package — specifically the WS forwarder
// (pkg/gateway/websocket.go), which must recompute Detail alongside
// Code/Message/Retryable when a curated ErrorPayload.Code overrides a fresh
// TranslateLLMError classification (FIX 2, re-review), rather than reusing
// the Detail from that fresh classification's own (pe, p.Message) pair by
// coincidence.
func BuildDetail(pe *ProviderError, message string) string {
	return buildDetail(pe, message)
}

// pdfRejectionSubstrings are the body substrings that identify a 4xx
// response as a PDF-format or PDF-input rejection. Match is case-insensitive.
// Pinned by ADR-051 Rev 3 (dataset row #3 — the xAI/Grok incident string).
var pdfRejectionSubstrings = []string{
	"pdf input not supported",
	"pdf not supported",
}

// isPDFRejectionMessage reports whether body (case-insensitive) carries any
// pinned PDF-rejection substring. Used by classifyByHTTPStatus when status
// is a 4xx and the body matches the PDF shape — these are not generic
// provider rejections, they are media-class rejections, and MUST map to
// CodeMediaUnsupported (RD2 in ADR-051).
func isPDFRejectionMessage(body string) bool {
	lower := strings.ToLower(body)
	for _, s := range pdfRejectionSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// imageRejectionSubstrings are the body substrings that identify a 4xx
// response as an image-format rejection. Match is case-insensitive.
// Pinned by ADR-051 Rev 3 (dataset row #3 — the xAI incident string).
var imageRejectionSubstrings = []string{
	"valid jpg, png, webp, or ico image", // xAI/Grok incident (verbatim)
	"unsupported image format",           // generic
	"image input not supported",          // capability-absence phrase
	"does not support image",             // capability-absence phrase
	"not support image",                  // variant
	"image not supported",                // variant
	"no image support",                   // variant
}

// isImageRejectionMessage reports whether body carries any pinned
// image-rejection substring. The xAI/Grok incident string
// ("valid JPG, PNG, WebP, or ICO image") is the canonical row; the rest
// cover capability-absence and format-rejection variants.
func isImageRejectionMessage(body string) bool {
	lower := strings.ToLower(body)
	for _, s := range imageRejectionSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// imageTooLargeSubstrings are the body substrings that identify a
// provider rejection as an IMAGE-SIZE failure — the image was received
// and understood, but exceeds the provider/model's size budget (issue
// #1435). Match is case-insensitive. The patch phrase is OpenAI's
// verbatim shape ("requires 38560 patches after processing, exceeding
// the limit of 30000"); the "image … too large" pair covers generic
// image-size rejections including HTTP 413 bodies. Deliberately NOT
// matched by isImageRejectionMessage: a size failure classifies as
// CodeMediaTooLarge, never as the unsupported-format advice.
var imageTooLargeSubstrings = []string{
	"patches after processing", // OpenAI/ChatGPT patch-limit rejection (verbatim shape)
	"image is too large",       // generic image-size rejection (HTTP 413 shape)
	"image too large",          // variant without the copula
}

// isImageTooLargeMessage reports whether body carries any pinned
// image-size substring.
func isImageTooLargeMessage(body string) bool {
	lower := strings.ToLower(body)
	for _, s := range imageTooLargeSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// capabilityAbsenceSubstrings match the "model has no vision / no PDF
// capability" family. These phrases are NOT errors — they are the model
// telling the operator what it can do. Mapped to CodeMediaUnsupported
// (retryable=false: switching models is the only fix).
var capabilityAbsenceSubstrings = []string{
	"does not support image",
	"image input not supported",
	"image not supported",
	"no image support",
	"not support image",
	"does not support pdf",
	"pdf input not supported",
}

// isCapabilityAbsenceMessage reports whether body carries any
// capability-absence phrase.
func isCapabilityAbsenceMessage(body string) bool {
	lower := strings.ToLower(body)
	for _, s := range capabilityAbsenceSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// isContentPolicyMessage reports whether body is a content-policy refusal,
// in the vocabulary the routing classifier shares
// (pkg/providers/common/content_policy.go): the structured code or type
// first, then the provider's message — never a word that only names a tool
// or parameter. A refusal cannot be retried: the same content is refused
// again.
func isContentPolicyMessage(body string) bool {
	return common.IsContentPolicyRefusal(body)
}

// isContentPolicyRefusalError reports whether err is a recognised
// content-policy refusal: as the router sees it
// (providers.IsContentPolicyRefusal) or as the user's message reads it (the
// most recent attempt's HTTP rejection classified CodeContentPolicy).
func isContentPolicyRefusalError(err error) bool {
	if err == nil {
		return false
	}
	if providers.IsContentPolicyRefusal(err) {
		return true
	}
	pe := errorToProviderError(err)
	return pe != nil && pe.Status > 0 && classifyByHTTPStatus(pe) == CodeContentPolicy
}

// isContextOverflowMessage reports whether body names a "the conversation is
// too long for the model" rejection, in the vocabulary the stream kind table
// shares (pkg/providers/common/context_overflow.go). NOT HTTP 413 (413 is
// provider_rejected per ADR-051 Rev 3) — only text matches here.
func isContextOverflowMessage(body string) bool {
	return common.IsContextOverflowMessage(body)
}

// rateLimitSubstrings cover rate-limit denials that do not carry an HTTP
// status, including Omnipus' own in-process policy limiter. HTTP providers use
// status 429 and are classified before this fallback path.
var rateLimitSubstrings = []string{
	"rate limit",
	"rate_limit",
	"rate limited",
	"rate_limited",
	"too many requests",
	"quota exceeded",
}

func isRateLimitMessage(body string) bool {
	lower := strings.ToLower(body)
	for _, s := range rateLimitSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// toolArgsSubstrings are the body substrings that identify a tool-call
// argument format error. Pinned by ADR-051 Rev 4 (FR-018). Match is
// case-insensitive. Excluded from the outcome-based strip-retry
// fallback so a malformed tool-call is never mis-labeled as
// media_unsupported.
var toolArgsSubstrings = []string{
	"invalid tool arguments",
}

// isToolArgsMessage reports whether body (case-insensitive) carries
// any pinned tool-args substring.
func isToolArgsMessage(body string) bool {
	lower := strings.ToLower(body)
	for _, s := range toolArgsSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// schemaSubstrings are the body substrings that identify a JSON-schema
// validation error. Pinned by ADR-051 Rev 4 (FR-018). Match is
// case-insensitive. Excluded from the outcome-based strip-retry
// fallback for the same reason as CodeToolArgs.
var schemaSubstrings = []string{
	"schema validation",
}

// isSchemaMessage reports whether body (case-insensitive) carries
// any pinned schema substring.
func isSchemaMessage(body string) bool {
	lower := strings.ToLower(body)
	for _, s := range schemaSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// classifyByHTTPStatus decides the LLMErrorCode for a non-nil pe with a
// real HTTP status code.
//
// PRECEDENCE — DOCUMENTED. Status code is consulted FIRST. No body
// substring wins against an explicit status code except in two narrow cases:
//   - 400 with no body (truly empty) → unknown (NOT provider_rejected, and
//     NOT rate_limited — rate_limited requires an explicit 429). CodeUnknown
//     is deliberate here: it is the residual/inconclusive verdict the
//     outcome-based strip-retry fallback gate needs (FR-017 strict
//     reading) — see the "Generic 4xx + body absent → CodeUnknown" branch
//     below and TestTranslateLLMError_Generic400_NoBody.
//   - 4xx with body matching a pinned media or capability-absence phrase →
//     CodeMediaUnsupported, regardless of the 4xx status code (the xAI
//     incident: 400 with "valid JPG, PNG, WebP, or ICO image" body).
//
// 408 / 5xx (529 included) → CodeProviderError: the provider answered, so
// it is an API failure, not a network one (notifications spec §7.4; network
// keeps only failures with no answer — a timeout, a refused or dropped
// connection, DNS or TLS).
// 429 → CodePlanUsedUp, CodeQuotaBilling, else CodeRateLimited.
// 413 → CodeRequestTooLarge (NOT context_too_long — the model never got as
// far as the conversation; the request payload itself is oversized, and we
// built it).
// 401 / 403 → CodeProviderAuthFailed (operator-fixable credentials).
func classifyByHTTPStatus(pe *ProviderError) LLMErrorCode {
	if pe == nil {
		return CodeUnknown
	}

	status := pe.Status
	body := pe.Body

	// Recognised content-policy evidence wins over the status (review round
	// 3): OpenRouter sends its guardrail block as HTTP 403, which the status
	// alone would call an auth failure. The routing classifier makes the same
	// call (providers.ClassifyError), so the refusal the user reads is the one
	// the chain stopped on. 402 and 429 keep their own meaning.
	if status >= 400 && common.IsContentPolicyRejection(status, body) {
		return CodeContentPolicy
	}

	switch {
	case status == 429:
		// Issue #2548, before billing and the rate limit, as the routing
		// classifier does (providers.ClassifyError).
		if common.IsPlanUsedUp(status, body, pe.RetryAfterSeconds) {
			return CodePlanUsedUp
		}
		// C-5 on the 429 path, BEFORE rate_limited: a structured
		// insufficient_quota / C-5-phrase quota exhaustion is BILLING even
		// on a 429 (dataset D2), while rate-limit quota prose stays
		// rate_limited. Never on a >=500 status.
		if isBillingEvidence(body, status) {
			return CodeQuotaBilling
		}
		return CodeRateLimited
	case status == 402:
		// C-5: status-first — an explicit 402 is billing whatever the body
		// says (dataset D2: "402 any body").
		return CodeQuotaBilling
	case status == 408, status >= 500 && status <= 599:
		return CodeProviderError
	case status == 413:
		// Issue #1435: a 413 whose body names an image is an image-size
		// rejection, not a generic oversized request — the honest cause is
		// the image, so classify it as CodeMediaTooLarge before the
		// request-shape fallback can label it.
		if isImageTooLargeMessage(body) {
			return CodeMediaTooLarge
		}
		// 413 → request_too_large (NOT context_too_long). The model never
		// weighed the conversation; the request payload itself is oversized,
		// and WE assembled it — the copy for this code says so rather than
		// blaming the model. Per ADR-051 Rev 3 this is explicitly not
		// context_too_long. Bodies mentioning context-window overflow on a 413
		// are exceedingly rare; if one ever appears, the context_overflow
		// substring check still maps it to CodeContextTooLong (the user's
		// problem is genuinely the conversation size, not the request shape).
		if isContextOverflowMessage(body) {
			return CodeContextTooLong
		}
		return CodeRequestTooLarge
	case status == 401, status == 403:
		// Auth — the provider rejected OUR credentials. Distinct from
		// rate_limit and from a model refusal: it is operator-fixable in
		// Settings, and retryable=false because the same key fails
		// identically. The outcome-based fallback gate excludes these statuses
		// explicitly, and this code is not CodeUnknown, so neither path loads
		// the media strip-retry fallback.
		return CodeProviderAuthFailed
	case status >= 400 && status <= 499:
		// Generic 4xx + body absent → CodeUnknown (NOT CodeProviderRejected).
		// The spec's outcome-based fallback gate fires only on CodeUnknown
		// (FR-017 strict reading). A 4xx with no body cannot be a specific
		// rejection — every body-shape detector below needs text to match
		// against. Surfacing CodeUnknown here gives the fallback a chance
		// to fire for residual shape-unknown 4xx responses like the
		// Gemini 400 "Unsupported MIME type: image/svg+xml" BDD row.
		body = strings.TrimSpace(body)
		if body == "" {
			return CodeUnknown
		}
		// C-5 (provider-messages spec §7.3): billing evidence precedes every
		// other 4xx body detector — a 400 Anthropic "credit balance too low"
		// is quota_billing (dataset D2), not a generic rejection. The >=500
		// guard lives in isBillingEvidence.
		if isBillingEvidence(body, status) {
			return CodeQuotaBilling
		}
		// C-24: a 404 carrying a retirement phrase is model_retired. The
		// 404-gate keeps every near-miss (a 410, or the phrase on another
		// status) CodeUnknown byte-identically; the media strip-retry gate
		// (outcomeFallbackEligible) is not re-pointed.
		if isModelRetiredBody(body, status) {
			return CodeModelRetired
		}
		// 4xx with body: check media / capability / policy substrings
		// BEFORE falling through. This is the documented exception to
		// "status wins over body" — the xAI incident is 400 with a body
		// that identifies it as media-class, and we must map it to
		// CodeMediaUnsupported, not CodeProviderRejected.
		if isPDFRejectionMessage(body) {
			return CodeMediaUnsupported
		}
		// Issue #1435: an image-SIZE rejection is its own cause, checked
		// before the format-rejection shapes. It must NOT fall through to
		// CodeUnknown here — CodeUnknown is exactly what armed the outcome
		// fallback that stripped the image and relabelled the size failure
		// as media_unsupported in the incident.
		if isImageTooLargeMessage(body) {
			return CodeMediaTooLarge
		}
		if isImageRejectionMessage(body) {
			return CodeMediaUnsupported
		}
		if isCapabilityAbsenceMessage(body) {
			return CodeMediaUnsupported
		}
		if isContextOverflowMessage(body) {
			return CodeContextTooLong
		}
		if isToolArgsMessage(body) {
			return CodeToolArgs
		}
		if isSchemaMessage(body) {
			return CodeSchema
		}
		// Residual 4xx with non-pinned body — the classifier was
		// inconclusive. Per FR-017, surface as CodeUnknown so the
		// outcome-based fallback gate can fire (Gemini 400 "Unsupported
		// MIME type: image/svg+xml" — body doesn't match any pinned
		// substring, status is 4xx, status not in {401,403,413} → fallback).
		return CodeUnknown
	}

	// Non-HTTP / status unknown → fall through to the substring path.
	return classifyByMessage(body)
}

// classifyByMessage decides the LLMErrorCode when no HTTP status is
// available (non-HTTP error, pe nil, or status==0). The substring order
// matters: capability / policy / media shape the user's mental model and
// must surface first; rate_limit (often mentioned in the same breath) must
// NOT mask a content-policy rejection.
func classifyByMessage(body string) LLMErrorCode {
	body = strings.TrimSpace(body)
	if body == "" {
		return CodeUnknown
	}
	if isCapabilityAbsenceMessage(body) {
		return CodeMediaUnsupported
	}
	if isPDFRejectionMessage(body) {
		return CodeMediaUnsupported
	}
	// Issue #1435: image-size rejections keep their own cause even when no
	// HTTP status is available (classifyByProviderError routes status-0
	// provider errors here).
	if isImageTooLargeMessage(body) {
		return CodeMediaTooLarge
	}
	if isImageRejectionMessage(body) {
		return CodeMediaUnsupported
	}
	if isContentPolicyMessage(body) {
		return CodeContentPolicy
	}
	if isContextOverflowMessage(body) {
		return CodeContextTooLong
	}
	if isToolArgsMessage(body) {
		return CodeToolArgs
	}
	if isSchemaMessage(body) {
		return CodeSchema
	}
	if common.IsPlanUsedUp(0, body, 0) {
		return CodePlanUsedUp
	}
	if isRateLimitMessage(body) {
		return CodeRateLimited
	}
	// Transport failures carry no HTTP status, so only their wording says what
	// they are. Without this they fell to CodeUnknown ("we can't tell why")
	// although the cause was a dropped connection or unreachable provider.
	if isNetworkMessage(body) {
		return CodeNetwork
	}
	return CodeUnknown
}

// isNetworkMessage reports a transport failure by the one shared vocabulary
// (providers.IsTransportFailure).
func isNetworkMessage(body string) bool {
	err := errors.New(body)
	if providers.IsTransportFailure(err) {
		return true
	}
	// A TLS handshake or certificate failure is a network failure too
	// (notifications spec §14.1 row "TLS handshake or certificate failure").
	// It stays out of the retry vocabulary: only the chat code reads it.
	_, reason, _ := providers.ClassifyFailure(err)
	return reason == providers.FailureReasonTLS
}

// classifyByProviderError is the top-level dispatch: prefer
// classifyByHTTPStatus when pe carries a real status code, else fall back
// to substring matching on the body. Both pe and message can be nil/empty;
// classifyByMessage handles that case (returns CodeUnknown).
func classifyByProviderError(pe *ProviderError, message string) LLMErrorCode {
	if pe != nil && pe.Status > 0 {
		return classifyByHTTPStatus(pe)
	}
	// No status — fall back to the message (could be the raw error string
	// at emit sites that didn't go through HandleErrorResponse).
	if pe != nil {
		return classifyByMessage(pe.Body)
	}
	return classifyByMessage(message)
}

// transientProviderAnswer reports a provider answer that is worth retrying
// as it is: 408 or 5xx. Before the §7.4 split these were network failures
// and retryable; as provider_error they stay retryable.
func transientProviderAnswer(pe *ProviderError) bool {
	return pe != nil && (pe.Status == 408 || pe.Status >= 500 && pe.Status <= 599)
}

// retryableFor is the one retryable decision for an error with code and the
// failing attempt pe (nil when there is none): the rule of the code, or a
// temporary provider answer. The live frame, the saved record and the
// classifier all use it, so a final 503 is retryable live and after a
// reload alike.
func retryableFor(code LLMErrorCode, pe *ProviderError) bool {
	return isRetryable(code) || transientProviderAnswer(pe)
}

// TranslateLLMError classifies a provider/LLM error into an LLMError.
// Called at both choke points (appendErrorTranscript write + WS-forwarder
// EventKindError live). Input is the *ProviderError threaded via ErrorPayload
// (CRIT-001); falls back to substring matching on message when status is
// unavailable. detail is derived from pe.Err; NEVER persisted; rendered
// only under Verbose Chat.
//
// Precedence is documented in classifyByHTTPStatus's doc comment. The
// returned Message is generic over server text (per ADR-051 Rev 3 D5).
func TranslateLLMError(pe *ProviderError, message string) LLMError {
	code := classifyByProviderError(pe, message)
	llm := LLMError{
		Code:      code,
		Message:   defaultUserMessage(code),
		Retryable: retryableFor(code, pe),
		Detail:    buildDetail(pe, message),
	}
	// provider-messages spec §7.3 (MAJ-001/C-16): assemble the §6 sentence
	// when the failing attempt's identity is known and the classified code
	// has a provider-message template. Identity rides the *ProviderError
	// (per-candidate attempt, MAJ-110); without it the catalogue copy
	// stands and the flag stays false (AU2).
	if pe != nil {
		llm.Provider = pe.Provider
		llm.Model = pe.Model
		llm.RequestID = pe.RequestID
		if sentence := providerMessageFor(code, pe.Provider, pe.Model); sentence != "" {
			llm.Message = sentence
			llm.ProviderMessage = true
		}
		// Notifications spec §13.2 N2: the final network and API lines are
		// picked and filled from the attempt's facts.
		applyN2Final(&llm, pe, pe.Err)
		applyQuotedProviderMessage(&llm)
		llm.FailureClass = providerFailureClass(pe, pe.Err)
	}
	return llm
}

// TranslateTurnError classifies a turn-level error — one that reached a caller
// as a Go error value rather than as a *ProviderError — into an LLMError.
//
// Use this instead of TranslateLLMError(nil, err.Error()) at any site that
// holds the error VALUE. Stringifying first throws away the error type, and
// with it every sentinel the chain carefully preserved: a turn refused because
// the agent belongs to no workspace arrived at the user as "This turn didn't
// finish, and we can't tell why" when the cause was known exactly and was
// one setting away from being fixed.
//
// Sentinels recognised (checked with errors.Is, so wrapping is fine):
//
//   - ErrAgentNotWorkspaceMember → CodeAgentNotConfigured. Raised by
//     resolveTurnWorkDirOrRefuse (pkg/agent/workspace_reroot.go) and preserved
//     through runTurn → runAgentLoop → processMessage.
//
//   - ErrWorkspaceWorkDirUnavailable / ErrAgentHomeUnavailable →
//     CodeWorkspaceUnavailable. The agent is on a workspace (or is a system
//     agent with a home) but the folder could not be opened.
//
//   - ErrTurnCanceled / context.Canceled → CodeTurnCanceled;
//     ErrTurnTimedOut / context.DeadlineExceeded → CodeTurnTimedOut. The
//     typed exits in runTurn wrap both the sentinel and the raw cause, so
//     either match routes here.
//
// Anything else falls through to the substring classifier, preserving the
// previous behaviour for every other error shape.
//
// After a chain of models, the person reads why the last model that was called
// failed; Detail also keeps the whole chain (issues #2333 and #2350). Omnipus's
// own causes, such as a stop, are read from all of err. Notifications spec
// §13.7: the line is then filled from the facts of that same failure
// (applyErrorFacts), for the codes whose line names them.
func TranslateTurnError(err error) LLMError {
	failed, fromChain := lastCalledFailure(err)
	llm := translateTurnFailure(err, failed)
	if fromChain && llm.Detail != "" {
		llm.Detail = turnErrorDetail(err)
	}
	applyErrorFacts(&llm, failed)
	return llm
}

// lastCalledFailure returns the error of the last model that was called when
// err ends a chain of several models. Otherwise it returns err itself: one
// model, no model called, or calls that were not counted. A model given up
// before its next retry (Skipped) was called; one in cooldown was not.
func lastCalledFailure(err error) (failed error, fromChain bool) {
	var exhausted *providers.FallbackExhaustedError
	if errors.As(err, &exhausted) && len(exhausted.Attempts) > 1 {
		for _, attempt := range slices.Backward(exhausted.Attempts) {
			if attempt.Calls > 0 && attempt.Error != nil {
				return attempt.Error, true
			}
		}
	}
	return err, false
}

// finalProviderError is errorToProviderError for the failure that ends a turn:
// its provider, model and status belong to the same call as the sentence.
func finalProviderError(err error) *ProviderError {
	failed, _ := lastCalledFailure(err)
	return errorToProviderError(failed)
}

// translateTurnFailure is TranslateTurnError's classification. failed is the
// model failure to name; err is the whole turn error.
func translateTurnFailure(err, failed error) LLMError {
	if err == nil {
		return TranslateLLMError(nil, "")
	}
	if code, ok := typedExitCode(err); ok {
		return typedExitError(code, err)
	}
	// #1857: causes whose code the producer already knows (a classified
	// external-CLI failure, the own request limiter, a duplicate tool name)
	// carry it to every surface — never re-classified from their text.
	if llm, ok := translateKnownCauseError(err); ok {
		return llm
	}
	// #1857 B16a: a resume-unavailable refusal that reached here without its
	// CLI fact (the sentinel raw or ordinarily wrapped) is still
	// delegation_not_resumable, in W14's no-fact form. Identity only: an
	// error that merely carries the same text is not this cause.
	if errors.Is(err, errExternalResumeUnavailable) {
		llm, _ := translateKnownCauseError(newResumeUnavailableRefusal("", err))
		return llm
	}
	var route *providers.ModelRouteUnavailableError
	if errors.As(failed, &route) {
		return translateModelRouteUnavailable(route)
	}
	var modelList *pdfModelListUnavailableError
	if errors.As(failed, &modelList) {
		return modelList.llmError()
	}
	// Founder decision 2026-09-14: a streaming call aborted for total
	// silence (common.ErrStreamStalled) is its own typed code, before any
	// substring classifier can misread the sentinel's wording. Checked early
	// for the same reason as the ToolArgumentsError branch below: the typed
	// value carries information a string match cannot.
	if errors.Is(failed, common.ErrStreamStalled) {
		code := CodeProviderStalled
		var se *common.StallError
		if errors.As(failed, &se) && se.SilentFor > 0 {
			// The curated copy names the shipped default; the Detail carries
			// the operator's actual limit for Verbose chat.
			llm := LLMError{
				Code:      code,
				Message:   defaultUserMessage(code),
				Retryable: isRetryable(code),
				Detail: buildDetail(nil, fmt.Sprintf(
					"the model provider stopped responding for %s", se.SilentFor)),
			}
			// Notifications spec §13.2 N2 stalled final, when the provider
			// of the stalled attempt is known.
			llm.Provider, llm.Model, llm.Host = attemptIdentity(err)
			// §14.1: a stalled provider is the network class.
			llm.FailureClass = string(providers.FailureClassNetwork)
			if sentence, ok := n2FinalMessage(code, n2Facts{
				Provider: llm.Provider, Host: llm.Host, Minutes: stallMinutes(err),
			}); ok {
				llm.Message = sentence
				llm.ProviderMessage = true
			}
			return llm
		}
		return typedExitError(code, failed)
	}
	// Issue #1664: an empty stream is its own typed code, checked before the
	// StreamProviderError branch that carries it.
	if errors.Is(failed, common.ErrEmptyStream) {
		return LLMError{
			Code:      CodeProviderEmptyReply,
			Message:   defaultUserMessage(CodeProviderEmptyReply),
			Retryable: isRetryable(CodeProviderEmptyReply),
			Detail:    turnErrorDetail(failed),
		}
	}
	// The provider ended its response with an error after the 200 (#1278): none
	// of its tool calls ran and its text is not in the model's history, but text
	// already shown can stay in the chat. Named for the person as a provider
	// connection failure; the provider's own text stays in Detail.
	var streamErr *common.StreamProviderError
	if errors.As(failed, &streamErr) {
		code := CodeUnknown
		switch streamErr.Kind() {
		case common.StreamErrorTransient:
			code = CodeNetwork
			if streamErr.IsServerFault() {
				// Notifications spec §7.4: the provider answered with a
				// server fault, so it is an API failure, as a 408 or 5xx
				// status is.
				code = CodeProviderError
			}
		case common.StreamErrorRateLimit:
			code = CodeRateLimited
		case common.StreamErrorBilling:
			code = CodeQuotaBilling
		case common.StreamErrorPlanUsedUp:
			code = CodePlanUsedUp
		case common.StreamErrorAuth:
			code = CodeProviderAuthFailed
		case common.StreamErrorInvalidRequest:
			code = CodeProviderRejected
		case common.StreamErrorContentPolicy:
			code = CodeContentPolicy
		case common.StreamErrorContextOverflow:
			code = CodeContextTooLong
		case common.StreamErrorOther:
			// #1857 R-4 (A4): a 200 stream that ended with an error code
			// the kind table does not know is a dispatched provider
			// failure, named at this terminal presentation only.
			code = CodeProviderError
		}
		// Retried like a transient failure, but the connection was fine. The
		// stop reason does not say which tool or output was wrong, or whether
		// a tool was involved, so the sentence names no cause (issue #2333).
		if streamErr.Code == common.StreamCodeSchemaEnforcementFailed {
			code = CodeProviderError
		}
		// A reply that arrived but could not be read is an answer of the
		// provider too: the connection was fine.
		if streamErr.UsageOnly && providerFailureClass(nil, failed) == string(providers.FailureClassAPI) {
			code = CodeProviderError
		}
		llm := LLMError{
			Code:      code,
			Message:   defaultUserMessage(code),
			Retryable: isRetryable(code),
			Detail:    turnErrorDetail(failed),
		}
		// The provider answered inside the stream: name it with the
		// provider's own words, as for an HTTP answer. A failed format check
		// keeps its own sentence (#2333). An unreadable reply says "retry in a
		// moment", so it is saved as retryable too.
		if code == CodeProviderError && streamErr.Code != common.StreamCodeSchemaEnforcementFailed {
			applyStreamProviderAnswer(&llm, failed, streamErr.IsServerFault() || streamErr.UsageOnly)
		}
		// Issue #2548: the same sentence as for an HTTP answer, with the
		// provider's own words and their reset time.
		if code == CodePlanUsedUp {
			llm.Provider, llm.Model, llm.Host = attemptIdentity(failed)
			llm.ProviderSays = attemptProviderSays(failed)
			llm.FailureClass = string(providers.FailureClassAPI)
			applyQuotedProviderMessage(&llm)
		}
		// The connection dropped after the usage had arrived: the provider said
		// nothing, so this is the network line with its host.
		if code == CodeNetwork && streamErr.UsageOnly {
			applyN2Final(&llm, nil, failed)
			llm.FailureClass = providerFailureClass(nil, failed)
		}
		return llm
	}
	// The sender's own message could not be saved (founder ruling 2026-10-11):
	// the turn is refused and the sender sees only the fixed reply; the store's
	// error stays in Detail and the log.
	var notSaved *messageNotSavedError
	if errors.As(err, &notSaved) && notSaved.stage != notSavedGeneric {
		return notSavedStageLLMError(notSaved.stage, err)
	}
	if notSaved != nil {
		return LLMError{
			Code:      CodeUnknown,
			Message:   messageNotSavedReply,
			Retryable: true,
			Detail:    buildDetail(nil, err.Error()),
		}
	}
	// An ORDINARY admission refused because the same chat's previous reply is
	// still finishing (ErrPreviousExecutionPending), or because a concurrent
	// ordinary admission claimed the session first (ordinaryAdmissionRefusalError):
	// neither is a provider fault, and the person's fix is to send the message
	// again. A bare steer.ErrStaleGeneration is deliberately NOT mapped: its other
	// producers (steered dispatch, reconstruction, cancel, queued wake) are not
	// "send it again" cases and keep their own wording. CodeUnknown carries the
	// curated text; no new wire code is minted for it.
	var admissionRefusal *ordinaryAdmissionRefusalError
	if errors.Is(err, ErrPreviousExecutionPending) || errors.As(err, &admissionRefusal) {
		return LLMError{
			Code:      CodeUnknown,
			Message:   previousReplyStillFinishingMessage,
			Retryable: true,
			Detail:    buildDetail(nil, err.Error()),
		}
	}
	if errors.Is(err, ErrAgentNotWorkspaceMember) {
		return LLMError{
			Code:      CodeAgentNotConfigured,
			Message:   defaultUserMessage(CodeAgentNotConfigured),
			Retryable: isRetryable(CodeAgentNotConfigured),
			// Our own refusal text, not provider text — safe as a
			// Verbose-Chat detail and never persisted.
			Detail: buildDetail(nil, err.Error()),
		}
	}
	if errors.Is(err, ErrWorkspaceWorkDirUnavailable) || errors.Is(err, ErrAgentHomeUnavailable) {
		return LLMError{
			Code:      CodeWorkspaceUnavailable,
			Message:   defaultUserMessage(CodeWorkspaceUnavailable),
			Retryable: isRetryable(CodeWorkspaceUnavailable),
			Detail:    buildDetail(nil, err.Error()),
		}
	}
	// Two distinct causes map to needs_provider: the agent has no usable
	// provider at all (T067-09, ErrAgentNeedsProvider), and a subscription
	// sign-in that can no longer be refreshed (ADR-068 §8b FR-046,
	// providers.ErrProviderNeedsSignIn). Both are the user's to resolve in
	// Settings -> Providers, so they share the code; keep BOTH checks.
	if errors.Is(err, ErrAgentNeedsProvider) || errors.Is(failed, providers.ErrProviderNeedsSignIn) {
		return LLMError{
			Code:      CodeNeedsProvider,
			Message:   defaultUserMessage(CodeNeedsProvider),
			Retryable: isRetryable(CodeNeedsProvider),
			// The token source's own error text may name the provider id;
			// safe as a Verbose-Chat detail (never the refresh/access token
			// itself — the sentinel error never carries either).
			Detail: turnErrorDetail(err),
		}
	}
	if errors.Is(err, ErrAgentModelUnassigned) {
		return LLMError{
			Code:      CodeModelUnassigned,
			Message:   defaultUserMessage(CodeModelUnassigned),
			Retryable: isRetryable(CodeModelUnassigned),
			Detail:    buildDetail(nil, err.Error()),
		}
	}
	if errors.Is(err, ErrWindowProviderUnreachable) {
		return LLMError{
			Code:      CodeNetwork,
			Message:   defaultUserMessage(CodeNetwork),
			Retryable: isRetryable(CodeNetwork),
			Detail:    buildDetail(nil, err.Error()),
		}
	}
	if errors.Is(err, ErrWindowModelMissing) {
		return LLMError{
			Code:      CodeUnknown,
			Message:   defaultUserMessage(CodeUnknown),
			Retryable: isRetryable(CodeUnknown),
			Detail:    buildDetail(nil, err.Error()),
		}
	}
	if errors.Is(err, ErrContextWindowUnknown) {
		return LLMError{
			Code:      CodeContextWindowUnknown,
			Message:   defaultUserMessage(CodeContextWindowUnknown),
			Retryable: isRetryable(CodeContextWindowUnknown),
			Detail:    buildDetail(nil, err.Error()),
		}
	}
	// ADR-087 D5: a *common.ToolArgumentsError in the chain carries real
	// truncation evidence (finish reason and/or fragment shape) that a bare
	// errors.Is(err, common.ErrToolArgumentsUndecodable) check cannot see —
	// that sentinel alone does not prove truncation (it also fires for
	// well-formed JSON of the wrong shape, e.g. `42`). Check this BEFORE
	// falling through to the substring classifier so the two faults stay
	// distinguishable even when this error reached us as a Go value rather
	// than as a *ProviderError.
	var tae *common.ToolArgumentsError
	if errors.As(failed, &tae) {
		code := CodeToolArgs
		if tae.Truncated {
			code = CodeToolCallTruncated
		}
		return LLMError{
			Code:      code,
			Message:   defaultUserMessage(code),
			Retryable: isRetryable(code),
			Detail:    turnErrorDetail(failed),
		}
	}
	// Fallback: classify by whatever structured provider data (status/body)
	// is reachable in failed's chain, not just its stringified message.
	// errorToProviderError walks the chain for a *ProviderError/FailoverError
	// so a 401/413 buried in it still classifies as auth/too-large instead
	// of falling through to CodeUnknown (ADR-087 Codex C6) — the prior
	// TranslateLLMError(nil, err.Error()) here discarded that structure.
	pe := errorToProviderError(failed)
	if pe != nil && pe.Status == 0 && pe.Body == "" {
		// errorToProviderError's synthetic "nothing structured found" pe
		// (Status 0, Body ""). classifyByProviderError prefers a non-nil
		// pe's Body over the message argument even when that Body is
		// empty, which would silently defeat the substring classifier for
		// every plain-text error (e.g. "rate limit exceeded") that carries
		// no *ProviderError/*FailoverError in its chain. Drop back to nil
		// so classification falls through to message exactly as it did
		// before this fallback started threading pe through.
		pe = nil
	}
	llm := TranslateLLMError(pe, failed.Error())
	if pe == nil {
		llm.Detail = turnErrorDetail(failed)
	}
	// 6b F1: the text classifier sees only the message, and a dropped send
	// reads just `Post "...": EOF`. Its typed cause (*url.Error wrapping
	// io.EOF) is still on THIS chain, so ask the shared transport check on
	// the original error rather than its re-wrapped text. Only an otherwise
	// unknown verdict is named network; every more specific code stands.
	if llm.Code == CodeUnknown && providers.IsTransportFailure(failed) {
		llm.Code = CodeNetwork
		llm.Message = defaultUserMessage(CodeNetwork)
		llm.Retryable = isRetryable(CodeNetwork)
		if sentence := providerMessageFor(CodeNetwork, llm.Provider, llm.Model); sentence != "" {
			llm.Message = sentence
			llm.ProviderMessage = true
		}
	}
	// This is a terminal presentation, AFTER the recovery classifier had its
	// chance. Keep inconclusive400 unknown inside TranslateLLMError so media
	// strip-retry remains reachable, but name the known rejection on failure.
	code := llm.Code
	var fe *providers.FailoverError
	// Structured model_not_found is authoritative; prose-only evidence may
	// promote an inconclusive verdict, never overwrite genuine billing/policy.
	badModelEvidence := pe != nil && providers.IsBadModelError(pe.Status, pe.Body, pe.Model) &&
		(code == CodeUnknown || common.StructuredErrorCode(pe.Body) == "model_not_found")
	if (errors.As(failed, &fe) && fe.Reason == providers.FailoverBadModel) || badModelEvidence {
		code = CodeBadModel
	} else if code == CodeUnknown && pe != nil && pe.Status == 400 {
		code = CodeProviderRequestRejected
	} else if code == CodeUnknown && pe != nil && pe.Status > 400 {
		// #1857 R-4 (A4/A5): an HTTP status above 400 was received and its
		// body matched nothing. Promoted here, at the terminal presentation,
		// never inside classifyByProviderError: the recovery classification
		// stays CodeUnknown so outcomeFallbackEligible keeps firing. A
		// pre-send or no-status failure (pe nil or Status 0) stays unknown.
		code = CodeProviderError
	}
	if code != llm.Code {
		llm.Code = code
		llm.Message = defaultUserMessage(llm.Code)
		llm.Retryable = false
		if sentence := providerMessageFor(llm.Code, llm.Provider, llm.Model); sentence != "" {
			llm.Message = sentence
			llm.ProviderMessage = true
		}
	}
	// Notifications spec §13.2 N2: re-pick the final network and API lines
	// for the presented code, with err's own reason (the text classifier
	// above saw only its message).
	applyN2Final(&llm, pe, err)
	applyQuotedProviderMessage(&llm)
	if llm.FailureClass == "" {
		llm.FailureClass = providerFailureClass(pe, err)
	}
	return llm
}

// previousReplyStillFinishingMessage is the user text for an admission refused
// while the same chat's previous execution is still settling.
const previousReplyStillFinishingMessage = "Your previous reply is still finishing — send your message again in a moment."

// curatedTurnError is a turn error whose text Omnipus wrote and which carries
// no provider response: a turn a hook or the tool-denial budget aborted
// (hookAbortError, abortTurn — the reason is the hook's decision or the
// budget's own wording), and an external-CLI run that failed, whose CLI output
// was already replaced by the plain message for its code (SanitizeRunnerError).
// It lets turnErrorUserText show these actionable, provider-free reasons as
// written — the chat bubble already does — while every other turn error is
// shown only as its plain message.
type curatedTurnError struct{ text string }

func (e *curatedTurnError) Error() string { return e.text }

// RefusalText is the Omnipus-authored sentence, readable as written by the
// delegate tool's refusal to the calling agent (pkg/tools.refusalTexter).
func (e *curatedTurnError) RefusalText() string { return e.text }

// authoredRefusalError is a refusal whose sentence was written by Omnipus and is
// path-free (a session id at most): the delegate tool may show it as written. It
// is the only other type that carries RefusalText; a wrapped store error never
// does.
type authoredRefusalError struct{ text string }

func (e *authoredRefusalError) Error() string       { return e.text }
func (e *authoredRefusalError) RefusalText() string { return e.text }

// turnErrorUserText is what a person or a model may read about a turn that
// ended on err: the contract's plain message for err's typed code
// (TranslateTurnError), never err's own text. A provider error's text carries
// the provider's raw response body — common.ProviderError.Error renders
// body=%q, and providers.FailoverError / FallbackExhaustedError wrap it — which
// can echo a credential fragment or the request payload (ADR-051 §RD5
// CRIT-001). The one exception is a curatedTurnError anywhere in err's chain:
// its own text (never the wrapping text around it) is shown as written unless
// the classifier reads a provider-shaped signal in it — abortTurn's rule for
// the chat bubble, so a task and a chat thread say the same thing.
func turnErrorUserText(err error) string {
	llm := TranslateTurnError(err)
	var curated *curatedTurnError
	if errors.As(err, &curated) && (llm.Code == CodeUnknown || errors.As(err, new(*externalCLIRefusalError))) {
		// #1857 C8: a typed pre-run refusal that carries Omnipus's own
		// curated refusal (the program-path check) keeps showing that text
		// on task surfaces as written (r17 §3.6 step 5); its code still
		// travels on the frame and the persisted record.
		return curated.Error()
	}
	// Task surfaces carry the PLAIN catalogue message for the typed code —
	// this function's documented contract ("the contract's plain message").
	// The provider-attributed templated sentence (§6's provider_message
	// variant, set on LLMError.Message when TranslateLLMError has identity)
	// is the chat-surface text delivered through WireLLMError, never this
	// function's.
	//
	// #1857 (design note D-B B1): task surfaces are outside the chat, so they
	// carry the NEUTRAL form. A known-cause producer rendered it from the same
	// observed facts as the chat form (never provider text), so that
	// rendering is the plain message here.
	if llm.NeutralMessage != "" {
		return llm.NeutralMessage
	}
	if messageHasSlots(defaultUserMessage(llm.Code)) {
		return llm.Message
	}
	return neutralCatalogueSentence(llm.Code, "")
}

// userVisibleTurnError is what the session worker publishes as a failed
// turn's reply (session_worker.go::processTurn): a curatedTurnError's own
// text when one is anywhere in err's chain — the in-flight stop-fence
// refusals and the hook/budget aborts Omnipus wrote, actionable as written —
// and TranslateTurnError's catalogue message for everything else, byte for
// byte what processTurn published before this helper existed. It is NOT
// turnErrorUserText applied broadly: that function returns the plain message
// for the TYPED code, a different translation of the same error.
func userVisibleTurnError(err error) string {
	var curated *curatedTurnError
	if errors.As(err, &curated) {
		return curated.Error()
	}
	return TranslateTurnError(err).Message
}

// Typed turn-exit sentinels (ADR-066 D7, FR-034). runTurn's formerly silent
// return sites wrap one of these together with the raw cause
// (`fmt.Errorf("%w: %w", ErrTurnCanceled, cause)`), so a caller can errors.Is
// either the sentinel or the underlying context error. TranslateTurnError
// maps each to its typed code.
var (
	// ErrTurnCanceled: the turn context was cancelled before the provider
	// finished (Stop button, interrupt, shutdown).
	ErrTurnCanceled = errors.New("turn canceled")
	// ErrTurnTimedOut: a provider request timed out (its per-call request
	// timeout). There is no turn deadline (issue #1306).
	ErrTurnTimedOut = errors.New("turn timed out")
	// ErrJudgeTimeLimit: the cause attached to the Judge's verification turn
	// deadline (judge.timeout_sec) via context.WithTimeoutCause, so the exit
	// is reported as the Judge's own check time limit, never as a provider
	// timeout (issue #1306).
	ErrJudgeTimeLimit = errors.New("the Judge reached its own check time limit")
)

// withDeadlineCause attaches the Judge's own time-limit cause to a deadline
// error when ctx ended because of it (issue #1306). A provider call reports
// only context.DeadlineExceeded; context.Cause(ctx) tells which clock it was.
// Any other error — or a deadline with no such cause — is returned unchanged.
func withDeadlineCause(ctx context.Context, err error) error {
	if ctx == nil || err == nil || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrJudgeTimeLimit) {
		return err
	}
	if cause := context.Cause(ctx); errors.Is(cause, ErrJudgeTimeLimit) {
		// The cause itself, so the limit in effect travels with it.
		return fmt.Errorf("%w: %w", cause, err)
	}
	return err
}

// typedExitCode reports the ADR-066 D7 exit code carried by err's chain, if
// any. The sentinel and the raw context error are both accepted so callers
// that see only the unwrapped context error (e.g. a provider returning
// context.Canceled directly) classify identically to callers that see the
// wrapped runTurn return.
//
// A model that did not answer in time ends the turn only when it was the last
// one called; a stop and the Judge's own limit count wherever they are.
func typedExitCode(err error) (LLMErrorCode, bool) {
	failed, _ := lastCalledFailure(err)
	switch {
	case err == nil:
		return "", false
	case errors.Is(err, ErrJudgeTimeLimit):
		// Checked first: the Judge's own time limit also wraps
		// context.DeadlineExceeded, but it is not a provider timeout.
		return CodeJudgeTimeLimit, true
	case errors.Is(err, ErrTurnCanceled), errors.Is(err, context.Canceled):
		return CodeTurnCanceled, true
	case errors.Is(err, ErrTurnTimedOut), errors.Is(failed, context.DeadlineExceeded):
		return CodeTurnTimedOut, true
	}
	return "", false
}

// typedExitError builds the LLMError for a typed exit: catalogue copy for the
// code, contract retryability, and the raw cause confined to the
// Verbose-Chat-only Detail (never the Message, never persisted).
func typedExitError(code LLMErrorCode, cause error) LLMError {
	llm := LLMError{
		Code:      code,
		Message:   defaultUserMessage(code),
		Retryable: isRetryable(code),
		Detail:    turnErrorDetail(cause),
	}
	// §13.7: the Judge's limit or the provider that did not answer. After
	// a chain of models only the last model that was called is named.
	failed, _ := lastCalledFailure(cause)
	applyErrorFacts(&llm, failed)
	return llm
}

// isRetryable reports whether code's user-facing condition is one the
// operator can safely retry without changing inputs. Everything else —
// capability, content, size, auth, and setup failures — fails identically on
// retry and is reported as not retryable. A timed-out turn is retryable (the
// provider may answer next time); a cancelled one is not (the user stopped it).
func isRetryable(code LLMErrorCode) bool {
	switch code {
	case CodeRateLimited, CodeNetwork, CodeProviderStalled, CodeProviderEmptyReply, CodeTurnTimedOut:
		return true
	case CodeReplyNotSaved:
		// §13.8.5 B7: the message itself was refused; sending it again is
		// the fix (W9), as it was for the fixed not-saved reply.
		return true
	case CodeAgentRequestLimit:
		// #1857 B3: the agent's own hourly request limit clears by itself
		// once the wait passes (W11 "I can continue in {minutes} minutes"),
		// exactly like the rate_limited denial it replaces.
		return true
	}
	// CodeToolCallTruncated falls through to false with everything else:
	// the same request truncates identically on retry (ADR-087 D1's
	// rationale for "no retry advice" applies here too).
	return false
}

// buildDetail composes the Verbose-Chat-only detail string from pe and
// message. detail is NEVER persisted and NEVER rendered outside Verbose
// Chat (settings toggle, src/store/chatPreferences.ts::verboseChatEnabled).
// May contain provider identity, model, status code, and a body preview —
// the operator-facing diagnostic that the user-facing Message is generic
// over.
//
// Every registered credential is scrubbed out of it
// (logger.ScrubSensitiveValues, the replacer config.RegisterSensitiveValues
// publishes): the detail crosses the WebSocket on every error frame, whether
// or not the browser shows it, and a provider's body can echo the key it was
// sent. The body is scrubbed BEFORE its preview is cut, so the cut can never
// split a credential into a fragment the replacer no longer recognises.
func buildDetail(pe *ProviderError, message string) string {
	var parts []string
	if pe != nil {
		if pe.Status > 0 {
			parts = append(parts, "status="+itoa(pe.Status))
		}
		if len(pe.Body) > 0 {
			preview := strings.TrimSpace(scrubDetailText(pe.Body))
			if len(preview) > 512 {
				preview = preview[:512] + "..."
			}
			parts = append(parts, "body="+preview)
		}
	}
	if len(parts) == 0 && message != "" {
		parts = append(parts, scrubDetailText(message))
	}
	return strings.Join(parts, " ")
}

// turnErrorDetail is the detail of a turn-level error. A chain of models gets
// one line per model, each built by buildDetail: the last failure first, so a
// cut never removes it, and models in cooldown at the end.
func turnErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	var exhausted *providers.FallbackExhaustedError
	if !errors.As(err, &exhausted) || len(exhausted.Attempts) == 0 {
		return buildDetail(providerErrorFromChain(err), err.Error())
	}
	var lines, notCalled []string
	for _, attempt := range slices.Backward(exhausted.Attempts) {
		name := attempt.Provider + "/" + attempt.Model + ": "
		if attempt.Skipped && attempt.Calls == 0 {
			notCalled = append(notCalled, name+"skipped (cooldown)")
			continue
		}
		lines = append(lines, name+turnErrorDetail(attempt.Error))
	}
	return strings.Join(append(lines, notCalled...), "\n")
}

// itoa avoids pulling in strconv for a single digit-path use. Avoids an
// import cycle with packages that would import us.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	negative := n < 0
	if negative {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if negative {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ProviderError carries structured provider info up the stack so the
// classifier at the choke points can see status/body, not a stringified
// message. Created by HandleErrorResponse (provider error path) and
// WrapHTMLResponseError (HTML-shaped provider error). Converted from
// providers.FailoverError at the agent-loop boundary so every emit site
// can populate ErrorPayload.ProviderError uniformly.
//
// Defined here (pkg/agent) so the agent package owns the wire-shape seam
// the classifier consumes; providers.FallbackExhaustedError unwraps to
// this type via errors.As. Implements error (pointer receiver) so it
// can be wrapped by the chain.
type ProviderError struct {
	Status int
	Body   string
	Err    error

	// Provider-messages spec §7.2 (MAJ-110): the identity of the PER-CANDIDATE
	// ATTEMPT that failed — which provider's SDK client made the call and
	// which model it asked for. Filled by the emit sites that know the attempt
	// (ProviderErrorFromFailover reads it off the FailoverError; the agent
	// loop's provider-response handler from the attempt context). Never
	// inferred from message text.
	Provider  string
	Model     string
	RequestID string
	// RetryAfterSeconds is the answer's Retry-After (0 = none): a short one
	// keeps a limit an ordinary rate limit (common.IsPlanUsedUp).
	RetryAfterSeconds int
	// Host is the host name of the failing attempt's endpoint
	// (notifications spec §7.4 facts.host): no port, user name or password.
	Host string
}

// Error implements error so *ProviderError can participate in the
// errors.As / errors.Is chain walks (CRIT-001 wiring — the classifier
// at the choke point must be reachable through the wrapped chain).
func (e *ProviderError) Error() string {
	if e == nil {
		return "<nil ProviderError>"
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("provider error: status=%d body=%s", e.Status, e.Body)
}

// Unwrap exposes the wrapped error to errors.Is / errors.As traversal.
func (e *ProviderError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ProviderErrorFromFailover converts a *providers.FailoverError (which the
// FallbackChain already populated with the last attempt's status + wrapped
// error) into a *ProviderError the classifier can read. Returns nil when
// fe is nil.
//
// Wave 2 (ADR-051 pass-2 BLOCK 3): the prior implementation copied
// Status and Err but discarded Body. With Body empty, the classifier
// fell back to substring matching on pe.Err.Error(), losing the body's
// capability/policy/context-overflow phrases. For chain-level errors
// where fe.Wrapped is nil (timeout, network drop), Body stays empty and
// the classifier uses Err's message. For wrapped *providers.ProviderError
// (the HandleErrorResponse path), the FULL body is available — we
// surface it via Body so the classifier's substring path matches media
// shapes (the xAI 400 incident).
//
// pe carries:
//   - Status: from fe.Status (the FailoverError's classified status).
//   - Body:   from the wrapped *providers.ProviderError when present;
//     empty otherwise.
//   - Err:    the wrapped error chain (preserved for Verbose-Chat Detail
//     and for downstream debugging).
func ProviderErrorFromFailover(fe *providers.FailoverError) *ProviderError {
	if fe == nil {
		return nil
	}
	pe := &ProviderError{
		Status: fe.Status,
		Err:    fe.Wrapped,
	}
	// Walk fe.Wrapped for the structured provider error. Use errors.As so
	// wrapping (e.g. an outer fmt.Errorf("...: %w", fe)) doesn't break
	// extraction — any *providers.ProviderError reachable from fe.Wrapped
	// is the body carrier.
	if fe.Wrapped != nil {
		var pp *common.ProviderError
		if errors.As(fe.Wrapped, &pp) {
			pe.Body = pp.Body
			// Preserve the original error chain on Err for Verbose-Chat
			// Detail — buildDetail joins Status + body-preview; not
			// replacing with pp keeps the wrapping context visible.
			pe.RequestID = pp.RequestID
			pe.RetryAfterSeconds = pp.RetryAfterSeconds
		}
		pe.Host = common.FailureHost(fe.Wrapped)
	}
	// Provider-messages spec §7.2 (MAJ-110): the identity of the attempt
	// that failed, carried by the FailoverError the chain stamped.
	pe.Provider = fe.Provider
	pe.Model = fe.Model
	return pe
}

// multiUnwrap is the contract the runtime uses to expose a chain of
// errors (Go 1.20+). The only producer of multi-errors in this code
// path is providers.FallbackExhaustedError, but the agent package does
// not import it directly to keep the dependency surface narrow — the
// interface is structurally typed, so any error implementing Unwrap()
// []error is handled correctly without a hard import.
type multiUnwrap interface{ Unwrap() []error }

// errorToProviderError walks an error chain looking for the deepest
// *providers.ProviderError (most specific, carries Status+Body), then
// falls through to *providers.FailoverError (carries Status only), and
// finally returns a synthetic *ProviderError carrying just the message
// so the classifier can still substring-match. Returns nil only when
// err is nil.
//
// Wave 2 (ADR-051 pass-2 BLOCK 3+4): the prior implementation reached
// for *providers.FailoverError FIRST and stopped — FailoverError's
// Wrapped indirection was lost, so the body the HandleErrorResponse
// path captured never reached the classifier. The xAI 400-media
// incident then misclassified as CodeProviderRejected instead of
// CodeMediaUnsupported. We now:
//
//  1. For multi-error chains (FallbackExhaustedError exposes Unwrap()
//     []error), walk the slice in REVERSE — most-recent attempt first.
//     errors.As iterates the slice from index 0, which is the EARLIEST
//     attempt — wrong order for fallback chains where the chain
//     exhausted because the LAST attempt produced the dominant error
//     class (rate-limit on the third candidate, media-shape on the
//     second after the first was 401).
//  2. Prefer the deepest *providers.ProviderError (carries Body) over
//     the *providers.FailoverError (Status only). When the wrapped pe
//     is reachable from a FailoverError.Wrapped, extract Body via
//     ProviderErrorFromFailover.
//
// Used by the runTurn error block (and any other site that surfaces a
// LLM-call failure to the assistant transcript) to thread structured
// provider data into the ErrorPayload.ProviderError field.
func errorToProviderError(err error) *ProviderError {
	if err == nil {
		return nil
	}

	// 1. Multi-error path: walk attempts (most recent first). Each attempt
	//    may be either a raw *providers.ProviderError (the
	//    HandleErrorResponse path) or wrapped in a FailoverError. We try
	//    ProviderError first (more specific — has Body); fall through to
	//    FailoverError (has Status only) for attempts that didn't go
	//    through HandleErrorResponse (e.g. plain network drop).
	if mu, ok := err.(multiUnwrap); ok {
		attempts := mu.Unwrap()
		// Defensive copy — the underlying slice is supplied by the
		// FallbackExhaustedError and is not mutated, but copying avoids
		// any accidental aliasing of caller-owned storage.
		recent := make([]error, len(attempts))
		copy(recent, attempts)
		for i := len(recent) - 1; i >= 0; i-- {
			if pe := providerErrorFromChain(recent[i]); pe != nil {
				return pe
			}
		}
		// None of the attempts produced a classifiable pe — fall through
		// to the single-error path. errors.As on a multi-unwrap err will
		// iterate from index 0 (wrong), but at this point we know no pe
		// was reachable, so the choice of direction is moot.
	}

	// 2. Single-error path: same two-step preference — pe first, then fe.
	if pe := providerErrorFromChain(err); pe != nil {
		return pe
	}

	// 3. Synthetic fallback: pe carrying only the message. The classifier
	//    uses this when no structured provider error is reachable.
	return &ProviderError{
		Status: 0,
		Body:   "",
		Err:    err,
		Host:   common.FailureHost(err),
	}
}

// providerErrorFromChain extracts the deepest structured provider error
// reachable from err. Preference order:
//
//  1. *providers.ProviderError — has Status+Body+ContentType. The body
//     is what feeds the media-shape detector at the classifier.
//  2. *providers.FailoverError — has Status only. Body is best-effort
//     via ProviderErrorFromFailover (extracted from fe.Wrapped when it
//     carries a *providers.ProviderError).
//
// Returns nil only when neither type is reachable.
func providerErrorFromChain(err error) *ProviderError {
	if err == nil {
		return nil
	}
	var route *providers.ModelRouteUnavailableError
	if errors.As(err, &route) {
		return &ProviderError{Provider: route.Provider, Model: route.Model, Err: route}
	}
	// Issue #1968 FR-3: the C1 refusal made no provider call, but it names
	// the attempt it refused, so the wire facts and the provider_message
	// flag carry its model (code-review finding M1).
	var modelList *pdfModelListUnavailableError
	if errors.As(err, &modelList) {
		return &ProviderError{Provider: modelList.Provider, Model: modelList.Model, Err: modelList}
	}
	// Prefer the most-specific pe — it carries the Body bytes that the
	// classifier substring-matches on. errors.As will walk the Unwrap
	// chain (including Unwrap() []error) so a pe wrapped inside a
	// FailoverError wrapped inside a FallbackExhaustedError is reachable.
	var pp *common.ProviderError
	if errors.As(err, &pp) {
		// Translate the provider-side ProviderError into the agent-side
		// ProviderError. The two types share the Status field shape, but
		// the field names differ — keep an explicit copy so the agent
		// package owns the wire-shape seam. The captured request id rides
		// the provider-side error (§7.2); identity of the attempt is read
		// off the FailoverError when the same chain also carries one.
		out := &ProviderError{
			Status:    pp.Status,
			Body:      pp.Body,
			Err:       pp,
			RequestID: pp.RequestID,
			Host:      common.FailureHost(err),

			RetryAfterSeconds: pp.RetryAfterSeconds,
		}
		var fe *providers.FailoverError
		if errors.As(err, &fe) {
			out.Provider = fe.Provider
			out.Model = fe.Model
		}
		return out
	}
	// Fallthrough: a FailoverError without an inner pe (timeout, context
	// canceled). Body stays empty; classifier falls back to Err.
	var fe *providers.FailoverError
	if errors.As(err, &fe) {
		return ProviderErrorFromFailover(fe)
	}
	return nil
}
