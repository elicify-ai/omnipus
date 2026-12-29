// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// Browser parity spec #2306, FR-043 / S-043.
//
// Oracle: docs/internal/specs/browser-agent-parity-spec.md — the
// "Permissions" table under "User Promises and Permissions" (row "Permissions":
// every tool follows the normal tool permission;
// with Auto-approve on, no tool of this work asks) and scenario S-043.2
// ("an existing installation whose saved list lacks upload, login and
// steps ... Upload 'ask', login 'ask', steps 'allow'; every saved entry is
// unchanged"). Every expected value below is transcribed from that spec —
// never from today's code.
package config

import (
	"testing"
)

// parityS043BrowserPermissionTable is the spec's Permissions table for the
// 20 browser tools (spec "Tools after the Change"), transcribed from the
// spec's Permissions rows:
//
//	browser_upload_file  — "ask" (as today in the global list)
//	browser_login        — "ask"
//	browser_evaluate     — allow (as today)
//	browser_steps        — allow
//	browser_screenshot (PDF, recording) — allow (as today)
//	all other browser tools — allow (as today)
var parityS043BrowserPermissionTable = map[string]string{
	"browser_navigate":      "allow",
	"browser_click":         "allow",
	"browser_type":          "allow",
	"browser_press_key":     "allow",
	"browser_hover":         "allow",
	"browser_wait":          "allow",
	"browser_get_text":      "allow",
	"browser_snapshot":      "allow",
	"browser_screenshot":    "allow",
	"browser_evaluate":      "allow",
	"browser_upload_file":   "ask",
	"browser_handle_dialog": "allow",
	"browser_open_tab":      "allow",
	"browser_list_tabs":     "allow",
	"browser_switch_tab":    "allow",
	"browser_handover":      "allow",
	"browser_steps":         "allow",
	"browser_login":         "ask",
	"browser_select_option": "allow",
	"browser_close_tab":     "allow",
}

// parityS043NewToolNames are the names this landing adds (spec "Two names
// in, none out" — Traceability Matrix, FR-043 row; existing-tests table
// "Permission and catalogue lists ... Two names in, none out").
var parityS043NewToolNames = []string{"browser_login", "browser_steps"}

// TestParity_S043_1_FreshInstallCeilingMatchesPermissionTable is S-043.1
// ("fresh installation ... read each agent's permissions ... exactly the
// table in 'Permissions'") at the global-ceiling layer: the shipped
// default ceiling carries every one of the 20 browser tools with exactly
// the spec's value. Fails today because the ceiling has no entries for
// browser_login ("ask") and browser_steps ("allow") — the two names this
// landing adds.
func TestParity_S043_1_FreshInstallCeilingMatchesPermissionTable(t *testing.T) {
	ceiling := DefaultToolPolicyCeiling()
	if len(ceiling) == 0 {
		t.Fatal("DefaultToolPolicyCeiling() returned no keys — the shipped ceiling is broken, so this check would pass vacuously")
	}
	for _, name := range parityS043NewToolNames {
		if _, ok := ceiling[name]; !ok {
			t.Errorf("fresh-install ceiling has no entry for %q; the spec's Permissions table ships %q for it (FR-043)", name, parityS043BrowserPermissionTable[name])
		}
	}
	for name, want := range parityS043BrowserPermissionTable {
		if got, ok := ceiling[name]; ok && got != want {
			t.Errorf("fresh-install ceiling %s = %q, want %q (spec Permissions table, FR-043)", name, got, want)
		}
	}
}

