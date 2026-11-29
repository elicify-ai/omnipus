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
	"bytes"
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
// it (pkg/gateway/gateway.go::wireSystemTools).
//
// A named operation edits the document stored in the file, never the live
// config, so the file must hold what the test means the config to be. The
// save the tests used before (SaveConfigLocked) wrote the live config, and
// tests set their starting state by changing that live config in memory; this
// keeps that working: before each update the live config is written to path
// when the stored file is absent or its decoded view differs from the live
// config. After a published update the live config equals the stored view, so
// nothing is rewritten and what the update wrote (a conversion, the self-heal)
// is left alone. A file that cannot be read or decoded is not touched here:
// the update reports it, as in production.
//
// live is the Deps.GetCfg of the fixture. A nil live (or a nil config) never
// writes the file.
func UpdateLocked(path string, live func() *config.Config) UpdateFunc {
	return func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
		if err := storeLive(path, live); err != nil {
			return config.ConfigWrite{}, err
		}
		return config.UpdateConfigFile(path, change, opts...)
	}
}

// storeLive writes the live config to path when the stored file is absent or
// does not decode to the same config.
func storeLive(path string, live func() *config.Config) error {
	if live == nil {
		return nil
	}
	cfg := live()
	if cfg == nil {
		return nil
	}
	stored, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Save(path, cfg)
	case err != nil:
		return nil // unreadable (a directory, a fault): the update reports it
	}
	view, err := config.DecodeConfigView(path, stored)
	if err != nil {
		return nil // an invalid stored document is the update's to refuse
	}
	want, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("cfgfile: encode the live config: %w", err)
	}
	have, err := json.Marshal(view)
	if err != nil {
		return fmt.Errorf("cfgfile: encode the stored view: %w", err)
	}
	if bytes.Equal(want, have) {
		return nil
	}
	return Save(path, cfg)
}

// RefuseWrite returns the save for a fixture that has no config.json and whose
// tools never write one (a read-only report such as get_usage). Reaching the
// writer is a failure of the test that did not expect it: the call returns an
// error naming reason instead of writing, so the tool's own result shows it
// rather than a silent no-op hiding a write.
func RefuseWrite(reason string) UpdateFunc {
	return func(func(m map[string]any) error, ...config.UpdateOption) (config.ConfigWrite, error) {
		return config.ConfigWrite{}, fmt.Errorf("cfgfile.RefuseWrite: this fixture does not write config.json: %s", reason)
	}
}
