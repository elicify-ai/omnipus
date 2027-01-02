package agent

// Issue #2515 deliverable: the exact text a person and a task surface see
// while an agent's provider candidates are all cooling down. Pins the
// classification of an ALL-SKIPPED FallbackExhaustedError (every attempt
// Calls==0) through TranslateTurnError — the one classifier both the chat
// ErrorPayload and the task surfaces route through.
import (
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

func TestCooldown2515_SurfaceTextWhileCooling(t *testing.T) {
	skipErr := func(key string) error {
		return fmt.Errorf("%s in cooldown (59m59s remaining)", key)
	}
	chainErr := &providers.FallbackExhaustedError{Attempts: []providers.FallbackAttempt{
		{Provider: "openrouter", Model: "deepseek/deepseek-v4.1-flash", Skipped: true,
			Reason: providers.FailoverRateLimit, Error: skipErr("openrouter/deepseek/deepseek-v4.1-flash")},
		{Provider: "openrouter", Model: "~deepseek/deepseek-flash-latest", Skipped: true,
			Reason: providers.FailoverRateLimit, Error: skipErr("openrouter/~deepseek/deepseek-flash-latest")},
	}}
	// The shape runTurn actually returns (loop_run_turn_response.go::handleProviderResponse).
	turnErr := fmt.Errorf("LLM call failed after retries: %w", chainErr)

	llm := TranslateTurnError(turnErr)
	t.Logf("chat code=%q retryable=%v", llm.Code, llm.Retryable)
	t.Logf("chat message=%q", llm.Message)
	t.Logf("chat neutral=%q", llm.NeutralMessage)
	t.Logf("chat detail=%q", turnErrorDetail(turnErr))
	t.Logf("task surface text=%q", turnErrorUserText(turnErr))
	if llm.Message == "" {
		t.Fatalf("empty chat message for an all-skipped exhaustion")
	}
	if llm.Code == "" {
		t.Fatalf("empty code for an all-skipped exhaustion")
	}
}
