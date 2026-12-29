// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// Browser parity spec #2306, FR-043 / S-043.1: the per-agent half of "read the
// browser permissions of Mia, Jim,
// Planner, Researcher, General Purpose; of Omnipus and the hidden system
// agents".
//
// Oracle: docs/internal/specs/browser-agent-parity-spec.md, "Permissions",
// as corrected in spec commit a7f71b9566:
//
//	"Mia, Jim, Planner, Researcher and General Purpose keep every browser
//	 tool they have today (allow; upload on ask) and follow the defaults
//	 above for the new names: browser_login ask, browser_steps allow."
//	"Omnipus and the hidden system agents get no browser tool; the two new
//	 names are denied for Omnipus explicitly."
//
// Expected values come from that spec text, never from today's inventory.
package coreagent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// parityS043BrowserPermissionTable is the spec's Permissions table for the
// 20 browser tools of "Tools after the Change": upload and login "ask",
// evaluate and steps "allow", every other browser tool "allow".
var parityS043BrowserPermissionTable = map[string]config.ToolPolicy{
	"browser_navigate":      config.ToolPolicyAllow,
	"browser_click":         config.ToolPolicyAllow,
	"browser_type":          config.ToolPolicyAllow,
	"browser_press_key":     config.ToolPolicyAllow,
	"browser_hover":         config.ToolPolicyAllow,
	"browser_wait":          config.ToolPolicyAllow,
	"browser_get_text":      config.ToolPolicyAllow,
	"browser_snapshot":      config.ToolPolicyAllow,
	"browser_screenshot":    config.ToolPolicyAllow,
	"browser_evaluate":      config.ToolPolicyAllow,
	"browser_upload_file":   config.ToolPolicyAsk,
	"browser_handle_dialog": config.ToolPolicyAllow,
	"browser_open_tab":      config.ToolPolicyAllow,
	"browser_list_tabs":     config.ToolPolicyAllow,
	"browser_switch_tab":    config.ToolPolicyAllow,
	"browser_handover":      config.ToolPolicyAllow,
	"browser_steps":         config.ToolPolicyAllow,
	"browser_login":         config.ToolPolicyAsk,
	"browser_select_option": config.ToolPolicyAllow,
	"browser_close_tab":     config.ToolPolicyAllow,
}

// TestParity_S043_1_MiaAndJimEffectiveBrowserPermissionsMatchTheTable:
// Mia and Jim get every row of the spec's Permissions table. An agent with
// no entry of its own rides the ceiling (ADR-077), so the assertion is on
// the inventory's effective value for each of the 20 browser tools — an
// exact map match, so a wrong default or a stray entry cannot hide.
//
// Fails today because browser_login and browser_steps do not exist in the
// static catalog yet, so neither agent carries the table's "ask" / "allow"
// rows for them.
func TestParity_S043_1_MiaAndJimEffectiveBrowserPermissionsMatchTheTable(t *testing.T) {
	for _, id := range []CoreAgentID{IDMia, IDJim} {
		inv := ADR090RolePolicyInventory(id)
		for name, want := range parityS043BrowserPermissionTable {
			if got := inv[name]; got != want {
				t.Errorf("agent %s: browser tool %s resolves to %q, want %q (spec commit a7f71b9566 Permissions: the five keep every browser tool; FR-043)",
					id, name, got, want)
			}
		}
	}
}

// TestParity_S043_1_OmnipusDeniesTheTwoNewNamesExplicitly: Omnipus gets no
// browser tool, and the two new names (browser_login, browser_steps) are
// denied for it EXPLICITLY — a persisted per-agent deny entry, not a silent
// ride on some other layer (spec commit a7f71b9566, "Permissions").
//
// Fails today because the two names are not in the static catalog yet, so
// the sparse persisted seed carries no entry for them at all.
func TestParity_S043_1_OmnipusDeniesTheTwoNewNamesExplicitly(t *testing.T) {
	inv := ADR090RolePolicyInventory(IDOmnipus)
	for name := range parityS043BrowserPermissionTable {
		if got := inv[name]; got != config.ToolPolicyDeny {
			t.Errorf("agent omnipus: browser tool %s resolves to %q, want deny — Omnipus gets no browser tool (spec commit a7f71b9566, Permissions; FR-043)",
				name, got)
		}
	}
	sparse := adr090SparseRolePolicies(IDOmnipus)
	for _, name := range []string{"browser_login", "browser_steps"} {
		got, ok := sparse[name]
		if !ok {
			t.Errorf("agent omnipus: the persisted per-agent policy map has no entry for %q; the two new names are denied for it explicitly (spec commit a7f71b9566, Permissions; FR-043)",
				name)
			continue
		}
		if got != config.ToolPolicyDeny {
			t.Errorf("agent omnipus: persisted policy for %s = %q, want an explicit deny (spec commit a7f71b9566, Permissions)",
				name, got)
		}
	}
}

// TestParity_S043_1_PlannerResearcherWorkerKeepTheirBrowserTools: Planner,
// Researcher and General Purpose keep every browser tool they have today —
// all allow, upload ask (the table of 22 Oct) — and follow the normal
// defaults for the two new names: login "ask", steps "allow" (the spec's Permissions sentence).
//
// Fails today because browser_login/browser_steps are not in the catalog
// yet, so their inventory rows are not the table's "ask"/"allow".
func TestParity_S043_1_PlannerResearcherWorkerKeepTheirBrowserTools(t *testing.T) {
	for _, id := range []CoreAgentID{IDPlanner, IDResearcher, IDWorker} {
		inv := ADR090RolePolicyInventory(id)
		for name, want := range parityS043BrowserPermissionTable {
			if got := inv[name]; got != want {
				t.Errorf("agent %s: browser tool %s resolves to %q, want %q (these agents keep their browser tools and follow the normal defaults for the new names — spec commit a7f71b9566, FR-043)",
					id, name, got, want)
			}
		}
	}
}

// TestParity_S043_1_HiddenSystemAgentsGetNoBrowserTool: the hidden system
// agents (Judge, Plan Supervisor) get no browser tool — every browser tool
// of the table resolves to deny for them. Unlike Omnipus they need no
// explicit persisted entry: the spec only says "The rest: none"
// (S-043.1, spec commit a7f71b9566).
//
// Fails today because browser_login/browser_steps are not in the catalog
// yet, so those two names resolve to "" instead of deny for both agents.
func TestParity_S043_1_HiddenSystemAgentsGetNoBrowserTool(t *testing.T) {
	for _, id := range []CoreAgentID{IDJudge, IDPlanSupervisor} {
		inv := ADR090RolePolicyInventory(id)
		for name := range parityS043BrowserPermissionTable {
			if got := inv[name]; got != config.ToolPolicyDeny {
				t.Errorf("hidden system agent %s: browser tool %s resolves to %q, want deny — the hidden system agents get no browser tool (S-043.1, FR-043)",
					id, name, got)
			}
		}
	}
}
