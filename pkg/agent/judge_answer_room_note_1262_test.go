// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

func TestJudgeAnswerRoomNote_1234(t *testing.T) {
	const wantPrefix = "Each of your answers has room for at most 1234 tokens, your thinking included. " +
		"An answer that is cut off can't be used. Think briefly, keep quotes and reasons short, " +
		"and make sure the JSON is complete with a verdict for every criterion.\n\n"
	const claim = "The report includes the requested totals."

	al, judge := newGoalLoopTestLoop(t, &mockProvider{}, nil)
	judge.MaxTokens = 1234
	provider := &fakeJudgeProvider{chatFn: func(int) (*providers.LLMResponse, error) {
		return &providers.LLMResponse{Content: verdictJSON}, nil
	}}
	judge.Provider = provider
	in := proseInputForTask("t-answer-room-note")
	in.ClaimText = claim
	result := al.JudgeCriteria(t.Context(), in)
	if result.Unavailable || result.Verdict == nil {
		t.Fatalf("Judge did not produce a verdict: %+v", result)
	}

	provider.mu.Lock()
	messages := append([]providers.Message(nil), provider.lastMessages...)
	provider.mu.Unlock()
	for _, msg := range messages {
		if msg.Role != "user" {
			continue
		}
		remainder, ok := strings.CutPrefix(msg.Content, wantPrefix)
		if !ok {
			firstLine, _, _ := strings.Cut(msg.Content, "\n")
			t.Fatalf("Judge user message does not start with the answer-room note and blank line: "+
				"first line = %q; want prefix %q", firstLine, wantPrefix)
		}
		if !strings.Contains(remainder, claim) {
			t.Fatalf("Judge user message after the answer-room note is missing the original claim %q", claim)
		}
		return
	}
	t.Fatal("Judge provider received no user message")
}
