package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// Test 72, group F1: the system agent's named operations against a delayed or an
// earlier writer (items (f), (f1), (f2), (f3) and (f4) of the row). Spec: NM-01
// (line 412), "System-agent saves are named operations" (lines 418-436, revision
// 8: every system-agent write of config.json is one config.UpdateConfigFile call
// whose change is the writer's own operation on the document read inside the
// writer lock; configure_provider changes every stored row of the provider and
// leaves every other member of every row, unknown members included, and every
// other row as stored; remove_mcp_server deletes tools.mcp.servers.<name> only;
// set_config changes the key's subtree only), line 435 (after a committed write
// the live config is the config decoded from the stored file, even when the file
// already held newer unrelated values) and row 72 items (f) to (f4).
//
// The tools are the gateway's own: the start is the real start of a data folder
// (nsBoot) and the registry is the one wireSystemTools builds on it, so the tools
// run on the production dependencies (config.UpdateConfigFile as the writer, the
// agent loop's MutateConfig, restAPI.configMu as the outer lock). Nothing is
// mocked. The writer lock is made visible the way groups C and R do it:
// fileutil.SetWriteFaultForTest parks the FIRST write of config.json inside the
// writer lock, and the goroutine-stack barrier of the kit sees the second writer
// waiting on a lock before the first one is released. The barrier here counts the
// system agent's call by the frames of the config writer AND of the system-tool
// package, so a wait of some other goroutine cannot stand for it.
//
// While the system agent is the parked writer it holds the REST config lock and
// the agent loop's lock: those rows never read the live config or call a list
// tool until the release.
//
// Shapes read from the spec text:
//   - (f) is a sequence, not a race: "the gateway's live config still holds the
//     kept old Skill: deny and an old value of an unrelated key; another writer
//     saves a new value on disk; the system agent then runs configure_provider".
//     The live config holds the kept old value only on a start that found the
//     skill list incomplete (a deferred file), so the row starts the S-110 folder
//     with W1's mount folder unavailable, brings the folder back and lets another
//     writer save duckduckgo.max_results (which also converts the file, so "the
//     converted skill values" are on disk). The live config is asserted STALE
//     before the tool runs; nothing is parked.
//   - (f4) "the same key set by both, and set by one while deleted by the other:
//     the later commit wins, asserted by commit order under the lock, not
//     response order" is driven with set_config against a direct named writer, in
//     both orders. The tools that carry expected_revision (configure_provider,
//     add_mcp_server, remove_mcp_server) turn a concurrent change of the SAME
//     resource into a revision conflict by design (FR-085), so last-writer-wins
//     on one key is only reachable through set_config. Question Q-F4-SHAPE for
//     the architect.
//   - The rows other than (f) start from a current-shape file that has been
//     through ONE start before the start under test (dwsStart, settle): the
//     first start of a hand-written current-shape file completes
//     sandbox.skill_policies, sandbox.skill_visibility and
//     sandbox.tool_visibility (read from the file before and after, run U83).
//     That is a boot writer, not a tool write. The settle check names anything
//     else the first start changes, and the start under test must write nothing,
//     so a boot writer cannot be mistaken for a tool write (Q-START-DEFAULTS:
//     the spec's "a second start writes nothing" speaks of old-shape values only).
//   - Q-F-PREMISE: row (f)'s premise is read from the file (still the old
//     shape, old global Skill deny) and from the live typed config (the old
//     max_results), never from the settings page. What the page answers while a
//     file is deferred is W-02's subject and test 70 rows 14 and 15 own it (U30
//     and U39: the page answers Ask where the spec says Deny). The end state
//     after the write IS read from the page: after a committed write the live
//     config is the stored file's, so no projection is involved.
//
// Not in this group: (f3a) and (f7) are group F2, (f5), (f6) and (f8) are group
// F3, and (g) to (j) and (s) are group G (the dispatcher lists the files).
//
// Mutations for CHECK (listed, not run by the author):
//  1. an operation computed on the live typed config and saved whole (the old
//     SaveConfigLocked shape): (f), (f1), (f2) red;
//  2. the operation reads the stored document before taking the writer lock and
//     hands that document in: (f1), (f3) and the direct-first rows of (f4) red;
//  3. WithConfigOperation publishes the clone instead of installing the stored
//     view after a commit: the live assertions of (f), (f1), (f2), (f3) red;
//  4. a provider save that rewrites the whole providers list from the typed
//     copy: (f1) red (x and y lost);
//  5. remove_mcp_server replacing tools.mcp.servers as a whole from the typed
//     live copy: (f2) red;
//  6. set_config writing the whole tools.web subtree from the typed copy: (f3)
//     red (the other writer's brave value lost).
//
// Expected GREEN on arrival (the named operations exist): a conformance guard,
// not a RED test. Its proof of failability is the three instrument rows and the
// mutation list above.

const (
	// dwsToolFrame is the frame of every goroutine inside a system-agent tool.
	dwsToolFrame = "pkg/sysagent/tools."

	dwsMaxResultsKey = "tools.web.duckduckgo.max_results"
	dwsBraveKey      = "tools.web.brave.max_results"

	dwsEndpointA = "http://127.0.0.1:11434"
	dwsEndpointB = "http://127.0.0.1:8000"
	// dwsNewEndpointA is the system agent's change. Port 1 refuses a connection
	// at once, so the post-save model listing of configure_provider ends fast.
	dwsNewEndpointA = "http://127.0.0.1:1"
	// dwsNewEndpointB is the other writer's change of provider B.
	dwsNewEndpointB = "http://127.0.0.1:2"

	dwsSecondServer = "second"
)

