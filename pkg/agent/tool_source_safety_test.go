package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/media/mediatest"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A panic in Start is recovered in the source's goroutine: the process keeps
// running and refresh still works.
func TestToolSource_PanicInStartIsRecovered(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_a"}
	source := newFakeToolSource(tool)
	source.setPanic("Start")
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	al.startToolSource(context.Background())
	select {
	case <-source.done:
	case <-time.After(10 * time.Second):
		t.Fatal("Start did not run")
	}
	al.refreshToolSource()
	requireToolSourceTool(t, al, tool)
}

// A panic in Tools skips that refresh: the registries keep what they held,
// and a reload and a single-agent rebuild still complete.
func TestToolSource_PanicInToolsSkipsTheRefresh(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_a"}
	source := newFakeToolSource(tool)
	setToolSourceForTest(t, source)
	al, provider := newToolSourceTestLoop(t)
	al.refreshToolSource()
	requireToolSourceTool(t, al, tool)
	source.setPanic("Tools")
	require.NotPanics(t, al.refreshToolSource)
	requireToolSourceTool(t, al, tool)
	require.NotPanics(t, func() {
		require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, cloneCfg(t, al.GetConfig())))
	})
	_, err := al.UpsertAgentFast(cloneCfg(t, al.GetConfig()), testDefaultAgentID)
	require.NoError(t, err)
}

func TestToolSourceAssignableIDs(t *testing.T) {
	setToolSourceForTest(t, nil)
	require.False(t, ToolSourceRegistered())
	require.Nil(t, ToolSourceAssignableIDs(), "no source, no ids")

	source := newFakeToolSource()
	source.ids = []string{"src_one", "src_two"}
	setToolSourceForTest(t, source)
	require.True(t, ToolSourceRegistered())
	require.Equal(t, []string{"src_one", "src_two"}, ToolSourceAssignableIDs())

	source.setPanic("AssignableIDs")
	require.NotPanics(t, func() { require.Nil(t, ToolSourceAssignableIDs()) })
}

