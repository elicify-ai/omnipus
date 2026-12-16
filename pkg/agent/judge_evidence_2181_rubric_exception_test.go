// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// Oracle: CA's #2181 family-2 ruling, 2026-12-10 21:50Z addendum item 2.
// The prompt's "leave the criterion out" is accepted; the rubric must say
// "except an id you could not see in full: leave it out" on its one-entry-
// per-id line. The lead confirmed that "the"/"that" is not a new text change.
// This pins the real rendered instructions, not a model's obedience to them.
func TestJudgeEvidence2181PromptAndRubricOmitUnseenCriterion(t *testing.T) {
	t.Run("prompt", func(t *testing.T) {
		const window = "assistant: recorded worker evidence for the omission-rule fixture"
		prompt, err := buildJudgeUserContent(
			[]task.AcceptanceCriterion{proseCriterion("source", "Each warning identifies its source")},
			nil, "The report is saved.", "", window, "",
		)
		if err != nil {
			t.Fatalf("render actual judge prompt: %v", err)
		}
		instructions := judgeEvidence2181CutInstructionText(t, prompt, window)
		// Check only product-added instructions, never transcript/diff DATA.
		// The ruling accepts this omission direction, not a choice of article.
		instructions = strings.ReplaceAll(instructions, "leave that criterion out", "leave the criterion out")
		const omission = "leave the criterion out"
		if got := strings.Count(instructions, omission); got != 1 {
			t.Errorf("prompt: CA omission rule %q must occur once, got %d; instruction=%q", omission, got, instructions)
		}
		conditional := false
		for _, sentence := range strings.Split(instructions, ".") {
			pos := strings.Index(sentence, ", "+omission)
			if pos >= 0 {
				condition := strings.ToLower(sentence[:pos])
				conditional = conditional || (strings.Contains(condition, "if ") && strings.Contains(condition, "cannot see"))
			}
		}
		if !conditional {
			t.Errorf("prompt: CA omission rule must apply when required evidence still cannot be seen; instruction=%q", instructions)
		}
	})

	t.Run("rubric", func(t *testing.T) {
		const exception = "except an id you could not see in full: leave it out"
		rubric := coreagent.JudgeDefaultRubric
		if got := strings.Count(rubric, exception); got != 1 {
			t.Errorf("rubric: CA exception %q must occur once, got %d", exception, got)
		}
		matchingLines := 0
		for _, line := range strings.Split(rubric, "\n") {
			if strings.Contains(line, "one entry per id") && strings.Contains(line, exception) {
				matchingLines++
			}
		}
		if matchingLines != 1 {
			t.Errorf("rubric: one-entry-per-id line must carry CA exception %q exactly once; matching lines=%d", exception, matchingLines)
		}
	})
}
