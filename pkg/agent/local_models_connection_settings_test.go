// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

func localSettingsHTTPResponse(status int, content string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(content)), Header: http.Header{"Content-Type": {"application/json"}}}
}

func localSettingsModelList(model string) string {
	return fmt.Sprintf(`{"data":[{"id":%q,"context_length":%d}]}`, model, firstWindow)
}

func localSettingsCatalog(t *testing.T) {
	t.Helper()
	c, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err)
	previous := windowCatalog()
	SetWindowCatalog(c)
	t.Cleanup(func() { SetWindowCatalog(previous) })
}

func TestLocalModelSettings_UnusableConnectionsDoNotAskForSize(t *testing.T) {
	first := localChatRow("lmstudio", "http://first.saved.example.test", firstModel, false)
	second := localChatRow("lmstudio", "http://second.saved.example.test", firstModel, false)
	peer := &localChatPeer{}
	first.Proxy = peer.serve(t, false)
	second.Proxy = first.Proxy
	first.APIKeyRef, second.APIKeyRef = "OMNIPUS_TEST_LOCAL_FIRST_UNSET", "OMNIPUS_TEST_LOCAL_SECOND_UNSET"
	t.Setenv(first.APIKeyRef, "")
	t.Setenv(second.APIKeyRef, "")
	f, ll := newFirstFixture(t, second, false, nil, first)
	var questions atomic.Int32
	ll.client.Transport = localSizeTransportFunc(func(*http.Request) (*http.Response, error) {
		questions.Add(1)
		return localSettingsHTTPResponse(http.StatusOK, localSettingsModelList(firstModel)), nil
	})

	assert.True(t, ResolveWindow(f.al.GetConfig(), first.Provider, firstModel, "").Unknown)
	msg := firstMessage(t, f, second, false, "use the saved model connection")
	firstKeepInput(t, f, &msg, "unavailable-connection-input")
	got := firstRead(t, firstStart(t, f, msg).done, "refusal when no connection can be used")
	ll.Wait()
	assert.Zero(t, questions.Load(), "neither a saved endpoint nor the catalog is asked")
	assert.Empty(t, peer.requests(), "neither saved connection receives a chat request")
	assert.Error(t, got.err)
	assert.Empty(t, got.answer)
	require.Len(t, got.errors, 1)
	assert.Equal(t, "model_route_unavailable", WireLLMError(got.errors[0]).Code)
}

func TestLocalModelSettings_NoSavedConnectionsAskTheCatalog(t *testing.T) {
	localSettingsCatalog(t)
	before := liveWindowLookup()
	t.Cleanup(func() { SetLiveWindowLookup(before) })
	var calls []string
	ll := NewLiveLimits(LiveLimitsOptions{
		CachePath: filepath.Join(t.TempDir(), "limits.json"),
		Client: &http.Client{Transport: localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
			calls = append(calls, r.Method+" "+r.URL.String())
			return localSettingsHTTPResponse(http.StatusOK, localSettingsModelList(firstModel)), nil
		})},
	})
	t.Cleanup(ll.Close)
	SetLiveWindowLookup(ll.Lookup)
	cfg := &config.Config{}
	ResolveWindow(cfg, "lmstudio", firstModel, "")
	ll.Wait()
	got := ResolveWindow(cfg, "lmstudio", firstModel, "")
	ll.Wait()
	assert.Equal(t, []string{"GET http://127.0.0.1:1234/v1/models"}, calls)
	assert.Equal(t, firstWindow, got.Window)
}

