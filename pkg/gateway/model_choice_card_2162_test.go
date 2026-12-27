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
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The choice must survive the real gateway's DispatchResume. A test copy of
// its bus payload would not exercise the server's marking of that entry path.
func TestModelChoice2162Row12_QuestionAnswerKeepsPickedModel(t *testing.T) {
	const (
		configured    = "scope-card-default"
		picked        = "scope-card-picked"
		provider      = "scope-card-provider"
		response      = "ANSWER-card-scope-2162"
		questionLabel = "Single"
	)
	type call struct{ Model, Kind string }
	calls := make(chan call, 8)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string                           `json:"model"`
			Stream   bool                             `json:"stream"`
			Messages []struct{ Role, Content string } `json:"messages"`
		} // not-wire-format: test at an external model API boundary
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		kind := ""
		for _, msg := range request.Messages {
			if msg.Role != "user" {
				continue
			}
			switch {
			case strings.Contains(msg.Content, "[scope-card:first]"):
				kind = "question"
			case strings.Contains(msg.Content, "[scope-card:next]"):
				kind = "next"
			default:
				if answer, ok, err := askuser.ParseResumeMessage(msg.Content); ok && err == nil && len(answer.Answers) == 1 && len(answer.Answers[0].Selected) == 1 && answer.Answers[0].Selected[0] == questionLabel {
					kind = "card resume"
				}
			}
		}
		select {
		case calls <- call{request.Model, kind}:
		case <-r.Context().Done():
			return
		}
		message := map[string]any{"role": "assistant", "content": response}
		finish := "stop"
		if kind == "question" {
			finish = "tool_calls"
			message = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": "scope-ask-card", "type": "function", "function": map[string]any{
					"name": tools.AskUserQuestionToolName, "arguments": `{"questions":[{"header":"Scope","question":"Single or multiplayer?","options":[{"label":"Single","description":"one player"},{"label":"Multi","description":"two players"}]}]}`,
				},
			}}}
		}
		key := "message"
		if request.Stream {
			key = "delta"
		}
		body, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, key: message, "finish_reason": finish}}})
		if err != nil {
			t.Errorf("encode provider fixture: %v", err)
			http.Error(w, "cannot encode", http.StatusInternalServerError)
			return
		}
		if request.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, err = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", body)
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, err = w.Write(body)
		}
		if err != nil {
			t.Errorf("write provider fixture: %v", err)
		}
	}))
	t.Cleanup(endpoint.Close)
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "workspace")
	window := 128000
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, DefaultModel: config.DefaultModel{Provider: provider, Model: configured}, MaxTokens: 4096},
			List:     []config.AgentConfig{{ID: "mia", Type: config.AgentTypeCore, Home: work, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: provider, Primary: configured}}},
		},
		Providers: []*config.ModelConfig{{Provider: provider, Protocol: "openai-compatible", Custom: true, APIBase: endpoint.URL + "/v1", Model: configured, Models: []string{configured, picked}}},
	}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	cfg.Sandbox.ToolPolicies[tools.AskUserQuestionToolName] = "allow"
	f := newEffortProductionTurn(t, cfg)
	f.wc.userID = "scope-card-owner"
	reg := askuser.NewRegistry(f.al.GetSessionStore(), &askUserResumeDispatcher{msgBus: f.msgBus}, askuser.Options{})
	f.al.SetAskUserRegistry(reg)
	f.handler.askUserReg = reg
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	f.handler.handleChatMessage(ctx, "effort-production", f.sid, "[scope-card:first]", "mia", nil, picked, "", f.wc)
	read := func(want call) {
		t.Helper()
		select {
		case got := <-calls:
			t.Logf("card provider request: expected=%+v observed=%+v", want, got)
			assert.Equal(t, want, got)
		case <-ctx.Done():
			t.Fatalf("no provider request for %s", want.Kind)
		}
	}
	read(call{picked, "question"})
	var pending *askuser.PendingSet
	require.Eventually(t, func() bool {
		var ok bool
		pending, ok = reg.PendingForSession(f.sid)
		return ok && f.al.GetActiveTurnHookForSession(f.sid) == nil
	}, 5*time.Second, 10*time.Millisecond, "actual question must park before a person answers")
	var frame generated.AskUserAnswerFrame
	require.NoError(t, json.Unmarshal([]byte(`{"type":"ask_user_answer","answers":[{"header":"Scope","selected":["Single"]}]}`), &frame))
	frame.CardId, frame.SessionId = pending.CardID, f.sid
	f.handler.handleAskUserAnswer(f.wc, frame)
	read(call{picked, "card resume"})
	select {
	case msg := <-f.msgBus.OutboundChan():
		require.Equal(t, response, msg.Content, "card resume produced a real assistant reply")
	case <-ctx.Done():
		t.Fatal("card resume did not finish")
	}
	f.handler.handleChatMessage(ctx, "effort-production", f.sid, "[scope-card:next]", "mia", nil, "", "", f.wc)
	read(call{configured, "next"})
	select {
	case msg := <-f.msgBus.OutboundChan():
		require.Equal(t, response, msg.Content)
	case <-ctx.Done():
		t.Fatal("next message did not finish")
	}
}
