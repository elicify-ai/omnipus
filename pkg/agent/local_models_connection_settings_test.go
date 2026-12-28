// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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

func TestLocalModelSettings_UnusableSelfAddedConnectionDoesNotAskForSize(t *testing.T) {
	peer := newFirstPeer(t, http.StatusOK, firstWindow, false)
	target := firstTarget(peer, firstCustom)
	target.APIKeyRef = "OMNIPUS_TEST_SELF_ADDED_CONNECTION_KEY"
	t.Setenv(target.APIKeyRef, "")
	f, ll := newFirstFixture(t, target, false, nil)

	cfg := f.al.GetConfig()
	assert.True(t, ResolveWindow(cfg, target.Provider, target.Model, "").Unknown)
	ll.Wait()
	metadata, _ := peer.requests()
	assert.Empty(t, metadata, "a saved connection with an unresolved key receives no size question")

	msg := firstMessage(t, f, target, false, "use the saved local connection")
	firstKeepInput(t, f, &msg, "unusable-self-added-input")
	got := firstRead(t, firstStart(t, f, msg).done, "refusal when the saved connection cannot be used")
	ll.Wait()
	metadata, completions := peer.requests()
	assert.Empty(t, metadata, "the refused chat does not start a size question")
	assert.Empty(t, completions, "the refused chat does not start a completion")
	assert.Error(t, got.err)
	assert.Empty(t, got.answer)
	require.Len(t, got.errors, 1)
	assert.Equal(t, "model_route_unavailable", WireLLMError(got.errors[0]).Code)

	t.Setenv(target.APIKeyRef, "fixture-self-added-key")
	ResolveWindow(cfg, target.Provider, target.Model, "")
	ll.Wait()
	assert.Equal(t, firstWindow, ResolveWindow(cfg, target.Provider, target.Model, "").Window)
	metadata, completions = peer.requests()
	assert.Equal(t, []localChatRequest{{http.MethodGet, peer.host(), "/v1/models", ""}}, metadata, "the same peer can answer once the reference resolves")
	assert.Empty(t, completions)
}

func TestLocalModelSettings_NoSavedConnectionsAskTheCatalog(t *testing.T) {
	localSettingsCatalog(t)
	var calls []string
	ll := NewLiveLimits(LiveLimitsOptions{
		CachePath: filepath.Join(t.TempDir(), "limits.json"),
		Client: &http.Client{Transport: localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
			calls = append(calls, r.Method+" "+r.URL.String())
			return localSettingsHTTPResponse(http.StatusOK, localSettingsModelList(firstModel)), nil
		})},
	})
	t.Cleanup(ll.Close)
	InstallLiveLimits(ll)
	t.Cleanup(func() { InstallLiveLimits(nil) })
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
	var mu sync.Mutex
	var receivedQueries []string
	metadataPeer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			peer.mu.Lock()
			peer.calls = append(peer.calls, localChatRequest{method: r.Method, host: r.Host, path: r.URL.Path})
			peer.mu.Unlock()
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		receivedQueries = append(receivedQueries, r.URL.RawQuery)
		first := len(receivedQueries) == 1
		mu.Unlock()
		if !first {
			http.Error(w, "endpoint unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, err := io.WriteString(w, localSettingsModelList(firstModel))
		assert.NoError(t, err)
	}))
	t.Cleanup(metadataPeer.Close)
	endpoint := metadataPeer.URL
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
	transport := ll.client.Transport
	ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		copyURL := *r.URL
		requests = append(requests, &copyURL)
		mu.Unlock()
		return transport.RoundTrip(r)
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
	assert.Equal(t, []string{saved.RawQuery, saved.RawQuery}, receivedQueries, "both size questions carry the saved query to the provider")
	for _, request := range requests {
		assert.Equal(t, saved.Host, request.Host)
		require.NotNil(t, request.User)
		assert.Equal(t, owner, request.User.Username())
		pw, ok := request.User.Password()
		assert.True(t, ok)
		assert.Equal(t, password, pw)
	}
}

