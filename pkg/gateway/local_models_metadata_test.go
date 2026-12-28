// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

func useLocalMetadataCatalog(t *testing.T) {
	t.Helper()
	c, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err)
	agent.SetWindowCatalog(c)
	t.Cleanup(func() { agent.SetWindowCatalog(nil) })
}

func TestLocalModelMetadata_Row17_CatalogAddressDoesNotUseAnotherConnectionsKey(t *testing.T) {
	useLocalMetadataCatalog(t)
	const ref = "OMNIPUS_TEST_LOCAL_SAVED_CONNECTION"
	const key = "fixture-saved-connection"
	t.Setenv(ref, key)
	const saved, catalogAddress, model = "http://127.0.0.1:9999/v1", "http://localhost:11434/v1", "fixture-local-model"
	cfg := &config.Config{Providers: []*config.ModelConfig{{Provider: "ollama", APIBase: saved, Model: model, APIKeyRef: ref}}}
	source := staticConfigSource{cfg: cfg}
	assert.Equal(t, key, localConnectionCredential(source, nil, "ollama", saved, model))
	assert.Empty(t, localConnectionCredential(source, nil, "ollama", catalogAddress, model))
}

func TestLocalModelMetadata_Row17_OpenAICompatibleConnectionsUseTheirOwnStoredKeys(t *testing.T) {
	useLocalMetadataCatalog(t)
	for _, provider := range []string{"lmstudio", "vllm"} {
		t.Run(provider, func(t *testing.T) {
			store := newUnlockedStore(t, t.TempDir())
			t.Cleanup(store.Close)
			rows := make([]*config.ModelConfig, 0, 2)
			type recorded struct {
				mu    sync.Mutex
				calls []liveConnectionProbe
			}
			logs := make([]*recorded, 0, 2)
			for i := 1; i <= 2; i++ {
				model, key, ref := fmt.Sprintf("fixture-model-%d", i), fmt.Sprintf("fixture-key-%d", i), fmt.Sprintf("OMNIPUS_TEST_LOCAL_STORE_KEY_%d", i)
				t.Setenv(ref, "")
				require.NoError(t, store.Set(ref, key))
				log := new(recorded)
				logs = append(logs, log)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					log.mu.Lock()
					log.calls = append(log.calls, liveConnectionProbe{r.Method, r.Host, r.URL.Path, r.Header.Values("Authorization")})
					log.mu.Unlock()
					_, err := fmt.Fprintf(w, `{"data":[{"id":%q,"context_length":%d}]}`, model, 32768*i)
					assert.NoError(t, err)
				}))
				t.Cleanup(server.Close)
				rows = append(rows, &config.ModelConfig{Provider: provider, Model: model, APIBase: server.URL + "/v1", APIKeyRef: ref})
			}
			ll := newLiveLimitsForBoot(t.TempDir(), store, staticConfigSource{cfg: &config.Config{Providers: rows}}, nil)
			t.Cleanup(ll.Close)
			for _, row := range rows {
				assert.Empty(t, row.APIKey(), "the configured key is only in the credential store")
				_, found := ll.Lookup(provider, row.APIBase, row.Model)
				assert.False(t, found, "a cold connection has no size yet")
			}
			ll.Wait()
			for i, row := range rows {
				size, found := ll.Lookup(provider, row.APIBase, row.Model)
				assert.True(t, found)
				assert.Equal(t, 32768*(i+1), size)
				log := logs[i]
				log.mu.Lock()
				calls := append([]liveConnectionProbe(nil), log.calls...)
				log.mu.Unlock()
				expectedHost := row.APIBase[len("http://") : len(row.APIBase)-len("/v1")]
				assert.Equal(t, []liveConnectionProbe{{http.MethodGet, expectedHost, "/v1/models", []string{fmt.Sprintf("Bearer fixture-key-%d", i+1)}}}, calls)
			}
		})
	}
}

func TestLocalModelMetadata_Row23_DoesNotFollowRedirect(t *testing.T) {
	useLocalMetadataCatalog(t)
	const model = "redirected-model"
	var mu sync.Mutex
	var paths []string
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/v1/models" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		_, err := fmt.Fprintf(w, `{"data":[{"id":%q,"context_length":32768}]}`, model)
		assert.NoError(t, err)
	}))
	t.Cleanup(peer.Close)
	row := &config.ModelConfig{Provider: "lmstudio", APIBase: peer.URL + "/v1", Model: model}
	ll := newLiveLimitsForBoot(t.TempDir(), nil, staticConfigSource{cfg: &config.Config{Providers: []*config.ModelConfig{row}}}, nil)
	t.Cleanup(ll.Close)
	ll.Lookup(row.Provider, row.APIBase, row.Model)
	ll.Wait()
	size, found := ll.Lookup(row.Provider, row.APIBase, row.Model)
	assert.False(t, found, "a redirect is an answer without a size")
	assert.Zero(t, size)
	ll.Wait()
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"/v1/models"}, paths, "the size question stays at the requested URL")
}

