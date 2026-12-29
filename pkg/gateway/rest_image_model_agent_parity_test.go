package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

const laneB2ImageParityAgent = "picture-parity-main"
const laneB2ParityReply = "Fixture turn completed."
const laneB2ParityRouterRow = `{"provider":"openrouter","name":"OpenRouter","list_failed":false,"models":[{"id":"fixture/router-image","name":"Router fixture"}]}`

// Only the LLM is scripted. It records the actual offered tools and the
// actual product result delivered back to the LLM, keyed to this turn's call.
type laneB2ImageParityLLM struct {
	mu      sync.Mutex
	call    providers.ToolCall
	calls   int
	offered map[string]string
	result  string
}

func (*laneB2ImageParityLLM) GetDefaultModel() string { return "scripted-model" }

func (p *laneB2ImageParityLLM) Chat(_ context.Context, messages []providers.Message, defs []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.calls == 1 {
		p.offered = make(map[string]string, len(defs))
		for _, d := range defs {
			p.offered[d.Function.Name] = d.Function.Description
		}
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{p.call}}, nil
	}
	if p.calls != 2 {
		return nil, fmt.Errorf("parity fixture: unexpected model call %d", p.calls)
	}
	for _, m := range messages {
		if m.Role == "tool" && m.ToolCallID == p.call.ID {
			p.result = m.Content
		}
	}
	return &providers.LLMResponse{Content: laneB2ParityReply}, nil
}

type laneB2ImageParity struct {
	*laneB2ImageRESTFixture
	llm       *laneB2ImageParityLLM
	sessionID string
	turn      int
	loads     atomic.Int32
}

func newLaneB2ImageParity(t *testing.T) *laneB2ImageParity {
	t.Helper()
	withEdition(t, config.EditionCore)
	// The legacy text listing uses the fixture catalogue's local Ollama
	// protocol and the same loopback /api/tags stub as the entitlement tests.
	// Keep the picture provider IDs and inject the shared picture list itself;
	// overriding api_base on a hosted row would make it ineligible for pictures.
	upstream := newEntitlementStub(t, "parity-text-fixture")
	endpoint := upstream.srv.URL
	document := fmt.Sprintf(`{"schema_version":"2.0.0","version":"v2026.12.28","updated_at":"2026-12-28T00:00:00Z","source":"models.dev@0123456789abcdef0123456789abcdef01234567","default_resize_limits":{"long_edge_px":7680,"max_bytes":10485760},"providers":[{"id":"openrouter","name":"OpenRouter","company":"OpenRouter","api":%q,"protocol":"ollama","tier":"standard","env":["OPENROUTER_API_KEY"],"auth_methods":["api_key"],"models":[]},{"id":"minimax-coding-plan","name":"MiniMax","company":"MiniMax","api":%q,"protocol":"ollama","tier":"standard","env":["MINIMAX_API_KEY"],"auth_methods":["api_key"],"models":[]}]}`, endpoint, endpoint)
	localCatalog, err := catalog.NewCatalog([]byte(document))
	require.NoError(t, err)
	installProbeCatalog(t, localCatalog)

	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", laneB2Bearer)
	t.Setenv(laneB2OpenRouterRef, "")
	t.Setenv(laneB2MiniMaxRef, "")
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.Defaults.MaxToolIterations = 10
	cfg.Agents.List = []config.AgentConfig{{ID: laneB2ImageParityAgent, Name: "Picture parity", Type: config.AgentTypeCustom, Tools: coreagent.NewCustomAgentToolsCfg()}}
	cfg.Providers = []*config.ModelConfig{laneB2ImageProvider("openrouter", "router-chat-fixture", laneB2OpenRouterRef), laneB2ImageProvider("minimax-coding-plan", "minimax-chat-fixture", laneB2MiniMaxRef)}
	// Agent policy (the real grant below) still decides whether these are
	// offered. The visibility preference controls only discovery vs full.
	offerToolLevels(cfg, "set_config", "list_models")
	seedRoutingAgentEntities(t, home, cfg.Agents.List)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), marshalConfigForDisk(t, cfg), 0o600))
	script := &laneB2ImageParityLLM{}
	loop := mustAgentLoop(t, cfg, bus.NewMessageBus(), script)
	store := newUnlockedStore(t, home)
	t.Cleanup(store.Close)
	require.NoError(t, store.Set(laneB2OpenRouterRef, "parity-fixture-only-router"))
	require.NoError(t, store.Set(laneB2MiniMaxRef, "parity-fixture-only-minimax"))
	api := &restAPI{agentLoop: loop, homePath: home, credStore: store, providerCatalog: localCatalog}
	reg := &laneB2ImageRegistrar{mux: http.NewServeMux(), exact: make(map[string]bool)}
	api.registerAdditionalEndpoints(reg)
	p := &laneB2ImageParity{laneB2ImageRESTFixture: &laneB2ImageRESTFixture{api: api, reg: reg}, llm: script}
	api.imageModels = providers.NewImageModels(func(_ context.Context, _ string) ([]images.Model, error) {
		p.loads.Add(1)
		return []images.Model{{ID: "fixture/router-image", Name: "Router fixture"}}, nil
	})
	p.wireTools()
	loop.SetReloadFunc(func() error {
		if refreshErr := api.refreshConfigAndRewireServices(api.configPath()); refreshErr != nil {
			return refreshErr
		}
		return loop.ReloadProviderAndConfig(t.Context(), script, loop.GetConfig())
	})
	meta, err := loop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", laneB2ImageParityAgent)
	require.NoError(t, err)
	p.sessionID = meta.ID
	return p
}

