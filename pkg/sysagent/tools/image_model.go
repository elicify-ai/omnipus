// Omnipus — System Agent Tools
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

const imageModelKey = "agents.defaults.image_creation_model"

func isImageModelKey(segs []string) bool {
	return strings.EqualFold(strings.Join(segs, "."), imageModelKey)
}

// copyImageModel keeps the old pair: a write changes the stored one in place.
func copyImageModel(m *config.ImageCreationModel) *config.ImageCreationModel {
	if m == nil {
		return nil
	}
	pair := *m
	return &pair
}

// checkImageModel is the check of PUT /api/v1/providers/image-model.
func (t *ConfigSetTool) checkImageModel(old *config.ImageCreationModel, cfg *config.Config) error {
	return images.CheckSetting(old, cfg.Agents.Defaults.ImageCreationModel, func(provider string) images.ProviderFacts {
		return providers.ImageProviderFacts(cfg, t.deps.CredStore, provider)
	})
}
