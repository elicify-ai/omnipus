package gateway

import (
	"bytes"
	"context"
	"errors"
	"runtime/debug"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// Test 72, group G1: what the live config holds after a system-agent save that
// was REFUSED, or that changed nothing, while the stored file held newer values
// than the live config (items (j) and (s) of the row). Spec: NM-01 (the one-writer
// rule) and above all "System-agent saves are named operations" with its
// "Rejection and publication", "Lock order" and "Commit point" paragraphs.
//
// The row runs on current-shape files only: the spec says "withdrew the conversion
// writers of revisions 1 to 13" (founder Q39 A). Item (i) of the row, a refusal by
// the old-value check of a deferred file, went with them: the spec's words for
// (h) and (i) are "they needed a deferred file or the Q-UPG1 refusal".
//
// What the "Rejection and publication" paragraph says, word for word:
//   - "Every result of UpdateConfigFile carries in ConfigWrite.Bytes the stored
//     document as it is after the call (written, unchanged, or untouched because
//     refused)."
//   - "Live state therefore equals the stored file even when the file already held
//     newer unrelated values."
//   - "Refused (an operation's own check or the set_config unshown-fields refusal)
//     or not saved: the callback returns the error and mutateConfigLocked discards
//     the clone, so nothing of the rejected change is published."
//   - "The runtime-only state carried over is the live config's at that moment,
//     read by SwapWrittenConfig under the loop lock it re-acquires, never the
//     rejected clone's (another writer may have changed the agent roster
//     meanwhile)."
//   - "It never calls the normal reload (pkg/gateway/gateway_reload.go::handleConfigReload,
//     which takes configMu) while configMu is held"
//
// The two items, word for word (the row's text in the test table):
//   - (j) "a no-op save whose stored document holds newer unrelated values: live
//     state equals the stored file afterwards, not the caller's clone"
//   - (s) "a rejection by an operation's own check while another writer added an
//     agent: the installed view keeps the live roster, not the rejected clone's"
//
// The tools are the gateway's own (dwsStart: the real start of a data folder and
// the registry wireSystemTools builds on it), except in row (s), see below.
// Nothing is mocked.
//
// How the rows read, and what each cannot do:
//   - The reload is a tripwire, not a mock of behaviour. The gateway's normal
//     reload takes configMu, which the system agent's shared-resource writes hold
//     for the whole write; a reload called under it would wait for itself. The
//     start of this group puts a function in the two places a reload starts from
//     (the gateway's reload trigger the tools capture when they are wired, and
//     the agent loop's reload function) that tries configMu with TryLock: held
//     means the call is recorded as made under the lock and answered with an error
//     at once, so a mutation fails with a message and not after a ten-second
//     deadline. The assertion is the last sentence quoted above: the count of
//     calls made under the lock is zero. Today the operations of these rows
//     reconcile or install the stored view and never reload, so the tripwire
//     counts nothing there; its proof of failability is the instrument rows (it
//     sees a call under the lock, and a real configure_provider reaches it
//     outside the lock) and the mutation list below.
//   - (j) needs a save that changes nothing. set_config with the value that is
//     already stored is the call used, and the file's write seam is a recorder
//     (the first write is released at once) so that the absence of a write is
//     observed and not inferred from a flag. That an equal value leaves the document equal is a
//     premise the row observes (no write, bytes identical); the spec says only
//     that a no-op save installs the stored view. (j2) is the same with
//     configure_provider.
//   - (s) cannot be reached by a real concurrent writer. mutateConfigLocked holds
//     the agent loop's lock for the whole callback, so no roster writer runs
//     between the clone and its return; the one window is between the first
//     MutateConfig returning the refusal and the install. The row therefore
//     builds the operation's dependencies by hand (the same fields the gateway
//     wires: config.UpdateConfigFile as the writer, lockConfigWrites as the outer
//     lock, the agent loop's GetConfig, the reload trigger) and interposes on
//     Deps.MutateConfig: right after the first call returned the refusal, a
//     roster writer that takes only the loop's lock (the loop's own MutateConfig,
//     as the fast agent upsert does) adds an agent. The refusal is the operation's
//     own check: remove_mcp_server names a server that is not stored, with the
//     revision token of an entry that does not exist, so the revision check
//     passes and the operation's own not-found check refuses inside the callback.
//     The spec gives no text for the refusal and the row asserts none; that the
//     refusal came from inside the callback is observed by the interposer, which
//     acts only after the first MutateConfig call returned an error. The row is
//     sensitive to an install that carries the rejected clone's roster (the new
//     agent is missing), and, with the stale live values, to no install at all.
//     It is an interposed row: a real writer cannot be forced into the window. The
//     interposer acts after the first callback returned and does not depend on how
//     the install is done afterwards (spec: AgentLoop.SwapWrittenConfig; the code
//     today installs through a second MutateConfig, the code's own doc comment
//     says so).
//
// Not in this group: (g) is group G2.
//
// Mutations for CHECK (listed, not run by the author):
//  1. WithConfigOperation installs the stored view inside the callback and then
//     returns the error, so mutateConfigLocked discards it: (s) red (the live
//     config keeps the stale values);
//  2. a save that changed nothing returns without installing the stored view:
//     (j) and (j2) red;
//  3. an install that carries the rejected clone's roster: (s) red;
//  4. a normal reload called while configMu is held (the real one deadlocks, the
//     tripwire counts it): (j), (j2) or (s) red, by the path the reload is put on
//     (the hand-built dependencies of (s) carry the tripwire as the reload
//     function, as the gateway's wiring does);
//  5. a refused call hands back the document the operation edited in memory
//     instead of the stored one: the instrument row of the refusal's bytes red.
//
// Expected GREEN on arrival (the named operations exist): a conformance guard,
// not a RED test. Its proof of failability is the instrument rows and the
// mutation list above.

const (
	dwzFirstAgent = "dwz-first-agent"
	dwzLateAgent  = "dwz-late-agent"

	// dwzMissingServer is a server name that neither config.json nor the live
	// config holds: remove_mcp_server for it is refused by the operation's own check.
	dwzMissingServer = "dwz-not-stored-server"
)

func dwzSystemAgentGroup(t *testing.T) {
	t.Run("instrument_the_tripwire_sees_a_reload_with_and_without_configMu_held", dwzInstrumentTripwire)
	t.Run("instrument_a_real_configure_provider_reaches_the_tripwire_outside_configMu", dwzInstrumentReloadReachesTools)
	t.Run("instrument_a_refused_call_carries_the_stored_bytes", dwzInstrumentRefusal)
	t.Run("instrument_the_recorder_sees_a_write_and_parks_nothing", dwzInstrumentRecorder)
	t.Run("j_a_no_op_set_config_installs_the_stored_view", dwzRowNoOpSetConfig)
	t.Run("j2_a_no_op_configure_provider_installs_the_stored_view", dwzRowNoOpProvider)
	t.Run("s_a_rejection_while_another_writer_added_an_agent_keeps_the_live_roster", dwzRowRosterWindow)
}

// ---------------------------------------------------------------------------
// The reload tripwire.

// dwzReloadTripwire stands in for the gateway's normal reload, which takes
// restAPI.configMu. It never reloads anything.
type dwzReloadTripwire struct {
	api           *restAPI
	calls         atomic.Int32 // every call
	underConfigMu atomic.Int32 // the calls that found configMu held
}

func (tw *dwzReloadTripwire) reload() error {
	tw.calls.Add(1)
	if !tw.api.configMu.TryLock() {
		tw.underConfigMu.Add(1)
		return errors.New("tripwire: the reload was called while restAPI.configMu was held; " +
			"the gateway's normal reload takes configMu and would wait for it forever")
	}
	tw.api.configMu.Unlock()
	return nil
}

// dwzStart is dwsStart with the tripwire installed as the reload function of both
// places a reload starts from, before the system tools are wired: the tools
// capture the gateway's reload trigger when they are wired.
func dwzStart(t *testing.T, h *upgradefix.Home, settle bool) (*dwsFixture, *dwzReloadTripwire) {
	t.Helper()
	tw := &dwzReloadTripwire{}
	fx := dwsStartWith(t, h, settle, func(st *nsStart) {
		tw.api = st.api
		st.rc.reloadTrigger = tw.reload
		st.rc.agentLoop.SetReloadFunc(tw.reload)
	})
	return fx, tw
}

// ---------------------------------------------------------------------------
// Fixtures.

// dwzSecondServerEntry is a server another writer adds to config.json.
func dwzSecondServerEntry() map[string]any {
	return map[string]any{"enabled": true, "type": "stdio", "command": nsServerCommand, "dws_unknown_member": "kept"}
}

// dwzAll composes several changes of one writer into the one change of a single
// config.UpdateConfigFile call.
func dwzAll(changes ...func(m map[string]any) error) func(m map[string]any) error {
	return func(m map[string]any) error {
		for _, change := range changes {
			if err := change(m); err != nil {
				return err
			}
		}
		return nil
	}
}

// dwzNewerValues is what another writer saves on disk: three values the system
// agent's calls of this group do not touch (brave.max_results, the api_base of
// provider B, a second MCP server). The live config does not hold them.
func dwzNewerValues() func(m map[string]any) error {
	return dwzAll(
		dwsSetPath(float64(8), "tools", "web", "brave", "max_results"),
		dwsSetProviderMember(1, "api_base", dwsNewEndpointB),
		dwsSetPath(dwzSecondServerEntry(), "tools", "mcp", "servers", dwsSecondServer),
	)
}

// dwzRequireLiveIsStale asserts the premise of the no-op and roster rows: the live
// config still holds the values from before another writer saved.
func dwzRequireLiveIsStale(t *testing.T, cfg *config.Config, wantA string) {
	t.Helper()
	require.Equal(t, 4, cfg.Tools.Web.Brave.MaxResults, "fixture (instrument): the live config is stale, it holds the old brave.max_results")
	require.Equal(t, map[string]string{"ollama": wantA, "vllm": dwsEndpointB}, dwsLiveEndpoints(cfg),
		"fixture (instrument): the live config is stale, it holds the old provider endpoints")
	require.NotContains(t, cfg.Tools.MCP.Servers, dwsSecondServer,
		"fixture (instrument): the live config is stale, it does not know the second server")
}

// dwzRequireLiveHoldsNewerValues is "live state equals the stored file", read on
// the three values dwzNewerValues saved.
func dwzRequireLiveHoldsNewerValues(t *testing.T, cfg *config.Config, wantA, why string) {
	t.Helper()
	assert.Equal(t, 8, cfg.Tools.Web.Brave.MaxResults, "%s: the live config holds the other writer's brave.max_results, not the stale value", why)
	assert.Equal(t, map[string]string{"ollama": wantA, "vllm": dwsNewEndpointB}, dwsLiveEndpoints(cfg),
		"%s: the live config holds the other writer's change of provider B", why)
	assert.Contains(t, cfg.Tools.MCP.Servers, dwsSecondServer, "%s: the live config holds the server the other writer added", why)
}

// dwzRoster is the id of every agent of the live roster, in order.
func dwzRoster(cfg *config.Config) []string {
	ids := make([]string, 0, len(cfg.Agents.List))
	for _, a := range cfg.Agents.List {
		ids = append(ids, a.ID)
	}
	return ids
}

// dwzExecute runs a tool on the test goroutine. A panic inside it is this row's
// failure, with its stack, and does not end the package's run.
func dwzExecute(t *testing.T, tool tools.Tool, args map[string]any) *tools.ToolResult {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			require.FailNowf(t, "tool panicked", "%s panicked: %v\n%s", tool.Name(), r, debug.Stack())
		}
	}()
	return tool.Execute(context.Background(), args)
}