func TestLocalModelSettings_RequestAddressDetailsStayOutOfLocalRecords(t *testing.T) {
	const owner, password = "fixture-url-user", "fixture-url-password"
	const query, fragment = "fixture-query-value", "fixture-fragment-value"
	peer := &localChatPeer{}
	endpoint := peer.serve(t, false)
	saved, err := url.Parse(endpoint + "/v1")
	require.NoError(t, err)
	saved.User, saved.RawQuery, saved.Fragment = url.UserPassword(owner, password), "selection="+query, fragment
	target := localChatRow("lmstudio", endpoint, firstModel, false)
	target.APIBase = saved.String()
	target.Models = append(target.Models, firstOtherModel)
	file := filepath.Join(t.TempDir(), "provider.log")
	priorLevel := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() { logger.SetLevel(priorLevel) })
	t.Cleanup(logger.DisableConsole())
	require.NoError(t, logger.EnableFileLogging(file))
	t.Cleanup(logger.DisableFileLogging)
	logger.Info("fixture log capture is active")
	f, ll := newFirstFixture(t, target, false, nil)

	var requests []*url.URL
	var mu sync.Mutex
	ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		copyURL := *r.URL
		requests = append(requests, &copyURL)
		if len(requests) == 1 {
			return localSettingsHTTPResponse(http.StatusOK, localSettingsModelList(firstModel)), nil
		}
		return localSettingsHTTPResponse(http.StatusServiceUnavailable, `{"error":"endpoint unavailable"}`), nil
	})
	ll.Lookup(target.Provider, target.APIBase, firstModel)
	ll.Wait()
	cache, err := os.ReadFile(ll.CachePath())
	require.NoError(t, err, "successful probe must populate the real cache file")
	require.Contains(t, string(cache), firstModel)

	other := *target
	other.Model = firstOtherModel
	msg := firstMessage(t, f, &other, false, "a request that is refused")
	firstKeepInput(t, f, &msg, "saved-address-refusal-input")
	result := firstRead(t, firstStart(t, f, msg).done, "visible refusal")
	ll.Wait()
	require.Error(t, result.err)
	assert.Empty(t, result.answer)
	assert.Empty(t, peer.requests(), "the failed size question does not start a completion")
	require.Len(t, result.errors, 1)
	wire := WireLLMError(result.errors[0])
	visible := wire.Message
	if wire.Detail != nil {
		visible += "\n" + *wire.Detail
	}
	entries, err := f.store.ReadTranscript(msg.SessionID)
	require.NoError(t, err)
	var persisted []string
	for _, entry := range entries {
		if entry.ErrorCode != "" {
			persisted = append(persisted, entry.Content)
		}
	}
	require.Len(t, persisted, 1, "the failure is recorded in history")
	logs, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(logs), "fixture log capture is active")
	for _, secret := range []string{owner, password, query, fragment} {
		assert.NotContains(t, string(logs), secret, "log")
		assert.NotContains(t, visible, secret, "live error and detail")
		assert.NotContains(t, result.err.Error(), secret, "returned error")
		assert.NotContains(t, persisted[0], secret, "recorded error")
		assert.NotContains(t, string(cache), secret, "cache")
	}
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, requests, 2, "both actual size requests reached the HTTP boundary")
	for _, request := range requests {
		assert.Equal(t, saved.Host, request.Host)
		assert.Equal(t, "/v1/models", request.Path)
		require.NotNil(t, request.User)
		assert.Equal(t, owner, request.User.Username())
		pw, ok := request.User.Password()
		assert.True(t, ok)
		assert.Equal(t, password, pw)
		assert.Equal(t, query, request.Query().Get("selection"))
	}
}

