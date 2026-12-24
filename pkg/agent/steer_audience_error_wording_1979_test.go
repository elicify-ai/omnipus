// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// How a helper's "error" message is introduced to the steering session (#1979,
// #2181). The rule has an order: (1) not fatal is a notice; (2) fatal with a
// text that starts with "Blocked: " is a stop; (3) any other fatal is an error.
// The not-fatal row with a "Blocked: " text holds (1) ahead of (2).
package agent

import (
	"testing"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
)

func TestDeliverySummaryErrorWordingOrder1979(t *testing.T) {
	cases := []struct {
		name  string
		fatal bool
		text  string
		want  string
	}{
		{"not_fatal_is_a_notice", false, "the search tool timed out once",
			"A delegated session sent a notice: the search tool timed out once"},
		{"not_fatal_starting_Blocked_is_still_a_notice", false, "Blocked: the portal needs a login",
			"A delegated session sent a notice: Blocked: the portal needs a login"},
		{"fatal_starting_Blocked_is_a_stop", true, "Blocked: the portal needs a login",
			"A delegated session stopped: Blocked: the portal needs a login"},
		{"other_fatal_is_an_error", true, "the model provider refused the request",
			"A delegated session reported an error: the model provider refused the request"},
		{"fatal_with_Blocked_later_in_the_text_is_an_error", true, "copy failed. Blocked: no space left",
			"A delegated session reported an error: copy failed. Blocked: no space left"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var msg generated.SessionMessage
			if err := msg.FromSessionMessageError(generated.SessionMessageError{
				Kind: "error", Fatal: tc.fatal, Text: tc.text,
			}); err != nil {
				t.Fatalf("build the error message: %v", err)
			}
			if got := deliverySummary(msg); got != tc.want {
				t.Errorf("summary of fatal=%v %q\n got %q\nwant %q", tc.fatal, tc.text, got, tc.want)
			}
		})
	}
}
