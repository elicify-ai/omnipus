// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
		ConnectionCredential: func(saved *config.ModelConfig) string {
			return connectionCredential(nil, saved)
		},
		Client: &http.Client{Transport: modelMetadataTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, liveConnectionProbe{r.Method, r.URL.Host, r.URL.Path, r.Header.Values("Authorization")})
			return metadataSizeAnswer(model, window), nil
		})},
	})
	t.Cleanup(ll.Close)
	agent.InstallLiveLimits(ll)
	t.Cleanup(func() { agent.InstallLiveLimits(nil) })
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

// FR-13: the size question uses the selected saved address and only its key.
func TestLocalModelMetadata_NamedInternetConnectionSuppliesItsOwnKey(t *testing.T) {
	useLocalMetadataCatalog(t)
	const provider, model = "office-model-service", "meeting-model"
	const selected = "https://meetings.example.test/v1"
	const otherRef, selectedRef = "OMNIPUS_TEST_OFFICE_OTHER_KEY", "OMNIPUS_TEST_OFFICE_SELECTED_KEY"
	const selectedKey = "fixture-meetings-key"
	const window = 32768 // Context length advertised by the selected fixture.
	t.Setenv(otherRef, "fixture-office-key")
	t.Setenv(selectedRef, selectedKey)
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: provider, Custom: true, Protocol: "openai-compatible", APIBase: "https://office.example.test/v1", Model: "office-model", APIKeyRef: otherRef},
		{Provider: provider, Custom: true, Protocol: "openai-compatible", APIBase: selected, Model: model, APIKeyRef: selectedRef},
	}}
	source := staticConfigSource{cfg: cfg}
	type question struct {
		method, address string
		authorization   []string
	}
	var mu sync.Mutex
	var questions []question
	ll := agent.NewLiveLimits(agent.LiveLimitsOptions{
		CachePath:            filepath.Join(t.TempDir(), "limits.json"),
		Credential:           func(id string) string { return providerCredential(source, nil, id) },
		ConnectionCredential: func(row *config.ModelConfig) string { return connectionCredential(nil, row) },
		Client: &http.Client{Transport: modelMetadataTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			questions = append(questions, question{r.Method, r.URL.String(), r.Header.Values("Authorization")})
			return metadataSizeAnswer(model, window), nil
		})},
	})
	t.Cleanup(ll.Close)
	agent.InstallLiveLimits(ll)
	t.Cleanup(func() { agent.InstallLiveLimits(nil) })

	agent.ResolveWindow(cfg, provider, model, "")
	ll.Wait()
	got := agent.ResolveWindow(cfg, provider, model, "")
	ll.Wait()
	require.Equal(t, []question{{http.MethodGet, selected + "/models", []string{"Bearer " + selectedKey}}}, questions,
		"exactly one size question goes to the selected address with only its saved key")
	assert.Equal(t, agent.WindowResolution{Window: window, Source: agent.WindowSourceLive}, got,
		"the selected connection's size is used")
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
	agent.InstallLiveLimits(ll)
	t.Cleanup(func() { agent.InstallLiveLimits(nil) })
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

func TestLocalModelMetadata_ConnectionUsesCurrentAllowedAddresses(t *testing.T) {
	useLocalMetadataCatalog(t)
	t.Cleanup(config.SetEdition(config.EditionHosted))
	t.Cleanup(func() { common.SetEndpointAllowlist(nil) })
	const provider, first, second = "lmstudio", "first-permitted-model", "next-model"
	const window = 32768
	var mu sync.Mutex
	var received []string
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, err := fmt.Fprintf(w, `{"data":[{"id":%q,"context_length":%d},{"id":%q,"context_length":%d}]}`, first, window, second, window)
		assert.NoError(t, err)
	}))
	t.Cleanup(peer.Close)
	address, err := url.Parse(peer.URL)
	require.NoError(t, err)
	row := &config.ModelConfig{Provider: provider, Model: first, Models: []string{first, second}, APIBase: peer.URL + "/v1"}
	cfg := &config.Config{Providers: []*config.ModelConfig{row}}
	common.SetEndpointAllowlist([]string{address.Hostname()})

	client := sizeQuestionClient()
	require.NotNil(t, client)
	transport, isTransport := client.Transport.(*http.Transport)
	require.True(t, isTransport, "the size question client uses a plain HTTP transport")
	t.Cleanup(transport.CloseIdleConnections)
	var dispatched atomic.Int32
	client.Transport = modelMetadataTransport(func(r *http.Request) (*http.Response, error) {
		if dispatched.Add(1) == 2 {
			// Settings change after the question is prepared, before it connects.
			common.SetEndpointAllowlist(nil)
		}
		return transport.RoundTrip(r)
	})
	ll := agent.NewLiveLimits(agent.LiveLimitsOptions{CachePath: filepath.Join(t.TempDir(), "limits.json"), Client: client})
	t.Cleanup(ll.Close)
	agent.InstallLiveLimits(ll)
	t.Cleanup(func() { agent.InstallLiveLimits(nil) })
	agent.ResolveWindow(cfg, provider, first, "")
	ll.Wait()
	want := agent.WindowResolution{Window: window, Source: agent.WindowSourceLive}
	require.Equal(t, want, agent.ResolveWindow(cfg, provider, first, ""), "the first HTTP exchange completes")
	require.True(t, common.EndpointExplicitlyAllowed(row.APIBase))

	agent.ResolveWindow(cfg, provider, second, "")
	ll.Wait()
	require.Equal(t, int32(2), dispatched.Load(), "the second model has its own prepared question")
	assert.Equal(t, agent.LiveWindowNoAnswer, ll.LastFailure(provider, row.APIBase, second), "the second question is refused before reaching the peer")
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"GET /v1/models"}, received)
}
