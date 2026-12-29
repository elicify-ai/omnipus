//go:build s1seams

package providers

import (
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageSendsAfterAnUnrelatedSettingsSave(t *testing.T) {
	peer, picture := newImageConnectionPeer(t)
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	store := laneB1FactsStore(t)
	row := imageConnectionKeyRow(t, store)
	cfg := &config.Config{Providers: []*config.ModelConfig{row}}
	caller, err := NewImageCaller(imagefixture.Provider, 1<<20, func() (*config.Config, *credentials.Store) {
		return cfg, store
	}, func() error { return nil })
	require.NoError(t, err)

	cfg = &config.Config{Providers: []*config.ModelConfig{row}, Gateway: config.GatewayConfig{LogLevel: "warn"}}
	req := images.Request{Model: imagefixture.Model, Shape: "square", Quality: "medium", Prompt: "A blue triangle"}
	got, err := caller.Create(t.Context(), req)
	require.NoError(t, err, "an unrelated settings save preserves the selected connection")
	requests := peer.Requests()
	require.Len(t, requests, 1)
	assert.Equal(t, http.MethodPost, requests[0].Method)
	assert.Equal(t, req.Prompt, requests[0].Fields["prompt"])
	assert.Equal(t, picture, got.Data)
}

func TestCreateImageRefusesAChangedConnectionProxy(t *testing.T) {
	peer, _ := newImageConnectionPeer(t)
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	var earlierRequests, laterRequests atomic.Int32
	earlier := imageConnectionRelay(t, peer, func(*http.Request) { earlierRequests.Add(1) })
	later := imageConnectionRelay(t, peer, func(*http.Request) { laterRequests.Add(1) })
	store := laneB1FactsStore(t)
	row := imageConnectionKeyRow(t, store)
	row.Proxy = earlier
	cfg := &config.Config{Providers: []*config.ModelConfig{row}}
	caller, err := NewImageCaller(imagefixture.Provider, 1<<20, func() (*config.Config, *credentials.Store) {
		return cfg, store
	}, func() error { return nil })
	require.NoError(t, err, "the earlier proxy is a usable connection")

	replacement := *row
	replacement.Proxy = later
	cfg = &config.Config{Providers: []*config.ModelConfig{&replacement}}
	_, err = caller.Create(t.Context(), images.Request{
		Model: imagefixture.Model, Shape: "square", Quality: "medium", Prompt: "A blue triangle",
	})
	assert.Zero(t, earlierRequests.Load(), "no request uses the earlier proxy")
	assert.Zero(t, laterRequests.Load(), "no request uses the replacement proxy")
	assert.Empty(t, peer.Requests(), "no request reaches the picture provider")
	assertImageConnectionSignedOut(t, err)
}

func TestCreateImageUsesSignInWithoutFallingBackToAStoredKey(t *testing.T) {
	const provider, model = "openai-chatgpt", "gpt-image-2"
	const ref, key = "FIXTURE_IMAGE_OTHER_ROW", "fixture-not-an-api-key"
	const token = "fixture-not-a-sign-in-token"
	peer, picture := newImageConnectionPeer(t)
	var signInHeaders, otherHeaders atomic.Int32
	edge := imageConnectionRelay(t, peer, func(r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) == 1 && values[0] == "Bearer "+token {
			signInHeaders.Add(1)
		} else {
			otherHeaders.Add(1)
		}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return edge })
	store := laneB1FactsStore(t)
	laneB1StoreValue(t, store, ref, key)
	require.NoError(t, WriteStoreOAuthCredential(provider, store, OAuthCredential{
		AccessToken: token, AccountID: "fixture-account", ExpiresAt: time.Now().Add(time.Hour),
	}))
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: provider, Model: "fixture-key-model", AuthMethod: config.AuthMethodAPIKey, APIKeyRef: ref},
		{Provider: provider, Model: model, AuthMethod: config.AuthMethodSignIn},
	}}
	build := func() (images.Caller, error) {
		return NewImageCaller(provider, 1<<20, func() (*config.Config, *credentials.Store) {
			return cfg, store
		}, func() error { return nil })
	}
	caller, err := build()
	require.NoError(t, err, "the sign-in is used even when the key row comes first")
	req := images.Request{Model: model, Shape: "square", Quality: "medium", Prompt: "A blue triangle"}
	got, err := caller.Create(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, peer.Requests(), 1)
	assert.Equal(t, picture, got.Data)
	assert.EqualValues(t, 1, signInHeaders.Load(), "the request carries exactly one Authorization value, from the sign-in")
	assert.Zero(t, otherHeaders.Load(), "no request carries other authorization")

	require.NoError(t, DeleteStoreOAuthCred(provider, store))
	stored, err := store.Get(ref)
	require.NoError(t, err, "the other row still has its stored key")
	require.True(t, stored == key, "signing out leaves the other row's key intact")
	caller, err = build()
	if err == nil {
		_, err = caller.Create(t.Context(), req)
	}
	assert.Len(t, peer.Requests(), 1, "without a sign-in no further request is sent")
	assert.EqualValues(t, 1, signInHeaders.Load())
	assert.Zero(t, otherHeaders.Load())
	assertImageConnectionSignedOut(t, err)
}

func newImageConnectionPeer(t *testing.T) (*imagefixture.Server, []byte) {
	t.Helper()
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	return imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	}), picture
}

func imageConnectionKeyRow(t *testing.T, store *credentials.Store) *config.ModelConfig {
	t.Helper()
	const ref = "FIXTURE_IMAGE_SETTINGS_SAVE"
	laneB1StoreValue(t, store, ref, "fixture-not-an-api-key")
	return &config.ModelConfig{
		Provider: imagefixture.Provider, Model: imagefixture.Model, AuthMethod: config.AuthMethodAPIKey, APIKeyRef: ref,
	}
}

func imageConnectionRelay(t *testing.T, peer *imagefixture.Server, observe func(*http.Request)) string {
	t.Helper()
	target, err := url.Parse(peer.URL)
	require.NoError(t, err)
	relay := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observe(r)
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func assertImageConnectionSignedOut(t *testing.T, err error) {
	t.Helper()
	var failure *images.Error
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, images.CaseSignedOut, failure.Case)
	assert.Equal(t, images.KindSignInAgain, failure.Kind())
}
