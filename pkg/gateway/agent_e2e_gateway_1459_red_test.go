package gateway

// RED test for epic #1459 lane C: the scripted end-to-end run through the
// gateway. Spec: docs/internal/specs/agent-definition-read-1459-spec.md
// section 9 test 38 (TestE2E_OmnipusReadsJimThenChangesFallback), tracing
// BDD-01 (full read: every asserted field equals the stored value) and BDD-10
// (the update reply carries the chain a following get_agent returns). The
// spec's own note: "an agent run through the gateway on a test config; real
// model not required (tool calls scripted)".
//
// The round-0 form of this file was a BLOCKED placeholder claiming no scripted
// agent-turn harness exists. One does: the WU-4 secret-card test drives a real
// AgentLoop.Run turn over the WebSocket handler with a scripted provider
// (secret_card_turn_red_test.go). This file replaces the placeholder with that
// harness, so the placeholder's "no harness" premise is gone.
//
// Oracles, in order of the turn:
//
//   - Call 1 get_agent ["all"] on the D-3 before-state: BDD-01 — id, the
//     seeded revision, name, soul (free text returned as stored, Q3 = A), the
//     stored model leaves, the exact stored fallback list, reasoning_effort
//     null (2.3a unset row) and the CA pin (subagents always present with
//     allow_agents [] when none).
//   - Call 2 update_agent with D-3 row 1's fallback_models (openai/m2,
//     openrouter/m3): the receipt revision differs from the seeded one, the
//     changed field is named, and the reply chain matches D-3 row 1 + D-3a
//     row by row.
//   - Call 3 get_agent ["model_chain"]: the following get matches the same
//     D-3a facts asserted independently, reads the receipt revision, and —
//     no intervening change — the reply and get chains are then equal.
//   - The store on disk holds exactly the two updated fallbacks at the
//     receipt revision (persistence, not a reply-only fact).
//
// Every expected value below is written from D-3/D-3a and the CA pins, never
// read off the output. The D-3a catalogue membership is installed here (this
// package cannot see systools_test's fixture) with the same membership the
// D-3 header states: anthropic offers m1 (image); openai offers m1 and m2
// (text-only); openrouter offers m3 as a configured model with no catalogue
// model entry, so its capability is unknown (accepts_images null).
import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// D-3a fixture slugs (this package's copy of the D-3 slugs: m1, m2, m3).
const (
	d3gwM1 = "claude-fable-5" // catalogue model under anthropic (image) and openai (text-only)
	d3gwM2 = "gpt-3.5-turbo"  // catalogue model under openai, text-only
	d3gwM3 = "or3-unknown"    // openrouter configured offering, no catalogue model entry
)

