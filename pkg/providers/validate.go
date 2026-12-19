// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers/bedrock"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

// URLChecker is the SSRF guard interface. The gateway passes its *security.SSRFChecker;
// the CLI (and the gateway when SSRF is globally disabled) passes a NoopChecker — an
// explicit, greppable "no SSRF guard" decision rather than a nil that could equally
// mean "I forgot". *security.SSRFChecker already satisfies this interface.
//
// Callers MUST pass a non-nil URLChecker. The package still tolerates nil defensively,
// but NoopChecker is the supported way to express "no guard".
type URLChecker interface {
	CheckURL(ctx context.Context, rawURL string) error
	// SafeClient returns an *http.Client the caller may mutate (e.g. set Timeout);
	// implementations MUST return a fresh client per call so that mutation is race-free.
	SafeClient() *http.Client
}

// NoopChecker is a URLChecker that performs no SSRF check and returns a plain client.
// Use it on the CLI/operator-run path (no localhost-pivot threat) instead of a nil
// interface — this makes "SSRF disabled" an explicit, type-safe choice and removes the
// typed-nil footgun (a non-nil interface wrapping a nil *security.SSRFChecker pointer).
type NoopChecker struct{}

// CheckURL always permits the URL (no SSRF guard).
func (NoopChecker) CheckURL(context.Context, string) error { return nil }

// SafeClient returns a fresh default client the caller may mutate.
func (NoopChecker) SafeClient() *http.Client { return &http.Client{} }

// Outcome is the classified result of a key-validation probe.
// String values are the wire enum — must match contracts/components/schemas/ProviderValidation.yaml.
type Outcome string

const (
	// OutcomeValid means the key authenticated successfully.
	OutcomeValid Outcome = "valid"
	// OutcomeInvalidKey means the provider confirmed the key is wrong/revoked. This is the
	// only outcome that blocks; all others proceed with a warning.
	OutcomeInvalidKey Outcome = "invalid_key"
	// OutcomeNoCredit means the key works but the account has no credit/quota.
	OutcomeNoCredit Outcome = "no_credit"
	// OutcomeUnreachable means the provider could not be reached (transport error, 5xx,
	// pre-auth 429, 404) — transient; proceed with a warning.
	OutcomeUnreachable Outcome = "unreachable"
	// OutcomeRestricted means the key works but access is regionally or model-level
	// blocked (403 without a credential marker).
	OutcomeRestricted Outcome = "restricted"
)

// ValidationResult is the classified result of ValidateKey.
//
// SEC-16: this struct deliberately carries NO `json:` tags and MUST NEVER be marshaled
// directly onto the wire — RawDetail holds the raw upstream body for debug logging only.
// Callers copy Outcome/Message into the generated wire types; RawDetail goes solely to
// slog.Debug. Do not add json tags here and do not serialize ValidationResult.
type ValidationResult struct {
	// Outcome is one of the five wire enum values.
	Outcome Outcome
	// Message is the curated FR-7 plain-English message for the user (SEC-16: never
	// contains the raw body or the API key).
	Message string
	// RawDetail is the raw upstream detail for the server debug log ONLY. Never send
	// this to the user or on the wire.
	RawDetail string
	// ProbedModel is the model the completion was actually fired against —
	// the last candidate tried, which is the one this Outcome describes.
	// Empty when no probe ran at all (empty key, or no candidate anywhere).
	// ADR-068 FR-036 surfaces it as ProbeProviderResponse.probed_model so the
	// operator can tie a green probe to the exact model they picked.
	ProbedModel string
}

// Blocks reports whether this outcome must block the flow. Derived solely from Outcome
// (only InvalidKey blocks) so the block/proceed decision has a single source of truth
// and cannot drift from Outcome.
func (r ValidationResult) Blocks() bool { return r.Outcome == OutcomeInvalidKey }

// ValidateInput carries the inputs for ValidateKey.
type ValidateInput struct {
	// ProviderID is the canonical lowercase provider id (openrouter, openai, gemini, …).
	ProviderID string
	// ProviderName is the display name for the FR-7 message (e.g. "OpenRouter").
	ProviderName string
	// BaseURL is the resolved provider api_base (SSRF-checked by the caller before
	// passing here when checker != nil).
	BaseURL string
	// APIKey is the key to validate.
	APIKey string
	// Catalog is the already-fetched model list. If empty, ValidateKey will attempt
	// to fetch it via FetchModels before picking a probe model.
	Catalog []string
	// ProbeModels, when non-empty, IS the candidate list — in order, capped
	// at maxProbeAttempts — and neither the catalog document nor a live
	// /models call is consulted to build one. The caller has already decided
	// which models this probe is about (ADR-068 FR-036: the operator's
	// verbatim pick, or the provider's Recommended-for-chat shortlist), and a
	// second opinion here would answer a question nobody asked.
	ProbeModels []string
	// Protocol is the wire protocol the row speaks — the one the chat runtime
	// dials (issue #2029). The key check probes the address that protocol
	// uses: anthropic → POST {base minus /v1}/v1/messages with x-api-key and
	// anthropic-version; bedrock → the Converse transport; anything else →
	// POST {base}/chat/completions. Empty means the catalog row's primary
	// protocol (and OpenAI-compatible for an id the catalog does not know).
	// Callers pass the requested or stored protocol of a custom row, and the
	// protocol of a catalog row saved with one of its secondary protocols —
	// together with that protocol's own base URL.
	Protocol catalog.Protocol
}

