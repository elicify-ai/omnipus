//go:build goolm && stdjson

package config_test

// Test table row 39 — TestMcpMigration_CoverageMatrix (S-88; Dataset D8, all 11
// rows; C-18; FR-074; ST-Q5 A), re-aimed to the one-time upgrade of spec rev 13b
// (C-19 "each file converts itself, nothing marks the upgrade"; founder rule
// 2026-11-28): the external-tools plan is part of the config.json conversion —
// "computed from the old-shape config.json it converts, in the same write" — so a
// second start finds no old-shape value and writes nothing (D8 row 9).
//
// Oracle: Dataset D8. Every column of every row comes from the table (global map,
// Mia's entry for the row's tool, God Mode, start phase, service; rows without a
// named service use github and mcp_github_read). Mia's effective value is computed
// by the REAL resolver (tools.ResolveEffectivePolicy) from the map the start
// STORED, never by the code that plans the keys. The test asserts that all 11 rows
// ran (S-88), so no dimension is fixed by the test itself.
//
// What drives what:
//   - rows 1-8, and row 9 (the repeat of row 4): the pure entry
//     config.ConvertConfigJSON through the bound seam of tests/helpers/upgradefix
//     (a missing or retyped entry fails "BLOCKED: native binding not implemented");
//   - rows 10-11 (a service added after the upgrade, S-59): config.PlanMCPServiceCoverage,
//     the one planner every add-service writer calls. The spec names no unit for these
//     two rows; the writers' own tests are mcp_add_ask_wildcard_red_test.go in
//     pkg/gateway and pkg/sysagent/tools;
//   - TestMcpMigration_CoverageMatrix_UpgradeStepWritesThePlan: rows 1-9 as real starts
//     on files (skillperm.ConvertAgentRecords, then config.LoadConfig), twice each.
//
// "Service is assigned to Mia" (S-88's Given) does not enter the global x agent merge:
// tools.ResolveEffectivePolicy is the bare merge and applies no scope gate, so the
// fixture does not write an assignment.

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	mcpd8First      = "first"       // the first start of this release
	mcpd8Repeat     = "repeat"      // a second start of a file the first start converted
	mcpd8NewService = "new-service" // a service added after the upgrade (S-59)
)

// mcpd8OldConfig is a hand-written config.json from before this release. It holds
// one old-shape value (the old trust word, C-19), so a start converts it; every
// row adds its global map, its God Mode value and its one server to this base.
const mcpd8OldConfig = `{"version":1,"sandbox":{"tool_policies":{"Skill":"allow","bash":"ask"},"skill_trust":"warn_unverified"},"tools":{"mcp":{"discovery":{"enabled":true},"servers":{}}}}`

// mcpd8Inventory is a complete skill list, so nothing is deferred (C-19).
var mcpd8Inventory = upgradefix.Inventory{Installed: []string{"plan"}, Complete: true}

// mcpd8Row is one row of Dataset D8: the inputs and the expected outputs.
type mcpd8Row struct {
	n    int
	name string
	// inputs
	global   map[string]string // the persisted global map's entries relevant to the row (nil = none)
	agent    string            // Mia's own stored entry for the row's tool ("" = none)
	godMode  bool
	phase    string // mcpd8First, mcpd8Repeat or mcpd8NewService
	service  string // "" = github
	tool     string // "" = mcp_github_read
	repeatOf int    // for a repeat row: the number of the row whose first start it repeats
	// expected outputs of the start the row is about
	writes    map[string]string // the keys the start adds to the global map (nil = nothing)
	effective string            // Mia's effective value for the tool after the start
}

func (r mcpd8Row) serviceID() string {
	if r.service == "" {
		return "github"
	}
	return r.service
}

func (r mcpd8Row) toolName() string {
	if r.tool == "" {
		return "mcp_github_read"
	}
	return r.tool
}

// agentPolicies is Mia's own tool-policy map for the row (nil = no entry).
func (r mcpd8Row) agentPolicies() map[string]string {
	if r.agent == "" {
		return nil
	}
	return map[string]string{r.toolName(): r.agent}
}

