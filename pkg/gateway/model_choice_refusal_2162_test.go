package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row31_ModelNameIsValidatedBeforeIntake(t *testing.T) {
	// MessageFrame.metadata.model_name allows at most 256 characters, not bytes.
	const maxChars = 256
	const longError = "metadata.model_name must be at most 256 characters"
	const typeError = "metadata.model_name must be a string"
	for _, validate := range []bool{false, true} {
		t.Run(fmt.Sprintf("schema_%t", validate), func(t *testing.T) {
			for _, tc := range []struct {
				name             string
				metadata         map[string]any
				model            string
				refusal          string
				refuseWithSchema bool
			}{
				{name: "at_limit", metadata: map[string]any{"model_name": strings.Repeat("界", maxChars)}, model: strings.Repeat("界", maxChars)},
				{name: "over_limit", metadata: map[string]any{"model_name": strings.Repeat("界", maxChars+1)}, refusal: longError},
				{name: "not_text", metadata: map[string]any{"model_name": 17}, refusal: typeError},
				// MessageFrame metadata.model_name is optional with minLength: 1;
				// schema-off intake treats an empty string as no explicit choice.
				{name: "empty", metadata: map[string]any{"model_name": ""}, refuseWithSchema: true},
				{name: "omitted"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					h, msgBus, al := newTestWSHandler(t)
					t.Cleanup(msgBus.Close)
					t.Cleanup(h.Wait)
					al.GetConfig().Gateway.ValidateInbound = validate
					srv := httptest.NewServer(h)
					t.Cleanup(srv.Close)
					conn := wu0aWSConn(t, srv)
					store := al.GetSessionStore()
					before, err := store.ListSessions()
					require.NoError(t, err)
					mia, content := "mia", "model-name intake probe "+tc.name
					frame, err := json.Marshal(generated.MessageFrame{Type: string(generated.WsFrameTypeMessage), AgentId: &mia, Content: content, Metadata: tc.metadata})
					require.NoError(t, err)
					// The pong is a read-loop boundary after the model field was checked
					// or the message was saved and published; no sleep proves absence.
					errs := wu0aSendAndCollect(t, conn, string(frame))
					if tc.refusal != "" || (validate && tc.refuseWithSchema) {
						if !validate {
							assert.Equal(t, []string{tc.refusal}, errs, "validation-off chat must show the exact model-field error")
						} else if assert.Len(t, errs, 1, "schema-on chat must show a refusal") {
							assert.NotEmpty(t, strings.TrimSpace(errs[0]), "schema-on refusal must have visible text")
						}
						select {
						case got := <-msgBus.InboundChan():
							t.Errorf("refused model metadata must publish nothing; got %q", got.Content)
						default:
						}
						after, listErr := store.ListSessions()
						require.NoError(t, listErr)
						assert.Equal(t, before, after, "refused model metadata must save no session or message")
						return
					}
					require.Empty(t, errs, "valid model metadata must not be refused")
					got := awaitInboundMessage(t, msgBus, "valid model metadata must reach the bus")
					require.Equal(t, content, got.Content)
					require.Equal(t, tc.model, got.Metadata["model_name"], "the full model identifier must survive intake")
					rows, err := store.ReadTranscript(got.SessionID)
					require.NoError(t, err)
					saved := 0
					for _, row := range rows {
						if row.Role == "user" && row.Content == content {
							saved++
						}
					}
					assert.Equal(t, 1, saved, "valid input is recorded exactly once")
				})
			}
		})
	}
}

type choiceRefusedPersonRequest struct {
	provider, model string
	limit, copies   int
}

