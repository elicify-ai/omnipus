// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

type liveConnectionProbe struct {
	method, host, path string
	auth               []string
}

// FR-13 / row 17 credential half. The agent-side test proves which base the
// turn reaches. Here the gateway supplies the REAL credential resolver; test
// the two selected addresses independently so an early turn refusal cannot
// hide sending the wrong connection's key. Only the upstream is stubbed.
func TestLocalModelFirstMessage_Row17_LookupUsesConnectionKey(t *testing.T) {
	c, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err)
	agent.SetWindowCatalog(c)
	t.Cleanup(func() { agent.SetWindowCatalog(nil) })
	const firstModel, secondModel = "cold-local-model", "second-local-model"
	const firstRef, secondRef = "OMNIPUS_TEST_FR13_FIRST_KEY", "OMNIPUS_TEST_FR13_SECOND_KEY"
	const firstKey, secondKey = "fixture-first-connection", "fixture-second-connection"
	t.Setenv(firstRef, firstKey)
	t.Setenv(secondRef, secondKey)

	for _, tc := range []struct {
		name, secondRef string
		secondAuth      []string
		secondUsesShow  bool
	}{
		{"two_different_keys", secondRef, []string{"Bearer " + secondKey}, false},
		{"second_has_no_key", "", nil, false},
		{"second_show_uses_its_own_key", secondRef, []string{"Bearer " + secondKey}, true},
		{"second_show_has_no_key", "", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type peer struct {
				server *httptest.Server
				mu     sync.Mutex
				calls  []liveConnectionProbe
			}
			serve := func(model string, window int, useShow bool) *peer {
				p := &peer{}
				p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					p.mu.Lock()
					p.calls = append(p.calls, liveConnectionProbe{r.Method, r.Host, r.URL.Path, r.Header.Values("Authorization")})
					p.mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					switch {
					case r.Method == http.MethodGet && r.URL.Path == "/api/ps":
						if useShow {
							// Successful response: this model is installed but not loaded.
							if _, err := fmt.Fprint(w, `{"models":[]}`); err != nil {
								t.Errorf("write loaded models: %v", err)
							}
							return
						}
						if _, err := fmt.Fprintf(w, `{"models":[{"name":%q,"context_length":%d}]}`, model, window); err != nil {
							t.Errorf("write size: %v", err)
						}
					case useShow && r.Method == http.MethodPost && r.URL.Path == "/api/show":
						var request map[string]string
						if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["model"] != model {
							t.Errorf("Ollama show: model = %q, want %q (decode error: %v)", request["model"], model, err)
							http.Error(w, "unexpected model", http.StatusBadRequest)
							return
						}
						if _, err := fmt.Fprintf(w, `{"model_info":{"llama.context_length":%d}}`, window); err != nil {
							t.Errorf("write show size: %v", err)
						}
					default:
						t.Errorf("unexpected Ollama lookup %s %s", r.Method, r.URL)
						http.Error(w, "unexpected route", http.StatusBadRequest)
					}
				}))
				t.Cleanup(p.server.Close)
				return p
			}
			// Each model selects one connection as a real turn would. Different
			// limits also prevent one connection's answer standing in for the other.
			const firstSize, secondSize = 32768, 65536
			a, b := serve(firstModel, firstSize, false), serve(secondModel, secondSize, tc.secondUsesShow)
			cfg := &config.Config{Providers: []*config.ModelConfig{
				{Provider: "ollama", Protocol: "ollama", APIBase: a.server.URL + "/v1", Model: firstModel, APIKeyRef: firstRef},
				{Provider: "ollama", Protocol: "ollama", APIBase: b.server.URL + "/v1", Model: secondModel, APIKeyRef: tc.secondRef},
			}}
			ll := newLiveLimitsForBoot(t.TempDir(), nil, staticConfigSource{cfg: cfg}, nil)
			t.Cleanup(ll.Close)
			for i, p := range []*peer{a, b} {
				row := cfg.Providers[i]
				_, ready := ll.Lookup(row.Provider, row.APIBase, row.Model)
				assert.False(t, ready, "fresh connection %d has a cold cache", i+1)
				ll.Wait()
				hit, ready := ll.Lookup(row.Provider, row.APIBase, row.Model)
				assert.True(t, ready, "wire response populated the cache for connection %d", i+1)
				assert.Equal(t, []int{firstSize, secondSize}[i], hit, "size came from connection %d", i+1)
				ll.Wait()
				p.mu.Lock()
				calls := append([]liveConnectionProbe(nil), p.calls...)
				p.mu.Unlock()
				wantAuth := []string{"Bearer " + firstKey}
				if i == 1 {
					wantAuth = tc.secondAuth
				}
				if i == 1 && tc.secondUsesShow {
					host := p.server.Listener.Addr().String()
					assert.Equal(t, []liveConnectionProbe{
						{http.MethodGet, host, "/api/ps", wantAuth},
						{http.MethodPost, host, "/api/show", wantAuth},
					}, calls, "exactly ps then show, each with only this connection's authorization (or no header)")
					continue
				}
				assert.Equal(t, []liveConnectionProbe{{http.MethodGet, p.server.Listener.Addr().String(), "/api/ps", wantAuth}}, calls,
					"exactly one size request to connection %d, with only its own authorization (or no header)", i+1)
			}
		})
	}
}
