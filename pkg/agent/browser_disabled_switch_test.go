package agent

// browser_disabled_switch_test.go — issue #1302, "off means off":
// tools.browser.enabled=false is the operator's
// kill switch for the whole browser family. Before the fix the only reader of
// the switch was the gateway's boot warm-up predicate
// (pkg/gateway/gateway_boot_browser.go::browserWarmUpEnabled), so an operator
// who set it false still got every browser_* tool offered to every agent and a
// Chrome launched on first use or on a panel open.
//
// These tests pin the two halves the fix owns:
//
//   - R1 (boot with the switch off): no browser tool is registered on any
//     agent, the panel's resolution says "not registered" instead of building
//     a browser, and no lazy path can mint a manager — a fresh install with
//     the switch off starts no Chrome.
//
//   - R6 (flipping the switch while running): the same config reload a
//     Settings save runs applies it live, like the neighbouring browser
//     settings do, and leaves no half state — the workspace Chrome is closed
//     by the same prune that handles removed agents (pruneRemovedBrowsers),
//     and flipping back on restores the whole family against the policies
//     that stayed saved (R7's config-level half lives in pkg/config).

import (
	"context"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

// requireNoBrowserToolsOnAnyAgent asserts the R1 headline property: not one
// browser_* tool is registered on any agent in the loop's registry. It ranges
// over every tool rather than checking a fixed name list, so a future browser
// tool cannot quietly reintroduce itself past this assertion.
func requireNoBrowserToolsOnAnyAgent(t *testing.T, al *AgentLoop) {
	t.Helper()
	ids := al.GetRegistry().ListAgentIDs()
	require.NotEmpty(t, ids, "instrument: the harness must have agents to inspect")
	for _, id := range ids {
		inst, ok := al.GetRegistry().GetAgent(id)
		require.True(t, ok, "agent %q vanished from the registry mid-test", id)
		for _, tool := range inst.Tools.GetAll() {
			name := tool.Name()
			require.NotContains(t, name, "browser_",
				"agent %q has browser tool %q registered while tools.browser.enabled is false — off must mean off", id, name)
		}
	}
}

// browserCatalogueFamily derives the expected browser family from the seeded
// global tool-policy ceiling (sandbox.tool_policies) — the config's own
// static catalogue of the family — so the test never trusts a family list
// typed into itself. One name is removed: the ceiling seeds
// browser_upload_file, but the registrar deliberately does not register it
// yet (FR-029 — its ask verdict would raise an approval a delegated run has
// nobody to answer), so the catalogue-minus-that-one is the family the
// registry must carry.
func browserCatalogueFamily(t *testing.T, cfg *config.Config) map[string]struct{} {
	t.Helper()
	family := make(map[string]struct{})
	for name := range cfg.Sandbox.ToolPolicies {
		if strings.HasPrefix(name, "browser_") {
			family[name] = struct{}{}
		}
	}
	delete(family, "browser_upload_file")
	require.Greater(t, len(family), 1,
		"instrument: the ceiling must catalogue a real browser family, not a single verb")
	require.Contains(t, family, "browser_navigate",
		"instrument: the ceiling must catalogue the family's navigate verb")
	return family
}

// requireBrowserFamilyRegistered demands the catalogue family, whole, on
// every agent. Run against the registry directly — a fault that shrinks the
// family on ANY pass (boot included) fails here, not just on the way back.
func requireBrowserFamilyRegistered(t *testing.T, al *AgentLoop, family map[string]struct{}) {
	t.Helper()
	ids := al.GetRegistry().ListAgentIDs()
	require.NotEmpty(t, ids, "instrument: the harness must have agents to inspect")
	for _, id := range ids {
		inst, ok := al.GetRegistry().GetAgent(id)
		require.True(t, ok, "agent %q vanished from the registry mid-test", id)
		for name := range family {
			_, found := inst.Tools.Get(name)
			require.True(t, found,
				"agent %q is missing %q while tools.browser.enabled is true — the family must register whole", id, name)
		}
	}
}

// browserToolsSnapshot captures one agent's browser family with each tool's
// effective permission. The expected set comes from the live registry and the
// same policy oracle the tool-call gate uses — never from a list typed into
// the test — so a browser tool added later is covered by this check without
// editing it.
func browserToolsSnapshot(t *testing.T, inst *AgentInstance) map[string]string {
	t.Helper()
	snap := make(map[string]string)
	for _, tool := range inst.Tools.GetAll() {
		name := tool.Name()
		if !strings.HasPrefix(name, "browser_") {
			continue
		}
		snap[name] = tools.EffectiveToolPolicy(inst.LoadToolPolicy(), tools.ScopeCore, inst.AgentType, name)
	}
	return snap
}

// browserToolsPerAgent ranges the snapshot over every agent in the registry.
func browserToolsPerAgent(t *testing.T, al *AgentLoop) map[string]map[string]string {
	t.Helper()
	ids := al.GetRegistry().ListAgentIDs()
	require.NotEmpty(t, ids, "instrument: the harness must have agents to inspect")
	perAgent := make(map[string]map[string]string, len(ids))
	for _, id := range ids {
		inst, ok := al.GetRegistry().GetAgent(id)
		require.True(t, ok, "agent %q vanished from the registry mid-test", id)
		perAgent[id] = browserToolsSnapshot(t, inst)
	}
	return perAgent
}

// requireBrowserFamilyRestored is the enabled-side counterpart, strict: an
// off -> on must bring back EVERY browser tool the agent had before the
// switch, with the SAME effective permission, for every agent. A restore that
// brings back only part of the family — or a family member with a drifted
// permission — fails here.
func requireBrowserFamilyRestored(t *testing.T, al *AgentLoop, before map[string]map[string]string) {
	t.Helper()
	ids := al.GetRegistry().ListAgentIDs()
	require.NotEmpty(t, ids, "instrument: the harness must have agents to inspect")
	for _, id := range ids {
		inst, ok := al.GetRegistry().GetAgent(id)
		require.True(t, ok, "agent %q vanished from the registry mid-test", id)
		want, recorded := before[id]
		require.True(t, recorded, "instrument: no before-switch snapshot was captured for agent %q", id)
		require.NotEmpty(t, want,
			"instrument: agent %q had no browser tools before the switch — the strict check would be vacuous", id)
		require.Equal(t, want, browserToolsSnapshot(t, inst),
			"agent %q: the off -> on must restore the whole browser family with the same effective permissions", id)
	}
}

// TestBrowserDisabled_OffMeansNoToolsAndNoBrowser is R1. Given
// tools.browser.enabled=false at boot, no browser tool is offered to any
// agent, the panel's resolution reports "not registered" instead of creating
// a browser, and every lazy creation path is closed: no manager, no factory,
// no pool — so nothing starts Chrome, at boot or on first use.
func TestBrowserDisabled_OffMeansNoToolsAndNoBrowser(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t)
	cfg.Tools.Browser.Enabled = false
	provider := &mockProvider{} // Paid transport edge only; no model is called.
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})

	// The headline: no browser tool anywhere.
	requireNoBrowserToolsOnAnyAgent(t, al)

	// The panel path cannot resolve a browser, and says why.
	ids := al.GetRegistry().ListAgentIDs()
	mgr, outcome := al.BrowserManagerForAgent(context.Background(), ids[0], "")
	require.Equal(t, BrowserResolveBrowsingDisabled, outcome,
		"with the family off the panel must hear the typed off refusal, not get a browser built for it")
	require.Nil(t, mgr, "no BrowserManager may exist while tools.browser.enabled is false")

	// No lazy path can mint one either.
	require.Empty(t, al.BrowserManagers(), "no browser manager may exist while tools.browser.enabled is false")
	al.mu.RLock()
	factory := al.browserFactory
	registered := len(al.browserRegisteredAgents)
	al.mu.RUnlock()
	require.Nil(t, factory, "the browser factory must be unset while tools.browser.enabled is false, or BrowserManagerForKey would still build a Chrome on first use")
	require.Zero(t, registered, "no agent may be marked browser-registered while tools.browser.enabled is false")

	// The pool exists (workspace-deletion disposal and the boot marker
	// reconciliation need it regardless of the switch) but its launch gate is
	// shut, so the pool's existence cannot start a Chrome.
	pool := al.BrowserPool()
	require.NotNil(t, pool,
		"a gateway booted with the family off must still build the browser pool — "+
			"workspace deletion (FR-026) and boot marker reconciliation (ADR-075 D1.8) need it")
	key := browserTestKey(t, "1302-disabled-workspace")
	_, gateErr := pool.Acquire(context.Background(), key)
	require.ErrorIs(t, gateErr, browser.ErrBrowsingDisabled,
		"the pool's launch gate must be shut while the family is off — an Acquire through it "+
			"must refuse, not start a Chrome")

	// The lazy resolver used by the (absent) tools and BrowserManagerForAgent:
	// a direct key lookup must refuse rather than create.
	_, err := al.BrowserManagerForKey(context.Background(), key)
	require.Error(t, err,
		"BrowserManagerForKey must refuse while the family is off — returning a manager here would launch Chrome on first use")
}

