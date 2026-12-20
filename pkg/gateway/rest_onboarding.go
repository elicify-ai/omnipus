// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	providercommon "github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/security"
)

// onboardingOwnerRequiredMsg is the 401 for an unauthenticated
// POST /onboarding/complete.
//
// Onboarding runs AFTER sign-in (ADR-0008 rulings 1 and 2, spec §0.4
// FR-OB-060): the omnipus.ai account IS the login, so by the time this route
// runs the caller already holds the session the platform issued. There is no
// pre-auth window on this route any more, and nothing here mints authority —
// which is why the refusal is a plain 401 rather than the 409 the pre-auth
// window gate returns on the routes that still have one.
const onboardingOwnerRequiredMsg = "authentication required"

// onboardingAdminRefusedMsg is the 400 for a local-mode `admin` block
// submitted in platform mode. The caller already holds the session the
// platform issued (ADR-0008 rulings 1 and 2); accepting the block and
// silently ignoring it would leave a client believing it created a password
// that does not exist.
const onboardingAdminRefusedMsg = "admin is not accepted on this edition"

// The five symbols below are LOCAL-MODE ONLY (ADR-0010 WP5): restored
// verbatim from upstream (merge base 184d7247) for the auth mode where this
// route mints the instance's FIRST account, exactly as upstream's does. In
// platform mode the account already exists — the omnipus.ai sign-in created
// it — and none of this runs; see validateAdminForMode and
// writeLocalAdminUser below for the mode dispatch.
var usernameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,62}$`)

const usernameInvalidMsg = `username must start with an alphanumeric and contain only letters, digits, dots, dashes, and underscores (length 2-63)`

// reservedUsernames blocks registration of usernames that collide with a
// synthetic auth principal the gateway constructs internally rather than
// reading from a Gateway.Users row. "cli" is the identity checkBearerAuth /
// authenticateWS / withOptionalAuth synthesize for a caller presenting the
// machine-only Gateway.CLIToken (see GatewayConfig.CLIToken and
// CLITokenContextKey doc comments). If a human were allowed to register as
// "cli", their real Gateway.Users row would share a username with that
// synthetic identity, and a username-keyed lookup elsewhere could silently
// match the wrong account.
//
// "admin" and "system" are deliberately NOT reserved here despite being
// leftover principal names from the pre-single-user RBAC model: unlike
// "cli", nothing in this codebase synthesizes a UserConfig{Username:"admin"}
// or "system" identity, so there is no collision hazard to guard against —
// and "admin" is in practice the single most common username a solo
// operator picks for their own account.
var reservedUsernames = map[string]struct{}{
	"cli": {},
}

// reservedUsernameMsg is returned when an otherwise-valid username collides
// with a name reservedUsernames blocks.
const reservedUsernameMsg = "this username is reserved and cannot be registered"

// issueSessionCookieFn is FR-011's session-cookie issuer, indirected through a
// package-level var (matching middleware.IssueSessionCookie's signature) so
// tests can force a failure (e.g. simulating a disk fault mid-onboarding)
// without needing real filesystem fault injection between the two
// safeUpdateConfigJSON calls in HandleCompleteOnboarding. Production always
// resolves to middleware.IssueSessionCookie.
var issueSessionCookieFn func(
	w http.ResponseWriter, r *http.Request, username string,
	mutate func(func(map[string]any) error) error,
) (string, error) // nil in production: the sign-in joins the browser sign-in set (#1096 FR-087)

// errOnboardingUsernameTaken is the sentinel the config mutation returns when
// the requested admin username already exists in gateway.users. See
// onboardingWindowGate for why this is defence in depth rather than the
// primary control.
var errOnboardingUsernameTaken = errors.New("onboarding: username already exists")

// onboardingAuthMethodErrMsg is the 400 for a missing or unrecognized
// provider.auth_method discriminator.
const onboardingAuthMethodErrMsg = "provider.auth_method is required and must be one of api_key, sign_in"

// onboardingSignInUnsupportedMsg is the 400 for a `sign_in` completion naming
// a provider whose catalog row does not declare `sign_in` in auth_methods —
// the rule OnboardingProviderSignIn.yaml states for its `id`.
const onboardingSignInUnsupportedMsg = "provider does not support sign-in"

// onboardingSignInModelRequiredMsg is the 400 for a `sign_in` completion that
// names no model on a row the catalog has no Recommended-for-chat model for.
// Guessing a vendor default the way the api_key branch does would write a pair
// GetModelConfig cannot resolve (FR-020: the pair is written once, exactly).
const onboardingSignInModelRequiredMsg = "provider.model is required for this provider"

// onboardingProviderChoice is the decode-time normalization of the two
// OnboardingCompleteRequest.provider variants (OnboardingProviderApiKey |
// OnboardingProviderSignIn), so the handler below asks "which auth method"
// once instead of carrying two parallel shapes through 200 lines.
//
// It is NOT a wire type: it is never serialized, never crosses the gateway
// boundary, and carries no json tags. The strict decode that produces it
// happens into the GENERATED variant structs (Constraint #8).
type onboardingProviderChoice struct {
	// AuthMethod is a config.AuthMethod* constant, never the raw wire literal.
	AuthMethod string
	ID         string
	// APIKey is empty on the sign_in variant, which has no such property.
	APIKey   string
	Model    string
	Endpoint string
	// ReasoningEffort is the effort for the chosen model (FR-067), stored
	// on agents.defaults.default_model in the completion's single write,
	// never on the provider row. "" = absent key (Provider default).
	ReasoningEffort string
	// Region is issue #800's own field (Bedrock region contract): the
	// selected region for a provider whose catalog entry carries `regions`
	// (catalog.Provider.Regions). Only the api_key variant carries it on
	// the wire — Bedrock is api_key-only (ADR-053).
	Region string
	// Protocol is the api_key variant's optional `protocol` (#1700): present
	// only when the wizard's Custom endpoint form names an endpoint the
	// catalog does not carry. Trimmed at decode, like Endpoint.
	Protocol string
	// Custom is set by decodeAndValidate, never by the decode: true when the
	// id is not a catalog id and the request took the custom path (design
	// §2.4), so the key check and the persisted row treat it as a custom row.
	Custom bool
	// Preferences is step 1's name/tone/detail (FR-OB-010..-018), carried in
	// the same request because onboarding has no per-step persistence.
	// Optional (WP5, ADR-0010): a body may omit it entirely, in which case
	// HasPreferences is false and no USER.md write is attempted.
	Preferences    gen.OnboardingPreferences
	HasPreferences bool
}

// decodeOnboardingCompleteBody reads the POST /onboarding/complete body,
// peeks provider.auth_method, and strictly decodes the provider member into
// the NAMED generated variant the discriminator selects — never through the
// union wrapper's As*() accessors (the ADR-034 pattern createAgent uses).
// It returns only the normalized provider choice: the wrapper carries nothing
// else the handler reads, because the `admin` block that was its other member
// went with the local credential (ADR-0008 ruling 2). The wrapper is still
// decoded — strictly — because that decode is what REJECTS a body still
// sending `admin`, and an out-of-date client must fail loudly rather than have
// the credentials it sent silently ignored while onboarding succeeds.
//
// Behaviour for api_key bodies is byte-for-byte the pre-ADR-068 one apart
// from the now-required auth_method field: the same 1 MB limit, the same
// "request body is required" / "invalid JSON body" messages, and schema
// validation only when validateEnabled.
//
// The strict decode is what enforces the two variants' disjointness
// unconditionally, independent of ValidateInbound: `api_key` is not a
// property of OnboardingProviderSignIn, so a sign-in body carrying one is a
// 400 naming the field and the schema it violated.
func decodeOnboardingCompleteBody(
	w http.ResponseWriter, r *http.Request, validateEnabled bool,
) (gen.OnboardingCompleteRequest, onboardingProviderChoice, bool) {
	var body gen.OnboardingCompleteRequest
	var choice onboardingProviderChoice

	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "could not read request body")
		return body, choice, false
	}
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		jsonErr(w, http.StatusBadRequest, "request body is required")
		return body, choice, false
	}
	// Effort values (null, type, length) are refused before anything of the
	// completion commits, in both validation modes (FR-067, S-94).
	if refuseInvalidEffortBody(w, raw) {
		return body, choice, false
	}

	var peek struct { // not-wire-format: decode-only local peek at the discriminator and the raw provider member, never serialized
		Provider struct {
			AuthMethod *string `json:"auth_method"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(raw, &peek); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		return body, choice, false
	}
	if peek.Provider.AuthMethod == nil {
		jsonErr(w, http.StatusBadRequest, onboardingAuthMethodErrMsg)
		return body, choice, false
	}
	switch *peek.Provider.AuthMethod {
	case string(gen.OnboardingProviderApiKeyAuthMethodApiKey):
		choice.AuthMethod = config.AuthMethodAPIKey
	case string(gen.OnboardingProviderSignInAuthMethodSignIn):
		choice.AuthMethod = config.AuthMethodSignIn
	default:
		jsonErr(w, http.StatusBadRequest, onboardingAuthMethodErrMsg)
		return body, choice, false
	}

	if validateEnabled {
		// The wrapper twin (inboundschemas/OnboardingCompleteRequest.yaml)
		// carries the same oneOf, so one validation covers admin AND the
		// chosen variant (additionalProperties: false on each).
		if errMsg, serverErr := validateBodyAgainstSchema("OnboardingCompleteRequest", raw); errMsg != "" {
			if serverErr {
				jsonErr(w, http.StatusInternalServerError, "inbound schema unavailable")
			} else {
				jsonErr(w, http.StatusBadRequest,
					fmt.Sprintf("request body does not match schema %s: %s", "OnboardingCompleteRequest", errMsg))
			}
			return body, choice, false
		}
	}

	// Strict decode of the WRAPPER, not only of the provider member below: a
	// top-level field OnboardingCompleteRequest does not carry is a 400
	// unconditionally, independent of ValidateInbound. `admin` and
	// `preferences` are both legitimate top-level fields now (WP5, ADR-0010:
	// `admin` is required in local mode, refused in platform mode — see
	// validateAdminForMode, which runs AFTER this decode; `preferences` is
	// optional in both).
	wrapperDec := json.NewDecoder(bytes.NewReader(raw))
	wrapperDec.DisallowUnknownFields()
	if err := wrapperDec.Decode(&body); err != nil {
		if strings.Contains(err.Error(), "unknown field") {
			jsonErr(w, http.StatusBadRequest, fmt.Sprintf(
				"field not allowed on the onboarding completion body: %v — "+
					"see the OnboardingCompleteRequest schema", err))
			return body, choice, false
		}
		jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		return body, choice, false
	}

	// preferences is OPTIONAL (WP5): a body may omit it entirely. When
	// present, the tone/detail enums are enforced HERE, unconditionally —
	// not only by the inbound schema above, which runs only when
	// ValidateInbound is on and that setting defaults to FALSE.
	// encoding/json decodes any string into the generated enum types, and
	// these two values end up in USER.md, which is concatenated into every
	// agent's prompt. An unchecked value is a prompt-injection channel, so
	// an out-of-enum tone or detail is a 400 in every configuration, exactly
	// like the strict decodes either side of it.
	if body.Preferences != nil {
		choice.HasPreferences = true
		choice.Preferences = *body.Preferences
		if msg, field, prefsOK := validateOnboardingPreferences(*body.Preferences); !prefsOK {
			jsonErrField(w, http.StatusBadRequest, msg, field)
			return body, choice, false
		}
	}

	var providerRaw struct { // not-wire-format: decode-only local carrier for the raw provider member
		Provider json.RawMessage `json:"provider"`
	}
	if err := json.Unmarshal(raw, &providerRaw); err != nil || len(providerRaw.Provider) == 0 {
		jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		return body, choice, false
	}

	// Strict decode of the provider member into the named variant: a field
	// the chosen variant does not carry is rejected 400 unconditionally,
	// independent of ValidateInbound (ADR-034 decodeAgentCreateVariant rule).
	dec := json.NewDecoder(bytes.NewReader(providerRaw.Provider))
	dec.DisallowUnknownFields()
	schemaName := "OnboardingProviderApiKey"
	if choice.AuthMethod == config.AuthMethodSignIn {
		schemaName = "OnboardingProviderSignIn"
	}
	decodeFailed := func(err error) bool {
		if err == nil {
			return false
		}
		if strings.Contains(err.Error(), "unknown field") {
			jsonErr(w, http.StatusBadRequest, fmt.Sprintf(
				"field not allowed on provider auth_method %q: %v — see the %s schema",
				*peek.Provider.AuthMethod, err, schemaName))
		} else {
			jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		}
		return true
	}

	if choice.AuthMethod == config.AuthMethodSignIn {
		var variant gen.OnboardingProviderSignIn
		if decodeFailed(dec.Decode(&variant)) {
			return body, choice, false
		}
		choice.ID = variant.Id
		if variant.Model != nil {
			choice.Model = *variant.Model
		}
		if variant.Endpoint != nil {
			choice.Endpoint = *variant.Endpoint
		}
		if variant.ReasoningEffort != nil {
			choice.ReasoningEffort = *variant.ReasoningEffort
		}
		return body, choice, true
	}

	var variant gen.OnboardingProviderApiKey
	if decodeFailed(dec.Decode(&variant)) {
		return body, choice, false
	}
	choice.ID = variant.Id
	choice.APIKey = variant.ApiKey
	if variant.Model != nil {
		choice.Model = *variant.Model
	}
	if variant.ReasoningEffort != nil {
		choice.ReasoningEffort = *variant.ReasoningEffort
	}
	if variant.Endpoint != nil {
		choice.Endpoint = strings.TrimSpace(*variant.Endpoint)
	}
	if variant.Protocol != nil {
		choice.Protocol = strings.TrimSpace(string(*variant.Protocol))
	}
	if variant.Region != nil {
		choice.Region = *variant.Region
	}
	return body, choice, true
}

