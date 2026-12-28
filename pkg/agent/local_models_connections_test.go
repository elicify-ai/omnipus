// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestLocalModelRouting_Row17_NoSavedAddressUsesCatalog(t *testing.T) {
	peer := newFirstPeer(t, http.StatusOK, firstWindow, false)
	target := firstTarget(peer, "ollama")
	target.APIBase = ""
	const catalogHost = "localhost:11434"
	previous := http.DefaultTransport
	dialer := &net.Dialer{}
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != catalogHost && !strings.HasPrefix(addr, "127.0.0.1:") {
			return nil, fmt.Errorf("unexpected provider destination %q", addr)
		}
		if addr == catalogHost {
			addr = peer.host()
		}
		return dialer.DialContext(ctx, network, addr)
	}}
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = previous; transport.CloseIdleConnections() })
	f, ll := newFirstFixture(t, target, false, peer)
	msg := firstMessage(t, f, target, false, "use the default local address")
	firstCheckAnswered(t, firstRead(t, firstStart(t, f, msg).done, "answer from the catalog address"))
	ll.Wait()
	metadata, completions := peer.requests()
	assert.Equal(t, []localChatRequest{{http.MethodGet, catalogHost, "/api/ps", ""}}, metadata)
	assert.Equal(t, []firstCompletion{{localChatRequest{http.MethodPost, catalogHost, "/v1/chat/completions", firstModel}, []string{msg.Content}}}, completions)
}

func TestLocalModelRouting_Row21_UnlistedPickRequiresFirstUsableConnectionToBeLocal(t *testing.T) {
	for _, tc := range []struct {
		name, localHost      string
		localFirst, unusable bool
	}{
		{"public_before_private_network", "192.168.10.20", false, false},
		{"private_network_before_public", "192.168.10.20", true, false},
		{"public_before_loopback", "127.0.0.1", false, false},
		{"loopback_before_public", "127.0.0.1", true, false},
		{"loopback_after_unbuildable_public", "127.0.0.1", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			private, public := &localChatPeer{}, &localChatPeer{}
			privateRow := localChatRow(firstCustom, "http://"+tc.localHost, localChatA, true)
			privateRow.Proxy = private.serve(t, false)
			publicRow := localChatRow(firstCustom, "http://provider.example.test", localChatA, true)
			publicRow.Proxy = public.serve(t, false)
			rows := []*config.ModelConfig{publicRow, privateRow}
			if tc.localFirst {
				rows[0], rows[1] = rows[1], rows[0]
			}
			if tc.unusable {
				publicRow.Protocol = "unsupported-protocol"
				_, _, err := providers.CreateProviderFromConfig(publicRow)
				require.ErrorContains(t, err, "protocol", "the first client cannot be constructed")
			}
			size := newFirstPeer(t, http.StatusOK, firstWindow, false)
			f, ll := newFirstFixture(t, rows[1], false, nil, rows[0])
			peerURL, err := url.Parse(size.address)
			require.NoError(t, err)
			inner := ll.client.Transport
			var otherSize atomic.Int32
			ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Hostname() != tc.localHost {
					otherSize.Add(1)
					return nil, fmt.Errorf("unexpected size destination: %s", r.URL.Host)
				}
				clone := r.Clone(r.Context())
				clone.Host = r.URL.Host
				clone.URL.Host = peerURL.Host
				return inner.RoundTrip(clone)
			})
			picked, ok := modelresolve.Pair(&config.Config{Providers: rows}, firstCustom, firstModel)
			msg := choiceChat(f.chatSession(t), "pick the unlisted model", firstCustom, firstModel)
			if tc.localFirst || tc.unusable {
				assert.True(t, ok)
				assert.Same(t, privateRow, picked)
				firstCheckAnswered(t, firstRead(t, firstStart(t, f, msg).done, "answer from the first usable private connection"))
				ll.Wait()
				metadata, _ := size.requests()
				assert.Equal(t, []localChatRequest{{http.MethodGet, tc.localHost, "/v1/models", ""}}, metadata)
				assert.Equal(t, []localChatRequest{localChatExpected(t, privateRow, firstModel)}, private.requests())
			} else {
				assert.False(t, ok, "an unlisted pick is refused when the first usable row is public")
				firstKeepInput(t, f, &msg, "unlisted-model-input")
				const wantRefusal = "cold-local-model from cold-window-fixture isn't available, so I didn't answer. Pick a new model in the agent's settings and send your message again."
				checkLocalSizeRefusal(t, f, msg, firstRead(t, firstStart(t, f, msg).done, "refusal for the unlisted model"), "model_unavailable", wantRefusal)
				ll.Wait()
				metadata, _ := size.requests()
				assert.Empty(t, metadata)
				assert.Empty(t, private.requests())
			}
			assert.Zero(t, otherSize.Load(), "no size question to the public connection")
			assert.Empty(t, public.requests(), "no chat request to the public connection")
		})
	}
}

