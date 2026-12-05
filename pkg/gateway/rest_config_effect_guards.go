// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rest_config_effect_guards.go — the generic PUT /api/v1/config write is
// refused, by EFFECT, when its merged result would change a value that has
// its own dedicated write path (Settings redesign #1519):
//
//   - retention (C-3 / FR-044): only PUT /api/v1/settings/retention;
//   - Performance values (C-7 / #936 / FR-100): only PUT /api/v1/performance;
//   - the three retired tool-loading keys (Skills & Tools C-22 row 3, C-21):
//     tools.manifest.compressed, tools.manifest.preview_all_lazy and
//     tools.mcp.servers.<id>.deferred have no write path at all. The refusal
//     is by key name only: a body that names one of them is refused, whatever
//     the value; no struct field holds them, so nothing compares values.
//
// It is also refused when it changes the saved gateway.log_level while
// OMNIPUS_LOG_LEVEL is set (S-01): the variable outranks the saved value, so
// the write would be stored and never take effect.
//
// blockedPaths cannot do this job: collectPaths sees only the paths present in
// the body, so {"storage": null} or a replaced storage.retention object would
// slip through, and updateConfig's one-level merge replaces whole sub-objects.
// So the guard decodes the stored map and the merged map the way config.json
// loads (DefaultConfig, then encoding/json over the bytes json.Marshal writes
// with sorted keys — every key spelling the loader accepts is covered) and
// compares the effective values. Same pattern as the #904 tool-iteration
// guard (rest_config_max_tool_iterations.go).

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

const (
	retentionGuardRefusal   = "retention settings can only be changed through PUT /api/v1/settings/retention"
	performanceGuardRefusal = "performance settings can only be changed through PUT /api/v1/performance"
	// retiredToolLoadingRefusal is C-22 row 3's text, character for character.
	retiredToolLoadingRefusal = "This setting was replaced by levels in Skills & Tools."
)

// retentionEffect is the four effective retention values FR-044 protects.
type retentionEffect struct {
	sessionDays      int
	memoryRetrosDays int
	memoryForever    bool
	keepEverything   bool
}

// performanceEffect is the effective Performance values FR-100 protects
// (agents.defaults.max_tool_iterations has its own #904 guard).
type performanceEffect struct {
	maxParallelAgents         int
	goalMaxRounds             int
	goalReminderQuietSeconds  int
	goalStalledCheckinEnabled bool
	goalStalledCheckinMinutes int
}

