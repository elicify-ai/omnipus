// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package modelresolve

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// One saved connection per (provider, model) pair (#2366 FR-3, FR-13).
//
// A provider may be saved more than once: several rows with the same provider
// id. Which of them a pair uses is decided here and nowhere else, so that the
// approval of a picked model (Pair), the chat client (pkg/agent's route
// builder) and the question for the context length (pkg/agent's window
// resolver) always mean the same row.

// Rows lists the saved rows of provider that may serve model, in the order
// they are tried. Configured order is kept inside one group, and only the
// first group that has a row is returned: rows saved with exactly this model,
// then rows that list it in `models`, then the other rows of the provider.
func Rows(cfg *config.Config, provider, model string) []*config.ModelConfig {
	if cfg == nil {
		return nil
	}
	provider = strings.TrimSpace(provider)
	var exact, listed, other []*config.ModelConfig
	for _, row := range cfg.Providers {
		if row == nil || strings.TrimSpace(row.Provider) != provider {
			continue
		}
		if strings.TrimSpace(row.Model) == model {
			exact = append(exact, row)
			continue
		}
		found := false
		for _, m := range row.Models {
			if strings.TrimSpace(m) == model {
				found = true
				break
			}
		}
		if found {
			listed = append(listed, row)
		} else {
			other = append(other, row)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	if len(listed) > 0 {
		return listed
	}
	return other
}

// RowUsable checks, without any request, the explicit requirements of a saved
// row: a key reference must have resolved, and a saved address must be an
// absolute HTTP or HTTPS address. A missing explicit reference is never usable.
func RowUsable(row *config.ModelConfig) error {
	if row == nil {
		return fmt.Errorf("no saved connection")
	}
	if strings.TrimSpace(row.APIKeyRef) != "" && row.AuthMethod != config.AuthMethodSignIn && strings.TrimSpace(row.APIKey()) == "" {
		return fmt.Errorf("provider %q credential reference %q is unresolved", row.Provider, row.APIKeyRef)
	}
	if base := strings.TrimSpace(row.APIBase); base != "" {
		u, err := url.Parse(base)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("provider %q API endpoint must be an absolute HTTP or HTTPS URL", row.Provider)
		}
	}
	return nil
}

// Client is the one check whether a saved row can serve model, and its result:
// the row passes RowUsable and the factory builds a client for it
// (providers.CreateProviderFromConfig, which keeps the requirements of each
// protocol and, on the hosted edition, refuses a saved address the operator's
// allow list does not name). No request is sent. The chat's route builder keeps
// the client; Connection only needs to know that there is one.
func Client(row *config.ModelConfig, model string) (providers.LLMProvider, error) {
	if err := RowUsable(row); err != nil {
		return nil, err
	}
	clone := *row
	clone.Model = model
	p, _, err := providers.CreateProviderFromConfig(&clone)
	return p, err
}

// Connection returns the saved row a turn on (provider, model) uses: the first
// row of Rows that Client accepts. (nil, false) when the provider has no such
// row for the model.
func Connection(cfg *config.Config, provider, model string) (*config.ModelConfig, bool) {
	model = strings.TrimSpace(model)
	for _, row := range Rows(cfg, provider, model) {
		if _, err := Client(row, model); err == nil {
			return row, true
		}
	}
	return nil, false
}
