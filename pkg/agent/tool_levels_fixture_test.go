// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
)

// Test fixtures for the stored tool levels (Skills & Tools C-1, C-6, C-15).
//
// The levels are the only control over what a request advertises: there is no
// "Load tools on demand" switch and no fixed tier list. A test that needs a
// particular surface therefore STORES the levels that make it, the way a
// converted or hand-edited install holds them:
//
//   - nothing stored: every tool has its fresh-install starting level (Dataset
//     D7 row 18: the 36 upfront tools Full, serve_web with its short
//     description, the rest Hidden) — what a config built without levels gets;
//   - every static tool Full (everyToolFull): the shape an install whose old
//     "Load tools on demand" switch was off converts to (D7 row 9, S-44), the
//     surface a test uses when the subject is not discovery and the tool it
//     calls must be offered on turn 1;
//   - a hand-picked set of levels (freshInstallLevels plus overrides).
//
// A name that is not stored resolves to Hidden on any config that stores at
// least one level (pkg/config::ResolveToolVisibility), so a stub tool a test
// registers outside the static catalog must be named here to be offered.

// everyToolFullLevels returns a level map that stores Full for every static
// tool plus each extra name (a stub tool registered outside the catalog).
func everyToolFullLevels(extra ...string) map[string]string {
	levels := make(map[string]string, len(extra)+64)
	for _, name := range coreagent.AllStaticToolNames() {
		levels[name] = config.VisibilityFull
	}
	levels["serve_web"] = config.VisibilityFull
	for _, name := range extra {
		levels[name] = config.VisibilityFull
	}
	return levels
}

// everyToolFull stores every static tool (and each extra name) at the Full
// level on cfg, so the turn offers every tool the agent's policy allows.
func everyToolFull(cfg *config.Config, extra ...string) {
	cfg.Sandbox.ToolVisibility = everyToolFullLevels(extra...)
}

// offerToolLevels stores the Full level for names so the C-6 offer gate lets
// their calls run (the fixtures' tools are offered, not discovery subjects).
// On a config with no stored levels it uses the D7 row 9 every-tool-Full
// surface — adding only the stub names to a nil map would make Levels
// non-nil and drop every unstored catalog tool from the request
// (pkg/config::ResolveToolVisibility resolves an absent name to Hidden).
// A config that already stores levels keeps them; only names are added.
func offerToolLevels(cfg *config.Config, names ...string) {
	if cfg == nil {
		return
	}
	if cfg.Sandbox.ToolVisibility == nil {
		everyToolFull(cfg, names...)
		return
	}
	for _, name := range names {
		cfg.Sandbox.ToolVisibility[name] = config.VisibilityFull
	}
}

// freshInstallLevels returns a level map that stores, for every static tool,
// the level a fresh install starts it at (Dataset D7 row 18), then applies
// overrides. Storing the fresh-install levels explicitly lets a test change one
// tool's level without every unstored tool falling to Hidden.
func freshInstallLevels(overrides map[string]string) map[string]string {
	levels := make(map[string]string, len(overrides)+64)
	for _, name := range coreagent.AllStaticToolNames() {
		levels[name] = freshSurface.LevelOf(name)
	}
	levels["serve_web"] = freshSurface.LevelOf("serve_web")
	for name, level := range overrides {
		levels[name] = level
	}
	return levels
}

// listEveryTool returns the fresh-install levels with every tool that starts
// below Full raised to the name and short description level, so the "More
// tools" block lists every tool the agent may use (what the removed
// "preview all lazy tools" switch did). Extra names are listed too.
func listEveryTool(extra ...string) map[string]string {
	levels := freshInstallLevels(nil)
	for name, level := range levels {
		if level == config.VisibilityHidden {
			levels[name] = config.VisibilityNameAndDescription
		}
	}
	for _, name := range extra {
		levels[name] = config.VisibilityNameAndDescription
	}
	return levels
}
