package agent

// Founder ruling 2026-12-04, at the agent's real provider call site
// (loop_run_turn.go::callProviderOnce): a provider rejection (HTTP 400) moves
// to the configured fallback, the chat shows the existing fallback line, the
// effort resend (any 400 to a request carrying effort is resent once without
// it, FR-057) runs inside the rejected candidate's attempt and neither
// consumes the fallback nor loops, and when every candidate rejects the
// request the user gets the provider-rejected message as before.
//
// Oracle: the ruling text plus the §6 fallback sentence ("Answered by the
// Fallback model (X) because Y was unavailable."), written before the change.
// Since notifications spec §11.4 item 3 (S-107, FR-051) the sentence ends by
// quoting the first model's words; here those of the original attempt, never
// the effort resend's (S-25).
// Only the HTTP edge is scripted (rejectionEndpoint); chain, effort resend,
// note and translation are the production code.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// newFormatRulingFixture is the rejection fixture with the turn wired to its
// loop, as a real turn is (turn.go::newTurnState takes it from the turn's
// scope): without it the provider_fallback event is dropped as "publisher is
// not initialized" and an absence check could see nothing.
func newFormatRulingFixture(t *testing.T, primaryURL, fallbackURL string) *routing1340ReviewFixture {
	t.Helper()
	f := newRejectionFixture(t, primaryURL, fallbackURL, "fallback-m", "high")
	f.rt.ts.al = f.al
	return f
}

func formatRulingFallbackEvents(f *routing1340ReviewFixture) []Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Event
	for _, e := range f.events {
		if e.Kind == EventKindProviderFallback {
			out = append(out, e)
		}
	}
	return out
}

func TestFormatRuling_400FallsBackWithVisibleNote(t *testing.T) {
	primary, primaryURL := newRejectionEndpoint(t, 1000, 1000) // every request a 400
	fallback, fallbackURL := newRejectionEndpoint(t, 0, 0)     // every request a 200
	f := newFormatRulingFixture(t, primaryURL, fallbackURL)

	resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	require.NoError(t, err, "a 400 on the primary must be answered by the configured fallback")
	require.NotNil(t, resp)
	require.Equal(t, "ok", resp.Content)

	p := primary.snapshot()
	require.Len(t, p, 2, "the primary gets its request and the one effort resend, nothing more")
	require.True(t, bodyHasEffort(p[0]), "the first primary request carries effort")
	require.False(t, bodyHasEffort(p[1]), "the resend carries none")
	require.Len(t, fallback.snapshot(), 1, "the fallback is asked exactly once")
	require.False(t, f.al.effortRejected.rejected("openrouter", "primary-m"),
		"a resend that also failed is not remembered as an effort rejection")

	events := formatRulingFallbackEvents(f)
	require.Len(t, events, 1, "one live provider_fallback event feeds the chat's fallback line")
	payload, ok := events[0].Payload.(ProviderFallbackPayload)
	require.True(t, ok, "payload type %T", events[0].Payload)
	require.Equal(t, "fallback-m", payload.AnsweredModel)
	require.Equal(t, "primary-m", payload.UnavailableModel)

	f.rt.ts.writePendingFallbackNotes()
	entries, err := f.store.ReadTranscript(f.sessionID)
	require.NoError(t, err)
	var notes []session.TranscriptEntry
	for _, e := range entries {
		if e.Type == session.EntryTypeProviderFallback {
			notes = append(notes, e)
		}
	}
	require.Len(t, notes, 1, "one saved fallback line, so a reloaded chat shows it too")
	require.Equal(t, `Answered by the Fallback model (fallback-m) because primary-m was unavailable: "attempt-1 rejection-7731".`, notes[0].Content)
}

