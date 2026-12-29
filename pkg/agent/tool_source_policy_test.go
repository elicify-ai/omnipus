package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The default policy layer answers only for the names the source registered.
// A listed name refused as a builtin, or held on any agent by a user's MCP
// tool, still resolves to deny, as does a name the source withdrew.
func TestToolSource_DefaultLayerCoversOnlyRegisteredNames(t *testing.T) {
	t.Cleanup(tools.SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) {
		return config.ToolPolicyAsk, true
	}))
	sourced := &toolSourceTestTool{name: "mcp_src_k3f9_send"}
	userTool := &toolSourceTestTool{name: "mcp_user_srv_send"}
	source := newFakeToolSource(sourced, &toolSourceTestTool{name: "read_file"},
		&toolSourceTestTool{name: userTool.Name()})
	setToolSourceForTest(t, source)
	al, _ := newToolSourceTestLoop(t)
	// The user's tool is on one agent only: its name is still not the source's.
	regs := toolSourceRegistries(t, al)
	regs["second"].RegisterMCP(userTool)
	al.refreshToolSource()

	resolve := func(name string) string { return tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{}, name) }
	ask, deny := string(config.ToolPolicyAsk), string(config.ToolPolicyDeny)
	require.Equal(t, ask, resolve(sourced.Name()), "a registered source tool gets the layer's answer")
	require.Equal(t, deny, resolve(userTool.Name()), "a user's MCP tool sharing a source name gets no default")
	require.Equal(t, deny, resolve("read_file"), "a builtin the source listed gets no default")
	got, ok := regs["second"].Get(userTool.Name())
	require.True(t, ok)
	require.Same(t, userTool, got, "the user's tool keeps its name on that agent")

	source.setTools()
	al.refreshToolSource()
	require.Equal(t, deny, resolve(sourced.Name()), "a withdrawn tool gets no default")
}

// Rebuilt registries do not hold the source's tools until the source is
// refreshed onto them, so meanwhile no name may reach the default layer: a
// user's MCP tool could take one first. Both rebuild paths are checked, a full
// reload and a single-agent rebuild, by holding the source's Tools call open.
func TestToolSource_RebuildForgetsNamesUntilTheSourceRegistersAgain(t *testing.T) {
	t.Cleanup(tools.SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) {
		return config.ToolPolicyAsk, true
	}))
	sourced := &toolSourceTestTool{name: "mcp_src_k3f9_send"}
	source := newFakeToolSource(sourced)
	setToolSourceForTest(t, source)
	al, provider := newToolSourceTestLoop(t)
	al.refreshToolSource()
	resolve := func() string { return tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{}, sourced.Name()) }
	ask, deny := string(config.ToolPolicyAsk), string(config.ToolPolicyDeny)
	require.Equal(t, ask, resolve())

	rebuilds := map[string]func() error{
		"full reload": func() error {
			return al.ReloadProviderAndConfig(context.Background(), provider, cloneCfg(t, al.GetConfig()))
		},
		"single-agent rebuild": func() error {
			_, err := al.UpsertAgentFast(cloneCfg(t, al.GetConfig()), testDefaultAgentID)
			return err
		},
	}
	for name, rebuild := range rebuilds {
		entered, release := make(chan struct{}, 1), make(chan struct{})
		source.mu.Lock()
		source.toolsEntered, source.toolsBlock = entered, release
		source.mu.Unlock()
		done := make(chan error, 1)
		go func() { done <- rebuild() }()
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the source was never refreshed", name)
		}
		require.Equal(t, deny, resolve(), "%s: no name reaches the layer before the source registers again", name)
		source.mu.Lock()
		source.toolsEntered, source.toolsBlock = nil, nil
		source.mu.Unlock()
		close(release)
		require.NoError(t, <-done, name)
		require.Equal(t, ask, resolve(), "%s: the name is answered again once registered", name)
	}
}