// mcpd8Rows is Dataset D8, row by row, written from the table.
func mcpd8Rows() []mcpd8Row {
	askGithub := map[string]string{"mcp_github_*": "ask"}
	return []mcpd8Row{
		{n: 1, name: "D8#1: covered by the exact server key — nothing written, allow stands", phase: mcpd8First,
			global: map[string]string{"mcp_github_*": "allow"}, effective: "allow"},
		{n: 2, name: "D8#2: covered by the broader mcp_* key — nothing written, deny stands", phase: mcpd8First,
			global: map[string]string{"mcp_*": "deny"}, effective: "deny"},
		{n: 3, name: "D8#3: partly covered (an exact tool deny only) — write mcp_github_* ask, the exact deny wins", phase: mcpd8First,
			global: map[string]string{"mcp_github_read": "deny"}, writes: askGithub, effective: "deny"},
		{n: 4, name: "D8#4: uncovered — write mcp_github_* ask, the tool asks", phase: mcpd8First,
			writes: askGithub, effective: "ask"},
		{n: 5, name: "D8#5: agent-only allow — write mcp_github_* ask, the tool asks", phase: mcpd8First,
			agent: "allow", writes: askGithub, effective: "ask"},
		{n: 6, name: "D8#6: agent-only deny — write mcp_github_* ask, the tool is denied", phase: mcpd8First,
			agent: "deny", writes: askGithub, effective: "deny"},
		{n: 7, name: "D8#7: God Mode on with an agent-only allow — write mcp_github_* ask, the tool is allowed", phase: mcpd8First,
			agent: "allow", godMode: true, writes: askGithub, effective: "allow"},
		{n: 8, name: "D8#8: prefix overlap — the git_hub probe matches mcp_git_*, nothing is written for git_hub, deny", phase: mcpd8First,
			global: map[string]string{"mcp_git_*": "deny"}, service: "git_hub", tool: "mcp_git_hub_read", effective: "deny"},
		{n: 9, name: "D8#9: row 4's second start — nothing is written", phase: mcpd8Repeat, repeatOf: 4,
			effective: "ask"},
		{n: 10, name: "D8#10: a service added after the upgrade, uncovered — mcp_notion_* ask (S-59)", phase: mcpd8NewService,
			service: "notion", tool: "mcp_notion_read", writes: map[string]string{"mcp_notion_*": "ask"}, effective: "ask"},
		{n: 11, name: "D8#11: a service added after the upgrade, covered by mcp_* deny — nothing written, deny", phase: mcpd8NewService,
			global: map[string]string{"mcp_*": "deny"}, service: "notion", tool: "mcp_notion_read", effective: "deny"},
	}
}

// ---- helpers ----

// mcpd8OldDoc is the row's config.json before the upgrade.
func mcpd8OldDoc(t testing.TB, row mcpd8Row) []byte {
	t.Helper()
	doc := upgradefix.ParseObject(t, "D8 old-shape config", []byte(mcpd8OldConfig))
	for key, value := range row.global {
		upgradefix.Set(doc, value, "sandbox", "tool_policies", key)
	}
	if row.godMode {
		upgradefix.Set(doc, true, "sandbox", "god_mode")
	}
	upgradefix.Set(doc, map[string]any{"enabled": true, "command": "npx", "args": []any{"-y", row.serviceID() + "-mcp"}},
		"tools", "mcp", "servers", row.serviceID())
	return []byte(upgradefix.Marshal(t, doc))
}

// mcpd8MiaRecord is Mia's agent record for the row: no Skill value (so step A
// leaves it alone), and her own entry for the row's tool when the row has one.
func mcpd8MiaRecord(t testing.TB, row mcpd8Row) []byte {
	t.Helper()
	doc := upgradefix.ParseObject(t, "Mia's record", dfdRecord(t, "", nil))
	if row.agent != "" {
		upgradefix.Set(doc, row.agent, "tools", "builtin", "policies", row.toolName())
	}
	return []byte(upgradefix.Marshal(t, doc))
}

// mcpd8Global is a document's stored global tool-policy map (sandbox.tool_policies).
func mcpd8Global(doc map[string]any) map[string]string {
	return upgradefix.StringMap(upgradefix.Child(upgradefix.Child(doc, "sandbox"), "tool_policies"))
}

// mcpd8AgentStored is an agent record's stored tool-policy map (tools.builtin.policies).
func mcpd8AgentStored(record map[string]any) map[string]string {
	return upgradefix.StringMap(upgradefix.Child(upgradefix.Child(upgradefix.Child(record, "tools"), "builtin"), "policies"))
}

// mcpd8GodMode is a document's stored God Mode switch.
func mcpd8GodMode(doc map[string]any) bool {
	on, _ := upgradefix.Path(doc, "sandbox", "god_mode").(bool)
	return on
}

