package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

type toolSourceTestTool struct {
	tools.BaseTool
	name string
}

func (t *toolSourceTestTool) Name() string        { return t.name }
func (t *toolSourceTestTool) Description() string { return "A tool supplied from outside the engine." }
func (t *toolSourceTestTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *toolSourceTestTool) Execute(context.Context, map[string]any) *tools.ToolResult {
	return &tools.ToolResult{}
}
func (t *toolSourceTestTool) Scope() tools.ToolScope { return tools.ScopeGeneral }

// toolSourceValueTool is a tool held by value, which the engine cannot compare
// by identity.
type toolSourceValueTool struct {
	tools.BaseTool
	name string
}

func (t toolSourceValueTool) Name() string        { return t.name }
func (t toolSourceValueTool) Description() string { return "A tool held by value." }
func (t toolSourceValueTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t toolSourceValueTool) Execute(context.Context, map[string]any) *tools.ToolResult {
	return &tools.ToolResult{}
}
func (t toolSourceValueTool) Scope() tools.ToolScope { return tools.ScopeGeneral }

type fakeToolSource struct {
	mu         sync.Mutex
	list       []tools.Tool
	ids        []string
	toolsCalls int
	nameCalls  int
	started    chan func()
	block      <-chan struct{}
	done       chan struct{}
	// panicIn names the method that panics: "Start", "Tools" or "AssignableIDs".
	panicIn string
	// toolsEntered, when set, receives once each time Tools is entered;
	// toolsBlock, when set, makes Tools wait until it is closed.
	toolsEntered chan struct{}
	toolsBlock   <-chan struct{}
}

func newFakeToolSource(list ...tools.Tool) *fakeToolSource {
	return &fakeToolSource{list: list, started: make(chan func(), 1), done: make(chan struct{})}
}

func (s *fakeToolSource) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nameCalls++
	return "test source"
}

func (s *fakeToolSource) Start(_ context.Context, refresh func()) {
	defer close(s.done)
	s.started <- refresh
	if s.panicIn == "Start" {
		panic("fake source: Start")
	}
	if s.block != nil {
		<-s.block
	}
}

func (s *fakeToolSource) Tools() []tools.Tool {
	s.mu.Lock()
	s.toolsCalls++
	panicNow := s.panicIn == "Tools"
	list := append([]tools.Tool(nil), s.list...)
	entered, block := s.toolsEntered, s.toolsBlock
	s.mu.Unlock()
	if panicNow {
		panic("fake source: Tools")
	}
	if entered != nil {
		entered <- struct{}{}
	}
	if block != nil {
		<-block
	}
	return list
}

func (s *fakeToolSource) AssignableIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panicIn == "AssignableIDs" {
		panic("fake source: AssignableIDs")
	}
	return append([]string(nil), s.ids...)
}

func (s *fakeToolSource) setPanic(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.panicIn = method
}

// calls returns how often Tools and Name were called.
func (s *fakeToolSource) calls() (toolsCalls, nameCalls int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.toolsCalls, s.nameCalls
}

func (s *fakeToolSource) setTools(list ...tools.Tool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = list
}

func setToolSourceForTest(t *testing.T, source ToolSource) {
	t.Helper()
	old := toolSource
	toolSource = source
	t.Cleanup(func() { toolSource = old })
}

func newToolSourceTestLoop(t *testing.T) (*AgentLoop, *mockProvider) {
	return newToolSourceTestLoopN(t, 2)
}

// newToolSourceTestLoopSingleAgent creates a 1-agent tool-source test loop.
// Avoids a test-only priority inversion: cloneAgents shares non-upserted
// agents' *ToolRegistry pointers, and a blockingNameTool that parks inside
// RegisterMCP holds one of those locks indefinitely. With only the upserted
// agent present, every ToolRegistry in the cloned registry is fresh.
// See TestToolSource_ForeignRefreshDoesNotRepublishNamesForStaleRegistry's
// lock-order comment.
func newToolSourceTestLoopSingleAgent(t *testing.T) (*AgentLoop, *mockProvider) {
	return newToolSourceTestLoopN(t, 1)
}

func newToolSourceTestLoopN(t *testing.T, agents int) (*AgentLoop, *mockProvider) {
	t.Helper()
	al, cfg, _, provider, cleanup := newTestAgentLoop(t)
	t.Cleanup(cleanup)
	next := cloneCfg(t, cfg)
	if agents >= 2 {
		next.Agents.List = append(next.Agents.List, config.AgentConfig{
			ID: "second", Name: "Second", Type: config.AgentTypeCustom,
		})
	}
	// The setup reload must not register the source's tools: every test
	// starts from registries that hold none of them.
	source := toolSource
	toolSource = nil
	err := al.ReloadProviderAndConfig(context.Background(), provider, next)
	toolSource = source
	require.NoError(t, err)
	require.Len(t, al.GetRegistry().ListAgentIDs(), agents)
	return al, provider
}

