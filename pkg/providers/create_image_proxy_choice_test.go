//go:build s1seams

package providers

import (
	"context"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestImageModelListAndPictureUseTheSameConnectedRowsProxy(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 166, A: 255})
	peer := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	target, err := url.Parse(peer.URL)
	require.NoError(t, err)
	reverse := httputil.NewSingleHostReverseProxy(target)
	var mu sync.Mutex
	var requests []string
	proxy := func(name string) *httptest.Server {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			requests = append(requests, name+" "+r.Method)
			mu.Unlock()
			if r.Method == http.MethodPost {
				reverse.ServeHTTP(w, r)
				return
			}
			// The live list uses HTTPS. Observe the CONNECT at the network
			// edge and refuse tunneling so the fixture never reaches a vendor.
			w.WriteHeader(http.StatusBadGateway)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	unused, selected := proxy("disconnected"), proxy("connected")
	store := laneB1FactsStore(t)
	const absent, present = "NO_IMAGE_PROXY_FIXTURE_KEY", "IMAGE_PROXY_FIXTURE_KEY"
	laneB1StoreValue(t, store, present, "fixture-only")
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: imagefixture.Provider, Model: "chat-model-a", AuthMethod: config.AuthMethodAPIKey, APIKeyRef: absent, Proxy: unused.URL},
		{Provider: imagefixture.Provider, Model: "chat-model-b", AuthMethod: config.AuthMethodAPIKey, APIKeyRef: present, Proxy: selected.URL},
	}}
	ctx := t.Context()
	models := NewImageModels(func(ctx context.Context, address string) ([]images.Model, error) {
		if address != selected.URL && address != unused.URL {
			return nil, fmt.Errorf("fixture refused an unexpected model-list route")
		}
		return images.OpenRouterModels(ctx, address)
	})
	listing := models.List(ctx, cfg, store, imagefixture.Provider)
	require.Len(t, listing.Groups, 1)
	require.Equal(t, imagefixture.Provider, listing.Groups[0].Provider)
	require.True(t, listing.Groups[0].ListFailed, "fixture proxy intentionally does not relay the list tunnel")
	caller, err := NewImageCaller(imagefixture.Provider, 1024, func() (*config.Config, *credentials.Store) {
		return cfg, store
	}, func() error { return nil })
	require.NoError(t, err)
	result, err := caller.Create(ctx, images.Request{Model: imagefixture.Model, Prompt: "A blue square", Shape: "square", Quality: "medium", CallID: "shared-proxy"})
	require.NoError(t, err)
	got := peer.Requests()
	require.Len(t, got, 1)
	assert.Equal(t, imagefixture.Model, got[0].Fields["model"])
	assert.Equal(t, "A blue square", got[0].Fields["prompt"])
	assert.Equal(t, picture, result.Data)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"connected CONNECT", "connected POST"}, requests)
}