func choiceRefusedPersonProvider(t *testing.T, provider, model, input string, calls chan<- choiceRefusedPersonRequest) *config.ModelConfig {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string `json:"model"`
			Limit    int    `json:"max_tokens"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		} // not-wire-format: external provider wire fixture
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		count := 0
		for _, msg := range req.Messages {
			count += strings.Count(string(msg.Content), input)
		}
		select {
		case calls <- choiceRefusedPersonRequest{provider, req.Model, req.Limit, count}:
		case <-r.Context().Done():
			return
		}
		key := "message"
		if req.Stream {
			key = "delta"
		}
		body, err := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"index": 0, key: map[string]string{"role": "assistant", "content": "fixture answered"}, "finish_reason": "stop",
		}}})
		if err != nil {
			t.Errorf("encode provider response: %v", err)
			http.Error(w, "cannot encode", http.StatusInternalServerError)
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, err = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", body)
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, err = w.Write(body)
		}
		if err != nil {
			t.Errorf("write provider response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return &config.ModelConfig{Provider: provider, Protocol: "openai-compatible", Custom: true, APIBase: srv.URL + "/v1", Model: model, Models: []string{model}}
}

func TestModelChoice2162Row27c_RefusedPersonMessageReachesNextTurnOnce(t *testing.T) {
	const (
		input    = "[scope2162:person-message-with-removed-model]"
		provider = "retention-fixture-configured"
		model    = "retention-fixture-default"
		window   = 128000
		limit    = 16384
	)
	calls := make(chan choiceRefusedPersonRequest, 16)
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "workspace")
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, MaxTokens: limit, DefaultModel: config.DefaultModel{Provider: provider, Model: model}},
			List:     []config.AgentConfig{{ID: "mia", Home: work, Model: &config.AgentModelConfig{Provider: provider, Primary: model}}},
		},
		Providers: []*config.ModelConfig{choiceRefusedPersonProvider(t, provider, model, input, calls)},
	}
	windowOverride := window
	cfg.Context.DefaultContextWindow = &windowOverride
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	f := newEffortProductionTurn(t, cfg)
	f.handler.home = home
	f.wc.userID = "scope2162-person"
	workspace := testHarnessWorkspaceMembershipID
	require.NoError(t, f.al.GetSessionStore().SetMeta(f.sid, session.MetaPatch{Owner: &f.wc.userID, WorkspaceID: &workspace}))
	ctx, cancel := context.WithTimeout(t.Context(), busDeliveryTimeout)
	defer cancel()
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	f.handler.handleChatMessageWithChoice(ctx, "effort-production", f.sid, input, "mia", nil, "removed-model",
		frameEffortChoice{provider: "removed-provider"}, workspace, "scope2162-first-person", nil, nil, f.wc)
	var visible []string
refused:
	for {
		select {
		case event := <-sub.C:
			switch p := event.Payload.(type) {
			case agent.ErrorPayload:
				if p.SessionID == f.sid && p.Message != "" && event.Kind == agent.EventKindError {
					visible = append(visible, p.Code)
				}
			case agent.TurnEndPayload:
				if event.Kind == agent.EventKindTurnEnd && p.SessionID == f.sid {
					assert.Equal(t, agent.TurnEndStatusError, p.Status)
					break refused
				}
			}
		case <-ctx.Done():
			t.Fatal("turn on missing model did not complete with a refusal")
		}
	}
	require.Contains(t, visible, string(agent.CodeModelUnavailable), "model refusal must be visible in the person's chat")
	require.Empty(t, calls, "refused person's input must not call a provider")
	// Attach another connection owned by the same person to this same
	// session. Its delivery ID distinguishes the answer from the first
	// refused turn's outbound reply, which can still be in the bus.
	const nextChatID = "scope2162-follow-up-connection"
	nextConn := makeTestConn()
	nextConn.userID = f.wc.userID
	nextConn.sendCh = make(chan []byte, 1024)
	t.Cleanup(nextConn.close)
	bindTestConnToSession(f.handler, nextChatID, f.sid, nextConn)
	f.handler.handleChatMessageWithChoice(ctx, nextChatID, f.sid, "[scope2162:next-valid-person-message]", "mia", nil, model,
		frameEffortChoice{provider: provider}, workspace, "scope2162-second-person", nil, nil, nextConn)
	select {
	case got := <-calls:
		assert.Equal(t, choiceRefusedPersonRequest{provider, model, limit, 1}, got,
			"valid turn must use the exact model and cap and see the refused person's text once")
	case <-ctx.Done():
		t.Fatal("valid follow-up did not reach the provider")
	}
	for {
		select {
		case answer := <-f.msgBus.OutboundChan():
			if answer.ChatID != nextChatID {
				continue
			}
			require.Equal(t, f.sid, answer.SessionID, "valid follow-up must complete in the original chat")
			require.Equal(t, "fixture answered", answer.Content)
			assert.Empty(t, calls, "valid follow-up must make exactly one provider request")
			return
		case <-ctx.Done():
			t.Fatal("valid follow-up did not complete on its own connection")
		}
	}
}
