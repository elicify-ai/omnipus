// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// A real active goal requires both acceptance criteria and a DoD. Answer
// every actual ID, rather than manufacturing an unrelated missing-verdict
// failure. The filesystem-failure case deliberately withholds ONLY the
// whole-run criterion that the model could not inspect.
func judgeEvidence2181ResponseSet(judged []task.AcceptanceCriterion, primaryID string, met bool, reason, source, target, quote string, omitPrimary bool) *providers.LLMResponse {
	response := judgeLLMResponse{Met: met}
	for _, c := range judged {
		if omitPrimary && c.ID == primaryID {
			continue
		}
		v := judgeCriterionResponse{ID: c.ID, Met: true, Reason: "Reported the evidence actually inspected"}
		if c.ID == primaryID {
			v.Met, v.Reason = met, reason
			v.EvidenceSource, v.EvidenceTarget, v.EvidenceQuote = source, target, quote
		}
		response.Criteria = append(response.Criteria, v)
	}
	body, err := json.Marshal(response)
	if err != nil {
		panic(err) // Only strings and bools; this cannot hide an execution error.
	}
	return &providers.LLMResponse{Content: string(body)}
}
