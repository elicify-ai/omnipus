// rest_providers.go: LLM provider catalog, keys, and dependents

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	providers_pkg "github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	providercommon "github.com/elicify-ai/omnipus/pkg/providers/common"
)

// isSeedTemplateRow reports whether a providers[] entry is a fresh-install
// TEMPLATE rather than something the operator configured (ADR-067 FR-029).
//
// The test used to be `Provider == ""`, because seed templates carried no
// provider identity at all. ADR-067 FR-011 made the provider id mandatory —
// a row IS the pair (provider, model) — so identity no longer distinguishes
// them. What does is that a template names a provider and supplies NOTHING
// with which to reach it: no credential, no endpoint, no model list, no PUT
// stamp and no auth method. The moment any of those is present, an operator
// has touched the row and it is a configuration.
// anonRedactedDependents returns the provider's real dependent list for an
// authenticated caller and an EMPTY (never nil) list for an anonymous one.
//
// C1: `dependents` enumerates every agent id and name bound to the provider —
// the operator's roster, which an unauthenticated reader has no business
// enumerating. Provider.yaml marks the field required with "always present
// (empty array when none)", so the anonymous answer is `[]`, which is
// contract-valid and indistinguishable from a provider nothing depends on.
func anonRedactedDependents(authed bool, cfg *config.Config, providerID string) []gen.ProviderDependent {
	if !authed {
		return []gen.ProviderDependent{}
	}
	return computeProviderDependents(cfg, providerID)
}

// --- Providers ---