// onboardingClosedMsg is the refusal body POST /onboarding/complete emits
// when the route will not proceed.
//
// The message is deliberately ONE string across every reason, in both modes
// (anti-oracle: see probeWindowClosedMsg below for the same reasoning). In
// platform mode the route runs behind a session (ADR-0008 ruling 2), so the
// one conflict a signed-in caller can genuinely hit is an instance that is
// already set up. In local mode (WP5, ADR-0010) the pre-auth window gate is
// restored, upstream's shape: an anonymous caller can also hit this for
// "onboarding state unknown" or "an authentication authority already
// exists" — see onboardingWindowGate / preAuthOnboardingWindowGate.
const onboardingClosedMsg = "onboarding already complete"

// onboardingCatalogEndpointRefusedMsg is the 400 for an endpoint override on
// a catalog provider id on the hosted edition (see
// common.CatalogBaseOverrideRefused).
const onboardingCatalogEndpointRefusedMsg = "This provider's address can't be changed. " +
	"Leave the address empty to use the provider's own."

// Refusals of the custom-endpoint path of POST /onboarding/complete (#1700,
// design §2.5). The wizard shows them after "Could not complete setup: ".
const (
	// onboardingListedNameMsgFmt (M1) takes the id twice.
	onboardingListedNameMsgFmt = `"%s" is the name of a listed provider. ` +
		`Choose a different name for your custom endpoint, for example "my-%s".`
	onboardingCustomIDShapeMsg          = `Choose a custom endpoint name of up to 64 characters, without "/", "\" or "..".`
	onboardingCustomBadProtocolMsg      = `The protocol must be "openai-compatible" or "anthropic".`
	onboardingCustomEndpointRequiredMsg = "Enter the base URL of your custom endpoint, " +
		"for example https://llm.example.com/v1."
	onboardingCustomProtocolRequiredMsg = `Choose the protocol your custom endpoint uses: ` +
		`"openai-compatible" or "anthropic".`
	onboardingCustomRegionRefusedMsg = "A region can't be set for a custom endpoint. Remove the region and try again."
	onboardingCustomModelRequiredMsg = "Enter the model name your custom endpoint should use."
	// onboardingCustomEndpointBlockedMsg (M8) is identical to the hosted
	// fork's providerEndpointBlockedMsg, so the two code bases converge.
	onboardingCustomEndpointBlockedMsg = "The provider address points at an internal network, " +
		"which is not reachable from here. Use the provider's public address."
)

// probeWindowClosedMsg is POST /onboarding/probe-provider's refusal body. It
// is the message that route already returned for "onboarding complete", now
// used for EVERY closed-window reason for the same anti-oracle reason
// onboardingClosedMsg is (see above): a caller who reaches a closed window
// learns only that the window is closed and what to use instead, never which
// of the four signals closed it.
const probeWindowClosedMsg = "onboarding already complete — " +
	"use PUT /api/v1/providers/{id} and GET /api/v1/providers to add providers"

// Route labels for the audit record written by preAuthOnboardingWindowGate.
// They are the wire paths, so a forensic reader never has to map a Go symbol
// back to an endpoint.
const (
	onboardingCompleteRoute = "/api/v1/onboarding/complete"
	onboardingProbeRoute    = "/api/v1/onboarding/probe-provider"
)

// onboardingWindowGate and preAuthOnboardingWindowGate below are LOCAL-MODE
// ONLY (ADR-0010 WP5): restored verbatim from upstream (merge base
// 184d7247) for the mode where /onboarding/complete mints the instance's
// FIRST authentication authority, exactly as upstream's route does. In
// platform mode a session already exists before this route ever runs
// (ADR-0008), so onboardingSetupWindowGate below is the one that applies —
// see onboardingProbeGateForMode and resolveAuthorityOrOwner for the mode
// dispatch.

// onboardingWindowGate is the authority gate for POST /onboarding/complete
// in local mode. It writes the refusal response and returns false when the
// request must not proceed.
//
// THE DEFECT THIS CLOSES. Until this gate existed, the endpoint gated on the
// onboarding flag ALONE — `onboardingMgr.ReserveComplete()` and nothing else.
// That made it the only pre-auth route that never asked whether an
// authentication authority was already present, which is precisely backwards:
// it is the one route that MINTS authority. Reproduced live on a real binary:
// with a legitimate admin already in config.json and system/state.json's
// onboarding.completed forced back to false, an anonymous POST returned 200,
// appended a second admin to gateway.users and handed the caller its bearer
// token — while every ordinary route on the same instance correctly 401'd.
//
// The divergent state is not theoretical. onboarding.NewManager keeps the
// zero value (OnboardingComplete=false, i.e. "fresh install") on ANY load
// failure — an unparseable state.json is renamed aside and reset. A partial
// write, a disk error, a botched chmod or a restored backup therefore returns
// the flag to false while config.json still holds every user. ADR-068 FR-050
// already hardened the five sign-in routes against exactly this by making
// their gate fail CLOSED; this route never received that treatment.
//
// The fix reuses that same gate rather than writing a parallel check, so
// "the pre-auth window is open" has exactly ONE definition in this codebase
// (preAuthOnboardingWindowOpen, rest_auth.go). Its three signals all apply
// here unchanged:
//
//  1. onboardingStateUnknown — an existing but unreadable/unparseable
//     state.json is "unknown", never "fresh install". This route fails closed
//     on unknown, and that is deliberate: an unreadable state.json is
//     indistinguishable from the attack above, and refusing is recoverable
//     while minting an admin is not. It also cannot break a genuine first
//     run, because a MISSING state.json (what a first launch actually looks
//     like) is not "unknown". The degradation is bounded and self-healing:
//     the manager has already renamed the corrupt file aside, so the next
//     restart sees a missing file and onboarding proceeds normally.
//  2. The onboarding manager must not report completion.
//  3. The instance must have no authentication authority — no configured
//     user and no OMNIPUS_BEARER_TOKEN. This is the signal a corrupt
//     state.json cannot erase, because it lives in config.json and the
//     environment.
//
// Status code: 409, not 401. 401 invites the caller to retry with
// credentials, and no credential makes minting a second admin through the
// first-run wizard legal — an authenticated admin gets the same refusal, and
// this is a state conflict rather than a failed authentication challenge.
// 409 is also already what this endpoint returns for "already complete" and
// already declared in contracts/openapi.yaml, so the refusal needs no new
// wire vocabulary. (A 401 would additionally be read by the SPA as session
// expiry and force a logout — see rest_providers_catalog_test.go.)
func (a *restAPI) onboardingWindowGate(w http.ResponseWriter, r *http.Request) bool {
	return a.preAuthOnboardingWindowGate(w, r, onboardingCompleteRoute, onboardingClosedMsg)
}

// preAuthOnboardingWindowGate is the shared body of every ADR-068 FR-050
// pre-auth window gate on an /onboarding/* route: the decision, the refusal
// status, the server log and the SEC-15 audit record, parameterised only by
// which route is being refused and what the caller is told.
//
// It exists so onboarding/complete and onboarding/probe-provider cannot drift
// apart, and — more importantly — so neither of them grows a second opinion
// about what "the pre-auth window is open" means. The decision itself is
// always preAuthOnboardingWindowOpen (rest_auth.go); this function never
// re-derives it.
//
// Callers MUST invoke this before reading the request body: an
// unauthenticated body is attacker-controlled input and must not be parsed
// ahead of the authorization decision.
func (a *restAPI) preAuthOnboardingWindowGate(
	w http.ResponseWriter, r *http.Request, route, refusalMsg string,
) bool {
	sourceIP := a.clientIPWithLiveFallback(r)
	// A config we cannot read cannot tell us whether users exist, and
	// hasAuthenticationAuthority reports a nil snapshot as "no authority" —
	// which would OPEN the window, including on the one route that mints
	// authority. Same reasoning as the unknown-state signal: an unreadable
	// config is indistinguishable from an instance full of accounts. Refuse.
	if a.requestConfigSnapshot(r) == nil {
		slog.Warn("onboarding: refused — no readable config to judge the request against",
			"route", route, "source_ip", sourceIP)
		jsonErr(w, http.StatusConflict, refusalMsg)
		return false
	}
	if a.preAuthOnboardingWindowOpen(r) {
		return true
	}
	reason := a.onboardingClosedReason(r)
	slog.Warn("onboarding: refused — the pre-auth onboarding window is closed",
		"route", route, "reason", reason, "source_ip", sourceIP)
	if a.auditor != nil {
		// No request field is recorded: the gate runs before the body is
		// read, on purpose (see HandleCompleteOnboarding phase 0). What
		// matters forensically is that a request reached a closed window, on
		// which route, when, and from where.
		if err := a.auditor.Log(&audit.Entry{
			Event:    audit.EventOnboardingRefused,
			Decision: audit.DecisionDeny,
			Details: map[string]any{
				"reason":    reason,
				"source_ip": sourceIP,
				"route":     route,
			},
			PolicyRule: route + " requires an open pre-auth window " +
				"(readable config, readable onboarding state, onboarding not complete, " +
				"and no existing authentication authority)",
		}); err != nil {
			slog.Warn("audit write failed", "event", audit.EventOnboardingRefused, "error", err)
		}
	}
	jsonErr(w, http.StatusConflict, refusalMsg)
	return false
}

// onboardingClosedReason labels WHY the window is closed, for the audit log
// and the server log only. It never makes the decision — that is
// preAuthOnboardingWindowOpen's job, and duplicating it here is exactly the
// parallel-definition drift this fix set out to avoid.
func (a *restAPI) onboardingClosedReason(r *http.Request) string {
	switch {
	case a.onboardingStateUnknown:
		return "onboarding_state_unknown"
	case a.onboardingMgr != nil && a.onboardingMgr.IsComplete():
		return "onboarding_already_complete"
	case a.hasAuthenticationAuthority(r):
		return "authentication_authority_exists"
	default:
		// Unreachable while this is only called on the !open branch; a
		// non-empty label is still better than an empty audit field.
		return "window_closed"
	}
}

// onboardingSetupWindowGate protects the one /onboarding/* route that still
// runs a window check after ADR-0008 ruling 2: POST /onboarding/probe-provider,
// reached ONLY from inside the wizard, by a caller the route's withAuth
// wrapper has already authenticated. It is not reachable anonymously, and
// nothing below assumes otherwise — see "Authentication itself" at the end of
// this comment.
//
// THE DEFECT THIS CLOSES, because it made onboarding impossible to finish.
// Before ADR-0008, this route carried the now-deleted preAuthOnboardingWindowGate
// (the ADR-068 FR-050 pre-auth gate that used to guard every /onboarding/*
// route), one of whose three signals was hasAuthenticationAuthority — "a
// configured user exists". Under ADR-0008 the wizard is only ever reached by
// a SIGNED-IN user, and signing in creates exactly such a user. So the
// endpoint refused the only caller it now has: step 2 could never pass its
// probe, Finish never enabled (FR-029 requires probedModel == selectedModel),
// and the wizard dead-ended on a step whose only exit is a request that
// always 409s.
//
// Why the authority signal was right for that deleted gate and wrong here.
// That gate protected /onboarding/complete, a route that used to MINT
// authority — the live-reproduced escalation in this file's history was an
// anonymous POST appending a second admin. Under ADR-0008 /complete no longer
// mints anything either (completion is authenticated and creates no local
// account), so that concern is gone for both routes. This probe in particular
// mints nothing and never did: it validates a key the caller typed, with the
// caller's own credential, and writes nothing. Its risk is being an open
// outbound-request oracle, which authentication answers directly.
//
// So this gate keeps the two signals that still mean something and drops the
// authority signal that does not:
//
//  1. onboardingStateUnknown — an existing but unparseable state.json is
//     "unknown", never "fresh install", and we refuse. Same fail-CLOSED
//     reasoning as the deleted pre-auth gate: the manager keeps the
//     fresh-install zero value on ANY load failure, so a disk error must not
//     read as "wizard open".
//  2. The onboarding manager must not report completion — after setup,
//     provider changes go through the audited PUT /providers/{id} flow
//     instead.
//
// Authentication itself is enforced by the route's withAuth wrapper, not
// here — this gate never re-derives or re-checks who the caller is.
func (a *restAPI) onboardingSetupWindowGate(
	w http.ResponseWriter, r *http.Request, route, refusalMsg string,
) bool {
	sourceIP := a.clientIPWithLiveFallback(r)
	if a.requestConfigSnapshot(r) == nil {
		slog.Warn("onboarding: refused — no readable config to judge the request against",
			"route", route, "source_ip", sourceIP)
		jsonErr(w, http.StatusConflict, refusalMsg)
		return false
	}
	switch {
	case a.onboardingStateUnknown:
		a.refuseOnboardingSetup(w, r, route, refusalMsg, "onboarding_state_unknown", sourceIP)
		return false
	case a.onboardingMgr != nil && a.onboardingMgr.IsComplete():
		a.refuseOnboardingSetup(w, r, route, refusalMsg, "onboarding_already_complete", sourceIP)
		return false
	}
	return true
}