func TestLocalModelRouting_Row21_AssignedUnlistedModelKeepsFirstUsableConnection(t *testing.T) {
	private, public := &localChatPeer{}, &localChatPeer{}
	publicRow := localChatRow(firstCustom, "http://provider.example.test", localChatA, true)
	publicRow.Proxy = public.serve(t, false)
	privateRow := localChatRow(firstCustom, "http://127.0.0.1", localChatA, true)
	privateRow.Proxy = private.serve(t, false)
	f, _ := newLocalChatFixture(t, &localChatPeer{}, publicRow, privateRow)
	f.stopLoop()
	f.cfg.Agents.List[0].Model = &config.AgentModelConfig{Provider: firstCustom, Primary: firstModel}
	f.open(t)
	msg := choiceChat(f.chatSession(t), "use the model set on the agent", "", "")
	firstCheckAnswered(t, firstRead(t, firstStart(t, f, msg).done, "answer from the first configured connection"))
	assert.Equal(t, []localChatRequest{localChatExpected(t, publicRow, firstModel)}, public.requests())
	assert.Empty(t, private.requests())
}

func TestLocalModelRouting_Row21_SizeAndChatUseAvailableConnection(t *testing.T) {
	for _, assigned := range []bool{false, true} {
		t.Run(fmt.Sprintf("assigned_%t", assigned), func(t *testing.T) {
			unavailable := newFirstPeer(t, http.StatusUnauthorized, 0, false)
			available := newFirstPeer(t, http.StatusOK, firstWindow, false)
			a, b := firstTarget(unavailable, "ollama"), firstTarget(available, "ollama")
			a.APIKeyRef = "OMNIPUS_TEST_LOCAL_UNRESOLVED_KEY"
			t.Setenv(a.APIKeyRef, "")
			f, ll := newFirstFixture(t, b, assigned, nil, a)
			msg := firstMessage(t, f, b, assigned, "use the available saved connection")
			got := firstRead(t, firstStart(t, f, msg).done, "answer from available connection")
			firstCheckAnswered(t, got)
			ll.Wait()
			aSize, aCalls := unavailable.requests()
			assert.Empty(t, aSize, "no size request on unusable connection")
			assert.Empty(t, aCalls, "no chat on unusable connection")
			bSize, _ := available.requests()
			assert.Equal(t, []localChatRequest{{http.MethodGet, available.host(), "/api/ps", ""}}, bSize)
			firstCheckCalls(t, available, firstModel, []string{msg.Content})
		})
	}
}