func TestLocalModelMetadata_Row22_ReloadUsesNewAddressAndKeyOnFirstTurn(t *testing.T) {
	checkSavedLocalConnection(t, false)
}

func TestLocalModelMetadata_Row21_SizeAndChatUseTheAvailableConnectionsKey(t *testing.T) {
	checkSavedLocalConnection(t, true)
}

func checkSavedLocalConnection(t *testing.T, keepUnusableFirst bool) {
	t.Helper()
	useLocalMetadataCatalog(t)
	agent.SetLiveWindowLookup(nil)
	agent.SetLiveWindowInFlight(nil)
	t.Cleanup(func() { agent.SetLiveWindowLookup(nil); agent.SetLiveWindowInFlight(nil) })
	const model, owner = "fixture-reload-local", "fixture-owner"
	const key, ref, reply = "fixture-reloaded-connection", "OMNIPUS_TEST_LOCAL_RELOAD_KEY", "Answer from the new connection."
	t.Setenv(ref, key)
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	var mu sync.Mutex
	var requests []liveConnectionProbe
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, liveConnectionProbe{r.Method, r.Host, r.URL.Path, r.Header.Values("Authorization")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var err error
		switch r.Method + " " + r.URL.Path {
		case "GET /api/ps":
			_, err = fmt.Fprintf(w, `{"models":[{"name":%q,"context_length":98304}]}`, model)
		case "POST /v1/chat/completions":
			_, err = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, reply)
		default:
			t.Errorf("unexpected provider call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
		assert.NoError(t, err)
	}))
	t.Cleanup(peer.Close)
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("previous address received %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(old.Close)
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Provider: "ollama", Model: model}
	cfg.Agents.List = []config.AgentConfig{{ID: owner, Name: owner, Type: config.AgentTypeCore, Model: &config.AgentModelConfig{Provider: "ollama", Primary: model}}}
	cfg.Providers = []*config.ModelConfig{{Provider: "ollama", Protocol: "ollama", Model: model, APIBase: old.URL + "/v1"}}
	client, _, err := providers.CreateProviderFromConfig(cfg.Providers[0])
	require.NoError(t, err)
	messages := bus.NewMessageBus()
	t.Cleanup(messages.Close)
	loop := mustAgentLoop(t, cfg, messages, client)
	ll := newLiveLimitsForBoot(home, nil, loop, nil)
	t.Cleanup(ll.Close)
	agent.SetLiveWindowLookup(ll.Lookup)
	agent.SetLiveWindowInFlight(ll.InFlight)
	updated, err := cfg.Clone()
	require.NoError(t, err)
	selected := updated.Providers[0]
	if keepUnusableFirst {
		const missingRef = "OMNIPUS_TEST_LOCAL_UNRESOLVED_FIRST_KEY"
		t.Setenv(missingRef, "")
		unusable := *selected
		unusable.APIKeyRef = missingRef
		updated.Providers = []*config.ModelConfig{&unusable, selected}
	}
	selected.APIBase, selected.APIKeyRef = peer.URL+"/v1", ref
	newClient, _, err := providers.CreateProviderFromConfig(selected)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	require.NoError(t, loop.ReloadProviderAndConfig(ctx, newClient, updated))
	ll.Wait()
	answer, err := loop.ProcessDirectAs(ctx, owner, "Use the saved connection now.", "new-local-connection")
	assert.NoError(t, err)
	assert.Equal(t, reply, answer)
	ll.Wait()
	mu.Lock()
	defer mu.Unlock()
	host := peer.Listener.Addr().String()
	auth := []string{"Bearer " + key}
	assert.Equal(t, []liveConnectionProbe{{http.MethodGet, host, "/api/ps", auth}, {http.MethodPost, host, "/v1/chat/completions", auth}}, requests)
}

func TestLocalModelMetadata_Row21_CatalogOfferedCloudModelKeepsFirstConnection(t *testing.T) {
	const provider, model = "openrouter", "openai/gpt-4o-mini"
	require.True(t, providers.ProviderCatalog().Resolve(provider, model).Found(), "the catalog offers this model")
	first := &config.ModelConfig{Provider: provider, Model: "saved-cloud-model-a", APIBase: "https://first.example.test/v1"}
	second := &config.ModelConfig{Provider: provider, Model: "saved-cloud-model-b", APIBase: "https://second.example.test/v1"}
	cfg := &config.Config{Providers: []*config.ModelConfig{first, second}}
	row, ok := modelresolve.Pair(cfg, provider, model)
	require.True(t, ok, "a cloud model offered by the catalog remains selectable")
	assert.Same(t, first, row, "neither row names the model; the first usable row is selected")
}
