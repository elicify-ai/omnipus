// Omnipus — ADR-090 TEST007: actual-runtime manifest acceptance across the
// nine-role roster. Complements tool_manifest_test.go (tier mechanics on the
// pre-ADR-090 core roster) and pkg/gateway's knowledge posture tests (verdict
// resolution) by checking what a REAL loop registry actually sends: the
// upfront tool set in both tool contexts, deferred tools requiring discovery,
// denied tools staying unreachable, and the roster the loop itself registers.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// adr090RosterIDs is the current eight-role roster (ADR-090 spec table as
// amended by omnipus-system-agent FR-001/FR-008): three core chat roles —
// Omnipus replacing Ava and Admin — three worker roles, two hidden System
// Agents. Ray, explorer
// and max are retired and must not appear anywhere this file checks. Stated
// from the spec, not read back from coreagent, so a roster regression fails
// here rather than agreeing with itself.
var adr090RosterIDs = []string{
	string(coreagent.IDMia), string(coreagent.IDJim), string(coreagent.IDOmnipus),
	string(coreagent.IDPlanner), string(coreagent.IDResearcher),
	string(coreagent.IDWorker), string(coreagent.IDJudge), string(coreagent.IDPlanSupervisor),
}

// adr090DefNames flattens provider tool definitions to a name set.
func adr090DefNames(defs []providers.ToolDefinition) map[string]bool {
	m := make(map[string]bool, len(defs))
	for _, d := range defs {
		m[d.Function.Name] = true
	}
	return m
}

// adr090Load runs the REAL ToolSearch load path (loop_wire.go::registerToolSearch
// closures — canLoad policy gate, markLoaded bucketing) for one tool name, with
// a context carrying the same (agent, transcript session, session key) triple a
// live turn would. Returns the tool's own ToolResult for the caller to judge.
func adr090Load(t *testing.T, al *AgentLoop, agentID, sessionID, toolName string) *tools.ToolResult {
	t.Helper()
	inst, ok := al.registry.GetAgent(agentID)
	require.Truef(t, ok, "role %q must be registered to run a ToolSearch load", agentID)
	raw, ok := inst.Tools.Get("ToolSearch")
	require.Truef(t, ok, "ToolSearch must be registered for %q", agentID)
	tt, ok := raw.(*tools.ToolsTool)
	require.Truef(t, ok, "ToolSearch must be a *tools.ToolsTool, got %T", raw)
	ctx := tools.WithAgentID(context.Background(), agentID)
	ctx = tools.WithTranscriptSessionID(ctx, sessionID)
	ctx = tools.WithSessionKey(ctx, sessionID)
	return tt.Execute(ctx, map[string]any{"names": []any{toolName}})
}

// TestADR090_Acceptance_RosterRegistryMatchesNineRoles pins the roster the
// loop itself registers on a fresh-install composition: every one of the nine
// ADR-090 roles present, and NOTHING outside them. The config-level roster is
// already pinned in pkg/coreagent (adr090_roster_test.go); this adds the
// runtime half — SeedConfig's list actually becoming loop instances — so a
// registry filter (e.g. a chat-visibility overreach) cannot silently drop or
// add roles between config and runtime.
func TestADR090_Acceptance_RosterRegistryMatchesNineRoles(t *testing.T) {
	cfg := newCompressedCfg(t)
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	defer al.Close()

	want := make(map[string]bool, len(adr090RosterIDs))
	for _, id := range adr090RosterIDs {
		want[id] = true
	}
	for _, id := range al.registry.ListAgentIDs() {
		assert.Truef(t, want[id],
			"the loop registry carries %q outside the ADR-090 nine-role roster — a retired or unseeded identity leaked through", id)
	}
	for _, id := range adr090RosterIDs {
		_, ok := al.registry.GetAgent(id)
		assert.Truef(t, ok, "ADR-090 role %q must be registered as a loop instance", id)
	}
}

