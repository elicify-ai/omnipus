package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	attachmentChoiceProvider = "attachment-fixture-provider"
	attachmentChoiceModel    = "attachment-fixture-model"
	attachmentChoiceLimit    = 16384 // The configured answer cap on a 128,000-token window.
	attachmentChoiceText     = "[scope2162:person-message-with-image]"
)

type attachmentChoiceRequest struct {
	Provider string `json:"-"` // HTTP endpoint identity, not a request field.
	Model    string `json:"model"`
	Limit    int    `json:"max_tokens"`
	Messages []struct {
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
} // not-wire-format: external provider wire fixture

func TestModelChoice2162Row38_RefusedPersonTextAndAttachmentReachNextTurnOnce(t *testing.T) {
	t.Run("accepted_attachment_control", func(t *testing.T) {
		f, ref, calls := newAttachmentChoiceFixture(t)
		status, codes := attachmentChoiceTurn(t, f, attachmentChoiceText, ref, attachmentChoiceProvider, attachmentChoiceModel, "control")
		require.Equal(t, agent.TurnEndStatusCompleted, status)
		require.Empty(t, codes)
		require.Len(t, calls, 1, "the real provider completes exactly one healthy upload turn")
		requireAttachmentChoiceInput(t, <-calls)
	})
	t.Run("removed_pick", func(t *testing.T) {
		f, ref, calls := newAttachmentChoiceFixture(t)
		status, codes := attachmentChoiceTurn(t, f, attachmentChoiceText, ref, "removed-provider", "removed-model", "refused")
		require.Equal(t, agent.TurnEndStatusError, status)
		require.Contains(t, codes, string(agent.CodeModelUnavailable), "model refusal must be visible in the affected chat")
		require.Empty(t, calls, "the refused person input must not call a provider")

		status, codes = attachmentChoiceTurn(t, f, "[scope2162:valid-message-after-image-refusal]", "", attachmentChoiceProvider, attachmentChoiceModel, "following")
		require.Equal(t, agent.TurnEndStatusCompleted, status)
		require.Empty(t, codes)
		require.Len(t, calls, 1, "the next valid message must produce exactly one request")
		requireAttachmentChoiceInput(t, <-calls)
	})
}

func newAttachmentChoiceFixture(t *testing.T) (*effortProductionTurn, string, <-chan attachmentChoiceRequest) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	store := newTestFileMediaStore(t)
	calls := make(chan attachmentChoiceRequest, 16)
	answer := openAIChatCompletion("ANSWER-scope2162-attachment")
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read provider request: %v", err)
			http.Error(w, "unreadable request", http.StatusBadRequest)
			return
		}
		req := attachmentChoiceRequest{Provider: attachmentChoiceProvider}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("decode provider request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		select {
		case calls <- req:
		case <-r.Context().Done():
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		answer(w, r)
	}))
	t.Cleanup(peer.Close)
	work := filepath.Join(home, "workspace")
	window := 128000
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: work, MaxTokens: attachmentChoiceLimit, DefaultModel: config.DefaultModel{Provider: attachmentChoiceProvider, Model: attachmentChoiceModel}},
			List:     []config.AgentConfig{{ID: "mia", Home: work, Model: &config.AgentModelConfig{Provider: attachmentChoiceProvider, Primary: attachmentChoiceModel}}},
		},
		Providers: []*config.ModelConfig{{Provider: attachmentChoiceProvider, Protocol: "openai-compatible", Custom: true,
			APIBase: peer.URL + "/v1", Model: attachmentChoiceModel, Models: []string{attachmentChoiceModel}}},
	}
	cfg.Context.DefaultContextWindow = &window
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	f := newEffortProductionTurn(t, cfg)
	f.handler.home = home
	f.wc.userID = "scope2162-image-owner"
	workspace := testHarnessWorkspaceMembershipID
	require.NoError(t, f.al.GetSessionStore().SetMeta(f.sid, session.MetaPatch{Owner: &f.wc.userID, WorkspaceID: &workspace}))
	f.al.SetMediaStore(store)
	const filename = "scope2162-upload.png"
	path := filepath.Join(t.TempDir(), filename)
	historyCrossGroupPNG(t, path)
	// Use the same real registry scope and metadata as the upload handler.
	ref, err := store.Store(path, media.MediaMeta{Filename: filename, ContentType: "image/png", Source: "upload:webchat", CleanupPolicy: media.CleanupPolicyForgetOnly}, "upload:"+f.sid)
	require.NoError(t, err)
	return f, ref, calls
}