func dwSysagentGroup(t *testing.T) {
	t.Run("instrument_the_start_writes_nothing_and_the_tools_list_what_is_stored", dwsInstrumentStart)
	t.Run("instrument_barrier_counts_the_system_agent_as_the_waiter_and_not_the_parked_holder", dwsInstrumentWaiter)
	t.Run("instrument_diff_names_a_lost_a_changed_and_an_added_leaf", dwsInstrumentDiff)
	t.Run("f_stale_live_config_configure_provider_keeps_the_newer_value_and_the_converted_skills", dwsRowStaleLive)
	t.Run("f1_provider_change_keeps_the_other_writers_change_and_every_unknown_member", dwsRowProviderRows)
	t.Run("f2_remove_mcp_server_keeps_a_server_another_writer_added", dwsRowRemoveServer)
	t.Run("f3_set_config_keeps_the_other_writers_key", dwsRowSetConfigBoth)
	t.Run("f4_the_later_commit_wins", dwsRowLaterCommitWins)
}

// ---------------------------------------------------------------------------
// Fixtures.

// dwsConfig is the current-shape config.json of rows (f1) to (f4): two provider
// rows with an unknown member each, the web-search block (completed with what a
// release that ran the one-time web roles migration leaves, so the start writes
// nothing), one MCP server, and an unknown top-level member.
func dwsConfig() string {
	return fmt.Sprintf(`{
  "version": %d,
  "gateway": {"host": "127.0.0.1", "port": 8123},
  "sandbox": {"auto_approve": false},
  "providers": [
    {"provider": "ollama", "model": "llama3", "api_base": "%s", "dws_unknown_x": {"kept": "x", "n": 1}},
    {"provider": "vllm", "model": "qwen", "api_base": "%s", "dws_unknown_y": [1, 2, 3]}
  ],
  "tools": {
    "web": {"default_provider": "duckduckgo", "fallback_provider": "none", "roles_migrated_at": "2026-01-01T00:00:00Z",
            "duckduckgo": {"enabled": true, "max_results": 7}, "brave": {"max_results": 4}},
    "mcp": {"enabled": true, "servers": {"%s": {"enabled": true, "type": "stdio", "command": "%s"}}}
  },
  "dw_unknown_member": {"kept": "exactly as stored", "n": 3}
}`, config.CurrentVersion, dwsEndpointA, dwsEndpointB, nsServer, nsServerCommand)
}

// dwsOldConfig is the S-110 old config.json (global Skill deny, the old trust
// word, the two manifest switches) with the same providers, web block and
// unknown member as dwsConfig, so (f) starts from an old-shape file that holds
// the unrelated settings the other rows use.
func dwsOldConfig(t *testing.T) string {
	t.Helper()
	doc := upgradefix.ParseObject(t, "old config", []byte(upgradefix.OldConfig))
	cur := upgradefix.ParseObject(t, "current-shape config", []byte(dwsConfig()))
	upgradefix.Set(doc, cur["providers"], "providers")
	upgradefix.Set(doc, upgradefix.Child(cur, "tools")["web"], "tools", "web")
	upgradefix.Set(doc, cur["dw_unknown_member"], "dw_unknown_member")
	upgradefix.Set(doc, false, "sandbox", "auto_approve")
	return upgradefix.Marshal(t, doc)
}

// dwsCurrentHome is a data folder holding only user content and dwsConfig().
func dwsCurrentHome(t *testing.T) *upgradefix.Home {
	t.Helper()
	h := nsSeedUserContent(t)
	h.Write(t, upgradefix.ConfigRel, dwsConfig())
	return h
}

// dwsRemoveMount makes W1's project folder unavailable (the skill list of the
// folder becomes incomplete) and returns the repair.
func dwsRemoveMount(t *testing.T, h *upgradefix.Home) (repair func()) {
	t.Helper()
	require.NoError(t, os.RemoveAll(h.Mount), "fixture: remove W1's project folder")
	_, err := os.Stat(h.Mount)
	require.True(t, errors.Is(err, fs.ErrNotExist), "fixture (instrument): W1's project folder is gone, stat says %v", err)
	return func() {
		require.NoError(t, os.MkdirAll(h.Mount, 0o700), "repair: W1's project folder is back")
		h.AddProjectSkill(t, "notes")
	}
}

// dwsFixture is one real start of a data folder with the gateway's system tools
// wired onto it.
type dwsFixture struct {
	st      *nsStart
	cfgPath string
	tool    func(name string) tools.Tool
}

// dwsStart starts the folder like the gateway does and wires the system tools
// the way the gateway's boot does. The start under test must leave config.json
// byte-identical: a boot writer is then never mistaken for a tool write.
//
// settle runs one start of the folder first and stops it. A start of a
// current-shape file completes the global levels (sandbox.skill_policies,
// sandbox.skill_visibility, sandbox.tool_visibility: observed in U83, where the
// first start of the hand-written file added them), and that completion is a
// boot writer of its own, not a tool write. The rows then start from a file
// that has been through one start, and the second start must write nothing. An
// old-shape file that is deferred (row f) needs no settle start: a deferred
// start leaves its bytes alone, which the same check proves.
func dwsStart(t *testing.T, h *upgradefix.Home, settle bool) *dwsFixture {
	t.Helper()
	return dwsStartWith(t, h, settle, nil)
}