// refuseOnboardingSetup writes the refusal and, crucially, AUDITS it.
//
// The response body deliberately says nothing about why (see
// TestProbeProvider_RefusalBodyRevealsNothing — a reason-specific body would be
// an oracle telling a caller which state this instance is in). That makes the
// audit log the only place the reason exists, and without a source IP a refused
// attempt is unattributable. SEC-15/SEC-17.
func (a *restAPI) refuseOnboardingSetup(
	w http.ResponseWriter, r *http.Request, route, refusalMsg, reason, sourceIP string,
) {
	slog.Warn("onboarding: refused — the setup window is closed",
		"route", route, "reason", reason, "source_ip", sourceIP)
	if a.auditor != nil {
		// No request field is recorded: the gate runs before the body is read,
		// on purpose. What matters forensically is that a request reached a
		// closed window, on which route, when, and from where.
		if err := a.auditor.Log(&audit.Entry{
			Event:    audit.EventOnboardingRefused,
			Decision: audit.DecisionDeny,
			Details: map[string]any{
				"reason":    reason,
				"source_ip": sourceIP,
				"route":     route,
			},
			PolicyRule: route + " requires an open setup window " +
				"(readable config, readable onboarding state, and onboarding not complete); " +
				"the caller's identity is enforced separately by withAuth",
		}); err != nil {
			slog.Warn("audit write failed", "event", audit.EventOnboardingRefused, "error", err)
		}
	}
	jsonErr(w, http.StatusConflict, refusalMsg)
}

// onboardingProbeGateForMode is POST /onboarding/probe-provider's mode
// dispatch (WP5, ADR-0010): in local mode nothing has signed in yet — the
// probe runs before the admin account this route's sibling mints exists at
// all — so upstream's pre-auth window gate applies, unchanged from before
// ADR-0008. In platform mode the caller is already signed in and the probe
// only needs to know the wizard is still open, which is
// onboardingSetupWindowGate's job, also unchanged.
func (a *restAPI) onboardingProbeGateForMode(w http.ResponseWriter, r *http.Request) bool {
	if config.EditionAuthMode() == config.AuthModeLocal {
		return a.preAuthOnboardingWindowGate(w, r, onboardingProbeRoute, probeWindowClosedMsg)
	}
	return a.onboardingSetupWindowGate(w, r, onboardingProbeRoute, probeWindowClosedMsg)
}

// restAPIHandleCompleteOnboarding carries the shared state of
// HandleCompleteOnboarding across its stages.
type restAPIHandleCompleteOnboarding struct {
	a                *restAPI
	w                http.ResponseWriter
	r                *http.Request
	owner            *config.UserConfig
	body             gen.OnboardingCompleteRequest
	commitOnboarding func() error
	committed        bool
	provider         onboardingProviderChoice
	credRefName      string
	keyWarning       string
	providerModel    string
	newProviderEntry map[string]any
	// passwordHash/token/tokenEntry are LOCAL-MODE ONLY (ADR-0010 WP5):
	// pre-computed by prepareLocalAdminCredentials for the admin account this
	// route mints in local mode. Unused, and left zero, in platform mode.
	passwordHash []byte
	token        string
	tokenEntry   []any
}