func toolSourceRegistries(t *testing.T, al *AgentLoop) map[string]*tools.ToolRegistry {
	t.Helper()
	registry := al.GetRegistry()
	result := make(map[string]*tools.ToolRegistry)
	for _, id := range registry.ListAgentIDs() {
		agent, ok := registry.GetAgent(id)
		require.True(t, ok)
		require.NotNil(t, agent.Tools)
		result[id] = agent.Tools
	}
	require.NotEmpty(t, result)
	return result
}

func requireToolSourceTool(t *testing.T, al *AgentLoop, tool tools.Tool) {
	t.Helper()
	for id, reg := range toolSourceRegistries(t, al) {
		got, ok := reg.Get(tool.Name())
		require.True(t, ok, "agent %s is missing %s", id, tool.Name())
		require.Same(t, tool, got, "agent %s", id)
	}
}

func TestRegisterToolSource_PanicsOnNilAndSecondCall(t *testing.T) {
	setToolSourceForTest(t, nil)
	require.PanicsWithValue(t, "agent: RegisterToolSource called with a nil source", func() {
		RegisterToolSource(nil)
	})
	require.PanicsWithValue(t, "agent: RegisterToolSource called with a nil source", func() {
		RegisterToolSource((*fakeToolSource)(nil))
	}, "a typed nil must be refused at registration, not fail later in Name")
	require.Nil(t, toolSource)
	source := newFakeToolSource()
	RegisterToolSource(source)
	require.Same(t, source, toolSource)
	require.PanicsWithValue(t, "agent: RegisterToolSource called twice", func() {
		RegisterToolSource(newFakeToolSource())
	})
	require.Same(t, source, toolSource)
}

func TestToolSource_NoneRegistered_LeavesRegistriesUnchanged(t *testing.T) {
	setToolSourceForTest(t, nil)
	al, provider := newToolSourceTestLoop(t)
	before := make(map[string][]string)
	for id, reg := range toolSourceRegistries(t, al) {
		before[id] = reg.List()
	}
	assertUnchanged := func() {
		t.Helper()
		after := make(map[string][]string)
		for id, reg := range toolSourceRegistries(t, al) {
			after[id] = reg.List()
		}
		require.Equal(t, before, after)
		require.Nil(t, al.toolSrc.owned)
	}
	al.startToolSource(context.Background())
	al.refreshToolSource()
	assertUnchanged()
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, cloneCfg(t, al.GetConfig())))
	assertUnchanged()
	_, err := al.UpsertAgentFast(cloneCfg(t, al.GetConfig()), testDefaultAgentID)
	require.NoError(t, err)
	assertUnchanged()

	al.mcp.initMu.Lock()
	done := make(chan struct{})
	go func() {
		al.refreshToolSource()
		close(done)
	}()
	select {
	case <-done:
		al.mcp.initMu.Unlock()
	case <-time.After(2 * time.Second):
		al.mcp.initMu.Unlock()
		<-done
		t.Fatal("refresh with no source waited for the MCP registration lock")
	}
}