// dwsStartWith is dwsStart with a hook that runs after the start and before the
// system tools are wired. The tools capture the gateway's reload function when
// they are wired, so a row that must put its own reload function there (group G)
// has to do it in this hook and not afterwards.
func dwsStartWith(t *testing.T, h *upgradefix.Home, settle bool, beforeWire func(st *nsStart)) *dwsFixture {
	t.Helper()
	nsGuardProcess(t)
	cfgPath := h.Path(upgradefix.ConfigRel)
	if settle {
		pre := dwDecode(t, dwFileBytes(t, cfgPath))
		nsBoot(t, h.Dir).stop()
		for _, entry := range dwsDiff(pre, dwDecode(t, dwFileBytes(t, cfgPath))) {
			require.True(t, dwsIsSettledCompletion(entry),
				"fixture (instrument): the settle start changed %s; only leaves added under %v may appear, so a boot writer cannot be mistaken for a tool write and cannot move a leaf a row reads",
				entry, dwsSettledPrefixes)
		}
	}
	before := dwFileBytes(t, cfgPath)
	st := nsBoot(t, h.Dir)
	after := dwFileBytes(t, cfgPath)
	require.True(t, bytes.Equal(before, after),
		"fixture (instrument): the start rewrote config.json, so a boot writer would be mistaken for a tool write.\nbefore:\n%s\nafter:\n%s", before, after)
	rc := st.rc
	rc.runningServices = &services{restAPIRef: st.api}
	if rc.centralMCPReg == nil {
		rc.centralMCPReg = tools.NewMCPRegistry()
	}
	if beforeWire != nil {
		beforeWire(st)
	}
	rc.wireSystemTools()
	return &dwsFixture{st: st, cfgPath: cfgPath, tool: func(name string) tools.Tool {
		t.Helper()
		tool, ok := rc.centralBuiltinReg.Get(name)
		require.True(t, ok, "the gateway's system-tool wiring registers %s", name)
		return tool
	}}
}

// dwsSettledPrefixes are the three maps a first start of a current-shape file
// completes (observed in U83 by reading the file before and after the start).
// They are the global skill levels and the two visibility maps; no leaf of the
// hand-written fixture is among them.
var dwsSettledPrefixes = []string{
	"sandbox.skill_policies.",
	"sandbox.skill_visibility.",
	"sandbox.tool_visibility.",
}

// dwsIsSettledCompletion reports whether a dwsDiff entry is a leaf the first
// start added under one of the completed maps.
func dwsIsSettledCompletion(entry string) bool {
	if !strings.HasSuffix(entry, " (added)") {
		return false
	}
	for _, prefix := range dwsSettledPrefixes {
		if strings.HasPrefix(entry, prefix) {
			return true
		}
	}
	return false
}

// dwsToolRun is one system-agent tool call in its own goroutine.
type dwsToolRun struct {
	name string
	run  *dwRun
	res  *tools.ToolResult
}

// dwsStartTool starts the call; the parker's cleanup waits for it.
func dwsStartTool(fx *dwsFixture, pk *dwParker, name string, args map[string]any) *dwsToolRun {
	tr := &dwsToolRun{name: name}
	tool := fx.tool(name)
	tr.run = pk.Track(dwGo(func() error {
		tr.res = tool.Execute(context.Background(), args)
		if tr.res.IsError {
			return fmt.Errorf("%s answered an error: %s", name, tr.res.ForLLM)
		}
		return nil
	}))
	return tr
}

// outcome describes how a finished call ended (read it only after the run is done).
func (tr *dwsToolRun) outcome() string {
	if tr.res == nil {
		return fmt.Sprintf("%s returned no result (error %v)", tr.name, tr.run.err)
	}
	return fmt.Sprintf("%s answered (error=%v): %s", tr.name, tr.res.IsError, tr.res.ForLLM)
}

// dwsDirect is a direct named writer: one config.UpdateConfigFile call handing in
// only its own change.
func dwsDirect(path string, change func(m map[string]any) error) func() error {
	return func() error {
		_, err := config.UpdateConfigFile(path, change)
		return err
	}
}

// dwsSetPath is a change that sets the member at path, creating absent objects.
func dwsSetPath(value any, path ...string) func(m map[string]any) error {
	return func(m map[string]any) error {
		cur := m
		for _, step := range path[:len(path)-1] {
			cur = dwSection(cur, step)
		}
		cur[path[len(path)-1]] = value
		return nil
	}
}

// dwsDeletePath is a change that deletes the member at path.
func dwsDeletePath(path ...string) func(m map[string]any) error {
	return func(m map[string]any) error {
		cur := m
		for _, step := range path[:len(path)-1] {
			next, ok := cur[step].(map[string]any)
			if !ok {
				return nil
			}
			cur = next
		}
		delete(cur, path[len(path)-1])
		return nil
	}
}

// dwsSetProviderMember is a change that sets one member of one stored providers row.
func dwsSetProviderMember(index int, member string, value any) func(m map[string]any) error {
	return func(m map[string]any) error {
		rows, ok := m["providers"].([]any)
		if !ok || index >= len(rows) {
			return fmt.Errorf("fixture: the stored providers list has no row %d", index)
		}
		row, ok := rows[index].(map[string]any)
		if !ok {
			return fmt.Errorf("fixture: providers row %d is not an object", index)
		}
		row[member] = value
		return nil
	}
}

// ---------------------------------------------------------------------------
// Reading the tools and the documents.

type dwsListed struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