// d3gwInstallCatalog installs the D-3a catalogue membership, restored by
// t.Cleanup (the tlInstallEffortCatalog / SetCatalog precedent).
func d3gwInstallCatalog(t *testing.T) {
	t.Helper()
	model := func(id string, image bool, levels ...string) map[string]any {
		mods := []string{"text"}
		if image {
			mods = append(mods, "image")
		}
		m := map[string]any{"id": id, "name": id, "context_window": 200000, "max_output_tokens": 8192,
			"input_modalities": mods, "tool_call": true, "status": "active"}
		// D-3 row 5 requires reasoning_effort "high" to be accepted for the
		// primary pair, so the fixture publishes those levels on anthropic's
		// m1 (the catalogue's effort source, effort-levels FR-049).
		if len(levels) > 0 {
			m["reasoning"] = map[string]any{"levels": levels, "switch": false}
		}
		return m
	}
	raw, err := json.Marshal(map[string]any{
		"schema_version": "2.0.0", "version": "v2026.12.17.4", "updated_at": "2026-12-17T00:00:00Z", "source": "test-d3gw",
		"default_resize_limits": map[string]any{"long_edge_px": 2048, "max_bytes": 10485760},
		"providers": []any{
			map[string]any{"id": "anthropic", "name": "Anthropic", "company": "Anthropic", "api": "https://d3gw.invalid/anthropic",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3gw.invalid/anthropic"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(d3gwM1, true)}},
			map[string]any{"id": "openai", "name": "OpenAI", "company": "OpenAI", "api": "https://d3gw.invalid/openai",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3gw.invalid/openai"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(d3gwM1, false), model(d3gwM2, false)}},
			map[string]any{"id": "openrouter", "name": "OpenRouter", "company": "OpenRouter", "api": "https://d3gw.invalid/openrouter",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3gw.invalid/openrouter"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{}},
		},
	})
	require.NoError(t, err)
	cat, err := catalog.NewCatalog(raw)
	require.NoError(t, err)
	old := providers.ProviderCatalog()
	providers.SetCatalog(cat)
	t.Cleanup(func() { providers.SetCatalog(old) })
}

func d3gwRow(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

// e2e1459AgentConfig is the test config: Omnipus as the acting core agent,
// get_agent and update_agent explicitly allowed, the D-3 fixture providers
// with openai as the default provider. The home is pinned by mustAgentLoop.
func e2e1459AgentConfig() *config.Config {
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080, DevModeBypass: true},
		Sandbox: config.OmnipusSandboxConfig{
			ToolPolicies: map[string]string{"get_agent": "allow", "update_agent": "allow"},
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: "", // mustAgentLoop pins the isolated test home
				// The turn's own model is the harness's scripted transport
				// (provider-less, like the WU-4 fixture): a named provider
				// here would route through the real provider registry and
				// refuse for lack of an API key before any tool call. D-3
				// row 1's chain facts never consult the default provider —
				// its primary and both fallbacks are pinned — so the rows
				// below carry every configured-provider fact the oracle
				// asserts.
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 4,
			},
			List: []config.AgentConfig{{
				ID:   string(coreagent.IDOmnipus),
				Name: "Omnipus",
				Type: config.AgentTypeCore,
			}},
		},
	}
	// The C-6 offer gate: on a config with no stored visibility levels this
	// stores every static tool at Full, so the turn offers get_agent and
	// update_agent to the model (the fixtures' subject is the chain, not
	// tool discovery).
	offerToolLevels(cfg, "get_agent", "update_agent")
	return cfg
}

// e2e1459Script is the scripted model transport. Call 1 reads Jim with
// ["all"], call 2 updates the fallbacks using the revision it parses out of
// call 1's tool result (the model learns the revision the way a real one
// does: from the read), call 3 reads the chain back, call 4 ends the turn.
type e2e1459Script struct {
	mu      sync.Mutex
	calls   int
	prompts [][]providers.Message
}

func (p *e2e1459Script) GetDefaultModel() string { return "test-model" }

func (p *e2e1459Script) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// toolResultOf returns the tool message of prompt n carried for callID.
func (p *e2e1459Script) toolResultOf(n int, callID string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n < 1 || n > len(p.prompts) {
		return ""
	}
	for _, m := range p.prompts[n-1] {
		if m.Role == "tool" && m.ToolCallID == callID {
			return m.Content
		}
	}
	return ""
}

// promptDigest is turn-failure diagnostics only — never an oracle.
func (p *e2e1459Script) promptDigest(n int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n < 1 || n > len(p.prompts) {
		return ""
	}
	var b strings.Builder
	for _, m := range p.prompts[n-1] {
		b.WriteString(m.Role)
		b.WriteString(":")
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	return b.String()
}

func (p *e2e1459Script) Chat(
	_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.prompts = append(p.prompts, append([]providers.Message(nil), messages...))
	p.mu.Unlock()

	switch n {
	case 1:
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "call-1459-get", Type: "function", Name: "get_agent",
			Arguments: map[string]any{"id": "d3worker", "fields": []any{"all"}},
		}}}, nil
	case 2:
		// BDD-10's update needs the revision exactly as the model gets it:
		// from the tool result of the read in call 1, never hardcoded.
		content := p.toolResultOf(2, "call-1459-get")
		rev := e2e1459Revision(content)
		if rev == "" {
			return nil, fmt.Errorf("script call 2: no revision found in the get_agent tool result (first 400 chars: %.400q)", content)
		}
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "call-1459-upd", Type: "function", Name: "update_agent",
			Arguments: map[string]any{
				"id":       "d3worker",
				"revision": rev,
				// D-3 row 1's update args, verbatim.
				"fallback_models": []any{
					map[string]any{"provider": "openai", "model": d3gwM2},
					map[string]any{"provider": "openrouter", "model": d3gwM3},
				},
			},
		}}}, nil
	case 3:
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "call-1459-get2", Type: "function", Name: "get_agent",
			Arguments: map[string]any{"id": "d3worker", "fields": []any{"model_chain"}},
		}}}, nil
	default:
		return &providers.LLMResponse{Content: "done"}, nil
	}
}