// HandleProviders handles GET/PUT/POST /api/v1/providers and sub-paths.
func (a *restAPI) HandleProviders(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	sub := strings.TrimPrefix(path, "/api/v1/providers")
	sub = strings.TrimPrefix(sub, "/")

	switch {
	case r.Method == http.MethodGet && sub == "":
		a.listProvidersHTTP(w, r)
	case r.Method == http.MethodDelete && isReservedProviderPathSegment(sub):
		a.deleteReservedProviderPathHTTP(w, r, path)
	case r.Method == http.MethodDelete && sub != "" && !strings.Contains(sub, "/"):
		a.deleteProviderHTTP(w, r, sub)
	case r.Method == http.MethodPut && sub != "" && !strings.HasSuffix(sub, "/test"):
		a.putProviderHTTP(w, r, sub)
	case r.Method == http.MethodPost && strings.HasSuffix(sub, "/sign-in"),
		r.Method == http.MethodGet && strings.HasSuffix(sub, "/sign-in/status"),
		r.Method == http.MethodPost && strings.HasSuffix(sub, "/sign-in/poll"),
		r.Method == http.MethodDelete && strings.HasSuffix(sub, "/sign-in"):
		a.postProviderSignInHTTP(w, r, sub, path)
	case r.Method == http.MethodPost && strings.HasSuffix(sub, "/entitlement"):
		a.postProviderEntitlementHTTP(w, r, sub)
	case r.Method == http.MethodPost && strings.HasSuffix(sub, "/test"):
		a.postProviderTestHTTP(w, r, sub)
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// listProvidersHTTP serves the HandleProviders route `r.Method == http.MethodGet && sub == ""`.
// Return the CONFIGURED providers only (ADR-068 FR-011a, resolution
// #16), enriched with upstream available models for OpenAI-compatible
// providers. The seeded cfg.Providers templates (pkg/config/defaults.go
// — model + api_base, no `provider` identity, no credential ref) are
// NOT rows: a row the operator never created is not theirs to manage,
// and the SPA used to have to filter the ~10 permanent "disconnected"
// template rows out of every list. A row is configured when it
// carries a `provider` identity — PUT /providers/{id} and onboarding
// completion stamp it on every row they write (template or new), and
// ADR-067 makes it the only provider identity.
//
// C1 — AUTHORIZATION. This branch is the one branch of HandleProviders
// that used to carry no gate at all. The shared route is registered
// withOptionalAuth (an anonymous caller passes straight through), and
// every sibling verb carries its own inline gate — PUT and /test gate
// on onboardingDone, the five sign-in routes gate on FR-050, DELETE
// 401s unconditionally — so the list, and only the list, stayed
// anonymous forever. On a fully onboarded production gateway an
// unauthenticated GET returned the whole provider inventory, each
// row's status and updated_at, the full `dependents` list (every agent
// id and name referencing the provider) and — once T068-14 wired
// cheapSignInRowStatus into this branch — the `account_label` of the
// operator's live ChatGPT/xAI session. contracts/openapi.yaml has
// always declared `security: [BearerAuth: []]` for listProviders, so
// implementation and contract disagreed; this restores the contract.
//
// The gate is requireAuthOutsideOnboarding, the same FR-050 shape the
// sibling branches use (fail-closed on unknown onboarding state — see
// preAuthOnboardingWindowOpen, M3) rather than an unconditional 401,
// so an onboarding client that has no admin account to authenticate
// as is not locked out of a read the wizard may need.
//
// What an ANONYMOUS caller gets is deliberately reduced (see
// `authed` below): never account_label, and never dependents. The
// SPA needs neither pre-auth — the wizard reads the catalog
// (GET /providers/catalog) and POSTs /onboarding/probe-provider;
// fetchProviders (src/lib/api.ts) is called only by the Settings
// screens, which run authenticated.
func (a *restAPI) listProvidersHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.requireAuthOutsideOnboarding(w, r) {
		return
	}
	// `authed` decides the row REDUCTION below, and must recognise the
	// same principals the gate above accepted — otherwise an
	// env-token-authenticated headless caller would pass the gate and
	// then be served the anonymous, redacted rows.
	authed := a.requestPrincipalAuthenticated(r)
	if !authed {
		// Pre-onboarding anonymous reads get a ceiling; this branch fans
		// out to a live upstream /models fetch per configured provider.
		// Authenticated callers are not limited here (see
		// providerListAnonLimiter's doc comment in rest_auth.go).
		ip := clientIP(r)
		if !providerListAnonLimiter.allow(ip) {
			retryAfter := providerListAnonLimiter.retryAfter(ip)
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			jsonErr(w, http.StatusTooManyRequests,
				fmt.Sprintf("rate limit exceeded, retry after %d seconds", retryAfter))
			return
		}
	}
	cfg := a.agentLoop.GetConfig()
	agg := a.aggregateProviderRows(cfg)
	providers := make([]gen.Provider, 0, len(agg.order))
	for _, name := range agg.order {
		providers = append(providers, a.providerWireRow(r.Context(), authed, cfg, agg, name))
	}
	jsonOK(w, providers)
}

// providerCredentialRefError builds the operator-facing cred error for one
// provider row's unresolvable api_key_ref, naming the EXACT reference so the
// row says which secret to fix (#1277, founder decision 2026-10-12) — never
// the secret value. The classified classes mirror
// describeCredentialResolutionError; the ref prefix is what that helper's
// messages lacked.
func providerCredentialRefError(ref string, err error) string {
	var entryAuth *credentials.EntryAuthError
	if errors.As(err, &entryAuth) {
		return fmt.Sprintf("credential reference %q is unreadable (failed authentication) — re-enter the API key", ref)
	}
	var notFound *credentials.NotFoundError
	if errors.As(err, &notFound) {
		return fmt.Sprintf("credential reference %q is missing from the credential vault — re-enter the API key", ref)
	}
	return fmt.Sprintf("credential reference %q: %s", ref, describeCredentialResolutionError(err))
}

// providerAggregate is what the GET list collects from the configured provider rows
// before building the wire rows: first row, user models, resolved keys, credential
// errors, latest update stamp and auth method per provider, in first-seen order.
type providerAggregate struct {
	userModels map[string][]string
	apiKeys    map[string]string
	credErrors map[string]string
	updatedAt  map[string]*time.Time
	authMethod map[string]string
	firstRow   map[string]*config.ModelConfig
	order      []string
}

// aggregateProviderRows folds cfg.Providers into a providerAggregate, skipping seed
// templates that were never configured (FR-029).
func (a *restAPI) aggregateProviderRows(cfg *config.Config) providerAggregate {
	agg := providerAggregate{
		userModels: make(map[string][]string),
		apiKeys:    make(map[string]string),
		credErrors: make(map[string]string),
		updatedAt:  make(map[string]*time.Time),
		authMethod: make(map[string]string),
		firstRow:   make(map[string]*config.ModelConfig),
		order:      make([]string, 0),
	}
	// agg.userModels holds the operator-supplied catalog slugs for
	// providers that have no live /models endpoint (UAT model-catalog fix).
	// agg.credErrors holds an operator-facing message, keyed by provider
	// name, for the case where a.resolveCredentialRef failed for a reason
	// WORSE than "ref not found" (locked/undecryptable vault) — see
	// describeCredentialResolutionError. Without this, that case and "no key
	// configured at all" were both reported as plain status=disconnected,
	// indistinguishable to the operator viewing Settings/Providers.
	// agg.updatedAt / agg.authMethod carry the ADR-068 row fields
	// (T068-08): the latest PUT stamp across the provider's rows (MAJ-015,
	// the picker's Recent ordering key) and the row's auth method
	// (api_key unless a sign_in row exists — T068-14 wires the sign-in
	// status/account_label on top of this).
	// agg.firstRow is the representative config row for each
	// provider — the first non-template one, which carries the
	// custom/protocol/api_base identity ADR-067 FR-020 and FR-039 read
	// to decide where this row's model list comes from.
	seen := make(map[string]struct{})
	for _, m := range cfg.Providers {
		if isSeedTemplateRow(m) {
			continue // never configured — not a row (FR-029)
		}
		providerName := m.Provider
		if _, exists := seen[providerName]; !exists {
			seen[providerName] = struct{}{}
			agg.order = append(agg.order, providerName)
			agg.firstRow[providerName] = m
		}
		if m.UpdatedAt != nil {
			if cur := agg.updatedAt[providerName]; cur == nil || m.UpdatedAt.After(*cur) {
				agg.updatedAt[providerName] = m.UpdatedAt
			}
		}
		if agg.authMethod[providerName] == "" && m.AuthMethod != "" {
			agg.authMethod[providerName] = m.AuthMethod
		}
		if len(m.Models) > 0 {
			agg.userModels[providerName] = append(agg.userModels[providerName], m.Models...)
		}
		// Resolve API key for upstream model fetching. The credential STORE is
		// the SOLE authority for a row with an api_key_ref (#1277): the process
		// environment only ever mirrors the store (InjectFromConfig writes it
		// from the vault and never unsets), so a stale mirror — a value left
		// from before the entry was deleted or emptied — must never promote the
		// row to "connected". A missing or unreadable reference is the row's
		// cred error, naming the exact ref; an entry that exists but stores an
		// empty value is "not configured" (disconnected) — not an error state.
		if _, hasKey := agg.apiKeys[providerName]; !hasKey && m.APIKeyRef != "" {
			if v, err := a.resolveCredentialRef(m.APIKeyRef); err != nil {
				slog.Warn("rest: could not resolve provider credential", "ref", m.APIKeyRef, "error", err)
				agg.credErrors[providerName] = providerCredentialRefError(m.APIKeyRef, err)
			} else if strings.TrimSpace(v) != "" {
				agg.apiKeys[providerName] = v
			}
		}
	}
	return agg
}

// providerWireRow builds one GET-list row for a configured provider from the aggregate.
func (a *restAPI) providerWireRow(ctx context.Context, authed bool, cfg *config.Config, agg providerAggregate, name string) gen.Provider {
	// ADR-067 FR-020 (T067-10): the model list's source is decided
	// by the row's locality, not by whether a vendor base URL is
	// hardcoded anywhere. A `locality = cloud` row lists the
	// CATALOG's models with no outbound call at all (US-9.AC1 —
	// the list is instant and works offline); only a
	// `locality = local` row is listed live, because nothing but
	// that machine knows what has been pulled onto it (US-9.AC3).
	src := a.resolveProviderRow(name, agg.firstRow[name])
	models, modelFetchWarning := a.providerModelList(
		ctx, name, src, agg.apiKeys[name], agg.userModels[name])
	// "Has a live /models endpoint" means "the gateway fills this
	// list, so the SPA must not present it as an editable slug
	// list". A custom endpoint never qualifies — its catalogue IS
	// the operator's slugs. APIBaseFor reads the process catalog,
	// which the gateway installs from the very document
	// resolveProviderRow read (providers.SetCatalog at boot), so
	// the two agree on every real installation.
	hasEndpoint := !src.custom && providers_pkg.APIBaseFor(name) != ""
	// FR-104: report Connected only when the provider's API key resolves to
	// a non-empty credential. agg.apiKeys is populated above for every
	// provider that has either a resolvable api_key_ref or an inline api_key;
	// absence from the map means no key was found.
	status := gen.ProviderStatusDisconnected
	if _, hasKey := agg.apiKeys[name]; hasKey {
		status = gen.ProviderStatusConnected
	}
	// ADR-068 FR-043 / ADR-067 FR-016: a configured row whose id the
	// served catalog does not contain is unknown-provider, with the
	// generic text parameterised by the operator's own id (the id is
	// user data, not a trace — CRIT-003) and an empty model list
	// (S67 Q4). Classified only when a catalog document is actually
	// loaded, and never for a custom row — an operator-named
	// endpoint is not in the catalog BY DESIGN (FR-035, X-13); an
	// absent catalog (E7) never turns every row unknown.
	var unknownProviderMsg string
	if src.unknownProvider() {
		status = gen.ProviderStatusUnknownProvider
		unknownProviderMsg = fmt.Sprintf("unknown provider %q", name)
		models = []string{}
	}
	// ADR-068 FR-034 (T068-14 gap fix): a configured sign_in row's
	// real status/account_label, using ONLY the cheap local check —
	// no vendor fan-out for a background list render. Skipped when
	// unknown-provider already won above (nothing to look up for an
	// id the catalog does not carry).
	//
	// C1: skipped entirely for an ANONYMOUS caller. account_label is
	// the operator's own vendor account identifier (Provider.yaml:
	// "account identifier of the signed-in session") and must never
	// reach an unauthenticated response — not redacted downstream,
	// not fetched at all, so the anonymous path also stops touching
	// the credential store to peek stored OAuth material.
	var signInAccountLabel *string
	if authed && unknownProviderMsg == "" && agg.authMethod[name] == config.AuthMethodSignIn {
		if signInState, label, known := a.cheapSignInRowStatus(name); known {
			status = signInState
			if label != "" {
				labelCopy := label
				signInAccountLabel = &labelCopy
			}
		}
	}
	hasEndpointCopy := hasEndpoint
	// ADR-068 T068-08: the row's auth method comes from the config row
	// (closed set api_key | sign_in — Validate rejects anything else);
	// api_key when unset. account_label is populated above when the
	// cheap sign-in status check found a signed_in/expired session.
	authMethod := gen.ProviderAuthMethodApiKey
	if agg.authMethod[name] == config.AuthMethodSignIn {
		authMethod = gen.ProviderAuthMethodSignIn
	}
	p := gen.Provider{
		Id:                name,
		Name:              name,
		Status:            status,
		Models:            models,
		HasModelsEndpoint: &hasEndpointCopy,
		// ADR-068 FR-012 (T068-08): dependents/backs_default are
		// advisory here; T068-09's DELETE recomputes them under
		// configMu and its response is authoritative (MAJ-018).
		AuthMethod:   authMethod,
		AccountLabel: signInAccountLabel,
		// C1: `dependents` names every agent that references this
		// provider — the operator's roster. Provider.yaml requires
		// the field, so an anonymous caller gets the empty array
		// rather than a missing key: contract-valid, and it tells an
		// unauthenticated reader nothing about who runs here.
		Dependents:   anonRedactedDependents(authed, cfg, name),
		BacksDefault: providerBacksDefault(cfg, name),
		UpdatedAt:    agg.updatedAt[name],
		// ADR-067 identity fields (T067-10): the wire row now
		// carries what the catalog says about it, so the SPA never
		// has to re-derive protocol, locality or grouping.
		Protocol: providerWireProtocol(src.protocol),
		Locality: providerWireLocality(src.locality),
	}
	if src.custom {
		customCopy := true
		p.Custom = &customCopy
	}
	// Issue #800 (Bedrock region contract): echo the row's own selected
	// region — the representative config row's persisted `region`, when
	// set. Ignored (never rendered) for a provider whose catalog entry
	// carries no `regions` would be the ideal gate, but the field is
	// harmless data on any other row, so it is simply echoed verbatim.
	if firstRow := agg.firstRow[name]; firstRow != nil && firstRow.Region != "" {
		regionCopy := firstRow.Region
		p.Region = &regionCopy
	}
	if src.known {
		if company := src.row.Company; company != "" {
			companyCopy := company
			p.Company = &companyCopy
		}
		if display := src.row.Name; display != "" {
			displayCopy := display
			p.DisplayName = &displayCopy
		}
	}
	if modelFetchWarning != "" {
		p.Warning = &modelFetchWarning
	}
	switch {
	case unknownProviderMsg != "":
		// unknown-provider wins over the credential-derived states: a
		// key for a provider that does not exist is not "connected".
		p.Error = &unknownProviderMsg
	case status != gen.ProviderStatusConnected:
		// A credential-resolution failure worse than "not configured"
		// (locked/undecryptable vault) is reported as status=error with
		// the classified remediation message, instead of a plain
		// "disconnected" indistinguishable from a provider whose key was
		// never entered (Task 3 fix).
		if credErrMsg, ok := agg.credErrors[name]; ok {
			p.Status = gen.ProviderStatusError
			p.Error = &credErrMsg
		} else if agg.authMethod[name] == config.AuthMethodSignIn {
			// H1: a row saved with sign_in on a provider that cannot sign
			// in (before the PUT gate existed) never connects — say where
			// the sign-in really lives instead of a silent "disconnected".
			if msg := a.misplacedSignInRowMsg(name); msg != "" {
				p.Error = &msg
			}
		}
	}
	return p
}

// deleteReservedProviderPathHTTP serves the HandleProviders route `r.Method == http.MethodDelete && isReservedProviderPathSegment(sub)`.
// DELETE on a reserved path segment ("catalog", "model-capabilities";
// "default-model" normally dispatches to its own route first) — the
// reserved literals are never provider ids, so there is nothing to
// delete: 404, per the MAJ-002 scenario rows.
func (a *restAPI) deleteReservedProviderPathHTTP(w http.ResponseWriter, r *http.Request, path string) {
	jsonErr(w, http.StatusNotFound, "provider not found")
}

// deleteProviderHTTP serves the HandleProviders route `r.Method == http.MethodDelete && sub != "" && !strings.Contains(sub, "/")`.
// DELETE /api/v1/providers/{id} (T068-09, ADR-068 FR-010/FR-011,
// rest_providers_delete.go). The shared dispatcher is registered
// withOptionalAuth, so the verb carries its own authorization gate
// inline (FR-042/MAJ-007): requireAdminAuthz (RequireNotBypass →
// 503 under dev-mode bypass) here, and the unconditional 401 for an
// unauthenticated caller inside deleteProvider — no pre-onboarding
// exception.
func (a *restAPI) deleteProviderHTTP(w http.ResponseWriter, r *http.Request, sub string) {
	providerID := sub
	a.requireAdminAuthz(func(w http.ResponseWriter, r *http.Request) {
		a.deleteProvider(w, r, providerID)
	})(w, r)
}

// putProviderHTTP serves the HandleProviders route `r.Method == http.MethodPut && sub != "" && !strings.HasSuffix(sub, "/test")`.
// O5: rate limit FIRST, before any other work on this branch. FR-050
// keeps this route reachable with no credential while onboarding is
// incomplete (see requireAuthOutsideOnboarding below), and it is one
// of the most expensive requests the gateway serves — an outbound
// ValidateKey call, a config.json rewrite, and then
// triggerReloadAndWaitOutcome, which rebuilds the ENTIRE agent
// registry synchronously and holds the response until it confirms.
// With no ceiling at all, one anonymous client could keep a fresh
// install in permanent rebuild churn. The limiter is the only bound
// on that caller, so nothing may run ahead of it.
// providerPut carries one PUT /api/v1/providers/{id} request through its stages.
// Each stage writes its own error response and returns false to stop.
type providerPut struct {
	w               http.ResponseWriter
	r               *http.Request
	cfg             *config.Config
	providerID      string
	req             gen.ProviderUpdateRequest
	validateEnabled bool
	wantsSignIn     bool
	reqAPIBase      string
	reqProtocol     string
	// reqRegion is issue #800's own field (Bedrock region contract): the
	// per-provider-row selected region, persisted verbatim when non-empty.
	reqRegion   string
	isCustomRow bool
	// storedIdentity is set only when admission filled an omitted
	// api_base/protocol from the stored custom row (#1639, ruling B). The
	// write re-checks that row under configMu and refuses with 409 when it
	// was removed or changed in between (ruling rule 5).
	storedIdentity *storedCustomIdentity
	// newRowPlaceholderModel is true when a new row was saved without a model
	// and its catalog row offers none, so req.Model holds the stored
	// "default" placeholder — a value the key check must never probe with
	// (issue #2029); ValidateKey then picks its own candidate.
	newRowPlaceholderModel bool

	keyChanged          bool
	putValidationResult providers_pkg.ValidationResult
	credRefName         string
	userModelsJSON      []any
	putStamp            time.Time
}

// putProviderHTTP serves PUT /api/v1/providers/{id}: admit, resolve, validate the key,
// store it, persist the row, respond. Stages are in stage order below.
func (a *restAPI) putProviderHTTP(w http.ResponseWriter, r *http.Request, sub string) {
	p, ok := a.providerPutAdmit(w, r, sub)
	if !ok {
		return
	}
	if !a.providerPutResolveExisting(p) {
		return
	}
	if !a.providerPutCheckEndpoint(p) {
		return
	}
	if !a.providerPutValidateKey(p) {
		return
	}
	if !a.providerPutStoreKeyAndModels(p) {
		return
	}
	if !a.providerPutPersist(p) {
		return
	}
	a.providerPutRespond(p)
}

// providerPutAdmit rate-limits, checks the id, authenticates, decodes and admits the request.
func (a *restAPI) providerPutAdmit(w http.ResponseWriter, r *http.Request, sub string) (*providerPut, bool) {
	p := &providerPut{w: w, r: r}
	if !rateLimitAllows(w, r, providerConfigWriteLimiter) {
		return nil, false
	}
	// PUT /api/v1/providers/{id} — update or insert a provider entry.
	// Reserved path segments are never provider ids (MAJ-002): reject
	// BEFORE auth-gating or decoding so no request shape can upsert a
	// provider named "catalog" / "default-model" / "model-capabilities".
	if isReservedProviderPathSegment(sub) {
		jsonErrField(w, http.StatusBadRequest,
			fmt.Sprintf("unknown provider %q", sub), "id")
		return nil, false
	}
	// O16: reject an id containing a path separator BEFORE it can ever
	// be written. DELETE /api/v1/providers/{id} only matches
	// `!strings.Contains(sub, "/")` (see the MethodDelete case above),
	// so a row this PUT let through with a "/" in its id — e.g.
	// PUT /api/v1/providers/a/b, where sub == "a/b" — could be created
	// but could never be routed to a DELETE again; the row became
	// permanently stuck in config.json. validateEntityID also rejects
	// ".." and NUL, both equally unwelcome in a value that ends up as a
	// providers[].provider string and a "<id>_API_KEY" credential ref.
	if err := validateEntityID(sub); err != nil || len(sub) > maxProviderIDLen {
		jsonErrField(w, http.StatusBadRequest, "invalid provider id", "id")
		return nil, false
	}
	// Allow unauthenticated access during onboarding so the wizard can
	// configure the provider before the admin user exists. M3: the window
	// closes on an unknown onboarding state as well as a complete one —
	// see preAuthOnboardingWindowOpen (rest_auth.go).
	if !a.requireAuthOutsideOnboarding(w, r) {
		return nil, false
	}
	// Re-auth gate (Spec-6 FR-12.2 / FR-6.6): a model/provider API-key mutation
	// is a sensitive HTTP-layer settings change and requires the single-use
	// re-auth consent token — the same gate the Integrations PUT enforces.
	// Skipped only during onboarding (no authenticated user yet), where the
	// provider is configured before any password exists. When a user IS in
	// context (post-onboarding edits), the token is mandatory.
	if reauthUser, ok := r.Context().Value(UserContextKey{}).(*config.UserConfig); ok && reauthUser != nil {
		if !a.requireReAuth(w, r, reauthUser.Username) {
			return nil, false
		}
	}
	p.providerID = sub
	p.validateEnabled = a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidate(w, r, "ProviderUpdateRequest", &p.req, p.validateEnabled) {
		return nil, false
	}
	// ADR-068 (T068-14 gap fix; contracts/components/schemas/
	// ProviderUpdateRequest.yaml `auth_method`): sign_in is accepted only
	// for a provider whose catalog row declares it, and must not be
	// combined with api_key. Reuses signInMethodFor — the same helper
	// the five sign-in routes gate on — so this PUT and POST
	// .../sign-in never disagree about which providers support sign-in.
	p.wantsSignIn = p.req.AuthMethod != nil && *p.req.AuthMethod == gen.ProviderUpdateRequestAuthMethodSignIn
	if p.wantsSignIn {
		if p.req.ApiKey != nil && *p.req.ApiKey != "" {
			jsonErrField(w, http.StatusBadRequest,
				"auth_method sign_in must not be combined with api_key", "auth_method")
			return nil, false
		}
		if _, ok := a.signInMethodFor(p.providerID); !ok {
			// H1: name the row that CAN sign in when the catalog has one
			// (e.g. OpenAI sign-in lives on ChatGPT (subscription)).
			jsonErrField(w, http.StatusBadRequest, a.signInRefusalMsg(p.providerID), "auth_method")
			return nil, false
		}
	}
	// Bounds enforcement (M-slug): cap the model list inline so the limits
	// hold even when schema validation is skipped (validate_inbound=false is
	// the default). Mirrors the inline name/description caps in
	// rest_workspaces.go. dedupeNonEmpty applies no maxItems / length cap.
	if p.req.Models != nil {
		const maxModels = 500
		const maxSlugLen = 256
		if len(*p.req.Models) > maxModels {
			jsonErr(w, http.StatusBadRequest, fmt.Sprintf("models exceeds %d entries", maxModels))
			return nil, false
		}
		for _, slug := range *p.req.Models {
			if len(slug) > maxSlugLen {
				jsonErr(w, http.StatusBadRequest, fmt.Sprintf("model slug exceeds %d characters", maxSlugLen))
				return nil, false
			}
		}
	}
	// ADR-067 FR-019 / FR-035 (T067-10): catalog admission. The id the
	// operator typed is either a catalog row (accepted unless the
	// catalog itself marks it unsupported, with the catalog's own
	// reason), or an operator-named CUSTOM endpoint — accepted only
	// when it carries both halves of what it takes to reach one, an
	// api_base and one of the two protocols a base URL fully
	// describes. Anything else is an unknown provider, and saying so
	// here is the difference between an obvious 400 and a row that
	// looks saved and never resolves a model.
	p.reqAPIBase = derefStr(p.req.ApiBase)
	p.reqProtocol = derefStr((*string)(p.req.Protocol))
	p.reqRegion = derefStr(p.req.Region)
	var admitErr error
	p.isCustomRow, admitErr = providerAdmission(a.providerCatalog, p.providerID, p.reqAPIBase, p.reqProtocol)
	if errors.Is(admitErr, providers_pkg.ErrUnknownProvider) && a.providerPutFillStoredCustomIdentity(p) {
		// #1639 (architect ruling B): an existing custom row keeps its
		// stored base/protocol when the request leaves them out; admit the
		// combined pair through the same shared rule.
		p.isCustomRow, admitErr = providerAdmission(a.providerCatalog, p.providerID, p.reqAPIBase, p.reqProtocol)
	}
	if admitErr != nil {
		field := "id"
		if errors.Is(admitErr, providers_pkg.ErrUnknownProvider) && p.reqAPIBase != "" {
			// The id is unknown AND a base was supplied: what is
			// missing is the protocol, so point the SPA at that field.
			field = "protocol"
		}
		jsonErrField(w, http.StatusBadRequest, admitErr.Error(), field)
		return nil, false
	}
	// A catalog row speaks only the protocols the catalog lists for it. A
	// protocol it does not offer is refused before anything is saved, so a
	// caller cannot relabel a cloud row as a local one (the address check
	// treats a local row as loopback by definition).
	if !p.isCustomRow && !catalogOffersProtocol(a.providerCatalog, p.providerID, p.reqProtocol) {
		jsonErrField(w, http.StatusBadRequest, providerProtocolNotOfferedMsg, "protocol")
		return nil, false
	}
	// Hosted edition: a catalog id keeps the catalog's endpoint. An api_base
	// on one is refused, not ignored, so the caller learns the save did not
	// do what was asked; only a host the operator's SSRF allow list names is
	// accepted (common.CatalogBaseOverrideRefused). Local mode keeps the
	// documented override (ProviderUpdateRequest.api_base).
	if !p.isCustomRow && providercommon.CatalogBaseOverrideRefused(p.reqAPIBase) {
		jsonErrField(w, http.StatusBadRequest,
			providerCatalogEndpointRefusedMsg, "api_base")
		return nil, false
	}
	return p, true
}

// usableStoredAPIBase returns a stored row's api_base, or "" when the hosted
// edition ignores it: a catalog id whose override the operator's SSRF allow
// list does not name — what a planted row looks like (resolveRow ignores the
// same base at run time).
// providerCatalogEndpointRefusedMsg is the 400 for an api_base on a catalog
// id where the hosted endpoint guard refuses it.
const providerCatalogEndpointRefusedMsg = "This provider's address can't be changed. " +
	"To use a different address, add it as a custom provider."

// providerProtocolNotOfferedMsg is the 400 for a protocol the catalog does not
// list for a built-in provider.
const providerProtocolNotOfferedMsg = "This provider does not support the connection type that was sent. " +
	"To use a different type, add it as a custom provider."

// catalogProtocol is the catalog's primary protocol for a built-in provider,
// or "" when the catalog does not know the id.
func catalogProtocol(cat *catalog.Catalog, id string) catalog.Protocol {
	if cat == nil {
		return ""
	}
	if row, ok := cat.Provider(id); ok {
		return row.Protocol
	}
	return ""
}

// catalogOffersProtocol reports whether a built-in provider may be saved with
// protocol. An empty protocol, an unknown id and a missing catalog are not
// refused here: the admission step owns those answers.
func catalogOffersProtocol(cat *catalog.Catalog, id, protocol string) bool {
	protocol = strings.TrimSpace(protocol)
	if protocol == "" || cat == nil {
		return true
	}
	row, ok := cat.Provider(id)
	if !ok {
		return true
	}
	if row.Protocol == catalog.Protocol(protocol) {
		return true
	}
	for _, e := range row.Protocols {
		if e.Protocol == catalog.Protocol(protocol) {
			return true
		}
	}
	return false
}

func usableStoredAPIBase(providerID, apiBase string, custom bool) string {
	if !custom && providers_pkg.IsCatalogProvider(providerID) && providercommon.CatalogBaseOverrideRefused(apiBase) {
		return ""
	}
	return apiBase
}

// providerPutCheckEndpoint runs the SSRF address check on the endpoint this
// save points the row at — on EVERY write that sets an api_base, with or
// without a key (the key-change probe below used to be the only check, so a
// keyless save could repoint a row anywhere), and on hosted on every write
// whatever its source (request, stored row, catalog), because the hosted
// guard is on regardless of sandbox.ssrf. No checker (local mode, sandbox.ssrf
// off) keeps today's behaviour.
func (a *restAPI) providerPutCheckEndpoint(p *providerPut) bool {
	checker := a.endpointChecker()
	if checker == nil {
		return true
	}
	base := p.reqAPIBase
	if base == "" && providercommon.EndpointGuardActive() {
		for _, m := range p.cfg.Providers {
			if m.IsVirtual() || strings.TrimSpace(m.Provider) != p.providerID {
				continue
			}
			base = usableStoredAPIBase(p.providerID, strings.TrimSpace(m.APIBase), m.Custom)
			break
		}
		if base == "" {
			base = providers_pkg.APIBaseFor(p.providerID)
		}
	}
	if base == "" {
		return true
	}
	// A local row (Ollama, vLLM, a loopback or private custom host) is
	// loopback by definition. In core, sandbox.ssrf on must not refuse it
	// here: that is today's behaviour for a keyless save. Only the hosted
	// guard has no local exception.
	// A catalog row's protocol is the catalog's, never the caller's.
	localityProtocol := catalog.Protocol(p.reqProtocol)
	if !p.isCustomRow {
		localityProtocol = catalogProtocol(a.providerCatalog, p.providerID)
	}
	if !providercommon.EndpointGuardActive() &&
		catalog.DeriveLocality(p.providerID, localityProtocol, p.isCustomRow, base) == catalog.LocalityLocal {
		return true
	}
	if err := checker.CheckURL(p.r.Context(), base); err != nil {
		slog.Warn("rest: PUT provider: endpoint refused by the SSRF guard",
			"provider", p.providerID, "error", err)
		jsonErr(p.w, http.StatusUnprocessableEntity, endpointRefusalMessage(err))
		return false
	}
	return true
}

// storedCustomIdentity is the stored custom row's base and protocol that a
// PUT's admission relied on (#1639, architect ruling B).
type storedCustomIdentity struct {
	apiBase  string
	protocol string
}

// errProviderRowChanged aborts a fallback-admitted provider write whose
// stored custom row was removed or changed after admission (ruling rule 5).
var errProviderRowChanged = errors.New("provider was removed or changed; reload")

// providerPutFillStoredCustomIdentity fills an omitted or empty api_base
// and/or protocol from the stored row with the same id — only when that row
// is custom with a non-empty base and a valid custom protocol (ruling B,
// rules 1, 3 and 4). It reports whether anything was filled; the caller then
// runs the normal admission on the combined pair. It lives in the gateway
// PUT only: the onboarding probe and CLI onboard keep needing both fields.
func (a *restAPI) providerPutFillStoredCustomIdentity(p *providerPut) bool {
	needBase := strings.TrimSpace(p.reqAPIBase) == ""
	needProtocol := strings.TrimSpace(p.reqProtocol) == ""
	if !needBase && !needProtocol {
		return false
	}
	for _, m := range a.agentLoop.GetConfig().Providers {
		if m.IsVirtual() || strings.TrimSpace(m.Provider) != p.providerID {
			continue
		}
		base := strings.TrimSpace(m.APIBase)
		if !m.Custom || base == "" || !providers_pkg.IsCustomRowProtocol(m.Protocol) {
			return false
		}
		p.storedIdentity = &storedCustomIdentity{apiBase: base, protocol: strings.TrimSpace(m.Protocol)}
		if needBase {
			p.reqAPIBase = base
		}
		if needProtocol {
			p.reqProtocol = p.storedIdentity.protocol
		}
		return true
	}
	return false
}

// stillMatches reports whether the persisted provider list still holds the
// same custom row this save was admitted against (ruling rule 5).
func (s *storedCustomIdentity) stillMatches(providerList []any, providerID string) bool {
	for _, entry := range providerList {
		row, ok := entry.(map[string]any)
		if !ok || strings.TrimSpace(strVal(row, "provider")) != providerID {
			continue
		}
		custom, _ := row["custom"].(bool)
		return custom &&
			strings.TrimSpace(strVal(row, "api_base")) == s.apiBase &&
			strings.TrimSpace(strVal(row, "protocol")) == s.protocol
	}
	return false
}

// providerPutResolveExisting looks the provider up in the current config and applies first-row defaults.
func (a *restAPI) providerPutResolveExisting(p *providerPut) bool {
	// Check if the provider already exists.
	p.cfg = a.agentLoop.GetConfig()
	found := false
	for _, m := range p.cfg.Providers {
		if m.IsVirtual() {
			continue
		}
		if strings.TrimSpace(m.Provider) == p.providerID {
			found = true
			break
		}
	}
	if !found {
		// New provider — api_key is required, UNLESS the row
		// authenticates via sign_in (T068-14 gap fix): a sign_in row has
		// no key to give — its credential lives in the encrypted OAuth
		// entry the sign-in handlers write, never here.
		if !p.wantsSignIn && (p.req.ApiKey == nil || *p.req.ApiKey == "") {
			jsonErr(p.w, http.StatusUnprocessableEntity, "api_key is required")
			return false
		}
		if p.req.Model == nil || *p.req.Model == "" {
			// Issue #2029: a new catalog row saved without a model gets a
			// real model of its catalog row — the first Recommended-for-chat
			// model, else the first active tool-calling one — so the key
			// check probes, and the row stores, a model that exists. Only a
			// row with no catalog model at all (a custom endpoint) keeps the
			// "default" placeholder, and the key check never probes that
			// placeholder (newRowPlaceholderModel).
			defaultModel := newRowDefaultModel(p.providerID)
			if defaultModel == "" {
				defaultModel = placeholderModelID
				p.newRowPlaceholderModel = true
			}
			p.req.Model = &defaultModel
		}
	}
	// R-D fixed order (spec FR-011 / R-D):
	// Step 2 — key-changed check (R-C): validate ONLY when api_key is present and non-empty.
	// Re-sending the same key value DOES re-probe (accepted cost). A PUT omitting
	// api_key (model/label-only edit) skips the probe entirely — no billable upstream call.
	// Step 3 — resolve persisted api_base + SSRF check (NOT a request field; ProviderUpdateRequest
	// has no api_base field). Step 4 — ValidateKey. Step 5 — InvalidKey → 422, persist nothing.
	// Note: the re-auth consent token (step 1) is consumed BEFORE reaching here (see requireReAuth
	// above). A 422 at step 5 therefore burns the single-use token — the SPA must re-auth on retry
	// of a corrected key (R-D/M4, accepted trade-off: validating before consent would probe without step-up).
	return true
}

// providerPutValidateKey validates a new API key against the provider endpoint (SSRF-guarded).
func (a *restAPI) providerPutValidateKey(p *providerPut) bool {
	p.keyChanged = p.req.ApiKey != nil && *p.req.ApiKey != ""
	if p.keyChanged {
		// Store-readiness FIRST (SEC-23): if the credential store is locked we cannot
		// persist the key, so return 503 BEFORE the SSRF check + the billable
		// validation probe. (Otherwise a locked store would be reported as an invalid
		// key — the validation probe would run and 422 before we discovered we can't
		// store anything.)
		if err := a.credentialStoreReady(); err != nil {
			slog.Error("rest: credential store unavailable for provider update",
				"provider", p.providerID, "error", err)
			jsonErr(p.w, http.StatusServiceUnavailable,
				"credential store locked: set OMNIPUS_MASTER_KEY or unlock before saving secrets")
			return false
		}
		// Resolve the base URL to probe: the api_base this very
		// request supplies wins (a custom row has no other source),
		// then the persisted one, then the catalog's.
		explicitAPIBase := p.reqAPIBase
		if explicitAPIBase == "" {
			for _, m := range p.cfg.Providers {
				if m.IsVirtual() {
					continue
				}
				if strings.TrimSpace(m.Provider) == p.providerID {
					explicitAPIBase = usableStoredAPIBase(p.providerID, m.APIBase, m.Custom)
					break
				}
			}
		}
		// Issue #2029: probe with the protocol this row speaks at runtime, at
		// that protocol's address (a catalog row saved with a secondary
		// protocol has its own base URL for it).
		probeProtocol, protocolBase := providerPutProbeProtocol(p)
		persistedAPIBase := explicitAPIBase
		if persistedAPIBase == "" {
			persistedAPIBase = protocolBase
		}
		if persistedAPIBase == "" {
			persistedAPIBase = providers_pkg.APIBaseFor(p.providerID)
		}

		// Issue #800 D1 (orchestrator review round 2): this is Settings ->
		// Providers' "test key" path — there is no separate probe endpoint,
		// saving a new key here IS the key check. A Bedrock row's probe
		// endpoint and model id are REGION-derived, same as the onboarding
		// probe (rest_providers_bedrock_probe.go) and a real turn's factory
		// construction — never the catalog's flat us-east-1 default,
		// whatever AWS region this row is actually configured for.
		var probeModels []string
		if p.req.Model != nil && *p.req.Model != "" && !p.newRowPlaceholderModel {
			probeModels = []string{*p.req.Model}
		}
		var bedrockModelOriginal map[string]string
		if catRow, isCatalogRow := providers_pkg.CatalogProvider(p.providerID); bedrockRegionsRow(catRow, isCatalogRow) {
			if len(probeModels) == 0 {
				probeModels = recommendedProbeModels(catRow)
			}
			// The row's own PERSISTED region — a key-only edit (this
			// branch) carries no region field of its own; a request that
			// DOES set region is handled by providerPutRespond's own
			// p.reqRegion echo, but the probe here always runs against
			// whatever region this save is ABOUT (the just-submitted one
			// when present, else the row's existing one).
			persistedRegion := p.reqRegion
			if persistedRegion == "" {
				persistedRegion = resolveBedrockPersistedRegion(p)
			}
			resolvedBase, resolvedModels, originalByResolved, rerr := bedrockProbeRegionResolution(
				catRow, persistedRegion, explicitAPIBase, a.bedrockRuntimeBaseOverride, probeModels)
			if rerr != nil {
				jsonErrField(p.w, http.StatusUnprocessableEntity, rerr.Error(), "region")
				return false
			}
			persistedAPIBase = resolvedBase
			probeModels = resolvedModels
			bedrockModelOriginal = originalByResolved
		}

		// SSRF-check the persisted api_base before any outbound probe.
		if checker := a.endpointChecker(); persistedAPIBase != "" && checker != nil {
			if err := checker.CheckURL(p.r.Context(), persistedAPIBase); err != nil {
				slog.Warn("rest: PUT provider: SSRF blocked persisted api_base",
					"provider", p.providerID, "api_base", persistedAPIBase, "error", err)
				jsonErr(p.w, http.StatusUnprocessableEntity, endpointRefusalMessage(err))
				return false
			}
		}
		// Run the centralized key validator. SEC-16: RawDetail is server-debug only.
		var guardRefused bool
		p.putValidationResult, guardRefused = a.validateKeyNotingRefusal(p.r.Context(), providers_pkg.ValidateInput{
			ProviderID:   p.providerID,
			ProviderName: providers_pkg.DisplayName(p.providerID),
			BaseURL:      persistedAPIBase,
			APIKey:       *p.req.ApiKey,
			ProbeModels:  probeModels,
			Protocol:     probeProtocol,
		}, p.isCustomRow)
		if orig, ok := bedrockModelOriginal[p.putValidationResult.ProbedModel]; ok {
			p.putValidationResult.ProbedModel = orig
		}
		slog.Debug("rest: PUT provider: key validation result",
			"provider", p.providerID, "outcome", p.putValidationResult.Outcome,
			"detail", p.putValidationResult.RawDetail)
		// A custom row whose address the guard refused DURING the key check
		// (a redirect to, or a dial-time answer of, a blocked address) is
		// refused like an address refused up front: nothing is stored.
		if guardRefused {
			slog.Warn("rest: PUT provider: SSRF guard refused a custom endpoint during the key check",
				"provider", p.providerID, "outcome", p.putValidationResult.Outcome)
			jsonErr(p.w, http.StatusUnprocessableEntity, providerEndpointBlockedMsg)
			return false
		}
		if p.putValidationResult.Blocks() {
			// InvalidKey — reject the save. The key is NOT stored. SEC-16: message is curated.
			jsonErr(p.w, http.StatusUnprocessableEntity, p.putValidationResult.Message)
			return false
		}
	}

	// Store API key in the encrypted credentials store (AES-256-GCM) and
	// reference it via api_key_ref in config.json. Refuses the operation if
	// the credential store is locked (SEC-23: no plaintext fallback).
	return true
}

// newRowDefaultModel is the model a new catalog row saved without one is
// probed and stored with (issue #2029): the row's first Recommended-for-chat
// model (recommendedProbeModels, the same shortlist the model selector
// chips), else the first active, tool-calling text model the key check would
// pick (providers.DefaultProbeModel). Empty for an id the catalog does not
// know or a row with no such model.
func newRowDefaultModel(providerID string) string {
	row, ok := providers_pkg.CatalogProvider(providerID)
	if !ok {
		return ""
	}
	if rec := recommendedProbeModels(row); len(rec) > 0 {
		return rec[0]
	}
	return providers_pkg.DefaultProbeModel(providerID)
}

// providerPutProbeProtocol returns the protocol the save-time key check probes
// with (issue #2029) and, for a catalog row, that protocol's catalog base URL
// (used only when the row has no api_base of its own). The request's protocol
// wins; a key-only re-save, which carries none, falls back to the STORED row's
// protocol so the check asks the address the runtime actually dials. A custom
// row's protocol was already filled from its stored row at admission
// (providerPutFillStoredCustomIdentity). A catalog row whose protocol the
// catalog does not offer (or no longer offers) keeps today's primary pair.
func providerPutProbeProtocol(p *providerPut) (catalog.Protocol, string) {
	protocol := catalog.Protocol(strings.TrimSpace(p.reqProtocol))
	if protocol == "" {
		for _, m := range p.cfg.Providers {
			if m.IsVirtual() || strings.TrimSpace(m.Provider) != p.providerID {
				continue
			}
			protocol = catalog.Protocol(strings.TrimSpace(m.Protocol))
			break
		}
	}
	return keyCheckEndpoint(p.providerID, protocol)
}

// providerPutStoreKeyAndModels stores the key in the credential store and normalises the model list.
func (a *restAPI) providerPutStoreKeyAndModels(p *providerPut) bool {
	if p.keyChanged {
		ref, err := a.storeCredential(p.providerID+"_API_KEY", *p.req.ApiKey)
		if err != nil {
			slog.Error(
				"rest: credential store unavailable for provider update",
				"provider",
				p.providerID,
				"error",
				err,
			)
			jsonErr(
				p.w,
				http.StatusServiceUnavailable,
				"credential store locked: set OMNIPUS_MASTER_KEY or unlock before saving secrets",
			)
			return false
		}
		p.credRefName = ref
	}
	// Normalise the user-supplied catalog slugs (UAT model-catalog fix) into
	// a deduplicated []any for JSON persistence. nil p.req.Models leaves the
	// stored list unchanged; a non-nil (incl. empty) list replaces it.
	if p.req.Models != nil {
		for _, slug := range dedupeNonEmpty(*p.req.Models) {
			p.userModelsJSON = append(p.userModelsJSON, slug)
		}
		if p.userModelsJSON == nil {
			p.userModelsJSON = []any{} // explicit clear
		}
	}
	// ADR-068 MAJ-015: every PUT stamps the row's updated_at — the
	// picker's Recent ordering key (Provider.updated_at).
	return true
}

// providerPutPersist writes the provider row to config.json and reloads.
func (a *restAPI) providerPutPersist(p *providerPut) bool {
	p.putStamp = time.Now().UTC()
	putStampStr := p.putStamp.Format(time.RFC3339)
	if err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		providerList, _ := m["providers"].([]any)
		if p.storedIdentity != nil && !p.storedIdentity.stillMatches(providerList, p.providerID) {
			// Never append or rewrite a row whose identity this save
			// took from a row that is no longer there (#1639 rule 5).
			return errProviderRowChanged
		}
		updated := false
		for _, entry := range providerList {
			model, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			if strings.TrimSpace(strVal(model, "provider")) == p.providerID {
				model["updated_at"] = putStampStr
				if p.req.ApiKey != nil && *p.req.ApiKey != "" {
					model["api_key_ref"] = p.credRefName
					delete(model, "api_key")
					delete(model, "api_keys")
				}
				if p.req.Model != nil && *p.req.Model != "" {
					model["model"] = *p.req.Model
				}
				if p.req.Models != nil {
					if len(p.userModelsJSON) > 0 {
						model["models"] = p.userModelsJSON
					} else {
						delete(model, "models")
					}
				}
				model["provider"] = p.providerID
				// ADR-068 (T068-14 gap fix): persist the requested
				// auth_method verbatim — the field this gap never wrote,
				// which is why a signed-in ChatGPT session never
				// materialized a provider row for GET /providers to show.
				if p.req.AuthMethod != nil {
					model["auth_method"] = string(*p.req.AuthMethod)
				}
				applyProviderIdentity(model, p.reqAPIBase, p.reqProtocol, p.reqRegion, p.isCustomRow)
				if usableStoredAPIBase(p.providerID, strVal(model, "api_base"), p.isCustomRow) == "" {
					// Hosted: the owner's save clears a planted catalog base.
					delete(model, "api_base")
				}
				updated = true
				break
			}
		}
		if !updated {
			// Provider not found — add a new entry.
			modelVal := ""
			if p.req.Model != nil {
				modelVal = *p.req.Model
			}
			newEntry := map[string]any{
				"provider":   p.providerID,
				"model":      modelVal,
				"updated_at": putStampStr,
			}
			if p.credRefName != "" {
				newEntry["api_key_ref"] = p.credRefName
			}
			if p.req.AuthMethod != nil {
				newEntry["auth_method"] = string(*p.req.AuthMethod)
			}
			if len(p.userModelsJSON) > 0 {
				newEntry["models"] = p.userModelsJSON
			}
			applyProviderIdentity(newEntry, p.reqAPIBase, p.reqProtocol, p.reqRegion, p.isCustomRow)
			m["providers"] = append(providerList, newEntry)
		}
		return nil
	}); err != nil {
		if errors.Is(err, errProviderRowChanged) {
			slog.Warn("rest: provider update refused: stored custom row removed or changed during save",
				"provider", p.providerID)
			jsonErr(p.w, http.StatusConflict, errProviderRowChanged.Error())
			return false
		}
		logsafeError("rest: save config for provider update", "error", err)
		if writeRequestRefusal(p.w, err) {
			return false
		}
		jsonServerFailure(p.w, http.StatusInternalServerError, "could not save config", err)
		return false
	}
	// ADR-067 FR-021 (T067-11): a PUT that CHANGED the key invalidates
	// this provider's cached entitlement — what a different key can
	// reach is a different fact. A PUT that only bumps updated_at (or
	// edits the model list) is deliberately NOT an eviction: the key
	// behind the cached answer is still the same key.
	if p.keyChanged {
		a.entitlements.evictProvider(p.providerID)
	}
	// Trigger reload AND WAIT for it (triggerReloadAndWaitOutcome, not a bare
	// TriggerReload — mirrors createAgent/updateAgent/deleteAgent/
	// updateAgentTools): a bare TriggerReload only enqueues the reload and
	// returns before the registry actually swaps. Per updateAgent's
	// model-apply doc comment a few hundred lines up, persisting +
	// SwapConfig alone does NOT touch an already-constructed agent
	// instance's cached provider/model client — only the async
	// TriggerReload → executeReload → ReloadProviderAndConfig →
	// NewAgentRegistry rebuild does. Without waiting, a client that fixes a
	// revoked/invalid API key here and immediately sends a chat message
	// could still be served by the stale cached client (and the old,
	// possibly-compromised key) for as long as that goroutine takes to
	// run. triggerReloadAndWaitOutcome absorbs ErrReloadNotConfigured (unit tests
	// / minimal embeddings without the full reload pipeline wired)
	// internally as a no-op, so a non-nil error here is always a genuine
	// reload failure — preserving the existing 500 semantics below (the
	// key IS persisted; only the live application failed). The confirmed
	// bool additionally distinguishes a genuine timeout (agents may still
	// be served by the stale cached provider client) from a hard failure.
	if confirmed, err := a.triggerReloadAndWaitOutcome(); err != nil {
		slog.Error("config reload after provider update failed", "error", err)
		jsonErr(
			p.w,
			http.StatusInternalServerError,
			fmt.Sprintf("provider updated but config reload failed: %v", err),
		)
		return false
	} else if !confirmed {
		slog.Warn("rest: reload after provider update did not confirm within the poll window; "+
			"agents may still be served by the stale cached provider client", "provider_id", p.providerID)
	}
	// Issue #800 follow-up (orchestrator-approved): best-effort, never
	// blocking — see rest_providers_bedrock_region.go's own doc comment.
	a.refreshBedrockInferenceProfilesIfNeeded(p)

	// The saved row is a catalog row unless admission classified it as
	// an operator-named custom endpoint (FR-035); a catalog row's list
	// is filled by the gateway, a custom row's is the operator's own.
	return true
}