// dwsListProviders is list_providers; name may be empty (every provider).
func dwsListProviders(t *testing.T, fx *dwsFixture, name string) []dwsListed {
	t.Helper()
	args := map[string]any{}
	if name != "" {
		args["name"] = name
	}
	res := fx.tool("list_providers").Execute(context.Background(), args)
	require.False(t, res.IsError, "list_providers answers: %s", res.ForLLM)
	var body struct {
		Providers []dwsListed `json:"providers"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &body), "list_providers answers JSON: %s", res.ForLLM)
	return body.Providers
}

// dwsProviderRevision is the token configure_provider takes as expected_revision.
func dwsProviderRevision(t *testing.T, fx *dwsFixture, name string) string {
	t.Helper()
	list := dwsListProviders(t, fx, name)
	require.Len(t, list, 1, "list_providers names the one provider %s", name)
	require.Equal(t, name, list[0].Name)
	require.NotEmpty(t, list[0].Revision, "the listed revision of %s", name)
	require.NotEqual(t, "absent", list[0].Revision, "%s is a stored provider", name)
	return list[0].Revision
}

// dwsServerRevision is the token remove_mcp_server takes as expected_revision.
func dwsServerRevision(t *testing.T, fx *dwsFixture, name string) string {
	t.Helper()
	res := fx.tool("list_mcp_servers").Execute(context.Background(), map[string]any{"name": name})
	require.False(t, res.IsError, "list_mcp_servers answers: %s", res.ForLLM)
	var body struct {
		Servers []dwsListed `json:"servers"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &body), "list_mcp_servers answers JSON: %s", res.ForLLM)
	require.Len(t, body.Servers, 1, "list_mcp_servers names the one server %s: %s", name, res.ForLLM)
	require.Equal(t, name, body.Servers[0].Name)
	require.NotEmpty(t, body.Servers[0].Revision, "the listed revision of %s", name)
	return body.Servers[0].Revision
}

// dwsProviders returns the stored providers rows of a decoded document.
func dwsProviders(t *testing.T, doc map[string]any) []map[string]any {
	t.Helper()
	raw, ok := dwAt(doc, "providers")
	require.True(t, ok, "the document stores a providers list")
	list, ok := raw.([]any)
	require.True(t, ok, "providers is a list: %T", raw)
	rows := make([]map[string]any, 0, len(list))
	for i, item := range list {
		row, isObject := item.(map[string]any)
		require.True(t, isObject, "providers[%d] is an object: %T", i, item)
		rows = append(rows, row)
	}
	return rows
}

// dwsDiff names every leaf that differs between two documents, in both
// directions: a leaf of before that is absent or holds another value in after,
// and a leaf of after that before lacks (added). Leaves at or under a skip path
// are not named; lists are leaf units (dwLostLeaves).
func dwsDiff(before, after map[string]any, skip ...string) []string {
	diff := dwLostLeaves(before, after, skip...)
	for _, entry := range dwLostLeaves(after, before, skip...) {
		if name, ok := strings.CutSuffix(entry, " (absent now)"); ok {
			diff = append(diff, name+" (added)")
		}
	}
	sort.Strings(diff)
	return diff
}

// dwsMaxResults is the stored duckduckgo.max_results as text, "absent" when the
// member is not stored.
func dwsMaxResults(doc map[string]any) string {
	v, ok := dwAt(doc, "tools", "web", "duckduckgo", "max_results")
	if !ok {
		return "absent"
	}
	return fmt.Sprint(v)
}

// dwsLiveEndpoints is the api_base of every provider of the live config.
func dwsLiveEndpoints(cfg *config.Config) map[string]string {
	out := map[string]string{}
	for _, p := range cfg.Providers {
		if p != nil {
			out[p.Provider] = p.APIBase
		}
	}
	return out
}

// dwsSettings reads GET /security/permissions through the real handler.
func dwsSettings(t *testing.T, api *restAPI) gen.PermissionSettings {
	t.Helper()
	w := nsGet(api)
	require.Equal(t, http.StatusOK, w.Code, "GET /security/permissions: %s", w.Body.String())
	var perms gen.PermissionSettings
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &perms), "body %s", w.Body.String())
	return perms
}

func dwsGlobals(perms gen.PermissionSettings, keys ...string) map[string]string {
	out := map[string]string{}
	for _, key := range keys {
		out[key] = string(perms.SkillPolicies[key])
	}
	return out
}

// dwsHeldBack asserts, while the first writer is parked, that the second one has
// not answered, replaced nothing and has not reached the write.
func dwsHeldBack(t *testing.T, fx *dwsFixture, pk *dwParker, stored []byte, second *dwRun, firstName, secondName string) {
	t.Helper()
	assert.False(t, second.finished(),
		"NM-01: %s must not answer while %s is parked inside the config.json writer lock", secondName, firstName)
	assert.True(t, bytes.Equal(stored, dwFileBytes(t, fx.cfgPath)),
		"while %s is parked before its rename, config.json still holds the stored bytes: %s replaced nothing", firstName, secondName)
	assert.Len(t, pk.Writes(), 1, "only %s has reached the write: %s has not written", firstName, secondName)
}

// dwsFinish releases the parked writer and waits for both, which must end without an error.
func dwsFinish(t *testing.T, pk *dwParker, first, second *dwRun, firstName, secondName string) {
	t.Helper()
	pk.Release()
	first.wait(t, firstName)
	second.wait(t, secondName)
	require.NoError(t, first.err, "%s must end without an error", firstName)
	require.NoError(t, second.err, "%s must end without an error", secondName)
}

// ---------------------------------------------------------------------------
// Instrument rows.