func TestLocalModelRouting_Row15_UnrelatedSizeRequestDoesNotHoldTurn(t *testing.T) {
	for _, differentAddress := range []bool{false, true} {
		t.Run(fmt.Sprintf("different_address_%t", differentAddress), func(t *testing.T) {
			// B has an answered miss, so it has no active query of its own.
			// Hold only A at the network boundary, even when both share an address.
			p := newFirstPeer(t, http.StatusServiceUnavailable, 0, false)
			other := newFirstPeer(t, http.StatusOK, firstWindow, true)
			defer other.release()
			b := firstTarget(p, firstCustom)
			a := firstTarget(p, firstCustom)
			if differentAddress {
				a = firstTarget(other, firstCustom)
			}
			rows := []*config.ModelConfig{a}
			if differentAddress {
				// This query belongs to the same model at another connection.
				rows = nil
			} else {
				a.Model, a.Models = firstOtherModel, []string{firstOtherModel}
			}
			f, ll := newFirstFixture(t, b, false, nil, rows...)
			questionEntered, release := make(chan struct{}), make(chan struct{})
			open := sync.OnceFunc(func() { close(release) })
			defer open()
			inner := ll.client.Transport
			var holding atomic.Bool
			ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
				if holding.Load() && r.URL.Host == strings.TrimPrefix(strings.TrimSuffix(a.APIBase, "/v1"), "http://") {
					close(questionEntered)
					select {
					case <-release:
						return nil, context.Canceled
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
				}
				return inner.RoundTrip(r)
			})
			ll.Lookup(b.Provider, b.APIBase, b.Model)
			ll.Wait()
			meta, _ := p.requests()
			require.Equal(t, []localChatRequest{{http.MethodGet, p.host(), "/v1/models", ""}}, meta, "B's own question has returned a refusal")
			holding.Store(true)
			ll.Lookup(a.Provider, a.APIBase, a.Model)
			firstRead(t, questionEntered, "only the other model has an active size request")
			msg := firstMessage(t, f, b, false, "another model is still sizing")
			firstKeepInput(t, f, &msg, "independent-model-input")
			result := firstRead(t, firstStart(t, f, msg).done, "refusal independent of the held question")
			firstCheckRefused(t, f, msg, result)
			assert.NotNil(t, ll.InFlight(a.Provider, a.APIBase, a.Model), "the other question remains held when this turn ends")
		})
	}
}

func TestLocalModelRouting_Row13_WindowProjectionDoesNotWaitForSize(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, firstWindow, true)
	defer p.release()
	target := firstTarget(p, firstCustom)
	f, ll := newFirstFixture(t, target, false, nil)
	ll.Lookup(target.Provider, target.APIBase, target.Model)
	firstRead(t, p.metadataStarted, "parked size request")
	read := make(chan WindowResolution, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		read <- ResolveWindow(f.al.GetConfig(), target.Provider, target.Model, "")
	}()
	defer func() { p.release(); firstRead(t, joined, "projection shutdown") }()
	assert.Equal(t, WindowResolution{Unknown: true}, firstRead(t, read, "non-turn model projection while the request is held"))
	assert.NotNil(t, ll.InFlight(target.Provider, target.APIBase, target.Model))
}

func TestLocalModelRouting_Row14_PendingSizeCacheWriteDoesNotHoldChats(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, firstWindow, true)
	defer p.release()
	target := firstTarget(p, firstCustom)
	f, ll := newFirstFixture(t, target, false, nil)
	writing, release := make(chan struct{}), make(chan struct{})
	open := sync.OnceFunc(func() { close(release) })
	mark := sync.OnceFunc(func() { close(writing) })
	restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		if filepath.Clean(path) == filepath.Clean(ll.CachePath()) {
			mark()
			<-release
		}
		return nil
	})
	defer func() { open(); ll.Wait(); restore() }()
	one := firstMessage(t, f, target, false, "chat that needs the size")
	two := firstMessage(t, f, target, false, "another chat while cache is writing")
	a := firstStart(t, f, one)
	firstRead(t, p.metadataStarted, "first chat started the size request")
	p.release()
	firstRead(t, writing, "size cache writer reached disk")
	b := firstStart(t, f, two)
	firstCheckAnswered(t, firstRead(t, a.done, "first answer while disk write is held"))
	firstCheckAnswered(t, firstRead(t, b.done, "second answer while disk write is held"))
	firstCheckCalls(t, p, firstModel, []string{one.Content}, []string{two.Content})
}