// dwzCut shortens a tool answer for a log line.
func dwzCut(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// ---------------------------------------------------------------------------
// Instrument rows.

// Instrument: the tripwire counts a call, counts a call made while configMu is
// held as a call under the lock and answers it with an error at once, and both
// places a reload starts from carry it.
func dwzInstrumentTripwire(t *testing.T) {
	fx, tw := dwzStart(t, dwsCurrentHome(t), true)
	require.NoError(t, tw.reload(), "instrument: a reload while configMu is free is answered")
	assert.Equal(t, int32(1), tw.calls.Load(), "instrument: the call is counted")
	assert.Zero(t, tw.underConfigMu.Load(), "instrument: a call with configMu free is not a call under the lock")

	fx.st.api.configMu.Lock()
	err := tw.reload()
	fx.st.api.configMu.Unlock()
	require.Error(t, err, "instrument: a reload while configMu is held is refused at once, never waited for")
	assert.Equal(t, int32(2), tw.calls.Load(), "instrument: the second call is counted")
	assert.Equal(t, int32(1), tw.underConfigMu.Load(), "instrument: the call made with configMu held is counted as a call under the lock")

	require.NoError(t, fx.st.rc.reloadTrigger(), "instrument: the gateway's reload trigger is the tripwire")
	require.NoError(t, fx.st.rc.agentLoop.TriggerReload(), "instrument: the agent loop's reload function is the tripwire")
	assert.Equal(t, int32(4), tw.calls.Load(), "instrument: both places a reload starts from reached the tripwire")
	assert.Equal(t, int32(1), tw.underConfigMu.Load(), "instrument: the calls made with configMu free are not counted as calls under the lock")
}

// Instrument: the reload function the system tools captured when they were wired
// is the tripwire. A real configure_provider reloads after its save; it does so
// after it released configMu, which is the spec's rule on its own tool.
func dwzInstrumentReloadReachesTools(t *testing.T) {
	fx, tw := dwzStart(t, dwsCurrentHome(t), true)
	revision := dwsProviderRevision(t, fx, "ollama")
	res := dwzExecute(t, fx.tool("configure_provider"),
		map[string]any{"name": "ollama", "api_base": dwsNewEndpointA, "expected_revision": revision})
	require.False(t, res.IsError, "instrument: configure_provider answers: %s", res.ForLLM)
	t.Logf("configure_provider answered: %s", dwzCut(res.ForLLM, 400))
	assert.Equal(t, int32(1), tw.calls.Load(),
		"instrument: the reload function the tools captured at wiring time is the tripwire, and a save of configure_provider reloads once")
	assert.Zero(t, tw.underConfigMu.Load(),
		"instrument: the gateway's normal reload takes configMu, so configure_provider can only call it after its save released configMu; "+
			"the tripwire found configMu held")
}

// errDwzRefused is the refusal the instrument row's change returns, standing for
// an operation's own check.
var errDwzRefused = errors.New("dwz: an operation's own check refused the change")

// Instrument: a refused call of the config writer hands back the stored document
// untouched ("untouched because refused"), which is what the system tools install
// afterwards. The change edits the document it was given before it refuses, so an
// edited document handed back instead of the stored one is seen.
func dwzInstrumentRefusal(t *testing.T) {
	fx := dwsStart(t, dwsCurrentHome(t), true)
	stored := dwFileBytes(t, fx.cfgPath)
	res, err := config.UpdateConfigFile(fx.cfgPath, func(m map[string]any) error {
		if err := dwsDeletePath("tools", "mcp", "servers", nsServer)(m); err != nil {
			return err
		}
		return errDwzRefused
	})
	require.ErrorIs(t, err, errDwzRefused, "instrument: the change's own refusal comes back from the writer; the call returned %v", err)
	assert.False(t, res.Committed, "instrument: a refused call commits nothing")
	assert.True(t, bytes.Equal(stored, res.Bytes),
		"a refused call carries in ConfigWrite.Bytes the stored document, untouched (got %d bytes, stored %d)", len(res.Bytes), len(stored))
	assert.True(t, bytes.Equal(stored, dwFileBytes(t, fx.cfgPath)), "instrument: the refused call replaced nothing")
}

// Instrument: the write seam used as a recorder sees the write of a real change
// and parks nothing.
func dwzInstrumentRecorder(t *testing.T) {
	fx := dwsStart(t, dwsCurrentHome(t), true)
	before := dwFileBytes(t, fx.cfgPath)
	pk := dwParkFirstWrite(t, fx.cfgPath)
	pk.Release() // a recorder from here on: the first write passes straight through
	res := dwxSet(t, fx, dwsMaxResultsKey, float64(11))
	require.False(t, res.IsError, "instrument: set_config answers: %s", res.ForLLM)
	require.Len(t, pk.Writes(), 1, "instrument: the recorder sees the one write of a real change, and it was not parked")
	after := dwFileBytes(t, fx.cfgPath)
	assert.False(t, bytes.Equal(before, after), "instrument: the change reached config.json")
	assert.True(t, bytes.Equal(pk.Writes()[0], after), "instrument: the recorded bytes are the file")
}

// ---------------------------------------------------------------------------
// Row (j): a save that changes nothing, on a stale live config.

func dwzRowNoOpSetConfig(t *testing.T) {
	const why = "row 72 (j): a no-op set_config on a stale live config"
	fx, tw := dwzStart(t, dwsCurrentHome(t), true)
	require.NoError(t, dwsDirect(fx.cfgPath, dwzNewerValues())(), "fixture: another writer saves newer unrelated values")
	stored := dwFileBytes(t, fx.cfgPath)
	dwzRequireLiveIsStale(t, fx.st.rc.agentLoop.GetConfig(), dwsEndpointA)

	pk := dwParkFirstWrite(t, fx.cfgPath)
	pk.Release()                                       // a recorder from here on: any write of the call is seen
	res := dwxSet(t, fx, dwsMaxResultsKey, float64(7)) // 7 is the stored value: the call changes nothing
	require.False(t, res.IsError, "%s: the call is a save that changes nothing and it is not refused; %s", why, dwxAnswered(res))

	assert.Empty(t, pk.Writes(), "%s: a save that changes nothing writes nothing (the premise of the row, observed at the write seam)", why)
	assert.True(t, bytes.Equal(stored, dwFileBytes(t, fx.cfgPath)), "%s: config.json is byte-identical to before the call", why)
	live := fx.st.rc.agentLoop.GetConfig()
	assert.Equal(t, 7, live.Tools.Web.DuckDuckGo.MaxResults, "%s: the key of the call holds its stored value", why)
	dwzRequireLiveHoldsNewerValues(t, live, dwsEndpointA, why+" (the stored view is installed, not the caller's clone)")
	assert.Contains(t, live.Tools.MCP.Servers, nsServer, "%s: the stored server is still known", why)
	assert.Zero(t, tw.underConfigMu.Load(), "%s: no normal reload ran while configMu was held", why)
}

// Row (j2): the same with configure_provider, whose save carries a BeforeRename
// step (the "Commit point" paragraph: a document that needed no write is
// committed once that step has completed). Provider A is stored at the endpoint
// the call gives, so the rows are equal after the call; the other writer changed
// provider B only, so A's revision token stays the same.
func dwzRowNoOpProvider(t *testing.T) {
	const why = "row 72 (j): a no-op configure_provider on a stale live config"
	h := dwxHome(t, func(doc map[string]any) {
		rows, _ := doc["providers"].([]any)
		require.NotEmpty(t, rows, "fixture: the current-shape config stores providers")
		row, _ := rows[0].(map[string]any)
		require.NotNil(t, row, "fixture: provider A's row is an object")
		row["api_base"] = dwsNewEndpointA
	})
	fx, tw := dwzStart(t, h, true)
	revision := dwsProviderRevision(t, fx, "ollama") // read before the other writer saves
	require.NoError(t, dwsDirect(fx.cfgPath, dwzNewerValues())(), "fixture: another writer saves newer unrelated values")
	stored := dwFileBytes(t, fx.cfgPath)
	dwzRequireLiveIsStale(t, fx.st.rc.agentLoop.GetConfig(), dwsNewEndpointA)

	pk := dwParkFirstWrite(t, fx.cfgPath)
	pk.Release() // a recorder from here on
	res := dwzExecute(t, fx.tool("configure_provider"),
		map[string]any{"name": "ollama", "api_base": dwsNewEndpointA, "expected_revision": revision})
	t.Logf("configure_provider answered: %s", dwzCut(res.ForLLM, 400))
	require.False(t, res.IsError, "%s: the call is a save that changes nothing and it is not refused; %s", why, res.ForLLM)

	assert.Empty(t, pk.Writes(), "%s: a save that changes nothing writes nothing", why)
	assert.True(t, bytes.Equal(stored, dwFileBytes(t, fx.cfgPath)), "%s: config.json is byte-identical to before the call", why)
	live := fx.st.rc.agentLoop.GetConfig()
	dwzRequireLiveHoldsNewerValues(t, live, dwsNewEndpointA, why+" (the stored view is installed, not the caller's clone)")
	assert.Zero(t, tw.underConfigMu.Load(), "%s: no normal reload ran while configMu was held", why)
}

// ---------------------------------------------------------------------------
// Row (s): a rejection while another writer added an agent.

// dwzLoop is what the interposer needs of the agent loop.
type dwzLoop interface {
	GetConfig() *config.Config
	MutateConfig(fn func(*config.Config) error) error
}

// dwzInterposer wraps Deps.MutateConfig. Right after the first call returned a
// refusal, another writer adds an agent through the loop's own writer, which takes
// the loop's lock and not configMu (the tool holds configMu).
type dwzInterposer struct {
	loop      dwzLoop
	calls     atomic.Int32
	injected  atomic.Int32
	injectErr error
	roster    []string // the live roster right after the other writer's change
}

func (ip *dwzInterposer) mutate(fn func(*config.Config) error) error {
	n := ip.calls.Add(1)
	err := ip.loop.MutateConfig(fn)
	if n == 1 && err != nil {
		ip.injectErr = ip.loop.MutateConfig(func(c *config.Config) error {
			c.Agents.List = append(c.Agents.List, config.AgentConfig{ID: dwzLateAgent, Name: "Late agent"})
			return nil
		})
		ip.roster = dwzRoster(ip.loop.GetConfig())
		ip.injected.Add(1)
	}
	return err
}

func dwzRowRosterWindow(t *testing.T) {
	const why = "row 72 (s): a rejection by an operation's own check while another writer added an agent"
	fx, tw := dwzStart(t, dwsCurrentHome(t), true)
	rc := fx.st.rc
	loop := rc.agentLoop
	require.NoError(t, loop.MutateConfig(func(c *config.Config) error {
		c.Agents.List = append(c.Agents.List, config.AgentConfig{ID: dwzFirstAgent, Name: "First agent"})
		return nil
	}), "fixture: the live roster holds an agent of this row")
	rosterBefore := dwzRoster(loop.GetConfig())
	require.Contains(t, rosterBefore, dwzFirstAgent, "fixture (instrument): the roster holds the row's agent")
	require.NotContains(t, rosterBefore, dwzLateAgent, "fixture (instrument): the late agent is not there yet")

	require.NoError(t, dwsDirect(fx.cfgPath, dwzNewerValues())(), "fixture: another writer saves newer unrelated values")
	stored := dwFileBytes(t, fx.cfgPath)
	dwzRequireLiveIsStale(t, loop.GetConfig(), dwsEndpointA)
	_, storedServer := dwAt(dwDecode(t, stored), "tools", "mcp", "servers", dwzMissingServer)
	require.False(t, storedServer, "fixture (instrument): config.json does not store the server the call names, so the operation's own check refuses it")
	require.NotContains(t, loop.GetConfig().Tools.MCP.Servers, dwzMissingServer,
		"fixture (instrument): the live config does not know the server the call names either")

	ip := &dwzInterposer{loop: loop}
	deps := &systools.Deps{
		Home:         rc.homePath,
		ConfigPath:   rc.configPath,
		GetCfg:       loop.GetConfig,
		MutateConfig: ip.mutate,
		UpdateConfigLocked: func(change func(m map[string]any) error, opts ...config.UpdateOption) (config.ConfigWrite, error) {
			return config.UpdateConfigFile(rc.configPath, change, opts...)
		},
		LockConfigWrites: func() func() { return lockConfigWrites(rc.runningServices) },
		ReloadFunc:       rc.reloadTrigger,
	}
	res := dwzExecute(t, systools.NewMCPRemoveTool(deps),
		map[string]any{"name": dwzMissingServer, "confirm": true, "expected_revision": config.RevisionAbsent})
	t.Logf("remove_mcp_server answered: %s", dwzCut(res.ForLLM, 400))

	require.Equal(t, int32(1), ip.injected.Load(),
		"instrument: the window was entered once, another writer added an agent after the operation's callback returned its refusal")
	require.NoError(t, ip.injectErr, "instrument: the other writer's roster change completed")
	require.Contains(t, ip.roster, dwzLateAgent, "instrument: the late agent was in the live roster before the stored view was installed")
	require.True(t, res.IsError, "%s: the removal is refused; it answered %s", why, res.ForLLM)
	assert.True(t, bytes.Equal(stored, dwFileBytes(t, fx.cfgPath)), "%s: the refused call replaced nothing", why)

	live := loop.GetConfig()
	want := append(append([]string(nil), rosterBefore...), dwzLateAgent)
	assert.Equal(t, want, dwzRoster(live),
		"%s: the installed view keeps the live roster, the agent the other writer added included, not the rejected clone's", why)
	dwzRequireLiveHoldsNewerValues(t, live, dwsEndpointA, why+" (the stored view is installed)")
	assert.Contains(t, live.Tools.MCP.Servers, nsServer, "%s: the stored view still lists the stored server", why)
	assert.Zero(t, tw.underConfigMu.Load(), "%s: no normal reload ran while configMu was held", why)
}
