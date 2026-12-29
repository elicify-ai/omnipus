// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"strings"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

// ADR-066 D2/D3 — the ONE context-window resolver.
//
// Every consumer of "how big is this model's window" — NewAgentInstance, the
// model-switch re-window, the gateway's agent projection and S68's default-
// model card — asks ResolveWindow and nothing else. There is no other source
// of a window anywhere in pkg/agent: the max_tokens×4 heuristic, the two
// flat 128k fallbacks and agents.defaults.context_window are all deleted
// (FR-004). The ladder, top rung wins:
//
//  1. per-agent override        AgentConfig.ContextWindowOverride  (only with agentID)
//  2. per-(provider, model)     ContextSettings.ModelOverrides[]
//  3. global default            ContextSettings.DefaultContextWindow
//  4. live provider query       on demand, cached 24 h (LiveLimits, live_limits.go; never blocks)
//  5. catalog                   catalog.Resolve(provider, model).Window()
//  6. floor                     cloudWindowFloor, cloud rows only, one WARN
//
// Rungs 1–3 are operator overrides and can only LOWER the window: the
// effective value is min(override, capability) where capability is the
// live-or-catalog value — or the floor when neither knows it, cloud only —
// recomputed on every resolution (FR-002). A clamp logs one WARN naming the
// agent, the override and the clamped value.
//
// D3: a `locality: local` row (ADR-067's single predicate — ollama/vllm/
// lmstudio, or a custom row at a loopback/private host) is never floored.
// With no override and no live-or-catalog value it is UNKNOWN: the instance
// is built with window 0 and runTurn refuses the turn with
// context_window_unknown until the endpoint reports a window or the operator
// sets an override (FR-007/008). A turn first waits for a rung 4 query that is
// already running (unknown_window_wait.go, #2366).
//
// Exempt: an external-CLI WORKER (subagent_3p) manages its own context.
// Window 0, no source, every budget check skipped (FR-005). The decision is
// by the agent's executor field, never by a provider id. The former
// catalog-row subprocess exemption was deleted with the CLI-backed model
// providers (WU-24, founder 2026-10-14).
//
// D8 is NOT adopted: nothing here learns a window from provider error text.

// cloudWindowFloor is the conservative window for a cloud model nobody can
// size (catalog miss, no live value, no override). It is the only 128k
// literal in pkg/agent (SC-009). Local endpoints never see it — see D3.
const cloudWindowFloor = 128000

// WindowSource names the ladder rung that produced an effective window. The
// values are the contract's ContextWindowSource enum (operator | live |
// catalog | floor); the generated per-parent Go copies are converted at the
// gateway boundary. Empty for an exempt or unknown window.
type WindowSource string

const (
	WindowSourceOperator WindowSource = "operator"
	WindowSourceLive     WindowSource = "live"
	WindowSourceCatalog  WindowSource = "catalog"
	WindowSourceFloor    WindowSource = "floor"
)

// WindowResolution is ResolveWindow's answer.
type WindowResolution struct {
	// Window is the effective context window in tokens. 0 when Exempt or
	// Unknown.
	Window int
	// Source is the rung that produced Window; "" when Exempt or Unknown.
	Source WindowSource
	// Clamped is true when an operator override exceeded the capability and
	// Window is the capability instead (FR-002).
	Clamped bool
	// Exempt is true for a subprocess-CLI row: the provider manages its own
	// context and every budget check is skipped (FR-005).
	Exempt bool
	// Unknown is true for a local endpoint with no override and no reported
	// window: the turn must be refused with context_window_unknown (FR-008).
	Unknown bool
}

// LiveWindowLookup is rung 4: the on-demand, cached provider limits query
// (T066-10). It returns (window, true) when the provider reported one. The
// key is (provider id, base URL, model) — a catalog `api` change therefore
// yields a new key. nil means the rung is skipped.
type LiveWindowLookup func(provider, baseURL, model string) (int, bool)

// LiveWindowConnectionLookup is LiveWindowLookup with the saved connection the
// address came from, so that the key of a local provider is taken from the
// same settings as the address, also while new settings are being applied
// (#2366). saved is nil when no saved connection supplies the address.
type LiveWindowConnectionLookup func(provider, baseURL, model string, saved *config.ModelConfig) (int, bool)

// LiveWindowInFlight reports the rung 4 query now running for a key: a channel
// closed when it ends, or nil when none is running (LiveLimits.InFlight).
type LiveWindowInFlight func(provider, baseURL, model string) <-chan struct{}

