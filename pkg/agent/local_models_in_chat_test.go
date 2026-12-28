package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	localChatA = "local-fixture-model-a"
	localChatB = "local-fixture-model-b"
)

// The chat not_sent sentence names the picked model and provider display name.
func localChatNamedRefusal(model, providerDisplayName string) string {
	return fmt.Sprintf("%s from %s isn't available, so I didn't answer. Pick a new model in the agent's settings and send your message again.", model, providerDisplayName)
}

func TestLocalModelsInChat_RefusalUsesShortCopyWhenFactsAreUnknown(t *testing.T) {
	want := generated.LLMErrorMessageVariants["model_unavailable"]["no_reply"]
	ordinary := generated.LLMErrorUserMessages["model_unavailable"]
	require.NotEmpty(t, want)
	require.NotEmpty(t, ordinary)
	require.NotEqual(t, ordinary, want, "the refusal must be distinguishable from the ordinary copy")
	require.NotRegexp(t, `(?i)\b(reply|answer)\b`, want, "the refusal must not describe a reply")
	assert.Equal(t, want, refusedPairMessage("", localChatB), "unknown provider")
	assert.Equal(t, want, refusedPairMessage("local-fixture-public", ""), "unknown model")
}

type localChatRequest struct {
	method, host, path, model string
}

type localChatPeer struct {
	mu    sync.Mutex
	calls []localChatRequest
}

// Stand in for a provider, not the resolver or the HTTP client. For synthetic
// private/public endpoints this same server acts as an HTTP proxy: it records
// the original request Host and never forwards or resolves the hostname.
func (p *localChatPeer) serve(t *testing.T, missingModel bool) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model string `json:"model"`
		} // not-wire-format: external provider wire fixture
		var err error
		if r.Method == http.MethodPost {
			err = json.NewDecoder(r.Body).Decode(&input)
		}
		p.mu.Lock()
		p.calls = append(p.calls, localChatRequest{r.Method, r.Host, r.URL.Path, input.Model})
		p.mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || err != nil {
			t.Errorf("unexpected provider request: %s %s (body error: %v)", r.Method, r.URL, err)
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if missingModel {
			w.WriteHeader(http.StatusNotFound)
			_, err = w.Write([]byte(`{"error":{"code":"model_not_found","message":"model not found"}}`))
		} else {
			err = json.NewEncoder(w).Encode(map[string]any{
				"id": "local-model-fixture-reply", "choices": []any{map[string]any{
					"message": map[string]any{"role": "assistant", "content": choiceAnswer}, "finish_reason": "stop",
				}},
				"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
			})
		}
		if err != nil {
			t.Errorf("write stand-in provider response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (p *localChatPeer) requests() []localChatRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]localChatRequest(nil), p.calls...)
}

func localChatRow(provider, endpoint, model string, custom bool) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Custom: custom, Protocol: "openai-compatible",
		APIBase: endpoint + "/v1", Model: model, Models: []string{model}}
}

func newLocalChatFixture(t *testing.T, peer *localChatPeer, targets ...*config.ModelConfig) (*choiceExtFixture, *config.ModelConfig) {
	t.Helper()
	f := newChoiceExtFixture(t, &choiceExtPeer{})
	f.stopLoop()
	own := localChatRow(choiceP1, peer.serve(t, false), choiceDefault, true)
	f.cfg.Providers = append([]*config.ModelConfig{own}, targets...)
	openLocalModelFixture(t, f)
	return f, own
}

func openLocalModelFixture(t *testing.T, f *choiceExtFixture) {
	t.Helper()
	require.NotEmpty(t, f.cfg.Agents.List)
	agent := &f.cfg.Agents.List[0]
	require.Equal(t, choiceAgent, agent.ID)
	if agent.Tools == nil {
		agent.Tools = &config.AgentToolsCfg{}
	}
	if agent.Tools.Builtin.Policies == nil {
		agent.Tools.Builtin.Policies = map[string]config.ToolPolicy{}
	}
	// These tests check model connections, not the note listing additional tools.
	agent.Tools.Builtin.Policies["create_image"] = config.ToolPolicyDeny
	f.open(t)
}

func localChatExpected(t *testing.T, row *config.ModelConfig, model string) localChatRequest {
	t.Helper()
	endpoint, err := url.Parse(row.APIBase)
	require.NoError(t, err)
	return localChatRequest{http.MethodPost, endpoint.Host, "/v1/chat/completions", model}
}

