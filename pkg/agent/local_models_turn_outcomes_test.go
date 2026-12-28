// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

var (
	localConnectionCopy = UserMessageForCode(CodeNetwork)
	localGeneralCopy    = UserMessageForCode(CodeUnknown)
)

type localSizeTransportFunc func(*http.Request) (*http.Response, error)

func (fn localSizeTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func checkLocalSizeRefusal(t *testing.T, f *choiceExtFixture, msg bus.InboundMessage, result firstTurnResult, code, wantMessage string) {
	t.Helper()
	assert.Error(t, result.err)
	assert.Empty(t, result.answer, "refused turn has no answer")
	type refusal struct{ code, message string }
	live := make([]refusal, 0, len(result.errors))
	for _, e := range result.errors {
		wire := WireLLMError(e)
		live = append(live, refusal{wire.Code, wire.Message})
	}
	assert.Equal(t, []refusal{{code, wantMessage}}, live, "one live error with the intended copy")
	if code == "network" {
		assert.Empty(t, localChatLiveCopy(result.errors, "context_window_unknown"), "a request with no response is not a missing-size answer")
	}
	reader, err := session.NewUnifiedStoreWithHome(f.store.BaseDir(), f.home)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, reader.Close()) })
	entries, err := reader.ReadTranscript(msg.SessionID)
	require.NoError(t, err)
	var saved []refusal
	var input []string
	for _, e := range entries {
		if e.ErrorCode != "" {
			saved = append(saved, refusal{e.ErrorCode, e.Content})
		}
		if e.Role == "user" && e.ID == msg.TranscriptEntryID {
			input = append(input, e.Content)
		}
		assert.NotEqual(t, "assistant", e.Role, "reopened chat has no substitute reply")
	}
	assert.Equal(t, []refusal{{code, wantMessage}}, saved, "one error after reopening the transcript")
	assert.Equal(t, []string{msg.Content}, input, "reopened chat retains the exact input")
}

func TestLocalModelTurn_Row19_SizeDeadlineEndsTurn(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, firstWindow, true)
	target := firstTarget(p, firstCustom)
	f, _ := newFirstFixture(t, target, false, nil)
	msg := firstMessage(t, f, target, false, "size request reaches its deadline")
	firstKeepInput(t, f, &msg, "size-deadline-input")
	turn := firstStart(t, f, msg)
	firstRead(t, p.metadataStarted, "size request accepted by provider")
	// The provider never replies. Only expiry of the request's own deadline can release it.
	guard := time.NewTimer(15 * time.Second)
	defer guard.Stop()
	select {
	case <-p.metadataCanceled:
	case <-guard.C:
		t.Fatal("held size request was not canceled at its deadline")
	}
	checkLocalSizeRefusal(t, f, msg, firstRead(t, turn.done, "terminal refusal after the size deadline"), "network", localConnectionCopy)
	metadata, completions := p.requests()
	assert.Equal(t, []localChatRequest{{http.MethodGet, p.host(), "/v1/models", ""}}, metadata)
	assert.Empty(t, completions)
}

func TestLocalModelTurn_Row20_MissingOllamaModelReasksOnNextMessage(t *testing.T) {
	checkMissingOllamaModelRecovery(t, false)
}

func TestLocalModelTurn_FailedBareSwitchReasksAboutAssignedModel(t *testing.T) {
	checkMissingOllamaModelRecovery(t, true)
}