// ── Credential-marker set (R-A) ──────────────────────────────────────────────
// Narrow, explicit set that unambiguously means "the credential is wrong/revoked".
// Deliberately EXCLUDES "permission_denied" and "unauthenticated" — those mean
// region/permission blocks, not a wrong key (they live in the 403→Restricted branch).
var credentialMarkers = []errorPattern{
	substr("api_key_invalid"),
	substr("api key not valid"),
	substr("invalid api key"),
	substr("invalid_api_key"),
	substr("incorrect api key"),
	substr("incorrect_api_key"),
	substr("no auth credentials"),
	substr("invalid x-api-key"),
	substr("revoked"),
	substr("authentication_error"),
	substr("authentication fails"),
	// Google's OpenAI-compatible endpoint answers a wrong key with 400 and
	// "Please pass a valid API key" (issue #2029, captured 2026-11-30).
	substr("pass a valid api key"),
}

// ── Credit-marker set (R-A / m5) ─────────────────────────────────────────────
// Reuses error_classifier.go's billingPatterns via matchesAny, extended below.
var creditMarkersExtra = []errorPattern{
	substr("insufficient_quota"),
	substr("insufficient quota"),
	substr("insufficient credits"),
	substr("insufficient balance"),
	substr("credit balance is too low"),
	substr("exceeded your current quota"),
	substr("out of credits"),
}

// isCreditMarker returns true when msg contains a credit/billing pattern.
// Reuses billingPatterns from error_classifier.go (m5 — no second billing list).
func isCreditMarker(msg string) bool {
	return matchesAny(msg, billingPatterns) || matchesAny(msg, creditMarkersExtra)
}

// isCredentialMarker returns true when msg contains a narrow credential-invalid pattern.
func isCredentialMarker(msg string) bool {
	return matchesAny(msg, credentialMarkers)
}

// ── Body parsing ──────────────────────────────────────────────────────────────

// providerErrorObject is the OpenAI-compat `error` object. Providers vary; we
// parse defensively and never panic on malformed JSON.
type providerErrorObject struct { // not-wire-format: decodes upstream provider error body, never emitted to SPA
	Code    any    `json:"code"` // may be string or int
	Type    string `json:"type"`
	Status  any    `json:"status"` // may be string ("PERMISSION_DENIED") or int
	Message string `json:"message"`
}

// providerErrorEnvelope holds the raw `error` value, which is an object for
// most providers and a plain string for some (xAI).
type providerErrorEnvelope struct { // not-wire-format: decodes upstream provider error body, never emitted to SPA
	Error json.RawMessage `json:"error"`
}

// parseErrorBody attempts to extract (message, embeddedErrPresent, embeddedCode) from
// a JSON body. It is defensive — it never panics, and it returns ("", false, 0) on any
// parse failure or absent error key.
//
// Three envelope shapes are read (issue #2029, real bodies captured 2026-11-30):
// the OpenAI-compat `{"error":{...}}` object; the same object wrapped in a
// top-level JSON array (Google's OpenAI-compatible endpoint); and a plain-string
// `{"error":"..."}` (xAI). An unread shape used to fall through to the status
// switch, where a 400 counts as valid — so a wrong Google or xAI key passed.
//
// embeddedCode is the numeric HTTP status embedded in the body (e.g. some providers
// echo the HTTP status as error.code = 401). It is 0 when absent or non-numeric.
func parseErrorBody(body []byte) (msg string, present bool, embeddedCode int) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return "", false, 0
	}
	if trimmed[0] == '[' {
		var arr []json.RawMessage
		if err := json.Unmarshal(trimmed, &arr); err != nil || len(arr) == 0 {
			return "", false, 0
		}
		trimmed = arr[0]
	}
	var env providerErrorEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		// Non-JSON body or truncated — treat as absent error object.
		return "", false, 0
	}
	if len(env.Error) == 0 {
		return "", false, 0
	}
	var plain string
	if err := json.Unmarshal(env.Error, &plain); err == nil {
		plain = strings.TrimSpace(plain)
		return plain, plain != "", 0
	}
	var e providerErrorObject
	if err := json.Unmarshal(env.Error, &e); err != nil {
		return "", false, 0
	}
	// Determine whether an "error" key is genuinely present.
	// We check the union of non-zero fields.
	if e.Code == nil && e.Type == "" && e.Status == nil && e.Message == "" {
		return "", false, 0
	}
	// Build the consolidated message string from all available fields.
	parts := make([]string, 0, 4)
	if e.Message != "" {
		parts = append(parts, e.Message)
	}
	if e.Type != "" {
		parts = append(parts, e.Type)
	}
	// code and status: stringify whatever type they are.
	if e.Code != nil {
		parts = append(parts, fmt.Sprintf("%v", e.Code))
	}
	if e.Status != nil {
		parts = append(parts, fmt.Sprintf("%v", e.Status))
	}
	msg = strings.Join(parts, " ")

	// Attempt to extract a numeric HTTP status from error.code or error.status.
	// Some providers (e.g. older OpenAI-compat) echo the HTTP status as error.code.
	code := 0
	if e.Code != nil {
		switch v := e.Code.(type) {
		case float64:
			code = int(v)
		case string:
			code = parseDigits(v)
		}
	}
	if code == 0 && e.Status != nil {
		switch v := e.Status.(type) {
		case float64:
			c := int(v)
			if c >= 100 && c < 600 {
				code = c
			}
		}
	}
	return msg, true, code
}

// ── R-A Classifier ────────────────────────────────────────────────────────────

