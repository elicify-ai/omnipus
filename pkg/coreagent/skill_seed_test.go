// Omnipus — Skill structural-floor seeding tests (ADR-072 D1).
//
// The Skill tool (pkg/tools/skill.go, ADR-072 D1) is this codebase's second
// instance of the "index in context, content on demand" pattern ADR-071
// established for ToolSearch — see tool_search_seed_test.go's own header for
// the CLAUDE.md hard constraint 6 background this mirrors. Skill went through
// the identical wiring gap ToolSearch went through: the tool shipped
// (pkg/tools/skill.go) with its own header explicitly deferring registration
// into GeneralBuiltinMetadata() and per-agent seeding to "a later integration
// phase" — this file pins the seeding half of that phase's outcome across the
// whole seeded roster, resolved through the REAL production compositor
// (tools.ResolveEffectivePolicy), not by reading the raw seed maps — the same
// discipline tool_search_seed_test.go and tool_policy_effective_resolution_test.go
// use, after this branch's reviews found several controls whose tests were
// green while the control itself was broken because the test read the seed
// map instead of the merge.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package coreagent_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestSkill_ResolvedAllowAcrossSeededRoster is the load-bearing assertion:
// every agent produced by a fresh SeedConfig — core (Mia/Jim/Ava/Ray), the
// delegation-only tier (Worker/Planner/Explorer/Researcher), and the System
// Agents (Judge/PlanSupervisor) — resolves "allow" for Skill through the real
// compositor merge. This is a complete sweep of cfg.Agents.List, not a
// hardcoded id list, so a new agent added to coreAgentSeed/systemAgentSeed is
// covered the day it lands.
func TestSkill_ResolvedAllowAcrossSeededRoster(t *testing.T) {
	cfg := config.DefaultConfig()
	require.True(t, coreagent.SeedConfig(cfg))
	require.NotEmpty(t, cfg.Agents.List, "precondition: the roster must be seeded")

	checked := 0
	for _, a := range cfg.Agents.List {
		if a.Tools == nil {
			continue
		}
		checked++
		assert.Equalf(t, "allow", resolveFor(t, cfg, a.ID, "Skill", nil),
			"(%s, Skill) must RESOLVE allow through the real compositor merge — "+
				"every agent needs it to load any skill's content at all "+
				"(ADR-072 D1, mirroring CLAUDE.md constraint 6's ToolSearch structural floor)", a.ID)
	}
	require.GreaterOrEqual(t, checked, 8,
		"sanity: the sweep must have covered the full seeded roster (Mia, Jim, Omnipus + worker + "+
			"planner + researcher + judge + plansupervisor = 8; FR-008 retired Ava and Admin), not silently skipped everything")
}

// TestSkill_ResolvedAllow_FreshCustomAgent verifies a newly created custom
// agent — with NO explicit Skill policy in its own request payload — stores
// NO per-agent Skill value (NewCustomAgentToolsCfg is the shared seed of BOTH
// agent-creation paths, the REST POST /api/v1/agents handler and the
// LLM-driven system.agent.create tool) and still resolves Skill "allow"
// through the real compositor merge with the reconciled global ceiling.
//
// Reconciled for the Skills & Tools redesign (#1963, spec C-21 row "per-agent
// Skill tool value": "The core-agent seeds no longer write it"; C-19: a
// per-agent Skill value is the only old-shape mark of an agent record). The
// earlier body resolved the seed map alone and expected the seed to carry the
// allow itself (ADR-090's every-seat floor); that is the retired rule, not a
// weaker one: the capability the test guards (a fresh agent can load a
// skill's content at all) is unchanged and is still asserted.
func TestSkill_ResolvedAllow_FreshCustomAgent(t *testing.T) {
	custom := coreagent.NewCustomAgentToolsCfg()
	require.NotNil(t, custom, "NewCustomAgentToolsCfg must return a non-nil cfg")

	_, stored := custom.Builtin.Policies["Skill"]
	assert.False(t, stored,
		"C-21: a fresh custom agent's seed must hold no per-agent Skill value (it has no permission of its own)")

	cfg := config.DefaultConfig()
	require.True(t, coreagent.SeedConfig(cfg))
	polCfg := &tools.ToolPolicyCfg{
		Policies:       custom.Builtin.Policies,
		GlobalPolicies: globalPolicyMap(cfg),
	}
	assert.Equal(t, "allow", tools.ResolveEffectivePolicy(polCfg, "Skill"),
		"a freshly created custom agent must resolve Skill allow through the real compositor merge with the global ceiling")
}

// TestSkill_Worker_InheritsGlobalCeiling_NoRedundantEntry verifies what its
// name says: the Worker seed stores NO per-agent Skill entry and resolves
// Skill allow by inheriting the global ceiling.
//
// Reconciled for the Skills & Tools redesign (#1963, spec C-21: "The
// core-agent seeds no longer write it"; test table row 71: "no seed writes a
// per-agent Skill value (NM-03)"). The earlier body asserted an explicit
// per-agent Allow entry (ADR-090's every-seat Skill floor, recorded in the
// seed); that rule is retired, and the name is the older, now-correct one.
func TestSkill_Worker_InheritsGlobalCeiling_NoRedundantEntry(t *testing.T) {
	cfg := config.DefaultConfig()
	require.True(t, coreagent.SeedConfig(cfg))

	worker := findSeeded(t, cfg, string(coreagent.IDWorker))
	require.NotNil(t, worker.Tools, "Worker must carry an explicit tools policy")
	_, hasExplicitEntry := worker.Tools.Builtin.Policies["Skill"]
	assert.False(t, hasExplicitEntry,
		"C-21: the Worker seed must hold no per-agent Skill value; it inherits the global ceiling")

	assert.Equal(t, "allow", resolveFor(t, cfg, string(coreagent.IDWorker), "Skill", nil),
		"(Worker, Skill) must resolve allow through the global ceiling")
}