func TestToolSource_PanicTypesLoggedWithoutValues(t *testing.T) {
	badSetter := &setterPanicsTool{toolSourceTestTool{name: "ext_setter"}}
	source := newFakeToolSource(&panicNameTool{}, badSetter)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoopSingleAgent(t)
	regs := toolSourceRegistries(t, al)
	regs[testDefaultAgentID].SetMediaStore(media.NewFileMediaStore())

	logPath := filepath.Join(t.TempDir(), "source.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	source.setPanic("AssignableIDs")
	ToolSourceAssignableIDs()
	source.setPanic("Tools")
	al.refreshToolSource()
	source.setPanic("")
	al.refreshToolSource()
	source.setPanic("Start")
	synctest.Test(t, func(t *testing.T) {
		al.startToolSource(t.Context())
	})

	cases := map[string]string{
		"Tool source panicked in AssignableIDs; no ids assignable":  "fake source: AssignableIDs",
		"Tool source panicked in Tools; refresh skipped":            "fake source: Tools",
		"Tool source tool panicked in Name; skipped":                "source tool: Name",
		"Tool source tool panicked while being registered; skipped": "source tool: SetMediaStore",
		"Tool source panicked in Start; it no longer refreshes":     "fake source: Start",
	}
	for message, value := range cases {
		require.Equal(t, 1, countLogLines(t, logPath, message, `"panic_type":"string"`), message)
		require.Zero(t, countLogLines(t, logPath, value), "panic value reached the log")
	}
}

// countLogLines counts the lines of a log file that contain every part.
func countLogLines(t *testing.T, path string, parts ...string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	n := 0
	for _, line := range strings.Split(string(raw), "\n") {
		all := true
		for _, part := range parts {
			all = all && strings.Contains(line, part)
		}
		if all {
			n++
		}
	}
	return n
}

// A refused name is remembered while the source lists it: it is not registered
// on any agent, it is logged once over several refreshes, and nothing is asked
// to register it again. A name the source drops is forgotten.
func TestToolSource_RefusesBuiltinAndReservedNames(t *testing.T) {
	// The counts below read WARN lines, so the level is pinned for this test.
	previous := logger.GetLevel()
	logger.SetLevel(logger.WARN)
	t.Cleanup(func() { logger.SetLevel(previous) })
	refreshThrice := func(t *testing.T, al *AgentLoop, names []string, ok tools.Tool) string {
		t.Helper()
		logPath := filepath.Join(t.TempDir(), "refused.log")
		require.NoError(t, logger.EnableFileLogging(logPath))
		t.Cleanup(logger.DisableFileLogging)
		for range 3 {
			al.refreshToolSource()
			for id, reg := range toolSourceRegistries(t, al) {
				for _, name := range names {
					_, held := reg.GetIncludingHidden(name)
					require.False(t, held, "agent %s must not register the refused name %s", id, name)
				}
			}
			requireToolSourceTool(t, al, ok)
			for _, name := range names {
				require.Contains(t, al.toolSrc.refused, name)
			}
		}
		logger.DisableFileLogging()
		for _, name := range names {
			require.Equal(t, 1, countLogLines(t, logPath, "Tool source tool refused", name),
				"%s must be logged as refused once over three refreshes", name)
		}
		return logPath
	}

	t.Run("reserved name, refused by RegisterMCP", func(t *testing.T) {
		reserved := &toolSourceTestTool{name: "system.ext_reserved"}
		ok := &toolSourceTestTool{name: "ext_fine"}
		source := newFakeToolSource(reserved, ok)
		setToolSourceForTest(t, source)
		al, _ := newToolSourceTestLoop(t)
		logPath := refreshThrice(t, al, []string{reserved.Name()}, ok)
		require.Equal(t, 1, countLogLines(t, logPath, "MCP tool registration rejected", reserved.Name()),
			"RegisterMCP must be asked about a reserved name only once")

		source.setTools(ok)
		al.refreshToolSource()
		require.Empty(t, al.toolSrc.refused, "a name the source no longer lists is forgotten")
	})

	t.Run("builtin name, refused by the central builtin catalog", func(t *testing.T) {
		builtins := tools.NewBuiltinRegistry()
		require.NoError(t, builtins.RegisterBuiltin(&toolSourceTestTool{name: "ext_builtin_only"}))
		takeover := &toolSourceTestTool{name: "ext_builtin_only"}
		reserved := &toolSourceTestTool{name: "system.ext_reserved"}
		ok := &toolSourceTestTool{name: "ext_fine"}
		source := newFakeToolSource(takeover, reserved, ok)
		setToolSourceForTest(t, source)
		al, _ := newToolSourceTestLoop(t)
		al.SetCentralMCPRegistries(nil, builtins)
		logPath := refreshThrice(t, al, []string{takeover.Name(), reserved.Name()}, ok)
		require.Zero(t, countLogLines(t, logPath, "MCP tool registration rejected", takeover.Name()),
			"a builtin name is refused before RegisterMCP is asked")
	})
}

// A name the source already holds that becomes refused later (the builtin
// catalog is wired after the first refresh) is withdrawn, not left behind.
func TestToolSource_NameRefusedLaterIsWithdrawn(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_later_builtin"}
	source := newFakeToolSource(tool)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	al.refreshToolSource()
	requireToolSourceTool(t, al, tool)

	builtins := tools.NewBuiltinRegistry()
	require.NoError(t, builtins.RegisterBuiltin(&toolSourceTestTool{name: tool.Name()}))
	al.SetCentralMCPRegistries(nil, builtins)
	al.refreshToolSource()
	for id, reg := range toolSourceRegistries(t, al) {
		_, held := reg.GetIncludingHidden(tool.Name())
		require.False(t, held, "agent %s still holds a tool whose name is now refused", id)
	}
}

// waitOrFail waits for wg, failing the test when it takes longer than a
// deadlock would plausibly allow.
func waitOrFail(t *testing.T, wg *sync.WaitGroup, what string) {
	t.Helper()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s did not finish: deadlock?", what)
	}
}

// Tools runs outside the MCP registration lock: a source whose Tools blocks
// holds up only its refresh, never Close, and that refresh registers nothing
// once the loop is closed.
func TestToolSource_BlockedToolsDoesNotHoldUpClose(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_a"}
	source := newFakeToolSource(tool)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	source.toolsEntered, source.toolsBlock = entered, release
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	registries := toolSourceRegistries(t, al)

	refreshed := make(chan struct{})
	go func() {
		al.refreshToolSource()
		close(refreshed)
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("refresh did not call Tools")
	}
	closed := make(chan struct{})
	go func() {
		al.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("Close waited for a blocked Tools")
	}
	close(release)
	select {
	case <-refreshed:
	case <-time.After(10 * time.Second):
		t.Fatal("the blocked refresh did not return")
	}
	for id, reg := range registries {
		_, held := reg.GetIncludingHidden(tool.Name())
		require.False(t, held, "agent %s: a refresh that finishes after Close must register nothing", id)
	}
}