var (
	// windowCatalogPtr is the catalog the resolver reads. The gateway installs
	// the served catalog at boot (SetWindowCatalog); until then, and in tests
	// that never install one, an empty catalog misses everywhere and the
	// ladder continues past rung 5.
	windowCatalogPtr atomic.Pointer[catalog.Catalog]
	// liveWindowLookupPtr holds rung 4's lookup; nil = skipped.
	liveWindowLookupPtr atomic.Pointer[LiveWindowLookup]
	// liveWindowConnectionLookupPtr holds rung 4's lookup that knows the saved
	// connection; when set it is used instead of liveWindowLookupPtr.
	liveWindowConnectionLookupPtr atomic.Pointer[LiveWindowConnectionLookup]
	// liveWindowInFlightPtr holds the running-query report; nil = no turn waits.
	liveWindowInFlightPtr atomic.Pointer[LiveWindowInFlight]
)

// SetWindowCatalog installs the catalog ResolveWindow resolves against. The
// gateway calls it once the served document is loaded; nil resets to an
// empty catalog (every lookup misses).
func SetWindowCatalog(c *catalog.Catalog) {
	if c == nil {
		c = catalog.New()
	}
	windowCatalogPtr.Store(c)
}

// windowCatalog returns the installed catalog, never nil.
func windowCatalog() *catalog.Catalog {
	if c := windowCatalogPtr.Load(); c != nil {
		return c
	}
	return catalog.New()
}

// SetLiveWindowLookup installs rung 4's lookup (T066-10). nil skips the rung.
// The lookup installed last is the one that counts: this call, also with nil,
// takes out what belongs to an earlier lookup, the variant of
// SetLiveWindowConnectionLookup and the reports of SetLiveWindowFailures.
// Install those after it.
func SetLiveWindowLookup(fn LiveWindowLookup) {
	liveWindowConnectionLookupPtr.Store(nil)
	liveWindowFailuresPtr.Store(nil)
	if fn == nil {
		liveWindowLookupPtr.Store(nil)
		return
	}
	liveWindowLookupPtr.Store(&fn)
}

// liveWindowLookup returns the installed rung-4 lookup, or nil.
func liveWindowLookup() LiveWindowLookup {
	if p := liveWindowLookupPtr.Load(); p != nil {
		return *p
	}
	return nil
}

// SetLiveWindowConnectionLookup installs rung 4's lookup that is told the saved
// connection. nil goes back to the lookup of SetLiveWindowLookup. Call it
// after SetLiveWindowLookup, which removes it.
func SetLiveWindowConnectionLookup(fn LiveWindowConnectionLookup) {
	if fn == nil {
		liveWindowConnectionLookupPtr.Store(nil)
		return
	}
	liveWindowConnectionLookupPtr.Store(&fn)
}

// liveWindow asks rung 4 for the row's window, or reports that the rung is
// skipped.
func liveWindow(provider string, row windowRow, model string) (int, bool) {
	if p := liveWindowConnectionLookupPtr.Load(); p != nil {
		return (*p)(provider, row.baseURL, model, row.saved)
	}
	if fn := liveWindowLookup(); fn != nil {
		return fn(provider, row.baseURL, model)
	}
	return 0, false
}

// InstallLiveLimits installs everything rung 4 needs from ll in one step: the
// lookup, its variant that knows the saved connection, the report of running
// queries and the reports of failed ones. nil takes all four out. The app
// installs through this function only, so a half-installed state does not
// occur there; the single setters stay for tests that replace one part.
func InstallLiveLimits(ll *LiveLimits) {
	if ll == nil {
		SetLiveWindowLookup(nil) // also takes out the connection variant and the failure reports
		SetLiveWindowInFlight(nil)
		return
	}
	SetLiveWindowLookup(ll.Lookup)
	SetLiveWindowConnectionLookup(ll.LookupConnection)
	SetLiveWindowInFlight(ll.InFlight)
	SetLiveWindowFailures(&LiveWindowFailures{Retry: ll.RetryUnanswered, Last: ll.LastFailure})
}

// SetLiveWindowInFlight installs the report of running rung 4 queries. nil
// means no turn ever waits for one.
func SetLiveWindowInFlight(fn LiveWindowInFlight) {
	if fn == nil {
		liveWindowInFlightPtr.Store(nil)
		return
	}
	liveWindowInFlightPtr.Store(&fn)
}