// classify implements the R-A precedence algorithm exactly as specified.
//
// Precedence (first match wins):
//  1. transportErr                              → Unreachable
//  2. parse body → (msg, embeddedErrPresent, embeddedCode)
//  3. status == 200:
//     if !embeddedErrPresent                   → Valid
//     else: status = embeddedCode (or 0); continue
//  4. m := lower(msg)
//     creditMarker(m)                          → NoCredit
//     credentialMarker(m)                      → InvalidKey
//  5. switch status:
//     401                                      → InvalidKey
//     402                                      → NoCredit
//     403                                      → Restricted
//     400                                      → Valid  (auth reached; request-level error)
//     404/429/5xx/0/other                      → Unreachable
//     2xx (non-200)                            → Valid
func classify(transportErr error, status int, body []byte) Outcome {
	// Step 1: transport error.
	if transportErr != nil {
		return OutcomeUnreachable
	}

	// Step 2: parse body.
	msg, embeddedErrPresent, embeddedCode := parseErrorBody(body)

	// Step 3: handle 200 first.
	if status == 200 {
		if !embeddedErrPresent {
			return OutcomeValid
		}
		// 200 with an embedded error — reclassify using the embedded code.
		// The message is already populated; replace status.
		if embeddedCode >= 100 && embeddedCode < 600 {
			status = embeddedCode
		} else {
			status = 0 // unknown — will fall to Unreachable at step 5
		}
	}

	// Step 4: message-driven classification (marker sets take priority over status).
	m := strings.ToLower(msg)
	if m != "" {
		if isCreditMarker(m) {
			return OutcomeNoCredit
		}
		if isCredentialMarker(m) {
			return OutcomeInvalidKey
		}
	}

	// Step 5: status switch.
	switch {
	case status == 401:
		return OutcomeInvalidKey
	case status == 402:
		return OutcomeNoCredit
	case status == 403:
		return OutcomeRestricted
	case status == 400:
		return OutcomeValid // auth reached; request-level error (bad model etc.) is not a key problem
	case status == 404:
		return OutcomeUnreachable // wrong base URL or missing endpoint
	case status == 429:
		return OutcomeUnreachable // pre-auth rate-limit or un-marked rate-limit
	case status >= 500:
		return OutcomeUnreachable
	case status >= 201 && status < 300:
		return OutcomeValid // non-200 2xx
	default:
		return OutcomeUnreachable // 0 (200+unrecognized-error) or anything unmapped
	}
}

// ── Probe model selection (R-E / FR-009) ─────────────────────────────────────

// nonChatSubstrings are substrings whose presence in a model name indicates it is
// NOT a chat-capable model. Matching is case-insensitive.
var nonChatSubstrings = []string{
	"embed", "whisper", "tts", "dall-e", "image", "rerank", "moderation",
}

// maxProbeAttempts bounds the fall-through when a probe model turns out not
// to exist upstream (FR-022, F-25). Three is enough to step past a couple of
// entitlement gaps in a provider's own catalog and small enough that a badly
// stale document cannot turn one key check into a burst of requests.
const maxProbeAttempts = 3

// catalogProbeModels returns the probe candidates for a CATALOG provider, in
// document order: the first `status: active`, tool-calling, text-modality
// models of that provider, capped at maxProbeAttempts (FR-022, A-20).
//
// The old per-provider slug table (`probeModelDefaults`) is gone. It was a
// hand-typed list of ten vendor model ids that went stale silently — a
// retired slug there produced a 404 that classified as *Unreachable*, i.e. a
// perfectly good key reported as "provider unreachable". The catalog knows
// which models are live, so the probe now asks it.
//
// An id the catalog does not carry returns nil: a custom or local endpoint
// has no catalog models, and its caller falls back to the live list.
func catalogProbeModels(providerID string) []string {
	row, ok := CatalogProvider(providerID)
	if !ok {
		return nil
	}
	var out []string
	for _, m := range row.Models {
		if m.Status != catalog.StatusActive || !m.ToolCall {
			continue
		}
		if !hasTextModality(m.InputModalities) {
			continue
		}
		out = append(out, m.ID)
		if len(out) == maxProbeAttempts {
			break
		}
	}
	return out
}

// hasTextModality reports whether a model accepts text input. Every valid
// catalog model does (FR-002), so this is a belt-and-braces read of the
// document rather than a filter that routinely fires.
func hasTextModality(mods []catalog.Modality) bool {
	for _, m := range mods {
		if m == catalog.ModalityText {
			return true
		}
	}
	return false
}

