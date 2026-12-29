package agent

import (
	"errors"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// candidateProviderRows lists the saved rows a pair may use, in the order they
// are tried: modelresolve.Rows, the one rule the approval of a picked model and
// the context length question follow too (#2366).
func candidateProviderRows(cfg *config.Config, candidate providers.FallbackCandidate) []*config.ModelConfig {
	return modelresolve.Rows(cfg, candidate.Provider, candidate.Model)
}

// providerRowUsable checks explicit credential requirements and endpoint
// syntax without making a request. The factory retains protocol-specific
// local/keyless/OAuth requirements; a missing explicit ref is never usable.
func providerRowUsable(row *config.ModelConfig) error {
	return modelresolve.RowUsable(row)
}

func buildCandidateProvider(cfg *config.Config, candidate providers.FallbackCandidate, cache map[*config.ModelConfig]providers.LLMProvider) (providers.LLMProvider, error) {
	var failures []error
	for _, row := range candidateProviderRows(cfg, candidate) {
		if err := providerRowUsable(row); err != nil {
			failures = append(failures, err)
			continue
		}
		if p := cache[row]; p != nil {
			return p, nil
		}
		// modelresolve.Client: the same check the approval of a picked model
		// and the context length question go by (modelresolve.Connection).
		p, err := modelresolve.Client(row, candidate.Model)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		cache[row] = p
		return p, nil
	}
	if len(failures) == 0 {
		return nil, fmt.Errorf("provider %q has no configured row for model %q", candidate.Provider, candidate.Model)
	}
	return nil, errors.Join(failures...)
}

// storeProviderPoolBuild publishes pair-specific clients and their constructor
// failures with the provider pool, under the caller's model/pool lock.
func (a *AgentInstance) storeProviderPoolBuild(build providerPoolBuild) {
	a.StoreProviderPool(build.pool)
	if build.routes != nil {
		routes := make(map[providers.FallbackCandidate]providers.LLMProvider, len(build.routes))
		for key, p := range build.routes {
			routes[key] = p
		}
		a.providerRoutes.Store(&routes)
	}
	if len(build.failures) > 0 {
		failures := make(map[providers.FallbackCandidate]error, len(build.failures))
		for key, err := range build.failures {
			failures[key] = err
		}
		a.providerPoolFailures.Store(&failures)
	}
}

// providerForTurnCandidate requires the caller's agent read lock. Unlike the
// legacy provider-only accessor, every named miss returns a refusal, not the
// borrowed global-default client. The light pair is a constructor-bound fact.
func (a *AgentInstance) providerForTurnCandidate(candidate providers.FallbackCandidate, light bool) (providers.LLMProvider, error) {
	candidate.Provider = strings.TrimSpace(candidate.Provider)
	if candidate.Provider == "" {
		return a.Provider, nil
	}
	if light && a.LightProvider != nil && a.lightProviderPair == candidate {
		return a.LightProvider, nil
	}
	if routes := a.providerRoutes.Load(); routes != nil {
		if p := (*routes)[candidate]; p != nil {
			return p, nil
		}
		return nil, a.unavailableModelRoute(candidate)
	}
	if pool := a.providerPool.Load(); pool != nil {
		if p := (*pool)[strings.TrimSpace(candidate.Provider)]; p != nil {
			return p, nil
		}
	}
	return nil, a.unavailableModelRoute(candidate)
}

func (a *AgentInstance) unavailableModelRoute(candidate providers.FallbackCandidate) error {
	var cause error
	if failures := a.providerPoolFailures.Load(); failures != nil {
		cause = (*failures)[candidate]
	}
	if cause == nil {
		cause = fmt.Errorf("no usable configured client for provider %q and model %q", candidate.Provider, candidate.Model)
	}
	return &providers.ModelRouteUnavailableError{Provider: candidate.Provider, Model: candidate.Model, Cause: cause}
}