func TestFormatRuling_EveryCandidateRejectedKeepsClearError(t *testing.T) {
	primary, primaryURL := newRejectionEndpoint(t, 1000, 1000)
	fallback, fallbackURL := newRejectionEndpoint(t, 1000, 1000)
	f := newFormatRulingFixture(t, primaryURL, fallbackURL)

	resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	require.Error(t, err, "every candidate rejected the request")
	require.Nil(t, resp)
	require.Len(t, primary.snapshot(), 2, "primary: request plus one effort resend, no loop")
	require.Len(t, fallback.snapshot(), 1, "the fallback was tried once (it carries no effort, so no resend)")
	require.Empty(t, formatRulingFallbackEvents(f), "no fallback line when no fallback answered")
	// Instrument control: a fallback note queued on this same turn reaches the
	// tap, so the absence above is not a deaf tap.
	f.rt.ts.queueProviderFallbackNote("control-m", []providers.FallbackAttempt{{Provider: "openrouter", Model: "primary-m"}})
	require.Len(t, formatRulingFallbackEvents(f), 1, "control: the tap sees a provider_fallback event on this turn")

	llm := TranslateTurnError(err)
	require.Equal(t, CodeProviderRequestRejected, llm.Code, "the user still reads the provider-rejected message: %+v", llm)
	require.False(t, llm.Retryable)
}

// scriptedEndpoint answers request i with replies[i] (status and body) and
// every later request with a 200 "ok"; it records each request body.
type scriptedEndpoint struct {
	mu      sync.Mutex
	replies []scriptedReply
	bodies  []map[string]any
}

type scriptedReply struct {
	status int
	body   string
	// sse answers with a 200 Chat Completions stream whose only event is
	// body (an error event), as a router reports a failure after its 200.
	sse bool
	// hook, when set, runs before the reply; a hook that returns false sends
	// no reply.
	hook func(r *http.Request) bool
}

func newScriptedEndpoint(t *testing.T, replies ...scriptedReply) (*scriptedEndpoint, string) {
	t.Helper()
	e := &scriptedEndpoint{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		e.mu.Lock()
		i := len(e.bodies)
		e.bodies = append(e.bodies, body)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if i < len(e.replies) {
			reply := e.replies[i]
			if reply.hook != nil && !reply.hook(r) {
				return
			}
			if reply.sse {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("data: " + reply.body + "\n\ndata: [DONE]\n\n"))
				return
			}
			w.WriteHeader(reply.status)
			_, _ = w.Write([]byte(reply.body))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(srv.Close)
	return e, srv.URL
}

func (e *scriptedEndpoint) snapshot() []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]map[string]any(nil), e.bodies...)
}

const (
	effortFieldRejected = `{"error":{"type":"invalid_request_error","message":"Unsupported parameter: 'reasoning_effort' is not supported with this model."}}`
	genericRejection    = `{"error":{"type":"invalid_request_error","message":"Invalid 'messages[0].content': expected a string."}}`
	policyRefusal       = `{"error":{"code":"content_policy_violation","message":"Your request was rejected by our safety system."}}`
	contextOverflow     = `{"error":{"type":"invalid_request_error","message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 210000 tokens."}}`
	// guardrailBlock403 is OpenRouter's documented guardrail refusal (HTTP 403).
	guardrailBlock403 = `{"error":{"code":403,"message":"Request blocked by content filter: [PII]"}}`
	// streamedOverflow is a context overflow reported as a stream error event.
	streamedOverflow = `{"error":{"code":400,"message":"maximum context length exceeded"}}`
	// typedRefusal403 and typedRefusalStream carry OpenRouter's documented
	// typed refusal (error.metadata.error_type) with wording no phrase list
	// knows (https://openrouter.ai/docs/api-reference/errors).
	typedRefusal403    = `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"refusal"}}}`
	typedRefusalStream = `{"error":{"code":403,"message":"The request was declined.","metadata":{"error_type":"content_policy_violation"}}}`
)

// streamFormatRulingTurn gives the turn a streamer, so every attempt runs
// through ChatStream and the real Chat Completions stream parser.
func streamFormatRulingTurn(t *testing.T, f *routing1340ReviewFixture) {
	t.Helper()
	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	msgBus.SetStreamDelegate(&msgIDStreamDelegate{streamer: &identityStampRecordingStreamer{}})
	f.al.bus = msgBus
}