func TestToolSource_RegisteredToolsAppearOnEveryAgent(t *testing.T) {
	a := &toolSourceTestTool{name: "ext_a"}
	b := &toolSourceTestTool{name: "ext_b"}
	source := newFakeToolSource(a, b, nil, &toolSourceTestTool{})
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	incumbents := make(map[*tools.ToolRegistry]tools.Tool)
	userTool := &toolSourceTestTool{name: "mcp_user_tool"}
	for _, reg := range toolSourceRegistries(t, al) {
		builtin, ok := reg.Get("read_file")
		require.True(t, ok)
		incumbents[reg] = builtin
		reg.RegisterMCP(userTool)
	}
	source.setTools(a, b, nil, &toolSourceTestTool{}, &toolSourceTestTool{name: a.Name()},
		&toolSourceTestTool{name: "read_file"}, &toolSourceTestTool{name: userTool.Name()},
		&toolSourceTestTool{name: "system.ext_forbidden"},
		// Only the hardened RegisterMCP refuses this reserved name; plain
		// Register exempts it, so this pins which entry point is used.
		&toolSourceTestTool{name: "system.shutdown"})
	al.startToolSource(context.Background())
	al.startToolSource(context.Background())
	var refresh func()
	select {
	case refresh = <-source.started:
	case <-time.After(2 * time.Second):
		t.Fatal("source did not start")
	}
	<-source.done
	toolsCalls, nameCalls := source.calls()
	require.Equal(t, 1, nameCalls)
	require.Zero(t, toolsCalls, "starting must not fetch tools")
	refresh()
	requireToolSourceTool(t, al, a)
	requireToolSourceTool(t, al, b)
	requireToolSourceTool(t, al, userTool)
	for reg, builtin := range incumbents {
		got, ok := reg.Get(builtin.Name())
		require.True(t, ok)
		require.Same(t, builtin, got)
		require.Len(t, al.toolSrc.owned[reg], 2)
		_, ok = reg.Get("system.ext_forbidden")
		require.False(t, ok)
		_, ok = reg.GetIncludingHidden("system.shutdown")
		require.False(t, ok, "a reserved name must not be registered from a source")
	}
	// An unchanged name keeps its original definition until a rebuild.
	source.setTools(&toolSourceTestTool{name: a.Name()})
	refresh()
	requireToolSourceTool(t, al, a)
	requireToolSourceTool(t, al, userTool)
	for reg, builtin := range incumbents {
		_, ok := reg.Get(b.Name())
		require.False(t, ok)
		got, ok := reg.Get(builtin.Name())
		require.True(t, ok)
		require.Same(t, builtin, got)
	}
	source.setTools()
	refresh()
	for _, reg := range toolSourceRegistries(t, al) {
		_, ok := reg.Get(a.Name())
		require.False(t, ok, "a tool the source withdrew must be removed")
	}
}

// A full reload and a single-agent rebuild both give agents fresh registries;
// the source's tools must be registered on them again with MCP disabled.
func TestToolSource_ToolsSurviveRebuild(t *testing.T) {
	original := &toolSourceTestTool{name: "ext_a"}
	source := newFakeToolSource(original)
	setToolSourceForTest(t, source)
	al, provider := newToolSourceTestLoop(t)
	al.refreshToolSource()
	requireToolSourceTool(t, al, original)
	old := toolSourceRegistries(t, al)
	updated := &toolSourceTestTool{name: original.Name()}
	source.setTools(updated)
	cfg := cloneCfg(t, al.GetConfig())
	require.False(t, cfg.Tools.MCP.Enabled)
	require.NoError(t, al.ReloadProviderAndConfig(context.Background(), provider, cfg))
	requireToolSourceTool(t, al, updated)
	for id, reg := range toolSourceRegistries(t, al) {
		require.NotSame(t, old[id], reg)
		_, kept := al.toolSrc.owned[old[id]]
		require.False(t, kept, "the replaced registry must no longer be tracked")
	}
	require.Len(t, al.toolSrc.owned, 2)
	old = toolSourceRegistries(t, al)
	instance, err := al.UpsertAgentFast(cloneCfg(t, al.GetConfig()), testDefaultAgentID)
	require.NoError(t, err)
	require.NotSame(t, old[testDefaultAgentID], instance.Tools)
	_, kept := al.toolSrc.owned[old[testDefaultAgentID]]
	require.False(t, kept, "the replaced registry must no longer be tracked")
	require.Len(t, al.toolSrc.owned, 2)
	requireToolSourceTool(t, al, updated)
}

// A withdrawal removes only the instance the source registered: a tool that
// something else put under the same name since then stays.
func TestToolSource_WithdrawalLeavesAReplacedToolAlone(t *testing.T) {
	// withdrawnRightAway: the source withdraws the name in the very next
	// refresh, so the withdrawal must check which instance the registry holds.
	// Otherwise a refresh runs first while the name is still listed, and the
	// source must stop treating the replaced name as its own.
	for _, withdrawnRightAway := range []bool{true, false} {
		name := "withdrawn after a refresh"
		if withdrawnRightAway {
			name = "withdrawn right away"
		}
		t.Run(name, func(t *testing.T) {
			mine := &toolSourceTestTool{name: "ext_a"}
			source := newFakeToolSource(mine)
			setToolSourceForTest(t, source)
			al, _ := newToolSourceTestLoop(t)
			al.refreshToolSource()
			requireToolSourceTool(t, al, mine)
			replacement := &toolSourceTestTool{name: mine.Name()}
			for _, reg := range toolSourceRegistries(t, al) {
				reg.RegisterReplacing(replacement)
			}
			if !withdrawnRightAway {
				al.refreshToolSource()
				requireToolSourceTool(t, al, replacement)
				for reg, owned := range al.toolSrc.owned {
					require.NotContains(t, owned, mine.Name(), "registry %p", reg)
				}
			}
			source.setTools()
			al.refreshToolSource()
			requireToolSourceTool(t, al, replacement)
			for reg, owned := range al.toolSrc.owned {
				require.NotContains(t, owned, mine.Name(), "registry %p", reg)
			}
		})
	}
}

