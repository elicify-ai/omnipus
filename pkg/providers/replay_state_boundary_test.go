package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/bedrock"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/protocoltypes"
)

// No request body names the replay stamp, the note marker or the kind of a
// system block. Only the HTTP server is fake; it refuses every request, since
// the body is all this test reads.
func TestReplayState_NeverInProviderRequest(t *testing.T) {
	withFixtureCatalog(t)
	fromConfig := func(provider, model string) func(*testing.T, string) (LLMProvider, string) {
		return func(t *testing.T, url string) (LLMProvider, string) {
			t.Helper()
			p, id, err := CreateProviderFromConfig(&config.ModelConfig{
				Provider: provider, Model: model, APIBase: url, APIKeyRef: keyRef(t, "REPLAY_STATE_TEST_KEY"),
			})
			if err != nil {
				t.Fatalf("CreateProviderFromConfig() error = %v", err)
			}
			return p, id
		}
	}
	for name, build := range map[string]func(*testing.T, string) (LLMProvider, string){
		"anthropic protocol": fromConfig("minimax", "MiniMax-M2.7"),
		"openrouter":         fromConfig("openrouter", "z-ai/glm-5.2"),
		"openai compatible":  fromConfig("zai", "glm-5.2"),
		"bedrock": func(t *testing.T, url string) (LLMProvider, string) {
			t.Helper()
			p, err := bedrock.NewProvider("test-key", bedrock.WithBaseEndpoint(url))
			if err != nil {
				t.Fatalf("bedrock.NewProvider() error = %v", err)
			}
			return p, "anthropic.claude-opus-4"
		},
	} {
		t.Run(name, func(t *testing.T) {
			bodies := make(chan string, 8)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
				}
				bodies <- string(raw)
				http.Error(w, `{"error":{"message":"refused by the test"}}`, http.StatusBadRequest)
			}))
			t.Cleanup(srv.Close)

			p, model := build(t, srv.URL)
			stamp := protocoltypes.ReplayStamp{Series: "LEAK-SERIES", Generation: 7731, NotReplayable: true}
			_, err := p.Chat(context.Background(), []Message{
				{Role: "system", Content: "SYSTEM-TEXT", SystemParts: []ContentBlock{{Type: "text", Text: "SYSTEM-TEXT", Kind: "LEAK-BLOCK"}}},
				{Role: "user", Content: "QUESTION-TEXT"},
				{Role: "assistant", Content: "ANSWER-TEXT", Replay: stamp},
				{Role: "user", Content: "NOTE-TEXT", TurnNote: "LEAK-NOTE", Replay: protocoltypes.ReplayStamp{Series: "LEAK-SERIES"}},
			}, nil, model, nil)
			if err == nil {
				t.Fatal("Chat() succeeded against a server that refuses every request")
			}
			close(bodies)
			sent := 0
			for body := range bodies {
				sent++
				for _, want := range []string{"SYSTEM-TEXT", "QUESTION-TEXT", "ANSWER-TEXT", "NOTE-TEXT"} {
					if !strings.Contains(body, want) {
						t.Errorf("instrument: body lacks %q: %s", want, body)
					}
				}
				for _, leak := range []string{"LEAK-", "7731", "TurnNote", "NotReplayable"} {
					if strings.Contains(body, leak) {
						t.Errorf("body holds replay state %q: %s", leak, body)
					}
				}
			}
			if sent == 0 {
				t.Fatal("instrument: no request reached the server")
			}
		})
	}
}

// Marking a provider error as a reasoning refusal changes nothing about how it
// is classified, and the mark stays findable behind the failover errors.
func TestReasoningBindingError_KeepsClassification(t *testing.T) {
	plain := func() error {
		return &common.ProviderError{Status: http.StatusBadRequest, Err: errors.New("invalid_request_error: bound to a different conversation")}
	}
	want := ClassifyError(plain(), "anthropic", "m")
	if want == nil || want.Reason != FailoverFormat || want.Status != http.StatusBadRequest {
		t.Fatalf("instrument: unmarked error classified as %+v, want format/400", want)
	}

	marked := &protocoltypes.ReasoningBindingError{Err: plain()}
	if got := HTTPStatusOf(marked); got != http.StatusBadRequest {
		t.Errorf("HTTPStatusOf() = %d, want 400", got)
	}
	got := ClassifyError(marked, "anthropic", "m")
	if got == nil {
		t.Fatal("the marked error is not classified")
	}
	if got.Reason != want.Reason || got.Status != want.Status || got.IsRetriable() != want.IsRetriable() || got.Error() != want.Error() {
		t.Errorf("marked error classified as %v, want %v", got, want)
	}

	var refusal *protocoltypes.ReasoningBindingError
	if !errors.As(got, &refusal) || refusal != marked {
		t.Error("the refusal is not findable behind the failover error")
	}
	refusal = nil
	exhausted := &FallbackExhaustedError{Attempts: []FallbackAttempt{{Error: got}}}
	if !errors.As(exhausted, &refusal) || refusal != marked {
		t.Error("the refusal is not findable behind the exhausted chain")
	}
}