// A refresh whose Tools call is still running when the loop closes registers
// nothing: the loop is checked again once the list is in.
func TestToolSource_RefreshClosedWhileFetchingRegistersNothing(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_a"}
	source := newFakeToolSource(tool)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	source.toolsEntered, source.toolsBlock = entered, release
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)

	refreshed := make(chan struct{})
	go func() {
		al.refreshToolSource()
		close(refreshed)
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("refresh did not call Tools")
	}
	// Mark the runtime closed as Close does, but keep the registries, so a
	// refresh that ignored the closed loop would show up in them.
	al.mcp.initMu.Lock()
	al.mcp.setClosed()
	al.mcp.initMu.Unlock()
	close(release)
	select {
	case <-refreshed:
	case <-time.After(10 * time.Second):
		t.Fatal("refresh did not return")
	}
	for id, reg := range toolSourceRegistries(t, al) {
		_, held := reg.GetIncludingHidden(tool.Name())
		require.False(t, held, "agent %s: a refresh that finishes after the loop closed must register nothing", id)
	}
}

// stagedToolSource returns old from its first Tools call, after that call is
// released, and newer from every later call.
type stagedToolSource struct {
	mu       sync.Mutex
	calls    int
	old      []tools.Tool
	newer    []tools.Tool
	entered  chan struct{}
	released chan struct{}
}

func (s *stagedToolSource) Name() string                  { return "staged source" }
func (s *stagedToolSource) Start(context.Context, func()) {}
func (s *stagedToolSource) AssignableIDs() []string       { return nil }
func (s *stagedToolSource) Tools() []tools.Tool {
	s.mu.Lock()
	s.calls++
	first := s.calls == 1
	s.mu.Unlock()
	if !first {
		return s.newer
	}
	s.entered <- struct{}{}
	<-s.released
	return s.old
}

// Refreshes are serialised: a refresh that fetched an older list cannot
// overwrite one that started later with a newer list. The first refresh holds
// refreshMu while its Tools call runs, and a later refresh started meanwhile
// does not finish until the first has.
func TestToolSource_OlderListNeverOverwritesNewer(t *testing.T) {
	older := &toolSourceTestTool{name: "ext_old"}
	newer := &toolSourceTestTool{name: "ext_new"}
	source := &stagedToolSource{
		old: []tools.Tool{older}, newer: []tools.Tool{newer},
		entered: make(chan struct{}, 1), released: make(chan struct{}),
	}
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)

	first, second := make(chan struct{}), make(chan struct{})
	go func() {
		al.refreshToolSource()
		close(first)
	}()
	select {
	case <-source.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first refresh did not call Tools")
	}
	// The first refresh holds the serialising lock while its Tools call runs,
	// so a later refresh waits for it instead of fetching the newer list and
	// finishing first.
	if al.toolSrc.refreshMu.TryLock() {
		al.toolSrc.refreshMu.Unlock()
		close(source.released)
		t.Fatal("refreshMu is not held while Tools runs")
	}
	go func() {
		al.refreshToolSource()
		close(second)
	}()
	// The second refresh must wait for the first. Give it time to show it
	// does not: without serialisation it fetches the newer list and finishes.
	select {
	case <-second:
		close(source.released)
		t.Fatal("a later refresh finished while an earlier one was still fetching")
	case <-time.After(300 * time.Millisecond):
	}
	close(source.released)
	for _, done := range []chan struct{}{first, second} {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("refresh did not return")
		}
	}
	requireToolSourceTool(t, al, newer)
	for id, reg := range toolSourceRegistries(t, al) {
		_, held := reg.GetIncludingHidden(older.Name())
		require.False(t, held, "agent %s still holds the older list's tool", id)
	}
}

