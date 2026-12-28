package agent

// browser_agent_deleted_reload_test.go — S-017.20 (FR-017, "the agent is
// deleted") at its real seam.
//
// A deletion is not only the turn ending: it triggers a RELOAD OF THE
// CONFIGURATION, and A24 binds what that reload may do — "A reload of the
// configuration (saved setting, deleted agent) keeps a workspace's running
// browser, with its tabs and the person's wheel, as long as nothing has
// changed that the browser itself was started with (browser section, port,
// address rules, folder)."
//
// The row, so: the person's browser with a tab and the wheel held, the
// agent with a tab of its own, then the agent is deleted — modelled as the
// same ReloadProviderAndConfig pass a deletion runs (only Agents.List
// changes; nothing the browser was started with changes) plus the turn's
// end that the session stop causes. Expected per spec and A24: the agent's
// own tab goes; the person's tabs and wheel stay on the SAME, still-running
// browser.
//
// Set-up note: this row first used a workspace that existed nowhere
// and deleted its only member — the program rightly closes the browser of a
// workspace nothing claims any more, so the row was red on its own set-up.
// The row now runs on a real workspace whose team holds the deleted agent
// and a second member that stays, which is the premise the spec row makes:
// an agent of a living workspace is deleted, and the person's browser is
// not the deleted agent's property.
//
// Real Chrome: the row's premise is real tabs in both tab sets. The browser
// comes from the loop's own configuration section (tools.browser), with the
// machine's real binary as exec_path; a machine without Chrome fails this
// row loudly — a gate that did not run answers nothing.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// reloadResolver is the ManagerResolver this row needs: it hands every call
// one manager and one HOME tab set (the person's registry the workspace's
// operator set, the agent's registry its transcript's set) — the same shape
// the parity harness's fixed resolvers give, built here because the parity
// ones are pkg/tools/browser test-internal.
type reloadResolver struct {
	mgr  *browser.BrowserManager
	key  browser.BrowsingKey
	home browser.TabOwner
}

func (r *reloadResolver) ManagerFor(context.Context) (*browser.BrowserManager, browser.BrowsingKey, browser.TabOwner, error) {
	return r.mgr, r.key, r.home, nil
}

func TestParity_S017_20_AgentDeletedReloadKeepsPersonsBrowser(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	// A real workspace the wiring can resolve, whose team holds the agent the
	// row deletes AND a second member that stays: a workspace's browser is
	// the person's, and it lives as long as the workspace exists and someone
	// on its team can still claim it (the row used a workspace that
	// existed nowhere and deleted its only member — the program rightly
	// closed the browser of a workspace nothing claims any more).
	provisionTestWorkspace(t, "s017-20-workspace", "s017-20-agent", "s017-20-keeper")
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.List = []config.AgentConfig{
		{
			ID:    "s017-20-agent",
			Name:  "S017 20 Agent",
			Type:  config.AgentTypeCustom,
			Tools: coreagent.NewCustomAgentToolsCfg(),
		},
		{
			ID:    "s017-20-keeper",
			Name:  "S017 20 Keeper",
			Type:  config.AgentTypeCustom,
			Tools: coreagent.NewCustomAgentToolsCfg(),
		},
	}
	// The row's browser comes from the loop's own configuration section —
	// the same settings a reload compares (BrowserManager.SameSetup), so the
	// reload below that changes only Agents.List keeps the running browser
	// with its tabs and the person's wheel (A24). Run 7's lesson, the other
	// direction: a test-installed factory does not survive the reload — the
	// loop re-mints its factory on every reload, and SameSetup then rightly
	// replaces a manager whose settings differ from the configuration's.
	cfg.Tools.Browser.ExecPath = parityS022ChromePath(t)
	cfg.Tools.Browser.PageTimeoutSec = 15
	// The row's pages answer on the loopback; the address exemption goes the
	// way the loop itself reads it — the allow list counts only with the
	// protection on (the SEC-24 merge into one checker).
	cfg.Sandbox.SSRF.Enabled = true
	cfg.Sandbox.SSRF.AllowInternal = []string{"127.0.0.1", "localhost", "c.localhost"}
	provider := &mockProvider{} // Paid transport edge only; no model is called.
	loop := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() {
		loop.Stop()
		loop.Close()
	})

	key := browserTestKey(t, "s017-20-workspace")
	mgr, err := loop.BrowserManagerForKey(context.Background(), key)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)

	srv := browserpages.Start(t)
	regPerson, regAgent := tools.NewToolRegistry(), tools.NewToolRegistry()
	require.NoError(t, browser.RegisterTools(regPerson,
		&reloadResolver{mgr: mgr, key: key, home: browser.TabOwnerWorkspace()}, true, t.TempDir(), true))
	agentHome, err := browser.TabOwnerSession("s017-20-agent-chat")
	require.NoError(t, err)
	require.NoError(t, browser.RegisterTools(regAgent,
		&reloadResolver{mgr: mgr, key: key, home: agentHome}, true, t.TempDir(), true))

	exec := func(t *testing.T, reg *tools.ToolRegistry, turn, name string, args map[string]any) *tools.ToolResult {
		t.Helper()
		ctx := tools.WithSessionKey(context.Background(), "webchat:s017-20")
		return reg.ExecuteWithContext(tools.WithTurnID(ctx, turn), name, args, "", "", nil)
	}

	// Premise: the person's tab; the wheel held; the agent's own tab.
	res := exec(t, regPerson, "s017-20-person-turn", "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.True(t, mgr.Live().TakeControl(mgr.OperatorSessionID(), "human-viewer"),
		"the person holds the wheel")
	t.Cleanup(func() {
		mgr.Live().ReleaseControl(mgr.OperatorSessionID(), "human-viewer")
		mgr.Live().ReleaseAllStoodDown()
	})
	res = exec(t, regAgent, "s017-20-agent-turn", "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "the agent's own tab opens while the person drives; got: %s", res.ForLLM)

	// The agent is deleted: the SAME reload of the configuration that a
	// deletion triggers, with only Agents.List changed — nothing the browser
	// itself was started with. The workspace's other member stays, so the
	// workspace keeps its live claim on the browser.
	next, err := cfg.Clone()
	require.NoError(t, err)
	next.Agents.List = next.Agents.List[:1]
	require.NoError(t, loop.ReloadProviderAndConfig(context.Background(), provider, next),
		"the real deletion reload")

	// A24: the workspace's running browser is KEPT — the same manager, still
	// started, with its tabs and the person's wheel.
	require.Contains(t, loop.BrowserManagers(), mgr,
		"the same manager stays registered for the workspace after the reload")
	require.True(t, mgr.Started(), "the person's browser keeps running")
	require.True(t, mgr.Live().IsControlled(mgr.OperatorSessionID()), "the person keeps the wheel")
	state, tabs, _, err := mgr.ListTabsState(mgr.OperatorSessionID())
	require.NoError(t, err, "the person's tab set is readable after the reload")
	require.Equal(t, browser.TabStateOpen, state, "the person's tab set stays")
	require.NotEmpty(t, tabs, "the person's tabs stay")

	// The deleted agent's sessions stop and its turn ends: its own tab goes.
	mgr.EndTurn("s017-20-agent-turn")
	res = exec(t, regAgent, "s017-20-agent-turn", "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "/a", "the deleted agent's own tab is gone")
}