// adr090AssertContextsForRole asserts the TEST007 contract for one role on the
// fresh-install surface (no levels stored: Dataset D7 row 18): every
// policy-allowed upfront tool (stored level Full) is a definition in the first
// request; the request also carries the ToolSearch discovery door (locked Full,
// C-6); it never surfaces a name policy did not allow; and a
// registered-but-denied tool is reachable through no surface — not a
// definition, not a line in the "More tools" block.
//
// The surface is built with the EXACT producer expression a live turn uses
// (loop_run_turn.go: buildCompressedToolDefs over the tools.FilterToolsByPolicy
// output). The old second "normal context" (stripInfraToolDefs: no ToolSearch)
// is not a mode an install can be in any more — an install whose old "Load
// tools on demand" switch was off now stores every tool Full and is offered
// ToolSearch too (S-44); adr090AssertEveryFullForRole asks that surface.
func adr090AssertContextsForRole(t *testing.T, al *AgentLoop, agentID string) {
	t.Helper()
	inst, ok := al.registry.GetAgent(agentID)
	require.Truef(t, ok, "ADR-090 role %q must be registered", agentID)

	pf, _ := tools.FilterToolsByPolicy(inst.Tools.GetAll(), inst.AgentType, inst.LoadToolPolicy())
	require.NotEmptyf(t, pf, "role %q resolved an empty policy-filtered tool set", agentID)

	allowed := make(map[string]bool, len(pf))
	var upfront []string
	for _, tool := range pf {
		allowed[tool.Name()] = true
		if freshSurface.TierOf(tool.Name()) == tools.ManifestFull {
			upfront = append(upfront, tool.Name())
		}
	}
	// Non-vacuity: if a role allows no full-tier tool at all, the upfront-set
	// assertions below would pass without testing anything.
	require.NotEmptyf(t, upfront,
		"role %q allows no Full-level (upfront) tool — the upfront-set leg would be vacuous", agentID)

	ts := fakeTurnState(inst, "sess-adr090-ctx-"+agentID)
	names := adr090DefNames(mustBuildCompressedToolDefs(t, al, ts, pf))

	for _, name := range upfront {
		assert.Truef(t, names[name],
			"upfront tool %q must be callable on the first request for %s", name, agentID)
	}

	// The discovery door is locked Full (C-6), so every request carries it.
	assert.Truef(t, names["ToolSearch"],
		"the request must carry the ToolSearch discovery door for %s", agentID)

	// The request never surfaces a name outside the allowed set (the only legal
	// addition is the infra discovery door itself).
	for name := range names {
		assert.Truef(t, allowed[name] || name == "ToolSearch",
			"the request surfaced %q for %s, which policy did not allow", name, agentID)
	}

	// Denied tools remain unavailable: pick the first registered-but-denied
	// name from the real registry (robust to catalog churn) and assert it is
	// reachable through neither the definitions nor the manifest note.
	var deniedExample string
	for _, tool := range inst.Tools.GetAll() {
		if !allowed[tool.Name()] {
			deniedExample = tool.Name()
			break
		}
	}
	require.NotEmptyf(t, deniedExample,
		"role %q allows every tool it registers — the denied leg would be vacuous", agentID)
	assert.Falsef(t, names[deniedExample],
		"denied tool %q must not surface in the request's definitions for %s", deniedExample, agentID)
	assert.NotContainsf(t, al.buildToolManifestNote(ts, pf), "  - "+deniedExample,
		"denied tool %q must not be listed in the More tools block for %s", deniedExample, agentID)
}

// adr090AssertEveryFullForRole is the surface of an install converted from the
// old "Load tools on demand: off" switch (every static tool stored Full, Dataset
// D7 row 9): the request carries exactly the policy-allowed set — set equality
// in both directions — and also ToolSearch, which the old uncompressed request
// stripped and S-44 now offers (C-6, D7 row 16: the one named difference). A
// registered-but-denied tool still surfaces nowhere, and nothing is left to list
// in the "More tools" block.
func adr090AssertEveryFullForRole(t *testing.T, alFull *AgentLoop, agentID string) {
	t.Helper()
	inst, ok := alFull.registry.GetAgent(agentID)
	require.Truef(t, ok, "ADR-090 role %q must be registered on the every-Full fixture", agentID)
	pf, _ := tools.FilterToolsByPolicy(inst.Tools.GetAll(), inst.AgentType, inst.LoadToolPolicy())
	require.NotEmptyf(t, pf, "role %q resolved an empty policy-filtered tool set", agentID)

	ts := leveledTurnState(alFull, inst, "sess-adr090-every-full-"+agentID)
	names := adr090DefNames(mustBuildCompressedToolDefs(t, alFull, ts, pf))

	allowed := make(map[string]bool, len(pf))
	for _, tool := range pf {
		allowed[tool.Name()] = true
		assert.Truef(t, names[tool.Name()],
			"every-Full surface: policy-allowed tool %q must be in the request for %s", tool.Name(), agentID)
	}
	for name := range names {
		assert.Truef(t, allowed[name] || name == "ToolSearch",
			"every-Full surface: the request surfaced %q for %s, which policy did not allow", name, agentID)
	}
	assert.Truef(t, names["ToolSearch"],
		"S-44: the request of an every-Full install offers ToolSearch for %s (the old uncompressed request stripped it)", agentID)
	assert.Emptyf(t, alFull.buildToolManifestNote(ts, pf),
		"every-Full surface: nothing is left to list, so %s gets no More tools block", agentID)
}