// HandleCompleteOnboarding handles POST /api/v1/onboarding/complete.
//
// Two-phase commit invariant:
//
//	Phase 1 — reservation: ReserveComplete() is called BEFORE safeUpdateConfigJSON.
//	  If onboarding is already complete (or concurrently reserved), it returns
//	  ErrAlreadyComplete and this handler responds with 409 immediately.
//	  The reservation sets an in-memory flag that blocks concurrent callers.
//
//	Phase 2 — commit: After safeUpdateConfigJSON writes config.json successfully,
//	  commit() is called to persist state.json (marking onboarding complete) and
//	  clear the reservation. If safeUpdateConfigJSON fails, ReleaseReservation()
//	  clears the flag so a retry is possible.
//
// This ordering guarantees state.json is NEVER written before config.json,
// preventing the "bricked instance" scenario where state says complete but
// config has no admin user / no provider (e.g., disk-full mid-write).
//
// Phase 0 — authority or owner, dispatched by auth mode (WP5, ADR-0010): in
// local mode nothing has signed in yet, so this is upstream's FR-050
// pre-auth window gate — the one route that MINTS authority. In platform
// mode onboarding runs AFTER sign-in (ADR-0008 rulings 1 and 2), so the
// route is registered with withAuth and the only gate here is that a
// session exists; no account is created and no credential is minted. See
// resolveAuthorityOrOwner.
func (a *restAPI) HandleCompleteOnboarding(w http.ResponseWriter, r *http.Request) {
	ro := &restAPIHandleCompleteOnboarding{a: a, w: w, r: r}

	if ro.r.Method != http.MethodPost {
		jsonErr(ro.w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// Phase 0. Deliberately BEFORE ReserveComplete and before the request
	// body is read at all — the body is caller-controlled input and must not
	// be parsed ahead of the authorization decision.
	if ro.resolveAuthorityOrOwner() {
		return
	}

	if ro.reserveCompletion() {
		return
	}
	// committed-guard: release the reservation on any early-return path so
	// callers can retry. Set committed=true only after commitOnboarding()
	// succeeds (phase-2 write) to prevent a bricked-onboarding state.
	ro.committed = false
	defer func() {
		if !ro.committed {
			ro.a.onboardingMgr.ReleaseReservation()
		}
	}()

	if ro.decodeAndValidate() {
		return
	}

	if ro.prepareProviderAndCredentials() {
		return
	}

	if ro.persistConfig() {
		return
	}

	ro.finishOnboarding()
}

// resolveAuthorityOrOwner is HandleCompleteOnboarding's phase-0 mode
// dispatch (WP5, ADR-0010). In local mode no session exists yet — this
// route is about to mint the instance's first one — so it runs upstream's
// pre-auth window gate and leaves ro.owner nil (the admin identity is not
// known until decodeAndValidate reads ro.body.Admin). In platform mode the
// caller already holds the session the platform issued; there is nothing to
// gate beyond "does that session exist".
func (ro *restAPIHandleCompleteOnboarding) resolveAuthorityOrOwner() bool {
	if config.EditionAuthMode() == config.AuthModeLocal {
		return !ro.a.onboardingWindowGate(ro.w, ro.r)
	}
	owner, ok := ro.r.Context().Value(UserContextKey{}).(*config.UserConfig)
	if !ok || owner == nil || owner.Username == "" {
		jsonErr(ro.w, http.StatusUnauthorized, onboardingOwnerRequiredMsg)
		return true
	}
	ro.owner = owner
	return false
}

// reserveCompletion reserves the onboarding completion slot before any persistent changes.
func (ro *restAPIHandleCompleteOnboarding) reserveCompletion() bool {
	// Phase 1: Reserve the completion slot BEFORE touching config.json.
	// This closes the TOCTOU window: concurrent callers racing through the
	// IsComplete() check all see "already complete" once the first caller
	// holds the reservation, without needing to wait for disk I/O.
	var reserveErr error
	ro.commitOnboarding, reserveErr = ro.a.onboardingMgr.ReserveComplete()
	if reserveErr != nil {
		if errors.Is(reserveErr, onboarding.ErrAlreadyComplete) {
			jsonErr(ro.w, http.StatusConflict, onboardingClosedMsg)
			return true
		}
		slog.Error("onboarding: reserve failed unexpectedly", "error", reserveErr)
		jsonErr(ro.w, http.StatusInternalServerError, "onboarding failed")
		return true
	}
	return false
}

// decodeAndValidate decodes the onboarding request and validates its provider fields.
func (ro *restAPIHandleCompleteOnboarding) decodeAndValidate() bool {
	// ADR-068 (T068-06): `provider` is a discriminated union on `auth_method`
	// (OnboardingProviderApiKey | OnboardingProviderSignIn). Mirror the ADR-034
	// peek-discriminator pattern of createAgent (rest.go): buffer the body,
	// peek provider.auth_method from the raw JSON, validate against the chosen
	// variant's inbound schema when ValidateInbound is on, then strictly
	// decode the provider into the NAMED variant struct — never through the
	// generated union wrapper's As*() accessors.
	validateEnabled := ro.a.agentLoop.GetConfig().Gateway.ValidateInbound
	var ok bool
	ro.body, ro.provider, ok = decodeOnboardingCompleteBody(ro.w, ro.r, validateEnabled)
	if !ok {
		return true
	}

	if ro.validateAdminForMode() {
		return true
	}

	// Validate provider.
	if ro.provider.ID == "" {
		jsonErr(ro.w, http.StatusBadRequest, "provider.id is required")
		return true
	}
	// Reserved path segments are never provider ids (ADR-068 MAJ-002).
	if isReservedProviderPathSegment(ro.provider.ID) {
		jsonErrField(ro.w, http.StatusBadRequest, fmt.Sprintf("unknown provider %q", ro.provider.ID), "id")
		return true
	}
	// Which path the id takes (#1700, design §2.2).
	//
	// Catalog ids: membership only, deliberately: FR-019's tier gate belongs
	// to the two sites the spec maps it to — PUT /providers/{id} (T067-10) and
	// the onboarding PROBE below (T067-12). This wizard step must not become
	// the third, because it would also make the "no endpoint resolved" skip
	// branch below unreachable — every supported catalog row carries a URL,
	// so the only ids that reach it are the unsupported ones. The one new
	// refusal: only the Custom endpoint form sends `protocol`, so a catalog id
	// carrying one means the user named their custom endpoint after a listed
	// provider (the "azure" trap) — say so instead of saving another row.
	//
	// Other ids: a sign-in body, or a body with neither `protocol` nor
	// `endpoint` (every client older than #1700), gets today's field-less
	// refusal, byte for byte. The message names the id the caller sent and
	// offers NO canonical alternative (ADR-067 FR-015, SC-010). Anything else
	// is a custom endpoint, admitted by the same rule the probe and PUT
	// /providers/{id} apply (ADR-067 §3.2 item 3, clarification 2026-11-08).
	switch {
	case providers.IsCatalogProvider(ro.provider.ID):
		if ro.provider.Protocol != "" {
			// The catalog lookup trims the id, so name the trimmed one.
			listed := strings.TrimSpace(ro.provider.ID)
			jsonErrField(ro.w, http.StatusBadRequest,
				fmt.Sprintf(onboardingListedNameMsgFmt, listed, listed), "id")
			return true
		}
	case ro.provider.AuthMethod == config.AuthMethodSignIn,
		ro.provider.Protocol == "" && ro.provider.Endpoint == "":
		jsonErr(ro.w, http.StatusBadRequest, fmt.Sprintf("unknown provider %q", ro.provider.ID))
		return true
	default:
		if ro.refuseCustomProvider() {
			return true
		}
		ro.provider.Custom = true
	}
	// Hosted edition: a catalog id keeps the catalog's endpoint (the PUT
	// /providers/{id} rule). An endpoint override on one is refused unless
	// the operator's SSRF allow list names its host. A custom endpoint (the
	// default branch above) is not a catalog id: it carries its own key and
	// address, and the SSRF checks on the custom path decide whether the
	// address is acceptable, exactly as PUT /providers/{id} treats a custom
	// row (isCustomRow).
	if !ro.provider.Custom && providercommon.CatalogBaseOverrideRefused(ro.provider.Endpoint) {
		jsonErrField(ro.w, http.StatusBadRequest, onboardingCatalogEndpointRefusedMsg, "endpoint")
		return true
	}
	// The two variants diverge for the first time here: the api_key variant
	// must carry a key, and the sign_in variant must name a row whose catalog
	// entry actually declares sign_in (the rule OnboardingProviderSignIn.yaml
	// states for its `id`). A row with no declared auth_methods at all is not
	// refused — that is a catalog gap, not an operator error.
	if ro.provider.AuthMethod == config.AuthMethodSignIn {
		row, known := providers.CatalogProvider(ro.provider.ID)
		if known && len(row.AuthMethods) > 0 && !rowOffersSignIn(row) {
			// Provider hotfix H1: a declared `sign_in` with no mechanism
			// (the plain `openai` row) is refused like an undeclared one,
			// pointing at the row that can sign in when there is one.
			jsonErrField(ro.w, http.StatusBadRequest, ro.a.signInRefusalMsg(ro.provider.ID), "id")
			return true
		}
	} else if ro.provider.APIKey == "" {
		jsonErr(ro.w, http.StatusBadRequest, "provider.api_key is required")
		return true
	}
	return false
}

// refuseCustomProvider runs the custom path's request checks C1-C7 (#1700,
// design §2.4) in order, writing the refusal and returning true on the first
// that fails. C8 (api_key present) is decodeAndValidate's shared check, and
// the address and key checks run later, in validateAndStoreOnboardingKey,
// after the credential store is known to be ready.
func (ro *restAPIHandleCompleteOnboarding) refuseCustomProvider() bool {
	refuse := func(msg, field string) bool {
		jsonErrField(ro.w, http.StatusBadRequest, msg, field)
		return true
	}
	// The id and model are trimmed once, here, and the trimmed values are what
	// is checked, probed and saved (review of #1700): config loading trims
	// both, so an untrimmed value would save a row that no longer loads.
	ro.provider.ID = strings.TrimSpace(ro.provider.ID)
	ro.provider.Model = strings.TrimSpace(ro.provider.Model)
	p := ro.provider
	// C1: the PUT /providers/{id} id rule — the id becomes a providers[] row
	// and a "<id>_API_KEY" credential ref, which the runtime publishes as an
	// environment variable, so it must also be free of "=". validateEntityID
	// refuses the empty (all-blank) id.
	if strings.Contains(p.ID, "=") || validateEntityID(p.ID) != nil || len(p.ID) > maxProviderIDLen {
		return refuse(onboardingCustomIDShapeMsg, "id")
	}
	// decodeAndValidate's reserved check ran on the id as sent; repeat it on
	// the trimmed id. Its catalog check needs no repeat: the catalog lookup
	// trims the id itself (exact case otherwise), so a padded catalog id never
	// reaches this path.
	if isReservedProviderPathSegment(p.ID) {
		return refuse(fmt.Sprintf("unknown provider %q", p.ID), "id")
	}
	// C2: enforced here because inbound schema validation is off by default.
	if p.Protocol != "" && !providers.IsCustomRowProtocol(p.Protocol) {
		return refuse(onboardingCustomBadProtocolMsg, "protocol")
	}
	if p.Endpoint == "" { // C3
		return refuse(onboardingCustomEndpointRequiredMsg, "endpoint")
	}
	if p.Protocol == "" { // C4
		return refuse(onboardingCustomProtocolRequiredMsg, "protocol")
	}
	// C5: the shared admission rule. C2-C4 make a refusal unreachable while a
	// catalog is loaded; it stays so the three entry points cannot drift.
	// With no catalog loaded (E7) Admit admits with custom=false; the row is
	// still saved as a custom row, since the id is not a catalog id.
	if _, admitErr := providers.Admit(p.ID, p.Endpoint, p.Protocol); admitErr != nil {
		return refuse(admitErr.Error(), "id")
	}
	if strings.TrimSpace(p.Region) != "" { // C6
		return refuse(onboardingCustomRegionRefusedMsg, "region")
	}
	// C7: without a model the completion default would write a vendor model
	// (gpt-4o) the custom endpoint may not serve.
	if p.Model == "" {
		return refuse(onboardingCustomModelRequiredMsg, "model")
	}
	return false
}

// validateAdminForMode enforces WP5's split on the `admin` block: required
// in local mode (upstream's account-creation shape, restored verbatim —
// same username pattern, reserved-name list and 8-character password
// floor), refused in platform mode (the caller already holds the session
// the platform issued — ADR-0008 ruling 2 — so a submitted credential would
// create a local password ADR-0008 deleted).
func (ro *restAPIHandleCompleteOnboarding) validateAdminForMode() bool {
	if config.EditionAuthMode() != config.AuthModeLocal {
		if ro.body.Admin != nil {
			jsonErr(ro.w, http.StatusBadRequest, onboardingAdminRefusedMsg)
			return true
		}
		return false
	}
	if ro.body.Admin == nil {
		jsonErr(ro.w, http.StatusBadRequest, "admin is required")
		return true
	}
	if ro.body.Admin.Username == "" {
		jsonErr(ro.w, http.StatusBadRequest, "admin.username is required")
		return true
	}
	if !usernameRE.MatchString(ro.body.Admin.Username) {
		jsonErr(ro.w, http.StatusBadRequest, usernameInvalidMsg)
		return true
	}
	if _, reserved := reservedUsernames[strings.ToLower(ro.body.Admin.Username)]; reserved {
		jsonErr(ro.w, http.StatusBadRequest, reservedUsernameMsg)
		return true
	}
	if ro.body.Admin.Password == "" {
		jsonErr(ro.w, http.StatusBadRequest, "admin.password is required")
		return true
	}
	if len(ro.body.Admin.Password) < 8 {
		jsonErr(ro.w, http.StatusBadRequest, "admin.password must be at least 8 characters")
		return true
	}
	return false
}

// prepareProviderAndCredentials stores provider credentials and prepares the provider record.
func (ro *restAPIHandleCompleteOnboarding) prepareProviderAndCredentials() bool {
	// ── Credential handling, per auth method ────────────────────────────────
	// api_key: probe the key and store it. sign_in: nothing to probe and
	// nothing to store — the vendor CLI's own login is the credential and
	// Omnipus only ever reads it (FR-007), so credRefName stays empty and no
	// key warning can arise.
	ro.credRefName = ""
	ro.keyWarning = ""
	if ro.provider.AuthMethod == config.AuthMethodAPIKey {
		var ok bool
		ro.credRefName, ro.keyWarning, ok = ro.a.validateAndStoreOnboardingKey(ro.w, ro.r, ro.provider)
		if !ok {
			return true
		}
	}

	// Build the provider entry as a JSON object to inject into providers array.
	// model defaults per provider when not specified in the onboarding request.
	ro.providerModel = ro.provider.Model
	if ro.providerModel == "" && ro.provider.AuthMethod == config.AuthMethodSignIn {
		// A sign-in row has no vendor api_key default to guess from — its
		// models are whatever the operator's subscription carries — so the
		// fallback is the row's own first Recommended-for-chat catalog model,
		// the SAME pick the probe would have exercised (FR-036). If the
		// catalog offers none, say so rather than write a pair
		// GetModelConfig cannot resolve.
		if row, known := providers.CatalogProvider(ro.provider.ID); known {
			if rec := recommendedProbeModels(row); len(rec) > 0 {
				ro.providerModel = rec[0]
			}
		}
		if ro.providerModel == "" {
			jsonErrField(ro.w, http.StatusBadRequest, onboardingSignInModelRequiredMsg, "model")
			return true
		}
	}
	if ro.providerModel == "" {
		switch ro.provider.ID {
		case "anthropic":
			ro.providerModel = "claude-sonnet-4-6"
		case "gemini", "google":
			ro.providerModel = "gemini-2.0-flash"
		case "openrouter":
			ro.providerModel = "openai/gpt-4o"
		default: // openai and any other provider
			ro.providerModel = "gpt-4o"
		}
	}
	// model_name is the row's user-facing display alias (deleted by ADR-067
	// T067-08); the default model itself is the (provider, model) PAIR written
	// below, never this alias. Use the actual model string so the alias matches
	// what the user picked.
	//
	// auth_method is stamped explicitly on both variants (ADR-068 FR-003):
	// the row records HOW it authenticates, so a sign-in row is never
	// mistaken for a key row whose credential went missing.
	ro.newProviderEntry = map[string]any{
		"model_name":  ro.providerModel,
		"provider":    ro.provider.ID,
		"model":       ro.providerModel,
		"auth_method": ro.provider.AuthMethod,
	}
	if ro.credRefName != "" {
		ro.newProviderEntry["api_key_ref"] = ro.credRefName
	}
	// Persist a custom endpoint as api_base when supplied (required for providers
	// with no fixed default base, e.g. azure; also a regional-host override). The
	// runtime factory reads an explicit api_base before falling back to the
	// catalog row's own base URL (ADR-067 FR-012).
	if ep := strings.TrimSpace(ro.provider.Endpoint); ep != "" {
		ro.newProviderEntry["api_base"] = ep
	}
	// A custom row (#1700) is saved in exactly the shape Settings writes and
	// the runtime factory reads: api_base, protocol and custom=true.
	if ro.provider.Custom {
		applyProviderIdentity(ro.newProviderEntry, ro.provider.Endpoint, ro.provider.Protocol, "", true)
	}
	// Issue #800 (Bedrock region contract): a per-provider-row region
	// selected during onboarding, persisted verbatim as the row's `region`.
	if region := strings.TrimSpace(ro.provider.Region); region != "" {
		ro.newProviderEntry["region"] = region
	}
	if config.EditionAuthMode() == config.AuthModeLocal {
		if ro.prepareLocalAdminCredentials() {
			return true
		}
	}
	return false
}

// prepareLocalAdminCredentials is LOCAL-MODE ONLY (ADR-0010 WP5): restored
// from upstream (merge base 184d7247). It pre-computes the bcrypt password
// hash and the bootstrap bearer token for the admin account this route
// mints, OUTSIDE the config lock — three bcrypt operations must not hold
// configMu for ~300ms.
func (ro *restAPIHandleCompleteOnboarding) prepareLocalAdminCredentials() bool {
	var err error
	ro.passwordHash, err = bcrypt.GenerateFromPassword([]byte(ro.body.Admin.Password), bcrypt.DefaultCost)
	if err != nil {
		slog.Error("onboarding: bcrypt password hash failed", "error", err)
		jsonErr(ro.w, http.StatusInternalServerError, "onboarding failed")
		return true
	}
	ro.token, err = generateUserToken(ro.body.Admin.Username)
	if err != nil {
		slog.Error("onboarding: generate token failed", "error", err)
		jsonErr(ro.w, http.StatusInternalServerError, "onboarding failed")
		return true
	}
	// SEC-1: bcrypt only the secret body so the ID-tagged token (81 bytes)
	// stays under bcrypt's 72-byte input ceiling; the issued token is stored in
	// the bearer-token SET so later logins append rather than evict.
	tokenHash, err := bcrypt.GenerateFromPassword([]byte(config.TokenSecret(ro.token)), bcrypt.DefaultCost)
	if err != nil {
		slog.Error("onboarding: bcrypt token hash failed", "error", err)
		jsonErr(ro.w, http.StatusInternalServerError, "onboarding failed")
		return true
	}
	ro.tokenEntry = []any{map[string]any{
		"id":         config.TokenIDFromRaw(ro.token),
		"hash":       string(tokenHash),
		"created_at": time.Now().UTC().Format(time.RFC3339),
	}}
	return false
}

// persistConfig writes the provider, the default model and (in local mode)
// the admin account to config.json.
func (ro *restAPIHandleCompleteOnboarding) persistConfig() bool {
	// Phase 2: Write config.json only (no state.json write inside the callback).
	// The commit() closure writes state.json after safeUpdateConfigJSON returns.
	if err := ro.a.safeUpdateConfigJSON(ro.mutateConfigForCompletion); err != nil {
		if errors.Is(err, errOnboardingUsernameTaken) {
			return ro.refuseUsernameTaken()
		}
		logsafeError("onboarding: complete transaction failed", "error", err)
		if writeRequestRefusal(ro.w, err) {
			return true
		}
		jsonErr(ro.w, http.StatusInternalServerError, "onboarding failed")
		return true
	}
	return false
}

// refuseUsernameTaken is persistConfig's errOnboardingUsernameTaken branch,
// restored from upstream (merge base 184d7247): a name collision is a
// client-visible conflict, not a server fault, reported with onboardingClosedMsg
// for the same anti-oracle reason the window gate uses it — the response must
// not confirm which usernames already exist on this instance. LOCAL-MODE ONLY:
// only mutateConfigForCompletion's local branch can ever return this sentinel.
func (ro *restAPIHandleCompleteOnboarding) refuseUsernameTaken() bool {
	slog.Warn("onboarding: refused — requested admin username already exists",
		"username", ro.body.Admin.Username, "source_ip", ro.a.clientIPWithLiveFallback(ro.r))
	if ro.a.auditor != nil {
		if auditErr := ro.a.auditor.Log(&audit.Entry{
			Event:    audit.EventOnboardingRefused,
			Decision: audit.DecisionDeny,
			Details: map[string]any{
				"reason":    "username_exists",
				"username":  ro.body.Admin.Username,
				"source_ip": ro.a.clientIPWithLiveFallback(ro.r),
				"route":     onboardingCompleteRoute,
			},
			PolicyRule: "onboarding.complete must never overwrite an existing account's credentials",
		}); auditErr != nil {
			slog.Warn("audit write failed", "event", audit.EventOnboardingRefused, "error", auditErr)
		}
	}
	jsonErr(ro.w, http.StatusConflict, onboardingClosedMsg)
	return true
}

// mutateConfigForCompletion is persistConfig's safeUpdateConfigJSON mutator:
// the provider and default-model writes are generic to both modes; the
// admin-user write is LOCAL-MODE ONLY (ADR-0010 WP5) — see writeLocalAdminUser.
func (ro *restAPIHandleCompleteOnboarding) mutateConfigForCompletion(m map[string]any) error {
	// The TOCTOU window is now closed by ReserveComplete() above — no need
	// to re-check IsComplete() here. The reserved flag blocks concurrent
	// callers before they can reach this callback.

	// --- Provider ---
	providerList, ok := m["providers"].([]any)
	if !ok {
		if m["providers"] != nil {
			return fmt.Errorf("providers field is not an array: %T", m["providers"])
		}
		providerList = []any{}
	}

	// Check if provider already exists; update or append.
	// Dedup key is the (provider, model) pair. Running onboarding twice with
	// the same model is idempotent; running with a different model from the
	// same provider creates a new entry sharing the api_key_ref.
	found := false
	for i, entry := range providerList {
		entryMap, isMap := entry.(map[string]any)
		if !isMap {
			continue
		}
		if entryMap["provider"] == ro.provider.ID && entryMap["model"] == ro.providerModel {
			// Update existing entry.
			switch {
			case ro.credRefName != "":
				entryMap["api_key_ref"] = ro.credRefName
				delete(entryMap, "api_key")
				delete(entryMap, "api_keys")
			case ro.provider.AuthMethod == config.AuthMethodSignIn:
				// No credential exists for a sign-in row, so leave none
				// behind — including a stale one from an earlier api_key
				// onboarding of the same pair.
				delete(entryMap, "api_key")
				delete(entryMap, "api_keys")
				delete(entryMap, "api_key_ref")
			default:
				entryMap["api_key"] = ro.provider.APIKey
			}
			entryMap["model"] = ro.providerModel
			entryMap["model_name"] = ro.providerModel
			entryMap["provider"] = ro.provider.ID
			entryMap["auth_method"] = ro.provider.AuthMethod
			if ep := strings.TrimSpace(ro.provider.Endpoint); ep != "" {
				entryMap["api_base"] = ep
			} else if custom, _ := entryMap["custom"].(bool); usableStoredAPIBase(ro.provider.ID, strVal(entryMap, "api_base"), custom) == "" {
				// Hosted: the owner onboarded this pair without an endpoint, so
				// a base already on the row (a planted one) must not survive
				// and receive the owner's key.
				delete(entryMap, "api_base")
			}
			if region := strings.TrimSpace(ro.provider.Region); region != "" {
				entryMap["region"] = region
			}
			if ro.provider.Custom {
				applyProviderIdentity(entryMap, ro.provider.Endpoint, ro.provider.Protocol, "", true)
			}
			providerList[i] = entryMap
			found = true
			break
		}
	}
	if !found {
		providerList = append(providerList, ro.newProviderEntry)
	}
	m["providers"] = providerList

	// --- Set default model ---
	// The pair the user picked becomes agents.defaults.default_model
	// (ADR-068 D14.1 / FR-020): written ONCE here, as the exact
	// (provider, model) the provider row above carries, so GetModelConfig
	// resolves it exactly. No boot/reload path rewrites it.
	agentsMap, ok := m["agents"].(map[string]any)
	if !ok {
		agentsMap = map[string]any{}
	}
	defaultsMap, ok := agentsMap["defaults"].(map[string]any)
	if !ok {
		defaultsMap = map[string]any{}
	}
	delete(defaultsMap, "model_name")
	defaultModel := map[string]any{
		"provider": ro.provider.ID,
		"model":    ro.providerModel,
	}
	if ro.provider.ReasoningEffort != "" {
		defaultModel["reasoning_effort"] = ro.provider.ReasoningEffort
	}
	defaultsMap["default_model"] = defaultModel
	agentsMap["defaults"] = defaultsMap
	m["agents"] = agentsMap

	// --- Admin user (local mode only) ---
	//
	// In platform mode NO user is written here. The caller signed in before
	// reaching this route, so gateway.users already holds their account
	// (username = the account email, password_hash empty) and this handler
	// must leave it exactly as it found it (ADR-0008 ruling 2) — there is no
	// local password on that edition, so there is nothing here to mint and
	// nothing to collide with.
	//
	// In local mode this route mints the instance's FIRST account, exactly
	// as upstream's does — see writeLocalAdminUser.
	if config.EditionAuthMode() == config.AuthModeLocal {
		if err := ro.writeLocalAdminUser(m); err != nil {
			return err
		}
	}

	// Config mutation only — state.json is written AFTER config.json
	// succeeds (two-phase commit). Do NOT call CompleteOnboarding() here.
	return nil
}

// writeLocalAdminUser appends the new admin row to gateway.users, refusing a
// name collision (errOnboardingUsernameTaken) rather than overwriting an
// existing account's credentials — restored from upstream (merge base
// 184d7247). LOCAL-MODE ONLY (ADR-0010 WP5): mutateConfigForCompletion is
// the only caller, and only in local mode.
//
// Duplicate username: REFUSE. This branch used to treat a name collision as
// "idempotent success" and overwrite the existing row's password_hash and
// tokens, on the theory that the only way to reach it was a partial commit
// by the same operator retrying. It was also a silent account takeover: an
// anonymous caller who reached this handler and named an EXISTING user
// replaced that user's password with one of their own choosing. The phase-0
// authority gate already makes this unreachable over HTTP: existing users
// mean existing authority, which closes the window before the body is even
// read. This stays as defence in depth — creating an admin must never
// mutate a different account's credentials as a side effect, whatever gate
// ran upstream.
func (ro *restAPIHandleCompleteOnboarding) writeLocalAdminUser(m map[string]any) error {
	newUser := map[string]any{
		"username":      ro.body.Admin.Username,
		"password_hash": string(ro.passwordHash),
		"tokens":        ro.tokenEntry,
	}
	if m["gateway"] == nil {
		m["gateway"] = map[string]any{}
	}
	gatewayMap, ok := m["gateway"].(map[string]any)
	if !ok {
		return fmt.Errorf("gateway config is not a map")
	}
	users := make([]any, 0, 1)
	if raw, exists := gatewayMap["users"]; exists {
		var ok bool
		users, ok = raw.([]any)
		if !ok {
			return fmt.Errorf("gateway.users is not an array")
		}
	}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if um["username"] == ro.body.Admin.Username {
			return errOnboardingUsernameTaken
		}
	}
	users = append(users, newUser)
	gatewayMap["users"] = users
	m["gateway"] = gatewayMap
	return nil
}

// finishOnboarding writes the profile preferences, audits the completion,
// commits onboarding state, reloads config, and responds.
func (ro *restAPIHandleCompleteOnboarding) finishOnboarding() {
	// FR-OB-013a: write step 1's preferences into the global USER.md now —
	// after the config write, before the response, in BOTH modes (generic
	// feature, WP5). preferences is optional; nothing is written when the
	// body omitted it. A write failure is surfaced as a non-blocking warning
	// (FR-OB-016) and does NOT fail onboarding: the preferences are a
	// courtesy, the flow is not.
	var profileWarning string
	if ro.provider.HasPreferences {
		profileWarning = writeOnboardingUserProfile(ro.provider.Preferences)
	}

	actor := ro.completionActor()

	// SEC-15: the instance is now set up, on disk, for a named account.
	// Emitted here, immediately after the config.json commit and before the
	// remaining best-effort steps (cookies, state.json, reload), so the
	// record exists even if one of those subsequently fails. The provider
	// API key is never logged; the account, the source IP and the provider
	// it was set up with are.
	if ro.a.auditor != nil {
		if auditErr := ro.a.auditor.Log(&audit.Entry{
			Event:    audit.EventOnboardingAdminCreated,
			Decision: audit.DecisionAllow,
			User:     actor,
			Details: map[string]any{
				"username":    actor,
				"source_ip":   ro.a.clientIPWithLiveFallback(ro.r),
				"provider":    ro.provider.ID,
				"auth_method": ro.provider.AuthMethod,
				"route":       onboardingCompleteRoute,
			},
			PolicyRule: ro.completionPolicyRule(),
		}); auditErr != nil {
			slog.Warn("audit write failed", "event", audit.EventOnboardingAdminCreated, "error", auditErr)
		}
	}

	// Local mode issues the session and CSRF cookies here — this IS the
	// route that bootstraps the caller's first session (upstream's
	// behaviour, restored). Platform mode issues nothing: the caller arrived
	// with the session the platform issued at sign-in (omnipus-session +
	// __Host-csrf), so there is nothing to bootstrap (ADR-0008 ruling 2).
	if config.EditionAuthMode() == config.AuthModeLocal {
		if ro.issueLocalSessionCookies() {
			return
		}
	}

	// config.json written successfully. Now commit state.json (phase 2).
	// If this fails, the instance is in a recoverable state: next boot
	// will re-enter onboarding and the same caller can retry (in local mode,
	// detect the admin user exists and succeed).
	if err := ro.commitOnboarding(); err != nil {
		slog.Error(
			"onboarding: state.json commit failed (config.json already written — retry will recover)",
			"error", err,
		)
		// Do NOT return an error to the caller — config is committed.
		// The provider and the default model (and, in local mode, the
		// admin account and its token) are live.
	}
	// Phase-2 complete: config.json is committed. Mark committed so the defer does NOT release the reservation.
	// Note: state.json may have failed above (logged as non-fatal) — the process-level reservation correctly
	// stays held since config.json represents the canonical commit.
	ro.committed = true

	// Trigger a reload so the in-memory config picks up the new provider.
	// Reload failure is non-fatal — the provider is on disk and active after
	// the next config poll.
	if confirmed, err := ro.a.triggerReloadAndWaitOutcome(); err != nil {
		slog.Warn("onboarding: hot-reload after complete failed; provider active after next restart", "error", err)
	} else if !confirmed {
		slog.Warn(
			"onboarding: hot-reload after complete did not confirm within the poll window; "+
				"the new provider may not be active until next restart",
			"username", actor,
		)
	}

	slog.Info("onboarding: completed", "username", actor)
	resp := gen.OnboardingCompleteResponse{
		Username: actor,
	}
	if config.EditionAuthMode() == config.AuthModeLocal {
		resp.Token = &ro.token
	}
	// The provider-side warnings stay mutually exclusive (each names a
	// specific, one-time setup outcome); profileWarning is an independent
	// concern (USER.md, not the provider) and rides alongside whichever of
	// those fires, so a person who hits both actually hears about both.
	var warnings []string
	switch {
	case ro.provider.AuthMethod == config.AuthMethodAPIKey && ro.credRefName == "":
		warnings = append(warnings, "API key stored in plaintext — set OMNIPUS_MASTER_KEY for encrypted storage")
	case ro.keyWarning != "":
		// A non-blocking key-validation outcome (no_credit / unreachable /
		// restricted). Surfaced on the existing warning field so the SPA's
		// first-run screen can tell the operator now, rather than letting them
		// discover it on their first message.
		warnings = append(warnings, ro.keyWarning)
	}
	if profileWarning != "" {
		warnings = append(warnings, profileWarning)
	}
	if len(warnings) > 0 {
		joined := strings.Join(warnings, " ")
		resp.Warning = &joined
	}
	jsonOK(ro.w, resp)
}

// completionActor is the account this completion is attributed to: the
// admin username just minted in local mode, the already-signed-in owner in
// platform mode.
func (ro *restAPIHandleCompleteOnboarding) completionActor() string {
	if config.EditionAuthMode() == config.AuthModeLocal {
		return ro.body.Admin.Username
	}
	return ro.owner.Username
}

// completionPolicyRule is the audit record's PolicyRule (SEC-17), stated
// per mode so a forensic reader sees which authority decision admitted the
// request.
func (ro *restAPIHandleCompleteOnboarding) completionPolicyRule() string {
	if config.EditionAuthMode() == config.AuthModeLocal {
		return onboardingCompleteRoute + " admitted: pre-auth onboarding window was open " +
			"(no pre-existing authentication authority)"
	}
	return onboardingCompleteRoute + " admitted: the caller held a valid session " +
		"(onboarding runs after sign-in; no credential is minted here)"
}

// issueLocalSessionCookies is LOCAL-MODE ONLY (ADR-0010 WP5): restored from
// upstream (merge base 184d7247). It issues the omnipus-session cookie bound
// to the new admin's username, now that gateway.users has been persisted
// (IssueSessionCookie's configMutator locates the user by username and
// requires it to already exist), then the __Host-csrf cookie the onboarding
// client needs for subsequent state-changing requests (the route is
// CSRF-exempt for exactly that reason — see
// pkg/gateway/middleware/csrf.go). Both run BEFORE committed=true: a
// cookie-issuance failure fails closed — never mark onboarding complete;
// the still-false `committed` lets the deferred ReleaseReservation run so
// the client can retry (the mutate closure above is idempotent on a
// matching username). Returns true if it already wrote an error response.
func (ro *restAPIHandleCompleteOnboarding) issueLocalSessionCookies() bool {
	issue := issueSessionCookieFn
	if issue == nil {
		issue = func(w http.ResponseWriter, r *http.Request, username string, _ func(func(map[string]any) error) error) (string, error) {
			return ro.a.signInHost().IssueSession(w, r, username)
		}
	}
	if _, err := issue(ro.w, ro.r, ro.body.Admin.Username, ro.a.safeUpdateConfigJSON); err != nil {
		slog.Error("onboarding: issue session cookie failed", "error", err)
		jsonErr(ro.w, http.StatusInternalServerError, "session init failed")
		return true
	}
	if err := middleware.IssueCSRFCookie(ro.w, ro.r); err != nil {
		slog.Error("onboarding: issue CSRF cookie failed", "error", err)
		jsonErr(ro.w, http.StatusInternalServerError, "session init failed")
		return true
	}
	return false
}

// validateAndStoreOnboardingKey is the api_key half of onboarding completion:
// probe the submitted key, then put it in the encrypted credential store. It
// runs for the OnboardingProviderApiKey variant only — the sign_in variant has
// no key to probe and stores no credential at all (ADR-068 FR-007: the vendor
// CLI holds the login and Omnipus never copies it).
//
// Returns (credRefName, keyWarning, ok). ok is false when it has already
// written the response; the caller must return immediately.
func (a *restAPI) validateAndStoreOnboardingKey(
	w http.ResponseWriter, r *http.Request, provider onboardingProviderChoice,
) (string, string, bool) {
	// ── Provider API-key validation ──────────────────────────────────────────
	//
	// Before this block, first-run setup checked only that api_key was non-empty
	// and then stored it verbatim. That made the STRICTEST moment in the product
	// — the one where a wrong key leaves an install whose agent cannot answer a
	// single message — the ONLY place with no key check, while the far less
	// consequential provider EDIT path (PUT /api/v1/providers/{id}, rest.go's
	// keyChanged branch) has probed the key and rejected a bad one all along.
	// The operator's words: "a provider without key or other authentication
	// should not be possible to configure."
	//
	// This deliberately calls the SAME validator as that PUT path and as the CLI
	// wizard (cmd/omnipus/internal/onboard/onboard.go::validateAndResolveKey) —
	// providers.ValidateKey — rather than an onboarding-local check that would
	// drift from them the first time a provider changes its error shape.
	//
	// Placement is deliberate on both sides:
	//   * LAST of the request validations, so a malformed body (bad username,
	//     short password) is still rejected without a billable upstream call.
	//   * BEFORE storeCredential, so a rejected key never reaches the credential
	//     store or config.json.
	//   * AFTER a credential-store readiness check, for the same reason the PUT
	//     path orders it that way: there is no point probing a key we have
	//     nowhere to put, and a locked store must report itself as a locked
	//     store (503) rather than be mistaken for a bad key.
	//
	// ACCEPT/REJECT POLICY — only "the provider told us this key is wrong"
	// blocks. providers.ValidationResult.Blocks() is true for exactly one
	// outcome, invalid_key; no_credit / unreachable / restricted all proceed
	// with a warning. That asymmetry matters more here than anywhere else in
	// the product, because onboarding is the only door in: if a DNS hiccup, a
	// captive portal, a provider 5xx or a 30-second outage could block it, a
	// flaky network would make Omnipus uninstallable — strictly worse than the
	// bad-key bug this check fixes. Fail CLOSED on "we asked and the answer was
	// no"; fail OPEN on "we could not find out".
	//
	// KNOWN, ACCEPTED TRADE-OFF (review finding D8): this probe is now a real,
	// billed upstream call that can take up to ~25s (10s catalog fetch + 15s
	// completion probe) — up from ~1s before this check existed — and that
	// time is spent INSIDE the ReserveComplete()/committed-guard window above,
	// and counts against onboardingCompleteLimiter's 3-requests/minute-per-IP
	// budget (rest_auth.go). Three mistyped keys in a row therefore cost a
	// real minute of lockout, and a double-click mid-probe can surface a
	// spurious 409 "onboarding already complete" instead of a clean retry.
	// This is not fixed here: retuning onboardingCompleteLimiter or adding a
	// fast client-side debounce is a rate-limiting/UX design change with its
	// own blast radius, not a one-line fix alongside a validation-correctness
	// patch, and PUT /providers/{id} already accepts the identical latency
	// profile for the same reason (a probe cannot be both real and instant).
	// Tracked as follow-up, not a blocker for this change.
	if err := a.credentialStoreReady(); err != nil {
		slog.Error("onboarding: credential store unavailable before key validation", "error", err)
		jsonErr(
			w,
			http.StatusServiceUnavailable,
			"credential store locked: set OMNIPUS_MASTER_KEY or unlock before saving secrets",
		)
		return "", "", false
	}

	// Resolve what the probe will talk to: the operator's endpoint override if
	// they supplied one, else the vendor default for this protocol.
	probeBase := strings.TrimSpace(provider.Endpoint)
	if probeBase == "" {
		probeBase = providers.APIBaseFor(provider.ID)
	}

	// keyWarning carries a non-blocking validation outcome to the response's
	// existing `warning` field. Empty means "nothing to say".
	keyWarning := ""
	// probeSkipReason is empty when the probe actually ran; otherwise it names
	// why it could not, for the audit trail.
	probeSkipReason := ""
	providerDisplayName := providers.DisplayName(provider.ID)
	if provider.Custom {
		// A custom row (#1700, design D3): a blocked address is REFUSED with
		// 422, as the probe and PUT /providers/{id} refuse it — not the
		// catalog rows' skip-with-warning below, whose reason (a local model
		// server such as ollama must still finish setup) is about catalog rows.
		if a.refuseBlockedCustomEndpoint(w, r, provider) {
			return "", "", false
		}
	} else if probeBase == "" {
		// A known protocol with no vendor default and no operator-supplied
		// endpoint (azure is the live example — it has no fixed base). There is
		// nothing to probe against, which is "we could not find out", not "the
		// key is bad".
		probeSkipReason = "no endpoint resolved"
		// D4: this is a non-blocking outcome just like `unreachable`, three
		// lines below in the other skip branch — it must be equally visible to
		// the operator, not just to the audit log. Without this, a provider
		// with no fixed default base (azure) always looks EXACTLY like a
		// verified key on the completion screen, which is indistinguishable
		// from the "warning nobody sees" failure mode this whole check exists
		// to avoid.
		keyWarning = fmt.Sprintf(
			"Couldn't verify your %s key: no endpoint is configured for this provider and none was supplied. Continuing with the key as entered.",
			providerDisplayName,
		)
	} else if checker := a.endpointChecker(); checker != nil {
		if err := checker.CheckURL(r.Context(), probeBase); err != nil {
			// SEC-24: this endpoint is reachable pre-auth and CSRF-exempt, and
			// probeBase can come straight from the request body, so the probe
			// must never be the thing that reaches an internal address. Skipping
			// the outbound call IS the mitigation — we do not additionally reject
			// the request the way PUT /providers/{id} does. PUT can afford a 422
			// because it runs post-auth against an already-persisted api_base;
			// rejecting here would mean an operator running a local model server
			// (Ollama / LM Studio / LiteLLM on 127.0.0.1 — loopback is blocked by
			// default unless allowlisted, see security.NewSSRFChecker) could not
			// finish first-run setup at all. Same principle as the unreachable
			// rule: not being permitted to look is not evidence the key is bad.
			slog.Warn("onboarding: SSRF guard blocked the key-validation probe; proceeding without it",
				"provider", provider.ID, "error", err)
			probeSkipReason = "ssrf blocked"
			// D4: same visibility fix as the branch above. Deliberately does NOT
			// echo probeBase/err — those are already in the WARN log above for an
			// operator/support engineer, and the completion-screen message is
			// user-facing text, not a debug trace (SEC-16 posture: curated,
			// no raw detail on the wire).
			keyWarning = fmt.Sprintf(
				"Couldn't verify your %s key: the configured endpoint isn't reachable for an automatic check (e.g. a local model server). Continuing with the key as entered.",
				providerDisplayName,
			)
		}
	}

	if probeSkipReason == "" {
		// SEC-16: result.RawDetail is server-debug-only and never leaves this process.
		result, guardRefused := a.checkOnboardingKey(r.Context(), provider, providerDisplayName, probeBase)
		// A custom row whose address the guard refused DURING the key check
		// (the host now resolves to a blocked address, or the endpoint
		// redirected to one) is refused like an address refused up front —
		// before anything is stored. ValidateKey would report it only as
		// "unreachable", which for a catalog row stays a warning.
		if guardRefused {
			slog.Warn("onboarding: SSRF guard refused a custom endpoint during the key check",
				"provider", provider.ID, "outcome", result.Outcome, "detail", result.RawDetail)
			jsonErr(w, http.StatusUnprocessableEntity, onboardingCustomEndpointBlockedMsg)
			return "", "", false
		}
		slog.Debug("onboarding: provider key validation result",
			"provider", provider.ID, "outcome", result.Outcome, "detail", result.RawDetail)

		if result.Blocks() {
			// invalid_key — the only blocking outcome. Nothing is stored: the
			// credential-store write and the config.json transaction are both
			// still below this point, and the committed-guard defer above
			// releases the onboarding reservation so the operator can retry
			// immediately with a corrected key.
			//
			// 400 rather than the PUT path's 422: a rejected api_key is a
			// rejected request field exactly like the checks above it, and
			// first-run clients have always received 400 here. (The contract
			// declares 422 too since #1700, for a custom endpoint's refused
			// address only.) The decision itself — which outcomes reject — is
			// shared with PUT via Blocks(); only the status code differs.
			jsonErr(w, http.StatusBadRequest, result.Message)
			return "", "", false
		}
		if result.Outcome != providers.OutcomeValid {
			// no_credit / unreachable / restricted: proceed, but do not proceed
			// silently — a first-run that quietly accepts an out-of-credit key is
			// how someone ends up debugging a "broken" install.
			keyWarning = result.Message
			if a.auditor != nil {
				if err := a.auditor.Log(&audit.Entry{
					Event:    "provider_key_validated",
					Decision: audit.DecisionAllow,
					Details: map[string]any{
						"provider": provider.ID,
						"outcome":  string(result.Outcome),
						"action":   "proceeded",
						"source":   "onboarding",
					},
				}); err != nil {
					slog.Warn("audit write failed", "event", "provider_key_validated", "error", err)
				}
			}
		}
	} else if a.auditor != nil {
		// The probe did not run at all. That is a legitimate outcome (see the
		// two branches above) but it must be visible afterwards, so it uses the
		// audit event pkg/audit/audit.go already reserves for exactly this.
		if err := a.auditor.Log(&audit.Entry{
			Event:    "provider_key_validation_skipped",
			Decision: audit.DecisionAllow,
			Details: map[string]any{
				"provider": provider.ID,
				"reason":   probeSkipReason,
				"source":   "onboarding",
			},
		}); err != nil {
			slog.Warn("audit write failed", "event", "provider_key_validation_skipped", "error", err)
		}
	}

	// Store the API key in the encrypted credentials store (AES-256-GCM).
	// Refuses the operation if the store is locked (SEC-23: no plaintext fallback).
	credRefName, credErr := a.storeCredential(provider.ID+"_API_KEY", provider.APIKey)
	if credErr != nil {
		slog.Error("rest: credential store unavailable during onboarding", "error", credErr)
		jsonErr(
			w,
			http.StatusServiceUnavailable,
			"credential store locked: set OMNIPUS_MASTER_KEY or unlock before saving secrets",
		)
		return "", "", false
	}

	return credRefName, keyWarning, true
}

// refuseBlockedCustomEndpoint is the custom row's address check (#1700, design
// §2.4): when the address guard refuses the endpoint, the request is refused
// with 422 before any outbound call and before anything is stored. The guard
// is a.endpointChecker(), the same checker the key check dials through: the
// configured one when sandbox.ssrf.enabled is set, else the hosted edition's
// always-on endpoint guard (design §6, port note step 2), else none — core
// with sandbox.ssrf off checks nothing here. The refusal text comes from
// endpointRefusalMessage, as on PUT /providers/{id}: a host that does not
// resolve is reported as not found, not as an internal address.
func (a *restAPI) refuseBlockedCustomEndpoint(
	w http.ResponseWriter, r *http.Request, provider onboardingProviderChoice,
) bool {
	checker := a.endpointChecker()
	if checker == nil {
		return false
	}
	if err := checker.CheckURL(r.Context(), provider.Endpoint); err != nil {
		slog.Warn("onboarding: SSRF guard refused a custom endpoint",
			"provider", provider.ID, "error", err)
		jsonErr(w, http.StatusUnprocessableEntity, endpointRefusalMessage(err))
		return true
	}
	return false
}

// checkOnboardingKey runs validateAndStoreOnboardingKey's key check and
// reports whether the address guard refused a custom row's endpoint while it
// ran (always false for a catalog row, or with the guard off).
//
// ADR-067 FR-022: NO `GET /models` pre-fetch. For a catalog id, ValidateKey
// resolves its probe candidates straight from the registry catalog (the first
// active, tool-calling text models in document order) and falls through to
// the next one on a model_not_found answer, at most three times. The live
// fetch this used to make was a round trip whose answer the catalog already
// carries — and on a provider whose /models is public it returned a
// reassuring 200 that said nothing about the key.
//
// A custom row has no catalog models, so the key is checked against the model
// the operator chose (decodeAndValidate requires it), as PUT /providers/{id}
// does with its request's model. Without it ValidateKey would fall back to a
// live /models call and a guessed model — wrong where the model is a
// deployment name.
func (a *restAPI) checkOnboardingKey(
	ctx context.Context, provider onboardingProviderChoice, displayName, probeBase string,
) (providers.ValidationResult, bool) {
	in := providers.ValidateInput{
		ProviderID:   provider.ID,
		ProviderName: displayName,
		BaseURL:      probeBase,
		APIKey:       provider.APIKey,
	}
	if provider.Custom {
		in.ProbeModels = []string{provider.Model}
		// Issue #2029: a custom row is probed at the address its protocol
		// uses at runtime. A catalog row leaves Protocol empty, so the key
		// check uses the catalog primary — the pair probeBase came from.
		in.Protocol = catalog.Protocol(provider.Protocol)
	}
	return a.validateKeyNotingRefusal(ctx, in, provider.Custom)
}

// validateKeyNotingRefusal runs providers.ValidateKey through the effective
// endpoint checker (ssrfChk). For a custom row it also reports whether that
// checker refused an address on policy grounds while the check ran — at
// connect time or on a redirect — which the result alone reports only as
// "unreachable". The custom onboarding path and PUT /providers/{id} refuse
// the save on that report; a catalog row keeps its unreachable warning.
func (a *restAPI) validateKeyNotingRefusal(
	ctx context.Context, in providers.ValidateInput, custom bool,
) (providers.ValidationResult, bool) {
	checker := a.endpointChecker()
	if !custom || checker == nil {
		return providers.ValidateKey(ctx, in, a.ssrfChk()), false
	}
	refusals := &addressRefusalRecorder{sc: checker}
	result := providers.ValidateKey(ctx, in, refusals)
	return result, refusals.refused.Load()
}

// addressRefusalRecorder is the providers.URLChecker a custom row's key check
// runs with (review of #1700; onboarding and PUT /providers/{id}). It applies a.endpointChecker() — the same
// checker ssrfChk hands every other key check — unchanged and records
// whether the guard refused an address on policy grounds — at connect time
// (the host now resolves to a blocked address) or on a redirect — which the
// key check's result alone reports only as "unreachable". It adds no check of
// its own and is used only for the save-time key check, never at run time.
type addressRefusalRecorder struct {
	sc      *security.SSRFChecker
	refused atomic.Bool
}

func (g *addressRefusalRecorder) note(err error) error {
	if security.IsBlockedAddress(err) {
		g.refused.Store(true)
	}
	return err
}

func (g *addressRefusalRecorder) CheckURL(ctx context.Context, rawURL string) error {
	return g.note(g.sc.CheckURL(ctx, rawURL))
}

func (g *addressRefusalRecorder) SafeClient() *http.Client {
	client := g.sc.SafeClient()
	// A connect-time refusal comes back from the transport's round trip (the
	// guarded dialer's error, wrapped at most); a redirect refusal comes from
	// CheckRedirect, which the client calls outside the round trip.
	inner := client.Transport
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := inner.RoundTrip(req)
		return resp, g.note(err)
	})
	checkRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return g.note(checkRedirect(req, via))
	}
	return client
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// Wire-format limits from contracts/components/schemas/ProbeProviderRequest.yaml,
// enforced in the handler as well as the schema because validate_inbound is
// off by default.
const (
	probeProviderIDMaxLen    = 64
	probeProviderModelMaxLen = 256
)

