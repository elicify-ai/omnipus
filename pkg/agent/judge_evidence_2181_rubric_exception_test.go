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

// Oracle: CA's #2181 family-2 "Reword it" ruling, 2026-12-16, round-5 brief.
// The rubric must carry the full CA rule for decided outcomes, tools-based
// omission and checker reporting, without the old contradictory instruction.
// The accepted prompt's "the"/"that" distinction remains unchanged.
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
		const rule = "Every criterion you decide is met or unmet. If you cannot verify one with your tools, leave it out; the checker then reports it as could not be verified."
		rubric := coreagent.JudgeDefaultRubric
		if got := strings.Count(rubric, rule); got != 1 {
			t.Errorf("rubric: CA reworded leave-out rule %q must occur once, got %d", rule, got)
		}
		const contradiction = "There is no third outcome"
		if strings.Contains(rubric, contradiction) {
			t.Errorf("rubric: contradicting wording %q must not be present", contradiction)
		}
	})
}