// mcpd8MCPKeys keeps the external-tool entries of a policy map (prefix mcp_).
func mcpd8MCPKeys(policies map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range policies {
		if strings.HasPrefix(key, "mcp_") {
			out[key] = value
		}
	}
	return out
}

// mcpd8Effective is Mia's effective value for a tool, from the real resolver.
func mcpd8Effective(global, agent map[string]string, godMode bool, tool string) string {
	toPolicies := func(m map[string]string) map[string]config.ToolPolicy {
		out := make(map[string]config.ToolPolicy, len(m))
		for key, value := range m {
			out[key] = config.ToolPolicy(value)
		}
		return out
	}
	return tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{
		GlobalPolicies: toPolicies(global),
		Policies:       toPolicies(agent),
		GodMode:        godMode,
	}, tool)
}

// mcpd8Problems compares what one start did with the row: the keys it added to
// the external-tool entries of the global map (before -> after) must be exactly
// the row's "written" cell, no existing key may change or go, and Mia's effective
// value must be the row's "Mia after" cell. It returns one line per difference.
func mcpd8Problems(row mcpd8Row, before, after map[string]string, effective string) []string {
	var problems []string
	added := map[string]string{}
	for key, value := range after {
		old, existed := before[key]
		switch {
		case !existed:
			added[key] = value
		case old != value:
			problems = append(problems, fmt.Sprintf("existing key %s changed from %q to %q", key, old, value))
		}
	}
	for key := range before {
		if _, kept := after[key]; !kept {
			problems = append(problems, fmt.Sprintf("existing key %s was removed", key))
		}
	}
	if !maps.Equal(added, row.writes) {
		problems = append(problems, fmt.Sprintf("the start added %v, Dataset D8 row %d says %v", added, row.n, row.writes))
	}
	if effective != row.effective {
		problems = append(problems, fmt.Sprintf("Mia's effective value for %s is %q, Dataset D8 row %d says %q", row.toolName(), effective, row.n, row.effective))
	}
	slices.Sort(problems)
	return problems
}

// ---- the matrix: the pure entry and the planner ----

func TestMcpMigration_CoverageMatrix(t *testing.T) {
	rows := mcpd8Rows()
	if len(rows) != 11 {
		t.Fatalf("D8: the matrix must carry every row of the dataset (11), got %d — no dimension may be fixed by the test itself", len(rows))
	}
	t.Run("instrument: the checks could see a wrong start", mcpd8Instrument)

	ran := map[int]bool{}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			ran[row.n] = true
			switch row.phase {
			case mcpd8First:
				mcpd8PureFirstStart(t, row)
			case mcpd8Repeat:
				mcpd8PureRepeatStart(t, row, rows)
			case mcpd8NewService:
				mcpd8NewServiceRow(t, row)
			default:
				t.Fatalf("D8 row %d has the unknown start phase %q", row.n, row.phase)
			}
		})
	}
	for _, row := range rows {
		if !ran[row.n] {
			t.Errorf("S-88: Dataset D8 row %d did not run — no dimension may be fixed by the test itself", row.n)
		}
	}
	if len(ran) != 11 {
		t.Fatalf("S-88: only %d of the 11 D8 rows ran — no dimension may be fixed by the test itself", len(ran))
	}
}

// mcpd8PureFirstStart: rows 1-8. One conversion of the row's old-shape file.
func mcpd8PureFirstStart(t *testing.T, row mcpd8Row) {
	convert := upgradefix.ConvertConfigJSON(t)
	in := mcpd8OldDoc(t, row)
	before := bytes.Clone(in)
	res, err := convert(in, mcpd8Inventory)
	require.NoError(t, err, "C-19: a convertible file never fails")
	assert.Equal(t, before, in, "the pure entry must not change its input bytes")
	require.True(t, res.Changed,
		"C-19: the file holds an old-shape value, so the start converts it; a row that writes nothing proves nothing when no conversion ran")
	assert.False(t, res.Deferred, "C-19: the skill list is complete, so nothing is deferred")

	out := dfdParse(t, "converted config", res.Out)
	stored := mcpd8Global(out)
	assert.Equal(t, row.godMode, mcpd8GodMode(out), "nothing in C-19 or C-18 changes God Mode")
	assert.Empty(t, mcpd8Problems(row, mcpd8MCPKeys(row.global), mcpd8MCPKeys(stored),
		mcpd8Effective(stored, row.agentPolicies(), mcpd8GodMode(out), row.toolName())),
		"S-88, C-18, Dataset D8 row %d", row.n)
}

