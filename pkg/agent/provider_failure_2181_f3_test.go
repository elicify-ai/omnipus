package agent

// Oracle-first #2181 B1/B12 probes against release f3b441f55.
// Expectations: issue B1/B12 proposed fixes and how-to-test sections, and
// 26ce72189 / 15be1c5c5 provider-messages D12/FR-057 amendments.
// No expected replacement effort level, timeout rounding, or new countdown is
// invented. Passing controls are observations, not RED or mutation evidence.

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestIssue2181F3(t *testing.T) {
	t.Run("Q1_signature_400_uses_configured_fallback", issue2181F3SignatureFallback)
	t.Run("Q1_signature_reason_reaches_chat", issue2181F3SignatureNotice)
	t.Run("Q2_foreign_thinking_not_sent", issue2181F3ThinkingIsolation)
	t.Run("Q3_rejected_xhigh_resent_once_and_remembered", issue2181F3EffortRecovery)
	t.Run("Q4_provider_timeout_uses_fallback", issue2181F3TimeoutFallback)
	t.Run("Q4_final_timeout_reports_wait", issue2181F3TimeoutNotice)
	t.Run("control_policy_refusal_does_not_fall_back", issue2181F3PolicyControl)
	t.Run("control_cancellation_does_not_fall_back", issue2181F3CancellationControl)
}

func issue2181F3SignatureFallback(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "plain"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			primary, primaryURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any, _ int) {
				issue2181F3Reject(w, issue2181F3SignatureError)
			})
			backup, backupURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) {
				issue2181F3Answer(w, body)
			})
			f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 0)
			if stream {
				issue2181F3StreamAuth(f, primaryURL, backupURL)
			}
			// The second real call proves this format rejection did not cool
			// down the primary. No mocks of the cooldown tracker or chain.
			for call := 1; call <= 2; call++ {
				response, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
				if err != nil {
					t.Fatalf("Q1: signature-400 must fall back, call=%d: %v", call, err)
				}
				if response == nil || response.Content != "F3 answer" {
					t.Fatalf("Q1: configured fallback answer=%+v, want F3 answer", response)
				}
				p, b := primary.snapshot(), backup.snapshot()
				if len(p) != call || len(b) != call {
					t.Fatalf("Q1: requests after call %d: primary=%d backup=%d; want %d/%d", call, len(p), len(b), call, call)
				}
				if b[call-1].Body["model"] != issue2181F3Backup || p[call-1].Body["model"] != issue2181F3Model {
					t.Fatalf("Q1: wrong configured wire routes: primary=%v backup=%v", p[call-1].Body["model"], b[call-1].Body["model"])
				}
				if (p[call-1].Body["stream"] == true) != stream || (b[call-1].Body["stream"] == true) != stream {
					t.Fatalf("Q1: stream premise not reached: primary=%v backup=%v want=%v", p[call-1].Body["stream"], b[call-1].Body["stream"], stream)
				}
			}
			f.rt.ts.writePendingFallbackNotes()
			events := formatRulingFallbackEvents(f)
			// Founder ruling D17 (10 Dec) = spec FB-4 = MIN-102, CA ruling
			// 16 Dec 11:54Z: the note appears at most once per chat per
			// (primary, fallback) pair. Both calls use the same pair in the
			// same chat, so exactly one live frame and one saved note.
			if len(events) != 1 {
				t.Fatalf("Q1: fallback live events=%d, want one frame for the repeated same pair (D17/FB-4/MIN-102)", len(events))
			}
			payload, ok := events[0].Payload.(ProviderFallbackPayload)
			if !ok || payload.AnsweredModel != issue2181F3Backup || payload.UnavailableModel != issue2181F3Model {
				t.Fatalf("Q1: actual fallback payload=%+v, want configured answering/unavailable models", events[0].Payload)
			}
			entries, err := f.store.ReadTranscript(f.sessionID)
			if err != nil {
				t.Fatal(err)
			}
			var notes []string
			for _, entry := range entries {
				if entry.Type == session.EntryTypeProviderFallback {
					notes = append(notes, entry.Content)
				}
			}
			// Exact oracle: provider-messages spec section 6 / D12.
			want := []string{"Answered by the Fallback model (claude-opus-5-5) because claude-sonnet-5-5 was unavailable."}
			if !reflect.DeepEqual(notes, want) {
				t.Errorf("Q1: saved fallback notes=%q, want %q", notes, want)
			}
			t.Logf("Q1 CONTROL: signature-400 -> configured fallback; primary=%d fallback=%d, both real %s calls", len(primary.snapshot()), len(backup.snapshot()), name)
		})
	}
}