// LiveWindowFailures gives a turn the two things it needs to know about a
// failed rung 4 query (LiveLimits.RetryUnanswered and LastFailure).
type LiveWindowFailures struct {
	Retry func(provider, baseURL, model string)
	Last  func(provider, baseURL, model string) LiveWindowFailure
}

// liveWindowFailuresPtr holds them; nil = every unknown window is refused as
// context_window_unknown and nothing is asked again early.
var liveWindowFailuresPtr atomic.Pointer[LiveWindowFailures]

// SetLiveWindowFailures installs them. nil removes them. Call it after
// SetLiveWindowLookup, which removes them.
func SetLiveWindowFailures(f *LiveWindowFailures) { liveWindowFailuresPtr.Store(f) }

// retryUnansweredWindowQuery lets the next resolution of (provider, model) ask
// again when nobody answered the last query.
func retryUnansweredWindowQuery(cfg *config.Config, provider, model string) {
	f := liveWindowFailuresPtr.Load()
	if f == nil || f.Retry == nil {
		return
	}
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if row := lookupWindowRow(cfg, provider, model); row.known && !row.unusable {
		f.Retry(provider, row.baseURL, model)
	}
}

// lastWindowFailure reports how the last query for (provider, model) ended.
func lastWindowFailure(cfg *config.Config, provider, model string) LiveWindowFailure {
	f := liveWindowFailuresPtr.Load()
	if f == nil || f.Last == nil {
		return LiveWindowNoFailure
	}
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	row := lookupWindowRow(cfg, provider, model)
	if !row.known || row.unusable {
		return LiveWindowNoFailure
	}
	return f.Last(provider, row.baseURL, model)
}

// runningWindowQuery returns the running rung 4 query for the key ResolveWindow
// asks for (provider, model), or nil when none is running.
func runningWindowQuery(cfg *config.Config, provider, model string) <-chan struct{} {
	fn := liveWindowInFlightPtr.Load()
	if fn == nil {
		return nil
	}
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	row := lookupWindowRow(cfg, provider, model)
	if !row.known {
		return nil
	}
	return (*fn)(provider, row.baseURL, model)
}

// windowRow is what the resolver needs to know about the provider behind a
// (provider, model) pair: whether it exists at all, how ADR-067 classifies
// it, and its base URL for the live key.
type windowRow struct {
	known    bool
	locality catalog.Locality
	baseURL  string
	// saved is the configured row behind baseURL for a local provider and for
	// a provider the catalog does not know; nil otherwise.
	saved *config.ModelConfig
	// unusable: the provider has saved connections and none of them can be
	// used (modelresolve.Connection). Then nothing is asked anywhere, also not
	// at the catalog's own address.
	unusable bool
}

// LocalWindowConnection returns the saved connection of a local provider that
// the size question for (provider, model) goes to at baseURL, or nil when no
// saved connection supplies that address. Its key is the only one the question
// may carry (#2366).
func LocalWindowConnection(cfg *config.Config, provider, baseURL, model string) *config.ModelConfig {
	row := lookupWindowRow(cfg, strings.TrimSpace(provider), strings.TrimSpace(model))
	if row.locality != catalog.LocalityLocal || row.baseURL != strings.TrimSpace(baseURL) {
		return nil
	}
	return row.saved
}

// lookupWindowRow classifies provider from the catalog first, then from the
// operator's configured providers (a custom row: not in the catalog, but
// present in cfg.Providers with a base URL — classified by ADR-067's
// DeriveLocality with custom=true). A provider in neither place is unknown:
// an override naming it is dead and ignored (US-1.AC10).
//
// A local provider is asked at the address the turn's request goes to: the
// saved address of the one row the turn uses (modelresolve.Connection, #2366). The
// catalog's address serves a row without one. A cloud catalog provider is
// always asked at the catalog's address.
func lookupWindowRow(cfg *config.Config, provider, model string) windowRow {
	if p, ok := windowCatalog().Provider(provider); ok {
		row := windowRow{known: true, locality: p.Locality, baseURL: p.API}
		if p.Locality == catalog.LocalityLocal {
			if mc, paired := modelresolve.Connection(cfg, provider, model); paired {
				row.saved = mc
				if saved := strings.TrimSpace(mc.APIBase); saved != "" {
					row.baseURL = saved
				}
			} else if providerSaved(cfg, provider) {
				row.unusable = true
			}
		}
		return row
	}
	// A provider the catalog does not know: the one connection the turn uses.
	if picked, paired := modelresolve.Connection(cfg, provider, model); paired {
		return customWindowRow(provider, picked)
	}
	if cfg != nil {
		for _, mc := range cfg.Providers {
			if mc == nil || strings.TrimSpace(mc.Provider) != provider {
				continue
			}
			row := customWindowRow(provider, mc)
			row.unusable = true
			return row
		}
	}
	return windowRow{}
}