// TestParity_S043_2_ExistingInstallReconcileAddsTheThreeKeepsSaved is
// S-043.2: an existing installation whose saved ceiling lacks upload, login
// and steps and holds an allow, an ask and a deny of its own for other
// browser tools. On load, ReconcileToolPolicyCeiling adds upload "ask",
// login "ask" and steps "allow" and leaves every saved entry unchanged.
//
// Fails today because the shipped ceiling has no default for
// browser_login/browser_steps, so the reconcile has nothing to add for
// them ("no shipped default to reconcile from — skip rather than guess").
func TestParity_S043_2_ExistingInstallReconcileAddsTheThreeKeepsSaved(t *testing.T) {
	// Saved ceiling of an installation that predates this landing: entries
	// for the 17 browser tools it knew, none for the three of S-043.2.
	// Among its own values: an allow (browser_click), an ask
	// (browser_screenshot — differs from the shipped "allow", so an
	// overwrite would be visible) and a deny (browser_type — likewise).
	saved := map[string]string{
		"browser_navigate":      "allow",
		"browser_click":         "allow",
		"browser_type":          "deny",
		"browser_press_key":     "allow",
		"browser_hover":         "allow",
		"browser_wait":          "allow",
		"browser_get_text":      "allow",
		"browser_snapshot":      "allow",
		"browser_screenshot":    "ask",
		"browser_evaluate":      "allow",
		"browser_handle_dialog": "allow",
		"browser_open_tab":      "allow",
		"browser_list_tabs":     "allow",
		"browser_switch_tab":    "allow",
		"browser_handover":      "allow",
		"browser_select_option": "allow",
		"browser_close_tab":     "allow",
	}
	cfg := &Config{}
	cfg.Sandbox.ToolPolicies = saved

	knownTools := make(map[string]struct{}, len(parityS043BrowserPermissionTable))
	for name := range parityS043BrowserPermissionTable {
		knownTools[name] = struct{}{}
	}

	ReconcileToolPolicyCeiling(cfg, knownTools)

	// The three added entries carry exactly the spec's values.
	for _, name := range []string{"browser_upload_file", "browser_login", "browser_steps"} {
		got, ok := cfg.Sandbox.ToolPolicies[name]
		if !ok {
			t.Errorf("after reconcile, the saved ceiling still has no entry for %q; S-043.2 adds %q on load", name, parityS043BrowserPermissionTable[name])
			continue
		}
		if got != parityS043BrowserPermissionTable[name] {
			t.Errorf("after reconcile, %s = %q, want %q (S-043.2: upload \"ask\", login \"ask\", steps \"allow\")", name, got, parityS043BrowserPermissionTable[name])
		}
	}

	// Every saved entry is unchanged — the expected final map is the saved
	// ceiling exactly as it was, plus the three added entries with the
	// spec's values. The spec's Permissions table decides the FRESH ceiling
	// (S-043.1); an operator's saved "ask"/"deny" survives the reconcile
	// untouched (ReconcileToolPolicyCeiling never overwrites).
	wantFinal := map[string]string{
		"browser_navigate":      "allow",
		"browser_click":         "allow",
		"browser_type":          "deny",
		"browser_press_key":     "allow",
		"browser_hover":         "allow",
		"browser_wait":          "allow",
		"browser_get_text":      "allow",
		"browser_snapshot":      "allow",
		"browser_screenshot":    "ask",
		"browser_evaluate":      "allow",
		"browser_handle_dialog": "allow",
		"browser_open_tab":      "allow",
		"browser_list_tabs":     "allow",
		"browser_switch_tab":    "allow",
		"browser_handover":      "allow",
		"browser_select_option": "allow",
		"browser_close_tab":     "allow",
		"browser_upload_file":   "ask",   // added (S-043.2)
		"browser_login":         "ask",   // added (S-043.2)
		"browser_steps":         "allow", // added (S-043.2)
	}
	if len(cfg.Sandbox.ToolPolicies) != len(wantFinal) {
		t.Errorf("after reconcile the ceiling holds %d browser entries, want %d — nothing added beyond the three, nothing removed", len(cfg.Sandbox.ToolPolicies), len(wantFinal))
	}
	for name, want := range wantFinal {
		got, ok := cfg.Sandbox.ToolPolicies[name]
		if !ok {
			t.Errorf("after reconcile, %s vanished from the ceiling; saved entries are never removed (S-043.2)", name)
			continue
		}
		if got != want {
			t.Errorf("after reconcile, %s = %q, want %q", name, got, want)
		}
	}

	// The three own values of the scenario, by name, so a failure says
	// which saved entry moved.
	for name, want := range map[string]string{
		"browser_click":      "allow", // the saved allow
		"browser_screenshot": "ask",   // the saved ask (differs from the shipped "allow")
		"browser_type":       "deny",  // the saved deny
	} {
		if got := cfg.Sandbox.ToolPolicies[name]; got != want {
			t.Errorf("saved entry %s = %q, want %q — ReconcileToolPolicyCeiling must never overwrite an operator-set value (ADR-077)", name, got, want)
		}
	}

	// A saved deny stays a denial after the reconcile: nothing in the
	// added entries or the merge may widen it ("a saved 'deny' stays a
	// denial, also with Auto-approve on" — spec, Fresh and existing
	// installations note).
	if got := cfg.Sandbox.ToolPolicies["browser_type"]; got == "allow" {
		t.Errorf("saved deny for browser_type widened to %q by the reconcile", got)
	}
}

// TestParity_S043_2_ReconcileWithoutAShippedDefaultAddsNothing is the
// guard the S-043.2 fix must not break: a name with no shipped default is
// skipped rather than guessed (validate.go's own contract). It pins the
// instrument: if the reconcile started inventing values, the main S-043.2
// test could pass for the wrong reason.
func TestParity_S043_2_ReconcileWithoutAShippedDefaultAddsNothing(t *testing.T) {
	cfg := &Config{}
	cfg.Sandbox.ToolPolicies = map[string]string{"browser_click": "deny"}
	ReconcileToolPolicyCeiling(cfg, map[string]struct{}{"browser_not_a_real_tool": {}})
	if got, ok := cfg.Sandbox.ToolPolicies["browser_not_a_real_tool"]; ok {
		t.Errorf("reconcile invented an entry for an unknown tool: %s=%q; it must skip names with no shipped default", "browser_not_a_real_tool", got)
	}
	if got := cfg.Sandbox.ToolPolicies["browser_click"]; got != "deny" {
		t.Errorf("saved entry moved: browser_click=%q, want deny", got)
	}
}