var e2e1459RevisionRe = regexp.MustCompile(`"revision"\s*:\s*"([0-9a-f]+)"`)

func e2e1459Revision(content string) string {
	m := e2e1459RevisionRe.FindStringSubmatch(content)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// e2e1459Want is one expected chain row's facts (D-3a).
type e2e1459Want struct {
	provider string
	model    string
	offered  bool
	images   *bool // nil = expects JSON null (capability unknown)
	warn     bool
}

func e2e1459Bool(b bool) *bool { return &b }

// e2e1459AssertChain asserts one chain block against D-3 row 1 + D-3a, plus
// the contract's effort_options presence on every row.
func e2e1459AssertChain(t *testing.T, what string, raw any, want []e2e1459Want) {
	t.Helper()
	chain, ok := raw.([]any)
	require.True(t, ok, "%s: model_chain is an array, got %T", what, raw)
	require.Len(t, chain, len(want), "%s: row count", what)
	for i, w := range want {
		row, isMap := chain[i].(map[string]any)
		require.True(t, isMap, "%s row %d is an object", what, i)
		assert.Equal(t, w.provider, row["provider"], "%s row %d: provider", what, i)
		assert.Equal(t, w.model, row["model"], "%s row %d: model", what, i)
		// D-3a header: every resulting row is provider_configured: true.
		assert.Equal(t, true, row["provider_configured"], "%s row %d: provider_configured (D-3a)", what, i)
		assert.Equal(t, w.offered, row["model_offered"], "%s row %d: model_offered (D-3a)", what, i)
		if w.images == nil {
			// The nullable image fact is a REQUIRED key: presence first, then
			// the exact null — a bare Nil also accepts the key's omission
			// (checker N2, round 5).
			_, hasImages := row["accepts_images"]
			assert.True(t, hasImages, "%s row %d: accepts_images present (contract-required key AgentModelChainEntry)", what, i)
			assert.Nil(t, row["accepts_images"], "%s row %d: accepts_images unknown (D-3a)", what, i)
		} else {
			assert.Equal(t, *w.images, row["accepts_images"], "%s row %d: accepts_images (D-3a)", what, i)
		}
		_, hasWarning := row["warning"]
		assert.Equal(t, w.warn, hasWarning, "%s row %d: warning presence (D-3a)", what, i)
		// effort_options is contract-REQUIRED and NULLABLE: the key must be
		// present, and this fixture's catalogue publishes no reasoning levels
		// on any chain model, so the contract's value on every row here is
		// JSON null ("the model does not reason"). A present-but-array value
		// fails this assertion exactly like a missing key does.
		opts, hasOpts := row["effort_options"]
		assert.True(t, hasOpts, "%s row %d: effort_options present (contract-required key AgentModelChainEntry)", what, i)
		assert.Nil(t, opts, "%s row %d: effort_options JSON null (fixture has no reasoning support; contract nullable)", what, i)
	}
}

// D-3 row 1's chain, written from D-3a row by row.
var e2e1459Row1Want = []e2e1459Want{
	{provider: "anthropic", model: d3gwM1, offered: true, images: e2e1459Bool(true)},
	{provider: "openai", model: d3gwM2, offered: true, images: e2e1459Bool(false)},
	{provider: "openrouter", model: d3gwM3, offered: true, images: nil},
}

// TestE2E_OmnipusReadsJimThenChangesFallback is spec test 38: one real
// Omnipus web turn (AgentLoop.Run over the WebSocket handler, scripted model
// transport) reads Jim's full stored definition, then changes his fallbacks
// (D-3 row 1), then reads the chain back.
func TestE2E_OmnipusReadsJimThenChangesFallback(t *testing.T) {
	// The loop constructor refreshes stored values into the process-wide
	// credential replacer; scope that write to this test (round-5 writer
	// inventory).
	isolateSensitiveReplacer1459(t)
	d3gwInstallCatalog(t)
	provider := &e2e1459Script{}
	cfg := e2e1459AgentConfig()
	// D-3's fixture providers, replacing any seeded list: anthropic, openai
	// (the default provider) and openrouter, all configured.
	cfg.Providers = []*config.ModelConfig{
		d3gwRow("anthropic", "", d3gwM1),
		d3gwRow("openai", d3gwM2, d3gwM1),
		d3gwRow("openrouter", d3gwM3),
	}

	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, provider)
	deps := &systools.Deps{Home: cfg.Agents.Defaults.Home, GetCfg: al.GetConfig}
	// get_agent renders permission and editable-field views from the tool
	// metadata catalog; without it the read refuses with CATALOG_UNAVAILABLE.
	metadata := append(systools.AllTools(deps), tools.GeneralBuiltinMetadata()...)
	deps.ToolCatalog = func() []tools.Tool { return metadata }
	al.WireSysagentDeps(deps)
	reg := newApprovalRegistryV2(64, 300*time.Second)
	reg.terminalRetention = 0
	handler := newWSHandler(msgBus, al, "")
	handler.approvalRegV2 = reg
	al.SetToolApprover(newPolicyApproverAdapter(reg, handler))
	runCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go al.Run(runCtx)
	t.Cleanup(handler.Wait)
	tabs := apprResAttachConns(t, handler, 1)
	// Drain the attached tab so a stray frame can never block a broadcast.
	tabDone := make(chan struct{})
	t.Cleanup(func() { close(tabDone) })
	go func() {
		for {
			select {
			case <-tabs[0].sendCh:
			case <-tabDone:
				return
			}
		}
	}()

	// The D-3 before-state, seeded after mustAgentLoop pinned the isolated
	// home: Jim at his creation revision, pin anthropic + m1, fallback
	// [openai/m2], no stored effort. The turn has not started yet.
	jim := config.AgentConfig{ID: "d3worker", Name: "Jim", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: d3gwM1, Provider: "anthropic"},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: d3gwM2}}}
	store := agentstore.New(cfg.Agents.Defaults.Home)
	seeded, err := store.CreateState("d3worker", &jim, "Jim soul")
	require.NoError(t, err)
	r1 := seeded.Revision

	main, err := al.GetSessionStore().GetOrCreateMainSession(testHarnessWorkspaceMembershipID, string(coreagent.IDOmnipus))
	require.NoError(t, err)
	handler.handleChatMessageWithClientID(
		context.Background(), "e2e-1459-chat", main.ID,
		"Read Jim's full definition, then change his fallbacks.",
		string(coreagent.IDOmnipus), nil, "", testHarnessWorkspaceMembershipID,
		"client-e2e-1459", nil, makeTestConn(),
	)

	deadline := time.Now().Add(15 * time.Second)
	for provider.callCount() < 4 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if provider.callCount() < 4 {
		t.Fatalf("the scripted turn stalled after %d model calls (want 4: get, update, get, done); last prompt:\n%s",
			provider.callCount(), provider.promptDigest(provider.callCount()))
	}

	// Round 6 (checker place 5, staging): the assertions below run in
	// per-cell subtests so one missing-feature failure cannot hide the next
	// cell's verdict — the chain facts behind the first-get CA-pin stop were
	// dead predicates, and dead predicates are not coverage. The fatals stay
	// fatals: none is converted to a skip and no assertion is removed. The
	// receipt revision and the update receipt the later cells share live at
	// parent scope.
	var r2 string
	var upd map[string]any
	t.Run("first get full definition", func(t *testing.T) {
		// BDD-01, call 1's tool result: the full read equals the stored values.
		get1 := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(provider.toolResultOf(2, "call-1459-get")), &get1),
			"the get_agent tool result is the tool's JSON result:\n%s", provider.toolResultOf(2, "call-1459-get"))
		assert.Equal(t, "d3worker", get1["id"], "BDD-01: id")
		assert.Equal(t, r1, get1["revision"], "BDD-01: the read shows the seeded revision")
		assert.Equal(t, "Jim", get1["name"], "BDD-01: stored name")
		assert.Equal(t, "Jim soul", get1["soul"], "BDD-01: free text returned as stored (Q3 = A)")
		// The contract's AgentDetail.model is the stored primary slug as a
		// string ("" when inherited) with the pin in the separate provider key;
		// the composite object shape is subagents.model, not this field.
		assert.Equal(t, d3gwM1, get1["model"], "BDD-01: stored primary slug as stored (contract AgentDetail.model)")
		assert.Equal(t, "anthropic", get1["provider"], "BDD-01: stored provider pin")
		assert.Equal(t, []any{map[string]any{"provider": "openai", "model": d3gwM2}}, get1["fallback_models"],
			"BDD-01: the stored fallback list, exact and ordered")
		// 2.3a's unset effort row: the key is present and exactly null — a bare
		// Nil would also accept the key's omission as the null (checker N2).
		assert.Contains(t, get1, "reasoning_effort", "BDD-01: the effort key is present on the full read")
		assert.Nil(t, get1["reasoning_effort"], "BDD-01: no stored effort reads as null (2.3a unset row)")
		sub, hasSub := get1["subagents"].(map[string]any)
		require.True(t, hasSub, "CA pin: subagents is always present, got %T", get1["subagents"])
		// CA pin, exact: the allow_agents key PRESENT with exactly [] — an Empty
		// matcher would also accept a missing key or a JSON null as "when none
		// are set" (checker N2).
		assert.Contains(t, sub, "allow_agents", "CA pin: the allow_agents key is present when none are set")
		assert.Equal(t, []any{}, sub["allow_agents"], "CA pin: allow_agents is exactly [] when none are set")
	})

	// BDD-10, call 2's tool result: the update receipt.
	t.Run("update reply chain", func(t *testing.T) {
		upd = map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(provider.toolResultOf(3, "call-1459-upd")), &upd),
			"the update_agent tool result is the tool's JSON result:\n%s", provider.toolResultOf(3, "call-1459-upd"))
		r2, _ = upd["revision"].(string)
		require.NotEmpty(t, r2, "the update receipt carries a revision")
		require.NotEqual(t, r1, r2, "the update receipt revision differs from the seeded one (D-3 header)")
		changed, _ := upd["changed_fields"].([]any)
		assert.Contains(t, changed, "fallback_models", "the changed field is named in the receipt")
		chain, hasChain := upd["model_chain"]
		if !hasChain {
			t.Fatal("BLOCKED: update_agent result model_chain not implemented — required by FR-006 / BDD-10")
		}
		e2e1459AssertChain(t, "reply", chain, e2e1459Row1Want)
	})

	// BDD-10, call 3's tool result: the following get, asserted against the
	// same D-3a facts independently before any comparison.
	t.Run("following get equality", func(t *testing.T) {
		get2 := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(provider.toolResultOf(4, "call-1459-get2")), &get2),
			"the following get_agent tool result is the tool's JSON result:\n%s", provider.toolResultOf(4, "call-1459-get2"))
		assert.Equal(t, r2, get2["revision"], "the following get reads the receipt revision")
		e2e1459AssertChain(t, "get", get2["model_chain"], e2e1459Row1Want)
		replyJSON, _ := json.Marshal(upd["model_chain"])
		getJSON, _ := json.Marshal(get2["model_chain"])
		assert.JSONEq(t, string(getJSON), string(replyJSON),
			"with no intervening change the reply chain equals the get chain (BDD-10)")
	})

	// Persistence, not a reply-only fact: the store on disk holds exactly the
	// two updated fallbacks at the receipt revision.
	t.Run("persistence", func(t *testing.T) {
		saved, err := store.ReadState("d3worker")
		require.NoError(t, err)
		assert.Equal(t, r2, saved.Revision, "the store holds the receipt revision")
		assert.Equal(t, config.FallbackModelSlice{
			{Provider: "openai", Model: d3gwM2}, {Provider: "openrouter", Model: d3gwM3},
		}, saved.Agent.FallbackModels, "D-3 row 1: fallbacks saved exactly as updated, in order")
	})
}
