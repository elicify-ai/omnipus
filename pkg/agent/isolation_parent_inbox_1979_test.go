// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"
	"testing"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// parentInbox1979 returns every message childID sent parentID, in the order
// they were stored, including those the parent has already read. The parent's
// own wake reads and acknowledges what reaches it, so a read of only the unread
// messages can miss one that did arrive.
func parentInbox1979(t *testing.T, al *AgentLoop, parentID, childID string) []generated.SessionMessage {
	t.Helper()
	entries, err := al.GetMessageInboxStore().Entries(parentID)
	if err != nil {
		t.Fatalf("read the parent's saved messages: %v", err)
	}
	var messages []generated.SessionMessage
	for _, e := range entries {
		if e.Kind != session.InboxEntryMessage || e.Message == nil {
			continue
		}
		raw, err := e.Message.MarshalJSON()
		if err != nil {
			t.Fatalf("read a saved message: %v", err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatalf("read a saved message: %v", err)
		}
		if fields["session_id"] == childID {
			messages = append(messages, *e.Message)
		}
	}
	return messages
}
