// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// secret_card_note_test.go — the note Omnipus puts behind a person's message
// about a login card (request_secret). The note is Omnipus' own request-only
// note in the volatile tail where the clock stands today: it tells the model
// that a card was cancelled (once), or that one is still open, never lives in
// the person's message, a tool result, the saved transcript or a chat frame,
// and never reaches another chat, another agent or another account.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

const (
	cardNoteSecondSite  = "https://bank.example"
	cardNotePurposeMark = "card-note-purpose-marker-73bd"
	cardNoteLabelMark   = "card-note-login-label-marker"
	cardNotePrefix      = "Note from Omnipus: the login card for"
)

func cardNoteCancelled(site string) string {
	return "Note from Omnipus: the login card for " + site + " was cancelled by the person. Nothing was stored."
}

func cardNoteStillOpen(site string) string {
	return "Note from Omnipus: the login card for " + site + " is still open."
}

func cardNoteRequestText(messages []providers.Message) string {
	var b strings.Builder
	for _, m := range messages {
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	return b.String()
}

// cardNoteLines returns the trimmed lines of text that carry a card note, so
// failure messages show the note itself instead of the whole prompt.
func cardNoteLines(text string) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "Note from Omnipus") {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return strings.Join(lines, " | ")
}

// newCardNoteFixture builds the secret-wake acceptance fixture with a second
// chat agent (mia) registered, so isolation tests can address another agent's
// chat, and with the real web chat message fields left to the sending helper.
func newCardNoteFixture(t *testing.T) *secretWakeAcceptanceFixture {
	t.Helper()
	return newCardNoteFixtureWithModel(t, nil)
}

// newCardNoteFixtureWithModel is the same fixture with the test's own model at
// the model edge; nil keeps the recording fake.
func newCardNoteFixtureWithModel(t *testing.T, model providers.LLMProvider) *secretWakeAcceptanceFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OMNIPUS_HOME", home)
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)))
	t.Cleanup(store.Close)
	provider := &secretWakeAcceptanceProvider{
		requests: make(map[string][][]providers.Message),
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	cfg := &config.Config{Agents: config.AgentsConfig{
		Defaults: config.AgentDefaults{Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096, MaxToolIterations: 4},
		List: []config.AgentConfig{
			{ID: "omnipus", Name: "Omnipus", Type: config.AgentTypeCore},
			{ID: "mia", Name: "Mia", Type: config.AgentTypeCustom},
		},
	}}
	cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
	cfg.Sandbox.ToolPolicies["request_secret"] = "allow"
	cfg.Sandbox.ToolPolicies["message_parent"] = "allow"
	cfg.Sandbox.ToolVisibility = freshInstallLevels(map[string]string{"request_secret": config.VisibilityFull})
	cfg.Performance.MaxParallelAgents = 1
	if model == nil {
		model = provider
	}
	al := mustNewAgentLoop(t, cfg, msgBus, model)
	t.Cleanup(al.Close)
	t.Cleanup(provider.open)
	installTestSessionLauncher(t, al)
	wireSteerCompletionDeps(t, al)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})
	main, err := al.GetSessionStore().GetOrCreateMainSession(testHarnessWorkspaceMembershipID, "omnipus")
	require.NoError(t, err)
	owner := "qa-card-note-owner"
	require.NoError(t, al.GetSessionStore().SetMeta(main.ID, session.MetaPatch{Owner: &owner}))
	return &secretWakeAcceptanceFixture{al: al, bus: msgBus, store: store, provider: provider, home: home, root: main.ID}
}

// restartCardNoteFixture is a restarted gateway on the same data folder: the
// old loop is closed and a new one opens the same home and runs the same boot
// recovery of saved cards.
func restartCardNoteFixture(t *testing.T, f *secretWakeAcceptanceFixture) *secretWakeAcceptanceFixture {
	t.Helper()
	restarted, recoverErr := reopenCardNoteFixture(t, f)
	require.NoError(t, recoverErr)
	require.NoError(t, restarted.al.SecretRequests().RetryResumes())
	return restarted
}