// Review round 2 (cr R2-1 = sfh-R2-2 = pta R2-2), FR-057 as amended
// 2026-12-04: when the effort-free resend fails with a stopping error (a
// content-policy refusal, context overflow, or an error nothing classifies),
// that error decides the routing — the configured fallback is not asked and
// the turn's own recovery for that error runs; when the resend fails with an
// ordinary rejection the original error is kept (S-25) and the fallback
// answers. Rows are cr R2-1's table, at the real call site.
//
// Review round 3 adds two rows: a recognised policy refusal carried as HTTP
// 403 on the resend (OpenRouter's guardrail block, sfh R3-1 / pta R3-1), and
// a context overflow carried inside a 200 stream on the resend (sfh R3-3),
// through the real Chat Completions stream parser.
func TestFormatRuling_EffortResendErrorRouting(t *testing.T) {
	for _, tc := range []struct {
		name         string
		first        string
		resend       scriptedReply
		fallbackUsed bool
		wantReason   providers.FailoverReason
		wantCode     LLMErrorCode
		wantDiag     []string
	}{
		{"refusal on the resend stops", effortFieldRejected, scriptedReply{status: http.StatusBadRequest, body: policyRefusal}, false, providers.FailoverFormat, CodeContentPolicy,
			[]string{"original_status=400", "original_reason=format", "resend_status=400", "resend_reason=format"}},
		{"context overflow on the resend enters context recovery", effortFieldRejected, scriptedReply{status: http.StatusBadRequest, body: contextOverflow}, false, providers.FailoverContextOverflow, CodeContextTooLong,
			[]string{"original_status=400", "original_reason=format", "resend_status=400", "resend_reason=context_overflow"}},
		{"ordinary rejection twice moves to the fallback", genericRejection, scriptedReply{status: http.StatusBadRequest, body: genericRejection}, true, "", "", nil},
		{"403 content filter on the resend stops", genericRejection, scriptedReply{status: http.StatusForbidden, body: guardrailBlock403}, false, providers.FailoverFormat, CodeContentPolicy,
			[]string{"original_status=400", "original_reason=format", "resend_status=403", "resend_reason=format"}},
		{"streamed context overflow on the resend enters context recovery", effortFieldRejected, scriptedReply{sse: true, body: streamedOverflow}, false, providers.FailoverContextOverflow, CodeContextTooLong,
			[]string{"original_status=400", "original_reason=format", "resend_reason=context_overflow"}},
		// Review round 4 (pta R4-1): a refusal carried only in OpenRouter's
		// typed field (metadata.error_type), with neutral wording, on the
		// resend — over HTTP and inside a 200 stream.
		{"typed refusal on the resend stops", genericRejection, scriptedReply{status: http.StatusForbidden, body: typedRefusal403}, false, providers.FailoverFormat, CodeContentPolicy,
			[]string{"original_status=400", "original_reason=format", "resend_status=403", "resend_reason=format"}},
		{"streamed typed refusal on the resend stops", genericRejection, scriptedReply{sse: true, body: typedRefusalStream}, false, providers.FailoverFormat, CodeContentPolicy,
			[]string{"original_status=400", "original_reason=format", "resend_reason=format"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primary, primaryURL := newScriptedEndpoint(t,
				scriptedReply{status: http.StatusBadRequest, body: tc.first},
				tc.resend,
			)
			fallback, fallbackURL := newRejectionEndpoint(t, 0, 0)
			f := newFormatRulingFixture(t, primaryURL, fallbackURL)
			if tc.resend.sse {
				streamFormatRulingTurn(t, f)
			}
			captureFileLog(t)

			resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
			p := primary.snapshot()
			require.Len(t, p, 2, "the primary gets its request and one effort-free resend")
			require.True(t, bodyHasEffort(p[0]))
			require.False(t, bodyHasEffort(p[1]))
			require.Equal(t, tc.resend.sse, p[1]["stream"] == true, "premise: the resend took the streaming path exactly when the row streams")
			if tc.fallbackUsed {
				require.NoError(t, err)
				require.Equal(t, "ok", resp.Content)
				require.Len(t, fallback.snapshot(), 1, "an ordinary rejection moves to the configured fallback")
				return
			}
			require.Error(t, err)
			require.Empty(t, fallback.snapshot(), "a stopping error on the resend is never routed to the fallback")
			require.Empty(t, formatRulingFallbackEvents(f), "no fallback line")
			fe := providers.ClassifyError(err, "openrouter", "primary-m")
			require.NotNil(t, fe, "err = %v", err)
			require.Equal(t, tc.wantReason, fe.Reason, "the resend's error decides the turn's recovery: %v", err)
			require.False(t, fe.IsRetriable())
			require.Equal(t, tc.wantCode, TranslateTurnError(err).Code, "the user reads the resend's cause")
			// The original rejection is kept for diagnostics: one warning
			// with both statuses and classifications, no body text.
			var diag []string
			for _, line := range strings.Split(slogBufForTest.String(), "\n") {
				if strings.Contains(line, "effort resend failed with a stopping error") {
					diag = append(diag, line)
				}
			}
			require.Len(t, diag, 1)
			for _, want := range tc.wantDiag {
				require.Contains(t, diag[0], want)
			}
			require.NotContains(t, diag[0], "reasoning_effort", "no provider body text in the diagnostic")
		})
	}
}