// customWindowRow describes one configured row of a provider the catalog does
// not know.
// providerSaved reports whether the settings hold a connection for provider.
func providerSaved(cfg *config.Config, provider string) bool {
	if cfg == nil {
		return false
	}
	for _, mc := range cfg.Providers {
		if mc != nil && strings.TrimSpace(mc.Provider) == provider {
			return true
		}
	}
	return false
}

// windowConnectionUnusable reports that (provider, model) gets no question for
// its window because none of the provider's saved connections can be used.
func windowConnectionUnusable(cfg *config.Config, provider, model string) bool {
	return lookupWindowRow(cfg, strings.TrimSpace(provider), strings.TrimSpace(model)).unusable
}

func customWindowRow(provider string, mc *config.ModelConfig) windowRow {
	base := strings.TrimSpace(mc.APIBase)
	return windowRow{
		known:    true,
		locality: catalog.DeriveLocality(provider, "", true, base),
		baseURL:  base,
		saved:    mc,
	}
}

// ResolveWindow resolves the effective context window for (provider, model)
// through the D2 ladder. agentID selects rung 1 (the per-agent override);
// pass "" to resolve without an agent — S68's default-model card and the
// catalog projection do — in which case rungs 2–6 apply.
//
// cfg may be nil (rungs 1–3 are then absent). The resolver never mutates
// cfg: pruning a dead model_overrides[] entry is the settings write's job.
func ResolveWindow(cfg *config.Config, provider, model, agentID string) WindowResolution {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)

	// A subagent_3p agent (external-CLI executor) runs on its own engine:
	// its CLI manages its own context (provider hotfix H4). Keyed by the
	// agent's executor, never by an id.
	if agentID != "" && cfg.IsExternalCLIWorkerID(agentID) {
		return WindowResolution{Exempt: true}
	}

	row := lookupWindowRow(cfg, provider, model)

	// Capability: the live-or-catalog value. 0 = nobody knows. Rung 4's
	// Lookup never blocks: a cold cache answers (0, false) now and the live
	// value applies at the next resolution (T066-10, FR-003).
	capability, capSource := 0, WindowSource("")
	if row.known && !row.unusable {
		if w, ok := liveWindow(provider, row, model); ok && w > 0 {
			capability, capSource = w, WindowSourceLive
		}
	}
	if cw := windowCatalog().Resolve(provider, model).Window(); cw > 0 {
		switch {
		case capability == 0:
			capability, capSource = cw, WindowSourceCatalog
		case capability > cw:
			// E17: the live cache lives in $OMNIPUS_HOME and can be hand-
			// edited; it can only LOWER the window. A live value above the
			// catalog's capability is clamped to the catalog.
			logger.DebugCF("agent", "Live context window exceeds the catalog's; clamped to the catalog",
				map[string]any{"provider": provider, "model": model, "live": capability, "catalog": cw})
			capability, capSource = cw, WindowSourceCatalog
		}
	}
	local := row.locality == catalog.LocalityLocal

	// Operator override, first present rung wins; clamped to the capability
	// (or to the floor for a cloud row nobody can size).
	if chosen, rung, ok := operatorWindow(cfg, provider, model, agentID, row.known); ok {
		ceiling := capability
		if ceiling == 0 && !local {
			ceiling = cloudWindowFloor
		}
		if ceiling > 0 && chosen > ceiling {
			logger.WarnCF("agent", "Context window override exceeds the model's capability; clamped",
				map[string]any{
					"agent_id":       agentID,
					"provider":       provider,
					"model":          model,
					"override_rung":  rung,
					"override":       chosen,
					"capability":     ceiling,
					"clamped_window": ceiling,
				})
			return WindowResolution{Window: ceiling, Source: WindowSourceOperator, Clamped: true}
		}
		return WindowResolution{Window: chosen, Source: WindowSourceOperator}
	}

	if capability > 0 {
		return WindowResolution{Window: capability, Source: capSource}
	}

	if local {
		// D3: never guess for a local endpoint. runTurn refuses with
		// context_window_unknown until an override is set.
		return WindowResolution{Unknown: true}
	}

	logger.WarnCF("agent", "Context window unknown for cloud model; using the conservative floor",
		map[string]any{
			"agent_id": agentID,
			"provider": provider,
			"model":    model,
			"floor":    cloudWindowFloor,
		})
	return WindowResolution{Window: cloudWindowFloor, Source: WindowSourceFloor}
}

