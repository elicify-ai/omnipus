//go:build goolm && stdjson

package gateway

// S-03, last line (#1063, a rider of #1963): after the person sets all five tools of one
// external service to Allow, a real call by an agent to one of those tools runs without a card.
//
// Spec scenario S-03 (Person sets all tools of one external service), the lines this test follows:
//
//	"Given the External tools tab and service github with 5 tools at Ask"
//	"When the person chooses the github group's Set all → Allow"
//	"Then all 5 rows show Allow and"
//	"And a real call by an agent to one of those 5 tools then runs without a card (rider #1063)"
//
// The Saved banner of the third line belongs to the screen, which this Go test does not render
// (the end-to-end row of S-03 does); here the third line is read from what the save answers.
//
// The Chief Architect's riders ruling (decisions/2026-11-28-ca-1963-riders.md) keeps #1063 out
// of this package as a rider and names this scenario as the check: a pass closes the issue, a
// failure is a bug in this package. The request the screen sends is the one the end-to-end row
// of S-03 (tests/e2e/skills-tools.spec.ts) asserts: one PATCH to /api/v1/security/permissions
// carrying the five exact keys mcp_github_<tool> at allow. This test sends that same body through
// the real route table.
//
// How it drives the product. Everything is real except the network edge and the person: config
// load and save, the route table and its PATCH handler, the reload that follows a save
// (ReloadProviderAndConfig, which reconciles the MCP connections), the MCP manager and its
// registration, the loop turn, policy resolution and the approval gate. The service is a real
// MCP server over HTTP named github with the five tools of the end-to-end fixture, and it
// records which tool it was asked to run. The model is scripted: it loads the tool through
// ToolSearch, calls it once and then answers. The caller is a custom agent that holds the
// connector (binding id github, all tools).
//   - Auto-approve is switched OFF in the fixture (a fresh install ships it on). With it on, an
//     Ask can be settled without a card and zero cards would prove nothing.
//   - Rows A and B carry the claim: Set all -> Allow, then the call runs, with zero cards, and the
//     service saw exactly that one call. Row B also holds the service's own wildcard key
//     mcp_github_* at Ask (what adding a service writes, C-7); the exact keys must win over it.
//   - Rows C1 and C2 are the instrument: with the keys left at Ask the same call raises exactly one
//     card, so zero cards in A and B cannot be a world that has no gate at all.
//
// Limit: #1063 as filed (F1) was about the MCP management tools list_mcp_servers and
// add_mcp_server, and F2 about the REST route for the CLI token. This test is S-03's line for the
// tools of a service; F1 and F2 have their own tests (TestWU3MCPManagementAllowedPolicyMatchesDiscoveryAndRealExecution,
// TestWU3_1063_MCPToolsCallableByHolder, TestWU3CLITokenCanReadMCPServersREST).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

const (
	s03Service = "github"
	s03Caller  = "ext-caller"
	s03Reply   = "github call finished"
	s03Ran     = "github-ran:" // what every tool of the fake service answers, followed by the tool name
)

// The five tools of the service, named as the end-to-end fixture names them
// (tests/e2e/fixtures/skills-tools-native.ts, GITHUB_TOOLS). A tool's policy key is mcp_<service>_<tool>.
var s03Tools = []string{"list_issues", "get_issue", "create_issue", "add_comment", "list_repositories"}

func s03Key(tool string) string { return "mcp_" + s03Service + "_" + tool }

// s03Remote is the network edge: a real MCP server over HTTP that records which tool it was asked to run.
type s03Remote struct {
	url   string
	mu    sync.Mutex
	calls []string
}

func (r *s03Remote) called() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func newS03Remote(t *testing.T) *s03Remote {
	t.Helper()
	remote := &s03Remote{}
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: s03Service, Version: "1.0.0"}, nil)
	for _, name := range s03Tools {
		tool := name
		server.AddTool(&sdkmcp.Tool{Name: tool, InputSchema: json.RawMessage(`{"type":"object"}`)},
			func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
				remote.mu.Lock()
				remote.calls = append(remote.calls, tool)
				remote.mu.Unlock()
				return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: s03Ran + tool}}}, nil
			})
	}
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server },
		&sdkmcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	remote.url = srv.URL
	return remote
}

// s03Person is the person at the approval card: it records every card and answers as the row says.
type s03Person struct {
	mu      sync.Mutex
	approve bool
	cards   []agent.PolicyApprovalReq
}

func (p *s03Person) RequestApproval(_ context.Context, req agent.PolicyApprovalReq) (bool, string, bool) {
	p.mu.Lock()
	p.cards = append(p.cards, req)
	p.mu.Unlock()
	if p.approve {
		return true, "", false
	}
	return false, "user", false
}

func (p *s03Person) seen() []agent.PolicyApprovalReq {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]agent.PolicyApprovalReq(nil), p.cards...)
}

