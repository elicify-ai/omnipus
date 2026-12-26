// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// browser_enabled_switch_test.go — issue #1302, "off means off":
// tools.browser.enabled=false is the operator's
// kill switch for the whole browser family (no browser tools offered, no live
// view, no Chrome started for browsing). These tests pin the config-layer
// halves of that contract:
//
//   - R2: true or a MISSING key is exactly the old behaviour. The default
//     lives in DefaultConfig()'s seed (pkg/config/defaults.go, the
//     "Browser automation is a standard built-in tool — enabled by default"
//     block), and the load path unmarshals the operator's JSON over
//     DefaultConfig() (migration.go::loadConfig), so a config.json that does
//     not mention the key at all keeps the seeded true.
//
//   - R7: with the switch off, the tool-policy layer must stay whole. The
//     global ceiling keeps every browser entry (an operator-set value is
//     never reconciled away), the coverage tripwire finds no gap, and a save
//     round trip keeps both the switch and the policies on disk — so
//     switching back on restores the family under its saved policies.
//     Registration gating (the agent-level half) lives in pkg/agent's
//     browser_disabled_switch_test.go.

// TestBrowserEnabledSwitch_DefaultConfigSeedsTrue is R2's seed pin: the
// shipped default for tools.browser.enabled is TRUE, from the
// DefaultConfig() seed — the same place WarmAtBoot's default lives.
func TestBrowserEnabledSwitch_DefaultConfigSeedsTrue(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.Tools.Browser.Enabled {
		t.Fatal("DefaultConfig() seeds tools.browser.enabled=false, want true — off must be an operator's explicit choice, never a fresh install's surprise")
	}
}

// TestBrowserEnabledSwitch_LoadResolvesExactlyAsWritten is R2: a missing key
// stays true (the load overlays the operator's JSON on DefaultConfig()), and
// an explicit true or false is honoured as written — no second default, no
// coercion.
func TestBrowserEnabledSwitch_LoadResolvesExactlyAsWritten(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want bool
	}{
		{
			name: "missing key keeps the seeded true",
			doc:  `{"version":1,"gateway":{"port":58130}}`,
			want: true,
		},
		{
			name: "explicit true",
			doc:  `{"version":1,"tools":{"browser":{"enabled":true}}}`,
			want: true,
		},
		{
			name: "explicit false",
			doc:  `{"version":1,"tools":{"browser":{"enabled":false}}}`,
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadConfig([]byte(tc.doc))
			if err != nil {
				t.Fatalf("loadConfig: %v", err)
			}
			if cfg.Tools.Browser.Enabled != tc.want {
				t.Fatalf("tools.browser.enabled resolved to %v, want %v — the switch must resolve exactly as written (or, when absent, as seeded)", cfg.Tools.Browser.Enabled, tc.want)
			}
		})
	}
}

// TestBrowserEnabledSwitch_ExplicitFalseSurvivesSaveRoundTrip pins that an
// operator's explicit false is not dropped at marshal time the way the old
// browser_evaluate twin was (ToolConfig.Enabled carries no omitempty — keep
// it that way).
func TestBrowserEnabledSwitch_ExplicitFalseSurvivesSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	cfg := DefaultConfig()
	cfg.Tools.Browser.Enabled = false
	if err := saveConfigForTest(path, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Assert on the BYTES: a struct-only assertion can pass while the key was
	// dropped from disk (the browser_evaluate_switch precedent).
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	var onDisk map[string]any
	if unmarshalErr := json.Unmarshal(raw, &onDisk); unmarshalErr != nil {
		t.Fatalf("unmarshal saved config: %v", unmarshalErr)
	}
	tools, _ := onDisk["tools"].(map[string]any)
	browser, _ := tools["browser"].(map[string]any)
	if tools == nil || browser == nil {
		t.Fatal("the saved config has no tools.browser section at all")
	}
	got, present := browser["enabled"]
	if !present {
		t.Fatal("an explicitly-set tools.browser.enabled=false was DROPPED from the saved JSON — the operator's kill switch would revert to the seeded true on the next write")
	}
	if got != false {
		t.Fatalf("saved tools.browser.enabled = %v, want false", got)
	}

	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Tools.Browser.Enabled {
		t.Fatal("the reloaded config has tools.browser.enabled=true after an explicit false was saved — the operator's opt-out did not survive")
	}
}

// TestBrowserDisabled_PoliciesStaySavedAndCoveragePasses is R7: with the
// switch off, the tool-policy layer stays complete and the operator's saved
// browser policies survive both the boot-time reconciliation and a save round
// trip — so switching back on restores the family under exactly the policies
// it had. A missing browser TOOL must never tempt a repair into pruning its
// POLICY.
func TestBrowserDisabled_PoliciesStaySavedAndCoveragePasses(t *testing.T) {
	// The known-tool universe is built from the shipped ceiling itself —
	// pkg/config cannot import pkg/gateway's buildKnownBuiltinToolNames
	// (browser_d2_policy_test.go documents the drift tests that keep this
	// honest).
	base := DefaultConfig()
	known := make(map[string]struct{}, len(base.Sandbox.ToolPolicies))
	for name := range base.Sandbox.ToolPolicies {
		known[name] = struct{}{}
	}

	// An operator's explicit browser posture under a DISABLED family: the
	// value must survive whatever the disabled state does around it.
	cfg := DefaultConfig()
	cfg.Tools.Browser.Enabled = false
	const operatorTool = "browser_navigate"
	cfg.Sandbox.ToolPolicies[operatorTool] = "deny"

	if added := ReconcileToolPolicyCeiling(cfg, known); len(added) != 0 {
		t.Fatalf("ReconcileToolPolicyCeiling added %v to a complete ceiling — reconciliation must be a no-op here", added)
	}
	if gaps := ValidateToolPolicyCoverage(cfg, known); len(gaps) != 0 {
		t.Fatalf("ValidateToolPolicyCoverage reports %d gap(s) with tools.browser.enabled=false — a disabled family must not break the start-time coverage checks: %v", len(gaps), gaps)
	}
	if got := cfg.Sandbox.ToolPolicies[operatorTool]; got != "deny" {
		t.Fatalf("the operator's %s=%q policy did not survive reconciliation with the family disabled (got %q) — policies must stay saved so switching back on restores them", operatorTool, "deny", got)
	}

	// And the whole browser family keeps its ceiling entries, so the switch's
	// OFF is a registration gate, never a policy wipe. Every browser tool's
	// ceiling key carries the browser_ prefix (defaultToolPoliciesBrowser).
	const browserPrefix = "browser_"
	for name := range base.Sandbox.ToolPolicies {
		if len(name) < len(browserPrefix) || name[:len(browserPrefix)] != browserPrefix {
			continue
		}
		if _, ok := cfg.Sandbox.ToolPolicies[name]; !ok {
			t.Fatalf("ceiling entry for %q went missing while tools.browser.enabled=false — the disabled state must not shrink the saved policies", name)
		}
	}

	// The persistence half: an on-disk config with the switch off and a saved
	// browser posture reloads with both intact.
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := saveConfigForTest(path, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Tools.Browser.Enabled {
		t.Fatal("the reloaded config lost tools.browser.enabled=false — the switch did not survive the round trip")
	}
	if got := loaded.Sandbox.ToolPolicies[operatorTool]; got != "deny" {
		t.Fatalf("the operator's saved %s policy did not survive the save/reload round trip (got %q) — switching back on must restore the family under its saved policies", operatorTool, got)
	}
}