// TestADR090_Acceptance_UpfrontSetExposedOnBothSurfaces runs the TEST007
// upfront-set contract across the full roster through real loop instances, on
// the two surfaces that exist now that the levels are the only control (C-6):
// the fresh-install levels (the upfront set plus the ToolSearch door, the rest
// reachable only through discovery) and the every-Full levels an install with
// the old switch off converts to (the whole allowed set, ToolSearch included).
// tool_manifest_test.go covers the mechanics on the pre-ADR-090 core roster;
// this adds the current roster, the deny-by-default spot check per role and the
// set-equality leg of the every-Full surface for every role (the old test
// cross-checked only mia).
//
// Replaces TestADR090_Acceptance_UpfrontSetExposedInBothContexts: its "normal"
// context, the ToolSearch-free request of an install with the switch off, no
// longer exists (S-44), so its two assertions about ToolSearch flip on purpose.
func TestADR090_Acceptance_UpfrontSetExposedOnBothSurfaces(t *testing.T) {
	cfg := newCompressedCfg(t)
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	defer al.Close()

	t.Run("fresh-install levels", func(t *testing.T) {
		for _, id := range adr090RosterIDs {
			t.Run(id, func(t *testing.T) {
				adr090AssertContextsForRole(t, al, id)
			})
		}
	})

	alFull := mustNewAgentLoop(t, newEveryToolFullCfg(t), bus.NewMessageBus(), &mockProvider{})
	defer alFull.Close()
	t.Run("every static tool Full", func(t *testing.T) {
		for _, id := range adr090RosterIDs {
			t.Run(id, func(t *testing.T) {
				adr090AssertEveryFullForRole(t, alFull, id)
			})
		}
	})
}

// TestADR090_Acceptance_KnowledgeDeferredRequiresDiscovery proves the
// permitted-deferred half of TEST007 through the real discovery path for the
// founder's knowledge deltas (ADR-090 review, 2026-09-17): Jim knowledge reads
// allow, knowledge writes ask. The verdict matrix itself is pinned in
// pkg/gateway (knowledge_effective_posture_test.go); the requires below only
// establish the precondition the legs depend on.
//
// Both verdicts must behave identically at DISCOVERY time (the tool loads and
// becomes callable); `ask` governs the call, not the load. And the load must
// be REQUIRED: nothing listed, nothing callable before ToolSearch runs,
// including in the manifest note — the knowledge family starts Hidden (Dataset
// D7 row 18), so it costs zero tokens until discovered.
func TestADR090_Acceptance_KnowledgeDeferredRequiresDiscovery(t *testing.T) {
	cfg := newCompressedCfg(t)
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	defer al.Close()

	jim, ok := al.registry.GetAgent("jim")
	require.True(t, ok)
	pf, verdicts := tools.FilterToolsByPolicy(jim.Tools.GetAll(), jim.AgentType, jim.LoadToolPolicy())
	require.Equal(t, "allow", verdicts["knowledge_read"],
		"precondition: Jim knowledge reads must resolve allow (founder delta)")
	require.Equal(t, "ask", verdicts["knowledge_edit"],
		"precondition: Jim knowledge writes must resolve ask (founder delta)")

	for _, name := range []string{"knowledge_read", "knowledge_edit"} {
		require.Equalf(t, tools.ManifestLazy, freshSurface.TierOf(name),
			"%s is not an upfront tool: its definition is not sent until loaded", name)
		require.Equalf(t, config.VisibilityHidden, freshSurface.LevelOf(name),
			"%s starts Hidden (D7 row 18): no line in the More tools block", name)
	}

	sess := "sess-adr090-knowledge-deferred"
	ts := fakeTurnState(jim, sess)
	preNames := adr090DefNames(mustBuildCompressedToolDefs(t, al, ts, pf))
	note := al.buildToolManifestNote(ts, pf)
	for _, name := range []string{"knowledge_read", "knowledge_edit"} {
		assert.Falsef(t, preNames[name],
			"deferred tool %q must NOT be callable in the compressed context before discovery", name)
		assert.NotContainsf(t, note, "  - "+name,
			"Hidden tool %q must not be listed in the manifest note", name)
	}

	// Discovery through the real load path: allow AND ask both load.
	for _, name := range []string{"knowledge_read", "knowledge_edit"} {
		res := adr090Load(t, al, "jim", sess, name)
		require.Falsef(t, res.IsError,
			"loading %q through ToolSearch must succeed under verdict %q: %s", name, verdicts[name], res.ForLLM)
	}

	// Post-discovery, both appear in the SAME session's compressed defs —
	// and a different session still sees neither (ADR-071 D3 §4.6: loaded
	// tools are bucketed per (agent, session)).
	postNames := adr090DefNames(mustBuildCompressedToolDefs(t, al, ts, pf))
	assert.True(t, postNames["knowledge_read"],
		"knowledge_read must be callable in the compressed context after discovery")
	assert.True(t, postNames["knowledge_edit"],
		"knowledge_edit must be callable in the compressed context after discovery")
	otherNames := adr090DefNames(mustBuildCompressedToolDefs(t, al, fakeTurnState(jim, sess+"-other"), pf))
	assert.False(t, otherNames["knowledge_read"],
		"a different session must not inherit the discovery")
	assert.False(t, otherNames["knowledge_edit"],
		"a different session must not inherit the discovery")
}

