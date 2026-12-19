package providers

// Founder ruling 2026-12-04 (live failure: claude-sonnet-5-5 answered every
// turn with HTTP 400 and the configured fallbacks were never tried): "if a
// provider or model does not work it needs to fallback to the configured
// fallback". Rules pinned here, written before the change:
//
//  1. A provider rejection (HTTP 400, reason format) moves to the next
//     configured candidate instead of ending the turn.
//  2. The rejection is about the request, not the model's health: the
//     rejected candidate is not put in cooldown, so the next request tries it
//     first again.
//  3. A rejected candidate is not called again in place (one call, then the
//     next candidate).
//  4. When every candidate rejects the request, the chain ends with every
//     rejection recorded, the last one reachable for the user's message.
//  5. Kept terminal, each with its own recovery: context overflow
//     (compaction), cancellation (the user's Stop), and a content-policy
//     refusal (a refusal is a decision about the content; another provider
//     must not be used to get around it).

import (
	"context"
	"errors"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// The live 400 body (gateway.log 2026-12-03), shortened.
const formatRulingBody = `{"type":"error","error":{"type":"invalid_request_error","message":"messages.29.content.0: Invalid ` +
	"`signature`" + ` in ` + "`thinking`" + ` block. The block is bound to a different conversation."}}`

type formatRulingRun struct {
	calls []string
	errs  map[string]error
}

func (r *formatRulingRun) run(_ context.Context, provider, model string) (*LLMResponse, error) {
	key := provider + "/" + model
	r.calls = append(r.calls, key)
	if err, ok := r.errs[key]; ok {
		return nil, err
	}
	return &LLMResponse{Content: "answered by " + key}, nil
}

func formatRulingCandidates() []FallbackCandidate {
	return []FallbackCandidate{
		{Provider: "anthropic", Model: "claude-sonnet-5-5"},
		{Provider: "openai-chatgpt", Model: "gpt-6.2-sol"},
	}
}

func rejection400(body string) error { return &common.ProviderError{Status: 400, Body: body} }

// Rules 1 and 3.
func TestFormatRuling_400MovesToNextCandidate(t *testing.T) {
	r := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": rejection400(formatRulingBody)}}
	res, err := NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates(), r.run)
	if err != nil {
		t.Fatalf("a 400 on the primary must move to the configured fallback, got err=%v", err)
	}
	if res.Provider != "openai-chatgpt" || res.Model != "gpt-6.2-sol" {
		t.Errorf("answered by %s/%s, want openai-chatgpt/gpt-6.2-sol", res.Provider, res.Model)
	}
	if want := []string{"anthropic/claude-sonnet-5-5", "openai-chatgpt/gpt-6.2-sol"}; len(r.calls) != 2 || r.calls[0] != want[0] || r.calls[1] != want[1] {
		t.Errorf("calls = %v, want %v (one call to the rejected primary, then the fallback)", r.calls, want)
	}
	if len(res.Attempts) != 1 || res.Attempts[0].Reason != FailoverFormat || res.Attempts[0].Model != "claude-sonnet-5-5" || res.Attempts[0].Skipped {
		t.Fatalf("attempts = %+v, want the primary's one format rejection (the fallback note reads it)", res.Attempts)
	}
}

// Rule 2.
func TestFormatRuling_RejectionDoesNotCoolDownCandidate(t *testing.T) {
	cooldown := NewCooldownTracker()
	r := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": rejection400(formatRulingBody)}}
	if _, err := NewFallbackChain(cooldown).Execute(context.Background(), formatRulingCandidates(), r.run); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !cooldown.IsAvailable(ModelKey("anthropic", "claude-sonnet-5-5")) {
		t.Errorf("a rejected request put the primary in cooldown; the next request must try it first")
	}
	// Instrument control: a rate limit on the same pair does cool it down, so
	// the assertion above can see a cooldown.
	r2 := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": &common.ProviderError{Status: 401, Body: "unauthorized"}}}
	if _, err := NewFallbackChain(cooldown).Execute(context.Background(), formatRulingCandidates(), r2.run); err != nil {
		t.Fatalf("Execute (control): %v", err)
	}
	if cooldown.IsAvailable(ModelKey("anthropic", "claude-sonnet-5-5")) {
		t.Fatalf("control: an auth failure did not cool the pair down; the cooldown check cannot see anything")
	}
}