// chatProbeCandidates filters a LIVE model list down to plausibly chat-capable
// entries and caps it at maxProbeAttempts. It is the fallback path for rows
// with no catalog models: operator-typed custom endpoints and local runtimes,
// whose model list only exists upstream.
func chatProbeCandidates(models []string) []string {
	var out []string
	for _, m := range models {
		ml := strings.ToLower(m)
		skip := false
		for _, sub := range nonChatSubstrings {
			if strings.Contains(ml, sub) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		out = append(out, m)
		if len(out) == maxProbeAttempts {
			break
		}
	}
	return out
}

// modelNotFoundMarkers are the upstream phrasings that mean "that model id
// does not exist here" as opposed to "your key is bad" or "we are down".
// Only these justify trying the next candidate (F-25).
var modelNotFoundMarkers = []string{
	"model_not_found",
	"model not found",
	"does not exist",
	"unknown model",
	"invalid model",
	"no such model",
	// A retired or end-of-life model (MiniMax 404 "no longer available",
	// NVIDIA 410 "end of life") is as missing as an unknown one (#2029).
	"no longer available",
	"end of life",
}

// isModelNotFound reports whether an upstream detail names a missing model.
func isModelNotFound(rawDetail string) bool {
	d := strings.ToLower(rawDetail)
	for _, m := range modelNotFoundMarkers {
		if strings.Contains(d, m) {
			return true
		}
	}
	return false
}

// ── model listing (moved from pkg/gateway/rest.go fetchUpstreamModels) ───────

// modelListTimeout bounds every live listing call in this file.
const modelListTimeout = 10 * time.Second

// anthropicVersionHeader is the dated Anthropic API version every Anthropic
// REST call must carry (including GET /v1/models).
const anthropicVersionHeader = "2023-06-01"

// UpstreamStatusError is returned when a provider's listing endpoint was
// reached but answered a non-2xx status. It exists so a caller can report
// the STATUS rather than a generic transport failure — ADR-067 FR-021 (X-12)
// requires the entitlement endpoint to answer
// `could not fetch upstream model list: status <n>`, which is only possible
// if the status survives the return.
type UpstreamStatusError struct {
	Status int
}

func (e *UpstreamStatusError) Error() string {
	return fmt.Sprintf("upstream models: status %d", e.Status)
}

// ListModels lists the model ids a provider's live listing endpoint reports,
// dispatching on the catalog PROTOCOL (ADR-067 FR-021):
//
//   - openai-compatible, google (and an empty protocol) → GET {base}/models
//     with a Bearer key;
//   - anthropic → GET {base}/v1/models with `x-api-key` + `anthropic-version`;
//   - ollama → GET {base without /v1}/api/tags, unauthenticated.
//
// Any other protocol (notably `cli`, which has no HTTP listing at all) is an
// error: callers decide the status code — the gateway's entitlement endpoint
// refuses those rows with 409 BEFORE reaching here.
//
// This is the only listing entry point with a protocol argument. Its two
// callers are the entitlement endpoint and the providers GET's local-endpoint
// listing; onboarding reaches the listing only through ValidateKey, whose
// live-list fallback picks between FetchModels and the Anthropic listing by
// protocol (fetchProbeModelList).
func ListModels(
	ctx context.Context,
	protocol catalog.Protocol,
	baseURL, apiKey string,
	checker URLChecker,
) ([]string, error) {
	switch protocol {
	case catalog.ProtocolOllama:
		return fetchOllamaTags(ctx, baseURL, checker)
	case catalog.ProtocolAnthropic:
		return fetchAnthropicModels(ctx, baseURL, apiKey, checker)
	case catalog.ProtocolOpenAICompatible, catalog.ProtocolGoogle, "":
		return FetchModels(ctx, baseURL, apiKey, checker)
	default:
		return nil, fmt.Errorf("model listing is not supported for protocol %q", protocol)
	}
}

// FetchModels fetches the list of available models from an OpenAI-compatible
// provider's /models endpoint. Returns model IDs sorted alphabetically, or nil on error.
// Behavior is identical to the former gateway.fetchUpstreamModels.
//
// SEC-24: when checker is non-nil the request is made through the SSRF-safe HTTP
// client. A nil checker uses a plain client (CLI path — operator-run, accepted).
func FetchModels(ctx context.Context, baseURL, apiKey string, checker URLChecker) ([]string, error) {
	headers := map[string]string{
		"Authorization": "Bearer " + apiKey,
		"X-Api-Key":     apiKey,
	}
	// Legacy host sniff, kept for the callers that reach an Anthropic base
	// through this OpenAI-compatible entry point (onboarding, ValidateKey).
	// The protocol-dispatched path never relies on it — see
	// fetchAnthropicModels.
	if strings.Contains(baseURL, "anthropic") {
		headers["Anthropic-Version"] = anthropicVersionHeader
	}
	ids, err := fetchModelIDs(ctx, strings.TrimSuffix(baseURL, "/")+"/models", headers, checker)
	if err != nil {
		return nil, err
	}
	sort.Strings(ids)
	return ids, nil
}

// fetchAnthropicModels lists models over the Anthropic protocol: the dated
// version header is mandatory and the key travels in `x-api-key`, never as a
// Bearer token. A base that already ends in /v1 is not doubled.
func fetchAnthropicModels(ctx context.Context, baseURL, apiKey string, checker URLChecker) ([]string, error) {
	root := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(baseURL), "/"), "/v1")
	ids, err := fetchModelIDs(ctx, root+"/v1/models", map[string]string{
		"X-Api-Key":         apiKey,
		"Anthropic-Version": anthropicVersionHeader,
	}, checker)
	if err != nil {
		return nil, err
	}
	sort.Strings(ids)
	return ids, nil
}

// fetchModelIDs performs one listing GET and decodes the `{"data":[{"id"}]}`
// envelope both the OpenAI-compatible and the Anthropic listing return. A
// non-2xx comes back as *UpstreamStatusError so the caller can report the
// status verbatim.
func fetchModelIDs(
	ctx context.Context,
	url string,
	headers map[string]string,
	checker URLChecker,
) ([]string, error) {
	body, err := getUpstreamJSON(ctx, url, headers, checker)
	if err != nil {
		return nil, err
	}
	var result struct { // not-wire-format: decodes upstream provider /models API response, never emitted to SPA
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	models := make([]string, 0, len(result.Data))
	for _, m := range result.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			models = append(models, id)
		}
	}
	return models, nil
}

// fetchOllamaTags lists the models an ollama endpoint has actually pulled,
// from its native /api/tags. The catalog carries ollama's OpenAI-compatible
// base (…:11434/v1); /api/tags hangs off the root, so the /v1 suffix is
// trimmed. The endpoint is unauthenticated — no key is sent.
//
// Document order is preserved (unlike the /models paths, which sort): the
// order ollama reports is the order the operator's own machine has them.
func fetchOllamaTags(ctx context.Context, baseURL string, checker URLChecker) ([]string, error) {
	root := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(baseURL), "/"), "/v1")
	body, err := getUpstreamJSON(ctx, root+"/api/tags", nil, checker)
	if err != nil {
		return nil, err
	}
	var decoded struct { // not-wire-format: decodes ollama's /api/tags response, never emitted to the SPA
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(decoded.Models))
	for _, m := range decoded.Models {
		if name := strings.TrimSpace(m.Name); name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}

