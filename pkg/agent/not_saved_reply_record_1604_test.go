package agent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Notifications spec §11.4 item 4 and §13.2: a failed reply's saved record
// shows a catalogue sentence after a reload. The one fixed text kept as
// written is the reply sent when the sender's own message could not be saved
// (amendment §4.2: "no new copy"). Any other text on an unclassified failure
// still becomes the general sentence of the `unknown` entry, so the exception
// cannot carry other text onto the record.

// unknownGeneralSentence returns the `unknown` entry's message from the
// generated catalogue (contracts/components/schemas/LLMError.yaml), so the
// test holds no hand copy of the sentence.
func unknownGeneralSentence(t *testing.T) string {
	t.Helper()
	sentence := generated.LLMErrorUserMessages[string(CodeUnknown)]
	if sentence == "" {
		t.Fatal("instrument: the catalogue has no message for the unknown code")
	}
	return sentence
}

func newNotSavedRecordTurn(t *testing.T) (*turnState, *session.UnifiedStore, string) {
	t.Helper()
	store, err := session.NewUnifiedStore(t.TempDir() + "/sessions")
	if err != nil {
		t.Fatalf("NewUnifiedStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	meta, err := store.NewSession(session.SessionTypeChat, "web", "main")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	return &turnState{
		turnID:              "turn-not-saved",
		agentID:             "main",
		transcriptSessionID: meta.ID,
		transcriptStore:     store,
	}, store, meta.ID
}

func savedUnknownErrorContents(t *testing.T, store *session.UnifiedStore, sessionID string) []string {
	t.Helper()
	entries, err := store.ReadTranscript(sessionID)
	if err != nil {
		t.Fatalf("ReadTranscript: %v", err)
	}
	var out []string
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && e.Status == "error" && e.ErrorCode == string(CodeUnknown) {
			out = append(out, e.Content)
		}
	}
	return out
}

func TestFailedReplyRecord_OrdinaryUnknownTextGetsTheGeneralSentence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message string
	}{
		{"internal error text", "turn loop: write failed: input/output error on /var/lib/x"},
		{"close to the not-saved reply but not it", "Sorry, I couldn't save your message."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts, store, sid := newNotSavedRecordTurn(t)
			ts.appendClassifiedError(EventKindError.String(), "runTurn", LLMError{Code: CodeUnknown, Message: tc.message})

			got := savedUnknownErrorContents(t, store, sid)
			if len(got) != 1 {
				t.Fatalf("saved unknown error rows = %d (%q), want 1", len(got), got)
			}
			want := unknownGeneralSentence(t)
			if got[0] != want {
				t.Fatalf("reloaded record = %q, want the general sentence %q", got[0], want)
			}
		})
	}
}

func TestFailedReplyRecord_NotSavedReplyIsKeptAsWritten(t *testing.T) {
	// Control for the test above: the same write path with the fixed reply.
	const notSaved = "Sorry, I couldn't save your message \u2014 please try again later."
	ts, store, sid := newNotSavedRecordTurn(t)
	ts.appendClassifiedError(EventKindError.String(), "runTurn", LLMError{Code: CodeUnknown, Message: notSaved})

	got := savedUnknownErrorContents(t, store, sid)
	if len(got) != 1 || got[0] != notSaved {
		t.Fatalf("reloaded record = %q, want exactly the not-saved reply %q", got, notSaved)
	}
}
