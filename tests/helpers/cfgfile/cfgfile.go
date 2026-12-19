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
// config path. UpdateFile is the plain writer for a save made inside an open
// config transaction, where no live-config read is legal.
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
	"sync"
	"sync/atomic"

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
// systools.Deps by hand for a booted gateway, in the shape the gateway wires
// it (pkg/gateway/gateway.go::wireSystemTools) plus the fixtures' setup sync.
//
// Construct it while no config transaction is open (fixture build time, where
// every current direct wiring constructs it): it captures the live config
// pointer by calling live exactly once, here, and never calls it again. The
// save itself runs inside MutateConfig's callback in the production wiring,
// where the agent loop holds its write lock for the whole call —
// pkg/agent/loop_config.go::MutateConfig forbids fn calling GetConfig because
// the re-entry deadlocks, and pkg/sysagent/tools/deps.go::Deps.
// UpdateConfigLocked acquires no other mutex for the same reason. GetConfig
// hands out the live pointer itself, so the captured pointer sees the
// fixture's later in-memory setup edits without taking the lock again.
//
// A named operation edits the document stored in the file, never the live
// config, so the file must hold what the test means the config to be. The
// save the tests used before (SaveConfigLocked) wrote the live config, and
// tests set their starting state by changing that live config in memory; this
// keeps that working: until this helper's first successful save, the captured
// live config is written to path when the stored file is absent or its
// decoded view differs from it. After that first save the file is the
// one-writer truth (Skills & Tools C-19): the loop publishes the stored view
// itself (systools.Deps.WithConfigOperation), the captured pointer is a
// pre-mutation object from then on, and a later sync could only write that
// stale view over the persisted state — so none runs. A file that cannot be
// read or decoded is not touched here: the update reports it, as in
// production.
//
// A save made inside an open config transaction constructs UpdateFile
// instead: per-save construction inside MutateConfig's callback would re-enter
// the lock at the capture itself (fix1_r7_stop_transaction_test.go,
// wu7_connect_journey_fixture_test.go).
//
// live is the Deps.GetCfg of the fixture. A nil live (or a nil config) never
// writes the file.
func UpdateLocked(path string, live func() *config.Config) UpdateFunc {
	var captured *config.Config
	if live != nil {
		captured = live() // the only live call: construction happens outside any transaction
	}
	var synced atomic.Bool
	return func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
		if !synced.Load() {
			if err := storeLive(path, captured); err != nil {
				return config.ConfigWrite{}, err
			}
		}
		write, err := config.UpdateConfigFile(path, change, opts...)
		if err == nil || write.Committed {
			synced.Store(true)
		}
		return write, err
	}
}

// UpdateFile returns the save for a call made inside an open config
// transaction (a fixture that wraps UpdateConfigLocked and builds the save
// per call): one config.UpdateConfigFile on path and nothing else, the exact
// production wiring. The transaction's clone already carries the in-memory
// state and WithConfigOperation publishes the stored view afterwards, so any
// read of the live config here would re-enter the agent-loop write lock
// MutateConfig holds for the whole call (pkg/agent/loop_config.go::
// MutateConfig).
func UpdateFile(path string) UpdateFunc {
	return func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
		return config.UpdateConfigFile(path, change, opts...)
	}
}

// UpdateLockedFresh returns the save plus the two calls that bracket a config
// transaction, for a fixture whose live config pointer is swapped by other
// writers between transactions (REST settings writes, reloads): the fixture
// wraps Deps.MutateConfig to call begin immediately before entering the real
// transaction and end immediately after it returns.
//
// The save is UpdateLocked's sync — the captured live view is written to path
// when the stored file is absent or decodes to a different config, then one
// config.UpdateConfigFile runs — but the capture is re-read at every begin and
// end. Both run OUTSIDE the agent-loop write lock (begin before MutateConfig
// takes it, end after it released it), so the re-read is the legal moment
// pkg/agent/loop_config.go::MutateConfig demands: reading the live config
// inside the callback deadlocks. A save inside a transaction uses the pointer
// captured at that transaction's begin, which already carries every persisted
// change, so a REST write that happened after the fixture built can never make
// the sync write a stale view over the persisted state.
func UpdateLockedFresh(path string, live func() *config.Config) (save UpdateFunc, beginMutation func(), endMutation func()) {
	var mu sync.Mutex
	captured := live()
	refresh := func() {
		mu.Lock()
		captured = live()
		mu.Unlock()
	}
	beginMutation = refresh
	endMutation = refresh
	save = func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
		mu.Lock()
		cfg := captured
		mu.Unlock()
		if err := storeLive(path, cfg); err != nil {
			return config.ConfigWrite{}, err
		}
		return config.UpdateConfigFile(path, change, opts...)
	}
	return save, beginMutation, endMutation
}

// storeLive writes cfg to path when the stored file is absent or does not
// decode to the same config. cfg is the pointer captured at UpdateLocked's
// construction; a nil cfg never writes.
func storeLive(path string, cfg *config.Config) error {
	if cfg == nil {
		return nil
	}
	stored, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Save(path, cfg)
	case err != nil:
		return nil //nolint:nilerr // deliberate: unreadable (a directory, a fault), the update reports it
	}
	view, err := config.DecodeConfigView(path, stored)
	if err != nil {
		return nil //nolint:nilerr // deliberate: an invalid stored document is the update's to refuse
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