// Instrument: the start of a settled fixture writes nothing (dwsStart's byte check),
// the first start added nothing but leaves under the three completed maps (its
// settle check), and the system tools list what is stored (with a revision), so
// the rows below start from a known file.
func dwsInstrumentStart(t *testing.T) {
	fx := dwsStart(t, dwsCurrentHome(t), true) // settled by a first start; the start under test must leave config.json byte-identical

	list := dwsListProviders(t, fx, "")
	names := make([]string, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
		assert.NotEmpty(t, p.Revision, "instrument: the listed provider %s carries a revision", p.Name)
		assert.NotEqual(t, "absent", p.Revision, "instrument: %s is stored", p.Name)
	}
	assert.Equal(t, []string{"ollama", "vllm"}, names, "instrument: list_providers names the two stored providers, in stored order")
	absent := dwsListProviders(t, fx, "lmstudio")
	require.Len(t, absent, 1, "instrument: list_providers answers for a provider that is not stored")
	assert.Equal(t, "absent", absent[0].Revision, "instrument: a provider that is not stored has the revision absent (the listing can say no)")

	live := fx.st.rc.agentLoop.GetConfig()
	assert.Equal(t, 7, live.Tools.Web.DuckDuckGo.MaxResults, "instrument: the live config holds the stored duckduckgo.max_results")
	assert.Equal(t, 4, live.Tools.Web.Brave.MaxResults, "instrument: the live config holds the stored brave.max_results")
	assert.Equal(t, map[string]string{"ollama": dwsEndpointA, "vllm": dwsEndpointB}, dwsLiveEndpoints(live),
		"instrument: the live config holds both stored provider endpoints")
	assert.Contains(t, live.Tools.MCP.Servers, nsServer, "instrument: the live config knows the stored MCP server")
}

// Instrument: the barrier counts the system agent's call as a lock waiter on the
// config writer, counts nothing for the parked holder, and sees the call NOT
// answer while the holder is parked.
func dwsInstrumentWaiter(t *testing.T) {
	fx := dwsStart(t, dwsCurrentHome(t), true)
	pk := dwParkFirstWrite(t, fx.cfgPath)
	holder := pk.Track(dwGo(dwsDirect(fx.cfgPath, dwsSetPath(float64(8), "tools", "web", "brave", "max_results"))))
	dwWaitWriteParked(t, pk, holder, "the holder (a direct named change)")
	assert.Zero(t, dwLockWaiters(dwConfigFrame, dwsToolFrame), "instrument: nothing of the system agent is inside the config writer yet")
	assert.Zero(t, dwLockWaiters(dwConfigFrame),
		"instrument: the parked holder is inside the config writer but waits on a channel, so it is not counted as a waiter")

	tr := dwsStartTool(fx, pk, "set_config", map[string]any{"key": dwsMaxResultsKey, "value": float64(11)})
	dwWaitLockWaiter(t, "set_config", tr.run, tr.outcome, dwConfigFrame, dwsToolFrame)
	assert.Equal(t, 1, dwLockWaiters(dwConfigFrame, dwsToolFrame),
		"instrument: the system agent's call, and only it, is seen waiting on the config writer lock")
	assert.False(t, tr.run.finished(), "instrument: the tool has not answered while the holder is parked")
	assert.Len(t, pk.Writes(), 1, "instrument: one write reached the seam, the holder's")

	dwsFinish(t, pk, holder, tr.run, "the holder", "set_config")
	assert.Len(t, pk.Writes(), 2, "instrument: two writes of config.json in all")
}

// Instrument: the both-directions diff names a changed leaf, an absent leaf and an
// added leaf, honours skip paths, and finds nothing against itself. Rows (f) to
// (f4) rest on it ("no other key changed"), so it must be able to say so.
func dwsInstrumentDiff(t *testing.T) {
	before := map[string]any{
		"a": map[string]any{"b": float64(1), "c": float64(2)},
		"d": "gone",
		"e": "same",
	}
	after := map[string]any{
		"a": map[string]any{"b": float64(1), "c": float64(3), "n": "new"},
		"e": "same",
		"f": "added",
	}
	assert.Equal(t, []string{"a.c (was 2, now 3)", "a.n (added)", "d (absent now)", "f (added)"}, dwsDiff(before, after),
		"instrument: a changed leaf, an absent leaf and two added leaves are named")
	assert.Equal(t, []string{"a.c (was 2, now 3)", "a.n (added)"}, dwsDiff(before, after, "d", "f"),
		"instrument: a skipped path is not named")
	assert.Empty(t, dwsDiff(before, before), "instrument: a document differs from itself in nothing")
}

// ---------------------------------------------------------------------------
// Row (f): a stale live config, a newer value on disk, then configure_provider.