// TestADR090_Acceptance_DeniedToolsUnreachableThroughDiscovery proves the
// denied half of TEST007: policy denials hold at the only remaining door.
// FilterToolsByPolicy already drops denied names from every defs surface
// (asserted per-role in the both-contexts test); ToolSearch is the one path
// that could still hand a denied name over, so each leg here loads a denied
// tool through the real canLoad gate and requires the denial to fire.
func TestADR090_Acceptance_DeniedToolsUnreachableThroughDiscovery(t *testing.T) {
	cfg := newCompressedCfg(t)
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	defer al.Close()

	deniedThroughDiscovery := func(t *testing.T, agentID, toolName string) *tools.ToolResult {
		t.Helper()
		inst, ok := al.registry.GetAgent(agentID)
		require.Truef(t, ok, "role %q must be registered", agentID)
		_, registered := inst.Tools.Get(toolName)
		require.Truef(t, registered,
			"%q must be registered for %s — the leg is vacuous otherwise (an unregistered name is denied by absence, not by policy)", toolName, agentID)
		_, verdicts := tools.FilterToolsByPolicy(inst.Tools.GetAll(), inst.AgentType, inst.LoadToolPolicy())
		_, survived := verdicts[toolName]
		assert.Falsef(t, survived,
			"precondition: the filter must DROP %q for %s (deny does not survive)", toolName, agentID)
		res := adr090Load(t, al, agentID, "sess-adr090-deny-"+agentID, toolName)
		require.Truef(t, res.IsError, "loading denied tool %q for %s must fail", toolName, agentID)
		assert.Contains(t, res.ForLLM, "denied by this agent's policy",
			"the failure must name the policy denial")
		return res
	}

	t.Run("judge denies knowledge reads", func(t *testing.T) {
		deniedThroughDiscovery(t, "judge", "knowledge_read")
	})
	t.Run("judge denies a full-tier tool (bash)", func(t *testing.T) {
		deniedThroughDiscovery(t, "judge", "bash")
	})
	t.Run("omnipus denies knowledge writes", func(t *testing.T) {
		deniedThroughDiscovery(t, "omnipus", "knowledge_edit")
	})
	t.Run("plansupervisor denies knowledge reads", func(t *testing.T) {
		deniedThroughDiscovery(t, "plansupervisor", "knowledge_read")
	})

	// Spec §6.5: knowledge_read is in Omnipus's supporting set and rides the
	// ceiling's allow. The same door that rejects the denials above must
	// accept this one.
	t.Run("omnipus knowledge reads load cleanly", func(t *testing.T) {
		omnipus, ok := al.registry.GetAgent("omnipus")
		require.True(t, ok, "omnipus must be registered")
		_, verdicts := tools.FilterToolsByPolicy(omnipus.Tools.GetAll(), omnipus.AgentType, omnipus.LoadToolPolicy())
		require.Equal(t, "allow", verdicts["knowledge_read"],
			"precondition: omnipus knowledge reads must resolve allow (§6.5 supporting set)")
		res := adr090Load(t, al, "omnipus", "sess-adr090-omnipus-read", "knowledge_read")
		assert.Falsef(t, res.IsError,
			"loading omnipus's allowed knowledge_read must succeed: %s", res.ForLLM)
	})
}