func TestLocalModelSettings_CredentialChangeReasksAfterUnauthorized(t *testing.T) {
	localSettingsCatalog(t)
	for _, mode := range []string{"key", "password"} {
		t.Run(mode, func(t *testing.T) {
			const previous, next = "fixture-previous", "fixture-current"
			key, base := previous, "http://127.0.0.1:1234/v1"
			oldHeader, newHeader := "Bearer "+previous, "Bearer "+next
			if mode == "password" {
				key, base = "", "http://fixture:"+previous+"@127.0.0.1:1234/v1"
				oldHeader = "Basic " + base64.StdEncoding.EncodeToString([]byte("fixture:"+previous))
				newHeader = "Basic " + base64.StdEncoding.EncodeToString([]byte("fixture:"+next))
			}
			var headers []string
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			ll := NewLiveLimits(LiveLimitsOptions{
				CachePath:       filepath.Join(t.TempDir(), "limits.json"),
				LocalCredential: func(string, string, string) string { return key },
				Now:             func() time.Time { return now },
				Client: &http.Client{Transport: localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
					header := r.Header.Get("Authorization")
					headers = append(headers, header)
					if header == newHeader {
						return localSettingsHTTPResponse(http.StatusOK, localSettingsModelList(firstModel)), nil
					}
					return localSettingsHTTPResponse(http.StatusUnauthorized, `{"error":"not authorized"}`), nil
				})},
			})
			t.Cleanup(ll.Close)
			ll.Lookup("lmstudio", base, firstModel)
			ll.Wait()
			_, ready := ll.Lookup("lmstudio", base, firstModel)
			ll.Wait()
			assert.False(t, ready)
			assert.Equal(t, []string{oldHeader}, headers, "unchanged credentials do not retry immediately")
			now = now.Add(15*time.Minute - time.Second)
			_, ready = ll.Lookup("lmstudio", base, firstModel)
			ll.Wait()
			assert.False(t, ready)
			assert.Equal(t, []string{oldHeader}, headers, "unchanged credentials stay in the pause")
			if mode == "key" {
				key = next
			} else {
				base = "http://fixture:" + next + "@127.0.0.1:1234/v1"
			}
			ll.Lookup("lmstudio", base, firstModel)
			ll.Wait()
			window, ready := ll.Lookup("lmstudio", base, firstModel)
			ll.Wait()
			assert.Equal(t, []string{oldHeader, newHeader}, headers, "credential change starts exactly one new question")
			assert.True(t, ready)
			assert.Equal(t, firstWindow, window)
		})
	}
}

func TestLocalModelSettings_HostedTurnUsesAllowedSavedConnection(t *testing.T) {
	t.Cleanup(config.SetEdition(config.EditionHosted))
	common.SetEndpointAllowlist([]string{"127.0.0.1"})
	t.Cleanup(func() { common.SetEndpointAllowlist(nil) })
	peer := newFirstPeer(t, http.StatusOK, firstWindow, false)
	allowed := firstTarget(peer, firstCustom)
	denied := localChatRow(allowed.Provider, "http://192.168.10.20", firstModel, true)
	deniedPeer := &localChatPeer{}
	denied.Proxy = deniedPeer.serve(t, false)
	require.False(t, common.EndpointExplicitlyAllowed(denied.APIBase))
	require.True(t, common.EndpointExplicitlyAllowed(allowed.APIBase))
	f, ll := newFirstFixture(t, allowed, false, nil, denied)
	inner := ll.client.Transport
	var deniedQuestions atomic.Int32
	ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != peer.host() {
			deniedQuestions.Add(1)
			return nil, fmt.Errorf("size fixture cannot send to that destination")
		}
		return inner.RoundTrip(r)
	})
	pair, ok := modelresolve.Pair(&config.Config{Providers: []*config.ModelConfig{denied, allowed}}, allowed.Provider, firstModel)
	assert.True(t, ok)
	assert.Same(t, allowed, pair)
	msg := firstMessage(t, f, allowed, false, "use the allowed saved connection")
	firstCheckAnswered(t, firstRead(t, firstStart(t, f, msg).done, "answer from the allowed connection"))
	ll.Wait()
	assert.Zero(t, deniedQuestions.Load(), "size is not asked of the disallowed connection")
	assert.Empty(t, deniedPeer.requests(), "chat does not use the disallowed connection")
	metadata, _ := peer.requests()
	assert.Equal(t, []localChatRequest{{http.MethodGet, peer.host(), "/v1/models", ""}}, metadata)
	firstCheckCalls(t, peer, firstModel, []string{msg.Content})
}