func checkMissingOllamaModelRecovery(t *testing.T, failedSwitch bool) {
	t.Helper()
	var installed atomic.Bool
	var ps, show, chat atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/ps":
			ps.Add(1)
			_, _ = fmt.Fprint(w, `{"models":[]}`)
		case "POST /api/show":
			show.Add(1)
			var requested map[string]string
			if err := json.NewDecoder(r.Body).Decode(&requested); err != nil || requested["model"] != firstModel {
				t.Errorf("unexpected size question: %v, %v", requested, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !installed.Load() {
				http.Error(w, "model not found", http.StatusNotFound)
				return
			}
			_, _ = fmt.Fprintf(w, `{"model_info":{"llama.context_length":%d}}`, firstWindow)
		case "POST /v1/chat/completions":
			chat.Add(1)
			var requested map[string]json.RawMessage
			err := json.NewDecoder(r.Body).Decode(&requested)
			assert.NoError(t, err)
			assert.JSONEq(t, fmt.Sprintf("%q", firstModel), string(requested["model"]))
			_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, choiceAnswer)
		default:
			t.Errorf("unexpected provider call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(peer.Close)
	target := firstTarget(&firstPeer{address: peer.URL}, "ollama")
	f, ll := newFirstFixture(t, target, false, nil)
	msg := firstMessage(t, f, target, false, "keep this text after a size refusal")
	firstKeepInput(t, f, &msg, "size-model-input")
	checkLocalSizeRefusal(t, f, msg, firstRead(t, firstStart(t, f, msg).done, "size outcome"), "unknown", localGeneralCopy)
	assert.Equal(t, int32(1), ps.Load())
	assert.Equal(t, int32(1), show.Load())
	assert.Zero(t, chat.Load(), "the missing model must not receive a completion")

	installed.Store(true)
	if failedSwitch {
		old, err := f.al.ApplyAgentModelPair(choiceAgent, target.Provider, target.Model)
		require.NoError(t, err)
		require.Equal(t, choiceDefault, old)
		ll.Wait()
		require.Equal(t, int32(1), show.Load(), "reassigning the agent is not a second message")
		next := choiceChat(f.chatSession(t), "use the agent's model if the selection is unavailable", "", "unlisted-size-fixture-model")
		got := firstRead(t, firstStart(t, f, next).done, "answer from the agent's assigned model")
		assert.NoError(t, got.err)
		assert.Equal(t, choiceAnswer, got.answer)
		if assert.Len(t, got.errors, 1, "only the failed switch is reported") {
			wire := WireLLMError(got.errors[0])
			assert.Equal(t, "model_unavailable", wire.Code)
			assert.Equal(t, "unlisted-size-fixture-model isn't available right now, so this reply used cold-local-model. Check the model in the agent's settings.", wire.Message)
		}
	} else {
		next := firstMessage(t, f, target, false, "use the model that is now installed")
		firstCheckAnswered(t, firstRead(t, firstStart(t, f, next).done, "answer without waiting for backoff"))
	}
	ll.Wait()
	assert.Equal(t, int32(2), ps.Load())
	assert.Equal(t, int32(2), show.Load())
	assert.Equal(t, int32(1), chat.Load())
}

func TestLocalModelTurn_Row15_ModelListWithoutRequestedModelKeepsContextLengthCopy(t *testing.T) {
	for _, row := range []struct{ provider, want string }{
		{"lmstudio", "LM Studio didn't report how much context cold-local-model can hold. Set it under Settings → Limits → Model overrides → Context length."},
		{"vllm", "vLLM didn't report how much context cold-local-model can hold. Set it under Settings → Limits → Model overrides → Context length."},
	} {
		t.Run(row.provider, func(t *testing.T) {
			var calls atomic.Int32
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, "GET /v1/models", r.Method+" "+r.URL.Path)
				_, _ = fmt.Fprintf(w, `{"data":[{"id":%q,"context_length":%d}]}`, firstOtherModel, firstWindow)
			}))
			t.Cleanup(peer.Close)
			target := firstTarget(&firstPeer{address: peer.URL}, row.provider)
			f, ll := newFirstFixture(t, target, false, nil)
			for _, marker := range []string{"size list missing model", "size list during backoff"} {
				msg := firstMessage(t, f, target, false, marker)
				firstKeepInput(t, f, &msg, marker)
				firstCheckRefused(t, f, msg, firstRead(t, firstStart(t, f, msg).done, "answered without a size for the requested model"), row.want)
			}
			ll.Wait()
			assert.Equal(t, int32(1), calls.Load(), "an answered list stays in backoff with no completion")
		})
	}
}

func TestLocalModelTurn_Row19_ConnectionRecoverySharesOneQuestion(t *testing.T) {
	for _, chats := range []int{1, 3} {
		t.Run(fmt.Sprintf("%d_chats", chats), func(t *testing.T) {
			peer := newFirstPeer(t, http.StatusOK, firstWindow, true)
			// Release on the test goroutine's exit even if a turn fails to finish.
			defer peer.release()
			target := firstTarget(peer, firstCustom)
			f, ll := newFirstFixture(t, target, false, nil)
			var online atomic.Bool
			var refusedDials atomic.Int32
			inner := ll.client.Transport
			ll.client.Transport = localSizeTransportFunc(func(r *http.Request) (*http.Response, error) {
				if !online.Load() {
					refusedDials.Add(1)
					return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
				}
				return inner.RoundTrip(r)
			})
			initial := firstMessage(t, f, target, false, "message while the endpoint is offline")
			firstKeepInput(t, f, &initial, "offline-model-input")
			checkLocalSizeRefusal(t, f, initial, firstRead(t, firstStart(t, f, initial).done, "offline refusal"), "network", localConnectionCopy)
			assert.Equal(t, int32(1), refusedDials.Load(), "initial lookup had no server response")
			meta, completions := peer.requests()
			assert.Empty(t, meta)
			assert.Empty(t, completions)

			online.Store(true)
			turns := make([]firstRunning, 0, chats)
			inputs := make([][]string, 0, chats)
			for i := 0; i < chats; i++ {
				text := fmt.Sprintf("message after reconnect %d", i+1)
				msg := firstMessage(t, f, target, false, text)
				turns = append(turns, firstStart(t, f, msg))
				inputs = append(inputs, []string{msg.Content})
			}
			want := localChatRequest{http.MethodGet, peer.host(), "/v1/models", ""}
			assert.Equal(t, want, firstRead(t, peer.metadataStarted, "new size request without waiting for backoff"))
			for _, turn := range turns {
				firstRead(t, turn.started, "real turn start after reconnect")
			}
			peer.release()
			for _, turn := range turns {
				firstCheckAnswered(t, firstRead(t, turn.done, "answer after reconnect"))
			}
			ll.Wait()
			meta, _ = peer.requests()
			assert.Equal(t, []localChatRequest{want}, meta, "concurrent chats share one size request")
			firstCheckCalls(t, peer, firstModel, inputs...)
		})
	}
}