func localChatTurn(t *testing.T, f *choiceExtFixture, msg bus.InboundMessage) (string, []ErrorPayload, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	answer, _, err := f.al.processMessage(ctx, msg)
	var visible []ErrorPayload
	for _, ev := range drainEvents(sub.C) {
		if payload, ok := ev.Payload.(ErrorPayload); ok && ev.Kind == EventKindError && payload.SessionID == msg.SessionID {
			visible = append(visible, payload)
		}
	}
	return answer, visible, err
}

func localChatLiveCopy(events []ErrorPayload, code string) []string {
	var messages []string
	for _, e := range events {
		if e.Code == code {
			messages = append(messages, e.Message)
		}
	}
	return messages
}

func localChatAccept(t *testing.T, f *choiceExtFixture, p *localChatPeer, row *config.ModelConfig, model string) {
	t.Helper()
	before := len(p.requests())
	answer, _, err := localChatTurn(t, f, choiceChat(f.chatSession(t), "accepted-pick", row.Provider, model))
	assert.NoError(t, err, "accept the explicit configured-provider pick")
	assert.Equal(t, choiceAnswer, answer, "complete the turn on the picked model")
	assert.Equal(t, []localChatRequest{localChatExpected(t, row, model)}, p.requests()[before:],
		"exactly one completion at the selected address, with the selected model and no discovery call")
}

// Row 1 (FR-1).
func TestLocalModelsInChat_BuiltinAcceptsUnlistedModel(t *testing.T) {
	p := &localChatPeer{}
	row := localChatRow("ollama", p.serve(t, false), localChatA, false)
	row.Protocol = "ollama"
	f, _ := newLocalChatFixture(t, p, row)
	localChatAccept(t, f, p, row, localChatB)
}

// Row 2 (FR-1/FR-2). Exercise both spellings of loopback and two RFC 1918 ranges.
func TestLocalModelsInChat_CustomAcceptsUnlistedModelOnLocalAddress(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost", "10.20.30.40", "192.168.10.20"} {
		t.Run(host, func(t *testing.T) {
			p := &localChatPeer{}
			server := p.serve(t, false)
			endpoint, err := url.Parse(server)
			require.NoError(t, err)
			row := localChatRow("local-fixture-custom", "http://"+host+":"+endpoint.Port(), localChatA, true)
			if host != "127.0.0.1" {
				row.Proxy = server
			}
			f, _ := newLocalChatFixture(t, p, row)
			localChatAccept(t, f, p, row, localChatB)
		})
	}
}

// Row 3 (FR-3): exact > listed > first other local row, independently at
// the Pair boundary and on the actual HTTP request from the turn.
func TestLocalModelsInChat_UsesExactThenListedThenFirstLocalRow(t *testing.T) {
	for _, step := range []string{"first_unlisted", "second_lists", "third_exact"} {
		t.Run(step, func(t *testing.T) {
			p := &localChatPeer{}
			first := localChatRow("local-fixture-order", p.serve(t, false), localChatA, true)
			second := localChatRow(first.Provider, p.serve(t, false), localChatA+"-second", true)
			rows, want := []*config.ModelConfig{first, second}, first
			if step != "first_unlisted" {
				second.Models = append(second.Models, localChatB)
				want = second
			}
			if step == "third_exact" {
				want = localChatRow(first.Provider, p.serve(t, false), localChatB, true)
				rows = append(rows, want)
			}
			cfg := &config.Config{Providers: rows}
			got, ok := modelresolve.Pair(cfg, first.Provider, localChatB)
			if assert.True(t, ok, "Pair resolves the explicit local pick") {
				assert.Same(t, want, got, "Pair selects the expected configured row")
			}
			f, _ := newLocalChatFixture(t, p, rows...)
			localChatAccept(t, f, p, want, localChatB)
		})
	}
}

func localChatRefuse(t *testing.T, f *choiceExtFixture, peer *localChatPeer, msg bus.InboundMessage) []ErrorPayload {
	t.Helper()
	before := peer.requests()
	answer, visible, err := localChatTurn(t, f, msg)
	assert.Error(t, err, "the turn refuses the unresolved explicit pair")
	assert.Empty(t, answer, "a refused explicit pair must not produce an answer")
	assert.Equal(t, before, peer.requests(), "not even one additional request to a configured provider")
	assert.Len(t, localChatLiveCopy(visible, "model_unavailable"), 1,
		"exactly one session-scoped model_unavailable error (all observed errors: %+v)", visible)
	return visible
}

