package providers

import (
	"errors"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

// ImageProviderFacts reads the facts for images.CheckSetting and
// images.SettingState from cfg and the key store, over all rows of the
// provider. No network, no sign-in refresh.
func ImageProviderFacts(cfg *config.Config, store *credentials.Store, provider string) images.ProviderFacts {
	var facts images.ProviderFacts
	if cfg == nil {
		return facts
	}
	for _, row := range cfg.Providers {
		if row.IsSeedTemplateRow() || row.IsVirtual() || strings.TrimSpace(row.Provider) != provider {
			continue
		}
		facts.Configured = true
		facts.Connected = facts.Connected || imageRowConnected(row, store, provider)
		facts.OwnAddress = facts.OwnAddress || imageRowOwnAddress(row, provider)
	}
	return facts
}

// imageRowConnected asks the key store only: the process environment can still
// hold a removed key. An expired sign-in counts, it is renewed before sending.
func imageRowConnected(row *config.ModelConfig, store *credentials.Store, provider string) bool {
	signIn := row.AuthMethod == config.AuthMethodSignIn
	if signIn && !OAuthEntryOwner(provider) || !signIn && row.APIKeyRef == "" {
		return false
	}
	if store == nil {
		logger.WarnCF("providers", "image model: key store is missing, provider counts as not connected",
			map[string]any{"provider": provider})
		return false
	}

	var connected bool
	var err error
	if signIn {
		var cred *PeekedOAuthCred
		cred, err = PeekStoreOAuthCred(provider, store)
		connected = cred != nil
	} else {
		var key string
		key, err = store.Get(row.APIKeyRef)
		connected = strings.TrimSpace(key) != ""
	}

	var notFound *credentials.NotFoundError
	switch {
	case err == nil:
		return connected
	case errors.As(err, &notFound):
		return false
	case errors.Is(err, credentials.ErrStoreLocked):
		logger.WarnCF("providers", "image model: key store is locked, provider counts as not connected",
			map[string]any{"provider": provider})
	default:
		logger.WarnCF("providers", "image model: could not read the key store, provider counts as not connected",
			map[string]any{"provider": provider, "error": err.Error()})
	}
	return false
}

func imageRowOwnAddress(row *config.ModelConfig, provider string) bool {
	base := strings.TrimRight(strings.TrimSpace(row.APIBase), "/")
	if base == "" {
		return false
	}
	original, ok := CatalogEndpoint(provider, catalog.Protocol(strings.TrimSpace(row.Protocol)))
	return !ok || base != strings.TrimRight(original.API, "/")
}
