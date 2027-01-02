//go:build s1seams

package agent

import (
	"image/color"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageChatGPTFailureDoesNotTryStoredOpenAIKey(t *testing.T) {
	const chatGPT, openAI = "openai-chatgpt", "openai"
	const keyRef, fixtureKey, model = "FIXTURE_OPENAI", "fixture-inert-value", "gpt-image-2"
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	chat := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusInternalServerError, Body: []byte(`{"error":{"message":"fixture error without an identified reason"}}`)}
	})
	var openAICalls, expectedWire atomic.Int32
	keyEndpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openAICalls.Add(1)
		// Store only the count of expected requests; no credential leaves the handler.
		if r.Method == http.MethodPost && r.URL.Path == "/v1/images/generations" && r.Header.Get("Authorization") == "Bearer "+fixtureKey {
			expectedWire.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(imagefixture.Answer(picture, `{"input_tokens":20,"output_tokens":343,"total_tokens":363}`))
	}))
	t.Cleanup(keyEndpoint.Close)
	imagefixture.WithAddress(t, func(provider, _ string) string {
		if provider == openAI {
			return keyEndpoint.URL
		}
		return chat.URL
	})
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Agents.Defaults.ImageCreationModel = &config.ImageCreationModel{Provider: chatGPT, Model: model}
		cfg.Providers = []*config.ModelConfig{
			{Provider: chatGPT, Model: model, AuthMethod: config.AuthMethodSignIn},
			{Provider: openAI, Model: model, AuthMethod: config.AuthMethodAPIKey, APIKeyRef: keyRef},
		}
	}, loopImageStep(loopImageCall("chatgpt", "first account", "failed.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("openai", "chosen key control", "control.png")), loopImageTerminal())
	require.NoError(t, f.cred.Set(keyRef, fixtureKey))
	require.NoError(t, providers.WriteStoreOAuthCredential(chatGPT, f.cred, providers.OAuthCredential{
		AccessToken: "fixture-inert-sign-in-value", AccountID: "fixture-account", ExpiresAt: time.Now().Add(time.Hour),
	}))
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "ChatGPT failure turn"))
	got := chat.Requests()
	require.Len(t, got, 1, "the chosen sign-in reached its real HTTP edge once")
	assert.Equal(t, "/backend-api/codex/images/generations", got[0].Path)
	assert.Equal(t, "first account", got[0].Fields["prompt"])
	assert.Zero(t, openAICalls.Load(), "a ChatGPT failure never spends on a stored OpenAI key")
	assert.Equal(t, "error", f.savedCall(t, sid, "chatgpt").Status)
	f.assertDisk(t, "failed.png", nil)

	if _, present := images.OfferFor(openAI); !present {
		t.Fatal("BLOCKED: OpenAI direct-key image connection not registered — required for T-14's positive control")
	}
	cfg, err := f.loop.GetConfig().Clone()
	require.NoError(t, err)
	cfg.Agents.Defaults.ImageCreationModel = &config.ImageCreationModel{Provider: openAI, Model: model}
	f.loop.mu.Lock()
	f.loop.cfg = cfg
	f.loop.mu.Unlock()
	sid, turn = f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "direct OpenAI key control"))
	assert.Equal(t, int32(1), openAICalls.Load(), "selecting the direct key makes exactly one request to its own address")
	assert.Equal(t, int32(1), expectedWire.Load(), "the positive control traversed the direct request route with the fixture credential")
	assert.Len(t, chat.Requests(), 1)
	assert.Equal(t, "success", f.savedCall(t, sid, "openai").Status)
	f.assertDisk(t, "control.png", picture)
}