// A tool held by value is registered, but the engine cannot prove later that
// the registry still holds it, so it never claims the name and a withdrawal
// leaves the tool in place until a rebuild.
func TestToolSource_ValueToolIsRegisteredButNeverWithdrawn(t *testing.T) {
	value := toolSourceValueTool{name: "ext_value"}
	source := newFakeToolSource(value)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	al.refreshToolSource()
	for _, reg := range toolSourceRegistries(t, al) {
		got, ok := reg.GetIncludingHidden(value.Name())
		require.True(t, ok, "a value tool must still be registered")
		require.Equal(t, value, got)
		require.NotContains(t, al.toolSrc.owned[reg], value.Name())
	}
	source.setTools()
	al.refreshToolSource()
	for _, reg := range toolSourceRegistries(t, al) {
		got, ok := reg.GetIncludingHidden(value.Name())
		require.True(t, ok, "a tool the engine cannot compare must stay put")
		require.Equal(t, value, got)
	}
}

// A hidden tool whose TTL ran out still holds its name: the source neither
// registers over it nor takes it over, and its withdrawal leaves it alone.
func TestToolSource_HiddenToolKeepsItsName(t *testing.T) {
	hidden := &toolSourceTestTool{name: "ext_hidden"}
	source := newFakeToolSource(&toolSourceTestTool{name: hidden.Name()})
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	for _, reg := range toolSourceRegistries(t, al) {
		reg.RegisterHidden(hidden)
		_, visible := reg.Get(hidden.Name())
		require.False(t, visible, "the fixture tool must be hidden")
	}
	al.refreshToolSource()
	for _, reg := range toolSourceRegistries(t, al) {
		got, ok := reg.GetIncludingHidden(hidden.Name())
		require.True(t, ok)
		require.Same(t, hidden, got)
		require.NotContains(t, al.toolSrc.owned[reg], hidden.Name())
	}
	source.setTools()
	al.refreshToolSource()
	for _, reg := range toolSourceRegistries(t, al) {
		got, ok := reg.GetIncludingHidden(hidden.Name())
		require.True(t, ok)
		require.Same(t, hidden, got)
	}
}

// Run is the only production path that starts a registered source.
func TestToolSource_RunStartsTheSource(t *testing.T) {
	tool := &toolSourceTestTool{name: "ext_run"}
	source := newFakeToolSource(tool)
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- al.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-runDone:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return after its context was canceled")
		}
	})
	var refresh func()
	select {
	case refresh = <-source.started:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not start the registered source")
	}
	refresh()
	requireToolSourceTool(t, al, tool)
}

func TestToolSource_BlockingStartDoesNotStallLoop(t *testing.T) {
	source := newFakeToolSource()
	stop := make(chan struct{})
	source.block = stop
	setToolSourceForTest(t, source)
	al, _, _, _, cleanup := newTestAgentLoop(t) //nolint:dogsled // only al and cleanup are used
	t.Cleanup(cleanup)
	returned := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		<-source.done
		<-returned
	})
	go func() {
		al.startToolSource(context.Background())
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("starting a source blocked the loop")
	}
	select {
	case <-source.started:
	case <-time.After(2 * time.Second):
		t.Fatal("source did not start")
	}
	select {
	case <-source.done:
		t.Fatal("source returned before it was released")
	default:
	}
}

func TestToolSource_RefreshSkipsMissingRegistryAndClosedLoop(t *testing.T) {
	source := newFakeToolSource(&toolSourceTestTool{name: "ext_a"})
	setToolSourceForTest(t, source)
	al, _, _, _, cleanup := newTestAgentLoop(t) //nolint:dogsled // only al and cleanup are used
	t.Cleanup(cleanup)
	registry := al.GetRegistry()
	al.mu.Lock()
	al.registry = nil
	al.mu.Unlock()
	al.refreshToolSource()
	toolsCalls, _ := source.calls()
	require.Equal(t, 1, toolsCalls)
	require.Nil(t, al.toolSrc.owned)
	al.mu.Lock()
	al.registry = registry
	al.mu.Unlock()
	al.Close()
	al.refreshToolSource()
	toolsCalls, _ = source.calls()
	require.Equal(t, 1, toolsCalls, "a closed loop must not query its source")
	require.Nil(t, al.toolSrc.owned)
}