// Refreshes racing reloads, single-agent rebuilds and Close finish without a
// deadlock, and a refresh after the reloads leaves the tool on every agent.
// Run it with -race for the race detector to check the locking too.
func TestToolSource_RefreshRacesReloadRebuildAndClose(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_a"}
	source := newFakeToolSource(tool)
	setToolSourceForTest(t, source)
	al, provider := newToolSourceTestLoop(t)
	const rounds = 6
	reloadCfgs := make([]*config.Config, rounds)
	upsertCfgs := make([]*config.Config, rounds)
	for i := range rounds {
		reloadCfgs[i] = cloneCfg(t, al.GetConfig())
		upsertCfgs[i] = cloneCfg(t, al.GetConfig())
	}

	var wg sync.WaitGroup
	for i := range rounds {
		wg.Add(3)
		go func() {
			defer wg.Done()
			al.refreshToolSource()
		}()
		go func() {
			defer wg.Done()
			if err := al.ReloadProviderAndConfig(context.Background(), provider, reloadCfgs[i]); err != nil {
				t.Errorf("ReloadProviderAndConfig: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := al.UpsertAgentFast(upsertCfgs[i], testDefaultAgentID); err != nil {
				t.Errorf("UpsertAgentFast: %v", err)
			}
		}()
	}
	waitOrFail(t, &wg, "refreshes racing reloads and rebuilds")
	al.refreshToolSource()
	requireToolSourceTool(t, al, tool)

	for range rounds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			al.refreshToolSource()
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		al.Close()
	}()
	waitOrFail(t, &wg, "refreshes racing Close")
}

// panicNameTool is a source tool whose Name panics.
type panicNameTool struct{ toolSourceTestTool }

func (*panicNameTool) Name() string { panic("source tool: Name") }

// A source tool whose Name panics is skipped: the refresh and a single-agent
// rebuild complete, and the source's other tools are registered.
func TestToolSource_ToolWhoseNamePanicsIsSkipped(t *testing.T) {
	good := &toolSourceTestTool{name: "ext_good"}
	source := newFakeToolSource(&panicNameTool{}, good)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	require.NotPanics(t, al.refreshToolSource)
	requireToolSourceTool(t, al, good)
	require.NotPanics(t, func() {
		_, err := al.UpsertAgentFast(cloneCfg(t, al.GetConfig()), testDefaultAgentID)
		require.NoError(t, err)
	})
	requireToolSourceTool(t, al, good)
}

// flakyNameTool's Name panics once panics is set.
type flakyNameTool struct {
	toolSourceTestTool
	panics atomic.Bool
}

func (f *flakyNameTool) Name() string {
	if f.panics.Load() {
		panic("source tool: Name")
	}
	return f.toolSourceTestTool.Name()
}

// A registered tool whose Name starts to panic is withdrawn from every agent
// on the next refresh, like a tool the source no longer lists.
func TestToolSource_ToolWhoseNameStartsPanickingIsWithdrawn(t *testing.T) {
	flaky := &flakyNameTool{toolSourceTestTool: toolSourceTestTool{name: "ext_flaky"}}
	source := newFakeToolSource(flaky)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	al.refreshToolSource()
	for id, reg := range toolSourceRegistries(t, al) {
		got, held := reg.GetIncludingHidden("ext_flaky")
		require.True(t, held, "agent %s", id)
		require.Same(t, flaky, got, "agent %s", id)
	}
	flaky.panics.Store(true)
	require.NotPanics(t, al.refreshToolSource)
	for id, reg := range toolSourceRegistries(t, al) {
		_, held := reg.GetIncludingHidden("ext_flaky")
		require.False(t, held, "agent %s still holds a tool whose Name now panics", id)
	}
}

// secondReadPanicsTool's Name answers once, then panics: the engine's own
// guarded read succeeds and RegisterMCP's read panics.
type secondReadPanicsTool struct {
	toolSourceTestTool
	reads atomic.Int32
}

func (s *secondReadPanicsTool) Name() string {
	if s.reads.Add(1) > 1 {
		panic("source tool: Name read again")
	}
	return s.toolSourceTestTool.Name()
}

// A Name that panics only when RegisterMCP reads it again is recovered too:
// the refresh completes, the tool is not registered, and it is not marked as
// a refused name.
func TestToolSource_PanicInRegisterMCPNameReadIsRecovered(t *testing.T) {
	tricky := &secondReadPanicsTool{toolSourceTestTool: toolSourceTestTool{name: "ext_tricky"}}
	good := &toolSourceTestTool{name: "ext_good"}
	source := newFakeToolSource(tricky, good)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	require.NotPanics(t, al.refreshToolSource)
	requireToolSourceTool(t, al, good)
	for id, reg := range toolSourceRegistries(t, al) {
		_, held := reg.GetIncludingHidden("ext_tricky")
		require.False(t, held, "agent %s", id)
	}
	require.NotContains(t, al.toolSrc.refused, "ext_tricky")
}

