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
// first group that has a row is returned:
//
//  1. rows saved with exactly this model;
//  2. rows that list it in `models`;
//  3. the other rows of the provider. When one of them is local
//     (catalog.DeriveLocality), only the local ones count: a model no row
//     names is accepted because a local program serves whatever is installed,
//     so it never goes to a row of the same id on the internet.
func Rows(cfg *config.Config, provider, model string) []*config.ModelConfig {
	if cfg == nil {
		return nil
	}
	provider = strings.TrimSpace(provider)
	var exact, listed, other []*config.ModelConfig
	anyLocal := false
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
			continue
		}
		other = append(other, row)
		anyLocal = anyLocal || rowIsLocal(row)
	}
	if len(exact) > 0 {
		return exact
	}
	if len(listed) > 0 {
		return listed
	}
	if !anyLocal {
		return other
	}
	local := other[:0:0]
	for _, row := range other {
		if rowIsLocal(row) {
			local = append(local, row)
		}
	}
	return local
}

// RowUsable checks, without any request, whether a saved row can be used at
// all: a key reference must have resolved, and a saved address must be an
// absolute HTTP or HTTPS address that the chat itself accepts. The factory
// keeps the requirements of each protocol (keyless local server, sign-in); a
// missing explicit reference is never usable.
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
	// The chat's own rule for the row's protocol and address
	// (providers.ResolveEndpoint): a row the chat builds no client for is not
	// used for anything else either. On the hosted edition that covers a
	// saved address the operator's allow list does not name.
	if _, err := providers.ResolveEndpoint(row); err != nil {
		return err
	}
	return nil
}

// Connection returns the saved row a turn on (provider, model) uses: the first
// usable row of Rows. (nil, false) when the provider has no usable row for the
// model.
func Connection(cfg *config.Config, provider, model string) (*config.ModelConfig, bool) {
	for _, row := range Rows(cfg, provider, strings.TrimSpace(model)) {
		if RowUsable(row) == nil {
			return row, true
		}
	}
	return nil, false
}