// getUpstreamJSON issues one bounded GET and returns at most 2 MB of JSON
// body. SEC-24: a non-nil checker supplies the SSRF-safe client; a nil
// checker uses a plain one (CLI path — operator-run, accepted).
func getUpstreamJSON(
	ctx context.Context,
	url string,
	headers map[string]string,
	checker URLChecker,
) ([]byte, error) {
	client := &http.Client{Timeout: modelListTimeout}
	if checker != nil {
		client = checker.SafeClient()
		client.Timeout = modelListTimeout
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, &UpstreamStatusError{Status: resp.StatusCode}
	}
	ct := resp.Header.Get("Content-Type")
	if ct != "" && !strings.Contains(ct, "application/json") {
		return nil, fmt.Errorf("upstream models: unexpected Content-Type %q", ct)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20)) // 2 MB limit
}

// ── BuildMessage (FR-7 catalog) ───────────────────────────────────────────────

// isLoopbackBaseURL reports whether baseURL's host is a loopback address —
// "localhost", 127.0.0.0/8, or "::1" — i.e. a provider that must be running
// on THIS machine (Ollama, LM Studio, LiteLLM, vLLM, …) rather than a remote
// hosted API. An unparsable baseURL is treated as non-loopback (falls back to
// the ordinary network-connectivity advice).
//
// This intentionally duplicates rather than reuses two existing loopback
// checks: pkg/sysagent/tools/mcp.go's mcpURLSchemeValid (unexported, and in a
// higher-level package — pkg/sysagent/tools imports pkg/providers, not the
// reverse, so importing it here would invert the dependency) and
// pkg/providers/catalog/locality.go's unexported isLocalHost (also
// unexported, and answers a broader question — it also treats RFC1918,
// link-local, and ULA hosts as "local", where a LAN-hosted custom endpoint
// should still get the ordinary "check your connection" advice). Both were
// checked before writing this; neither fit without either an import
// inversion or a semantics change out of scope for this fix.
func isLoopbackBaseURL(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "::1" || strings.HasPrefix(host, "127.")
}

// BuildMessage returns the curated FR-7 plain-English message for the given outcome,
// provider name, and the base URL that was probed. Valid returns "". The message
// never contains the API key or raw upstream body (SEC-16).
func BuildMessage(outcome Outcome, providerName, baseURL string) string {
	switch outcome {
	case OutcomeValid:
		return ""
	case OutcomeInvalidKey:
		return fmt.Sprintf(
			"The API key was rejected by %s. Check you copied the whole key and that it's still active in your %s account.",
			providerName,
			providerName,
		)
	case OutcomeNoCredit:
		return fmt.Sprintf(
			"Your %s key works, but the account has no credit. Add funds in your %s dashboard to use it.",
			providerName, providerName,
		)
	case OutcomeUnreachable:
		if isLoopbackBaseURL(baseURL) {
			// A loopback provider (Ollama, LM Studio, …) that can't be reached
			// almost certainly means the local server process isn't running —
			// the user's network is irrelevant, and there may be no "key" to
			// check at all for a keyless local server. Tell them what to do:
			// start it.
			return fmt.Sprintf(
				"Couldn't reach %s — the local server doesn't seem to be running. Start %s, then try again. Continuing for now; the key will be used as entered.",
				providerName, providerName,
			)
		}
		return fmt.Sprintf(
			"Couldn't reach %s to check the key — check your internet connection. Continuing for now; the key will be used as entered.",
			providerName,
		)
	case OutcomeRestricted:
		return fmt.Sprintf(
			"Your %s key works, but %s blocked this request (it may be restricted in your region, or the selected model isn't available to your account).",
			providerName,
			providerName,
		)
	default:
		return ""
	}
}

// reachedNotFoundStatuses are the answers that prove the host WAS reached but
// has no such address or model (issue #2029, fix step 3). They keep the
// `unreachable` wire outcome (a warning, the save proceeds), but the message
// must not blame the operator's internet connection or claim a local server
// is not running — it answered.
var reachedNotFoundStatuses = map[int]bool{
	http.StatusNotFound:            true,
	http.StatusMethodNotAllowed:    true,
	http.StatusGone:                true,
	http.StatusUnprocessableEntity: true,
}

// buildProbeMessage is BuildMessage for an outcome a probe produced, knowing
// the HTTP status the host answered with (0 when it never answered). An
// unreachable outcome from a host that answered 404/405/410/422 gets the
// "answered, but not found" text; every other case is BuildMessage's.
func buildProbeMessage(outcome Outcome, providerName, baseURL string, answeredStatus int) string {
	if outcome == OutcomeUnreachable && reachedNotFoundStatuses[answeredStatus] {
		return fmt.Sprintf(
			"%s answered, but the address or model was not found. Check the address and the model name. Continuing for now; the key will be used as entered.",
			providerName,
		)
	}
	return BuildMessage(outcome, providerName, baseURL)
}

// ── ValidateKey ───────────────────────────────────────────────────────────────