// mcpd8PureRepeatStart: row 9. Row 4's first start, then the converted file again.
func mcpd8PureRepeatStart(t *testing.T, row mcpd8Row, rows []mcpd8Row) {
	convert := upgradefix.ConvertConfigJSON(t)
	origin := rows[row.repeatOf-1]
	require.Equal(t, row.repeatOf, origin.n, "row %d repeats row %d", row.n, row.repeatOf)

	first, err := convert(mcpd8OldDoc(t, origin), mcpd8Inventory)
	require.NoError(t, err)
	require.True(t, first.Changed, "row %d's first start converts the file", origin.n)
	firstDoc := dfdParse(t, "converted config", first.Out)
	firstStored := mcpd8Global(firstDoc)
	require.Empty(t, mcpd8Problems(origin, mcpd8MCPKeys(origin.global), mcpd8MCPKeys(firstStored),
		mcpd8Effective(firstStored, origin.agentPolicies(), mcpd8GodMode(firstDoc), origin.toolName())),
		"Dataset D8 row %d: its first start must be row %d's, or the repeat proves nothing", row.n, origin.n)

	second, err := convert(first.Out, mcpd8Inventory)
	require.NoError(t, err)
	assert.False(t, second.Changed, "C-19: the second start finds no old-shape value")
	assert.False(t, second.Deferred, "C-19: a file with no old-shape value is never deferred")
	assert.Equal(t, string(first.Out), string(second.Out), "C-19, FR-074: the second start writes nothing, so the file is byte-identical")
	secondDoc := dfdParse(t, "twice converted config", second.Out)
	secondStored := mcpd8Global(secondDoc)
	assert.Empty(t, mcpd8Problems(row, mcpd8MCPKeys(firstStored), mcpd8MCPKeys(secondStored),
		mcpd8Effective(secondStored, row.agentPolicies(), mcpd8GodMode(secondDoc), row.toolName())),
		"S-88, FR-074 (the migration runs once), Dataset D8 row %d", row.n)
}

// mcpd8NewServiceRow: rows 10-11. A service added after the upgrade is covered the
// same way (C-7, S-59); every add-service writer calls the one planner.
func mcpd8NewServiceRow(t *testing.T, row mcpd8Row) {
	global := mcpd8MCPKeys(row.global)
	plan := config.PlanMCPServiceCoverage(row.global, []string{row.serviceID()})
	after := maps.Clone(global)
	maps.Copy(after, plan)
	assert.Empty(t, mcpd8Problems(row, global, after, mcpd8Effective(after, row.agentPolicies(), row.godMode, row.toolName())),
		"S-59, C-7, C-18, Dataset D8 row %d", row.n)
	// Dataset D8 row 1: a service whose server key is already in the map is covered and
	// writes nothing, so adding the same service again over the written map plans nothing.
	again := config.PlanMCPServiceCoverage(after, []string{row.serviceID()})
	assert.Empty(t, again, "D8 row 1 and C-18: a service already covered by the written map plans no second key")
}

// ---- the matrix on files: rows 1-9 as real starts ----

// TestMcpMigration_CoverageMatrix_UpgradeStepWritesThePlan is the real-path
// observer of C-18 (CHECK round 4, false-green table row 4): each row 1-9 is two
// starts on a data folder (skillperm.ConvertAgentRecords then config.LoadConfig).
// It shows that the real conversion writes the plan, writes it once together with
// the rest of config.json, writes only global server keys and never an agent
// entry (S-88 "Mia's own entries are unchanged"), and that a second start writes
// nothing (D8 row 9, FR-074). Rows 10-11 are a service added later, not a start
// of the upgrade; they are covered by the pure test above and by the writers' tests.
func TestMcpMigration_CoverageMatrix_UpgradeStepWritesThePlan(t *testing.T) {
	rows := mcpd8Rows()
	require.Len(t, rows, 11, "Dataset D8 has 11 rows")
	ran := map[int]bool{}
	for _, row := range rows {
		if row.phase == mcpd8NewService {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			ran[row.n] = true
			mcpd8RunOnFiles(t, row, rows)
		})
	}
	for n := 1; n <= 9; n++ {
		if !ran[n] {
			t.Errorf("S-88: Dataset D8 row %d did not run on files", n)
		}
	}
	require.Len(t, ran, 9, "rows 1-9 are the starts of the upgrade; rows 10-11 are services added later")
}

