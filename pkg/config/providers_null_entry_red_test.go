// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

// RED for qa-lead finding F2 (Skills & Tools #1963, test-author round 20).
//
// A providers list holding a null entry must be REFUSED by config validation
// with an error naming the offending row (providers[N]) — never a
// nil-pointer panic. Oracles:
//   - C-19 named operations (frozen spec a6fff3715, set_config row): the
//     change callback decodes the stored document with "the same decode the
//     load uses" (config.DecodeDocument), and a decode that cannot produce a
//     valid typed view must refuse the operation and store nothing.
//   - The load's own validation: ValidateProviders already names the row
//     ("providers[%d]: %w", pkg/config/config_models.go), so the refusal text
//     exists and only the nil dereference (ModelConfig.Validate on a nil
//     entry, config_models.go:40 — proven pre-existing at 03090ce59 by
//     ta/multi/U153/T1-probe-base.log) stands between the two behaviours.
//
// The recover guard turns today's panic into a NAMED test failure
// (BLOCKED …) inside its own subtest instead of crashing the test binary for
// the package's other tests.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// nullEntryDocument builds a config document the load accepts today
// (DefaultConfig marshaled and back), with providers replaced by a valid row
// followed by a null entry at index 1. The row literal is the shape
// ModelConfig.Validate requires (nonempty provider and model; empty
// auth_method is the documented default).
func nullEntryDocument(t *testing.T) map[string]any {
	t.Helper()
	b, err := json.Marshal(DefaultConfig())
	if err != nil {
		t.Fatalf("marshal DefaultConfig: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("unmarshal DefaultConfig: %v", err)
	}
	doc["providers"] = []any{
		map[string]any{"provider": "test-provider", "model": "test-model"},
		nil,
	}
	return doc
}

// guarded runs decode under a recover guard so a panic becomes a named
// BLOCKED failure in this subtest only, never a crashed test binary.
func guarded(t *testing.T, what string, decode func() (*Config, error)) (*Config, error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("BLOCKED: %s must refuse a null providers entry with an error naming providers[N] (C-19 named operations; the load's ValidateProviders row naming); today it panics: %v", what, r)
		}
	}()
	return decode()
}

func assertProvidersRowRefusal(t *testing.T, what string, cfg *Config, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s accepted a providers list holding a null entry (decoded %#v); spec C-19 / load validation: refuse with an error naming providers[1]", what, cfg)
	}
	if !strings.Contains(err.Error(), "providers[1]") {
		t.Fatalf("%s refused, but the error does not name the offending row providers[1]; got: %v", what, err)
	}
}

func TestProvidersNullEntry_RefusedWithErrorNamingRow(t *testing.T) {
	t.Run("decode_document", func(t *testing.T) {
		doc := nullEntryDocument(t)
		_, err := guarded(t, "config.DecodeDocument", func() (*Config, error) {
			return DecodeDocument(doc)
		})
		assertProvidersRowRefusal(t, "config.DecodeDocument", nil, err)
	})

	t.Run("load_file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		writeDoc := func(doc map[string]any) {
			t.Helper()
			b, err := json.Marshal(doc)
			if err != nil {
				t.Fatalf("marshal document: %v", err)
			}
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatalf("write config file: %v", err)
			}
		}
		writeDoc(nullEntryDocument(t))
		_, err := guarded(t, "LoadConfig", func() (*Config, error) {
			return LoadConfig(path)
		})
		assertProvidersRowRefusal(t, "LoadConfig", nil, err)
	})
}