// providerPutRespond writes the wire response, including any validation note and audit entry.
func (a *restAPI) providerPutRespond(p *providerPut) {
	hasEndpoint := !p.isCustomRow && providers_pkg.IsCatalogProvider(p.providerID)
	respModels := []string{}
	if p.req.Models != nil {
		respModels = dedupeNonEmpty(*p.req.Models)
		if respModels == nil {
			respModels = []string{}
		}
	}
	// ADR-068 (T068-14 gap fix): a sign_in row was not just given an
	// api_key, so the api_key-flavoured "connected"/api_key defaults
	// below would misreport it. Reuse the same cheap local check GET
	// /providers uses (no vendor fan-out) — falls back to disconnected
	// when the operator has not completed sign-in yet.
	respStatus := gen.ProviderStatusConnected
	respAuthMethod := gen.ProviderAuthMethodApiKey
	if p.wantsSignIn {
		respAuthMethod = gen.ProviderAuthMethodSignIn
		respStatus = gen.ProviderStatusDisconnected
		if state, _, known := a.cheapSignInRowStatus(p.providerID); known {
			respStatus = state
		}
	}
	providerResp := gen.Provider{
		Id:                p.providerID,
		Name:              p.providerID,
		Status:            respStatus,
		Models:            respModels,
		HasModelsEndpoint: &hasEndpoint,
		AuthMethod:        respAuthMethod,
		Dependents:        []gen.ProviderDependent{},
		BacksDefault:      providerBacksDefault(a.agentLoop.GetConfig(), p.providerID),
		UpdatedAt:         &p.putStamp,
	}
	if p.isCustomRow {
		customCopy := true
		providerResp.Custom = &customCopy
	}
	if p := providerWireProtocol(catalog.Protocol(p.reqProtocol)); p != nil {
		providerResp.Protocol = p
	}
	if p.reqRegion != "" {
		regionCopy := p.reqRegion
		providerResp.Region = &regionCopy
	}
	// R-D step 7 / FR-011: attach validation for warning outcomes (NoCredit/Unreachable/Restricted).
	// Valid outcome and key-absent PUTs carry no validation field.
	if p.keyChanged && p.putValidationResult.Outcome != providers_pkg.OutcomeValid {
		outcomeStr := gen.ProviderValidationOutcome(p.putValidationResult.Outcome)
		// Guard: only assign the validation object when the cast is a known wire value.
		// An off-contract Outcome (e.g. future 6th value, wrong case) must not silently
		// produce an invalid enum value on the wire.
		if !outcomeStr.Valid() {
			slog.Warn("rest: PUT provider: unrecognized validation outcome; omitting validation field",
				"provider", p.providerID, "outcome", p.putValidationResult.Outcome)
		} else {
			msg := p.putValidationResult.Message
			providerResp.Validation = &struct {
				Message *string                       `json:"message,omitempty"`
				Outcome gen.ProviderValidationOutcome `json:"outcome"`
			}{
				Outcome: outcomeStr,
				Message: &msg,
			}
		}
		// R-F / FR-017: audit the warning-proceed. Best-effort — log write failures.
		// Only persisting flows are audited (not the informational probe/Test), per O2.
		if a.auditor != nil {
			if err := a.auditor.Log(&audit.Entry{
				Event:    "provider_key_validated",
				Decision: audit.DecisionAllow,
				Details: map[string]any{
					"provider": p.providerID,
					"outcome":  string(p.putValidationResult.Outcome),
					"action":   "proceeded",
				},
			}); err != nil {
				slog.Warn("audit write failed", "event", "provider_key_validated", "error", err)
			}
		}
	}
	jsonOK(p.w, providerResp)
}