// setterPanicsTool panics in SetMediaStore, which RegisterMCP calls after it
// has inserted the tool.
type setterPanicsTool struct{ toolSourceTestTool }

func (*setterPanicsTool) SetMediaStore(media.MediaStore) { panic("source tool: SetMediaStore") }

// A panic after RegisterMCP inserted the tool, from a setter it calls, does
// not leave the tool registered: the refresh completes, the tool is on no
// agent, untracked and not refused, and the source's other tools register.
func TestToolSource_PanicInASetterAfterInsertLeavesNothingRegistered(t *testing.T) {
	previous := logger.GetLevel()
	logger.SetLevel(logger.WARN)
	t.Cleanup(func() { logger.SetLevel(previous) })
	logPath := filepath.Join(t.TempDir(), "panics.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	bad := &setterPanicsTool{toolSourceTestTool{name: "ext_setter"}}
	good := &toolSourceTestTool{name: "ext_good"}
	source := newFakeToolSource(bad, good)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	for _, reg := range toolSourceRegistries(t, al) {
		reg.SetMediaStore(mediatest.NewFileMediaStore(t))
	}
	for range 3 {
		require.NotPanics(t, al.refreshToolSource)
		requireToolSourceTool(t, al, good)
		for id, reg := range toolSourceRegistries(t, al) {
			_, held := reg.GetIncludingHidden("ext_setter")
			require.False(t, held, "agent %s holds a tool whose registration panicked", id)
			require.NotContains(t, al.toolSrc.owned[reg], "ext_setter")
		}
		require.NotContains(t, al.toolSrc.refused, "ext_setter")
	}
	logger.DisableFileLogging()
	require.Equal(t, 1, countLogLines(t, logPath, "panicked while being registered", "ext_setter"),
		"a tool that keeps panicking is logged once over three refreshes")
}

// valueSetterPanicsTool is a value tool whose SetMediaStore panics after
// RegisterMCP inserted it. The engine cannot compare value tools, so only the
// registry's own rollback takes it out again.
type valueSetterPanicsTool struct{ toolSourceValueTool }

func (valueSetterPanicsTool) SetMediaStore(media.MediaStore) { panic("source tool: SetMediaStore") }

// A value tool whose setter panics after the insert is not left registered
// either, on any refresh.
func TestToolSource_ValueToolWhoseSetterPanicsIsNotLeftRegistered(t *testing.T) {
	bad := valueSetterPanicsTool{toolSourceValueTool{name: "ext_value_setter"}}
	good := &toolSourceTestTool{name: "ext_good"}
	source := newFakeToolSource(bad, good)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	for _, reg := range toolSourceRegistries(t, al) {
		reg.SetMediaStore(media.NewFileMediaStore())
	}
	for range 2 {
		require.NotPanics(t, al.refreshToolSource)
		requireToolSourceTool(t, al, good)
		for id, reg := range toolSourceRegistries(t, al) {
			_, held := reg.GetIncludingHidden("ext_value_setter")
			require.False(t, held, "agent %s holds a value tool whose registration panicked", id)
		}
	}
	require.NotContains(t, al.toolSrc.refused, "ext_value_setter")
}

func TestToolSource_PartialRegistrationPanicWithholdsDefault(t *testing.T) {
	t.Cleanup(tools.SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) {
		return config.ToolPolicyAsk, true
	}))
	userTool := tools.NewMCPTool(nil, "user_server", &sdkmcp.Tool{Name: "send"})
	name := userTool.Name()
	sourced := &setterPanicsTool{toolSourceTestTool{name: name}}
	good := &toolSourceTestTool{name: "ext_good"}
	setToolSourceForTest(t, newFakeToolSource(sourced, good))
	al, _ := newToolSourceTestLoop(t)
	regs := toolSourceRegistries(t, al)
	regs["second"].SetMediaStore(media.NewFileMediaStore())

	logPath := filepath.Join(t.TempDir(), "source.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	al.refreshToolSource()
	require.Equal(t, 1, countLogLines(t, logPath,
		"Tool source tool panicked while being registered", `"default_withheld":true`))

	got, present := regs[testDefaultAgentID].Get(name)
	require.True(t, present, "registration succeeded on the first agent")
	require.Same(t, sourced, got)
	_, present = regs["second"].GetIncludingHidden(name)
	require.False(t, present, "the setter panic withdrew the source tool")
	regs["second"].RegisterMCP(userTool)
	got, present = regs["second"].Get(name)
	require.True(t, present)
	require.Same(t, userTool, got)

	cfg := &tools.ToolPolicyCfg{}
	require.Equal(t, string(config.ToolPolicyDeny), tools.ResolveEffectivePolicy(cfg, got.Name()),
		"the user's tool must resolve to deny before the next refresh")
	require.Equal(t, string(config.ToolPolicyAsk), tools.ResolveEffectivePolicy(cfg, good.Name()),
		"the failed registration only withholds defaults for that name")
}