func (p *laneB2ImageParity) grant(t *testing.T, names ...string) {
	t.Helper()
	policies := fullBuiltinPolicyMap("deny")
	// Skill permissions belong to each skill on the Skills tab; a complete
	// tool map leaves Skill out.
	delete(policies, "Skill")
	for _, n := range names {
		policies[n] = "allow"
	}
	overrideNames := make([]string, 0, len(policies))
	for name := range policies {
		overrideNames = append(overrideNames, name)
	}
	sort.Strings(overrideNames)
	body, err := json.Marshal(map[string]any{
		"builtin": map[string]any{"policies": policies}, "override_names": overrideNames,
	})
	require.NoError(t, err)
	r := revisionedAgentMutationRequest(t, p.api, "/api/v1/agents/"+laneB2ImageParityAgent+"/tools", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.api.HandleAgents(w, withReAuthAdmin(t, p.api, r))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var reply gen.AgentToolsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
	require.Equal(t, new(gen.AgentToolsResponseAgentTypeMain), reply.AgentType)
}

func (p *laneB2ImageParity) invoke(t *testing.T, name string, args map[string]any, granted bool) map[string]json.RawMessage {
	t.Helper()
	p.turn++
	input, err := json.Marshal(args)
	require.NoError(t, err)
	p.llm.mu.Lock()
	call := providers.ToolCall{ID: fmt.Sprintf("picture-parity-call-%d", p.turn), Function: &providers.FunctionCall{Name: name, Arguments: string(input)}}
	p.llm.call, p.llm.calls, p.llm.result = call, 0, ""
	p.llm.mu.Unlock()
	msg := fmt.Sprintf("Run the named picture settings fixture step %d", p.turn)
	reply, err := p.api.agentLoop.ProcessScheduled(t.Context(), laneB2ImageParityAgent, p.sessionID, msg, "webchat", "picture-parity-chat")
	require.NoError(t, err)
	require.Equal(t, laneB2ParityReply, reply)
	p.llm.mu.Lock()
	defer p.llm.mu.Unlock()
	require.Equal(t, 2, p.llm.calls, "first call proposes the tool; second receives the matching tool result")
	description, offered := p.llm.offered[name]
	require.Equal(t, granted, offered, "offer to the ordinary Main agent: %s", name)
	var result map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(p.llm.result), &result), p.llm.result)
	if !granted {
		var denied gen.PermissionDenied
		require.NoError(t, json.Unmarshal([]byte(p.llm.result), &denied))
		require.Equal(t, "permission_denied", denied.Error)
		require.Equal(t, "policy_denied", denied.Reason)
		require.Equal(t, name, denied.Tool)
		return result
	}
	require.NotContains(t, result, "error", p.llm.result)
	if name == "set_config" {
		require.Contains(t, description, laneB2ImagePairKey)
		require.Contains(t, description, "list_models")
		require.JSONEq(t, `false`, string(result["requires_restart"]))
	} else {
		require.Contains(t, description, "image_model")
		require.Contains(t, description, "image_models")
	}
	return result
}