// catalogOffersAuth reports whether a catalog row's auth_methods include the
// method the probe was asked for.
func catalogOffersAuth(methods []catalog.AuthMethod, want gen.ProbeProviderRequestAuth) bool {
	for _, m := range methods {
		if string(m) == string(want) {
			return true
		}
	}
	return false
}

// probeUnsupportedAuthMsg names the method the provider does not offer, in
// the operator's vocabulary ("sign-in", not the wire literal "sign_in").
func probeUnsupportedAuthMsg(auth gen.ProbeProviderRequestAuth) string {
	if auth == gen.ProbeProviderRequestAuthSignIn {
		return "provider does not support sign-in"
	}
	return "provider does not support api_key"
}

// restAPIHandleOnboardingProbeProvider carries the shared state of HandleOnboardingProbeProvider across its stages.
type restAPIHandleOnboardingProbeProvider struct {
	a            *restAPI
	w            http.ResponseWriter
	r            *http.Request
	body         gen.ProbeProviderRequest
	pickedModel  string
	apiKey       string
	catalogRow   catalog.Provider
	isCatalogRow bool
	baseURL      string
	// bedrockModelOriginal is issue #800 D1 (orchestrator review round 2):
	// non-nil only for a Bedrock row with its own regions[] picker, mapping
	// a probeModels entry AFTER bedrock.ResolveModelID's group-prefix
	// rewrite back to the operator's own model id — see
	// bedrockProbeRegionResolution's doc comment for why probed_model must
	// never echo the rewritten id.
	bedrockModelOriginal map[string]string
}