// reopenCardNoteFixture restarts the loop and returns what the boot recovery
// of saved cards said, for rows where that recovery fails.
func reopenCardNoteFixture(t *testing.T, f *secretWakeAcceptanceFixture) (*secretWakeAcceptanceFixture, error) {
	t.Helper()
	cfg, home, store := f.al.GetConfig(), f.home, f.store
	f.al.Close()
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	provider := &secretWakeAcceptanceProvider{
		requests: make(map[string][][]providers.Message),
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(al.Close)
	t.Cleanup(provider.open)
	installTestSessionLauncher(t, al)
	wireSteerCompletionDeps(t, al)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})
	reg := al.SecretRequests()
	require.NotNil(t, reg)
	recoverErr := reg.Recover()
	return &secretWakeAcceptanceFixture{al: al, bus: msgBus, store: store, provider: provider, home: home, root: f.root}, recoverErr
}

// sendCardNoteMessage sends a person's web chat message into one session the
// way the gateway does: the user entry is on the transcript, the message
// carries the signed-in account, and one ordinary turn runs.
func sendCardNoteMessage(t *testing.T, f *secretWakeAcceptanceFixture, sessionID, agentID, owner, content string) {
	t.Helper()
	_, err := cardNoteTurn(t, f, sessionID, agentID, owner, content)
	require.NoError(t, err)
}

// cardNoteTurn is sendCardNoteMessage that hands back the turn's answer and
// error, for rows whose turn is meant to fail.
func cardNoteTurn(t *testing.T, f *secretWakeAcceptanceFixture, sessionID, agentID, owner, content string) (string, error) {
	t.Helper()
	require.NoError(t, f.al.GetSessionStore().AppendTranscript(sessionID, session.TranscriptEntry{
		ID:        fmt.Sprintf("card-note-user-%d", time.Now().UnixNano()),
		Role:      "user",
		AgentID:   agentID,
		Content:   content,
		Timestamp: time.Now().UTC(),
	}))
	msg := bus.InboundMessage{
		Channel:        "webchat",
		ChatID:         "chat-" + sessionID,
		SessionID:      sessionID,
		SessionKey:     "agent:" + agentID + ":session:" + sessionID,
		Content:        content,
		GatewayUserID:  owner,
		UserInitiated:  true,
		OperatorPrompt: true,
		Provenance:     joborigin.Web,
		Sender:         bus.SenderInfo{CanonicalID: "webchat_user"},
		Metadata:       map[string]string{"agent_id": agentID},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	answer, _, err := f.al.processMessage(ctx, msg)
	return answer, err
}

func cardNoteChatSession(t *testing.T, f *secretWakeAcceptanceFixture, agentID, owner string) string {
	t.Helper()
	meta, err := f.al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{Owner: &owner, WorkspaceID: &ws}))
	return meta.ID
}

func cardNoteCard(t *testing.T, f *secretWakeAcceptanceFixture, website, purpose, label string) secretrequest.Record {
	t.Helper()
	rec, err := f.al.SecretRequests().Create(context.Background(), f.root, "omnipus", "acceptance-chat", "",
		secretrequest.Input{Website: website, Purpose: purpose, LoginLabel: label})
	require.NoError(t, err)
	require.Equal(t, "pending", rec.Card.State)
	return rec
}

func cancelCardNote(t *testing.T, f *secretWakeAcceptanceFixture, rec secretrequest.Record) {
	t.Helper()
	cancel := gen.SecretSubmitRequestCancel(true)
	_, err := f.al.SecretRequests().Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
	require.NoError(t, err)
}

// A cancelled card is told to the model on the person's next message in the
// same chat, with the exact note and the card's website.
func TestSecretCardNote_CancelledCardIsToldOnTheNextMessage(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)
	cancelCardNote(t, f, rec)

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "go on please")
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1, "the person's message starts one turn")
	got := cardNoteRequestText(calls[0])
	note := cardNoteCancelled(j1CardSite)
	require.Equal(t, 1, strings.Count(got, note),
		"the model request carries one cancelled-card note; notes: %q", cardNoteLines(got))
	require.NotContains(t, got, cardNoteStillOpen(j1CardSite), "a cancelled card is not called open")
}

