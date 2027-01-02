// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// #2486: the decision of 31 December 2026 ("What changes", item 6) puts one
// instruction in the description of `delegate`: "To start several independent
// helpers, send all their delegate calls in one answer." The advice to prefer
// a plan for connected work stays. Spec FR-009 (2026-12-31) keeps delegate
// calls ordered; this sentence is what makes the model send them together.

import (
	"strings"
	"testing"
)

func TestDelegateDescription2486_SeveralHelpersInOneAnswer(t *testing.T) {
	const sentence = "To start several independent helpers, send all their delegate calls in one answer."
	dt := NewDelegateTool("", 0, 0)
	desc := dt.Description()
	if !strings.Contains(desc, sentence) {
		t.Errorf("delegate description does not contain %q (decision 2026-12-31, What changes 6); description:\n%s", sentence, desc)
	}
}