// postProviderSignInHTTP serves the HandleProviders route `r.Method == http.MethodPost && strings.HasSuffix(sub, "/sign-in"), r.Method == http.MethodGet && strings.HasSuffix(sub, "/sign-in/status"), r.Method == http.MethodPost && strings.HasSuffix(sub, "/sign-in/poll"), r.Method == http.MethodDelete && strings.HasSuffix(sub, "/sign-in")`.
// ADR-068 FR-008/FR-009/FR-044/FR-047/FR-048 (§8b amendment,
// 2026-08-23; T068-14). FR-050: these five routes are reachable
// PRE-AUTH only while onboarding is incomplete (mirrors the /test
// handler's onboardingDone gate above, and CLAUDE.md's documented
// "Onboarding does NOT need bypass" list, which already covers
// bare /providers) — onboarding step 3 needs a working sign-in
// flow before any admin account exists to authenticate as. Once
// onboarding is complete these revert to the contract's normal
// adminWrap posture: 401 unauthenticated, 503 under dev-mode
// bypass.
//
// M3: the gate is requireAuthOutsideOnboarding, not a bare
// IsComplete() test. IsComplete() fails OPEN — onboarding.NewManager
// keeps OnboardingComplete=false on any load error and resets an
// unparseable state.json — so one corrupt file silently reopened all
// five of these routes, DELETE (destroys the OAuth grant) and import
// (writes the credential store) included, unauthenticated, on a
// long-onboarded instance. See preAuthOnboardingWindowOpen.
func (a *restAPI) postProviderSignInHTTP(w http.ResponseWriter, r *http.Request, sub string, path string) {
	if !a.requireAuthOutsideOnboarding(w, r) {
		return
	}
	a.requireAdminAuthz(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(sub, "/sign-in/poll"):
			// FR-044: no explicit rate-limit requirement, but a device-code
			// dialog polls repeatedly by design — signInPollLimiter is a
			// dedicated, more generous ceiling than start's (see its own
			// doc comment in rest_auth.go).
			withRateLimit(signInPollLimiter, func(w http.ResponseWriter, r *http.Request) {
				a.handleProviderSignInPoll(w, r, strings.TrimSuffix(sub, "/sign-in/poll"))
			})(w, r)
		case r.Method == http.MethodPost && strings.HasSuffix(sub, "/sign-in"):
			// FR-008: "rate-limited like the auth endpoints". openai-chatgpt,
			// and any other sign_in row land here.
			withRateLimit(signInStartLimiter, func(w http.ResponseWriter, r *http.Request) {
				a.handleProviderSignInStart(w, r, strings.TrimSuffix(sub, "/sign-in"))
			})(w, r)
		case r.Method == http.MethodGet && strings.HasSuffix(sub, "/sign-in/status"):
			// NOT read-only in the way the shape suggests: for a
			// device_code provider this reaches the stored-OAuth token
			// source, which refreshes against the vendor within 5
			// minutes of expiry (FR-046). It needs a ceiling like its
			// sibling routes — see signInStatusLimiter (rest_auth.go).
			withRateLimit(signInStatusLimiter, func(w http.ResponseWriter, r *http.Request) {
				a.handleProviderSignInStatus(w, r, strings.TrimSuffix(sub, "/sign-in/status"))
			})(w, r)
		case r.Method == http.MethodDelete && strings.HasSuffix(sub, "/sign-in"):
			// FR-048 sign-out: harmless no-op (NotFound = success) for a
			// provider id that never wrote a "<id>_OAUTH" entry.
			//
			// M2: not harmless in aggregate — each call nils the
			// process-wide sensitive-data replacer cache, so the next scrub
			// pays a full reflection walk of Config under a write lock. See
			// signInSignOutLimiter (rest_auth.go).
			withRateLimit(signInSignOutLimiter, func(w http.ResponseWriter, r *http.Request) {
				a.handleProviderSignOut(w, r, strings.TrimSuffix(sub, "/sign-in"))
			})(w, r)
		}
	})(w, r)
}

