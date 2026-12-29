package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// The browser refuses internal addresses also when the general address check is off,
// as it is by default. So the addresses a person allows must count for it then too.
func TestBrowserAllowedAddresses_WithTheGeneralCheckOff(t *testing.T) {
	const previewURL = "http://localhost:54321/preview/agent/token/"
	allow := func(addresses ...string) func(*config.Config) {
		return func(c *config.Config) { c.Sandbox.SSRF.AllowInternal = addresses }
	}
	for _, path := range configPublishPaths {
		t.Run(path.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				_, _ = io.WriteString(w, "internal")
			}))
			defer srv.Close()
			cfg := minimalTestConfig(t)
			require.False(t, cfg.Sandbox.SSRF.Enabled, "the premise: the general check is off")
			cfg.Gateway.Port = 54321
			al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
			t.Cleanup(func() {
				if err := releaseSharedSessionStore(al.GetSessionStore()); err != nil {
					t.Errorf("close shared session store: %v", err)
				}
			})
			open := func() *browser.BrowserManager {
				mgr, outcome := al.BrowserManagerForAgent(context.Background(), al.GetRegistry().ListAgentIDs()[0], "")
				require.Equal(t, BrowserResolveOK, outcome)
				return mgr
			}
			running := open()
			agent, ok := al.GetRegistry().GetAgent(al.GetRegistry().ListAgentIDs()[0])
			require.True(t, ok)
			fetch, ok := agent.Tools.Get("fetch_url")
			require.True(t, ok)

			check := func(when string, allowed bool) {
				t.Helper()
				err := running.ValidateURL(context.Background(), srv.URL)
				if allowed {
					assert.NoError(t, err, when)
				} else {
					assert.True(t, security.IsBlockedAddress(err), "%s: got %v", when, err)
				}
				assert.True(t, security.IsBlockedAddress(running.ValidateURL(context.Background(), "http://10.1.2.3/")),
					"%s: an address that is not in the list", when)
				assert.True(t, security.IsBlockedAddress(running.ValidateURL(context.Background(), "http://169.254.169.254/")),
					"%s: an address that is not in the list", when)
				assert.NoError(t, running.ValidateURL(context.Background(), previewURL), when)
				assert.Same(t, running, open(), "%s: a changed list closes no browser", when)

				// Everything else goes on as before.
				assert.Nil(t, GetSSRFChecker(al), when)
				res := fetch.Execute(context.Background(), map[string]any{"url": srv.URL})
				assert.True(t, res.IsError, "%s: the page fetch has its own list; got: %s", when, res.ForLLM)
				assert.Zero(t, hits.Load(), "%s: a page fetch arrived", when)
			}
			check("nothing allowed", false)
			path.publish(t, al, allow("127.0.0.1"))
			check("allowed while in use", true)
			path.publish(t, al, allow())
			check("taken out again", false)
			path.publish(t, al, func(c *config.Config) { c.Sandbox.EgressAllowCIDRs = []string{"127.0.0.0/8"} })
			check("allowed by the second list", true)
		})
	}
}

func TestBrowserAllowedAddresses_AllowedAtStart(t *testing.T) {
	cfg := minimalTestConfig(t)
	cfg.Sandbox.SSRF.AllowInternal = []string{"10.1.2.3"}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &mockProvider{})
	t.Cleanup(func() {
		if err := releaseSharedSessionStore(al.GetSessionStore()); err != nil {
			t.Errorf("close shared session store: %v", err)
		}
	})
	mgr, outcome := al.BrowserManagerForAgent(context.Background(), al.GetRegistry().ListAgentIDs()[0], "")
	require.Equal(t, BrowserResolveOK, outcome)
	assert.NoError(t, mgr.ValidateURL(context.Background(), "http://10.1.2.3/"))
	assert.True(t, security.IsBlockedAddress(mgr.ValidateURL(context.Background(), "http://10.1.2.4/")))
}

// The same in a real browser: the open tabs stay as they are.
func TestBrowserAllowedAddresses_OpenTabsStay(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	provisionTestWorkspace(t, "addresses-workspace", "addresses-agent")
	cfg := config.DefaultConfig()
	require.False(t, cfg.Sandbox.SSRF.Enabled, "the premise: the general check is off")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.List = []config.AgentConfig{{
		ID: "addresses-agent", Name: "Addresses", Type: config.AgentTypeCustom, Tools: coreagent.NewCustomAgentToolsCfg(),
	}}
	cfg.Tools.Browser.ExecPath = parityS022ChromePath(t)
	cfg.Tools.Browser.PageTimeoutSec = 15
	cfg.Sandbox.SSRF.AllowInternal = []string{"localhost"}
	provider := &mockProvider{}
	loop := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	t.Cleanup(func() { loop.Stop(); loop.Close() })
	key := browserTestKey(t, "addresses-workspace")
	mgr, err := loop.BrowserManagerForKey(context.Background(), key)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	registry := tools.NewToolRegistry()
	require.NoError(t, browser.RegisterTools(registry,
		&reloadResolver{mgr: mgr, key: key, home: browser.TabOwnerWorkspace()}, true, t.TempDir(), true))
	call := func(name string, args map[string]any) *tools.ToolResult {
		ctx := tools.WithTurnID(tools.WithSessionKey(context.Background(), "webchat:addresses"), "addresses-turn")
		return registry.ExecuteWithContext(ctx, name, args, "", "", nil)
	}
	save := func(addresses ...string) {
		next, err := loop.GetConfig().Clone()
		require.NoError(t, err)
		next.Sandbox.SSRF.AllowInternal = addresses
		require.NoError(t, loop.ReloadProviderAndConfig(context.Background(), provider, next))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "<!doctype html><title>Page</title><p>%s</p>", r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	const refused = "is refused by the address protection"

	res := call("browser_navigate", map[string]any{"url": strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/first"})
	require.False(t, res.IsError, res.ForLLM)
	res = call("browser_evaluate", map[string]any{"js": "window.stays = 'typed by a person'"})
	require.False(t, res.IsError, res.ForLLM)
	res = call("browser_open_tab", map[string]any{"url": srv.URL + "/second"})
	require.True(t, res.IsError, "not in the list")
	require.Contains(t, res.ForLLM, refused)
	stays := func() {
		t.Helper()
		require.Contains(t, loop.BrowserManagers(), mgr)
		page := call("browser_evaluate", map[string]any{"js": "window.stays"})
		require.Contains(t, page.ForLLM, "typed by a person", "the open page is still the same one")
	}
	stays()

	save("localhost", "127.0.0.1")
	stays()
	res = call("browser_navigate", map[string]any{"url": srv.URL + "/second"})
	require.False(t, res.IsError, "the saved address counts at once; got: %s", res.ForLLM)
	res = call("browser_evaluate", map[string]any{"js": "window.stays = 'typed by a person'"})
	require.False(t, res.IsError, res.ForLLM)

	save("localhost")
	stays()
	res = call("browser_navigate", map[string]any{"url": srv.URL + "/third"})
	require.True(t, res.IsError, "taken out again")
	require.Contains(t, res.ForLLM, refused)
	stays()
}