func issue2181F3SignatureNotice(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "plain"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			primary, primaryURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any, _ int) {
				issue2181F3Reject(w, issue2181F3SignatureError)
			})
			f := newIssue2181F3Turn(t, primaryURL, "", "", 0)
			if stream {
				issue2181F3StreamAuth(f, primaryURL, "")
			}
			f.rf.response, f.rf.err = f.rt.callProviderOnce(f.rf.callMessages, nil)
			requests := primary.snapshot()
			if f.rf.err == nil || f.rf.response != nil || len(requests) != 1 {
				t.Fatalf("Q1 error premise: response=%+v error=%v primary=%d, want one rejected request", f.rf.response, f.rf.err, len(requests))
			}
			if requests[0].Body["model"] != issue2181F3Model || (requests[0].Body["stream"] == true) != stream {
				t.Fatalf("Q1 reason wire premise: model=%v stream=%v, want configured model and stream=%v", requests[0].Body["model"], requests[0].Body["stream"], stream)
			}
			payload, _ := issue2181F3Notice(t, f)
			// The issue specifies the reason, not the implementation's error code.
			issue2181F3RequireThinkingReason(t, payload.Message)
		})
	}
}

func issue2181F3EffortRecovery(t *testing.T) {
	// The HTTP peer establishes the rejection premise. This does NOT invent
	// a model capability cap: the real catalogue currently advertises xhigh.
	// The unsupported-before-first-call policy remains an architect question.
	primary, primaryURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) {
		if issue2181F3Effort(body) == "xhigh" {
			issue2181F3Reject(w, issue2181F3EffortError)
			return
		}
		issue2181F3Answer(w, body)
	})
	backup, backupURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) {
		issue2181F3Answer(w, body)
	})
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "xhigh", 0)
	for call := 0; call < 2; call++ {
		response, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
		if err != nil || response == nil || response.Content != "F3 answer" {
			t.Fatalf("Q3: effort rejection must recover, call=%d response=%+v error=%v", call+1, response, err)
		}
	}
	primaryReqs := primary.snapshot()
	sent := make([]string, 0, len(primaryReqs))
	for _, req := range primaryReqs {
		sent = append(sent, issue2181F3Effort(req.Body))
	}
	want := []string{"xhigh", "", ""} // FR-057: initial, one resend, remembered omission
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("Q3: actual wire efforts=%q, want %q", sent, want)
	}
	if len(backup.snapshot()) != 0 {
		t.Errorf("Q3: backup requests=%d, want 0 after successful effort-free resend", len(backup.snapshot()))
	}
	t.Logf("Q3 CONTROL: requested xhigh reaches rejecting HTTP peer, then efforts=%q; preflight cap OPEN", sent)
}

