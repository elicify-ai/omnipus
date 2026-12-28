// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

type modelMetadataTransport func(*http.Request) (*http.Response, error)

func (fn modelMetadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func metadataSizeAnswer(model string, size int) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"data":[{"id":%q,"context_length":%d}]}`, model, size)))}
}

func TestLocalModelMetadata_ListedConnectionSuppliesItsOwnKey(t *testing.T) {
	useLocalMetadataCatalog(t)
	const provider, model = "saved-connections", "listed-model"
	const ref, key = "OMNIPUS_TEST_LISTED_LOCAL_CONNECTION", "fixture-listed-connection"
	const public, private = "https://first.example.test/v1", "http://192.168.10.20/v1"
	const window = 32768
	t.Setenv(ref, key)
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: provider, Custom: true, Protocol: "openai-compatible", APIBase: public, Model: "public-model"},
		{Provider: provider, Custom: true, Protocol: "openai-compatible", APIBase: private, Model: "private-model", Models: []string{model}, APIKeyRef: ref},
	}}
	var mu sync.Mutex
	var calls []liveConnectionProbe
	ll := agent.NewLiveLimits(agent.LiveLimitsOptions{
		CachePath: filepath.Join(t.TempDir(), "limits.json"),
		LocalCredential: func(provider, base, model string) string {
			return localConnectionCredential(staticConfigSource{cfg: cfg}, nil, provider, base, model)
		},
		Client: &http.Client{Transport: modelMetadataTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, liveConnectionProbe{r.Method, r.URL.Host, r.URL.Path, r.Header.Values("Authorization")})
			return metadataSizeAnswer(model, window), nil
		})},
	})
	t.Cleanup(ll.Close)
	agent.SetLiveWindowLookup(ll.Lookup)
	t.Cleanup(func() { agent.SetLiveWindowLookup(nil) })
	agent.ResolveWindow(cfg, provider, model, "")
	ll.Wait()
	got := agent.ResolveWindow(cfg, provider, model, "")
	ll.Wait()
	assert.Equal(t, window, got.Window)
	assert.Equal(t, agent.WindowSourceLive, got.Source)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []liveConnectionProbe{{http.MethodGet, "192.168.10.20", "/v1/models", []string{"Bearer " + key}}}, calls)
}

func TestLocalModelMetadata_ReloadAppliesCurrentAllowedAddresses(t *testing.T) {
	useLocalMetadataCatalog(t)
	t.Cleanup(config.SetEdition(config.EditionHosted))
	t.Cleanup(func() { common.SetEndpointAllowlist(nil) })
	const oldHost, newHost = "localhost", "127.0.0.1"
	const oldProvider, newProvider = "lmstudio", "vllm"
	const firstModel, removedModel, addedModel = "first-model", "removed-connection-model", "added-connection-model"
	const window = 32768
	initial := &config.Config{Providers: []*config.ModelConfig{
		{Provider: oldProvider, Model: firstModel, Models: []string{firstModel, removedModel}, APIBase: "http://" + oldHost + ":1234/v1"},
		{Provider: newProvider, Model: addedModel, APIBase: "http://" + newHost + ":1234/v1"},
	}}
	initial.Sandbox.SSRF.AllowInternal = []string{oldHost}
	_, _, err := createStartupProvider(initial, true)
	require.NoError(t, err)
	require.True(t, common.EndpointExplicitlyAllowed(initial.Providers[0].APIBase))
	require.False(t, common.EndpointExplicitlyAllowed(initial.Providers[1].APIBase))

	var mu sync.Mutex
	var destinations []string
	ll := agent.NewLiveLimits(agent.LiveLimitsOptions{
		CachePath: filepath.Join(t.TempDir(), "limits.json"),
		Client: &http.Client{Transport: modelMetadataTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			destinations = append(destinations, r.Method+" "+r.URL.String())
			switch r.URL.Hostname() {
			case oldHost:
				return metadataSizeAnswer(firstModel, window), nil
			case newHost:
				return metadataSizeAnswer(addedModel, window), nil
			default:
				return nil, fmt.Errorf("unexpected size destination: %s", r.URL.Host)
			}
		})},
	})
	t.Cleanup(ll.Close)
	agent.SetLiveWindowLookup(ll.Lookup)
	t.Cleanup(func() { agent.SetLiveWindowLookup(nil) })
	resolve := func(cfg *config.Config, provider, model string) agent.WindowResolution {
		t.Helper()
		agent.ResolveWindow(cfg, provider, model, "")
		ll.Wait()
		got := agent.ResolveWindow(cfg, provider, model, "")
		ll.Wait()
		return got
	}
	assert.Equal(t, window, resolve(initial, oldProvider, firstModel).Window, "the address was allowed before the settings change")
	assert.True(t, resolve(initial, newProvider, addedModel).Unknown, "the second address was not yet allowed")

	updated, err := initial.Clone()
	require.NoError(t, err)
	updated.Sandbox.SSRF.AllowInternal = []string{newHost}
	_, _, err = createStartupProvider(updated, true)
	require.NoError(t, err)
	require.False(t, common.EndpointExplicitlyAllowed(updated.Providers[0].APIBase))
	require.True(t, common.EndpointExplicitlyAllowed(updated.Providers[1].APIBase))
	assert.True(t, resolve(updated, oldProvider, removedModel).Unknown, "the removed address is no longer asked")
	assert.Equal(t, window, resolve(updated, newProvider, addedModel).Window, "the same resolver can ask the newly allowed address immediately")

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"GET http://localhost:1234/v1/models", "GET http://127.0.0.1:1234/v1/models"}, destinations)
}
