package agent

// #1537 agent half of orders 1/1a/2/1e/1f/3a/7a. Oracle: approved
// helper-model-notices-spec.md FR-001/002/006/011/013. Real producers,
// response stage, transcript store and audience resolver; only provider edge fake.
// The recovery line rows follow the notification spec, section 11.3 (#1604).
import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func hmPayloadChild(t *testing.T, payload any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	for _, key := range []string{"ChildSessionID", "child_session_id"} {
		if s, ok := m[key].(string); ok {
			return s
		}
	}
	return ""
}

func hmAgentTurn(t *testing.T) (*wu22Harness, *agentLoopRunTurn) {
	t.Helper()
	p := &issue1478Provider{script: func(context.Context, int) (*providers.LLMResponse, error) {
		return &providers.LLMResponse{Content: "answer"}, nil
	}}
	h := wu22NewHarness(t, p)
	h.ts.routingSessionID = "helper-top-chat"
	return h, h.responseStage().rq.ri.rf.rt
}

func TestHelperNoticeProducerCarriesBothSessionIdentities(t *testing.T) {
	for _, kind := range []string{"rate_limit", "network", "waiting", "responding", "recovered"} {
		t.Run(kind, func(t *testing.T) {
			h, rt := hmAgentTurn(t)
			switch kind {
			case "rate_limit", "network":
				now := time.Now()
				rt.providerRetryObserver()(providers.RetryInfo{Reason: kind, Provider: "openrouter", Model: "m", Attempt: 2, MaxAttempts: 6, SentAt: now, RetryAt: now.Add(10 * time.Second)})
			default:
				rt.emitProviderStatus(ProviderStatusPayload{State: kind, Retries: 1})
			}
			require.Len(t, h.events, 1, "one event; gateway, not the agent, duplicates it")
			require.Equal(t, h.sid, hmPayloadChild(t, h.events[0].Payload), "FR-001/002: event must retain the helper's own chat as well as its top chat")
			require.Equal(t, h.ts.turnID, h.events[0].Meta.TurnID)
			require.Equal(t, h.ts.agent.ID, h.events[0].Meta.AgentID)
		})
	}
}

func TestHelperOuterRetryCarriesBothSessionIdentities(t *testing.T) {
	for _, cause := range []string{"no_response", "empty_reply"} {
		t.Run(cause, func(t *testing.T) {
			p := &issue1478Provider{script: func(_ context.Context, call int) (*providers.LLMResponse, error) {
				if call == 1 {
					if cause == "empty_reply" {
						return nil, common.ErrEmptyStream
					}
					return nil, context.DeadlineExceeded
				}
				return &providers.LLMResponse{Content: "answer", FinishReason: "stop"}, nil
			}}
			h, rr := issue1664R5Response(t, p, false)
			h.ts.routingSessionID = "helper-top-chat"
			rr.callLLMWithRetries()
			require.NoError(t, rr.rq.ri.rf.err, "SETUP: the next model call succeeds")
			retries := issue1664RetryEvents(h)
			require.Len(t, retries, 1, "one announced outer retry")
			require.Equal(t, h.sid, hmPayloadChild(t, retries[0]), "FR-002: #1664 retry must retain its helper identity for the named top copy")
		})
	}
}

func TestHelperSilenceClearPrecedesRetryProducer(t *testing.T) {
	// Chief's FR-013 ruling includes the main agent's OWN turn, not just a
	// helper's own-chat copy. Keep both serial variants in this existing case.
	for _, audience := range []string{"own", "helper"} {
		h, rt := hmAgentTurn(t)
		if audience == "own" {
			h.ts.routingSessionID = session.RoutingSessionID(h.sid)
			require.Equal(t, h.sid, h.ts.transcriptSessionID, "own-turn positive control: real transcript identity")
			require.Equal(t, h.ts.transcriptSessionID, string(h.ts.routingSessionID), "own-turn positive control: not helper routing")
		} else {
			require.NotEqual(t, h.ts.transcriptSessionID, string(h.ts.routingSessionID), "helper routing remains covered")
		}
		rt.emitProviderStatus(ProviderStatusPayload{State: "waiting", SilentSince: time.Now().Add(-31 * time.Second)})
		rt.providerSilence = &providerSilenceWatch{rt: rt, waiting: true, lastActivity: time.Now().Add(-31 * time.Second)}
		rt.providerRetryObserver()(providers.RetryInfo{Reason: "rate_limit", Provider: "p", Model: "m", Attempt: 2, MaxAttempts: 6, SentAt: time.Now(), RetryAt: time.Now().Add(20 * time.Second)})
		require.Len(t, h.events, 3, "FR-013 %s: waiting, clear and retry are all published", audience)
		waiting, ok := h.events[0].Payload.(ProviderStatusPayload)
		require.True(t, ok, "%s: initial waiting uses the status payload", audience)
		require.Equal(t, "waiting", waiting.State, "%s: silence really precedes the failure", audience)
		if audience == "own" {
			require.Empty(t, hmPayloadChild(t, h.events[0].Payload), "own-turn positive control: no helper identity")
		}
		require.Equal(t, EventKindProviderStatus, h.events[1].Kind, "FR-013 %s: silence clear is published BEFORE the new retry", audience)
		clearPayload, ok := h.events[1].Payload.(ProviderStatusPayload)
		require.True(t, ok, "%s: silence clear has the documented in-process status payload", audience)
		require.Equal(t, "responding", clearPayload.State, "%s: the old silence is cleared", audience)
		require.Equal(t, EventKindProviderRetry, h.events[2].Kind, "FR-013 %s: the new countdown must be the final event", audience)
	}
}