// s03World is the Given of S-03: the service connected, five tools at Ask, one agent holding the connector.
type s03World struct {
	home      string
	api       *restAPI
	routes    routeTable
	loop      *agent.AgentLoop
	provider  *testutil.ScenarioProvider
	remote    *s03Remote
	person    *s03Person
	reloads   *atomic.Int32
	reloadErr *atomic.Value // the cause of the last failed reload, as a string
	reload    func() error  // the reload that follows a save; a test may replace it
}

func newS03World(t *testing.T, serviceWildcardAsk, personApproves bool) *s03World {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	remote := newS03Remote(t)

	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.Defaults.MaxToolIterations = 10
	cfg.Tools.Exec.EnableProxy = false
	cfg.Sandbox.AutoApprove = false
	cfg.Tools.MCP.Enabled = true
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{s03Service: {Enabled: true, Type: "http", URL: remote.url}}
	for _, tool := range s03Tools {
		cfg.Sandbox.ToolPolicies[s03Key(tool)] = string(config.ToolPolicyAsk)
	}
	if serviceWildcardAsk {
		cfg.Sandbox.ToolPolicies["mcp_"+s03Service+"_*"] = string(config.ToolPolicyAsk)
	}
	toolCfg := coreagent.NewCustomAgentToolsCfg()
	toolCfg.MCP.Servers = []config.AgentMCPServerBinding{{ID: s03Service}}
	cfg.Agents.List = []config.AgentConfig{{ID: s03Caller, Name: s03Caller, Type: config.AgentTypeCustom, Tools: toolCfg}}

	first := s03Tools[0]
	provider := testutil.NewScenario().
		WithToolCall("ToolSearch", `{"names":["`+s03Key(first)+`"]}`).
		WithToolCall(s03Key(first), `{}`).
		WithText(s03Reply)
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	loop := mustAgentLoop(t, cfg, msgBus, provider)
	api := &restAPI{agentLoop: loop, homePath: home, reloadOutcome: &reloadOutcomeTracker{}}
	require.NoError(t, cfgfile.Save(api.configPath(), cfg))
	seedAgentEntities(t, home, cfg.Agents.List)

	// The real route table, authenticated by the env bearer exactly as a signed-in request is.
	t.Setenv(config.EnvConfig, api.configPath())
	t.Setenv("OMNIPUS_BEARER_TOKEN", permissionsTestBearer)
	routes := routeTable{}
	api.registerAdditionalEndpoints(routes)

	w := &s03World{
		home: home, api: api, routes: routes, loop: loop, provider: provider, remote: remote,
		person: &s03Person{approve: personApproves}, reloads: &atomic.Int32{}, reloadErr: &atomic.Value{},
	}
	// What the gateway does after a save: reload the config from disk and rebuild the running agents.
	w.reload = func() error {
		w.reloads.Add(1)
		loop.MarkReloadPending()
		defer loop.ClearReloadPending()
		seq := api.reloadOutcome.begin()
		next, err := config.LoadConfig(api.configPath())
		if err == nil {
			err = populateAgentsListFromEntityStoreStrict(next, home)
		}
		if err == nil {
			err = loop.ReloadProviderAndConfig(context.Background(), provider, next)
		}
		if err != nil {
			w.reloadErr.Store(err.Error())
		}
		api.reloadOutcome.finish(seq, err, api.reloadOutcome.markConfigRead())
		return nil
	}
	loop.SetReloadFunc(func() error { return w.reload() })
	loop.SetToolApprover(w.person)
	// What the gateway does at boot (gateway.go, SetCentralMCPRegistries): the central registries, so the
	// service's tools are also listed where the External tools tab reads them, as in the other MCP fixtures here.
	loop.SetCentralMCPRegistries(tools.NewMCPRegistry(), tools.NewBuiltinRegistry())

	require.NoError(t, loop.ReconcileMCP(context.Background()), "instrument: the service connects")
	w.requireToolsRegistered(t)
	return w
}

// requireToolsRegistered is the instrument that the real service is connected with its five tools and
// that they are registered for the caller (the running roster, which a reload rebuilds).
func (w *s03World) requireToolsRegistered(t *testing.T) {
	t.Helper()
	status, toolCount, cause := w.loop.MCPServerStatus(s03Service)
	require.Equal(t, "connected", status, "instrument: the service is connected (last connect error: %q)", cause)
	require.Equal(t, len(s03Tools), toolCount, "instrument: the central registry lists the service's five tools")
	inst, ok := w.loop.GetRegistry().GetAgent(s03Caller)
	require.True(t, ok, "instrument: the caller is in the running roster")
	for _, tool := range s03Tools {
		_, registered := inst.Tools.GetIncludingHidden(s03Key(tool))
		require.True(t, registered, "instrument: the service's tool %s is registered for the caller", tool)
	}
}

