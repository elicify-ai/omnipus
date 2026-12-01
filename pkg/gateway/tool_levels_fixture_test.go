// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
)

// Test fixture for the stored tool levels (Skills & Tools C-1, C-6, C-15).
//
// The levels are the only control over what a request advertises: there is no
// "Load tools on demand" switch (tools.manifest.compressed) and no fixed tier
// list. A gateway test whose subject is not tool discovery, and which scripts a
// call to a tool that must be offered on turn 1, therefore STORES the levels
// that make it, the way an install whose old loading switch was off converts to
// (Dataset D7 row 9, scenario S-44: every static tool Full).
//
// A name that is not stored resolves to Hidden on any config that stores at
// least one level (pkg/config::ResolveToolVisibility), so a stub tool a test
// registers outside the static catalog must be named here to be offered.
//
// This is the pkg/gateway twin of pkg/agent's everyToolFull: the two packages
// do not share test files.

// everyToolFull stores every static tool (and each extra name: a stub tool the
// test registers itself) at the Full level on cfg, so the turn offers every
// tool the agent's policy allows.
func everyToolFull(cfg *config.Config, extra ...string) {
	levels := make(map[string]string, len(extra)+64)
	for _, name := range coreagent.AllStaticToolNames() {
		levels[name] = config.VisibilityFull
	}
	levels["serve_web"] = config.VisibilityFull
	for _, name := range extra {
		levels[name] = config.VisibilityFull
	}
	cfg.Sandbox.ToolVisibility = levels
}