// A card still open when the person writes is told as still open.
func TestSecretCardNote_StillOpenCardIsToldOnTheNextMessage(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "what about the login?")
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1, "the person's message starts one turn")
	got := cardNoteRequestText(calls[0])
	note := cardNoteStillOpen(j1CardSite)
	require.Equal(t, 1, strings.Count(got, note),
		"the model request carries one still-open note; notes: %q", cardNoteLines(got))
	require.NotContains(t, got, cardNoteCancelled(j1CardSite), "an open card is not called cancelled")
}

// The note is Omnipus' own note behind the conversation, in the volatile tail
// where the clock stands today: not in the person's message, not in a tool
// result, not in the saved transcript and not in a chat frame to the browser.
func TestSecretCardNote_LivesInVolatileTailOnly(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)
	cancelCardNote(t, f, rec)

	collector, cleanup := newEventCollector(t, f.al)
	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "just my words")
	cleanup()

	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1)
	messages := calls[0]
	require.NotEmpty(t, messages)
	note := cardNoteCancelled(j1CardSite)
	total := strings.Count(cardNoteRequestText(messages), note)
	require.Equal(t, 1, total,
		"the request carries the cancelled-card note exactly once before checking where it stands; notes: %q", cardNoteLines(cardNoteRequestText(messages)))
	last := messages[len(messages)-1]
	require.True(t, last.Volatile, "the request's notes stand behind the conversation in the volatile tail")
	var volatileText strings.Builder
	for _, m := range messages {
		if m.Volatile {
			volatileText.WriteString(m.Content)
			volatileText.WriteString("\n")
		}
	}
	require.Contains(t, volatileText.String(), "## Current Time", "the volatile tail is where the clock note stands today")

	inTail := strings.Count(volatileText.String(), note)
	require.Equal(t, inTail, total,
		"any card note stands only in the volatile tail, not in the message, a tool result or the system prompt; notes: %q", cardNoteLines(cardNoteRequestText(messages)))

	personFound := false
	for _, m := range messages {
		if m.Volatile {
			continue
		}
		require.NotContains(t, m.Content, cardNotePrefix,
			"Omnipus' card note is not inside a message, system prompt or tool result")
		if m.Role == "user" && m.Content == "just my words" {
			personFound = true
		}
	}
	require.True(t, personFound, "instrument: the person's message stands unchanged in the request")
	for _, m := range messages {
		if m.Role == "tool" {
			require.NotContains(t, m.Content, note, "the note is not inside any tool result")
		}
	}

	entries := j1TranscriptSnapshot(t, f.al, f.root)
	raw, err := json.Marshal(entries)
	require.NoError(t, err)
	require.NotContains(t, string(raw), cardNotePrefix, "the note is not in the saved transcript")

	frames, err := json.Marshal(collector.events)
	require.NoError(t, err)
	require.NotContains(t, string(frames), cardNotePrefix, "the note is not in any chat frame sent to the browser")
	require.NotContains(t, fmt.Sprintf("%+v", collector.events), cardNotePrefix,
		"the note is not in any chat frame sent to the browser, including internal replay frames")
}

// An ending is told once: the message after the note no longer carries it.
func TestSecretCardNote_EndingIsToldOnce(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)
	cancelCardNote(t, f, rec)
	note := cardNoteCancelled(j1CardSite)

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "first message")
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1)
	require.Equal(t, 1, strings.Count(cardNoteRequestText(calls[0]), note),
		"the first message carries the note once; notes: %q", cardNoteLines(cardNoteRequestText(calls[0])))

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "second message")
	calls = f.provider.calls(f.root)
	require.Len(t, calls, 2, "the second message starts its own turn")
	second := cardNoteRequestText(calls[1])
	require.NotContains(t, second, note, "the next message does not carry the ending again")
	require.NotContains(t, second, cardNotePrefix, "no card note on the next message")
}

