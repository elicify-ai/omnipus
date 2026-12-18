package gateway

// RED tests for epic #1459 lane C: list_agents tells the truth about types.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 29, 30, 31, 50, 51, 56; FR-012, FR-013, FR-022; dataset D-5; BDD-15, BDD-16,
// BDD-17, BDD-25; Q5 = A (id, name, type only — founder 17 Dec).
// The tests drive the WIRED list_agents tool (the loop_wire.go registration)
// through a real agent instance's registry in the t5 harness — not a
// re-implementation of the closure.
//
// Round 1 notes: rows are decoded RAW (map[string]any), never into a fixed
// three-field struct — a struct decode would silently drop an extra key and
// make the keys-only test unable to fail. Test 31 carries an instrument
// control: the extra-key checker is first shown to catch a deliberately
// poisoned row, then run on every real row. The zero-roster cell of BDD-25
// (D-5 rows 3 and 5, "[] never null") is reachable: the harness retains one
// wired instance, AgentRegistry.RemoveAgent empties the live roster, and the
// retained closure runs against the empty registry — the RAW output must be
// exactly "[]".
import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolateSensitiveReplacer1459 scopes the process-wide credential replacer to
// one test: it installs a nil replacer at entry and registers, as cleanup,
// the exact restore of whatever value was live at entry (the setter evaluates
// at the call and returns the restore closure). The loop constructor the
// harnesses here build refreshes stored agent values INTO that process-wide
// replacer; without the capture/restore that refresh would leak past the
// test (round-5 writer inventory).
func isolateSensitiveReplacer1459(t *testing.T) {
	t.Helper()
	t.Cleanup(logger.SetSensitiveValueReplacer(nil))
}

// listHarness seeds the entity store, re-reads the roster into a config the
// way boot does (populateAgentsListFromEntityStoreStrict), and builds a REAL
// agent loop from it: every roster agent becomes a wired instance whose Tools
// carry the production list_agents closure (loop_wire.go). No closure
// re-implementation — the t5 harness reimplements it because its reload seam
// never rebuilds instances; this harness builds the loop after seeding.
type listHarness struct {
	loop     *agent.AgentLoop
	homePath string
}

func newListHarness(t *testing.T, seed func(t *testing.T, home string)) *listHarness {
	t.Helper()
	// The loop constructor refreshes stored values into the process-wide
	// replacer; scope that write to the calling test (round-5 writer
	// inventory).
	isolateSensitiveReplacer1459(t)
	home := t.TempDir()
	if seed != nil {
		seed(t, home)
	}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         home,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
		},
	}
	require.NoError(t, populateAgentsListFromEntityStoreStrict(cfg, home), "the seeded roster re-reads from the store")
	coverFixedSkillRow(cfg) // C-21: the harness ceiling carries the fixed Skill: allow row the real boot adds.
	al := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})
	return &listHarness{loop: al, homePath: home}
}

// listThroughWiredTool drives the wired list_agents closure on a real roster
// instance and returns the RAW decoded rows: map[string]any per row, so any
// extra key the closure emits is visible to the assertions.
func listThroughWiredTool(t *testing.T, h *listHarness) []map[string]any {
	t.Helper()
	res := listRawOutput(t, h)
	var rows []map[string]any
	require.NoError(t, json.Unmarshal([]byte(res), &rows), "list_agents returns a JSON array of rows: %s", res)
	return rows
}

// listRawOutput runs the wired list_agents on a real roster instance and
// returns the output string exactly as produced.
func listRawOutput(t *testing.T, h *listHarness) string {
	t.Helper()
	reg := h.loop.GetRegistry()
	require.NotNil(t, reg, "the loop registry holds the wired instances")
	ids := reg.ListAgentIDs()
	require.NotEmpty(t, ids, "the roster is not empty")
	var lastErr string
	for _, id := range ids {
		inst, ok := reg.GetAgent(id)
		if !ok || inst == nil || inst.Tools == nil {
			continue
		}
		res := inst.Tools.Execute(context.Background(), "list_agents", nil)
		if res.IsError {
			lastErr = res.ForLLM
			continue
		}
		return res.ForLLM
	}
	t.Fatalf("no wired list_agents found on the roster (last error: %s)", lastErr)
	return ""
}