// RuntimeWindowPair returns the (provider, model) pair ResolveWindow must be
// keyed by for a configured primary reference (provider, model) — the pair
// the agent's turns actually run on (provider hotfix H4).
//
// A pinned provider is taken verbatim. An EMPTY provider (an agent whose
// model was stored without one) is resolved exactly as NewAgentInstance
// resolves it: through the candidate builder, whose primary goes through
// the FR-040 resolver (resolveModelPair — a bare id offered by exactly one
// configured provider resolves to that provider). Without this, the gateway
// keyed the ladder by ("", model): a guaranteed catalog miss, the 128,000
// cloud floor, and a clamp WARN for a model the catalog sizes at 1,048,576.
func RuntimeWindowPair(cfg *config.Config, provider, model string) (string, string) {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	if provider != "" || model == "" || cfg == nil {
		return provider, model
	}
	defaultProvider := cfg.Agents.Defaults.DefaultModel.Provider
	candidates := resolveAgentCandidatesWithPrimaryProvider(cfg, defaultProvider, model, "", nil, nil)
	return primaryWindowPair(candidates, defaultProvider, model)
}

// operatorWindow walks rungs 1–3 and returns the first present override
// with the rung's name. A model_overrides[] entry is honoured only when its
// provider is known (catalog or configured) — an entry for a deleted
// provider is dead and ignored (US-1.AC10).
func operatorWindow(cfg *config.Config, provider, model, agentID string, providerKnown bool) (int, string, bool) {
	if cfg == nil {
		return 0, "", false
	}
	if agentID != "" {
		for i := range cfg.Agents.List {
			ac := &cfg.Agents.List[i]
			if ac.ID != agentID {
				continue
			}
			if ac.ContextWindowOverride != nil && *ac.ContextWindowOverride > 0 {
				return *ac.ContextWindowOverride, "agent", true
			}
			break
		}
	}
	if providerKnown {
		for _, o := range cfg.Context.ModelOverrides {
			if o.Provider == provider && o.Model == model && o.ContextWindow > 0 {
				return o.ContextWindow, "model", true
			}
		}
	}
	if cfg.Context.DefaultContextWindow != nil && *cfg.Context.DefaultContextWindow > 0 {
		return *cfg.Context.DefaultContextWindow, "global_default", true
	}
	return 0, "", false
}

// clampMaxTokensForWindow applies FR-005b (A-18): when max_tokens would
// leave the budget B ≤ 0 for window w, it is replaced by floor(w/4) and one
// WARN names the model and both values. The pinned-core term is the
// breadcrumb cap — the system prompt is not built yet at construction time,
// and the check is a floor on B, not the exact turn-time value. Exempt and
// unknown windows (w ≤ 0) are left alone: there is no budget to protect.
func clampMaxTokensForWindow(w, maxTokens int, model string) int {
	if w <= 0 || contextBudget(w, maxTokens, breadcrumbTokenCap) > 0 {
		return maxTokens
	}
	clamped := w / 4
	logger.WarnCF("agent", "max_tokens leaves no context budget for this model's window; clamped to window/4",
		map[string]any{
			"model":              model,
			"context_window":     w,
			"max_tokens":         maxTokens,
			"clamped_max_tokens": clamped,
		})
	return clamped
}

// WindowProviderKnown reports whether `provider` is a real provider as far as
// the D2 ladder is concerned — present in the served catalog, or configured as
// a custom row in cfg.Providers. It is the exact predicate ResolveWindow uses
// to decide whether a ContextSettings.ModelOverrides[] entry is live or dead
// (US-1.AC10), exported so the /settings/context write can prune the dead ones
// instead of re-deriving the rule.
func WindowProviderKnown(cfg *config.Config, provider string) bool {
	return lookupWindowRow(cfg, strings.TrimSpace(provider), "").known
}