func TestToolSource_MCPRegistrationChecksCapturedRegistry(t *testing.T) {
	serverConfig := config.MCPServerConfig{Enabled: true, Command: buildStubMCPServer(t)}
	const serverName = "user_server"
	for _, path := range []string{"reconcile", "live registration"} {
		t.Run(path, func(t *testing.T) {
			al, provider := newToolSourceTestLoopSingleAgent(t)
			require.NoError(t, al.MutateConfig(func(cfg *config.Config) error {
				cfg.Tools.MCP.Enabled = true
				cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{serverName: serverConfig}
				return nil
			}))
			mgr := mcp.NewManager()
			al.mcp.setManager(mgr)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			require.NoError(t, mgr.ConnectServer(ctx, serverName, serverConfig))
			conn, ok := mgr.GetServer(serverName)
			require.True(t, ok)
			require.NotEmpty(t, conn.Tools)
			name := tools.NewMCPTool(mgr, serverName, conn.Tools[0]).Name()
			sourced := &toolSourceTestTool{name: name}

			t.Cleanup(tools.SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) {
				return config.ToolPolicyAsk, true
			}))
			setToolSourceForTest(t, newFakeToolSource(sourced))
			al.refreshToolSource()
			requireToolSourceTool(t, al, sourced)
			oldRegistry := al.GetRegistry()
			newRegistry := NewAgentRegistry(al.GetConfig(), provider)
			require.NoError(t, newRegistry.initErr)
			newAgent, ok := newRegistry.GetAgent(testDefaultAgentID)
			require.True(t, ok)
			_, present := newAgent.Tools.GetIncludingHidden(name)
			require.False(t, present, "the rebuilt registry starts without the source tool")

			hook := func(loop *AgentLoop) {
				if loop != al {
					return
				}
				require.Same(t, oldRegistry, al.GetRegistry())
				require.Equal(t, string(config.ToolPolicyAsk), tools.ResolveEffectivePolicy(newAgent.LoadToolPolicy(), name),
					"the old registry's source names are still published before the swap")
				// Publish where a rebuild can get to without taking initMu.
				al.mu.Lock()
				al.registry = newRegistry
				al.mu.Unlock()
			}
			t.Cleanup(func() { beforeMCPRegistryCaptureTestHook.Store(nil) })
			beforeMCPRegistryCaptureTestHook.Store(&hook)
			if path == "reconcile" {
				require.NoError(t, al.ReconcileMCP(ctx))
			} else {
				al.registerLiveMCPTools()
			}

			require.Same(t, newRegistry, al.GetRegistry())
			got, present := newAgent.Tools.GetIncludingHidden(name)
			require.True(t, present, "registration must put the user's MCP tool on the rebuilt registry")
			require.IsType(t, (*tools.MCPTool)(nil), got)
			require.Equal(t, string(config.ToolPolicyDeny), tools.ResolveEffectivePolicy(newAgent.LoadToolPolicy(), got.Name()),
				"the user's MCP tool must not inherit the source default")
		})
	}
}

func TestToolSource_MCPRegistrationHookCanBeSetConcurrently(t *testing.T) {
	// The no-error assertion runs in every mode. Detecting a hook data race requires -race.
	// CGO_ENABLED=1 go test -tags goolm,stdjson -race -count=1 -run '^TestToolSource_MCPRegistrationHookCanBeSetConcurrently$' ./pkg/agent/
	paths := map[string]func(*AgentLoop) error{
		"reconcile": func(al *AgentLoop) error { return al.ReconcileMCP(t.Context()) },
		"live registration": func(al *AgentLoop) error {
			al.registerLiveMCPTools()
			return nil
		},
	}
	for name, run := range paths {
		t.Run(name, func(t *testing.T) {
			al := &AgentLoop{cfg: &config.Config{}}
			done := make(chan error, 1)
			hook := func(*AgentLoop) {}
			t.Cleanup(func() { beforeMCPRegistryCaptureTestHook.Store(nil) })
			go func() { done <- run(al) }()
			beforeMCPRegistryCaptureTestHook.Store(&hook)
			require.NoError(t, <-done)
		})
	}
}