// Review round 3 (dv, pta): the two remaining branches of
// effortResendFailure at the real call site. A resend cancelled by the user's
// Stop ends the turn as cancelled; a resend error nothing classifies stops
// the chain with that error (FR-057 as amended 2026-12-04). Neither asks the
// fallback; only the unclassified one writes the stopping-error diagnostic.
func TestFormatRuling_EffortResendCancelledOrUnclassified(t *testing.T) {
	t.Run("cancelled during the resend", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		primary, primaryURL := newScriptedEndpoint(t,
			scriptedReply{status: http.StatusBadRequest, body: effortFieldRejected},
			scriptedReply{hook: func(r *http.Request) bool {
				cancel()
				select {
				case <-r.Context().Done():
				case <-time.After(10 * time.Second):
				}
				return false
			}},
		)
		fallback, fallbackURL := newRejectionEndpoint(t, 0, 0)
		f := newFormatRulingFixture(t, primaryURL, fallbackURL)
		f.rt.turnCtx = ctx
		captureFileLog(t)

		_, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
		require.Len(t, primary.snapshot(), 2, "the primary gets its request and the resend that was cancelled")
		require.Error(t, err)
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, fallback.snapshot(), "a cancelled turn never asks the fallback")
		require.Empty(t, formatRulingFallbackEvents(f), "no fallback line")
		require.NotContains(t, slogBufForTest.String(), "effort resend failed with a stopping error", "a cancellation is not an operational failure")
	})
	t.Run("unclassified resend error stops", func(t *testing.T) {
		primary, primaryURL := newScriptedEndpoint(t,
			scriptedReply{status: http.StatusBadRequest, body: effortFieldRejected},
			scriptedReply{status: http.StatusOK, body: "this is not a chat completion"},
		)
		fallback, fallbackURL := newRejectionEndpoint(t, 0, 0)
		f := newFormatRulingFixture(t, primaryURL, fallbackURL)
		captureFileLog(t)

		_, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
		require.Len(t, primary.snapshot(), 2)
		require.Error(t, err)
		require.Nil(t, providers.ClassifyError(err, "openrouter", "primary-m"), "premise: nothing classifies the resend's error: %v", err)
		require.NotContains(t, err.Error(), "reasoning_effort", "the resend's error is returned, not the original rejection")
		require.Empty(t, fallback.snapshot(), "an unclassified resend error is never routed to the fallback")
		require.Empty(t, formatRulingFallbackEvents(f), "no fallback line")
		var diag []string
		for _, line := range strings.Split(slogBufForTest.String(), "\n") {
			if strings.Contains(line, "effort resend failed with a stopping error") {
				diag = append(diag, line)
			}
		}
		require.Len(t, diag, 1)
		require.Contains(t, diag[0], "original_status=400")
		require.Contains(t, diag[0], "resend_reason=unclassified")
	})
}