// ValidateKey validates a provider API key by probing a real completion endpoint.
//
// Behavior:
//   - Empty/whitespace key → InvalidKey immediately, no network call (FR-007).
//   - Non-empty key → pick a probe model (a live list if Catalog empty), send a
//     minimal completion to the address the row's protocol uses at runtime
//     (in.Protocol, else the catalog row's primary; issue #2029): anthropic →
//     POST {base minus /v1}/v1/messages, bedrock → Converse, otherwise POST
//     {BaseURL}/chat/completions; classify the response via the R-A algorithm
//     (FR-003).
//   - Only InvalidKey blocks (see ValidationResult.Blocks, derived from Outcome).
//   - Message is the curated FR-7 text (SEC-16: never the key or raw body).
//   - RawDetail holds the raw upstream snippet for server debug logging only.
func ValidateKey(ctx context.Context, in ValidateInput, checker URLChecker) ValidationResult {
	// FR-007: empty/whitespace key short-circuit — no network call.
	if strings.TrimSpace(in.APIKey) == "" {
		return ValidationResult{
			Outcome:   OutcomeInvalidKey,
			Message:   BuildMessage(OutcomeInvalidKey, in.ProviderName, in.BaseURL),
			RawDetail: "empty api key",
		}
	}

	protocol := in.Protocol
	if protocol == "" {
		if row, ok := CatalogProvider(in.ProviderID); ok {
			protocol = row.Protocol
		}
	}

	// Resolve the probe candidates. For a CATALOG provider the document is
	// the source and NO `/models` pre-fetch happens at all (FR-022) — that
	// round trip used to run on every key check and told us nothing the
	// catalog does not already know. Only a row the catalog has no models
	// for (a custom endpoint, a local runtime) falls back to the live list.
	candidates := in.ProbeModels
	if len(candidates) > maxProbeAttempts {
		candidates = candidates[:maxProbeAttempts]
	}
	if len(candidates) == 0 {
		candidates = catalogProbeModels(in.ProviderID)
	}
	// answeredStatus is a not-found style status (reachedNotFoundStatuses)
	// the live model-list fetch was ANSWERED with — 0 when the fetch failed
	// without such an answer (transport error, unreadable answer, no fetch).
	// It only shapes the early-return message below; the outcome is
	// unchanged either way.
	answeredStatus := 0
	if len(candidates) == 0 {
		live := in.Catalog
		if len(live) == 0 {
			fetched, err := fetchProbeModelList(ctx, protocol, in.BaseURL, in.APIKey, checker)
			if err != nil {
				slog.Debug("providers: FetchModels failed during ValidateKey; proceeding without model list",
					"provider", in.ProviderID, "error", err)
				// The host ANSWERING with a not-found style status proves
				// it was reached — the operator's network is fine, and a
				// loopback server that answers is running (issue #2029
				// fix row 6: a typo address must not be reported as an
				// internet problem or a stopped local server). Same set
				// and same message as the chat probe's buildProbeMessage.
				var statusErr *UpstreamStatusError
				if errors.As(err, &statusErr) {
					answeredStatus = statusErr.Status
				}
			} else {
				live = fetched
			}
		}
		candidates = chatProbeCandidates(live)
	}

	if len(candidates) == 0 {
		// No probe model anywhere. Return Unreachable (proceed with a
		// warning) rather than a false InvalidKey.
		slog.Warn("providers: no probe model available; returning Unreachable",
			"provider", in.ProviderID)
		return ValidationResult{
			Outcome:   OutcomeUnreachable,
			Message:   buildProbeMessage(OutcomeUnreachable, in.ProviderName, in.BaseURL, answeredStatus),
			RawDetail: "no chat model found in catalog",
		}
	}

	// Probe in document order, falling through to the next candidate only
	// when the upstream said the MODEL is missing — never on a credential or
	// transport answer, which is what we came to find out (F-25). Bounded by
	// maxProbeAttempts, which len(candidates) already respects.
	var ans probeAnswer
	var probedModel string
	for i, model := range candidates {
		switch protocol {
		case catalog.ProtocolBedrock:
			ans = probeBedrockCompletion(ctx, in.BaseURL, in.APIKey, model, checker)
		case catalog.ProtocolAnthropic:
			ans = probeAnthropicMessages(ctx, in.BaseURL, in.APIKey, model, checker)
		default:
			ans = probeCompletion(ctx, in.BaseURL, in.APIKey, model, checker)
		}
		probedModel = model
		if i+1 < len(candidates) && ans.outcome != OutcomeValid && isModelNotFound(ans.raw) {
			slog.Debug("providers: probe model not found upstream; trying the next candidate",
				"provider", in.ProviderID, "model", model)
			continue
		}
		break
	}

	return ValidationResult{
		Outcome:     ans.outcome,
		Message:     buildProbeMessage(ans.outcome, in.ProviderName, in.BaseURL, ans.status),
		RawDetail:   ans.raw,
		ProbedModel: probedModel,
	}
}

// fetchProbeModelList is the live-list fallback for a row the catalog has no
// models for: the Anthropic protocol lists at {root}/v1/models with its own
// headers; everything else keeps the OpenAI-compatible FetchModels.
func fetchProbeModelList(
	ctx context.Context,
	protocol catalog.Protocol,
	baseURL, apiKey string,
	checker URLChecker,
) ([]string, error) {
	if protocol == catalog.ProtocolAnthropic {
		return fetchAnthropicModels(ctx, baseURL, apiKey, checker)
	}
	return FetchModels(ctx, baseURL, apiKey, checker)
}

// probeAnswer is one probe's classified result: the outcome, the raw upstream
// detail (server debug log only, SEC-16) and the HTTP status the host
// answered with — 0 when it never answered (transport error, SSRF refusal).
type probeAnswer struct {
	outcome Outcome
	raw     string
	status  int
}