func TestLocalModelSettings_UnansweredSizeKeepsAddressDetailsOutOfLocalRecords(t *testing.T) {
	failures := []struct {
		name string
		err  error
	}{
		{"connection_refused", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}},
		{"timeout", context.DeadlineExceeded},
	}
	questions := []struct{ name, provider string }{
		{"models", "lmstudio"},
		{"ollama_ps", "ollama"},
		{"ollama_show", "ollama"},
	}
	for _, question := range questions {
		for _, failure := range failures {
			for _, field := range []string{"username", "query_value"} {
				t.Run(question.name+"/"+failure.name+"/"+field, func(t *testing.T) {
					checkLocalSettingsTransportFailure(t, question.provider, question.name == "ollama_show", field, failure.err)
				})
			}
		}
	}
}

func TestLocalModelSettings_BareQueryStaysOutOfLocalRecords(t *testing.T) {
	checkLocalSettingsTransportFailure(t, "lmstudio", false, "bare_query", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED})
}

func checkLocalSettingsTransportFailure(t *testing.T, provider string, show bool, field string, failure error) {
	t.Helper()
	const marker = "fixture-address-component-stays-private"
	const debugWitness = "fixture debug log capture is active"
	peer := &localChatPeer{}
	target := firstTarget(&firstPeer{address: peer.serve(t, false)}, provider)
	saved, err := url.Parse(target.APIBase)
	require.NoError(t, err)
	switch field {
	case "username":
		saved.User = url.User(marker)
	case "query_value":
		saved.RawQuery = "selection=" + url.QueryEscape(marker)
	case "bare_query":
		saved.RawQuery = url.QueryEscape(marker)
	default:
		t.Fatalf("unknown saved address field: %s", field)
	}
	target.APIBase = saved.String()
	target.Models = append(target.Models, firstOtherModel)

	logPath := filepath.Join(t.TempDir(), "provider.log")
	level := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() { logger.SetLevel(level) })
	t.Cleanup(logger.DisableConsole())
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	logger.Debug(debugWitness)
	f, ll := newFirstFixture(t, target, false, nil)

	var mu sync.Mutex
	var calls []string
	seeding := true
	ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, saved.Host, r.URL.Host, "size uses the saved connection")
		if field == "username" {
			wantPath := "/v1/models"
			if provider == "ollama" {
				wantPath = "/api/ps"
				if r.Method == http.MethodPost {
					wantPath = "/api/show"
				}
			}
			assert.Equal(t, wantPath, r.URL.Path)
		}
		if seeding {
			assert.Equal(t, http.MethodGet, r.Method, "seed the cache with a reported size")
			if provider == "ollama" {
				return localSettingsHTTPResponse(http.StatusOK, fmt.Sprintf(`{"models":[{"name":%q,"context_length":%d}]}`, firstModel, firstWindow)), nil
			}
			return localSettingsHTTPResponse(http.StatusOK, localSettingsModelList(firstModel)), nil
		}
		calls = append(calls, r.Method)
		if show && r.Method == http.MethodGet {
			return localSettingsHTTPResponse(http.StatusOK, `{"models":[]}`), nil
		}
		return nil, failure
	})
	ResolveWindow(f.al.GetConfig(), target.Provider, firstModel, "")
	ll.Wait()
	mu.Lock()
	seeding = false
	mu.Unlock()

	other := *target
	other.Model = firstOtherModel
	msg := firstMessage(t, f, &other, false, "keep this message after the size request")
	firstKeepInput(t, f, &msg, "unanswered-size-input")
	result := firstRead(t, firstStart(t, f, msg).done, "refusal when the size question has no answer")
	ll.Wait()
	checkLocalSizeRefusal(t, f, msg, result, "network", localConnectionCopy)
	assert.Empty(t, peer.requests(), "a refused size lookup does not start a completion")

	require.NotEmpty(t, calls, "the failure reached the HTTP transport")
	switch {
	case show:
		assert.Equal(t, []string{http.MethodGet, http.MethodPost}, calls, "the model details question follows an empty running model list")
	case provider == "ollama":
		assert.Equal(t, http.MethodGet, calls[0], "the running models question is the failed lookup's first request")
	default:
		assert.Equal(t, []string{http.MethodGet}, calls, "one model list request failed")
	}

	require.Error(t, result.err)
	assert.NotContains(t, result.err.Error(), marker, "returned error")
	require.Len(t, result.errors, 1)
	wire := WireLLMError(result.errors[0])
	assert.NotContains(t, wire.Message, marker, "live error message")
	if wire.Detail != nil {
		assert.NotContains(t, *wire.Detail, marker, "live error detail")
	}
	// checkLocalSizeRefusal checks the exact stored sentence against the reopened transcript.
	logBytes, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(logBytes), debugWitness)
	assert.NotContains(t, string(logBytes), marker, "debug log")
	cache, err := os.ReadFile(ll.CachePath())
	require.NoError(t, err)
	require.Contains(t, string(cache), firstModel, "a successful lookup populated the cache file")
	assert.NotContains(t, string(cache), marker, "cache file")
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

