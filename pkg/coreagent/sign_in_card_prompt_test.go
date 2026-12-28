// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package coreagent

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// S-052.51: the two agents that browse know from the start how the person does their
// part of a sign-in, and may use each tool for it.
func TestParity_S052_51_TheInstructionsNameTheCards(t *testing.T) {
	const words = "The person does their part of a sign-in on a card in the chat, so raise the card instead of asking in words: " +
		"tool:request_secret with website for a login, tool:browser_type with ask_person for a code, tool:browser_wait with " +
		"ask_person for an approval on their phone."
	for _, id := range []CoreAgentID{IDMia, IDJim} {
		if prompt := GetPrompt(string(id)); strings.Count(prompt, words) != 1 {
			t.Errorf("%s: the instructions don't have the sentence once: %s", id, prompt)
		}
		permissions := ADR090RolePolicyInventory(id)
		for _, tool := range []string{"request_secret", "browser_type", "browser_wait"} {
			if got := permissions[tool]; got != config.ToolPolicyAllow {
				t.Errorf("%s: %s is %q", id, tool, got)
			}
		}
	}
}