func TestLocalModelRouting_Row23_HostedAdmissionPrecedesSizePlanning(t *testing.T) {
	t.Cleanup(config.SetEdition(config.EditionHosted))
	common.SetEndpointAllowlist(nil)
	c, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err)
	previous := windowCatalog()
	SetWindowCatalog(c)
	t.Cleanup(func() { SetWindowCatalog(previous) })
	row := localChatRow("ollama", "http://saved-local-connection.example.test", firstModel, false)
	row.Protocol = "ollama"
	_, _, err = providers.CreateProviderFromConfig(row)
	var refusal *providers.PlantedEndpointError
	require.ErrorAs(t, err, &refusal, "the chat factory refused this saved address")

	var keyReads, requests atomic.Int32
	ll := NewLiveLimits(LiveLimitsOptions{
		CachePath:       filepath.Join(t.TempDir(), "limits.json"),
		LocalCredential: func(string, string, string) string { keyReads.Add(1); return "" },
		Client: &http.Client{Transport: localSizeTransportFunc(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return nil, fmt.Errorf("metadata fixture has no network transport")
		})},
	})
	t.Cleanup(ll.Close)
	InstallLiveLimits(ll)
	t.Cleanup(func() { InstallLiveLimits(nil) })
	cfg := &config.Config{Providers: []*config.ModelConfig{row}}
	assert.True(t, ResolveWindow(cfg, row.Provider, row.Model, "").Unknown)
	ll.Wait()
	assert.Zero(t, keyReads.Load(), "an unapproved connection never reaches credential lookup")
	assert.Zero(t, requests.Load(), "an unapproved connection never reaches the transport")
}

func TestLocalModelRouting_Row8_ConfiguredFallbackAnswersWithOneNotice(t *testing.T) {
	primary, fallback, own := &localChatPeer{}, &localChatPeer{}, &localChatPeer{}
	row := localChatRow("ollama", primary.serve(t, true), localChatA, false)
	row.Protocol = "ollama"
	alternate := localChatRow("alternate-local", fallback.serve(t, false), localChatA, true)
	f, _ := newLocalChatFixture(t, own, row, alternate)
	f.stopLoop()
	f.cfg.Agents.List[0].FallbackModels = config.FallbackModelSlice{{Provider: alternate.Provider, Model: alternate.Model}}
	f.open(t)
	inst, ok := f.al.GetRegistry().GetAgent(choiceAgent)
	require.True(t, ok)
	require.Equal(t, []config.FallbackModel{{Provider: alternate.Provider, Model: alternate.Model}}, inst.FallbackModels)

	msg := choiceChat(f.chatSession(t), "pick the missing local model", row.Provider, localChatB)
	firstKeepInput(t, f, &msg, "fallback-notice-input")
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	sub := f.al.SubscribeEvents(256)
	defer f.al.UnsubscribeEvents(sub.ID)
	answer, _, err := f.al.processMessage(ctx, msg)
	require.NoError(t, err)
	assert.Equal(t, choiceAnswer, answer)
	assert.Equal(t, []localChatRequest{localChatExpected(t, row, localChatB)}, primary.requests())
	assert.Equal(t, []localChatRequest{localChatExpected(t, alternate, alternate.Model)}, fallback.requests())
	assert.Empty(t, own.requests())

	type models struct{ answered, unavailable, code string }
	// ProviderFallbackFrame uses rate_limited for generic unavailability.
	wantModels := models{alternate.Model, localChatB, "rate_limited"}
	var notices []models
	for _, ev := range drainEvents(sub.C) {
		if ev.Kind == EventKindProviderFallback {
			payload, ok := ev.Payload.(ProviderFallbackPayload)
			require.True(t, ok)
			if payload.SessionID == msg.SessionID {
				notices = append(notices, models{payload.AnsweredModel, payload.UnavailableModel, payload.UnavailableCode})
			}
		}
	}
	assert.Equal(t, []models{wantModels}, notices, "one live fallback notice names both models")

	reader, err := session.NewUnifiedStoreWithHome(f.store.BaseDir(), f.home)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, reader.Close()) })
	entries, err := reader.ReadTranscript(msg.SessionID)
	require.NoError(t, err)
	var saved []models
	var text []string
	for _, entry := range entries {
		if entry.Type == session.EntryTypeProviderFallback {
			saved = append(saved, models{entry.Model, entry.UnavailableModel, entry.UnavailableCode})
			text = append(text, entry.Content)
		}
	}
	assert.Equal(t, []models{wantModels}, saved, "one recorded fallback notice names both models")
	wantText := fmt.Sprintf("Answered by the Fallback model (%s) because %s was unavailable.", alternate.Model, localChatB)
	assert.Equal(t, []string{wantText}, text, "reopening shows the exact fallback sentence once")
}