// Rule 4.
func TestFormatRuling_EveryCandidateRejects(t *testing.T) {
	r := &formatRulingRun{errs: map[string]error{
		"anthropic/claude-sonnet-5-5": rejection400(formatRulingBody),
		"openai-chatgpt/gpt-6.2-sol":  rejection400(`{"error":{"message":"fallback rejected too"}}`),
	}}
	res, err := NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates(), r.run)
	if res != nil || err == nil {
		t.Fatalf("every candidate rejected: res=%+v err=%v, want an error", res, err)
	}
	var exhausted *FallbackExhaustedError
	if !errors.As(err, &exhausted) {
		t.Fatalf("err = %T %v, want *FallbackExhaustedError", err, err)
	}
	if len(exhausted.Attempts) != 2 || len(r.calls) != 2 {
		t.Fatalf("attempts=%d calls=%v, want 2 and 2 (each candidate once, no in-place retry)", len(exhausted.Attempts), r.calls)
	}
	for i, a := range exhausted.Attempts {
		if a.Reason != FailoverFormat || a.Skipped {
			t.Errorf("attempt %d = %+v, want a recorded format rejection", i, a)
		}
	}
	last := exhausted.LastProviderError()
	if last == nil || last.Status != 400 || last.Model != "gpt-6.2-sol" {
		t.Errorf("LastProviderError = %+v, want the fallback's 400 (it names the request's last answer)", last)
	}
}

// Rule 3, single candidate: still one call.
func TestFormatRuling_SingleCandidateIsCalledOnce(t *testing.T) {
	r := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": rejection400(formatRulingBody)}}
	_, err := NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates()[:1], r.run)
	if err == nil {
		t.Fatal("single rejected candidate: want an error")
	}
	if len(r.calls) != 1 {
		t.Errorf("calls = %v, want exactly 1", r.calls)
	}
	var fe *FailoverError
	if !errors.As(err, &fe) || fe.Reason != FailoverFormat || fe.Status != 400 {
		t.Errorf("err = %v, want the format rejection reachable", err)
	}
}

// Rule 5: context overflow keeps its compaction path.
func TestFormatRuling_ContextOverflowStaysTerminal(t *testing.T) {
	r := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": rejection400(`{"error":{"message":"prompt is too long: context length exceeded"}}`)}}
	_, err := NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates(), r.run)
	var fe *FailoverError
	if !errors.As(err, &fe) || fe.Reason != FailoverContextOverflow {
		t.Fatalf("err = %v, want context_overflow returned as is", err)
	}
	if len(r.calls) != 1 {
		t.Errorf("calls = %v, want 1: context overflow is compaction's to recover", r.calls)
	}
}

// Rule 5: a content-policy refusal does not walk the chain, over HTTP or in a
// stream.
func TestFormatRuling_ContentPolicyStaysTerminal(t *testing.T) {
	for name, cause := range map[string]error{
		"http":   rejection400(`{"error":{"code":"content_policy_violation","message":"Your request was rejected by our safety system."}}`),
		"stream": &common.StreamProviderError{Code: "content_filter", Message: "blocked"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &formatRulingRun{errs: map[string]error{"anthropic/claude-sonnet-5-5": cause}}
			_, err := NewFallbackChain(NewCooldownTracker()).Execute(context.Background(), formatRulingCandidates(), r.run)
			var fe *FailoverError
			if !errors.As(err, &fe) || fe.Reason != FailoverFormat || fe.IsRetriable() {
				t.Fatalf("err = %v, want a non-retriable format refusal", err)
			}
			if len(r.calls) != 1 {
				t.Errorf("calls = %v, want 1: a refusal is never routed around", r.calls)
			}
		})
	}
}

// Rule 5: Stop during a rejected call ends the turn; the fallback is not tried.
func TestFormatRuling_CancellationStaysTerminal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	run := func(_ context.Context, _, _ string) (*LLMResponse, error) {
		calls++
		cancel()
		return nil, rejection400(formatRulingBody)
	}
	_, err := NewFallbackChain(NewCooldownTracker()).Execute(ctx, formatRulingCandidates(), run)
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("err=%v calls=%d, want context.Canceled after 1 call", err, calls)
	}
}

func TestFormatRuling_IsRetriable(t *testing.T) {
	for _, tc := range []struct {
		name string
		fe   *FailoverError
		want bool
	}{
		{"plain format", &FailoverError{Reason: FailoverFormat, Status: 400, Wrapped: rejection400(formatRulingBody)}, true},
		{"format without cause", &FailoverError{Reason: FailoverFormat}, true},
		{"content policy body", &FailoverError{Reason: FailoverFormat, Status: 400, Wrapped: rejection400(`{"error":{"code":"content_policy_violation"}}`)}, false},
		{"content filter stream", &FailoverError{Reason: FailoverFormat, Wrapped: &common.StreamProviderError{Code: "content_filter"}}, false},
		{"context overflow", &FailoverError{Reason: FailoverContextOverflow}, false},
	} {
		if got := tc.fe.IsRetriable(); got != tc.want {
			t.Errorf("%s: IsRetriable = %v, want %v", tc.name, got, tc.want)
		}
	}
}