// listExtraKeys reports a row's keys that the chosen Q5 option (A: id, name,
// type) does not allow, sorted. It is the test's instrument for the
// keys-only oracle, and test 31 first proves the instrument catches a
// poisoned row before trusting it on real rows.
func listExtraKeys(row map[string]any) []string {
	allowed := map[string]bool{"id": true, "name": true, "type": true}
	var out []string
	for k := range row {
		if !allowed[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func seedAgentsForList(t *testing.T, home string) {
	t.Helper()
	s := agentstore.New(home)
	a := func(id, name string, typ config.AgentType, external bool) {
		cfg := config.AgentConfig{ID: id, Name: name, Type: typ}
		if external {
			cfg.Subagents = &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "codex"}}
		}
		_, err := s.CreateState(id, &cfg, "")
		require.NoError(t, err, "seed %s", id)
	}
	a("l-main", "List Main", config.AgentTypeCustom, false)
	a("l-sub", "List Sub", config.AgentTypeWorker, false)
	a("l-3p", "List 3p", config.AgentTypeWorker, true)
	a("l-core", "List Core", config.AgentTypeCore, false)
	a("l-judge", "List Judge", config.AgentTypeSystem, false)
}

func findRow(t *testing.T, rows []map[string]any, id string) map[string]any {
	t.Helper()
	for _, row := range rows {
		if row["id"] == id {
			return row
		}
	}
	return nil
}

func TestListAgents_RealType(t *testing.T) {
	// Spec test 29 (BDD-15, D-5 row 1, FR-012): each row shows the real
	// translated type — Main, Subagent, subagent_3p — never "custom".
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	for id, want := range map[string]string{"l-main": "Main", "l-sub": "Subagent", "l-3p": "subagent_3p"} {
		row := findRow(t, rows, id)
		if row == nil {
			t.Fatalf("BLOCKED: list_agents has no row for %s — the seeded agent is missing from the roster", id)
		}
		assert.Equal(t, want, row["type"], "%s must carry its real type, never \"custom\"", id)
	}
}

func TestListAgents_SystemAgentExcluded(t *testing.T) {
	// Spec test 30 (BDD-16, FR-013): the system agent stays excluded.
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	assert.Nil(t, findRow(t, rows, "l-judge"), "a system agent is never listed")
}

func TestListAgents_RowKeysOnly(t *testing.T) {
	// Spec test 31 (BDD-17, FR-012/FR-022): with Q5 = A each row carries only
	// id, name and type — no soul, tools, executor, description or model data.
	// Instrument control first: the extra-key checker is proven able to see
	// the failure mode (an extra key on a row) before it is trusted on the
	// real rows.
	poisoned := map[string]any{"id": "x", "name": "y", "type": "z", "soul": "the leak Q5 forbids"}
	assert.Equal(t, []string{"soul"}, listExtraKeys(poisoned),
		"instrument control: the checker reports an extra key on a poisoned row")

	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	require.NotEmpty(t, rows)
	for _, row := range rows {
		id, _ := row["id"].(string)
		assert.Empty(t, listExtraKeys(row), "row %s: Q5 A allows exactly id, name, type — any extra key fails", id)
		for _, want := range []string{"id", "name", "type"} {
			assert.Contains(t, row, want, "row %s: the allowed key %s is present", id, want)
		}
	}
}

func TestListAgents_FiftyAgents_KeysStillLimited(t *testing.T) {
	// Spec test 31 / D-5 row 4 (BDD-17): 50 agents — every row still carries
	// only the Q5 A keys, and the listed count is exactly 50.
	h := newListHarness(t, func(t *testing.T, home string) {
		t.Helper()
		s := agentstore.New(home)
		for i := 0; i < 50; i++ {
			id := fmt.Sprintf("l-bulk-%02d", i)
			cfg := config.AgentConfig{ID: id, Name: "Bulk " + fmt.Sprint(i), Type: config.AgentTypeCustom}
			_, err := s.CreateState(id, &cfg, "")
			require.NoError(t, err, "seed %s", id)
		}
	})
	rows := listThroughWiredTool(t, h)
	require.Len(t, rows, 50, "all 50 seeded agents are listed (D-5 row 4)")
	for _, row := range rows {
		id, _ := row["id"].(string)
		assert.Empty(t, listExtraKeys(row), "row %s: keys stay limited at 50 agents (D-5 row 4)", id)
	}
}

func TestListAgents_EmptyAndCore(t *testing.T) {
	// Spec test 50 (BDD-25, FR-022): a built-in core agent lists as "core",
	// and the type translation covers all four types. The zero-roster half of
	// BDD-25 is TestListAgents_ZeroRoster_EmptyArray below.
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	row := findRow(t, rows, "l-core")
	if row == nil {
		t.Fatal("BLOCKED: no row for the seeded core agent")
	}
	assert.Equal(t, "core", row["type"], "the built-in core type is listed as core")
	seen := map[string]bool{}
	for _, r := range rows {
		typ, _ := r["type"].(string)
		seen[typ] = true
	}
	for _, want := range []string{"Main", "Subagent", "subagent_3p", "core"} {
		assert.Contains(t, seen, want, "type translation covers %s (SC-005: 4 distinct types)", want)
	}
}

func TestListAgents_ZeroRoster_EmptyArray(t *testing.T) {
	// Spec test 50 / D-5 rows 3 and 5 (BDD-25, FR-022): with the live roster
	// emptied, the wired list_agents closure returns the exact JSON array
	// "[]" — never "null" from a marshalled nil slice. The closure is the
	// production one: the harness retains a real wired instance,
	// AgentRegistry.RemoveAgent empties the live roster, and the retained
	// instance's Tools run against the emptied registry.
	h := newListHarness(t, seedAgentsForList)
	reg := h.loop.GetRegistry()
	require.NotNil(t, reg, "the loop registry holds the wired instances")
	ids := reg.ListAgentIDs()
	require.NotEmpty(t, ids, "fixture: the roster is populated before emptying")
	var retained *agent.AgentInstance
	for _, id := range ids {
		if inst, ok := reg.GetAgent(id); ok && inst != nil && inst.Tools != nil && retained == nil {
			retained = inst
		}
	}
	require.NotNil(t, retained, "fixture: a wired instance with tools is retained")
	for _, id := range ids {
		reg.RemoveAgent(id)
	}
	require.Empty(t, reg.ListAgentIDs(), "fixture: the live roster is empty")
	res := retained.Tools.Execute(context.Background(), "list_agents", nil)
	require.False(t, res.IsError, "the empty roster still lists (never an error): %s", res.ForLLM)
	assert.Equal(t, "[]", res.ForLLM,
		"D-5 rows 3+5: zero agents serialize as the exact JSON array [] — a marshalled nil slice would print null")
}

func TestListAgents_Q5OptionKeys(t *testing.T) {
	// Spec test 51 (18.1, Q5 = A): the allowed keys are exactly id, name,
	// type. Options B/C (description_summary, model) were NOT chosen; their
	// keys must not exist.
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	require.NotEmpty(t, rows)
	for _, row := range rows {
		m := row
		assert.NotContains(t, m, "description_summary", "Q5 B was not chosen")
		assert.NotContains(t, m, "model", "Q5 C was not chosen")
		assert.NotContains(t, m, "soul", "the list stays light (founder rule)")
	}
}

func TestListAgents_IndependentCount(t *testing.T) {
	// Spec test 56 (FR-013 regression): the listed count equals an independent
	// count taken from the entity store, excluding system agents.
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	agents, _, err := agentstore.New(h.homePath).List()
	require.NoError(t, err)
	want := 0
	for _, a := range agents {
		if a.IsSystem() {
			continue
		}
		want++
	}
	assert.Len(t, rows, want, "listed rows equal the store's non-system agent count")
}
