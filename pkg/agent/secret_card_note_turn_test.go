// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// secret_card_note_turn_test.go — the card note across a whole turn (tool call
// first, answer second; a turn that fails), the three scope boundaries inside
// one unchanged chat, and saved card state that can't be read at start.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const cardNoteToolCallID = "card-note-tool-call"

// cardNoteTurnModel asks for one tool on its first call of a chat. After that
// it answers, or fails while failing is set.
type cardNoteTurnModel struct {
	mu       sync.Mutex
	requests map[string][][]providers.Message
	failing  bool
}

func (m *cardNoteTurnModel) GetDefaultModel() string { return "test-model" }

func (m *cardNoteTurnModel) Chat(ctx context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	sid := tools.ToolTranscriptSessionID(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[sid] = append(m.requests[sid], append([]providers.Message(nil), messages...))
	if len(m.requests[sid]) == 1 {
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: cardNoteToolCallID, Type: "function", Name: "read_file",
			Arguments: map[string]any{"path": "card-note-absent.txt"},
		}}}, nil
	}
	if m.failing {
		return nil, errors.New("card note test: the model is not available")
	}
	return &providers.LLMResponse{Content: "card note turn answered", FinishReason: "stop"}, nil
}

func (m *cardNoteTurnModel) calls(sid string) [][]providers.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][]providers.Message(nil), m.requests[sid]...)
}

func (m *cardNoteTurnModel) setFailing(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failing = v
}

func cardNoteHasToolResult(messages []providers.Message) bool {
	for _, msg := range messages {
		if msg.Role == "tool" && msg.ToolCallID == cardNoteToolCallID {
			return true
		}
	}
	return false
}

// The model first only calls a tool; its second answer is the one the person
// sees. Both requests of that turn carry the note, the next turn does not.
func TestSecretCardNote_NoteStaysForEveryRequestOfTheTurn(t *testing.T) {
	model := &cardNoteTurnModel{requests: map[string][][]providers.Message{}}
	f := newCardNoteFixtureWithModel(t, model)
	rec := j1WebsiteCard(t, f)
	cancelCardNote(t, f, rec)
	note := cardNoteCancelled(j1CardSite)

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "go on please")
	calls := model.calls(f.root)
	require.Len(t, calls, 2, "one tool call, then the visible answer")
	require.True(t, cardNoteHasToolResult(calls[1]), "instrument: the second request follows the tool call")
	for i, call := range calls {
		got := cardNoteRequestText(call)
		require.Equal(t, 1, strings.Count(got, note),
			"request %d of the turn carries the cancelled-card note exactly once; notes: %q", i+1, cardNoteLines(got))
	}

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "and now?")
	calls = model.calls(f.root)
	require.Len(t, calls, 3)
	require.NotContains(t, cardNoteRequestText(calls[2]), cardNotePrefix, "the next turn no longer carries the ending")
}

// The turn fails after the first tool call: the person got no answer, so the
// ending is told again with the next message, and only then counts as told.
func TestSecretCardNote_EndingIsToldAgainWhenTheTurnFailsAfterATool(t *testing.T) {
	model := &cardNoteTurnModel{requests: map[string][][]providers.Message{}, failing: true}
	f := newCardNoteFixtureWithModel(t, model)
	rec := j1WebsiteCard(t, f)
	cancelCardNote(t, f, rec)
	note := cardNoteCancelled(j1CardSite)

	answer, err := cardNoteTurn(t, f, f.root, "omnipus", rec.Owner, "go on please")
	require.NotContains(t, answer, "card note turn answered", "instrument: the first turn has no model answer")
	t.Logf("failed turn: answer %q, error %v", answer, err)
	failed := model.calls(f.root)
	require.GreaterOrEqual(t, len(failed), 2, "instrument: the tool call happened and a later request failed")
	require.True(t, cardNoteHasToolResult(failed[len(failed)-1]), "instrument: the failure is after the tool call")

	model.setFailing(false)
	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "try again")
	calls := model.calls(f.root)
	require.Len(t, calls, len(failed)+1, "the next message reaches the model once")
	got := cardNoteRequestText(calls[len(calls)-1])
	require.Equal(t, 1, strings.Count(got, note),
		"after a failed turn the ending is told again; notes: %q", cardNoteLines(got))

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "one more")
	calls = model.calls(f.root)
	require.NotContains(t, cardNoteRequestText(calls[len(calls)-1]), cardNotePrefix,
		"once a turn has answered, the ending is not repeated")
}