// postProviderEntitlementHTTP serves the HandleProviders route `r.Method == http.MethodPost && strings.HasSuffix(sub, "/entitlement")`.
// POST /api/v1/providers/{id}/entitlement (ADR-067 FR-021, T067-11)
// — "Check with my account". One live listing call per protocol,
// intersected with the catalog and cached for the process. The
// retired POST /providers/{id}/refresh-models is NOT its ancestor:
// that route is gone entirely (T067-01/T067-10) and must not return.
//
// O3: unlike PUT and /test, this route has NO FR-050 pre-auth window —
// authentication is required unconditionally, and the rate limiter
// lives inside the handler. See handleProviderEntitlement.
func (a *restAPI) postProviderEntitlementHTTP(w http.ResponseWriter, r *http.Request, sub string) {
	a.handleProviderEntitlement(w, r, strings.TrimSuffix(sub, "/entitlement"))
}

// postProviderTestHTTP serves the HandleProviders route `r.Method == http.MethodPost && strings.HasSuffix(sub, "/test")`.
// O5: rate limit FIRST, for the same reason as the PUT branch — this
// route is pre-auth reachable and had no ceiling. Unlike the probe on
// /onboarding/probe-provider, which carries the caller's own key in
// the body, /test resolves the provider's STORED credential and spends
// one real upstream request with the OPERATOR's key, so an unbounded
// anonymous caller burns quota that is not theirs.
func (a *restAPI) postProviderTestHTTP(w http.ResponseWriter, r *http.Request, sub string) {
	if !rateLimitAllows(w, r, providerTestLimiter) {
		return
	}
	// POST /api/v1/providers/{id}/test — verify the provider has a valid API key.
	// Allow unauthenticated access during onboarding (same reason as PUT
	// above, and the same M3 fail-closed window).
	if !a.requireAuthOutsideOnboarding(w, r) {
		return
	}
	// Read from disk directly to avoid stale in-memory config after async reload.
	providerID := strings.TrimSuffix(sub, "/test")
	cfgData, err := os.ReadFile(a.configPath())
	if err != nil {
		errMsg := "could not read config"
		jsonOK(w, gen.OperationResult{Success: false, Error: &errMsg})
		return
	}
	var cfgRaw map[string]any
	if err := json.Unmarshal(cfgData, &cfgRaw); err != nil {
		errMsg := "could not parse config"
		jsonOK(w, gen.OperationResult{Success: false, Error: &errMsg})
		return
	}
	providerList, _ := cfgRaw["providers"].([]any)
	found := false
	var resolvedAPIKey string
	var firstModel string
	var configuredAPIBase string
	var configuredCustom bool
	var configuredProtocol string
	// credResolveErr captures a resolveCredentialRef failure when the provider
	// entry references an api_key_ref that the credential vault could NOT
	// resolve. This is distinct from "no key configured" and must surface a
	// different, actionable message that depends on WHY resolution failed —
	// see describeCredentialResolutionError (fix #5, hardened to distinguish
	// "ref not found" from "vault locked/undecryptable").
	var credResolveErr error
	for _, entry := range providerList {
		modelMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(strVal(modelMap, "provider")) == providerID {
			found = true
			// Capture the provider entry's configured api_base (config.go
			// `json:"api_base"`). Preferred over the vendor default so a
			// regional host / self-hosted gateway is probed at the SAME base
			// the runtime factory will actually use (fix #3).
			configuredAPIBase = strings.TrimSpace(strVal(modelMap, "api_base"))
			configuredCustom, _ = modelMap["custom"].(bool)
			// Issue #2029: the stored protocol decides which address the key
			// check probes, exactly as it decides which one a chat dials.
			configuredProtocol = strings.TrimSpace(strVal(modelMap, "protocol"))
			// Check if API key is set: either via api_keys array or api_key_ref
			// pointing to the encrypted credentials store.
			apiKeys, _ := modelMap["api_keys"].([]any)
			apiKeyRef, _ := modelMap["api_key_ref"].(string)
			if len(apiKeys) > 0 {
				if k, _ := apiKeys[0].(string); k != "" {
					resolvedAPIKey = k
				}
			}
			if resolvedAPIKey == "" && apiKeyRef != "" {
				if v, err := a.resolveCredentialRef(apiKeyRef); err != nil {
					// A ref is present but could not be resolved — do NOT fall
					// through to "no API key configured" (misleading). The exact
					// remediation depends on WHY it failed; see
					// describeCredentialResolutionError below.
					slog.Warn("rest: provider test: credential store error", "ref", apiKeyRef, "error", err)
					credResolveErr = err
				} else {
					resolvedAPIKey = v
				}
			}
			if resolvedAPIKey == "" {
				if credResolveErr != nil {
					errMsg := describeCredentialResolutionError(credResolveErr)
					jsonOK(w, gen.OperationResult{Success: false, Error: &errMsg})
					return
				}
				errMsg := "no API key configured for this provider"
				jsonOK(w, gen.OperationResult{Success: false, Error: &errMsg})
				return
			}
			// firstModel satisfies the "has a model configured" check below.
			// For a catalog row it is a presence gate only: ValidateKey picks
			// the probe model from the catalog document. For a row the
			// catalog does not know (a custom endpoint) it is also the probe
			// model — see storedProbeModels (issue #2029).
			if configuredModels, _ := modelMap["models"].([]any); len(configuredModels) > 0 {
				firstModel, _ = configuredModels[0].(string)
			}
			if firstModel == "" {
				firstModel = strVal(modelMap, "model")
			}
			break
		}
	}
	if !found {
		errMsg := fmt.Sprintf("provider %q not configured", providerID)
		jsonOK(w, gen.OperationResult{Success: false, Error: &errMsg})
		return
	}
	// Resolve the base URL to probe: prefer the entry's configured api_base
	// (regional host / self-hosted gateway), fall back to the vendor default
	// (fix #3).
	baseURL := usableStoredAPIBase(providerID, configuredAPIBase, configuredCustom)
	probeProtocol, protocolBase := keyCheckEndpoint(providerID, catalog.Protocol(configuredProtocol))
	if baseURL == "" {
		baseURL = protocolBase
	}
	if baseURL == "" {
		baseURL = providers_pkg.APIBaseFor(providerID)
	}
	if baseURL == "" {
		// Neither a configured api_base nor a known vendor default — the probe
		// genuinely cannot run. Report success WITH a note rather than a silent
		// pass, so the caller knows the key was not actually verified (fix #3).
		slog.Warn("rest: provider test: no api_base or vendor default; key NOT verified",
			"provider", providerID)
		note := "API key not verified: no endpoint is configured for this provider " +
			"(set api_base) and it has no known default."
		jsonOK(w, gen.OperationResult{Success: true, Error: &note})
		return
	}
	// SEC-24: block a probe against an internal/loopback/metadata address before
	// any outbound call (fix #1). The configured api_base is caller-influenced
	// (set via PUT /providers), so it must be SSRF-checked just like the
	// onboarding endpoint override.
	if checker := a.endpointChecker(); checker != nil {
		if err := checker.CheckURL(r.Context(), baseURL); err != nil {
			slog.Warn("rest: provider test: SSRF blocked api_base", "provider", providerID, "error", err)
			errMsg := endpointRefusalMessage(err)
			jsonOK(w, gen.OperationResult{Success: false, Error: &errMsg})
			return
		}
	}
	if firstModel == "" && providers_pkg.DefaultProbeModel(providerID) == "" {
		// No model to probe with ANYWHERE — neither the operator's config
		// nor the registry catalog offers one, so the auth call cannot
		// run. Make the skip observable instead of silently returning
		// success (fix #4).
		//
		// ADR-067 FR-022 (T067-12): a configured model is no longer a
		// precondition. The probe model comes from the CATALOG — the first
		// active, tool-calling text model of that row in document order —
		// so a catalog provider whose entry lists no slugs is still fully
		// verified. Requiring one here used to turn "I have not picked a
		// model yet" into "your key is fine", untested.
		slog.Warn("rest: provider test: provider has no model to probe; API key not verified",
			"provider", providerID)
		jsonOK(w, gen.OperationResult{Success: true})
		return
	}
	// Auth-validation step: use the centralized providers.ValidateKey to probe
	// the key with a minimal chat-completion call. This is an informational test
	// — it does NOT persist anything. The classified outcome is returned in the
	// validation field so the SPA can surface the right icon/message per outcome.
	// SEC-16: result.RawDetail is server-debug-only; never sent to the client.
	result := providers_pkg.ValidateKey(r.Context(), providers_pkg.ValidateInput{
		ProviderID:   providerID,
		ProviderName: providers_pkg.DisplayName(providerID),
		BaseURL:      baseURL,
		APIKey:       resolvedAPIKey,
		ProbeModels:  storedProbeModels(providerID, firstModel),
		Protocol:     probeProtocol,
	}, a.ssrfChk())
	slog.Debug("rest: provider test: classification complete",
		"provider", providerID, "outcome", result.Outcome, "detail", result.RawDetail)
	success := !result.Blocks()
	resp := gen.OperationResult{Success: success}
	if result.Outcome != providers_pkg.OutcomeValid {
		outcomeStr := gen.OperationResultValidationOutcome(result.Outcome)
		// Guard: only assign the validation object when the cast is a known wire value.
		if !outcomeStr.Valid() {
			slog.Warn("rest: provider test: unrecognized validation outcome; omitting validation field",
				"provider", providerID, "outcome", result.Outcome)
		} else {
			msg := result.Message
			resp.Validation = &struct {
				Message *string                              `json:"message,omitempty"`
				Outcome gen.OperationResultValidationOutcome `json:"outcome"`
			}{
				Outcome: outcomeStr,
				Message: &msg,
			}
		}
	}
	if result.Blocks() {
		resp.Error = &result.Message
	}
	jsonOK(w, resp)
}