func TestLocalModelTurn_Row19_NoSizeRetryWithoutDemand(t *testing.T) {
	c, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err)
	before := windowCatalog()
	SetWindowCatalog(c)
	t.Cleanup(func() { SetWindowCatalog(before) })
	path := filepath.Join(t.TempDir(), "limits.json")
	synctest.Test(t, func(t *testing.T) {
		var requests atomic.Int32
		ll := NewLiveLimits(LiveLimitsOptions{CachePath: path, Client: &http.Client{Transport: localSizeTransportFunc(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		})}})
		defer ll.Close()
		_, ok := ll.Lookup(firstCustom, "http://127.0.0.1:12345/v1", firstModel)
		require.False(t, ok)
		synctest.Wait()
		require.Equal(t, int32(1), requests.Load(), "one initial demand")
		<-time.After(16 * time.Minute)
		synctest.Wait()
		assert.Equal(t, int32(1), requests.Load(), "elapsed backoff does not issue another size request")
	})
}

func TestLocalModelTurn_Row15_AssignedModelKeepsAnsweredMissInBackoff(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, 0, true)
	defer p.release()
	target := firstTarget(p, firstCustom)
	f, ll := newFirstFixture(t, target, true, nil)
	want := localChatRequest{http.MethodGet, p.host(), "/v1/models", ""}
	assert.Equal(t, want, firstRead(t, p.metadataStarted, "assigned model size request"))
	p.release()
	ll.Wait()
	for _, id := range []string{"assigned-answer-no-size", "assigned-answer-backoff"} {
		msg := firstMessage(t, f, target, true, id)
		firstKeepInput(t, f, &msg, id)
		firstCheckRefused(t, f, msg, firstRead(t, firstStart(t, f, msg).done, "assigned model refusal"), firstCustomContextCopy)
	}
	ll.Wait()
	metadata, calls := p.requests()
	assert.Equal(t, []localChatRequest{want}, metadata)
	assert.Empty(t, calls)
}

func TestLocalModelTurn_Row16_StopAssignedModelWhileSizing(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, firstWindow, true)
	defer p.release()
	target := firstTarget(p, firstCustom)
	f, _ := newFirstFixture(t, target, true, nil)
	msg := firstMessage(t, f, target, true, "stop assigned local model")
	firstKeepInput(t, f, &msg, "assigned-stop-input")
	turn := firstStart(t, f, msg)
	firstRead(t, p.metadataStarted, "assigned model size request")
	firstRead(t, turn.started, "real turn start")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	stop, err := f.al.StopSession(ctx, StopRequest{SessionID: msg.SessionID, Channel: "web", By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: msg.GatewayUserID}})
	require.NoError(t, err)
	require.NoError(t, stop.RootErr)
	assert.True(t, stop.Root.Fired)
	select {
	case r := <-turn.done:
		assert.Empty(t, r.answer)
		assert.NotErrorIs(t, r.err, ErrContextWindowUnknown)
		assert.Empty(t, localChatLiveCopy(r.errors, "context_window_unknown"))
	case <-ctx.Done():
		t.Fatal("Stop did not end the assigned-model turn while sizing was held")
	}
	_, calls := p.requests()
	assert.Empty(t, calls)
}

func TestLocalModelTurn_Row19_ScheduledMessageReasksAfterSizeTimeout(t *testing.T) {
	p := newFirstPeer(t, http.StatusOK, firstWindow, true)
	defer p.release()
	target := firstTarget(p, firstCustom)
	f, ll := newFirstFixture(t, target, false, nil)
	// Use a short HTTP deadline for the held first request; no timer starts a retry.
	ll.client.Timeout = 500 * time.Millisecond
	updated, err := f.al.GetConfig().Clone()
	require.NoError(t, err)
	updated.Agents.List[0].Model = &config.AgentModelConfig{Provider: target.Provider, Primary: target.Model}
	baseClient, _, err := providers.CreateProviderFromConfig(updated.Providers[0])
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	require.NoError(t, f.al.ReloadProviderAndConfig(ctx, baseClient, updated))
	firstRead(t, p.metadataStarted, "assigned model asked a first size question")
	firstRead(t, p.metadataCanceled, "first size question ended without a reply")
	ll.Wait()
	ll.client.Timeout = 0
	p.release()
	meta, err := f.store.NewScheduledSession(choiceAgent)
	require.NoError(t, err)
	const text = "answer the scheduled message"
	reply, err := f.al.ProcessScheduled(ctx, choiceAgent, meta.ID, text, "scheduled", meta.ID)
	assert.NoError(t, err)
	assert.Equal(t, choiceAnswer, reply)
	ll.Wait()
	metadata, _ := p.requests()
	want := localChatRequest{http.MethodGet, p.host(), "/v1/models", ""}
	assert.Equal(t, []localChatRequest{want, want}, metadata, "the next scheduled message asks immediately after a timeout")
	firstCheckCalls(t, p, firstModel, []string{text})
}