func (w *s03World) requirePolicy(t *testing.T, want, why string) {
	t.Helper()
	for _, tool := range s03Tools {
		policy, known := w.loop.ResolveRegisteredToolPolicy(s03Caller, s03Key(tool))
		require.True(t, known, "the caller is known to the policy resolver")
		require.Equal(t, want, policy, "%s: %s", why, s03Key(tool))
	}
}

// setAllAllow is the person's Set all -> Allow on the github group, as the screen sends it.
func (w *s03World) setAllAllow(t *testing.T) {
	t.Helper()
	w.requirePolicy(t, "ask", "Given: the tool is at Ask for the agent that will call it")
	policies := make(map[string]string, len(s03Tools))
	for _, tool := range s03Tools {
		policies[s03Key(tool)] = "allow"
	}
	raw, err := json.Marshal(map[string]any{"policies": policies})
	require.NoError(t, err)
	before := w.reloads.Load()
	oldRoster := w.loop.GetRegistry()
	rec := patchPermissions(t, w.api, w.routes, string(raw))
	cause, _ := w.reloadErr.Load().(string)
	require.Equal(t, http.StatusOK, rec.Code, "the one save request is accepted; body=%s reload cause=%q", rec.Body.String(), cause)
	require.NotSame(t, oldRoster, w.loop.GetRegistry(), "instrument: the save rebuilt the running roster, not a patch of the old one")
	require.False(t, w.api.reloadOutcome.lastFailed(), "instrument: the reload outcome recorded no failure")

	// Then: all five rows show Allow in what the save answers.
	var saved map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	stored, ok := saved["policies"].(map[string]any)
	require.True(t, ok, "the answer carries the stored policies: %s", rec.Body.String())
	for _, tool := range s03Tools {
		assert.Equal(t, "allow", stored[s03Key(tool)], "Then: the row for %s shows Allow", tool)
	}
	assert.Equal(t, before+1, w.reloads.Load(), "the save reloaded the running agents once")
	assert.False(t, w.loop.SessionAutoApprove(""), "instrument: Auto-approve is still off after the reload")

	// The running agent now holds the tools again and resolves each one to Allow.
	w.requireToolsRegistered(t)
	w.requirePolicy(t, "allow", "Then: the running agent resolves the tool to Allow")
}

// turn is the one scripted turn: load the tool, call it, answer.
func (w *s03World) turn(t *testing.T, name string) string {
	t.Helper()
	reply, err := w.loop.ProcessDirectAs(context.Background(), s03Caller, "list the open issues on github", "s03-"+name)
	require.NoError(t, err)
	return reply
}

// modelSaw is every tool message the model was sent over the turn, joined.
func (w *s03World) modelSaw() string {
	var seen []string
	for _, messages := range w.provider.AllRequests() {
		for _, message := range messages {
			if message.Role == "tool" {
				seen = append(seen, message.Content)
			}
		}
	}
	return strings.Join(seen, "\n")
}

func TestS03_ExternalToolSetToAllowRunsWithoutACard(t *testing.T) {
	first := s03Tools[0]
	for _, tc := range []struct {
		name             string
		wildcardAsk      bool
		setAll           bool
		approve          bool
		wantCards        int
		wantServiceCalls []string
	}{
		{"A: five keys at Ask, Set all to Allow, the call runs without a card", false, true, false, 0, []string{first}},
		{"B: service key also at Ask, Set all to Allow, the exact keys win, no card", true, true, false, 0, []string{first}},
		{"C1: left at Ask (instrument), the person refuses, one card, the call does not run", false, false, false, 1, nil},
		{"C2: left at Ask (instrument), the person approves, one card, the call runs", false, false, true, 1, []string{first}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newS03World(t, tc.wildcardAsk, tc.approve)
			if tc.setAll {
				w.setAllAllow(t)
			} else {
				w.requirePolicy(t, "ask", "Given: the tool is at Ask")
			}

			reply := w.turn(t, "row")
			assert.Equal(t, s03Reply, reply, "the scripted turn ran to its last reply")

			cards := w.person.seen()
			require.Len(t, cards, tc.wantCards,
				"cards raised for the one call to %s (Allow: none, Ask: exactly one): %+v", s03Key(first), cards)
			if tc.wantCards == 1 {
				assert.Equal(t, s03Key(first), cards[0].ToolName, "the card is for the service's tool")
				assert.Equal(t, s03Caller, cards[0].AgentID, "the card is the caller's call")
			}
			assert.Equal(t, tc.wantServiceCalls, w.remote.called(),
				"the service itself saw exactly these calls (a real network call, not a reply made up by the loop)")
			if len(tc.wantServiceCalls) == 1 {
				assert.Contains(t, w.modelSaw(), s03Ran+first, "the model was handed what the service answered")
			} else {
				assert.NotContains(t, w.modelSaw(), s03Ran, "no service answer reached the model")
			}
		})
	}
}