// The same chat number, one thing changed each time: the agent, the account,
// or no account at all. None gets the note, and none uses it up.
func TestSecretCardNote_SameChatOtherAgentAccountOrNoAccountGetsNothing(t *testing.T) {
	for _, tc := range []struct{ name, agentID, owner, refusal string }{
		{"other agent", "mia", "qa-card-note-owner", "this chat belongs to omnipus; a message naming mia cannot run in it"},
		{"other account", "omnipus", "other-account-owner", ""},
		{"no account", "omnipus", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCardNoteFixture(t)
			rec := j1WebsiteCard(t, f)
			require.Equal(t, "qa-card-note-owner", rec.Owner, "instrument: the card's account")
			cancelCardNote(t, f, rec)

			if tc.refusal != "" {
				// Another agent can't run in this chat at all: refused, no model
				// request anywhere, nothing saved, and the note is still unused.
				// Not cardNoteTurn: it saves a user entry under the named agent
				// itself, which would hide what the refusal writes.
				before := j1TranscriptSnapshot(t, f.al, f.root)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_, _, err := f.al.processMessage(ctx, bus.InboundMessage{
					Channel:        "webchat",
					ChatID:         "chat-" + f.root,
					SessionID:      f.root,
					SessionKey:     "agent:" + tc.agentID + ":session:" + f.root,
					Content:        "writing in the same chat",
					GatewayUserID:  tc.owner,
					UserInitiated:  true,
					OperatorPrompt: true,
					Provenance:     joborigin.Web,
					Sender:         bus.SenderInfo{CanonicalID: "webchat_user"},
					Metadata:       map[string]string{"agent_id": tc.agentID},
				})
				after := j1TranscriptSnapshot(t, f.al, f.root)
				require.ErrorContains(t, err, tc.refusal)
				require.Equal(t, before, after,
					"the refused message leaves the saved chat unchanged (%d entries before it; with 0, any entry after it was written by the refused message)", len(before))
				for _, entry := range after {
					require.NotEqual(t, tc.agentID, entry.AgentID, "no saved entry carries the refused agent: %+v", entry)
				}
				f.provider.mu.Lock()
				total := f.provider.total
				f.provider.mu.Unlock()
				require.Zero(t, total, "the refused message reaches no model")

				sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "the card's owner writes")
				calls := f.provider.calls(f.root)
				require.Len(t, calls, 1)
				got := cardNoteRequestText(calls[0])
				require.Equal(t, 1, strings.Count(got, cardNoteCancelled(j1CardSite)),
					"the owner still gets the note exactly once; notes: %q", cardNoteLines(got))
				return
			}

			sendCardNoteMessage(t, f, f.root, tc.agentID, tc.owner, "writing in the same chat")
			calls := f.provider.calls(f.root)
			require.Len(t, calls, 1, "the message reached the model in the card's own chat")
			entries := j1TranscriptSnapshot(t, f.al, f.root)
			require.NotEmpty(t, entries)
			require.Equal(t, tc.agentID, entries[len(entries)-1].AgentID, "instrument: the named agent answered")
			got := cardNoteRequestText(calls[0])
			require.NotContains(t, got, cardNotePrefix, "%s gets no card note; notes: %q", tc.name, cardNoteLines(got))

			sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "the card's owner writes")
			calls = f.provider.calls(f.root)
			require.Len(t, calls, 2)
			got = cardNoteRequestText(calls[1])
			require.Equal(t, 1, strings.Count(got, cardNoteCancelled(j1CardSite)),
				"the owner still gets the note exactly once; notes: %q", cardNoteLines(got))
		})
	}
}

// Saved card state that can't be read at start must not stop the chat: the
// message is answered, no note claims anything, and the fault is in the log.
func TestSecretCardNote_UnreadableSavedCardStateDoesNotStopTheChat(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, f *secretWakeAcceptanceFixture)
	}{
		{"the chat's saved card file is damaged", func(t *testing.T, f *secretWakeAcceptanceFixture) {
			path := filepath.Join(f.al.GetSessionStore().BaseDir(), f.root, "secret_requests.json")
			_, err := os.Stat(path)
			require.NoError(t, err, "instrument: the saved card file exists")
			require.NoError(t, os.WriteFile(path, []byte("{damaged"), 0o600))
		}},
		{"the card is read but the start-up check of stored secrets fails", func(t *testing.T, f *secretWakeAcceptanceFixture) {
			require.NoError(t, os.WriteFile(filepath.Join(f.home, "credentials.json"), []byte("{damaged"), 0o600))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCardNoteFixture(t)
			rec := j1WebsiteCard(t, f)
			cancelCardNote(t, f, rec)
			tc.spoil(t, f)

			logPath := filepath.Join(t.TempDir(), "gateway.log")
			level := logger.GetLevel()
			logger.SetLevel(logger.DEBUG)
			require.NoError(t, logger.EnableFileLogging(logPath))
			t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(level) })

			f, recoverErr := reopenCardNoteFixture(t, f)
			require.Error(t, recoverErr, "instrument: the start-up load of saved cards failed")

			answer, err := cardNoteTurn(t, f, f.root, "omnipus", rec.Owner, "an ordinary message")
			require.NoError(t, err, "an ordinary chat message still gets its answer")
			require.Equal(t, "secret continuation finished", answer, "the model's answer reaches the person")
			calls := f.provider.calls(f.root)
			require.Len(t, calls, 1, "the message reached the model")
			got := cardNoteRequestText(calls[0])
			require.NotContains(t, got, "Note from Omnipus", "no note claims anything; notes: %q", cardNoteLines(got))

			raw, err := os.ReadFile(logPath)
			require.NoError(t, err)
			require.Contains(t, string(raw), "Secret request storage failed", "the fault is in the log")
		})
	}
}