// Row 4 (FR-4).
func TestLocalModelsInChat_RefusesUnconfiguredLocalProviderWithoutCalling(t *testing.T) {
	p := &localChatPeer{}
	f, _ := newLocalChatFixture(t, p)
	localChatRefuse(t, f, p, choiceChat(f.chatSession(t), "absent-local", "ollama", localChatB))
}

// Row 5 (FR-5). The bare miss must never be treated as an explicit local pick.
func TestLocalModelsInChat_BareModelDoesNotMatchUnlistedLocalModel(t *testing.T) {
	p := &localChatPeer{}
	local := localChatRow("local-fixture-bare", p.serve(t, false), localChatA, true)
	oneProvider := &config.Config{Providers: []*config.ModelConfig{local}}
	listed, listedOK := modelresolve.Pair(oneProvider, "", localChatA)
	require.True(t, listedOK, "a bare model listed by the sole provider resolves")
	require.Same(t, local, listed)
	unlisted, unlistedOK := modelresolve.Pair(oneProvider, "", localChatB)
	assert.False(t, unlistedOK, "a bare unlisted model does not resolve even without competing providers")
	assert.Nil(t, unlisted)

	f, own := newLocalChatFixture(t, p, local)
	row, ok := modelresolve.Pair(f.cfg, "", localChatB)
	assert.False(t, ok, "a bare unlisted model must not resolve")
	assert.Nil(t, row, "there is no matching configured row")
	assert.False(t, modelresolve.ProviderOffers(local, localChatB), "the local provider's manual list is unchanged")
	f.turn(t, choiceChat(f.chatSession(t), "bare-not-listed", "", localChatB))
	assert.Equal(t, []localChatRequest{localChatExpected(t, own, choiceDefault)}, p.requests(), "only the agent's own pair is used, never the unlisted local model")
}

// Rows 6 and 7 (FR-6). The positive call proves the proxy can see this
// provider's traffic; the tested refusal must not hit that proxy or the own model.
func TestLocalModelsInChat_RefusesUnlistedCloudAndPublicCustomModelsWithoutCalling(t *testing.T) {
	for _, tc := range []struct {
		name, id, listed string
		custom           bool
	}{
		{name: "cloud", id: "openai", listed: "gpt-4.1"},
		{name: "public_custom", id: "local-fixture-public", listed: localChatA, custom: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &localChatPeer{}
			row := localChatRow(tc.id, "http://models.example.test", tc.listed, tc.custom)
			row.Proxy = p.serve(t, false)
			row.APIKeyRef = "OMNIPUS_LOCAL_CHAT_TEST_KEY"
			t.Setenv(row.APIKeyRef, "fake-key-only-for-the-local-proxy")
			f, _ := newLocalChatFixture(t, p, row)
			localChatAccept(t, f, p, row, tc.listed)
			localChatRefuse(t, f, p, choiceChat(f.chatSession(t), "unknown-public", row.Provider, localChatB))
		})
	}
}

// Row 8 (FR-7). No backup is configured; the ordinary agent provider must
// not be borrowed, nor may a discovery request replace the real completion.
func TestLocalModelsInChat_ReportsMissingModelFromLocalServer(t *testing.T) {
	p := &localChatPeer{}
	row := localChatRow("ollama", p.serve(t, true), localChatA, false)
	row.Protocol = "ollama"
	f, _ := newLocalChatFixture(t, p, row)
	answer, visible, err := localChatTurn(t, f, choiceChat(f.chatSession(t), "removed-at-local-provider", row.Provider, localChatB))
	assert.Equal(t, []localChatRequest{localChatExpected(t, row, localChatB)}, p.requests(), "the missing model must be asked for exactly once, with no discovery or alternate request")
	assert.Error(t, err, "the stand-in returned model_not_found")
	assert.Empty(t, answer, "the unbacked failed request cannot produce an answer")
	want := `Ollama (127.0.0.1) answered with an error: "model not found". Fix: retry in a moment; if it repeats, switch model.`
	type shownError struct{ code, message string }
	shown := make([]shownError, 0, len(visible))
	for _, e := range visible {
		shown = append(shown, shownError{e.Code, e.Message})
	}
	assert.Equal(t, []shownError{{"provider_error", want}}, shown,
		"show exactly one general error, without raw provider text or its address")
}