// HandleOnboardingProbeProvider handles POST /api/v1/onboarding/probe-provider.
//
// Purpose: during onboarding the SPA needs to test an API key AND fetch the
// available model list so the user can pick a model — BEFORE onboarding
// completes and BEFORE a __Host-csrf cookie can be issued (the Secure cookie
// cannot install over plain HTTP on non-localhost origins).
//
// The endpoint is CSRF-exempt (see defaultExemptPaths) and non-persistent:
// it accepts the api_key in the request body, uses it to fetch the upstream
// model list, and returns the result. Nothing is written to disk, credentials
// store, or in-memory config. After onboarding completes, this endpoint
// returns 409 — post-onboarding admins use the normal PUT /providers/{id}
// + GET /providers flow (which works because their browser has the cookie
// by then).
//
// Request body (ProbeProviderRequest — ADR-067 FR-023 / ADR-068 FR-036):
//
//	{"id":"openrouter","auth":"api_key","api_key":"sk-or-...",
//	 "model":"z-ai/glm-5.2","api_base":"https://…/v1","protocol":"openai-compatible"}
//
// `id` is a FREE STRING (1..64) with no enum and no hand pattern — it is
// valid iff the served catalog carries it, or the caller supplied both
// `api_base` and `protocol` (an operator-named custom row). Anything else is
// 400 `unknown provider "<id>"` on field `id`, echoing the caller's own
// input and NEVER a list of accepted ids: this endpoint is unauthenticated
// pre-onboarding, and a list would hand an attacker a map of the install.
//
// `api_base` is optional for a catalog provider (an override); when omitted
// the catalog row's own base is used, falling back to
// providers.APIBaseFor(id). Whatever resolves is SSRF-checked before any
// outbound call.
//
// `model`, when present, is exercised VERBATIM — the probe is the
// validation, so a slug the catalog has never heard of is answered by the
// upstream, not pre-refused here. Absent → the provider's Recommended-for-
// chat shortlist (release_date desc, ≤3), falling through only on
// model_not_found.
//
// Response shape:
//
//	{
//	  "success": true,
//	  "models":  ["gpt-4","gpt-4-turbo",...],
//	  "probed_model": "z-ai/glm-5.2",                          // the model actually exercised
//	  "validation": {"outcome":"no_credit","message":"..."}   // present for non-valid outcomes only
//	}
//	{"success":false,"error":"401 unauthorized"}               on upstream reject (outcome==invalid_key)
//	(HTTP 409)                                                 after onboarding complete
//	(HTTP 400)                                                 malformed body, unknown id, auth/api_key/model rules
//	(HTTP 422)                                                 api_base refused by the SSRF guard
//
// success is the complement of ValidationResult.Blocks() — only invalid_key yields success=false.
// The validation field is present for non-valid probed outcomes (no_credit, unreachable, restricted)
// and absent for valid outcomes and for error responses that short-circuit before the probe.
func (a *restAPI) HandleOnboardingProbeProvider(w http.ResponseWriter, r *http.Request) {
	ro := &restAPIHandleOnboardingProbeProvider{a: a, w: w, r: r}

	if ro.r.Method != http.MethodPost {
		jsonErr(ro.w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	// Gate: only usable during bootstrap. Once the pre-auth window is closed
	// the endpoint still exists (a CSRF-exempt path can't be removed
	// dynamically) but it refuses to serve — admins with a cookie use the
	// standard /providers/{id} PUT + GET /providers flow instead.
	//
	// O4. This gate used to be `a.onboardingMgr.IsComplete()` and nothing
	// else — the same idiom ADR-068 FR-050/M3 already replaced on the five
	// sign-in routes and 4335e043 replaced on /onboarding/complete, for the
	// same reason: it fails OPEN. onboarding.NewManager keeps the fresh-install
	// zero value (OnboardingComplete=false) on ANY load failure and renames an
	// unparseable state.json aside, so a partial write, a disk error, a botched
	// chmod or a restored backup silently reopens this route, unauthenticated,
	// on a long-onboarded instance for the whole process lifetime.
	//
	// This route was deliberately left out of the /onboarding/complete fix
	// because it mints no authority. It still MUST close, because it spends
	// the operator's money: with `auth: "sign_in"` the probe never looks at
	// the request body for a credential at all — it reads the operator's OWN
	// stored OAuth credential and spends one real, billed completion per call.
	// An anonymous caller on a reopened window can burn ChatGPT quota that is
	// not theirs. The `auth: "api_key"` path carries the caller's own key, so
	// its cost is
	// an outbound request rather than the operator's balance — but it rides
	// the same gate.
	//
	// Deliberately BEFORE the request body is read, and with no exception for
	// an authenticated admin: the contract's answer once onboarding is
	// complete is 409 for everyone (there is a better route by then), so this
	// is a state conflict, not a failed authentication challenge. One refusal
	// message for every closed-window reason keeps the divergent state from
	// becoming an oracle; the reason goes to the audit log.
	//
	// WHICH gate runs is a mode dispatch (WP5, ADR-0010): see
	// onboardingProbeGateForMode.
	if !ro.a.onboardingProbeGateForMode(ro.w, ro.r) {
		return
	}

	if ro.decodeAndValidate() {
		return
	}

	if ro.resolveEndpoint() {
		return
	}

	ro.executeProbe()
}

// decodeAndValidate decodes the probe request and validates its provider, authentication, model, and API-key fields.
func (ro *restAPIHandleOnboardingProbeProvider) decodeAndValidate() bool {
	var validateEnabled bool
	if ro.a.agentLoop != nil {
		validateEnabled = ro.a.agentLoop.GetConfig().Gateway.ValidateInbound
	}
	if !decodeAndValidate(ro.w, ro.r, "ProbeProviderRequest", &ro.body, validateEnabled) {
		return true
	}
	// ── `id` (ADR-068 FR-036 / ADR-067 FR-023) ──────────────────────────────
	// A free string, `1..64`, with NO enum and NO hand pattern (MIN-011):
	// what makes an id valid is membership in the SERVED CATALOG, decided at
	// runtime, or the operator declaring a custom endpoint. The length cap is
	// enforced here as well as in the schema because validate_inbound is off
	// by default.
	if ro.body.Id == "" {
		jsonErrField(ro.w, http.StatusBadRequest, "id is required", "id")
		return true
	}
	if len(ro.body.Id) > probeProviderIDMaxLen {
		jsonErrField(ro.w, http.StatusBadRequest,
			fmt.Sprintf("id exceeds %d characters", probeProviderIDMaxLen), "id")
		return true
	}
	// Reserved path segments are never provider ids (ADR-068 MAJ-002): the
	// generic unknown-provider echo, parameterised by the caller's own id
	// with no id list (CRIT-003).
	if isReservedProviderPathSegment(ro.body.Id) {
		jsonErrField(ro.w, http.StatusBadRequest, fmt.Sprintf("unknown provider %q", ro.body.Id), "id")
		return true
	}

	// ── `auth` (required, closed set) ───────────────────────────────────────
	if ro.body.Auth == "" {
		jsonErrField(ro.w, http.StatusBadRequest, "auth is required", "auth")
		return true
	}
	if !ro.body.Auth.Valid() {
		jsonErrField(ro.w, http.StatusBadRequest,
			fmt.Sprintf("unsupported auth %q", string(ro.body.Auth)), "auth")
		return true
	}

	// ── `model` (optional, 1..256, used verbatim) ───────────────────────────
	ro.pickedModel = ""
	if ro.body.Model != nil {
		ro.pickedModel = *ro.body.Model
		if ro.pickedModel == "" {
			jsonErrField(ro.w, http.StatusBadRequest, "model must not be empty", "model")
			return true
		}
		if len(ro.pickedModel) > probeProviderModelMaxLen {
			jsonErrField(ro.w, http.StatusBadRequest,
				fmt.Sprintf("model exceeds %d characters", probeProviderModelMaxLen), "model")
			return true
		}
	}

	// ── `api_key` — required iff auth is api_key, forbidden with sign_in ────
	ro.apiKey = ""
	if ro.body.ApiKey != nil {
		ro.apiKey = *ro.body.ApiKey
	}
	switch ro.body.Auth {
	case gen.ProbeProviderRequestAuthApiKey:
		if ro.apiKey == "" {
			jsonErrField(ro.w, http.StatusBadRequest, "api_key is required", "api_key")
			return true
		}
	default:
		if ro.apiKey != "" {
			jsonErrField(ro.w, http.StatusBadRequest,
				"api_key must not be sent with auth sign_in", "api_key")
			return true
		}
	}
	return false
}

// resolveEndpoint checks provider admission, resolves its endpoint, and applies the SSRF guard.
func (ro *restAPIHandleOnboardingProbeProvider) resolveEndpoint() bool {
	reqAPIBase := ""
	if ro.body.ApiBase != nil {
		reqAPIBase = strings.TrimSpace(*ro.body.ApiBase)
	}
	reqProtocol := ""
	if ro.body.Protocol != nil {
		reqProtocol = string(*ro.body.Protocol)
	}
	// ADR-067 FR-019/FR-023/FR-035 (T067-12): the SAME admission gate
	// PUT /providers/{id} and the CLI wizard apply, against the catalog this
	// process serves. `id` is a free string on the wire (there is no enum any
	// more), so this is the only thing standing between a typo'd id and a
	// probe fired at a URL nobody asked for.
	if _, admitErr := providers.Admit(ro.body.Id, reqAPIBase, reqProtocol); admitErr != nil {
		field := "id"
		if errors.Is(admitErr, providers.ErrUnknownProvider) && reqAPIBase != "" {
			// The id is unknown AND a base was supplied: what is missing is
			// the protocol, so point the SPA at that field (mirrors PUT).
			field = "protocol"
		}
		jsonErrField(ro.w, http.StatusBadRequest, admitErr.Error(), field)
		return true
	}

	// ── the provider must OFFER the requested auth method (FR-030) ──────────
	// Catalog data decides this, so it is answerable without any network
	// call: a sign-in-only row asked for an api_key, or a key-only row asked
	// for sign-in, is a 400 that names the method — not a probe that fails
	// later for a reason the operator cannot act on. A custom row is not a
	// catalog row, so it declares no auth methods and is never refused here.
	ro.catalogRow, ro.isCatalogRow = providers.CatalogProvider(ro.body.Id)
	// Hosted edition: the same refusal PUT /providers/{id} applies — an
	// api_base on a catalog id is refused unless the operator's SSRF allow
	// list names its host (common.CatalogBaseOverrideRefused).
	if ro.isCatalogRow && providercommon.CatalogBaseOverrideRefused(reqAPIBase) {
		jsonErrField(ro.w, http.StatusBadRequest, onboardingCatalogEndpointRefusedMsg, "api_base")
		return true
	}
	if len(ro.catalogRow.AuthMethods) > 0 && !catalogOffersAuth(ro.catalogRow.AuthMethods, ro.body.Auth) {
		jsonErrField(ro.w, http.StatusBadRequest, probeUnsupportedAuthMsg(ro.body.Auth), "auth")
		return true
	}

	// Issue #800 D1 (orchestrator review round 2): a Bedrock row's endpoint
	// is REGION-derived, never the catalog's flat us-east-1 default — the
	// SAME resolution a real turn's factory construction applies
	// (factory_provider.go's ProtocolBedrock case), reused here for the
	// probe via bedrockProbeRegionResolution. reqAPIBase still wins outright
	// when supplied (a private/VPC endpoint override), matching
	// ProviderUpdateRequest.api_base's own contract.
	if bedrockRegionsRow(ro.catalogRow, ro.isCatalogRow) {
		reqRegion := ""
		if ro.body.Region != nil {
			reqRegion = strings.TrimSpace(*ro.body.Region)
		}
		resolvedBase, _, _, rerr := bedrockProbeRegionResolution(
			ro.catalogRow, reqRegion, reqAPIBase, ro.a.bedrockRuntimeBaseOverride, nil)
		if rerr != nil {
			jsonErrField(ro.w, http.StatusBadRequest, rerr.Error(), "region")
			return true
		}
		ro.baseURL = resolvedBase
	} else {
		ro.baseURL = reqAPIBase
		if ro.baseURL == "" {
			ro.baseURL = providers.APIBaseFor(ro.body.Id)
		}
	}
	if ro.baseURL == "" {
		// Admission passed, so this is a catalog row whose document carries no
		// URL at all — nothing to probe against.
		jsonErr(ro.w, http.StatusBadRequest,
			fmt.Sprintf("unknown provider %q and no endpoint override supplied", ro.body.Id))
		return true
	}

	// SEC-24 / MIN-006: this endpoint is CSRF-exempt and reachable
	// pre-onboarding WITHOUT authentication, and baseURL can come from a
	// caller-supplied `api_base`. Without this gate an attacker could make the
	// server POST/GET to http://169.254.169.254/... (cloud metadata),
	// http://10.x, or localhost:<port>. Resolve + check the host (with
	// DNS-rebinding protection) before ANY outbound call. Redirect-to-internal
	// is additionally caught by the SSRF-safe client passed into FetchModels /
	// ValidateKey below.
	//
	// A blocked base is 422, not a 200 with success=false: the request was
	// well-formed and the server REFUSED it — reporting that as "the provider
	// rejected your key" would send the operator hunting for a credential
	// problem that does not exist.
	if checker := ro.a.endpointChecker(); checker != nil {
		if err := checker.CheckURL(ro.r.Context(), ro.baseURL); err != nil {
			slog.Warn("rest: probe-provider: SSRF blocked endpoint", "error", err)
			jsonErr(ro.w, http.StatusUnprocessableEntity, endpointRefusalMessage(err))
			return true
		}
	}
	return false
}

// executeProbe selects catalog models and executes the sign-in or API-key probe.
func (ro *restAPIHandleOnboardingProbeProvider) executeProbe() {
	// The model list comes from the REGISTRY CATALOG, offline, with zero
	// outbound requests (ADR-067 FR-020/FR-022, US-9.AC1). The `GET /models`
	// pre-fetch that used to run here told us nothing the catalog does not
	// already know, cost a round trip on every keystroke-driven probe, and —
	// on providers whose /models is public, like OpenRouter — reported a 200
	// that proved nothing about the key. An operator-named custom row has no
	// catalog models: it lists none, and the operator types their own slug.
	var models []string
	if ro.isCatalogRow {
		models = catalogModelIDs(ro.catalogRow)
	}

	// An empty list is not a hard failure (the key is still validated below),
	// but it IS observable: the operator gets nothing to pick from. Surface it
	// as a WARN so it does not look like a silent success.
	if len(models) == 0 {
		slog.Warn("rest: probe-provider: provider returned no models",
			"provider", ro.body.Id)
	}

	// ── auth: sign_in (ADR-068 FR-036, CRIT-002) ────────────────────────────
	// Everything above already decided that this provider OFFERS sign-in.
	// What remains is the same two questions the api_key path asks, answered
	// through the vendor's saved login instead of a submitted key: is there a
	// login at all, and does ONE completion with the operator's chosen model
	// succeed.
	if ro.body.Auth == gen.ProbeProviderRequestAuthSignIn {
		result, refusal := ro.a.probeSignIn(ro.r.Context(), ro.catalogRow, ro.isCatalogRow, ro.body.Id, ro.pickedModel, ro.baseURL)
		if refusal != "" {
			jsonErrField(ro.w, http.StatusBadRequest, refusal, "auth")
			return
		}
		writeProbeResult(ro.w, ro.body.Id, result, models)
		return
	}

	// Auth-validation step: use the centralized providers.ValidateKey to probe the key.
	// Some providers (notably OpenRouter) serve GET /models without authentication, so
	// a 200 from /models does NOT prove the key is valid. The classified outcome is
	// returned in the validation field (R-B). Only InvalidKey blocks (Blocks=true).
	// SEC-16: result.RawDetail is server-debug-only; never sent to the client.
	//
	// FR-036 decides WHICH model is exercised, and the answer is never a
	// catalog membership check: an explicit `model` is used verbatim (the
	// probe IS the validation — if the slug is wrong the upstream is the one
	// that says so), and only an absent `model` falls back to the provider's
	// Recommended-for-chat shortlist.
	var probeModels []string
	if ro.isCatalogRow {
		probeModels = recommendedProbeModels(ro.catalogRow)
	}
	if ro.pickedModel != "" {
		probeModels = []string{ro.pickedModel}
	}
	// Issue #800 D1: rewrite each candidate with its cross-region inference
	// profile group prefix (bedrock.ResolveModelID) BEFORE probing — a
	// model that needs the prefix in the selected region 403s as a genuine
	// model-access restriction on the bare id, which is not what "the key
	// works" should have answered. bedrockModelOriginal lets probed_model
	// echo the operator's own pick afterward (see the field's doc comment).
	if bedrockRegionsRow(ro.catalogRow, ro.isCatalogRow) && len(probeModels) > 0 {
		reqRegion := ""
		if ro.body.Region != nil {
			reqRegion = strings.TrimSpace(*ro.body.Region)
		}
		_, resolvedModels, originalByResolved, rerr := bedrockProbeRegionResolution(
			ro.catalogRow, reqRegion, "", ro.a.bedrockRuntimeBaseOverride, probeModels)
		if rerr == nil {
			probeModels = resolvedModels
			ro.bedrockModelOriginal = originalByResolved
		}
		// A region error here was already caught (and answered) in
		// resolveEndpoint, which runs first — this second call can only
		// fail identically, so no second error response is needed.
	}
	result := providers.ValidateKey(ro.r.Context(), providers.ValidateInput{
		ProviderID:   ro.body.Id,
		ProviderName: providers.DisplayName(ro.body.Id),
		BaseURL:      ro.baseURL,
		APIKey:       ro.apiKey,
		Catalog:      models,
		ProbeModels:  probeModels,
		Protocol:     ro.customProbeProtocol(),
	}, ro.a.ssrfChk())
	if orig, ok := ro.bedrockModelOriginal[result.ProbedModel]; ok {
		result.ProbedModel = orig
	}
	slog.Debug("rest: probe-provider: key validation result",
		"provider", ro.body.Id, "outcome", result.Outcome,
		"probed_model", result.ProbedModel, "detail", result.RawDetail)

	writeProbeResult(ro.w, ro.body.Id, result, models)
}

// customProbeProtocol is the protocol an operator-named custom endpoint is
// probed with (issue #2029): the request's own protocol, so an Anthropic
// custom endpoint is asked at /v1/messages like the runtime will. A catalog
// row returns empty — the key check then uses the catalog primary, the pair
// ro.baseURL was resolved from.
func (ro *restAPIHandleOnboardingProbeProvider) customProbeProtocol() catalog.Protocol {
	if ro.isCatalogRow || ro.body.Protocol == nil {
		return ""
	}
	return catalog.Protocol(*ro.body.Protocol)
}

// writeProbeResult renders one ValidationResult as the probe's 200 body
// (R-B / FR-013). Shared by the api_key and sign-in paths so BOTH keep the
// invariant this endpoint's doc comment states: `success` is the complement of
// Blocks(), `probed_model` names the model actually exercised, and `validation`
// is present for non-valid outcomes only (symmetric with Provider /
// OperationResult).
func writeProbeResult(
	w http.ResponseWriter, providerID string, result providers.ValidationResult, models []string,
) {
	probeResp := gen.ProbeProviderResponse{
		Success: !result.Blocks(),
		Models:  &models,
	}
	// FR-029/FR-036: report the model the probe actually exercised, so the
	// SPA can tie the outcome to the exact pick and refuse Finish when the
	// operator changes the model afterwards.
	if result.ProbedModel != "" {
		probeResp.ProbedModel = &result.ProbedModel
	}
	if result.Outcome != providers.OutcomeValid {
		outcomeStr := gen.ProbeProviderResponseValidationOutcome(result.Outcome)
		// Guard: only assign the validation object when the cast is a known wire value.
		if !outcomeStr.Valid() {
			slog.Warn("rest: probe-provider: unrecognized validation outcome; omitting validation field",
				"provider", providerID, "outcome", result.Outcome)
		} else {
			// Assign the generated anonymous field struct directly (matching the two
			// rest.go sites) — binding it to a local first trips the hand-written
			// wire-type linter (Constraint #8).
			probeResp.Validation = &struct {
				Message *string                                    `json:"message,omitempty"`
				Outcome gen.ProbeProviderResponseValidationOutcome `json:"outcome"`
			}{Outcome: outcomeStr}
			if result.Message != "" {
				probeResp.Validation.Message = &result.Message
			}
		}
	}

	if result.Blocks() {
		// The credential was rejected — report failure. The curated message is
		// safe to surface (SEC-16).
		probeResp.Models = nil
		probeResp.Error = &result.Message
	}
	jsonOK(w, probeResp)
}

// ── The sign-in probe (ADR-068 FR-036 / FR-029, CRIT-002) ───────────────────

// probeNotSignedInMsg is the ONLY pre-probe refusal a sign-in probe may
// return: there is no saved vendor login on this machine at all. FR-036 is
// explicit that a sign-in probe "400s only when neither is present" — every
// other answer comes from the completion it then runs, exactly as the api_key
// path's does.
const probeNotSignedInMsg = "not signed in"

// probeSignInUnavailableMsg answers a row that declares `sign_in` but offers
// no mechanism this gateway can exercise: it is not a first-party OAuth owner
// (the device-code rows — the only mechanism since the CLI-backed model
// providers were deleted, WU-24 founder 2026-10-14). That is any operator-
// named custom row, which is not a catalog row and so declares no mechanism
// at all, and any catalog row the gate does not own.
//
// It is deliberately NOT "not signed in": whether the operator has an account
// is unknown here, and guessing would send them to sign in again and again
// against a probe that could never go green.
const probeSignInUnavailableMsg = "sign-in cannot be probed for this provider"

// signInProbeTimeout bounds the ONE completion a sign-in probe runs. It is
// wider than probeCompletion's 15s to absorb a cold first call on a
// subscription backend.
const signInProbeTimeout = 90 * time.Second

// probeSignIn runs the `auth: sign_in` half of POST /onboarding/probe-provider.
//
// Which rows probe is a fixed structural fact (providers.OAuthEntryOwner),
// never a hardcoded id list: a first-party OAuth owner — a device-code row
// whose access token lives in Omnipus' encrypted credential store. The probe
// is one ordinary completion carrying that token, classified by the same
// providers.ValidateKey the api_key path uses. The former subprocess and
// auth.json-reuse mechanisms were deleted with the CLI-backed model
// providers (WU-24, founder 2026-10-14).
//
// Returns (result, refusal). A non-empty refusal is a 400 on field `auth` and
// the result is meaningless; an empty refusal means a completion ran and its
// result is the answer.
func (a *restAPI) probeSignIn(
	ctx context.Context,
	row catalog.Provider, isCatalogRow bool,
	providerID, pickedModel, baseURL string,
) (providers.ValidationResult, string) {
	// FR-036 decides WHICH model is exercised identically for both auth
	// methods: the operator's pick verbatim, absent → the row's first
	// Recommended-for-chat catalog model.
	model := pickedModel
	if model == "" && isCatalogRow {
		if rec := recommendedProbeModels(row); len(rec) > 0 {
			model = rec[0]
		}
	}
	displayName := providers.DisplayName(providerID)

	ctx, cancel := context.WithTimeout(ctx, signInProbeTimeout)
	defer cancel()

	switch {
	case providers.OAuthEntryOwner(providerID):
		store, err := a.resolveSignInCredStore()
		if err != nil {
			slog.Warn("rest: probe-provider: encrypted sign-in store unavailable",
				"provider", providerID, "error", err)
			return providers.ValidationResult{}, probeSignInUnavailableMsg
		}
		oauthCfg, err := signInRefreshOAuthConfig(providerID)
		if err != nil {
			slog.Warn("rest: probe-provider: sign-in refresh configuration unavailable",
				"provider", providerID, "error", err)
			return providers.ValidationResult{}, probeSignInUnavailableMsg
		}
		tokenSource := newStoreOAuthTokenSource(providerID, store, oauthCfg)
		token, _, err := tokenSource()
		if err != nil {
			if errors.Is(err, providers.ErrProviderNeedsSignIn) {
				return providers.ValidationResult{}, probeNotSignedInMsg
			}
			slog.Warn("rest: probe-provider: encrypted sign-in token unavailable",
				"provider", providerID, "error", err)
			return providers.ValidationResult{}, probeSignInUnavailableMsg
		}
		a.reRegisterOAuthSensitiveValues(store)
		var probeModels []string
		if model != "" {
			probeModels = []string{model}
		}
		result := providers.ValidateKey(ctx, providers.ValidateInput{
			ProviderID:   providerID,
			ProviderName: displayName,
			BaseURL:      baseURL,
			APIKey:       token,
			ProbeModels:  probeModels,
		}, a.ssrfChk())
		slog.Debug("rest: probe-provider: encrypted sign-in token probe result",
			"provider", providerID, "outcome", result.Outcome,
			"probed_model", result.ProbedModel, "detail", result.RawDetail)
		return result, ""

	default:
		return providers.ValidationResult{}, probeSignInUnavailableMsg
	}
}