func dwsRowStaleLive(t *testing.T) {
	const why = "row 72 (f): configure_provider on a stale live config"
	h := upgradefix.SeedS110(t)
	h.Write(t, upgradefix.ConfigRel, dwsOldConfig(t))
	require.NotEmpty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)), "fixture: config.json is in the old shape")
	repair := dwsRemoveMount(t, h)
	fx := dwsStart(t, h, false) // a deferred start: it leaves the old bytes alone (the byte check inside proves it)

	// The premise is read from the file and from the live typed config, never from
	// the settings page. What the page answers while a file is deferred (Deny for
	// every skill without a value of its own, W-02) is the subject of test 70 rows
	// 14 and 15; U30 and U39 recorded it red there, the page answered Ask. This
	// row's subject is the write, and a second owner of that assertion would make
	// the row fail for a reason that is not its own (Q-F-PREMISE).
	deferred := dwReadDoc(t, fx.cfgPath)
	require.NotEmpty(t, upgradefix.OldConfigValues(deferred), "fixture (instrument): the deferred start left config.json in the old shape")
	oldSkill, _ := dwAt(deferred, "sandbox", "tool_policies", "Skill")
	require.Equal(t, "deny", oldSkill, "fixture (instrument): the file still holds the old global Skill deny")
	live := fx.st.rc.agentLoop.GetConfig()
	require.Equal(t, 7, live.Tools.Web.DuckDuckGo.MaxResults, "fixture (instrument): the live config holds the stored max_results")

	repair()
	require.NoError(t, dwsDirect(fx.cfgPath, dwsSetPath(float64(9), "tools", "web", "duckduckgo", "max_results"))(),
		"fixture: another writer saves a new value")
	storedBefore := dwReadDoc(t, fx.cfgPath)
	require.Equal(t, "9", dwsMaxResults(storedBefore), "fixture (instrument): the file holds the newer value")
	require.Empty(t, upgradefix.OldConfigValues(storedBefore), "fixture (instrument): the other writer's save converted the file")
	for _, key := range []string{"plan", "deep-research", nsProjectKey} {
		got, _ := dwAt(storedBefore, "sandbox", "skill_policies", key)
		require.Equal(t, "deny", got, "fixture (instrument): the converted file holds the old global Skill deny for %s (C-3, S-110)", key)
	}
	require.Equal(t, 7, fx.st.rc.agentLoop.GetConfig().Tools.Web.DuckDuckGo.MaxResults,
		"fixture (instrument): the live config is stale, it still holds the old value")

	revision := dwsProviderRevision(t, fx, "ollama")
	res := fx.tool("configure_provider").Execute(context.Background(),
		map[string]any{"name": "ollama", "api_base": dwsNewEndpointA, "expected_revision": revision})
	require.False(t, res.IsError, "%s: configure_provider answers: %s", why, res.ForLLM)

	after := dwReadDoc(t, fx.cfgPath)
	rowsBefore, rowsAfter := dwsProviders(t, storedBefore), dwsProviders(t, after)
	require.Len(t, rowsAfter, 2, "%s: both provider rows are stored", why)
	assert.Equal(t, dwsNewEndpointA, rowsAfter[0]["api_base"], "%s: the result holds A's change", why)
	assert.Empty(t, dwsDiff(rowsBefore[0], rowsAfter[0], "api_base"), "%s: every other member of A's row stays as stored", why)
	assert.Empty(t, dwsDiff(rowsBefore[1], rowsAfter[1]), "%s: B's row stays as stored", why)
	assert.Equal(t, "9", dwsMaxResults(after), "%s: the result holds the newer value another writer saved, not the stale live value", why)
	for _, key := range []string{"plan", "deep-research", nsProjectKey} {
		got, _ := dwAt(after, "sandbox", "skill_policies", key)
		assert.Equal(t, "deny", got, "%s: the result holds the converted skill value of %s", why, key)
	}
	assert.Empty(t, upgradefix.OldConfigValues(after), "%s: no old-shape value is back", why)
	trust, _ := dwAt(after, "sandbox", "skill_trust")
	assert.Equal(t, "ask", trust, "%s: the converted trust word stays", why)
	assert.Empty(t, dwsDiff(storedBefore, after, "providers"), "%s: no other key changed", why)

	liveAfter := fx.st.rc.agentLoop.GetConfig()
	assert.Equal(t, 9, liveAfter.Tools.Web.DuckDuckGo.MaxResults, "%s: line 435, the live config is the stored file's, it holds the newer value", why)
	assert.Equal(t, map[string]string{"ollama": dwsNewEndpointA, "vllm": dwsEndpointB}, dwsLiveEndpoints(liveAfter),
		"%s: the live config holds A's change and B as stored", why)
	perms := dwsSettings(t, fx.st.api)
	assert.Equal(t, map[string]string{"plan": "deny", "deep-research": "deny", nsProjectKey: "deny"},
		dwsGlobals(perms, "plan", "deep-research", nsProjectKey), "%s: the live config holds the converted skill values", why)
	assert.Equal(t, "allow", string(perms.Policies["Skill"]), "%s: the Skill tool itself is Allow", why)
	assert.Equal(t, "ask", string(perms.SkillTrust), "%s: trust is the converted Ask", why)
}

// ---------------------------------------------------------------------------
// Row (f1): configure_provider A while another writer changes B.

