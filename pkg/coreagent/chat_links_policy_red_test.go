// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// RED pack for show_to_user policy (BS-6.14, SEC-16, FR-019).
// Expected postures come from the chat-links spec, not from the seed maps.
package coreagent_test

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestShowToUser_PolicySeed(t *testing.T) {
	// BS-6.14 test 12 adds exactly one tool (show_to_user). The release
	// catalog this branch merged is 121 — origin/release/v0.1.1 at 1fdbc5599
	// added set_channel_outbound; counted 2026-11-08 the catalog_count_test
	// way, the seed.go literal and the defaults.go policy ceiling agree at
	// 121, entry for entry. The office preview work adds preview_document on
	// top — and browser parity #2306 FR-043 adds browser_login and
	// browser_steps (FR-036), plus +1 create_image (#2310) — so the pin is 126.
	if got := len(coreagent.AllStaticToolNames()); got != 126 {
		t.Errorf("static catalog size = %d, want 126 (release catalog 121 + preview_document + show_to_user + browser_login + browser_steps; +1 create_image (#2310); BS-6.14 test 12, FR-043)", got)
	}
	inCatalog := false
	for _, name := range coreagent.AllStaticToolNames() {
		if name == "show_to_user" {
			inCatalog = true
		}
	}
	if !inCatalog {
		t.Errorf("show_to_user is absent from AllStaticToolNames — required by FR-019")
	}

	if got := tools.AutoApproveClassOf("show_to_user"); got != tools.AutoRuns {
		t.Errorf("AutoApproveClassOf(show_to_user) = %s, want runs (FR-019 AutoRuns)", got)
	}
	// Skills & Tools C-15 deleted the fixed tier lists; a tool with no stored
	// level starts at its fresh-install level (Dataset D7 row 18). BS-6.14 says
	// show_to_user stays lazy and leaves the 36 upfront tools and the one listed
	// tool unchanged, so it starts Hidden: no definition, no manifest line,
	// findable through ToolSearch.
	var fresh tools.ToolSurface
	if got := fresh.LevelOf("show_to_user"); got != config.VisibilityHidden {
		t.Errorf("show_to_user starts at level %q, want %q (BS-6.14: stays lazy; D7 row 18)", got, config.VisibilityHidden)
	}
	if got := fresh.TierOf("show_to_user"); got != tools.ManifestLazy {
		t.Errorf("TierOf(show_to_user) = %v, want ManifestLazy", got)
	}

	custom := coreagent.NewCustomAgentToolsCfg()
	if custom == nil || custom.Builtin.Policies["show_to_user"] != config.ToolPolicyAllow {
		t.Errorf("NewCustomAgentToolsCfg show_to_user = %q, want allow (BS-6.14 fresh custom Main)", custom.Builtin.Policies["show_to_user"])
	}
	worker := coreagent.NewCustomAgentToolsCfg()
	coreagent.RestrictForWorkerTier(worker)
	if worker.Builtin.Policies["show_to_user"] != config.ToolPolicyDeny {
		t.Errorf("worker-tier show_to_user = %q, want deny (BS-6.14 / workerTierDeniedTools)", worker.Builtin.Policies["show_to_user"])
	}

	cfg := config.DefaultConfig()
	if !coreagent.SeedConfig(cfg) {
		t.Fatal("SeedConfig on an empty config must seed")
	}
	wantEffective := map[string]string{
		string(coreagent.IDMia):            "allow",
		string(coreagent.IDJim):            "allow",
		string(coreagent.IDOmnipus):        "deny",
		string(coreagent.IDPlanner):        "deny",
		string(coreagent.IDResearcher):     "deny",
		string(coreagent.IDWorker):         "deny",
		string(coreagent.IDJudge):          "deny",
		string(coreagent.IDPlanSupervisor): "deny",
	}
	for id, want := range wantEffective {
		if got := resolveFor(t, cfg, id, "show_to_user", nil); got != want {
			t.Errorf("effective policy (%s, show_to_user) = %q, want %q (BS-6.14 / SEC-16)", id, got, want)
		}
	}

	// Omnipus persists an explicit deny (D-F2), not a missing key that happens to resolve deny.
	omni := findSeeded(t, cfg, string(coreagent.IDOmnipus))
	if omni.Tools == nil || omni.Tools.Builtin.Policies["show_to_user"] != config.ToolPolicyDeny {
		got := ""
		if omni.Tools != nil {
			got = string(omni.Tools.Builtin.Policies["show_to_user"])
		}
		t.Errorf("omnipus explicit show_to_user = %q, want deny (D-F2 / SEC-16)", got)
	}

	known := map[string]struct{}{}
	for _, name := range coreagent.AllStaticToolNames() {
		known[name] = struct{}{}
	}
	known["show_to_user"] = struct{}{}

	upgraded := config.DefaultConfig()
	delete(upgraded.Sandbox.ToolPolicies, "show_to_user")
	config.ReconcileToolPolicyCeiling(upgraded, known)
	if upgraded.Sandbox.ToolPolicies["show_to_user"] != string(config.ToolPolicyAllow) {
		t.Errorf("reconciled ceiling show_to_user = %q, want allow (BS-6.14 old install)", upgraded.Sandbox.ToolPolicies["show_to_user"])
	}

	operator := config.DefaultConfig()
	operator.Sandbox.ToolPolicies["show_to_user"] = string(config.ToolPolicyDeny)
	config.ReconcileToolPolicyCeiling(operator, known)
	if operator.Sandbox.ToolPolicies["show_to_user"] != string(config.ToolPolicyDeny) {
		t.Errorf("Reconcile overwrote operator deny with %q (BS-6.14)", operator.Sandbox.ToolPolicies["show_to_user"])
	}
}
