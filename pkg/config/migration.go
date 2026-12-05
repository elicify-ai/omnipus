// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// warnRemovedModelFallbacks reports a stale agents.defaults.model_fallbacks
// key. The global default fallback list was removed (issue #1340, founder
// ruling 2026-10-19): an agent's fallback chain is exactly its own configured
// provider/model pairs. The key no longer decodes into Config, so without this
// WARN it would vanish silently on the next save. A probe failure is ignored:
// the full decode has already succeeded and this check must never break a load.
func warnRemovedModelFallbacks(data []byte) {
	var probe struct {
		Agents struct {
			Defaults struct {
				ModelFallbacks json.RawMessage `json:"model_fallbacks"`
			} `json:"defaults"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(data, &probe); err != nil || len(probe.Agents.Defaults.ModelFallbacks) == 0 {
		return
	}
	logger.WarnCF("config",
		"removed setting, ignored: agents.defaults.model_fallbacks — set fallbacks per agent as provider/model pairs",
		map[string]any{"value": string(probe.Agents.Defaults.ModelFallbacks)})
}

// loadConfig loads a version-CurrentVersion config (current schema).
func loadConfig(data []byte) (*Config, error) {
	cfg := DefaultConfig()

	// Backward compatibility: rename "model_list" to "providers" in old config files
	// before unmarshalling so the new field name works.
	compatData := jsonRenameKey(data, "model_list", "providers")

	// Pre-scan the JSON to check how many providers entries the user provided.
	// Go's JSON decoder reuses existing slice backing-array elements rather than
	// zero-initializing them, so fields absent from the user's JSON (e.g. api_base)
	// would silently inherit values from the DefaultConfig template at the same
	// index position. We only reset cfg.Providers when the user actually provides
	// entries; when count is 0 we keep DefaultConfig's built-in list as fallback.
	var tmp Config
	if err := json.Unmarshal(compatData, &tmp); err != nil {
		return nil, err
	}
	if len(tmp.Providers) > 0 {
		cfg.Providers = nil
	}

	if err := json.Unmarshal(compatData, cfg); err != nil {
		return nil, err
	}

	// Record whether cfg.Sandbox.AuditLog holds the seeded default (true —
	// see the field's doc comment on sandbox.go) or a value the operator
	// actually WROTE. The resolved value alone cannot answer this: a plain
	// bool cannot distinguish "absent" from "explicitly true", and the two
	// must be told apart because they earn different failure behaviour when
	// the audit logger cannot be built (pkg/agent/loop.go's audit-construction
	// block: abort boot for someone who asked, degrade loudly for a default).
	//
	// A pointer probe over the same bytes is the mechanism already used for
	// `version` in loadConfigInternal, for the same reason. It cannot fail
	// where the full unmarshal succeeded — `sandbox` has already decoded as an
	// object and `audit_log` as a bool — so a probe error here would mean the
	// two decoders disagree about the same bytes, which is a real fault and is
	// returned rather than defaulted away.
	//
	// Assigned unconditionally, in both directions: DefaultConfig() seeds this
	// true, so a config.json that DOES carry the key must clear it back to
	// false rather than inherit the seed.
	var auditProbe struct {
		Sandbox struct {
			AuditLog *bool `json:"audit_log"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(compatData, &auditProbe); err != nil {
		return nil, fmt.Errorf("failed to resolve sandbox.audit_log provenance: %w", err)
	}
	cfg.Sandbox.AuditLogFromDefault = auditProbe.Sandbox.AuditLog == nil

	// FR-004 / FR-027: detect unknown top-level fields, log them at debug level,
	// and store them for round-trip preservation on SaveConfig.
	//
	// Must use compatData (post-rename), not the original data: data still has
	// the legacy "model_list" key, which detectUnknownConfigFields would then
	// flag as unrecognized and stash into cfg.UnknownFields — causing
	// SaveConfig to write "model_list" back out permanently duplicated
	// alongside the renamed "providers" key on every load+save round-trip.
	detectUnknownConfigFields(compatData, cfg)
	if err := dropToolLoadingKeysFromUnknownFields(cfg); err != nil {
		return nil, err
	}
	warnRemovedModelFallbacks(compatData)

	return cfg, nil
}

// dropToolLoadingKeysFromUnknownFields removes the tool-loading keys Skills &
// Tools replaced (tools.manifest.compressed, tools.manifest.preview_all_lazy,
// tools.mcp.servers.<id>.deferred) from a case variant of the tools section
// ("Tools", "TOOLS", ...) that detectUnknownConfigFields kept in
// cfg.UnknownFields, so the running config and GET /config never carry them.
// The lower-case section needs nothing: those fields left Config.Tools.
//
// It changes only the in-memory config: config.json is not written and no
// line is logged (Chief Architect ruling 2026-12-03 A and its 5 Dec addenda,
// founder Q39 A: no start removes the keys from the file; spec line 206: no
// load warning).
func dropToolLoadingKeysFromUnknownFields(cfg *Config) error {
	doc := make(map[string]any)
	for key, raw := range cfg.UnknownFields {
		if !strings.EqualFold(key, "tools") {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("config: decode top-level key %q: %w", key, err)
		}
		if section, ok := v.(map[string]any); ok {
			doc[key] = section
		}
	}
	if len(doc) == 0 {
		return nil
	}
	sections := make([]string, 0, len(doc))
	for key := range doc {
		sections = append(sections, key)
	}
	if len(StripRetiredToolLoadingKeys(doc)) == 0 {
		return nil
	}
	for _, key := range sections {
		section, kept := doc[key]
		if !kept {
			delete(cfg.UnknownFields, key)
			continue
		}
		out, err := json.Marshal(section)
		if err != nil {
			return fmt.Errorf("config: re-encode top-level key %q: %w", key, err)
		}
		cfg.UnknownFields[key] = out
	}
	return nil
}

// detectUnknownConfigFields finds JSON keys not declared on the Config struct,
// emits a slog.Debug per unknown key, and stores them in cfg.UnknownFields so
// SaveConfig can write them back verbatim (round-trip safety per FR-004/FR-027).
func detectUnknownConfigFields(data []byte, cfg *Config) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return // best-effort; parse errors already caught above
	}

	// Build set of known JSON field names from Config struct tags.
	known := make(map[string]struct{})
	t := reflect.TypeOf(Config{})
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.SplitN(f.Tag.Get("json"), ",", 2)[0]
		if tag == "" || tag == "-" {
			tag = f.Name
		}
		known[tag] = struct{}{}
	}

	for k, v := range raw {
		if _, ok := known[k]; !ok {
			slog.Debug("config: unknown field preserved for forward compatibility",
				"field", k)
			if cfg.UnknownFields == nil {
				cfg.UnknownFields = make(map[string]json.RawMessage)
			}
			cfg.UnknownFields[k] = v
		}
	}
}

// jsonRenameKey performs a simple string replacement in JSON data to rename a top-level key.
// This is used for backward compatibility when field names change in the config schema.
func jsonRenameKey(data []byte, oldKey, newKey string) []byte {
	// Simple string replacement works here because:
	// 1. JSON keys are always quoted with double quotes
	// 2. We only replace top-level keys (not nested ones)
	// 3. The old and new keys have the same length ("model_list" -> "providers")
	oldKeyJSON := fmt.Sprintf(`"%s"`, oldKey)
	newKeyJSON := fmt.Sprintf(`"%s"`, newKey)
	return bytes.ReplaceAll(data, []byte(oldKeyJSON), []byte(newKeyJSON))
}
