// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

// agentModelChain is get_agent's `model_chain` (r17 §7.5 AG-16, MAJ-008):
// the agent's EFFECTIVE model chain, primary first, then each fallback in
// order, derived through the runtime's own resolver (pkg/modelresolve: the
// agent's primary resolution, its fallback selection and the FR-040 pair
// rules). Nothing is guessed: a value that is not known is null. An entry the
// runtime drops stays in the list with a warning that says why.
func agentModelChain(a *config.AgentConfig, cfg *config.Config) []map[string]any {
	var defaults *config.AgentDefaults
	if cfg != nil {
		defaults = &cfg.Agents.Defaults
	}
	fallbacks := modelresolve.AgentFallbackModels(a)
	chain := make([]map[string]any, 0, 1+len(fallbacks))
	primaryProvider, primaryModel := modelresolve.AgentPrimaryProvider(a, defaults), modelresolve.AgentPrimaryModel(a, defaults)
	if primaryModel == "" && a.Model != nil {
		// A pinned provider without a model runs nothing; the pin is still shown.
		primaryProvider = strings.TrimSpace(a.Model.Provider)
	}
	primary := modelChainEntry(cfg, "primary", 0, primaryProvider, primaryModel, false)
	// The model the run sends, which for an unpinned primary is not always the
	// stored one (see describeUnpinned).
	sentModel, _ := primary["model"].(string)
	primary["effort_options"] = chainEffortOptions(a, primary, primaryProvider, sentModel, ridesDefaultModel(a))
	chain = append(chain, primary)
	seen := chainSeen{}
	seen.label(primary, "the primary", sentModel)
	for i, fb := range fallbacks {
		provider, model := strings.TrimSpace(fb.Provider), strings.TrimSpace(fb.Model)
		entry := modelChainEntry(cfg, fmt.Sprintf("fallback_%d", i+1), i+1, provider, model, true)
		entry["effort_options"] = chainEffortOptions(a, entry, provider, model, false)
		seen.label(entry, fmt.Sprintf("fallback %d", i+1), model)
		chain = append(chain, entry)
	}
	return chain
}

// modelChainEntry describes one AgentModelChainEntry. n is the fallback's
// 1-based number (0 for the primary).
func modelChainEntry(cfg *config.Config, position string, n int, provider, model string, fallback bool) map[string]any {
	label := "primary"
	if fallback {
		label = fmt.Sprintf("fallback %d", n)
	}
	entry := map[string]any{
		"position": position, "model": model, "provider": nil,
		"provider_configured": false, "model_offered": nil, "accepts_images": nil,
	}
	switch {
	case model == "":
		entry["warning"] = label + " has no model set — will never be used"
		if provider != "" {
			entry["provider"] = provider
			if modelresolve.HasConfiguredProvider(cfg, provider) {
				entry["provider_configured"] = true
				entry["model_offered"] = false
			}
		}
	case fallback && provider == "":
		// A legacy model-only fallback is never routed (founder rule): it is
		// reported, with the resolver's facts left unknown.
		entry["warning"] = label + " is not paired with a provider — reported, never routed"
	case provider == "":
		// A bare primary resolves through FR-040 rule 2.
		if mc, ok := modelresolve.Pair(cfg, "", model); ok {
			describeResolved(entry, strings.TrimSpace(mc.Provider), model)
		} else {
			describeUnpinned(entry, cfg, label, model)
		}
	default:
		describePinned(entry, cfg, label, provider, model, model, true)
	}
	return entry
}

// describePinned fills the facts of a pair whose provider is known. stored is
// the model as stored, for the warning; model is the slug the run sends. named
// is false when the stored reference names no provider: a local provider then
// counts only when its row names the model (#2366 FR-8).
func describePinned(entry map[string]any, cfg *config.Config, label, provider, model, stored string, named bool) {
	entry["provider"] = provider
	if !modelresolve.HasConfiguredProvider(cfg, provider) {
		entry["warning"] = label + " has no configured provider — will never be used"
		return
	}
	entry["provider_configured"] = true
	if mc, ok := modelresolve.Pair(cfg, provider, model); ok && (named || modelresolve.ProviderOffers(mc, model)) {
		describeResolved(entry, provider, model)
		return
	}
	entry["model_offered"] = false
	entry["warning"] = fmt.Sprintf("%s model %q is not offered by provider %q", label, stored, provider)
}

// describeUnpinned fills the entry of a primary that names no provider and
// that no single provider resolves. The run then takes the provider written in
// front of the model's first "/", or else the default model's provider. Both
// halves come from providers.ParseModelRef, the function the runtime itself
// calls here (pkg/agent resolveModelCandidatesFromList), so the entry shows the
// pair the run sends; only the warnings quote the model as stored.
func describeUnpinned(entry map[string]any, cfg *config.Config, label, model string) {
	var offering []string
	var ref *providers.ModelRef
	if cfg != nil {
		_, offering = modelresolve.BareModelOffers(cfg, model)
		ref = providers.ParseModelRef(model, cfg.Agents.Defaults.DefaultModel.Provider)
	}
	if ref == nil || ref.Provider == "" {
		entry["warning"] = fmt.Sprintf("%s model %q resolves to no single configured provider — will never be used", label, model)
		return
	}
	entry["model"] = ref.Model
	describePinned(entry, cfg, label, ref.Provider, ref.Model, model, false)
	if _, unusable := entry["warning"]; !unusable && len(offering) > 1 {
		entry["warning"] = fmt.Sprintf("%s model %q names no provider and %d providers offer it — provider %q is used",
			label, model, len(offering), ref.Provider)
	}
}

// chainSeen maps the runtime's pair key to the first entry that uses it.
type chainSeen map[string]chainFirst

type chainFirst struct{ name, model string }

// label warns on an entry whose pair an earlier entry already has: the run
// uses a pair once (providers.ModelKey, which ignores the model's letter
// case). model is the slug the run sends. An entry without a provider or a
// model is never a duplicate.
func (s chainSeen) label(entry map[string]any, name, model string) {
	provider, _ := entry["provider"].(string)
	if provider == "" || model == "" {
		return
	}
	key := providers.ModelKey(provider, model)
	first, duplicate := s[key]
	if !duplicate {
		s[key] = chainFirst{name: name, model: model}
		return
	}
	detail := ""
	if first.model != model {
		detail = " (the model differs only in letter case)"
	}
	entry["warning"] = fmt.Sprintf("%s is a duplicate of %s%s — skipped at run time", name, first.name, detail)
}

// describeResolved fills a resolved pair's facts: the provider, configured
// and offered, and the catalog's image-input capability when the catalog
// knows the model (null otherwise).
func describeResolved(entry map[string]any, provider, model string) {
	entry["provider"] = provider
	entry["provider_configured"] = true
	entry["model_offered"] = true
	if h := providers.ProviderCatalog().Resolve(provider, model); h.Found() {
		entry["accepts_images"] = h.Supports(catalog.ModalityImage)
	}
}