// captureAgentWarnLog routes the application log to a file at the shipped level
// (warn) and returns a reader for it.
func captureAgentWarnLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gateway.log")
	prev := logger.GetLevel()
	t.Cleanup(logger.DisableConsole())
	logger.SetLevel(logger.WARN)
	require.NoError(t, logger.EnableFileLogging(path))
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prev)
	})
	return func() string {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(raw)
	}
}

// Review round 2 (sfh-R2-3): a rejection the fallback recovered from stays
// visible to the operator at the shipped warn level — failed provider and
// model, status, classification, turn id and the provider's safe error code —
// with no body text in that warning. No effort is set, so no resend is
// involved.
//
// Notifications spec §14.2 also writes one warning "provider attempt failed"
// for each failed attempt, with the provider's own message as provider_says
// (masked, at most 500 bytes; §13.3 picks the reply's error.message). That
// field is the one place words of the reply may reach the log: no other field
// of the reply is logged at all.
func TestFormatRuling_RecoveredRejectionWarned(t *testing.T) {
	readLog := captureAgentWarnLog(t)
	// The reply's message, and a marker in a field nothing quotes. Both are
	// short and plain, so masking leaves them: a log that holds either shows it.
	const said = "private-body-text-4471"
	const unsaid = "param-only-text-7750"
	primary, primaryURL := newScriptedEndpoint(t, scriptedReply{status: http.StatusBadRequest,
		body: `{"error":{"code":"invalid_tool_schema","type":"invalid_request_error","message":"` + said +
			`","param":"` + unsaid + `"}}`})
	fallback, fallbackURL := newRejectionEndpoint(t, 0, 0)
	f := newRejectionFixture(t, primaryURL, fallbackURL, "fallback-m", "")
	f.rt.ts.al = f.al
	f.rt.ts.turnID = "turn-4471"

	resp, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	require.NoError(t, err)
	require.Equal(t, "ok", resp.Content)
	require.Len(t, primary.snapshot(), 1, "no effort, so no resend")
	require.Len(t, fallback.snapshot(), 1)

	log := readLog()
	var lines []string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "provider rejected the request; the fallback answered") {
			lines = append(lines, line)
		}
	}
	require.Len(t, lines, 1, "one warning per recovered rejected attempt")
	for _, want := range []string{`"provider":"openrouter"`, `"model":"primary-m"`, `"status":400`, `"reason":"format"`, `"turn_id":"turn-4471"`, `"error_code":"invalid_tool_schema"`, `"answered_model":"fallback-m"`} {
		require.Contains(t, lines[0], want)
	}

	t.Run("the recovered-rejection warning holds no words of the reply", func(t *testing.T) {
		assert.NotContains(t, lines[0], said)
		assert.NotContains(t, lines[0], unsaid)
	})
	t.Run("a field of the reply that is not its message appears nowhere in the log", func(t *testing.T) {
		assert.NotContains(t, log, unsaid)
	})
	t.Run("the message appears only as provider_says of the failed attempt", func(t *testing.T) {
		attempts := 0
		for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(line), &entry), "log line %q", line)
			if entry["message"] == "provider attempt failed" {
				attempts++
				assert.Equal(t, said, entry["provider_says"], "the provider's own message")
				delete(entry, "provider_says")
			}
			rest, err := json.Marshal(entry)
			require.NoError(t, err)
			assert.NotContains(t, string(rest), said, "the message outside provider_says")
		}
		assert.Equal(t, 1, attempts, "one warning for the one failed attempt")
	})
}