func attachmentChoiceTurn(t *testing.T, f *effortProductionTurn, text, ref, provider, model, stage string) (agent.TurnEndStatus, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), busDeliveryTimeout)
	defer cancel()
	chatID := "scope2162-attachment-" + stage
	conn := makeTestConn()
	conn.userID = f.wc.userID
	conn.sendCh = make(chan []byte, 1024)
	t.Cleanup(conn.close)
	bindTestConnToSession(f.handler, chatID, f.sid, conn)
	var mediaRefs []string
	if ref != "" {
		mediaRefs = []string{ref}
	}
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	f.handler.handleChatMessageWithChoice(ctx, chatID, f.sid, text, "mia", mediaRefs, model,
		frameEffortChoice{provider: provider}, testHarnessWorkspaceMembershipID, chatID, nil, nil, conn)
	var codes []string
	for {
		select {
		case event := <-sub.C:
			switch p := event.Payload.(type) {
			case agent.ErrorPayload:
				if event.Kind == agent.EventKindError && p.SessionID == f.sid && p.Message != "" {
					codes = append(codes, p.Code)
				}
			case agent.TurnEndPayload:
				if event.Kind == agent.EventKindTurnEnd && p.SessionID == f.sid {
					return p.Status, codes
				}
			}
		case <-ctx.Done():
			t.Fatalf("the real attachment chat did not complete at %s: %v", stage, ctx.Err())
			return "", nil
		}
	}
}

func requireAttachmentChoiceInput(t *testing.T, req attachmentChoiceRequest) {
	t.Helper()
	assert.Equal(t, attachmentChoiceProvider, req.Provider, "actual HTTP provider")
	assert.Equal(t, attachmentChoiceModel, req.Model, "actual model name")
	assert.Equal(t, attachmentChoiceLimit, req.Limit, "actual answer limit")
	var textCopies int
	var imageURLs []string
	for _, msg := range req.Messages {
		if msg.Content == nil || string(msg.Content) == "null" {
			continue
		}
		if msg.Content[0] == '"' {
			var text string
			require.NoError(t, json.Unmarshal(msg.Content, &text))
			textCopies += strings.Count(text, attachmentChoiceText)
			continue
		}
		var parts []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} // not-wire-format: external provider wire fixture
		require.NoError(t, json.Unmarshal(msg.Content, &parts))
		for _, part := range parts {
			switch part.Type {
			case "text":
				textCopies += strings.Count(part.Text, attachmentChoiceText)
			case "image_url":
				imageURLs = append(imageURLs, part.ImageURL.URL)
			}
		}
	}
	assert.Equal(t, 1, textCopies, "the actual request must include the person's earlier text exactly once")
	require.Len(t, imageURLs, 1, "the actual request must include one image part, not just an attachment label")
	encoded, ok := strings.CutPrefix(imageURLs[0], "data:image/png;base64,")
	require.True(t, ok, "the image part must transmit PNG bytes")
	data, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	pic, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	// historyCrossGroupPNG creates a one-pixel image of this exact color.
	assert.Equal(t, image.Rect(0, 0, 1, 1), pic.Bounds())
	assert.Equal(t, color.NRGBA{R: 17, G: 31, B: 47, A: 255}, color.NRGBAModel.Convert(pic.At(0, 0)), "the transferred image must be the one uploaded by the person")
}