// probeBedrockCompletion validates a Bedrock API key through the same plain
// HTTPS Converse transport used at runtime. It intentionally has no AWS SDK or
// credential-chain fallback: issue #800 is API-key-only, with those other
// credential sources deferred to issue #801.
func probeBedrockCompletion(
	ctx context.Context,
	baseURL, apiKey, model string,
	checker URLChecker,
) probeAnswer {
	opts := []bedrock.Option{
		bedrock.WithBaseEndpoint(baseURL),
		bedrock.WithRequestTimeout(15 * time.Second),
	}
	if checker != nil {
		opts = append(opts, bedrock.WithHTTPClient(checker.SafeClient()))
	}
	provider, err := bedrock.NewProvider(apiKey, opts...)
	if err != nil {
		return probeAnswer{outcome: OutcomeUnreachable, raw: err.Error()}
	}
	_, err = provider.Chat(ctx, []bedrock.Message{{Role: "user", Content: "hi"}}, nil, model, map[string]any{"max_tokens": 1})
	if err == nil {
		return probeAnswer{outcome: OutcomeValid}
	}
	var httpErr *bedrock.HTTPError
	if errors.As(err, &httpErr) {
		detail := strings.TrimSpace(httpErr.Code + " " + httpErr.Message)
		return probeAnswer{
			outcome: classifyBedrockHTTPError(httpErr.StatusCode, httpErr.Code, httpErr.Message),
			raw:     fmt.Sprintf("status=%d body=%s", httpErr.StatusCode, detail),
			status:  httpErr.StatusCode,
		}
	}
	return probeAnswer{outcome: classify(err, 0, nil), raw: fmt.Sprintf("transport error: %v", err)}
}

// ── Bedrock-specific classification (orchestrator review round 2, D3) ───────
//
// AWS Bedrock answers EVERY invalid-key case with the SAME HTTP status and
// error type genuine model-access denial also uses — 403 AccessDeniedException
// — so the generic R-A classifier's status-driven fallback (classify's step
// 5: any 403 -> Restricted) is the wrong tool here: it was built for
// providers whose invalid-key case is its OWN status (401) or its own
// distinguishable body shape. Verified against real AWS via curl:
//
//	bad format:            {"Message":"Invalid API Key format: Must start with pre-defined prefix"}
//	well-formed wrong key: {"Message":"Authentication failed: Please make sure your API Key is valid."}
//	expired key:           {"Message":"Bearer Token has expired"}
//	invalid security token (commonly UnrecognizedClientException):
//	                       {"message":"The security token included in the request is invalid"}
//	genuine model-access denial (stays Restricted):
//	                       {"Message":"You don't have access to the model with the specified model ID."}
//
// Only the body Message (and, for UnrecognizedClientException, the error
// TYPE alone) distinguishes an invalid key from a genuine access
// restriction — so this classifier is message-first, falling back to the
// unmodified generic status switch (classify(nil, status, nil)) for every
// case it does not recognize as an invalid-key marker. This keeps every
// OTHER outcome (429, 5xx, model-not-found 400, a genuine restriction) byte-
// for-byte what classify() already produced.

// bedrockInvalidKeyMessageMarkers are substrings of a Bedrock error Message
// that unambiguously mean "the key itself is the problem", verified against
// the real AWS response bodies above. Deliberately narrow and message-
// content-driven, never status-driven — a genuine model-access denial is
// also a 403 AccessDeniedException and must not match any of these.
var bedrockInvalidKeyMessageMarkers = []errorPattern{
	substr("invalid api key format"),
	substr("authentication failed"),
	substr("please make sure your api key is valid"),
	substr("bearer token has expired"),
	substr("security token included in the request is invalid"),
}

// bedrockInvalidKeyErrorTypes is the closed set of AWS error TYPES
// (X-Amzn-Errortype / the body's __type, colon-suffix already stripped by
// parseHTTPError) that mean "invalid key" regardless of the message text.
// UnrecognizedClientException is AWS's own type for "the security token...
// is invalid" (coordinator's D3 note) — AccessDeniedException is NOT listed
// here because Bedrock reuses it for genuine model-access denial too; that
// type is discriminated by message content only (the markers above).
var bedrockInvalidKeyErrorTypes = map[string]bool{
	"UnrecognizedClientException": true,
}

// classifyBedrockHTTPError classifies one Bedrock Runtime HTTP error
// response into an Outcome (see this section's header comment for the
// precedence and the real-AWS bodies this was built against).
func classifyBedrockHTTPError(status int, errType, message string) Outcome {
	if bedrockInvalidKeyErrorTypes[strings.TrimSpace(errType)] {
		return OutcomeInvalidKey
	}
	if m := strings.ToLower(message); m != "" && matchesAny(m, bedrockInvalidKeyMessageMarkers) {
		return OutcomeInvalidKey
	}
	// Every other case (including a genuine model-access denial, and every
	// non-403 status) falls back to the SAME generic classification Bedrock
	// used before this fix — classify's own body parsing never understood
	// Bedrock's transport shape anyway (probeBedrockCompletion's old "Code
	// Message" plain-text detail never parsed as the JSON parseErrorBody
	// expects), so passing a nil body here changes nothing for any case
	// this function does not explicitly recognize above.
	return classify(nil, status, nil)
}

// probeCompletion fires a single minimal POST /chat/completions and classifies the result.
// rawDetail is for server debug logging only (SEC-16).
func probeCompletion(ctx context.Context, baseURL, apiKey, model string, checker URLChecker) probeAnswer {
	payload := fmt.Sprintf(
		`{"model":%q,"messages":[{"role":"user","content":"hi"}],"max_tokens":1}`,
		model,
	)
	headers := map[string]string{
		"Authorization": "Bearer " + apiKey,
		"X-Api-Key":     apiKey,
	}
	// Anthropic-compat endpoints require the version header (SEC-24 / behavior-preserving).
	if strings.Contains(baseURL, "anthropic") {
		headers["Anthropic-Version"] = anthropicVersionHeader
	}
	return postProbe(ctx, strings.TrimSuffix(baseURL, "/")+"/chat/completions", headers, payload, checker)
}