// Row 10 (FR-9/FR-11).
func TestLocalModelsInChat_RefusedTurnKeepsInputAndShowsNoReplyCopy(t *testing.T) {
	p := &localChatPeer{}
	row := localChatRow("local-fixture-public", "http://models.example.test", localChatA, true)
	want := localChatNamedRefusal(localChatB, "local-fixture-public")
	row.Proxy = p.serve(t, false)
	f, _ := newLocalChatFixture(t, p, row)
	msg := choiceChat(f.chatSession(t), "keep-this-refused-message", row.Provider, localChatB)
	// Drive the bus-side turn with the chat entry already accepted, as it is
	// after the WebSocket handler's durable append. The loop separately owns
	// preserving the model-window input when it refuses before a call.
	msg.TranscriptEntryID = "local-fixture-accepted-input"
	accepted := session.TranscriptEntry{ID: msg.TranscriptEntryID, Role: "user", AgentID: choiceAgent, Content: msg.Content}
	require.NoError(t, f.store.AppendTranscriptWithProvenance(msg.SessionID, accepted, msg.GatewayUserID))
	visible := localChatRefuse(t, f, p, msg)
	assert.Equal(t, []string{want}, localChatLiveCopy(visible, "model_unavailable"), "live refusal copy")
	var wireMessages []string
	for _, event := range visible {
		if event.Code == "model_unavailable" {
			wire := WireLLMError(event)
			assert.Equal(t, "model_unavailable", wire.Code, "unchanged live wire code")
			wireMessages = append(wireMessages, wire.Message)
		}
	}
	assert.Equal(t, []string{want}, wireMessages, "the live wire projection preserves the refusal sentence")
	entries, err := f.store.ReadTranscript(msg.SessionID)
	require.NoError(t, err, "read the durable transcript")
	type savedUser struct{ id, content string }
	var savedErrors, savedReplies []string
	var savedUsers []savedUser
	for _, entry := range entries {
		if entry.ErrorCode == "model_unavailable" && entry.Status == "error" {
			savedErrors = append(savedErrors, entry.Content)
		}
		switch entry.Role {
		case "user":
			savedUsers = append(savedUsers, savedUser{entry.ID, entry.Content})
		case "assistant":
			savedReplies = append(savedReplies, entry.Content)
		}
	}
	assert.Equal(t, []string{want}, savedErrors, "durable refusal copy under the same code")
	assert.Equal(t, []savedUser{{accepted.ID, msg.Content}}, savedUsers, "the original chat entry remains exactly once")
	assert.Empty(t, savedReplies, "the transcript must not claim there was a reply")
	archive, err := session.NewArchiveDayStore(f.store.BaseDir(), msg.SessionID)
	require.NoError(t, err)
	var modelInputs []string
	require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if record.ModelMessage != nil && record.ModelMessage.Role == "user" {
			modelInputs = append(modelInputs, record.ModelMessage.Content)
		}
		return true
	}))
	assert.Equal(t, []string{msg.Content}, modelInputs, "even a refused input is durably available to the next turn")
}

// Row 12 (FR-10).
func TestLocalModelsInChat_FailedBareSwitchKeepsAgentReplyCopy(t *testing.T) {
	want := "local-fixture-model-b isn't available right now, so this reply used configured-model. Check the model in the agent's settings."
	p := &localChatPeer{}
	f, own := newLocalChatFixture(t, p)
	msg := choiceChat(f.chatSession(t), "bare-switch-fails", "", localChatB)
	answer, visible, err := localChatTurn(t, f, msg)
	assert.NoError(t, err, "a failed bare switch does not refuse the turn")
	assert.Equal(t, choiceAnswer, answer, "the turn answers using the agent's own model")
	assert.Equal(t, []localChatRequest{localChatExpected(t, own, choiceDefault)}, p.requests(), "only the agent's own configured address and model are called")
	assert.Equal(t, []string{want}, localChatLiveCopy(visible, "model_unavailable"), "live fallback copy")
	entries, err := f.store.ReadTranscript(msg.SessionID)
	require.NoError(t, err)
	var saved []string
	for _, entry := range entries {
		if entry.ErrorCode == "model_unavailable" && entry.Status == "error" {
			saved = append(saved, entry.Content)
		}
	}
	assert.Equal(t, []string{want}, saved, "durable fallback copy")
}