func dwsRowProviderRows(t *testing.T) {
	const why = "row 72 (f1): configure_provider A while another writer changes B"
	fx := dwsStart(t, dwsCurrentHome(t), true)
	revision := dwsProviderRevision(t, fx, "ollama") // read before anything is parked
	storedBytes := dwFileBytes(t, fx.cfgPath)
	storedBefore := dwDecode(t, storedBytes)
	rowsBefore := dwsProviders(t, storedBefore)

	pk := dwParkFirstWrite(t, fx.cfgPath)
	other := pk.Track(dwGo(dwsDirect(fx.cfgPath, dwsSetProviderMember(1, "api_base", dwsNewEndpointB))))
	dwWaitWriteParked(t, pk, other, "the other writer (a direct change of B's api_base)")
	tr := dwsStartTool(fx, pk, "configure_provider",
		map[string]any{"name": "ollama", "api_base": dwsNewEndpointA, "expected_revision": revision})
	dwWaitLockWaiter(t, "configure_provider for A", tr.run, tr.outcome, dwConfigFrame, dwsToolFrame)
	dwsHeldBack(t, fx, pk, storedBytes, tr.run, "the other writer", "configure_provider")
	dwsFinish(t, pk, other, tr.run, "the other writer", "configure_provider")

	writes := pk.Writes()
	require.Len(t, writes, 2, "%s: two replaces of config.json in all, the other writer's and the tool's", why)
	firstRows := dwsProviders(t, dwDecode(t, writes[0]))
	require.Equal(t, dwsNewEndpointB, firstRows[1]["api_base"], "instrument: the first write is the other writer's change of B")
	require.Equal(t, dwsEndpointA, firstRows[0]["api_base"], "instrument: the first write does not hold the tool's change")

	finalBytes := dwFileBytes(t, fx.cfgPath)
	assert.True(t, bytes.Equal(writes[1], finalBytes), "%s: the tool's write is the file that stays", why)
	final := dwDecode(t, finalBytes)
	rows := dwsProviders(t, final)
	require.Len(t, rows, 2, "%s: both provider rows are stored", why)
	assert.Equal(t, dwsNewEndpointA, rows[0]["api_base"], "%s: A's endpoint is the tool's", why)
	assert.Equal(t, dwsNewEndpointB, rows[1]["api_base"], "%s: B's endpoint is the other writer's change, read inside the lock and kept", why)
	assert.Equal(t, map[string]any{"kept": "x", "n": float64(1)}, rows[0]["dws_unknown_x"], "%s: A's unknown member x is kept", why)
	assert.Equal(t, []any{float64(1), float64(2), float64(3)}, rows[1]["dws_unknown_y"], "%s: B's unknown member y is kept", why)
	assert.Empty(t, dwsDiff(rowsBefore[0], rows[0], "api_base"), "%s: every other member of A's row stays as stored", why)
	assert.Empty(t, dwsDiff(rowsBefore[1], rows[1], "api_base"), "%s: every other member of B's row stays as stored", why)
	assert.Empty(t, dwsDiff(storedBefore, final, "providers"), "%s: no other key changed", why)

	assert.Equal(t, map[string]string{"ollama": dwsNewEndpointA, "vllm": dwsNewEndpointB}, dwsLiveEndpoints(fx.st.rc.agentLoop.GetConfig()),
		"%s: line 435, the live config is the stored file's, it holds both changes", why)
}

// ---------------------------------------------------------------------------
// Row (f2): remove_mcp_server S1 while the live config knows only S1 and the file also holds S2.

func dwsRowRemoveServer(t *testing.T) {
	const why = "row 72 (f2): remove_mcp_server S1 with S2 added on disk"
	fx := dwsStart(t, dwsCurrentHome(t), true)
	second := map[string]any{"enabled": true, "type": "stdio", "command": nsServerCommand, "dws_unknown_member": "kept"}
	require.NoError(t, dwsDirect(fx.cfgPath, dwsSetPath(second, "tools", "mcp", "servers", dwsSecondServer))(),
		"fixture: another writer adds a second MCP server on disk")
	storedBefore := dwReadDoc(t, fx.cfgPath)
	liveServers := fx.st.rc.agentLoop.GetConfig().Tools.MCP.Servers
	require.Contains(t, liveServers, nsServer, "fixture (instrument): the live config knows S1")
	require.NotContains(t, liveServers, dwsSecondServer, "fixture (instrument): the live config does not know S2, it is stale")

	revision := dwsServerRevision(t, fx, nsServer)
	res := fx.tool("remove_mcp_server").Execute(context.Background(),
		map[string]any{"name": nsServer, "confirm": true, "expected_revision": revision})
	require.False(t, res.IsError, "%s: remove_mcp_server answers: %s", why, res.ForLLM)

	after := dwReadDoc(t, fx.cfgPath)
	_, s1Stored := dwAt(after, "tools", "mcp", "servers", nsServer)
	assert.False(t, s1Stored, "%s: S1 is out of config.json", why)
	got, s2Stored := dwAt(after, "tools", "mcp", "servers", dwsSecondServer)
	if assert.True(t, s2Stored, "%s: S2, added by another writer, is kept", why) {
		assert.Equal(t, second, got, "%s: S2 is stored exactly as its writer saved it", why)
	}
	assert.Empty(t, dwsDiff(storedBefore, after, "tools.mcp.servers."+nsServer), "%s: only S1 was removed, no other key changed", why)

	servers := fx.st.rc.agentLoop.GetConfig().Tools.MCP.Servers
	assert.NotContains(t, servers, nsServer, "%s: the live config no longer has S1", why)
	assert.Contains(t, servers, dwsSecondServer, "%s: line 435, the live config is the stored file's, it holds S2", why)
}

// ---------------------------------------------------------------------------
// Row (f3): set_config of one web key while another writer sets another.