// probeAnthropicMessages fires a single minimal Anthropic Messages request —
// the address and headers the chat runtime's Anthropic provider uses (issue
// #2029): POST {base minus a trailing /v1}/v1/messages, the key in x-api-key,
// the dated anthropic-version header, and no Bearer token. A base that already
// ends in /v1 (MiniMax's …/anthropic/v1) is not doubled.
func probeAnthropicMessages(ctx context.Context, baseURL, apiKey, model string, checker URLChecker) probeAnswer {
	root := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(baseURL), "/"), "/v1")
	payload := fmt.Sprintf(
		`{"model":%q,"max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`,
		model,
	)
	return postProbe(ctx, root+"/v1/messages", map[string]string{
		"X-Api-Key":         apiKey,
		"Anthropic-Version": anthropicVersionHeader,
	}, payload, checker)
}

// probeAddressPattern is postProbe's first-line bound on the probe address:
// an absolute http or https address whose authority names a host and carries
// no userinfo (no `@` before the path), with no control characters anywhere.
// The address is assembled from an operator-supplied base URL, so the host
// itself is the operator's choice — any host passes; the SSRF control is the
// checker's SafeClient, not this bound. A refusal here happens before any
// request is built; validateProbeURL behind it stays the precise authority
// that names the exact reason (url.Parse) for the shapes the pattern lets
// through.
var probeAddressPattern = regexp.MustCompile(
	`^(?i:https?)://[^/?#@\x00-\x1f\x7f]+(?:[/?#][^\x00-\x1f\x7f]*)?$`,
)

// errProbeAddressOutsideBounds is the fixed-text refusal for an address
// outside probeAddressPattern's bounds. It carries no operator-supplied
// value (the address is never logged — see probeConstructionFailed).
var errProbeAddressOutsideBounds = errors.New("probe address is not an absolute http or https url")

// validateProbeURL bounds a probe address before anything is built or sent
// from it. postProbe consults probeAddressPattern first; this parse is the
// precise authority behind it: the address may only be http or https, must
// name a host, must not carry userinfo, and must not contain control
// characters (a newline in the address would otherwise ride the request
// line, and non-http schemes were never dispatchable anyway). A refusal is
// a request-construction failure, not a transport answer.
func validateProbeURL(rawURL string) error {
	if strings.IndexFunc(rawURL, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return errors.New("probe url contains control characters")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("probe url does not parse: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("probe url scheme %q is not http or https", parsed.Scheme)
	}
	if parsed.Host == "" {
		return errors.New("probe url has no host")
	}
	if parsed.User != nil {
		return errors.New("probe url must not carry userinfo")
	}
	return nil
}

// probeConstructionFailed is the one answer both a refused probe address and
// a request-construction error return: unreachable, with the detail for
// server debug only (SEC-16), and a fixed-text warning that carries no
// operator-supplied value.
func probeConstructionFailed(err error) probeAnswer {
	// Neither the address nor the parser's error text is logged: both carry the
	// operator-supplied string (CodeQL go/log-injection). The detail stays in
	// the answer's raw field for the server-side debug path.
	slog.Warn("providers: probe request construction failed")
	return probeAnswer{outcome: OutcomeUnreachable, raw: fmt.Sprintf("request construction: %v", err)}
}

// postProbe sends one bounded JSON POST and classifies the answer via the R-A
// algorithm. rawDetail is for server debug logging only (SEC-16).
func postProbe(
	ctx context.Context,
	url string,
	headers map[string]string,
	payload string,
	checker URLChecker,
) probeAnswer {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	if !probeAddressPattern.MatchString(url) {
		return probeConstructionFailed(errProbeAddressOutsideBounds)
	}
	if err := validateProbeURL(url); err != nil {
		return probeConstructionFailed(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(payload))
	if err != nil {
		return probeConstructionFailed(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 15 * time.Second}
	if checker != nil {
		client = checker.SafeClient()
		client.Timeout = 15 * time.Second
	}

	resp, err := client.Do(req)
	if err != nil {
		// Transport / timeout / SSRF-block.
		return probeAnswer{outcome: classify(err, 0, nil), raw: fmt.Sprintf("transport error: %v", err)}
	}
	defer resp.Body.Close()

	// Read a limited body for classification; cap at 4 KB.
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if readErr != nil {
		// A mid-stream read failure can leave body empty; surface it for debugging an
		// odd misclassification. classify still defaults safely (empty body → status-only).
		slog.Debug("providers: probe body read error", "status", resp.StatusCode, "error", readErr)
	}

	// raw is for the server debug log only — the caller must NOT send this to the user.
	return probeAnswer{
		outcome: classify(nil, resp.StatusCode, body),
		raw:     fmt.Sprintf("status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body))),
		status:  resp.StatusCode,
	}
}

// DefaultProbeModel returns the first catalog model a provider offers that is
// active, tool-calling and text-capable — the same rule the key-validation
// probe uses (FR-022, A-20), exported for the CLI onboarding wizard, which
// needs a concrete model id to write into the config it creates (A-21).
//
// Empty when the id is not a catalog provider or the row lists no such model;
// the caller then asks the operator.
func DefaultProbeModel(providerID string) string {
	c := catalogProbeModels(providerID)
	if len(c) == 0 {
		return ""
	}
	return c[0]
}