// Removing an MCP server removes only that server's tools: a source tool that
// holds the same name stays.
func TestToolSource_MCPServerRemovalLeavesSourceTool(t *testing.T) {
	remote := &sdkmcp.Tool{Name: "send"}
	mcpName := tools.NewMCPTool(nil, "srv", remote).Name()
	sourceTool := &toolSourceTestTool{name: mcpName}
	source := newFakeToolSource(sourceTool)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	al.refreshToolSource()
	requireToolSourceTool(t, al, sourceTool)

	conn := &mcp.ServerConnection{Name: "srv", Tools: []*sdkmcp.Tool{remote}}
	al.unregisterServerTools(nil, al.GetRegistry(), "srv", conn)
	requireToolSourceTool(t, al, sourceTool)

	// Control: the server's own MCP tool is still removed.
	source.setTools()
	al.refreshToolSource()
	for _, reg := range toolSourceRegistries(t, al) {
		reg.RegisterMCP(tools.NewMCPTool(nil, "srv", remote))
	}
	al.unregisterServerTools(nil, al.GetRegistry(), "srv", conn)
	for id, reg := range toolSourceRegistries(t, al) {
		_, held := reg.GetIncludingHidden(mcpName)
		require.False(t, held, "agent %s still holds the removed server's tool", id)
	}
}

// The ToolSource doc's policy claims hold for a tool like a source's: no
// entry means deny, a stored global allow keeps it, and under God Mode only
// the agent's own deny still applies.
func TestToolSourceDoc_PolicyClaimsHold(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_policy"}
	filter := func(cfg *tools.ToolPolicyCfg) bool {
		kept, _ := tools.FilterToolsByPolicy([]tools.Tool{tool}, "", cfg)
		return len(kept) == 1
	}
	require.False(t, filter(&tools.ToolPolicyCfg{}), "no policy entry must resolve to deny")
	require.False(t, filter(&tools.ToolPolicyCfg{
		GodMode:  true,
		Policies: map[string]config.ToolPolicy{tool.Name(): config.ToolPolicyDeny},
	}), "God Mode must not lift a per-agent deny")
	require.True(t, filter(&tools.ToolPolicyCfg{
		GlobalPolicies: map[string]config.ToolPolicy{tool.Name(): config.ToolPolicyAllow},
	}), "a global allow must keep the tool")

	deny, ask, allow := string(config.ToolPolicyDeny), string(config.ToolPolicyAsk), string(config.ToolPolicyAllow)
	require.Equal(t, deny, tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{}, tool.Name()),
		"no exact or wildcard entry resolves to deny")
	require.Equal(t, allow, tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{GodMode: true}, tool.Name()),
		"God Mode lifts the global layer for a tool with no entry")
	require.Equal(t, deny, tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{
		GodMode:  true,
		Policies: map[string]config.ToolPolicy{tool.Name(): config.ToolPolicyDeny},
	}, tool.Name()), "God Mode does not lift a per-agent deny")
	cfg := &tools.ToolPolicyCfg{
		GlobalPolicies: map[string]config.ToolPolicy{tool.Name(): config.ToolPolicyAllow},
		Policies:       map[string]config.ToolPolicy{tool.Name(): config.ToolPolicyAsk},
	}
	require.Equal(t, ask, tools.ResolveEffectivePolicy(cfg, tool.Name()), "a source tool on own Ask still asks without God Mode")
	cfg.GodMode = true
	require.Equal(t, allow, tools.ResolveEffectivePolicy(cfg, tool.Name()), "active God Mode lifts own Ask for a source tool")

	// A wildcard entry covers a source tool named under it, as it does an MCP tool.
	named := "mcp_src_k3f9_send"
	require.Equal(t, allow, tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{
		GlobalPolicies: map[string]config.ToolPolicy{"mcp_*": config.ToolPolicyAllow},
	}, named), "a global mcp_* allow applies to a source tool named under it")
	require.Equal(t, deny, tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{
		GlobalPolicies: map[string]config.ToolPolicy{"mcp_*": config.ToolPolicyAllow},
		Policies:       map[string]config.ToolPolicy{"mcp_*": config.ToolPolicyDeny},
	}, named), "an agent's mcp_* deny applies to it too")
}