func dwsRowSetConfigBoth(t *testing.T) {
	const why = "row 72 (f3): set_config tools.web.x while another writer sets tools.web.y"
	fx := dwsStart(t, dwsCurrentHome(t), true)
	storedBytes := dwFileBytes(t, fx.cfgPath)
	storedBefore := dwDecode(t, storedBytes)

	pk := dwParkFirstWrite(t, fx.cfgPath)
	other := pk.Track(dwGo(dwsDirect(fx.cfgPath, dwsSetPath(float64(8), "tools", "web", "brave", "max_results"))))
	dwWaitWriteParked(t, pk, other, "the other writer (a direct change of "+dwsBraveKey+")")
	tr := dwsStartTool(fx, pk, "set_config", map[string]any{"key": dwsMaxResultsKey, "value": float64(11)})
	dwWaitLockWaiter(t, "set_config "+dwsMaxResultsKey, tr.run, tr.outcome, dwConfigFrame, dwsToolFrame)
	dwsHeldBack(t, fx, pk, storedBytes, tr.run, "the other writer", "set_config")
	dwsFinish(t, pk, other, tr.run, "the other writer", "set_config")

	writes := pk.Writes()
	require.Len(t, writes, 2, "%s: two replaces of config.json in all", why)
	first := dwDecode(t, writes[0])
	brave, _ := dwAt(first, "tools", "web", "brave", "max_results")
	require.Equal(t, float64(8), brave, "instrument: the first write is the other writer's change")
	require.Equal(t, "7", dwsMaxResults(first), "instrument: the first write does not hold the tool's change")

	finalBytes := dwFileBytes(t, fx.cfgPath)
	assert.True(t, bytes.Equal(writes[1], finalBytes), "%s: the tool's write is the file that stays", why)
	final := dwDecode(t, finalBytes)
	assert.Equal(t, "11", dwsMaxResults(final), "%s: the tool's change is stored", why)
	brave, _ = dwAt(final, "tools", "web", "brave", "max_results")
	assert.Equal(t, float64(8), brave, "%s: the other writer's change is kept: the tool read its document inside the lock", why)
	assert.Empty(t, dwsDiff(storedBefore, final, "tools.web.duckduckgo.max_results", "tools.web.brave.max_results"),
		"%s: no other key changed", why)

	live := fx.st.rc.agentLoop.GetConfig()
	assert.Equal(t, 11, live.Tools.Web.DuckDuckGo.MaxResults, "%s: the live config holds the tool's change", why)
	assert.Equal(t, 8, live.Tools.Web.Brave.MaxResults, "%s: line 435, the live config is the stored file's, it holds the other writer's change", why)
}

// ---------------------------------------------------------------------------
// Row (f4): the same key by both writers, in both orders; the later commit wins.

// dwsRaceCase is one pairing of the system agent's set_config of
// tools.web.duckduckgo.max_results = 11 with a direct writer's change of the
// same key.
type dwsRaceCase struct {
	name      string
	toolFirst bool                         // the tool is the parked writer, the direct writer waits
	direct    func(m map[string]any) error // the direct writer's own change
	first     string                       // the stored key as the FIRST recorded write holds it
	final     string                       // the stored key after both: the later commit's value
}

func dwsRowLaterCommitWins(t *testing.T) {
	setNine := dwsSetPath(float64(9), "tools", "web", "duckduckgo", "max_results")
	drop := dwsDeletePath("tools", "web", "duckduckgo", "max_results")
	for _, c := range []dwsRaceCase{
		{name: "set_by_both_direct_writer_first", direct: setNine, first: "9", final: "11"},
		{name: "set_by_both_tool_first", toolFirst: true, direct: setNine, first: "11", final: "9"},
		{name: "set_by_the_tool_deleted_by_the_other_direct_writer_first", direct: drop, first: "absent", final: "11"},
		{name: "set_by_the_tool_deleted_by_the_other_tool_first", toolFirst: true, direct: drop, first: "11", final: "absent"},
	} {
		t.Run(c.name, func(t *testing.T) { dwsRunRace(t, c) })
	}
}

func dwsRunRace(t *testing.T, c dwsRaceCase) {
	const why = "row 72 (f4): the later commit wins"
	fx := dwsStart(t, dwsCurrentHome(t), true)
	storedBytes := dwFileBytes(t, fx.cfgPath)
	storedBefore := dwDecode(t, storedBytes)
	toolArgs := map[string]any{"key": dwsMaxResultsKey, "value": float64(11)}

	pk := dwParkFirstWrite(t, fx.cfgPath)
	var tr *dwsToolRun
	var direct *dwRun
	directOutcome := func() string { return fmt.Sprintf("the direct writer ended with error %v", direct.err) }
	if c.toolFirst {
		tr = dwsStartTool(fx, pk, "set_config", toolArgs)
		dwWaitWriteParked(t, pk, tr.run, "set_config (the first writer)")
		direct = pk.Track(dwGo(dwsDirect(fx.cfgPath, c.direct)))
		dwWaitLockWaiter(t, "the direct writer", direct, directOutcome, dwConfigFrame)
		dwsHeldBack(t, fx, pk, storedBytes, direct, "set_config", "the direct writer")
	} else {
		direct = pk.Track(dwGo(dwsDirect(fx.cfgPath, c.direct)))
		dwWaitWriteParked(t, pk, direct, "the direct writer (the first writer)")
		tr = dwsStartTool(fx, pk, "set_config", toolArgs)
		dwWaitLockWaiter(t, "set_config", tr.run, tr.outcome, dwConfigFrame, dwsToolFrame)
		dwsHeldBack(t, fx, pk, storedBytes, tr.run, "the direct writer", "set_config")
	}
	dwsFinish(t, pk, direct, tr.run, "the direct writer", "set_config")

	// The commit order is the order of the writes at the seam, never the order of the answers.
	writes := pk.Writes()
	require.Len(t, writes, 2, "%s: two replaces of config.json in all", why)
	assert.Equal(t, c.first, dwsMaxResults(dwDecode(t, writes[0])),
		"instrument: the first commit holds the first writer's own change")
	finalBytes := dwFileBytes(t, fx.cfgPath)
	assert.True(t, bytes.Equal(writes[1], finalBytes), "%s: the last commit's write is the file that stays", why)
	final := dwDecode(t, finalBytes)
	assert.Equal(t, c.final, dwsMaxResults(final), "%s: the stored key is the later commit's value", why)
	assert.Empty(t, dwsDiff(storedBefore, final, dwsMaxResultsKey), "%s: no other key changed", why)
}