// TestBrowserDisabled_RuntimeFlipLiveNoHalfState is R6. The neighbouring
// browser settings (take_control_enabled, the idle windows, the actionability
// gate) all apply live on the config reload a Settings save runs — no
// restart. The enabled switch must behave the same, and must not leave a half
// state: flipping off takes the tools away AND closes the workspace browser
// (pruneRemovedBrowsers, the same mechanism that closes a browser whose last
// agent was removed); flipping back on brings the family back whole.
func TestBrowserDisabled_RuntimeFlipLiveNoHalfState(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	cfg := minimalTestConfig(t) // enabled defaults to true — see pkg/config's R2 test
	// One agent carries a SAVED deny on one browser tool. The switch must
	// never touch saved policies: after off -> on that tool is back AND still
	// denied — a restore that "fixed" the deny would be as wrong as one that
	// dropped the tool.
	denyAgent, denyTool := "jim", "browser_screenshot"
	for i := range cfg.Agents.List {
		if cfg.Agents.List[i].ID != denyAgent {
			continue
		}
		if cfg.Agents.List[i].Tools == nil {
			cfg.Agents.List[i].Tools = &config.AgentToolsCfg{}
		}
		if cfg.Agents.List[i].Tools.Builtin.Policies == nil {
			cfg.Agents.List[i].Tools.Builtin.Policies = make(map[string]config.ToolPolicy)
		}
		cfg.Agents.List[i].Tools.Builtin.Policies[denyTool] = "deny"
	}
	provider := &mockProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		al.Stop()
		al.Close()
	})
	ids := al.GetRegistry().ListAgentIDs()

	// Pass 1 — on: the family per the catalogue, whole, on every agent, then
	// capture the same per agent as the expected set with each tool's
	// effective permission.
	family := browserCatalogueFamily(t, cfg)
	requireBrowserFamilyRegistered(t, al, family)
	before := browserToolsPerAgent(t, al)
	for _, id := range ids {
		require.NotEmpty(t, before[id],
			"instrument: agent %q must have a browser family before the switch for the strict check to mean anything", id)
	}
	denyInst, ok := al.GetRegistry().GetAgent(denyAgent)
	require.True(t, ok, "instrument: the deny agent must exist in the registry")
	require.Equal(t, "deny",
		tools.EffectiveToolPolicy(denyInst.LoadToolPolicy(), tools.ScopeCore, denyInst.AgentType, denyTool),
		"instrument: the saved deny must hold before the switch")
	mgr1, outcome1 := al.BrowserManagerForAgent(context.Background(), ids[0], "")
	require.Equal(t, BrowserResolveOK, outcome1)
	require.NotNil(t, mgr1, "instrument: the enabled pass must leave the workspace browser resolvable")

	// Flip off — the same reload a Settings save runs, no restart.
	off, err := cfg.Clone()
	require.NoError(t, err)
	off.Tools.Browser.Enabled = false
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, off),
		"the flip must apply through the ordinary reload path, like the neighbouring browser settings")

	requireNoBrowserToolsOnAnyAgent(t, al)
	mgr2, outcome2 := al.BrowserManagerForAgent(context.Background(), ids[0], "")
	require.Equal(t, BrowserResolveBrowsingDisabled, outcome2,
		"after the flip the panel must hear the typed off refusal")
	require.Nil(t, mgr2)
	require.Empty(t, al.BrowserManagers(),
		"no half state: flipping off must close the workspace browser, not leave Chrome running behind tools that are gone")
	al.mu.RLock()
	factoryAfterOff := al.browserFactory
	al.mu.RUnlock()
	require.Nil(t, factoryAfterOff,
		"no half state: the factory must go with the tools, or a panel open after the flip would still launch Chrome")

	// Flip back on — the family returns whole against the policies that
	// stayed saved (R7 pins the policy half at the config layer).
	on, err := off.Clone()
	require.NoError(t, err)
	on.Tools.Browser.Enabled = true
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, on))

	requireBrowserFamilyRegistered(t, al, family)
	requireBrowserFamilyRestored(t, al, before)
	denyInstAfter, ok := al.GetRegistry().GetAgent(denyAgent)
	require.True(t, ok, "the deny agent must survive the round trip in the registry")
	require.Equal(t, "deny",
		tools.EffectiveToolPolicy(denyInstAfter.LoadToolPolicy(), tools.ScopeCore, denyInstAfter.AgentType, denyTool),
		"the saved deny must still hold after off -> on — the switch restores the family, it never edits policies")
	mgr3, outcome3 := al.BrowserManagerForAgent(context.Background(), ids[0], "")
	require.Equal(t, BrowserResolveOK, outcome3,
		"flipping back on must restore the family — the operator's off was a switch, not a demolition")
	require.NotNil(t, mgr3)
}
