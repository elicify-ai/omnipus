package tools

// Issue #1979: Omnipus uses some message id forms for its own messages (ending
// in :final or :isolation, starting with stopped-notice:, ending in -verdict-
// and a number). message_parent refuses a message_id of such a form with a tool
// error that says why, that nothing was sent, and that the helper can send it
// with another id or without one. Other ids, and no id, go through.

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// sentMessages1979 are the messages stored for the parent.
func sentMessages1979(t *testing.T, inbox *session.MessageInboxStore) []session.InboxEntry {
	t.Helper()
	entries, err := inbox.Entries("parent-1")
	if err != nil {
		t.Fatalf("read the parent's saved messages: %v", err)
	}
	var messages []session.InboxEntry
	for _, e := range entries {
		if e.Kind == session.InboxEntryMessage {
			messages = append(messages, e)
		}
	}
	return messages
}

// wantRefusedID1979 sends args with id and checks the refusal.
func wantRefusedID1979(t *testing.T, id string, args map[string]any) {
	t.Helper()
	tool, _, inbox, deliverer := newMessageParentTestSetup(t)
	args["message_id"] = id
	result := tool.Execute(withChildContext("child-1"), args)
	if !result.IsError {
		t.Errorf("message_id %q was accepted: %s", id, result.ForLLM)
	}
	text := strings.ToLower(result.ForLLM)
	for _, part := range []struct {
		name  string
		words [][]string // every group needs one of its words
	}{
		{"the reason", [][]string{{"message_id"}, {"reserved", "its own", "keeps", "kept for"}}},
		{"that nothing was sent", [][]string{{"nothing was sent", "nothing sent", "not sent", "nothing has been sent"}}},
		{"how to send it anyway", [][]string{{"another", "different"}, {"without", "omit", "leave", "no message_id"}}},
	} {
		for _, group := range part.words {
			found := false
			for _, word := range group {
				found = found || strings.Contains(text, word)
			}
			if !found {
				t.Errorf("the refusal of message_id %q does not say %s (none of %q):\n%s", id, part.name, group, result.ForLLM)
				break
			}
		}
	}
	if got := sentMessages1979(t, inbox); len(got) != 0 {
		t.Errorf("message_id %q: %d messages were stored for the parent, want none", id, len(got))
	}
	if len(deliverer.calls) != 0 {
		t.Errorf("message_id %q: the parent was woken %d times, want none", id, len(deliverer.calls))
	}
}

func TestMessageParent1979_ReservedIDFormsAreRefused(t *testing.T) {
	for _, id := range []string{
		"child-1:1:final",
		"child-1:1:isolation",
		"stopped-notice:parent-1:child-1:1:1",
		"goal-7-verdict-2",
		"notes:final",
		"copy:isolation",
		"check-verdict-12",
	} {
		t.Run(id, func(t *testing.T) {
			wantRefusedID1979(t, id, map[string]any{"kind": "progress", "text": "halfway there"})
		})
	}
}

// The refusal holds for every kind of message.
func TestMessageParent1979_ReservedIDIsRefusedForEveryKind(t *testing.T) {
	for kind, args := range map[string]map[string]any{
		"progress":   {"text": "halfway there"},
		"checkpoint": {"summary": "the first part is done", "result_so_far": "part one"},
		"artifact":   {"paths": []any{"out/report.txt"}},
		"blocker":    {"text": "cannot continue", "severity": "low"},
		"question":   {"text": "which file?"},
		"handback":   {"mode": "final", "result_so_far": "done"},
	} {
		t.Run(kind, func(t *testing.T) {
			args["kind"] = kind
			wantRefusedID1979(t, "child-1:1:final", args)
		})
	}
}

func TestMessageParent1979_OrdinaryIDsAndNoIDStillGoThrough(t *testing.T) {
	for _, id := range []string{"", "report-final", "step:2", "verdict-1"} {
		t.Run("id="+id, func(t *testing.T) {
			tool, _, inbox, _ := newMessageParentTestSetup(t)
			args := map[string]any{"kind": "progress", "text": "halfway there"}
			if id != "" {
				args["message_id"] = id
			}
			result := tool.Execute(withChildContext("child-1"), args)
			if result.IsError {
				t.Fatalf("message_id %q was refused: %s", id, result.ForLLM)
			}
			got := sentMessages1979(t, inbox)
			if len(got) != 1 {
				t.Fatalf("message_id %q: %d messages stored for the parent, want 1", id, len(got))
			}
			progress, err := got[0].Message.AsSessionMessageProgress()
			if err != nil {
				t.Fatalf("read the stored message: %v", err)
			}
			if progress.MessageId == "" || (id != "" && progress.MessageId != id) {
				t.Errorf("stored message_id = %q, want %q", progress.MessageId, id)
			}
		})
	}
}
