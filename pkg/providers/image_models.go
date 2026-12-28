package providers

import (
	"context"
	"errors"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

// ImageModelInUse returns the chosen image model with its state, from stored
// facts only. false means that none is chosen.
func ImageModelInUse(cfg *config.Config, store *credentials.Store) (generated.ImageModel, bool) {
	if cfg == nil || cfg.Agents.Defaults.ImageCreationModel.IsZero() {
		return generated.ImageModel{}, false
	}
	return ImageModelWithState(*cfg.Agents.Defaults.ImageCreationModel, cfg, store), true
}

// ImageModelWithState returns pair with its state, from stored facts only.
func ImageModelWithState(pair config.ImageCreationModel, cfg *config.Config, store *credentials.Store) generated.ImageModel {
	state, reason := images.SettingState(pair.Provider, ImageProviderFacts(cfg, store, pair.Provider))
	out := generated.ImageModel{
		Provider: pair.Provider,
		Model:    pair.Model,
		State:    generated.ImageModelState(state),
	}
	if reason != "" {
		out.Reason = new(generated.ImageModelReason(reason))
	}
	return out
}

// OpenRouterImageModels loads OpenRouter's live list.
type OpenRouterImageModels func(ctx context.Context, proxy string) ([]images.Model, error)

// ImageModels lists the image models that can be chosen and remembers what the
// last load of OpenRouter's list said. The running Omnipus has one.
type ImageModels struct {
	load OpenRouterImageModels

	mu   sync.Mutex
	last []images.Model // nil = not loaded, or the last load failed
}

// NewImageModels takes images.OpenRouterModels in production.
func NewImageModels(load OpenRouterImageModels) *ImageModels {
	return &ImageModels{load: load}
}

// List returns the models of every connection that can be used now, or of the
// provider only. OpenRouter is asked only if its connection can be used.
func (m *ImageModels) List(ctx context.Context, cfg *config.Config, store *credentials.Store, only string) generated.ImageModelList {
	var out generated.ImageModelList
	setEmpty(&out.Groups)
	for _, offer := range images.Offers() {
		if only != "" && offer.Provider != only {
			continue
		}
		if state, _ := images.SettingState(offer.Provider, ImageProviderFacts(cfg, store, offer.Provider)); state != "ready" {
			continue
		}
		models := offer.Models
		failed := false
		if models == nil { // the list is live
			var err error
			if models, err = m.loadLive(ctx, cfg, store, offer.Provider); err != nil {
				failed = true
				logger.WarnCF("providers", "image model list could not be loaded",
					map[string]any{"provider": offer.Provider, "error": err.Error()})
			}
		}

		group := appendZero(&out.Groups)
		group.Provider, group.Name, group.ListFailed = offer.Provider, offer.ListName, failed
		setEmpty(&group.Models)
		for _, model := range models {
			item := appendZero(&group.Models)
			item.Id, item.Name, item.CanChange = model.ID, model.Name, model.CanChange
		}
	}
	return out
}

func (m *ImageModels) loadOpenRouter(ctx context.Context, proxy string) ([]images.Model, error) {
	if m == nil {
		return nil, errors.New("no loader is set up")
	}
	models, err := m.load(ctx, proxy)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err // stopped by the caller: says nothing about the list
		}
		models = nil
	}
	m.mu.Lock()
	m.last = models
	m.mu.Unlock()
	return models, err
}

// CanChange reports whether model can change a picture. nil means not known,
// never "no" (FR-08).
func (m *ImageModels) CanChange(provider, model string) *bool {
	offer, ok := images.OfferFor(provider)
	if !ok {
		return nil
	}
	models := offer.Models
	if models == nil && m != nil {
		m.mu.Lock()
		models = m.last
		m.mu.Unlock()
	}
	for _, candidate := range models {
		if candidate.ID == model {
			return candidate.CanChange
		}
	}
	return nil
}

// loadLive loads the live list over the connection a picture request of
// provider is sent with (imageSendingRow), its proxy included, so that the list
// and the request never use different rows.
func (m *ImageModels) loadLive(
	ctx context.Context, cfg *config.Config, store *credentials.Store, provider string,
) ([]images.Model, error) {
	sending, failure := imageSendingRow(cfg, store, provider)
	if failure != nil {
		return nil, failure
	}
	return m.loadOpenRouter(ctx, sending.proxy)
}

// setEmpty and appendZero fill the lists of generated types whose element type
// has no name.
func setEmpty[T any](list *[]T) { *list = []T{} }

func appendZero[T any](list *[]T) *T {
	var zero T
	*list = append(*list, zero)
	return &(*list)[len(*list)-1]
}