func mcpd8RunOnFiles(t *testing.T, row mcpd8Row, rows []mcpd8Row) {
	convert := upgradefix.ConvertAgentRecords(t)
	firstRow := row // the row whose expectation the first start is held to
	if row.phase == mcpd8Repeat {
		firstRow = rows[row.repeatOf-1]
	}
	secondRow := row // the expectation of the second start: nothing more written
	if row.phase != mcpd8Repeat {
		secondRow.writes = nil
	}

	h := dfdHome(t)
	h.Write(t, upgradefix.ConfigRel, string(mcpd8OldDoc(t, firstRow)))
	h.Write(t, upgradefix.MiaRel, string(mcpd8MiaRecord(t, firstRow)))
	miaBefore := string(h.Read(t, upgradefix.MiaRel))
	writes := upgradefix.RecordWrites(t, h.Dir)
	start := func() {
		t.Helper()
		_, err := convert(h.Dir, agentstore.New(h.Dir))
		require.NoError(t, err, "C-19 step A")
		_, err = config.LoadConfig(h.Path(upgradefix.ConfigRel))
		require.NoError(t, err, "C-19 step B, in the load")
	}
	// problemsAfter reads the stored files back and holds them to one row.
	problemsAfter := func(expect mcpd8Row, beforeKeys map[string]string) []string {
		t.Helper()
		stored := h.JSON(t, upgradefix.ConfigRel)
		mia := h.JSON(t, upgradefix.MiaRel)
		global := mcpd8Global(stored)
		return mcpd8Problems(expect, beforeKeys, mcpd8MCPKeys(global),
			mcpd8Effective(global, mcpd8AgentStored(mia), mcpd8GodMode(stored), expect.toolName()))
	}

	// First start.
	beforeKeys := mcpd8MCPKeys(firstRow.global)
	start()
	first := writes()
	assert.Equal(t, 1, dfdWriteCount(first, upgradefix.ConfigRel),
		"C-19 and C-18: config.json is converted in one write, and the plan is part of that write (a row that writes no key still converts the file)")
	assert.Empty(t, dfdOtherWrites(first),
		"S-88 \"Mia's own entries are unchanged\" and C-18 \"no agent entry is ever written\": apart from config.json the start writes only the heal's own record %s", dfdKnownBuiltinsRel)
	assert.Empty(t, upgradefix.WriteProblems(first, upgradefix.WriteRules{}),
		"C-19: the one write of config.json is a whole valid document with no old-shape value")
	assert.Equal(t, miaBefore, string(h.Read(t, upgradefix.MiaRel)), "S-88: Mia's own entries are unchanged — her record is byte-identical")
	storedFirst := h.JSON(t, upgradefix.ConfigRel)
	assert.Equal(t, firstRow.godMode, mcpd8GodMode(storedFirst), "nothing in C-19 or C-18 changes God Mode")
	assert.Empty(t, problemsAfter(firstRow, beforeKeys), "S-88, C-18, Dataset D8 row %d, first start", firstRow.n)

	// Second start: no old-shape value is left, so nothing is written (D8 row 9).
	configAfterFirst := string(h.Read(t, upgradefix.ConfigRel))
	afterFirstKeys := mcpd8MCPKeys(mcpd8Global(storedFirst))
	start()
	assert.Len(t, writes(), len(first), "FR-074 and C-19: the second start finds no old-shape value and writes nothing")
	assert.Equal(t, configAfterFirst, string(h.Read(t, upgradefix.ConfigRel)), "the second start leaves config.json byte-identical")
	assert.Equal(t, miaBefore, string(h.Read(t, upgradefix.MiaRel)), "S-88: Mia's record is still byte-identical")
	assert.Empty(t, problemsAfter(secondRow, afterFirstKeys), "S-88, FR-074, Dataset D8 row %d, second start", secondRow.n)
}

// ---- instrument: the checks above could fail ----

