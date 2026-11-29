// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package cfgfile is test-side seeding of config.json for the Go tests that
// need a stated starting file.
//
// Skills & Tools C-19 removed config.SaveConfig: every product write of
// config.json is one config.UpdateConfigFile call. A test that only needs a
// typed config to start from is not a product writer, so Save keeps what
// SaveConfig did for a test: one atomic write of the whole struct, with no
// conversion and no self-heal. The product-side guard
// (pkg/config::TestConfigJSONHasOneWriter) reads the non-test files under pkg/
// only, so this package does not weaken it.
//
// UpdateLocked is the other half: the save a hand-built systools.Deps needs
// (Deps.UpdateConfigLocked), which is exactly what the gateway wires
// (pkg/gateway/gateway.go::wireSystemTools): config.UpdateConfigFile on the
// config path.
//
// This package never decides an expected value; a test states its own.
package cfgfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// Save writes cfg to path as config.json would be written by a person or an
// older build: the whole struct, indented, replaced atomically with mode 0600.
// It raises cfg.Version to config.CurrentVersion when lower, as the removed
// config.SaveConfig did, and refuses a path whose directory does not exist.
// Nothing is converted and no self-heal runs: the next load does that.
func Save(path string, cfg *config.Config) error {
	if cfg.Version < config.CurrentVersion {
		cfg.Version = config.CurrentVersion
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to create directory: directory does not exist: %s", dir)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(path, data, 0o600)
}

// UpdateFunc is the type of systools.Deps.UpdateConfigLocked.
type UpdateFunc = func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error)

// UpdateLocked returns the system agent's save for a test that builds a
// systools.Deps by hand: config.UpdateConfigFile on path, as the gateway wires
// it. A named operation edits the document stored in the file, so the file must
// hold what the test means the config to be. When no file exists at path at the
// moment of the first save, seed is written first (when seed is not nil), so
// the in-memory config a hand-built Deps starts from is also what is stored.
// A file that already exists is never replaced.
func UpdateLocked(path string, seed func() *config.Config) UpdateFunc {
	return func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && seed != nil {
			if cfg := seed(); cfg != nil {
				if err := Save(path, cfg); err != nil {
					return config.ConfigWrite{}, err
				}
			}
		}
		return config.UpdateConfigFile(path, change, opts...)
	}
}