func TestLocalModelSettings_HostedAllowsNamedSavedConnection(t *testing.T) {
	t.Cleanup(config.SetEdition(config.EditionHosted))
	const host = "host1.example"
	for _, tc := range []struct {
		name         string
		allowAddress bool
	}{
		{"proxy_only", false},
		{"address_and_proxy", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := &localChatPeer{}
			row := localChatRow("lmstudio", "http://"+host+":1234", firstModel, false)
			row.Proxy = peer.serve(t, false)
			proxy, err := url.Parse(row.Proxy)
			require.NoError(t, err)
			require.NotEmpty(t, proxy.Hostname())
			allowed := []string{proxy.Hostname()}
			if tc.allowAddress {
				allowed = append(allowed, host)
			}
			common.SetEndpointAllowlist(allowed)
			t.Cleanup(func() { common.SetEndpointAllowlist(nil) })
			require.True(t, common.EndpointExplicitlyAllowed(row.Proxy))
			require.Equal(t, tc.allowAddress, common.EndpointExplicitlyAllowed(row.APIBase))

			f, ll := newFirstFixture(t, row, false, nil)
			var mu sync.Mutex
			var questions []localChatRequest
			ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
				mu.Lock()
				defer mu.Unlock()
				questions = append(questions, localChatRequest{r.Method, r.URL.Host, r.URL.Path, ""})
				return localSettingsHTTPResponse(http.StatusOK, localSettingsModelList(firstModel)), nil
			})
			connection, usable := modelresolve.Connection(f.al.GetConfig(), row.Provider, row.Model)
			assert.Equal(t, tc.allowAddress, usable, "connection usability depends on the saved address, not just its proxy")
			msg := firstMessage(t, f, row, false, "use the named local connection")
			result := firstRead(t, firstStart(t, f, msg).done, "outcome from the named connection")
			ll.Wait()
			mu.Lock()
			defer mu.Unlock()
			if !tc.allowAddress {
				assert.Error(t, result.err)
				assert.Empty(t, result.answer)
				assert.Empty(t, questions, "the disallowed saved address is not asked for a size")
				assert.Empty(t, peer.requests(), "the allowed proxy is not used to complete the turn")
				return
			}
			require.NotNil(t, connection)
			assert.Equal(t, row.APIBase, connection.APIBase, "the usable connection has the saved address")
			firstCheckAnswered(t, result)
			assert.Equal(t, []localChatRequest{{http.MethodGet, host + ":1234", "/v1/models", ""}}, questions)
			assert.Equal(t, []localChatRequest{localChatExpected(t, row, firstModel)}, peer.requests())
		})
	}
}