func mcpd8Instrument(t *testing.T) {
	rows := mcpd8Rows()
	row3, row4 := rows[2], rows[3]

	t.Run("the checker accepts the table's own result for every row", func(t *testing.T) {
		for _, row := range rows {
			before := mcpd8MCPKeys(row.global)
			if row.phase == mcpd8Repeat { // a repeat starts from row 4's written state
				before = mcpd8MCPKeys(rows[row.repeatOf-1].global)
				maps.Copy(before, rows[row.repeatOf-1].writes)
			}
			after := maps.Clone(before)
			maps.Copy(after, row.writes)
			assert.Empty(t, mcpd8Problems(row, before, after, row.effective),
				"negative control: row %d with exactly its expected result has no problem", row.n)
		}
	})

	t.Run("the checker reports each way a start can get a row wrong", func(t *testing.T) {
		cases := []struct {
			name          string
			row           mcpd8Row
			before, after map[string]string
			effective     string
			want          string
		}{
			{name: "an allow written where the table says ask", row: row4,
				after: map[string]string{"mcp_github_*": "allow"}, effective: "ask", want: "the start added"},
			{name: "nothing written where the table says a key", row: row4,
				after: map[string]string{}, effective: "ask", want: "the start added"},
			{name: "a key written where the table says nothing", row: rows[0],
				before: map[string]string{"mcp_github_*": "allow"}, after: map[string]string{"mcp_github_*": "allow", "mcp_*": "ask"},
				effective: "allow", want: "the start added"},
			{name: "an extra key beside the expected one", row: row4,
				after: map[string]string{"mcp_github_*": "ask", "mcp_*": "ask"}, effective: "ask", want: "the start added"},
			{name: "an existing key changed", row: row3,
				before: map[string]string{"mcp_github_read": "deny"},
				after:  map[string]string{"mcp_github_read": "ask", "mcp_github_*": "ask"}, effective: "deny", want: "changed from"},
			{name: "an existing key removed", row: row3,
				before: map[string]string{"mcp_github_read": "deny"},
				after:  map[string]string{"mcp_github_*": "ask"}, effective: "deny", want: "was removed"},
			{name: "a wrong effective value", row: row4,
				after: map[string]string{"mcp_github_*": "ask"}, effective: "deny", want: "effective value"},
		}
		for _, c := range cases {
			problems := mcpd8Problems(c.row, c.before, c.after, c.effective)
			assert.NotEmpty(t, problems, "positive control: %s must be reported", c.name)
			assert.Contains(t, strings.Join(problems, "\n"), c.want, "positive control: %s is reported for its own reason", c.name)
		}
	})

	t.Run("the effective helper uses the real merge: God Mode, agent deny and global deny", func(t *testing.T) {
		ask := map[string]string{"mcp_github_*": "ask"}
		agentAllow := map[string]string{"mcp_github_read": "allow"}
		assert.Equal(t, "ask", mcpd8Effective(ask, agentAllow, false, "mcp_github_read"),
			"global ask x agent allow is ask (strictest wins)")
		assert.Equal(t, "allow", mcpd8Effective(ask, agentAllow, true, "mcp_github_read"),
			"God Mode floors the global layer at allow, so global ask x agent allow is allow (D8 row 7)")
		assert.Equal(t, "deny", mcpd8Effective(map[string]string{"mcp_github_*": "allow"}, map[string]string{"mcp_github_read": "deny"}, false, "mcp_github_read"),
			"an agent deny survives a global allow")
		assert.Equal(t, "deny", mcpd8Effective(map[string]string{"mcp_*": "deny"}, agentAllow, false, "mcp_github_read"),
			"a global deny survives an agent allow")
	})

	t.Run("the old-shape documents hold what each row names", func(t *testing.T) {
		for _, row := range rows {
			if row.phase == mcpd8NewService {
				continue
			}
			doc := dfdParse(t, row.name, mcpd8OldDoc(t, row))
			assert.NotEmpty(t, upgradefix.OldConfigValues(doc),
				"row %d: the file must hold an old-shape value, or a start converts nothing and a row that writes nothing passes for no reason", row.n)
			for key, value := range row.global {
				assert.Equal(t, value, dfdGet(doc, "sandbox.tool_policies."+key), "row %d: global key %s", row.n, key)
			}
			assert.Equal(t, row.godMode, mcpd8GodMode(doc), "row %d: God Mode", row.n)
			assert.True(t, dfdHas(doc, "tools.mcp.servers."+row.serviceID()), "row %d: the service %s is configured", row.n, row.serviceID())
		}
	})

	t.Run("the key filter keeps external tools and drops the rest", func(t *testing.T) {
		kept := mcpd8MCPKeys(map[string]string{"Skill": "allow", "bash": "ask", "mcp_a_*": "ask", "mcp_*": "deny", "mcp": "allow"})
		assert.Equal(t, map[string]string{"mcp_a_*": "ask", "mcp_*": "deny"}, kept)
	})
}