// A submitted card gives no card-state note; the agent hears of the submission
// as today, exactly once.
func TestSecretCardNote_SubmittedCardGivesNoNoteAndHearsSaveOnce(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)
	submitted, wake := j1SubmitWebsiteCard(t, f, rec)
	require.NotContains(t, wake.Content, cardNotePrefix, "the save's continuation carries no card-state note")

	_, _, err := f.al.processMessage(context.Background(), wake)
	require.NoError(t, err)
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1, "the continuation turn reaches the model")
	got := cardNoteRequestText(calls[0])
	require.Equal(t, 1, strings.Count(got, "Secret request "+submitted.Card.RequestId+" was submitted."),
		"the agent hears of the submission exactly once, as today")
	require.NotContains(t, got, cardNotePrefix, "a submitted card gives no card-state note")

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "what next?")
	calls = f.provider.calls(f.root)
	require.Len(t, calls, 2)
	require.NotContains(t, cardNoteRequestText(calls[1]), cardNotePrefix,
		"a later message carries no card-state note for a submitted card")

	// Counterpart: the same chat does carry the exact note after a card that
	// was cancelled, so the silence above is about the submitted card.
	second := cardNoteCard(t, f, cardNoteSecondSite, j1CardPurpose, "")
	cancelCardNote(t, f, second)
	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "after the second card")
	calls = f.provider.calls(f.root)
	require.Len(t, calls, 3)
	got = cardNoteRequestText(calls[2])
	require.Equal(t, 1, strings.Count(got, cardNoteCancelled(cardNoteSecondSite)),
		"a cancelled card in the same chat is told exactly once; notes: %q", cardNoteLines(got))
	require.NotContains(t, got, cardNoteCancelled(j1CardSite), "the submitted card is still not called cancelled")
}

// A cancel alone starts no turn.
func TestSecretCardNote_CancelAloneStartsNoTurn(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)
	before := j1TranscriptSnapshot(t, f.al, f.root)
	cancelCardNote(t, f, rec)

	states := f.al.SecretRequests().Snapshot(rec.Owner, f.root)
	require.Len(t, states, 1)
	require.Equal(t, "cancelled", states[0].State)
	f.requireNoSecretWake(t, rec.Card.RequestId)
	require.Never(t, func() bool { return len(f.provider.calls(f.root)) > 0 },
		300*time.Millisecond, 25*time.Millisecond, "a cancel alone starts no turn")
	require.Equal(t, before, j1TranscriptSnapshot(t, f.al, f.root), "a cancel alone adds no transcript entry")

	// Counterpart: a person's message in the card's own chat carries the exact
	// note once, so the no-turn check above is about the cancel alone.
	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "after the cancel")
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1, "the person's message starts one turn")
	got := cardNoteRequestText(calls[0])
	require.Equal(t, 1, strings.Count(got, cardNoteCancelled(j1CardSite)),
		"the next message carries the cancelled-card note exactly once; notes: %q", cardNoteLines(got))
}

// After a gateway restart an ending not yet told is still told; an ending
// already told is not told again after another restart.
func TestSecretCardNote_EndingSurvivesRestartAndIsNotToldTwice(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)
	cancelCardNote(t, f, rec)
	note := cardNoteCancelled(j1CardSite)

	f = restartCardNoteFixture(t, f)
	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "after restart")
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1)
	require.Equal(t, 1, strings.Count(cardNoteRequestText(calls[0]), note),
		"an ending not yet told is still told after a restart; notes: %q", cardNoteLines(cardNoteRequestText(calls[0])))

	f = restartCardNoteFixture(t, f)
	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "after the second restart")
	calls = f.provider.calls(f.root)
	require.Len(t, calls, 1)
	require.NotContains(t, cardNoteRequestText(calls[0]), cardNotePrefix,
		"an ending already told is not told again after a restart")
}