// placeholderModelID is the model a new row saved without one stores
// when the catalog offers it no model (a custom endpoint). What is and is
// not probed with it:
//   - Save (providerPutResolveExisting / providerPutValidateKey): the
//     GENERATED placeholder is never probed (newRowPlaceholderModel). A
//     request that explicitly sends the model "default" is treated as a real
//     model name and is probed like any other.
//   - /test (storedProbeModels): a stored "default" cannot be told apart from
//     the generated placeholder, so it is never passed as the probe model;
//     ValidateKey resolves its candidates the usual way instead.
const placeholderModelID = "default"

// storedProbeModels returns the probe candidates /test passes for a saved
// row (issue #2029, CHECK C1): the row's stored model for a row the catalog
// does not know, so a custom host that offers no model list is still probed
// with the model it serves. A catalog row (whose probe candidates come from
// the catalog document), a row with no stored model and a row storing only
// the new-row placeholder return nil, leaving ValidateKey's own candidate
// resolution unchanged.
func storedProbeModels(providerID, storedModel string) []string {
	storedModel = strings.TrimSpace(storedModel)
	if storedModel == "" || storedModel == placeholderModelID ||
		providers_pkg.IsCatalogProvider(providerID) {
		return nil
	}
	return []string{storedModel}
}

// keyCheckEndpoint resolves the protocol a key check probes a row with
// (issue #2029) and, for a catalog row, that protocol's catalog base URL (used
// only when the row has no api_base of its own). A row the catalog does not
// know keeps the given protocol (a custom row); a catalog row resolves through
// the catalog like the runtime does (providers.CatalogEndpoint), and one whose
// protocol the catalog does not offer keeps today's primary pair.
func keyCheckEndpoint(providerID string, protocol catalog.Protocol) (catalog.Protocol, string) {
	if !providers_pkg.IsCatalogProvider(providerID) {
		return protocol, ""
	}
	ep, ok := providers_pkg.CatalogEndpoint(providerID, protocol)
	if !ok {
		return "", ""
	}
	return ep.Protocol, ep.API
}

// dedupeNonEmpty trims, drops empties, and de-duplicates a slice of strings,
// preserving first-seen order. Returns nil when the result is empty so callers
// can distinguish "no entries" from "an explicit empty list" at the call site.
func dedupeNonEmpty(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
