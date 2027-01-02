// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package modelresolve

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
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
// allow list does not name), and hostedAddressRefused accepts its address. No
// request is sent. The chat's route builder keeps
// the client; Connection only needs to know that there is one.
func Client(row *config.ModelConfig, model string) (providers.LLMProvider, error) {
	if err := RowUsable(row); err != nil {
		return nil, err
	}
	if err := hostedAddressRefused(row); err != nil {
		return nil, err
	}
	clone := *row
	clone.Model = model
	p, _, err := providers.CreateProviderFromConfig(&clone)
	return p, err
}

// hostedAddressRefused is the hosted edition's rule for a saved address that
// names its machine by number (in any spelling), or as localhost: the endpoint guard decides, as
// it does when the connection is made. The factory applies the allow list to
// the rows of the catalog; this covers the self-added ones too. An address
// with a name is not looked up here (that would be a request) and is checked
// when the connection is made. nil on every other edition.
func hostedAddressRefused(row *config.ModelConfig) error {
	guard := common.EndpointGuard()
	base := strings.TrimSpace(row.APIBase)
	if guard == nil || base == "" || common.EndpointExplicitlyAllowed(base) {
		return nil
	}
	u, err := url.Parse(base)
	if err != nil {
		// RowUsable refuses such an address before this is reached; an address
		// that can't be read is not usable here either.
		return fmt.Errorf("provider %q API endpoint must be an absolute HTTP or HTTPS URL", row.Provider)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	ip := net.ParseIP(host)
	if ip == nil && host == "localhost" {
		ip = net.IPv4(127, 0, 0, 1)
	}
	if ip == nil && endsInNumber(host) {
		// A number in a short or unusual spelling (127.1, 2130706433,
		// 0x7f000001): programs read it as a machine's number, and it is not
		// worked out here.
		return fmt.Errorf("provider %q API endpoint is not allowed on this edition", row.Provider)
	}
	if ip == nil {
		return nil
	}
	if err := guard.CheckIP(ip); err != nil {
		return fmt.Errorf("provider %q API endpoint is not allowed on this edition", row.Provider)
	}
	return nil
}

// endsInNumber reports whether the last part of host is a number, decimal or
// 0x-hexadecimal. Such a host is never a name.
func endsInNumber(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	digits := "0123456789"
	if rest, hex := strings.CutPrefix(last, "0x"); hex {
		last, digits = rest, "0123456789abcdef"
		if last == "" {
			return true
		}
	}
	if last == "" {
		return false
	}
	return strings.Trim(last, digits) == ""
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
