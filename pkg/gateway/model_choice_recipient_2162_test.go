package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/addressing"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row25_ReplyToModelLessAddressedMessageUsesOwnerDefault(t *testing.T) {
	choiceAddressedReply(t, false)
}

func TestModelChoice2162Row25b_ReplyToAddressedMessageContinuesNewPick(t *testing.T) {
	choiceAddressedReply(t, true)
}

func choiceAddressedReply(t *testing.T, addressedPick bool) {
	t.Helper()
	const (
		owner, peer                               = "mia", "ray"
		configured, picked, peerModel             = "scope-owner-default", "scope-owner-picked", "scope-peer-model"
		addressedModel                            = "scope-owner-addressed-model"
		limit                                     = 4096
		ownerProvider, pickProvider, peerProvider = "scope-owner-provider", "scope-picked-provider", "scope-peer-provider"
		first                                     = "[scope2162:owner-first]"
		ask                                       = "[scope2162:peer-ask]"
		answer                                    = "[scope2162:peer-answer]"
		ownerDone                                 = "ANSWER-scope-owner-saw-peer"
		peerDone                                  = "ANSWER-scope-peer-done"
	)
	type call struct {
		Provider, Model, Kind string
		Limit                 int
	}
	calls := make(chan call, 12)
	requestID := regexp.MustCompile(`request_id="([^"\n]+)"`)
	serve := func(provider string) string {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model    string `json:"model"`
				Stream   bool   `json:"stream"`
				Limit    int    `json:"max_tokens"`
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			} // not-wire-format: external provider wire fixture
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode provider input: %v", err)
				http.Error(w, "invalid JSON", http.StatusBadRequest)
				return
			}
			kind, request := "", ""
			for _, msg := range req.Messages {
				switch {
				case msg.Role == "user" && strings.Contains(msg.Content, first):
					kind = "first owner turn"
				case msg.Role == "user" && strings.Contains(msg.Content, ask):
					kind, request = "peer tool call", msg.Content
				case msg.Role == "tool" && kind == "peer tool call":
					kind = "peer continuation"
				case msg.Role == "user" && strings.Contains(msg.Content, answer):
					kind = "owner return wake"
				}
			}
			select {
			case calls <- call{provider, req.Model, kind, req.Limit}:
			case <-r.Context().Done():
				return
			}
			finish := "stop"
			message := map[string]any{"role": "assistant"}
			switch kind {
			case "first owner turn":
				message["content"] = "ANSWER-scope-first-owner"
			case "owner return wake":
				message["content"] = ownerDone
			case "peer continuation":
				message["content"] = peerDone
			case "peer tool call":
				m := requestID.FindStringSubmatch(request)
				if len(m) != 2 {
					t.Error("no captured request identity in the peer's model input")
					http.Error(w, "missing request identity", http.StatusBadRequest)
					return
				}
				args, err := json.Marshal(map[string]string{"request_id": m[1], "text": answer})
				if err != nil {
					t.Errorf("encode answer_request arguments: %v", err)
					http.Error(w, "cannot encode tool arguments", http.StatusInternalServerError)
					return
				}
				finish = "tool_calls"
				message["tool_calls"] = []any{map[string]any{
					"index": 0, "id": "scope-peer-answer-tool", "type": "function",
					"function": map[string]any{"name": "answer_request", "arguments": string(args)},
				}}
			default:
				t.Error("unrecognised provider input in addressed exchange")
				http.Error(w, "unrecognised input", http.StatusBadRequest)
				return
			}
			key := "message"
			if req.Stream {
				key = "delta"
			}
			body, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, key: message, "finish_reason": finish}}})
			if err != nil {
				t.Errorf("encode provider fixture: %v", err)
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
		return srv.URL + "/v1"
	}
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "workspace")
	window := 128000
	local := func(provider, model string, more ...string) *config.ModelConfig {
		return &config.ModelConfig{Provider: provider, Protocol: "openai-compatible", Custom: true, APIBase: serve(provider), Model: model, Models: append([]string{model}, more...)}
	}
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, DefaultModel: config.DefaultModel{Provider: ownerProvider, Model: configured}, MaxTokens: 4096},
			List: []config.AgentConfig{
				{ID: owner, Name: "Owner", Type: config.AgentTypeCore, Home: work, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: ownerProvider, Primary: configured}},
				{ID: peer, Name: "Peer", Type: config.AgentTypeCustom, Home: work, ContextWindowOverride: &window, Model: &config.AgentModelConfig{Provider: peerProvider, Primary: peerModel}},
			},
		},
		Providers: []*config.ModelConfig{local(ownerProvider, configured), local(pickProvider, picked, addressedModel), local(peerProvider, peerModel)},
	}
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	cfg.Sandbox.ToolPolicies["send_message"] = string(config.ToolPolicyAllow)
	cfg.Sandbox.ToolPolicies["answer_request"] = string(config.ToolPolicyAllow)
	f := newEffortProductionTurn(t, cfg)
	f.handler.home = home
	f.wc.userID = "scope-owner-person"
	workspaceID := testHarnessWorkspaceMembershipID
	seedBindingWorkspace(t, home, workspaceID, owner, peer)
	f.al.SetAddressDeps(gatewayAddressDeps{h: f.handler})
	require.NoError(t, f.al.GetSessionStore().SetMeta(f.sid, session.MetaPatch{WorkspaceID: &workspaceID}))
	f.turn(t, first, picked)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	read := func() call {
		t.Helper()
		select {
		case got := <-calls:
			return got
		case <-ctx.Done():
			t.Fatal("addressed exchange did not reach all real provider requests")
			return call{}
		}
	}
	assert.Equal(t, call{pickProvider, picked, "first owner turn", limit}, read(), "instrument: the owner actually used the chosen pair first")
	recipient := &addressing.Pair{WorkspaceID: workspaceID, AgentID: peer}
	ownerWake := call{ownerProvider, configured, "owner return wake", limit}
	if addressedPick {
		f.handler.handleChatMessageWithChoice(ctx, "effort-production", f.sid, ask, owner, nil, addressedModel,
			frameEffortChoice{provider: pickProvider}, workspaceID, "scope-2162-peer-send", nil, recipient, f.wc)
		ownerWake = call{pickProvider, addressedModel, "owner return wake", limit}
	} else {
		f.handler.handleChatMessageToRecipient(ctx, "effort-production", f.sid, ask, owner, nil, "", workspaceID, "scope-2162-peer-send", nil, recipient, f.wc)
	}
	got := []call{read(), read(), read()}
	want := []call{{peerProvider, peerModel, "peer tool call", limit}, {peerProvider, peerModel, "peer continuation", limit}, ownerWake}
	t.Logf("addressed provider requests: expected=%+v observed=%+v", want, got)
	assert.Equal(t, want[0], got[0], "the addressed person message starts the peer, not the source chat's agent")
	assert.ElementsMatch(t, want, got, "the peer keeps its model and the answer follows the current choice for the source chat")
	mainID, err := session.MainSessionID(workspaceID, peer)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		savedOwner, ownerErr := f.al.GetSessionStore().ReadTranscript(f.sid)
		savedPeer, peerErr := f.al.GetSessionStore().ReadTranscript(mainID)
		if ownerErr != nil || peerErr != nil {
			return false
		}
		var guestAnswer, ownerFinal, peerFinal bool
		for _, entry := range savedOwner {
			guestAnswer = guestAnswer || (entry.Role == "assistant" && entry.AgentID == peer && entry.ReplyToMessageID != "" && entry.Content == answer)
			ownerFinal = ownerFinal || (entry.Role == "assistant" && entry.Content == ownerDone)
		}
		for _, entry := range savedPeer {
			peerFinal = peerFinal || (entry.Role == "assistant" && entry.Content == peerDone)
		}
		return guestAnswer && ownerFinal && peerFinal
	}, 5*time.Second, 10*time.Millisecond, "actual peer answer persisted in the source chat, and both turns completed")
	assert.Empty(t, calls, "no extra provider requests in the exchange")
}