func issue2181F3TimeoutFallback(t *testing.T) {
	primary, primaryURL := issue2181F3Endpoint(t, func(_ http.ResponseWriter, r *http.Request, _ map[string]any, _ int) {
		<-r.Context().Done() // actual HTTP client/provider deadline, no fabricated error
	})
	backup, backupURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) {
		issue2181F3Answer(w, body)
	})
	// One second is an explicit fixture operator request_timeout, not a
	// product default or an elapsed-time assertion. The outer turn is live.
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 1)
	response, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	if err != nil || response == nil || response.Content != "F3 answer" {
		t.Fatalf("Q4: provider-local timeout must try configured fallback: response=%+v err=%v", response, err)
	}
	if f.rt.turnCtx.Err() != nil || len(primary.snapshot()) != 1 || len(backup.snapshot()) != 1 {
		t.Fatalf("Q4: live-turn=%v primary=%d fallback=%d, want live turn and exactly 1/1 requests", f.rt.turnCtx.Err(), len(primary.snapshot()), len(backup.snapshot()))
	}
	if backup.snapshot()[0].Body["model"] != issue2181F3Backup || len(formatRulingFallbackEvents(f)) != 1 {
		t.Errorf("Q4: configured backup route or real fallback notice missing")
	}
	t.Log("Q4 CONTROL: provider-local timeout -> one configured fallback HTTP request and answer; outer turn still live")
}

func issue2181F3TimeoutNotice(t *testing.T) {
	stall := func(_ http.ResponseWriter, r *http.Request, _ map[string]any, _ int) { <-r.Context().Done() }
	primary, primaryURL := issue2181F3Endpoint(t, stall)
	backup, backupURL := issue2181F3Endpoint(t, stall)
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 1)
	f.rf.response, f.rf.err = f.rt.callProviderOnce(f.rf.callMessages, nil)
	if f.rf.err == nil || f.rf.response != nil || len(primary.snapshot()) != 1 || len(backup.snapshot()) != 1 {
		t.Fatalf("Q4 exhausted-timeout premise: response=%+v err=%v primary=%d fallback=%d; want both timed out once", f.rf.response, f.rf.err, len(primary.snapshot()), len(backup.snapshot()))
	}
	if f.rt.turnCtx.Err() != nil {
		t.Fatalf("Q4: outer turn must remain live, got %v", f.rt.turnCtx.Err())
	}
	payload, _ := issue2181F3Notice(t, f)
	// B12 requires a wait duration, not a particular rounded value/sentence.
	// Require a number with a duration unit, not just a generic timeout code.
	duration := regexp.MustCompile(`(?i)\b[0-9]+(?:\.[0-9]+)?\s*(?:ms|milliseconds?|s|secs?|seconds?|m|mins?|minutes?)\b`)
	if !duration.MatchString(payload.Message) {
		t.Errorf("Q4/B12: final chat error must include how long the provider call waited; got %q", payload.Message)
	}
}

func issue2181F3PolicyControl(t *testing.T) {
	primary, primaryURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any, _ int) {
		issue2181F3Reject(w, `{"type":"error","error":{"type":"content_policy_violation","message":"Your request was rejected by our safety system."}}`)
	})
	backup, backupURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) { issue2181F3Answer(w, body) })
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 0)
	response, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	if err == nil || response != nil || len(primary.snapshot()) != 1 || len(backup.snapshot()) != 0 {
		t.Fatalf("policy control: response=%+v err=%v primary=%d backup=%d, want refusal and 1/0 requests", response, err, len(primary.snapshot()), len(backup.snapshot()))
	}
	if TranslateTurnError(err).Code != CodeContentPolicy {
		t.Errorf("policy control: actual classified error=%+v, want content-policy refusal", TranslateTurnError(err))
	}
}

func issue2181F3CancellationControl(t *testing.T) {
	primary, primaryURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) { issue2181F3Answer(w, body) })
	backup, backupURL := issue2181F3Endpoint(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any, _ int) { issue2181F3Answer(w, body) })
	f := newIssue2181F3Turn(t, primaryURL, backupURL, "", 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.rt.turnCtx = ctx
	response, err := f.rt.callProviderOnce(f.rf.callMessages, nil)
	if !errors.Is(err, context.Canceled) || response != nil || len(primary.snapshot()) != 0 || len(backup.snapshot()) != 0 {
		t.Errorf("cancel control: response=%+v err=%v primary=%d backup=%d, want context.Canceled and 0/0 requests", response, err, len(primary.snapshot()), len(backup.snapshot()))
	}
	if len(formatRulingFallbackEvents(f)) != 0 {
		t.Errorf("cancel control: unexpected fallback notice")
	}
}
