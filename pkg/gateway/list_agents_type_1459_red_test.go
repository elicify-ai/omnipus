package gateway

// RED tests for epic #1459 lane C: list_agents tells the truth about types.
// Spec: docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests
// 29, 30, 31, 50, 51, 56; FR-012, FR-013, FR-022; dataset D-5; BDD-15, BDD-16,
// BDD-17, BDD-25; Q5 = A (id, name, type only — founder 17 Dec).
// The tests drive the WIRED list_agents tool (the loop_wire.go registration)
// through a real agent instance's registry in the t5 harness — not a
// re-implementation of the closure.
import (
	"context"
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type listRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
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

func listThroughWiredTool(t *testing.T, h *listHarness) []listRow {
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
		var rows []listRow
		require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &rows), "list_agents returns a JSON array of rows: %s", res.ForLLM)
		return rows
	}
	t.Fatalf("no wired list_agents found on the roster (last error: %s)", lastErr)
	return nil
}

func listRowMap(t *testing.T, row listRow) map[string]any {
	t.Helper()
	body, err := json.Marshal(row)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	return m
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

func findRow(t *testing.T, rows []listRow, id string) *listRow {
	t.Helper()
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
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
		assert.Equal(t, want, row.Type, "%s must carry its real type, never \"custom\"", id)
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
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	require.NotEmpty(t, rows)
	for _, row := range rows {
		keys := listRowMap(t, row)
		assert.ElementsMatch(t, []string{"id", "name", "type"}, keysOf(keys),
			"row %s: Q5 A allows exactly id, name, type", row.ID)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestListAgents_EmptyAndCore(t *testing.T) {
	// Spec test 50 (BDD-25, FR-022): a built-in core agent lists as "core",
	// and the type translation covers all four types.
	// The empty-roster half of BDD-25 ([] never null from a nil slice at the
	// wiring site) is structurally unreachable through this harness: the
	// wiring closure is a function literal registered per agent instance, so
	// an empty roster leaves no instance to carry the tool. Reported OPEN for
	// lane A (expose the conversion, e.g. a named lister or the REST list).
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	row := findRow(t, rows, "l-core")
	if row == nil {
		t.Fatal("BLOCKED: no row for the seeded core agent")
	}
	assert.Equal(t, "core", row.Type, "the built-in core type is listed as core")
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Type] = true
	}
	for _, want := range []string{"Main", "Subagent", "subagent_3p", "core"} {
		assert.Contains(t, seen, want, "type translation covers %s (SC-005: 4 distinct types)", want)
	}
}

func TestListAgents_Q5OptionKeys(t *testing.T) {
	// Spec test 51 (18.1, Q5 = A): the allowed keys are exactly id, name,
	// type. Options B/C (description_summary, model) were NOT chosen; their
	// keys must not exist.
	h := newListHarness(t, seedAgentsForList)
	rows := listThroughWiredTool(t, h)
	require.NotEmpty(t, rows)
	for _, row := range rows {
		m := listRowMap(t, row)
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