// T-15 / S-33: explicit grants make the two actual tools available to
// the same Main agent, then changes propagate in both directions in the same
// already-open chat. Neither the central tool registry nor a fake tool is
// invoked directly in this test.
func TestImageModel_AgentAndRESTParity(t *testing.T) {
	p := newLaneB2ImageParity(t)
	p.requireRoute(t, laneB2ImageModelPath)
	p.requireRoute(t, laneB2ImageModelsPath)
	const typed = "typed/from-agent"
	const browser = "typed/from-settings"
	pair := func(model string) map[string]any { return map[string]any{"provider": "openrouter", "model": model} }
	sets := func(key string, value any) { p.invoke(t, "set_config", laneB2SetConfigArgs(key, value), true) }
	assertREST := func(model string) {
		t.Helper()
		w := p.request(http.MethodGet, laneB2ImageModelPath, "")
		if model == "" {
			require.Equal(t, "no image model", laneB2ImageError(t, w, http.StatusNotFound).Error)
			p.expectDisk(t, "", "")
			return
		}
		laneB2ImageExpectModel(t, w, "openrouter", model, "ready", "")
		p.expectDisk(t, "openrouter", model)
	}
	assertAgent := func(model, filter, groups string, extraLoad int32) {
		t.Helper()
		args := map[string]any{}
		if filter != "" {
			args["provider"] = filter
		}
		before := p.loads.Load()
		r := p.invoke(t, "list_models", args, true)
		if model == "" {
			require.JSONEq(t, `null`, string(r["image_model"]))
		} else {
			require.JSONEq(t, fmt.Sprintf(`{"provider":"openrouter","model":%q,"state":"ready"}`, model), string(r["image_model"]))
		}
		require.JSONEq(t, groups, string(r["image_models"]))
		require.Equal(t, before+extraLoad, p.loads.Load(), "filter must apply before the live list is asked")
	}
	const all = `[` + laneB2ParityRouterRow + `,` + laneB2ListMiniMax + `]`
	const fixed = `[` + laneB2ListMiniMax + `]`
	const router = `[` + laneB2ParityRouterRow + `]`
	assertREST("")
	before := p.raw(t)
	p.invoke(t, "set_config", laneB2SetConfigArgs(laneB2ImagePairKey, pair(typed)), false)
	p.invoke(t, "list_models", map[string]any{}, false)
	require.Equal(t, before, p.raw(t), "ungranted write must not touch the disk")
	require.Zero(t, p.loads.Load(), "ungranted reader did not invoke the picture list")
	p.grant(t, "list_models")
	before = p.raw(t)
	p.invoke(t, "set_config", laneB2SetConfigArgs(laneB2ImagePairKey, pair(typed)), false)
	require.Equal(t, before, p.raw(t), "granting the reader does not also grant the writer")
	assertAgent("", "minimax-coding-plan", fixed, 0)
	p.grant(t, "set_config", "list_models")
	assertAgent("", "", all, 1)
	sets(laneB2ImagePairKey, pair(typed))
	assertREST(typed)
	sets(laneB2ImageModelKey, "typed/leaf")
	assertREST("typed/leaf")
	sets("agents.defaults", map[string]any{"image_creation_model": map[string]any{"model": "typed/section"}})
	assertREST("typed/section")
	sets(laneB2ImagePairKey, nil)
	assertREST("")
	laneB2ImageExpectModel(t, p.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, "openrouter", browser)), "openrouter", browser, "ready", "")
	assertAgent(browser, "", all, 1)
	assertAgent(browser, "minimax-coding-plan", fixed, 0)
	assertAgent(browser, "openrouter", router, 1)
	w := p.request(http.MethodGet, laneB2ImageModelsPath, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, `{"groups":`+all+`}`, w.Body.String())
	removed := p.request(http.MethodDelete, laneB2ImageModelPath, "")
	require.Equal(t, http.StatusNoContent, removed.Code, removed.Body.String())
	assertAgent("", "", all, 1)
}