// namesRetiredToolLoadingKey reports whether body names a retired
// tool-loading key, walking it the way encoding/json binds it (field names
// case-folded with jsonFoldKey). The body is read on its own, not through
// the merge: a case variant of a section key is stored as its own top-level
// key and would take effect later, so it counts as named.
func namesRetiredToolLoadingKey(body map[string]any) bool {
	for _, tools := range foldedObjects(body, "tools") {
		for _, manifest := range foldedObjects(tools, "manifest") {
			for k := range manifest {
				switch jsonFoldKey(k) {
				case jsonFoldKey("compressed"), jsonFoldKey("preview_all_lazy"):
					return true
				}
			}
		}
		for _, mcp := range foldedObjects(tools, "mcp") {
			for _, servers := range foldedObjects(mcp, "servers") {
				for _, v := range servers {
					server, _ := v.(map[string]any)
					for k := range server {
						if jsonFoldKey(k) == jsonFoldKey("deferred") {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// removingRetiredToolLoadingKeys wraps a person's Settings or tool save:
// inside the writer lock, before the save's own change, the retired
// tool-loading keys leave the stored document, so they are gone from
// config.json in that save's write (Chief Architect ruling 2026-12-03,
// retired tool-loading keys: A). No start and no other writer removes them
// (founder Q39 A, Skills & Tools spec line 228); while stored they have no
// effect, because nothing reads them.
func removingRetiredToolLoadingKeys(change func(m map[string]any) error) func(m map[string]any) error {
	return func(m map[string]any) error {
		if removed := config.StripRetiredToolLoadingKeys(m); len(removed) > 0 {
			slog.Info("rest: this save removes the retired tool-loading settings from config.json; levels in Skills & Tools replaced them",
				"keys", strings.Join(removed, ", "))
		}
		return change(m)
	}
}

// foldedObjects returns every object value of m whose key folds to name.
func foldedObjects(m map[string]any, name string) []map[string]any {
	var out []map[string]any
	for k, v := range m {
		if jsonFoldKey(k) != jsonFoldKey(name) {
			continue
		}
		if obj, ok := v.(map[string]any); ok {
			out = append(out, obj)
		}
	}
	return out
}

// configEffect is what the guards compare before and after a merge.
// logLevel is the SAVED gateway.log_level (decoded without the environment):
// while OMNIPUS_LOG_LEVEL is set it outranks the saved value, so a change to
// it is refused (Settings redesign #1519, S-01).
type configEffect struct {
	retention   retentionEffect
	performance performanceEffect
	logLevel    string
}

// decodeConfigEffect decodes m the way config.json is loaded and returns the
// protected effective values.
func decodeConfigEffect(m map[string]any) (configEffect, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return configEffect{}, err
	}
	cfg := config.DefaultConfig()
	if err := json.Unmarshal(raw, cfg); err != nil {
		return configEffect{}, err
	}
	ret := cfg.Storage.Retention
	maxParallel := cfg.Performance.MaxParallelAgents
	if maxParallel < 0 {
		maxParallel = 0 // ≤ 0 means "not configured", like 0
	}
	return configEffect{
		retention: retentionEffect{
			sessionDays:      ret.RetentionSessionDays(),
			memoryRetrosDays: ret.RetentionMemoryRetrosDays(),
			memoryForever:    ret.MemoryRetrosForever,
			keepEverything:   ret.IsDisabled(),
		},
		performance: performanceEffect{
			maxParallelAgents:         maxParallel,
			goalMaxRounds:             cfg.Planning.EffectiveGoalMaxRounds(),
			goalReminderQuietSeconds:  cfg.Planning.EffectiveGoalReminderQuietSeconds(),
			goalStalledCheckinEnabled: cfg.Planning.EffectiveGoalStalledCheckinEnabled(),
			goalStalledCheckinMinutes: cfg.Planning.EffectiveGoalStalledCheckinMinutes(),
		},
		logLevel: cfg.Gateway.LogLevel,
	}, nil
}

// storedConfigEffect takes the baseline from config.json's stored map before
// the merge. A stored file that no longer decodes has no baseline: the write
// fails (500) rather than guessing.
func storedConfigEffect(m map[string]any) (configEffect, error) {
	before, err := decodeConfigEffect(m)
	if err != nil {
		return configEffect{}, fmt.Errorf("stored config does not decode: %w", err)
	}
	return before, nil
}

// checkConfigEffectUnchanged refuses (400, nothing written) a merged result
// that does not decode, that changes an effective retention or Performance
// value, whose body names a retired tool-loading key, or that changes the
// saved log level while OMNIPUS_LOG_LEVEL is set.
func checkConfigEffectUnchanged(before configEffect, merged, body map[string]any) error {
	after, err := decodeConfigEffect(merged)
	if err != nil {
		return &requestRefusalError{msg: "this write does not decode: " + err.Error()}
	}
	if after.retention != before.retention {
		return &requestRefusalError{msg: retentionGuardRefusal}
	}
	if after.performance != before.performance {
		return &requestRefusalError{msg: performanceGuardRefusal}
	}
	if namesRetiredToolLoadingKey(body) {
		return &requestRefusalError{msg: retiredToolLoadingRefusal}
	}
	if after.logLevel != before.logLevel && config.LogLevelEnvLocked() {
		return &requestRefusalError{msg: config.LogLevelEnvRefusal}
	}
	return nil
}
