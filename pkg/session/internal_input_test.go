// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The message that sets an agent going after a secure card is the agent's: it
// reads it, the chat never shows it. The same words from a person are shown.
func TestChat_HidesTheMessageAfterASecureCard(t *testing.T) {
	store, err := NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	meta, err := store.NewSession(SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	const words = "Secret request 1 was submitted."
	for _, id := range []string{SecretResumeEntryPrefix + "1", "typed-by-the-person"} {
		written, writeErr := store.AppendTranscriptOnce(meta.ID, TranscriptEntry{ID: id, Role: "user", AgentID: "mia", Content: words})
		require.NoError(t, writeErr)
		require.True(t, written)
	}

	view, err := store.ReadTranscriptView(meta.ID)
	require.NoError(t, err)
	require.Len(t, view.Entries, 1)
	require.Equal(t, "typed-by-the-person", view.Entries[0].ID)
	page := historyRead(t, store, meta.ID, historyOptions(20))
	require.Len(t, page.Entries, 1)
	require.Equal(t, "typed-by-the-person", page.Entries[0].Entry.ID)

	all, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.Len(t, all, 2, "the agent has both")
}
