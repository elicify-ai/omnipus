// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// saveConfigForTest writes cfg to path the way the removed SaveConfig did:
// the whole struct, indented, replaced atomically with mode 0600, virtual
// models left out. Skills & Tools C-19 made config.UpdateConfigFile the one
// writer of config.json in product code; a test that only needs a typed
// config to start from is a seed, not a product writer, so it keeps this
// whole-struct write (no conversion, no self-heal: the next load does that).
// tests/helpers/cfgfile.Save is the same write for the packages outside
// pkg/config, which cannot import it from here without an import cycle.
func saveConfigForTest(path string, cfg *Config) error {
	if cfg.Version < CurrentVersion {
		cfg.Version = CurrentVersion
	}
	dir := filepath.Dir(path)
	if _, statErr := os.Stat(dir); errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("failed to create directory: directory does not exist: %s", dir)
	}
	nonVirtualModels := make([]*ModelConfig, 0, len(cfg.Providers))
	for _, m := range cfg.Providers {
		if !m.isVirtual {
			nonVirtualModels = append(nonVirtualModels, m)
		}
	}
	original := cfg.Providers
	cfg.Providers = nonVirtualModels
	data, err := json.MarshalIndent(cfg, "", "  ")
	cfg.Providers = original
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(path, data, 0o600)
}