// Another chat, another agent and another account get nothing.
func TestSecretCardNote_OtherChatAgentAndAccountGetNothing(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := j1WebsiteCard(t, f)
	cancelCardNote(t, f, rec)

	otherChat := cardNoteChatSession(t, f, "omnipus", rec.Owner)
	sendCardNoteMessage(t, f, otherChat, "omnipus", rec.Owner, "writing in another chat")
	otherAgent := cardNoteChatSession(t, f, "mia", rec.Owner)
	sendCardNoteMessage(t, f, otherAgent, "mia", rec.Owner, "writing to another agent")
	otherAccount := cardNoteChatSession(t, f, "omnipus", "other-account-owner")
	sendCardNoteMessage(t, f, otherAccount, "omnipus", "other-account-owner", "writing from another account")

	for name, sid := range map[string]string{
		"another chat":    otherChat,
		"another agent":   otherAgent,
		"another account": otherAccount,
	} {
		calls := f.provider.calls(sid)
		require.Len(t, calls, 1, "%s: the message reached the model", name)
		got := cardNoteRequestText(calls[0])
		require.NotContains(t, got, cardNotePrefix, "%s gets no card note; notes: %q", name, cardNoteLines(got))
		require.NotContains(t, got, cardNoteCancelled(j1CardSite), "%s gets no cancelled-card note", name)
	}

	// The card's own chat still gets the note exactly once after the three
	// messages above, so the other chats did not use it up.
	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "writing in the card's own chat")
	ownCalls := f.provider.calls(f.root)
	require.Len(t, ownCalls, 1, "a message in the card's own chat reaches the model")
	ownGot := cardNoteRequestText(ownCalls[0])
	require.Equal(t, 1, strings.Count(ownGot, cardNoteCancelled(j1CardSite)),
		"the card's own chat carries the cancelled-card note exactly once; notes: %q", cardNoteLines(ownGot))
}

// Two cards at once, one cancelled and one open: the request carries both
// facts, each with its own website.
func TestSecretCardNote_CancelledAndOpenCardsBothToldWithOwnWebsite(t *testing.T) {
	f := newCardNoteFixture(t)
	cancelled := j1WebsiteCard(t, f)
	cancelCardNote(t, f, cancelled)
	open := cardNoteCard(t, f, cardNoteSecondSite, j1CardPurpose, "")
	require.Equal(t, "pending", open.Card.State)

	sendCardNoteMessage(t, f, f.root, "omnipus", open.Owner, "check both cards")
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1)
	got := cardNoteRequestText(calls[0])
	require.Equal(t, 1, strings.Count(got, cardNoteCancelled(j1CardSite)),
		"the cancelled card's fact with its own website; notes: %q", cardNoteLines(got))
	require.Equal(t, 1, strings.Count(got, cardNoteStillOpen(cardNoteSecondSite)),
		"the open card's fact with its own website; notes: %q", cardNoteLines(got))
	require.NotContains(t, got, cardNoteCancelled(cardNoteSecondSite), "websites are not swapped")
	require.NotContains(t, got, cardNoteStillOpen(j1CardSite), "websites are not swapped")
}

// The note carries no purpose text, login label, user name, password or typed
// text: only the website and the fact.
func TestSecretCardNote_NoteCarriesNoPurposeOrCardText(t *testing.T) {
	f := newCardNoteFixture(t)
	rec := cardNoteCard(t, f, j1CardSite, cardNotePurposeMark, cardNoteLabelMark)
	cancelCardNote(t, f, rec)

	sendCardNoteMessage(t, f, f.root, "omnipus", rec.Owner, "card-note-person-typed-text")
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1)
	got := cardNoteRequestText(calls[0])
	expected := cardNoteCancelled(j1CardSite)
	require.Equal(t, 1, strings.Count(got, expected),
		"the request carries the cancelled-card note exactly once; notes: %q", cardNoteLines(got))
	for _, line := range strings.Split(got, "\n") {
		if !strings.Contains(line, "Note from Omnipus") {
			continue
		}
		require.Equal(t, expected, strings.TrimSpace(line),
			"a card note carries only the website and the fact")
	}
	require.Equal(t, strings.Count(got, cardNotePrefix), strings.Count(got, expected),
		"no card note carries extra text beside its exact sentence")
	require.NotContains(t, got, cardNotePurposeMark, "the card's purpose text is not in the note or the request")
	require.NotContains(t, got, cardNoteLabelMark, "the card's login label is not in the note")

	raw, err := json.Marshal(j1TranscriptSnapshot(t, f.al, f.root))
	require.NoError(t, err)
	require.NotContains(t, string(raw), cardNotePurposeMark, "the purpose is not in the saved transcript")
	require.NotContains(t, string(raw), cardNoteLabelMark, "the label is not in the saved transcript")
}
