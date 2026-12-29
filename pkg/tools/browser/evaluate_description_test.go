// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// EvaluateTool.Description() is a STRING THE MODEL READS ON EVERY REQUEST, which
// makes it assertable in a way most prose is not. It told the model the tool was
// "off by default at RUNTIME regardless of your tool policy" — false once
// sandbox.browser_evaluate_enabled is seeded true, and a model that believes it
// will either not attempt the call or will apologise for a failure that did not
// happen.
//
// The runtime kill switch still exists, and where the model MEETS it changed:
// the description stays short, and the refusal is what must tell the agent
// everything — that sandbox.browser_evaluate_enabled switched it off for the
// WHOLE INSTALLATION, so the agent can tell that from its own tool permission
// denying it (which removes the tool from its list altogether).
// TestEvaluateTool_EnabledDoesNotReturnDisabledString's disabled half is that
// test.

// TestEvaluateTool_DescriptionDoesNotClaimOffByDefault is the negative half.
func TestEvaluateTool_DescriptionDoesNotClaimOffByDefault(t *testing.T) {
	desc := (&EvaluateTool{}).Description()
	lower := strings.ToLower(desc)

	for _, claim := range []string{
		"off by default",
		"disabled by default",
		"must set sandbox.browser_evaluate_enabled=true",
		"a policy of allow does not mean this tool is usable",
	} {
		if strings.Contains(lower, strings.ToLower(claim)) {
			t.Errorf("EvaluateTool.Description() still tells the model %q. sandbox.browser_evaluate_enabled is seeded true, so this is now false — and it is read on every request.", claim)
		}
	}
}

// TestEvaluateTool_EnabledDoesNotReturnDisabledString: with the gate on, the
// tool must not short-circuit on the disabled message; with the gate off, the
// refusal names the setting and says the disable is installation-wide.
//
// This is the switch-off test: the short description stays as it is, and the
// REFUSAL is what tells the agent what happened. A build where the gate still
// refused with the gate on would leave the model confidently attempting a
// call that always fails.
func TestEvaluateTool_EnabledDoesNotReturnDisabledString(t *testing.T) {
	enabled := &EvaluateTool{executeEnabled: true}

	// No js argument: the tool must get PAST the enablement gate and fail on the
	// missing parameter instead. That is the observable difference between "the
	// gate let me through" and "the gate stopped me", without needing a real
	// browser.
	res := enabled.Execute(t.Context(), map[string]any{})
	if res == nil {
		t.Fatal("Execute returned nil")
	}
	body := resultText(res)
	if strings.Contains(body, "disabled") {
		t.Fatalf("EvaluateTool with executeEnabled=true returned the runtime-disabled message: %q", body)
	}
	if !strings.Contains(body, "'js' parameter is required") {
		t.Fatalf("EvaluateTool with executeEnabled=true did not reach its argument validation; got %q", body)
	}

	// And the gate still works when an operator has opted out — otherwise this
	// test passes against a build with no gate at all. The refusal must say
	// MORE than the setting's name: it must say the tool is off for the whole
	// installation ("in config"), so the agent can tell this from its own tool
	// permission denying it — a permission denial removes the tool from its
	// list altogether, and the two send it to two completely different
	// conclusions about what to tell the user.
	disabled := &EvaluateTool{executeEnabled: false}
	res = disabled.Execute(t.Context(), map[string]any{"js": "1+1"})
	if res == nil {
		t.Fatal("Execute returned nil")
	}
	body = resultText(res)
	if !strings.Contains(body, "sandbox.browser_evaluate_enabled") {
		t.Fatalf("EvaluateTool with executeEnabled=false did not refuse naming the setting; got %q", body)
	}
	if !strings.Contains(body, "in config") {
		t.Fatalf("the refusal does not say the disable is installation-wide (a config setting, "+
			"not this agent's permission); the agent cannot tell the two apart; got %q", body)
	}
}

// resultText flattens a ToolResult into something searchable, without depending
// on which field the message landed in.
func resultText(res *tools.ToolResult) string {
	return res.ForLLM + " " + res.ForUser
}
