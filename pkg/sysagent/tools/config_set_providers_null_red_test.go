// Omnipus — System Agent Tool Tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// RED for qa-lead finding F2, shape (a) (Skills & Tools #1963, round 20):
// set_config must REFUSE — never panic — when the providers list holds a
// null entry, and nothing may be saved. Oracles (frozen spec a6fff3715):
//   - C-19 named operations, set_config row: step 1 decodes the document
//     read inside the lock with "the same decode the load uses"
//     (config.DecodeDocument); a document that cannot decode into a valid
//     typed view refuses the operation. C-19's writer promise: "every write
//     applies only its own operation to the content read inside the lock,
//     or writes nothing."
//   - Result codes: "any 4xx: nothing stored" — config.json stays
//     byte-identical on a refusal.
//   - The refusal names the offending row (providers[N]); ValidateProviders
//     already produces that naming ("providers[%d]: %w").
//
// Today both subtests panic at pkg/config/config_models.go:40
// (ModelConfig.Validate on the nil entry; proven pre-existing at 03090ce59
// by ta/multi/U153/T1-probe-base.log, chain: set_config change callback →
// config_operation.go → DecodeDocument → ValidateProviders). The recover
// guard keeps that panic a NAMED BLOCKED failure inside its own subtest
// instead of crashing the test binary.
//
// The fixture wires Deps.UpdateConfigLocked to cfgfile.UpdateFile — the
// production wiring, one plain config.UpdateConfigFile call. The shared
// newTestDepsWithRealSave wires cfgfile.UpdateLocked, whose live capture
// rewrites the stored file from the in-memory config when they differ —
// that would erase the null entry before the change callback reads it.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

// newStoredDocDeps builds Deps on a real temp config.json whose writer is
// the plain production passthrough (cfgfile.UpdateFile): no live-capture
// sync, so the stored document — null entry included — is what the change
// callback reads inside the lock. The MutateConfig half follows the
// AgentLoop.MutateConfig contract (clone, fn on the clone, publish) because
// this is a publication test: a refused save must publish nothing.
func newStoredDocDeps(t *testing.T) (*systools.Deps, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	if err := cfgfile.Save(cfgPath, cfg); err != nil {
		t.Fatalf("seed config.json: %v", err)
	}
	src, getCfg := newTestCfgSource(cfg)
	return &systools.Deps{
		Home:               dir,
		ConfigPath:         cfgPath,
		GetCfg:             getCfg,
		MutateConfig:       testMutateConfig(src),
		UpdateConfigLocked: cfgfile.UpdateFile(cfgPath),
		CredStore:          nil,
	}, cfgPath
}

// writeStoredDocument replaces the fixture's config.json content wholesale
// and returns the exact bytes written (the byte-unchanged baseline).
func writeStoredDocument(t *testing.T, path string, doc map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal stored document: %v", err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatalf("write stored document: %v", err)
	}
	return b
}

// documentWithNullProviderEntry reads the stored document and replaces its
// providers list with a valid row at index 0 and a null entry at index 1.
func documentWithNullProviderEntry(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stored document: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("unmarshal stored document: %v", err)
	}
	doc["providers"] = []any{
		map[string]any{"provider": "test-provider", "model": "test-model"},
		nil,
	}
	return doc
}

// guardedSetConfig runs the tool under a recover guard so a panic becomes a
// named BLOCKED failure in this subtest only, never a crashed test binary.
func guardedSetConfig(t *testing.T, deps *systools.Deps, args map[string]any) (isError bool, body string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("BLOCKED: set_config must refuse a providers list holding a null entry with an error naming providers[N] (C-19 named operations; refusal stores nothing); today it panics: %v", r)
		}
	}()
	res := systools.NewConfigSetTool(deps).Execute(context.Background(), args)
	return res.IsError, res.ForLLM
}

func assertNullEntryRefusal(t *testing.T, what string, isError bool, body string, fileBefore, fileAfter []byte) {
	t.Helper()
	if !isError {
		t.Fatalf("%s: set_config accepted a providers list holding a null entry; spec C-19 named operations: refuse, store nothing", what)
	}
	if !strings.Contains(body, "providers[1]") {
		t.Fatalf("%s: refused, but the result does not name the offending row providers[1]; got: %s", what, body)
	}
	if !bytes.Equal(fileBefore, fileAfter) {
		t.Fatalf("%s: config.json changed by a refused save (%d -> %d bytes); spec C-19 result codes: nothing stored", what, len(fileBefore), len(fileAfter))
	}
}

func TestSetConfig_NullProvidersEntry_RefusedNotSaved(t *testing.T) {
	t.Run("stored_null_entry_refuses_unrelated_key", func(t *testing.T) {
		deps, cfgPath := newStoredDocDeps(t)
		doc := documentWithNullProviderEntry(t, cfgPath)
		fileBefore := writeStoredDocument(t, cfgPath, doc)

		isError, body := guardedSetConfig(t, deps, map[string]any{
			"key":   "gateway.port",
			"value": float64(7777),
		})
		fileAfter, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("re-read config.json: %v", err)
		}
		assertNullEntryRefusal(t, "stored null entry + unrelated gateway.port write", isError, body, fileBefore, fileAfter)
	})

	t.Run("set_providers_with_null_entry", func(t *testing.T) {
		deps, cfgPath := newStoredDocDeps(t)
		fileBefore, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("read config.json: %v", err)
		}

		isError, body := guardedSetConfig(t, deps, map[string]any{
			"key": "providers",
			"value": []any{
				map[string]any{"provider": "test-provider", "model": "test-model"},
				nil,
			},
		})
		fileAfter, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("re-read config.json: %v", err)
		}
		assertNullEntryRefusal(t, "set_config writes providers with a null entry", isError, body, fileBefore, fileAfter)
	})
}