// hmWarnLines returns the captured log lines at WARN level.
func hmWarnLines(t *testing.T, log string) []map[string]any {
	t.Helper()
	var warns []map[string]any
	for _, raw := range strings.Split(log, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &line), "log line is JSON: %q", raw)
		if line["level"] == "warn" {
			warns = append(warns, line)
		}
	}
	return warns
}

func TestHelperNoticesAreNotPersisted(t *testing.T) {
	t.Run("retry and silence notices alone leave the transcript unchanged", func(t *testing.T) {
		h, rt := hmAgentTurn(t)
		require.NoError(t, h.store.AppendTranscript(h.sid, session.TranscriptEntry{ID: "hm-normal-saved", Role: "assistant", Content: "Normal saved helper answer.", Timestamp: time.Now().UTC()}))
		original, err := h.store.ReadTranscript(h.sid)
		require.NoError(t, err)
		rt.emitProviderStatus(ProviderStatusPayload{State: "waiting", SilentSince: time.Now().Add(-31 * time.Second)})
		rt.providerRetryObserver()(providers.RetryInfo{Reason: "rate_limit", Attempt: 2, MaxAttempts: 6, SentAt: time.Now(), RetryAt: time.Now().Add(10 * time.Second)})
		after, err := h.store.ReadTranscript(h.sid)
		require.NoError(t, err)
		require.Equal(t, original, after, "FR-011: no retry or silence transcript entry")
		// Real fallback queue/write is the persistence positive control, not an empty store assertion.
		chainResult, _ := runFallbackChain(t, []providers.FallbackCandidate{{Provider: "p", Model: fbNotePrimary}, {Provider: "p", Model: fbNoteFinal}})
		h.ts.queueProviderFallbackNote(chainResult.Model, chainResult.Attempts)
		h.ts.writePendingFallbackNotes()
		entries, err := h.store.ReadTranscript(h.sid)
		require.NoError(t, err)
		var notes []session.TranscriptEntry
		for _, e := range entries {
			if e.Type == session.EntryTypeProviderFallback {
				notes = append(notes, e)
			}
		}
		require.Len(t, notes, 1, "positive control: helper fallback note is saved")
		require.Equal(t, `Answered by the Fallback model (final-x2) because primary-y was unavailable: "rate limit exceeded for tenant".`, notes[0].Content)
		var normal []string
		for _, entry := range entries {
			if entry.ID == "hm-normal-saved" {
				normal = append(normal, entry.Content)
			}
		}
		require.Equal(t, []string{"Normal saved helper answer."}, normal, "FR-011: a real ordinary saved message survives beside the persisted fallback note")
	})

	t.Run("a real failed attempt then an answer is one line in the helper's own chat", func(t *testing.T) {
		h, rt := t29Turn(t, t29Failing(1), nil)
		mainChat, err := h.store.NewSession(session.SessionTypeChat, "webchat", h.agent.ID)
		require.NoError(t, err)
		require.NotEqual(t, h.sid, mainChat.ID, "SETUP: the helper's chat is not the main chat")
		h.ts.routingSessionID = session.RoutingSessionID(mainChat.ID)

		_, err = rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)

		require.NoError(t, err)
		records := t29Records(t, h)
		require.Len(t, records, 1, "exactly one recovery line in the helper's own chat")
		require.Equal(t, "resolved", records[0]["line_type"])
		require.Equal(t, "verbose", records[0]["min_level"])
		require.Regexp(t, regexp.MustCompile(`^Connection to \S.* restored after 1 retry \(\d+ s\)\.$`), records[0]["text"])
		require.Empty(t, t29RecordsIn(t, h, mainChat.ID), "the main chat gets no copy of the line")
	})

	t.Run("a reported recovery with no observed failed attempt writes no line and warns once", func(t *testing.T) {
		h, rt := hmAgentTurn(t)
		// Bare slog records land in the same log as production (the bridge).
		previous := slog.Default()
		slog.SetDefault(slog.New(logger.NewSlogHandler()))
		t.Cleanup(func() { slog.SetDefault(previous) })
		readLog := captureLogFile(t, logger.WARN)
		slog.Warn("control: the capture sees a warning")
		require.Len(t, hmWarnLines(t, readLog()), 1, "SETUP: the capture sees warnings")
		before, err := h.store.ReadTranscript(h.sid)
		require.NoError(t, err)

		rt.noteProviderRecovered(1)

		after, err := h.store.ReadTranscript(h.sid)
		require.NoError(t, err)
		require.Equal(t, before, after, "no line is saved")
		h.mu.Lock()
		events := append([]Event(nil), h.events...)
		h.mu.Unlock()
		for _, event := range events {
			raw, err := json.Marshal(event.Payload)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "restored after", "no line is sent")
		}
		require.Len(t, hmWarnLines(t, readLog()), 2, "exactly one WARN for a recovery without a failed attempt")
	})
}

func TestHelperChannelRetryContainmentWithRootPositiveControl(t *testing.T) {
	al, launcher, recorder, mb := newBoundaryHarness(t, &alternatingTimeoutProvider{})
	runOrdinaryRootTurn(t, al, "hm-channel", "hello")
	rootCount := 0
	for _, m := range drainOutboundText(mb) {
		if m.Content == "Retrying — please wait..." {
			rootCount++
		}
	}
	require.Equal(t, 1, rootCount, "FR-011: root-channel retry positive control is exactly one notice")
	root := newTestSteeringSession(t, al, "")
	launchAndAwaitSteeredChild(t, al, launcher, root, "hm-contained")
	helperCount := 0
	for _, m := range drainOutboundText(mb) {
		if m.Content == "Retrying — please wait..." {
			helperCount++
		}
	}
	recorder.AssertBoundaryInvoked(steer.BoundaryRetryNotice)
	require.Equal(t, 0, helperCount, "FR-011: helper retry must not reach channels (#1851 stays separate)")
}