// blockingNameTool is a tool whose Name() blocks on a chosen call number
// inside refreshToolSource's initMu section. toolSourceToolName makes the
// FIRST Name() call per refresh; registerToolLocked inside
// RegisterMCP makes the SECOND.  Arming with targetCall=2 parks the tool
// during registration (after GetRegistry), not during the names loop (before
// GetRegistry).
type blockingNameTool struct {
	tools.BaseTool
	name string

	mu         sync.Mutex
	callCount  int32         // atomic; tracks Name() calls per arm cycle
	targetCall int32         // the call number that parks (1-based)
	entered    chan struct{} // signalled when the target Name() call parks
	release    <-chan struct{}
}

func (bt *blockingNameTool) Name() string {
	n := atomic.AddInt32(&bt.callCount, 1)
	bt.mu.Lock()
	target := bt.targetCall
	entered, release := bt.entered, bt.release
	bt.mu.Unlock()
	if target > 0 && n == target {
		if entered != nil {
			entered <- struct{}{}
		}
		if release != nil {
			<-release
		}
	}
	return bt.name
}

func (bt *blockingNameTool) Description() string { return "blocks in Name" }
func (bt *blockingNameTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (bt *blockingNameTool) Execute(context.Context, map[string]any) *tools.ToolResult {
	return &tools.ToolResult{}
}
func (bt *blockingNameTool) Scope() tools.ToolScope { return tools.ScopeGeneral }

// arm zeroes the call counter and parks the Name() call with the given
// ordinal (1-based) from then on.
func (bt *blockingNameTool) arm(targetCall int32, entered chan struct{}, release <-chan struct{}) {
	bt.mu.Lock()
	defer bt.mu.Unlock()
	atomic.StoreInt32(&bt.callCount, 0)
	bt.targetCall = targetCall
	bt.entered = entered
	bt.release = release
}

func (bt *blockingNameTool) disarm() {
	bt.mu.Lock()
	defer bt.mu.Unlock()
	bt.targetCall = 0
	bt.entered = nil
	bt.release = nil
}

// A foreign refresh that holds initMu with a snapshot of the OLD registry must
// not re-publish its names after a rebuild swaps in a new registry.
//
// The names are cleared under initMu (clearStaleToolSourceNames in
// reconcileLocked and registerLiveMCPTools) before any MCP registration. A
// clear taken outside initMu, before ReconcileMCP, could be overwritten by a
// concurrent refresh, and this test fails if the clear moves there.
//
// Both rebuild paths are tested: a full reload (ReloadProviderAndConfig, whose
// ReconcileMCP takes initMu) and a single-agent rebuild (UpsertAgentFast,
// whose registerLiveMCPTools takes initMu).
//
// The single-agent rebuild uses a 1-agent loop to avoid a test-only priority
// inversion.  In production no path parks inside a ToolRegistry lock, so the
// shared pointer is harmless: registerSharedTools acquires and releases each
// ToolRegistry.mu in microseconds, and no production Name() blocks.  The test
// deliberately parks blockingNameTool.Name inside RegisterMCP, which holds
// ToolRegistry.mu for an indefinite time.  cloneAgents shares non-upserted
// agents' *AgentInstance pointers (and their *ToolRegistry), so
// rewireFastUpsertRegistry's registerSharedTools tries to acquire the same
// ToolRegistry.mu the parked foreign refresh holds — blocking the registry
// publish the test's require.Eventually waits for.
//
// Lock orders taken by each path (no cycle in production):
//
//	UpsertAgentFast:
//	  fastUpsertMu → ToolRegistry.mu (registerSharedTools, released)
//	    → al.mu.Lock (CAS publish, released) → initMu (registerLiveMCPTools)
//	    → al.mu.RLock → ToolRegistry.mu (registerServerTools)
//
//	refreshToolSource:
//	  refreshMu → initMu → al.mu.RLock (GetRegistry, released)
//	    → ToolRegistry.mu (RegisterMCP, released per tool)
//
// No path holds al.mu while acquiring ToolRegistry.mu, and no path holds
// ToolRegistry.mu while acquiring al.mu.  The test's indefinitely-held
// ToolRegistry.mu (from blockingNameTool) is what creates the stall.
//
// A 1-agent loop still covers the stale-name ordering: UpsertAgentFast calls
// registerLiveMCPTools (which takes initMu and runs clearStaleToolSourceNames)
// and then refreshToolSource.  The number of agents is irrelevant to that
// ordering — clearStaleToolSourceNames checks the captured registry against
// namesRegistry regardless.
//
// Sequence (forced deterministically):
//
//  1. Source supplies [sourced, blocker].  No initial refresh: the registries
//     hold neither tool.
//  2. A foreign refresh enters refreshToolSource, takes refreshMu, calls
//     Tools() (immediate), takes initMu.  toolSourceToolName (the names loop)
//     reads blocker.Name() on call 1 (immediate). GetRegistry() snapshots the
//     old registry.  The registration loop reaches blocker and calls
//     RegisterMCP → registerToolLocked → blocker.Name() on call 2 → parks.
//     The foreign refresh now holds refreshMu, initMu AND r.mu (the old
//     registry's ToolRegistry lock) — all on the old registry's objects.
//  3. A rebuild publishes a new registry, then ReconcileMCP or
//     registerLiveMCPTools blocks on initMu.
//  4. We release the blocker.  The foreign refresh finishes: registers both
//     tools on the old registry, publishes names {sourced, blocker} with
//     namesRegistry = old registry.  Releases initMu, refreshMu.
//  5. The rebuild's ReconcileMCP/registerLiveMCPTools gets initMu.
//     clearStaleToolSourceNames fires (namesRegistry = old ≠ captured registry =
//     new) and clears the names; if it did not, the names from step 4 would
//     survive.  The rebuild's refreshToolSource parks in Tools().
//  6. We register a colliding MCP tool on the new registry.  resolve(sourced)
//     must be deny, because step 5 cleared {sourced}.
func TestToolSource_ForeignRefreshDoesNotRepublishNamesForStaleRegistry(t *testing.T) {
	type rebuildCase struct {
		fn          func(*AgentLoop, providers.LLMProvider) error
		singleAgent bool // use a 1-agent loop to avoid ToolRegistry lock sharing
	}
	rebuilds := map[string]rebuildCase{
		"full reload": {fn: func(al *AgentLoop, provider providers.LLMProvider) error {
			return al.ReloadProviderAndConfig(context.Background(), provider, cloneCfg(t, al.GetConfig()))
		}},
		// 1-agent loop: avoids test-only priority inversion where
		// blockingNameTool holds ToolRegistry.mu indefinitely on the shared
		// (non-upserted) agent's pointer.  See the lock-order comment above.
		"single-agent rebuild": {
			fn: func(al *AgentLoop, provider providers.LLMProvider) error {
				_, err := al.UpsertAgentFast(cloneCfg(t, al.GetConfig()), testDefaultAgentID)
				return err
			},
			singleAgent: true,
		},
	}
	for name, rc := range rebuilds {
		t.Run(name, func(t *testing.T) {
			testForeignRefreshStaleRegistry(t, rc.fn, rc.singleAgent)
		})
	}
}

func testForeignRefreshStaleRegistry(t *testing.T, rebuild func(*AgentLoop, providers.LLMProvider) error, singleAgent bool) {
	t.Helper()
	t.Cleanup(tools.SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) {
		return config.ToolPolicyAsk, true
	}))
	sourced := &toolSourceTestTool{name: "mcp_src_k3f9_send"}
	blocker := &blockingNameTool{name: "mcp_src_k3f9_other"}
	source := newFakeToolSource(sourced, blocker)
	setToolSourceForTest(t, source)
	var al *AgentLoop
	var provider *mockProvider
	if singleAgent {
		al, provider = newToolSourceTestLoopSingleAgent(t)
	} else {
		al, provider = newToolSourceTestLoop(t)
	}
	// No initial refreshToolSource: registries hold no source tools, so the
	// foreign refresh's registration loop will call RegisterMCP for each tool.

	resolve := func(name string) string {
		return tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{}, name)
	}
	deny := string(config.ToolPolicyDeny)

	oldRegistry := al.GetRegistry()

	// Step 2: start the foreign refresh.  Arm the blocker to park on its
	// SECOND Name() call — that is, inside RegisterMCP (after GetRegistry
	// has already snapshotted the old registry).
	//
	// The names loop calls toolSourceToolName once per tool (call 1 for
	// blocker).  The per-agent registration loop calls RegisterMCP →
	// registerToolLocked → Name() (call 2 for the first agent that reaches
	// blocker).  targetCall = 2 parks inside the first agent's RegisterMCP.
	nameParked := make(chan struct{}, 1)
	nameRelease := make(chan struct{})
	blocker.arm(2, nameParked, nameRelease)

	foreignDone := make(chan struct{})
	go func() {
		al.refreshToolSource()
		close(foreignDone)
	}()
	select {
	case <-nameParked:
	case <-time.After(10 * time.Second):
		t.Fatal("the foreign refresh never parked inside RegisterMCP")
	}
	// The foreign refresh now holds refreshMu, initMu, and the first
	// agent's ToolRegistry r.mu (on the old registry's agent instance).
	// GetRegistry() was already called and snapshotted the old registry.

	// Step 3: start the rebuild.  It publishes a new registry, then
	// ReconcileMCP/registerLiveMCPTools blocks on initMu.
	rebuildToolsEntered := make(chan struct{}, 1)
	rebuildToolsRelease := make(chan struct{})

	rebuildDone := make(chan error, 1)
	go func() {
		rebuildDone <- rebuild(al, provider)
	}()

	// Wait for the rebuild to publish the new registry.
	require.Eventually(t, func() bool {
		return al.GetRegistry() != oldRegistry
	}, 10*time.Second, 5*time.Millisecond,
		"the rebuild never published a new registry")

	// Step 4: set up the Tools hooks for the rebuild's refreshToolSource
	// (it will park once it gets refreshMu, after the foreign refresh
	// releases it), then release the blocker.
	source.mu.Lock()
	source.toolsEntered = rebuildToolsEntered
	source.toolsBlock = rebuildToolsRelease
	source.mu.Unlock()
	blocker.disarm()

	close(nameRelease)
	<-foreignDone

	// Step 5: wait for the rebuild's refreshToolSource to enter Tools.
	// At this point ReconcileMCP/registerLiveMCPTools has finished (it ran
	// between the foreign refresh releasing initMu and the rebuild's
	// refreshToolSource).
	select {
	case <-rebuildToolsEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("the rebuild's refresh never entered Tools()")
	}

	// Step 6: register a colliding MCP tool on the new registry.
	newRegistry := al.GetRegistry()
	require.NotNil(t, newRegistry)
	for _, id := range newRegistry.ListAgentIDs() {
		agent, ok := newRegistry.GetAgent(id)
		require.True(t, ok)
		agent.Tools.RegisterMCP(&toolSourceTestTool{name: sourced.Name()})
	}
	require.Equal(t, deny, resolve(sourced.Name()),
		"a colliding MCP tool must resolve to deny while the rebuild's refresh is pending")

	// Let the rebuild finish.
	source.mu.Lock()
	source.toolsEntered = nil
	source.toolsBlock = nil
	source.mu.Unlock()
	close(rebuildToolsRelease)
	require.NoError(t, <-rebuildDone)

	// After the rebuild completes, sourced is held by the user's MCP tool
	// on the new registry, so it stays deny.
	require.Equal(t, deny, resolve(sourced.Name()),
		"a name held by another tool stays deny")
}

// A name whose registration keeps panicking on one agent stays without the
// default on every later refresh, not only the one that logs it.
func TestToolSource_RecurringRegistrationPanicStaysWithheld(t *testing.T) {
	t.Cleanup(tools.SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) {
		return config.ToolPolicyAsk, true
	}))
	sourced := &setterPanicsTool{toolSourceTestTool{name: "mcp_src_k3f9_send"}}
	setToolSourceForTest(t, newFakeToolSource(sourced))
	al, _ := newToolSourceTestLoop(t)
	toolSourceRegistries(t, al)["second"].SetMediaStore(media.NewFileMediaStore())
	for refresh := 1; refresh <= 3; refresh++ {
		al.refreshToolSource()
		require.Equal(t, string(config.ToolPolicyDeny),
			tools.ResolveEffectivePolicy(&tools.ToolPolicyCfg{}, sourced.Name()), "refresh %d", refresh)
	}
}
