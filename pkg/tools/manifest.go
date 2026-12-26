// Omnipus — Tool manifest optimization (v0.1.0)
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package tools — manifest tiers and the "More tools" block header.
//
// Each turn sends the tools whose stored level is full as callable defs;
// every other allowed tool is listed in a compact text block at its level
// (or not at all at hidden) and loaded on demand via the `ToolSearch` infra
// tool. The stored levels are the only control (Skills & Tools C-6, C-15;
// manifest_levels.go); the fixed tier lists are gone.

package tools

import (
	"sort"
)

// ManifestTier classifies how a tool is presented to the LLM on a turn
// (ToolSurface.TierOf).
type ManifestTier int

const (
	// ManifestFull — tools at the full level, sent as callable defs every turn.
	ManifestFull ManifestTier = iota
	// ManifestLazy — every other allowed tool; listed in the compact manifest
	// block at its level and made callable on demand via the `ToolSearch`
	// infra tool.
	ManifestLazy
	// ManifestInfra — infrastructure tools (the `ToolSearch` infra tool) that are
	// always callable when registered but never appear in the manifest block itself.
	ManifestInfra
)

// infraManifestToolNames is the set of infrastructure tools that are always
// callable when registered but must never appear in the manifest block (they
// exist to drive the manifest mechanism itself).
var infraManifestToolNames = map[string]struct{}{
	"ToolSearch": {},
}

// administrativeToolNames is the exact, drift-tested "destructive-and-
// install-wide" set (ADR-071 §3.2.1): Tier 3 tools whose invocation destroys
// or overwrites state that no other tool in the catalog can reconstruct, or
// alters install-wide configuration.
//
// This set exists ONLY to narrow D2's speculative cross-category ambiguity
// clause (searchCrossCategoryRatio, search_ambiguity.go) — it is not a
// policy mechanism and never denies anything on its own. A name here whose
// policy is "allow" is still fully loadable by exact name, and still
// promotable by a query that lands it in the confident (score-band)
// clause — the narrowing applies to the speculative band alone.
//
// Membership is pinned by
// TestAdministrativeToolNames_Drift — do not hand-edit this map without
// updating that test's literal list too.
var administrativeToolNames = map[string]struct{}{
	// environment_setup (ADR-090 ES-FR-01, review finding GS-22): installs
	// packages, with shared scope into the store every workspace uses —
	// install-wide state. Classifying it here narrows only ToolSearch's speculative
	// cross-category promotion; it is NOT a policy mechanism (the tool's
	// policy is the ordinary two-level ask) and does not make it Admin-only.
	"environment_setup": {},
	"delete_agent":      {},
	"delete_task":       {},
	"delete_workspace":  {},
	"remove_mcp_server": {},
	// remove_secret (omnipus-system-agent FR-077, WU-6): deletes a stored
	// credential version install-wide; Omnipus only, ships ask.
	"remove_secret":     {},
	"disable_channel":   {},
	"enable_channel":    {},
	"add_mcp_server":    {},
	"configure_channel": {},
	// connect_channel (omnipus-system-agent FR-080, WU-7): saves, binds,
	// enables and live-starts a channel install-wide; Omnipus only, ships ask.
	"connect_channel": {},
	// set_channel_outbound (channels FR-032): changes which people and groups
	// a connection may start messages to; every chat-capable agent may use it
	// (founder Q4, 2026-11-03), and it always asks.
	"set_channel_outbound": {},
	"configure_provider":   {},
	"set_config":           {},
	"stop_plan":            {},
}

// administrativeExemptNames carries a one-line reason for every static tool
// name that matches TestAdministrativeToolNames_Drift's coverage-tripwire
// pattern (a delete_*/remove_*/disable_*/purge_*/wipe_*/revoke_*/drop_*/
// reset_*/destroy_* name, or the literal "set_config") but is deliberately
// NOT in administrativeToolNames — so a future tool matching the pattern
// fails the build until a human records why it's exempt, rather than
// silently passing it through.
var administrativeExemptNames = map[string]string{}

// isAdministrativeToolName reports whether name is in the drift-tested
// destructive-and-install-wide set (ADR-071 §3.2.1).
func isAdministrativeToolName(name string) bool {
	_, ok := administrativeToolNames[name]
	return ok
}

// AdministrativeToolNames returns a sorted copy of the administrative
// (destructive-and-install-wide) tool name set. Exported for tests and
// tooling that needs to enumerate it.
func AdministrativeToolNames() []string {
	names := make([]string, 0, len(administrativeToolNames))
	for n := range administrativeToolNames {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// InfraManifestToolNames returns a sorted copy of the infrastructure tool name
// set (currently just "ToolSearch"). These are always callable when registered and
// never appear in the manifest block. Exported as the single source of truth so
// the agent loop's force-include logic does not re-list the names.
func InfraManifestToolNames() []string {
	names := make([]string, 0, len(infraManifestToolNames))
	for n := range infraManifestToolNames {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// IsInfraManifestTool reports whether name is an infrastructure tool
// (ToolSearch): always callable when registered, never listed in the block.
func IsInfraManifestTool(name string) bool {
	_, ok := infraManifestToolNames[name]
	return ok
}

// manifestHeader is the two-line head of the "More tools" block. FR-044:
// state plainly that more tools exist than are listed here (the unlisted
// set is deliberate, ADR-071 D3 §4.3) and that ToolSearch's `query` finds
// them by description. FR-033 keeps the header at exactly 2 lines.
const manifestHeader = "# More tools (load before use)\n" +
	"These tools are available but not loaded — call `ToolSearch` with its exact name in `names` to load one, then call it. Many more tools than are listed here exist; describe what you need in `query` to find and load them.\n"