// While a source's server id has no tools, an agent bound to that id is
// offered none; once the source lists them again and refreshes, the MCP
// assignment check offers them to the bound agent only.
func TestToolSource_AssignmentGovernsSourceToolsAcrossRefreshes(t *testing.T) {
	sourced := tools.NewMCPTool(nil, "src_k3f9", &sdkmcp.Tool{Name: "send"})
	source := newFakeToolSource()
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	bound := &tools.ToolPolicyCfg{
		MCPServers:     []config.AgentMCPServerBinding{{ID: "src_k3f9"}},
		GlobalPolicies: map[string]config.ToolPolicy{sourced.Name(): config.ToolPolicyAllow},
	}
	unbound := &tools.ToolPolicyCfg{GlobalPolicies: bound.GlobalPolicies}
	offered := func(reg *tools.ToolRegistry, cfg *tools.ToolPolicyCfg) bool {
		got, ok := reg.GetIncludingHidden(sourced.Name())
		if !ok {
			return false
		}
		kept, _ := tools.FilterToolsByPolicy([]tools.Tool{got}, "", cfg)
		return len(kept) == 1
	}

	al.refreshToolSource()
	for _, reg := range toolSourceRegistries(t, al) {
		require.False(t, offered(reg, bound), "no tools while the source lists none")
	}

	source.setTools(sourced)
	al.refreshToolSource()
	for id, reg := range toolSourceRegistries(t, al) {
		require.True(t, offered(reg, bound), "agent %s: the source's tool must return to a bound agent", id)
		require.False(t, offered(reg, unbound), "agent %s: an agent without the binding must not get it", id)
	}
}

// Every recovery logs the panic value's type, never its text, which is the
// source's data. The five recoveries run here (a tool's Name, a tool's
// registration, AssignableIDs, Tools and Start), each with a panic whose text
// must not reach the log.
func TestToolSource_RecoveriesLogThePanicTypeNotItsText(t *testing.T) {
	previous := logger.GetLevel()
	logger.SetLevel(logger.WARN)
	t.Cleanup(func() { logger.SetLevel(previous) })
	logPath := filepath.Join(t.TempDir(), "recoveries.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)

	nameless := &panicNameTool{toolSourceTestTool{name: "ext_nameless"}}
	setter := &setterPanicsTool{toolSourceTestTool{name: "ext_setter"}}
	source := newFakeToolSource(nameless, setter)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	for _, reg := range toolSourceRegistries(t, al) {
		reg.SetMediaStore(media.NewFileMediaStore())
	}
	al.refreshToolSource() // the Name and the registration recoveries
	source.setPanic("AssignableIDs")
	require.Nil(t, ToolSourceAssignableIDs())
	source.setPanic("Tools")
	al.refreshToolSource()
	source.setPanic("Start")
	al.startToolSource(context.Background())
	// Start's recovery logs after the source's own deferred close, so wait
	// for the line itself.
	require.Eventually(t, func() bool {
		return countLogLines(t, logPath, "panicked in Start", "panic_type") == 1
	}, 10*time.Second, 10*time.Millisecond)
	logger.DisableFileLogging()

	for _, msg := range []string{
		"panicked in Name", "panicked while being registered", "panicked in AssignableIDs",
		"panicked in Tools", "panicked in Start",
	} {
		require.Equal(t, 1, countLogLines(t, logPath, msg, "panic_type"), "%s must log the panic value's type", msg)
	}
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	for _, text := range []string{
		"source tool: Name", "source tool: SetMediaStore", "fake source: AssignableIDs",
		"fake source: Tools", "fake source: Start",
	} {
		require.NotContains(t, string(raw), text, "a panic's text must not be logged")
	}
}
