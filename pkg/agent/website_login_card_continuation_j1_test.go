// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// website_login_card_continuation_j1_test.go — the conversation half of
// FR-024 (browser-agent-parity spec): what the agent's chat does while the
// website login card is open. The loop wiring exists: the save publishes
// one wake whose content is secretrequest.ResumeMessage's website variant
// (pkg/agent/secret_request_wire.go), and the loop dispatches it through
// dispatchSecretResume → processSecretResume on the card's own session.
// Both cases here drive that path on the REAL loop with the scripted
// provider of the secret-wake acceptance fixture
// (secret_wake_acceptance_fixture_test.go): the card is a real website card
// on the MAIN session, the save is a real Submit, the continuation is the
// real wake turn, the person's message is a real inbound turn.
//
// Two conversation-order checks live here, one in each case: (1) the going-on
// after the card — FR-049's
// "nothing before it changes"; (2) the person giving control back after a
// cancel. The comparator is the saved transcript compared entry by entry,
// byte for byte, prefix first. Volatile notes are request-only text
// (appendVolatileNote) and never persist, so comparing the saved
// conversation is already "compared without the temporary note" — S-049.7's
// comparator, which S-024.17 names.

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	j1CardSite     = "https://shop.example"
	j1CardUsername = "j1-card-user"
	j1CardPassword = "j1-card-secret-Vb4-would-leak"
	// The ask's purpose is a required card input; the fixture carries it so
	// the tests stop at the behaviour they own, never at the purpose check.
	j1CardPurpose = "Check the account for the person"
)

// j1TranscriptSnapshot reads the session's saved conversation. Every read
// returns fresh values, so the snapshot is a stable copy.
func j1TranscriptSnapshot(t *testing.T, al *AgentLoop, sessionID string) []session.TranscriptEntry {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sessionID)
	require.NoError(t, err)
	out := make([]session.TranscriptEntry, len(entries))
	copy(out, entries)
	return out
}

// j1RequireConversationPrefixUnchanged is the FR-049 comparator: the
// conversation only grows, and every entry published before is the same, in
// the same order, byte for byte; everything new stands after them.
func j1RequireConversationPrefixUnchanged(t *testing.T, before, after []session.TranscriptEntry, why string) {
	t.Helper()
	require.GreaterOrEqual(t, len(after), len(before), why+": the conversation only grows")
	require.True(t, reflect.DeepEqual(before, after[:len(before)]),
		why+" — FR-049: nothing before it changes; the prefix moved or was rewritten.\nbefore: %+v\nafter prefix: %+v",
		before, after[:len(before)])
}

// j1WebsiteCard raises the website login card on the main session the way
// request_secret with website does (FR-024 flow table step 2): the card
// shows website, agent and the name "Main account" (no login_label).
func j1WebsiteCard(t *testing.T, f *secretWakeAcceptanceFixture) secretrequest.Record {
	t.Helper()
	rec, err := f.al.SecretRequests().Create(context.Background(), f.root, "omnipus", "acceptance-chat", "",
		secretrequest.Input{Website: j1CardSite, Purpose: j1CardPurpose})
	require.NoError(t, err, "fixture: the website card is admitted")
	require.Len(t, rec.Recipients, 1, "the card asks for one login")
	require.Equal(t, credentials.KindWebsiteLogin, rec.Recipients[0].Kind, "the card's kind is website login")
	require.Equal(t, j1CardSite, rec.Recipients[0].Site, "the card carries the exact site")
	require.Equal(t, "Main account", rec.Recipients[0].Label, "without a label the login is \"Main account\"")
	return rec
}

// j1SubmitWebsiteCard is the person saving the card (flow table step 3's
// "The person saves"): user name and password, the two fields the website
// card asks for, and the one wake the save publishes. The wake carries the
// go-on payload — never a value (FR-041).
func j1SubmitWebsiteCard(t *testing.T, f *secretWakeAcceptanceFixture, rec secretrequest.Record) (secretrequest.Record, bus.InboundMessage) {
	t.Helper()
	username, password := "username", "password" // the website card's two field keys (pkg/secretrequest/website.go)
	values := map[string]string{username: j1CardUsername, password: j1CardPassword}
	submitted, err := f.al.SecretRequests().Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person saves the card")
	require.Equal(t, "submitted", submitted.Card.State)
	wake := f.takeWake(t, rec.Card.RequestId)
	require.NotContains(t, wake.Content, j1CardPassword, "FR-041: the wake never carries a value")
	return submitted, wake
}

// j1RunPersonTurn starts the person's turn, waits up to 10 seconds for the
// provider to have been called modelCalls times, and then waits up to 60
// seconds for the turn to return: its final writes come after the model call,
// and the steered-turn wait group does not own this direct call.
func j1RunPersonTurn(t *testing.T, f *secretWakeAcceptanceFixture, message string, modelCalls int, noCall string) {
	t.Helper()
	inbound := adr093HumanMessage(message, f.root)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	returned := make(chan struct{})
	var turnErr error
	go func() {
		defer close(returned)
		_, _, turnErr = f.al.processMessageAsPrimaryForTest(ctx, inbound)
	}()
	// A turn that overran a limit is cancelled and waited for, so that it does
	// not run on while the test removes its store and folder.
	giveUp := func(limit string) {
		t.Helper()
		cancel()
		select {
		case <-returned:
			t.Fatalf("person's turn %q: %s; the turn returned after the cancel (error: %v)", message, limit, turnErr)
		case <-time.After(10 * time.Second):
			t.Fatalf("person's turn %q: %s; the turn did not return within 10 seconds of the cancel", message, limit)
		}
	}

	callLimit := time.After(10 * time.Second)
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	early := returned
	for len(f.provider.calls(f.root)) != modelCalls {
		select {
		case <-early:
			require.NoError(t, turnErr, "the person's turn completes")
			early = nil // it returned without an error: keep waiting for the call
		case <-poll.C:
		case <-callLimit:
			giveUp(noCall + ": not within 10 seconds")
		}
	}

	select {
	case <-returned:
		require.NoError(t, turnErr, "the person's turn completes")
	case <-time.After(60 * time.Second):
		giveUp("the turn did not return within 60 seconds after its model call")
	}
}

// TestWebsiteLogin_Card_SaveContinuesOnce_LearnsOnlySaved — FR-024 flow
// table step 3: "The person saves. The agent goes on by itself, once. It
// learns only that the login is saved." And FR-024's own rule: "The agent
// goes on at the end of the same conversation; nothing before it changes
// (FR-049)."
func TestWebsiteLogin_Card_SaveContinuesOnce_LearnsOnlySaved(t *testing.T) {
	f := newSecretWakeAcceptanceFixture(t, false, false)
	rec := j1WebsiteCard(t, f)
	before := j1TranscriptSnapshot(t, f.al, f.root)

	submitted, wake := j1SubmitWebsiteCard(t, f, rec)

	// The go-on continuation is dispatched on the real loop, in the SAME
	// conversation (the card's session is the main session here).
	_, _, err := f.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the save's continuation is dispatched on the real loop")
	require.Eventually(t, func() bool { return len(f.provider.calls(f.root)) == 1 },
		10*time.Second, 50*time.Millisecond, "the go-on turn reaches the model")
	joinGoalFixtureRuns(t, f.al)
	require.Eventually(t, func() bool {
		for _, e := range j1TranscriptSnapshot(t, f.al, f.root) {
			if e.Role == "assistant" && strings.Contains(e.Content, "secret continuation finished") {
				return true
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond, "the go-on turn finished and published its reply")

	// Exactly ONE agent continuation follows the save: one model call, one
	// durable claim, and no second wake even after the resume completed.
	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1, "exactly ONE agent continuation follows the save; got %d", len(calls))
	require.Equal(t, 1, secretWakeClaimCount(t, f.al, submitted), "the wake is claimed exactly once, in the same conversation")
	f.requireNoSecretWake(t, submitted.Card.RequestId)

	// It learns only that the login is saved: the continuation names the
	// saved login — site, label, the stored references — and carries no
	// value (FR-041).
	require.Contains(t, wake.Content, "is saved", "the continuation says the login is saved")
	require.Contains(t, wake.Content, j1CardSite, "it names the site")
	require.Contains(t, wake.Content, "Main account", "it names the login")
	for _, ref := range submitted.Card.ReferenceNames {
		require.Contains(t, wake.Content, ref, "it names the stored reference so the agent can type it")
	}
	require.NotContains(t, wake.Content, j1CardUsername, "the user name is not for the chat")
	require.NotContains(t, wake.Content, j1CardPassword, "FR-041: the password never enters the chat")
	requireSecretWakePrompt(t, calls[0], submitted)

	// FR-049 conversation-order check 1: nothing before the save changes.
	j1RequireConversationPrefixUnchanged(t, before, j1TranscriptSnapshot(t, f.al, f.root),
		"the save's continuation appends, never rewrites")

	// FR-041 sweep over the whole transcript: no entry carries a value.
	raw, marshalErr := json.Marshal(j1TranscriptSnapshot(t, f.al, f.root))
	require.NoError(t, marshalErr)
	require.NotContains(t, string(raw), j1CardPassword, "no transcript entry carries the password")
	require.NotContains(t, string(raw), j1CardUsername, "no transcript entry carries the user name")

	// The saved login is listed once, with site, label and user name — the
	// password is stored, encrypted, and listed nowhere.
	all, listErr := f.store.CurrentWebsiteLogins(submitted.Recipients[0].WorkspaceID, submitted.Recipients[0].AgentID)
	require.NoError(t, listErr)
	require.Len(t, all, 1, "the saved login is listed once; got %d", len(all))
	require.Equal(t, j1CardSite, all[0].Secret.Recipient.Site, "the listing names the site")
	require.Equal(t, "Main account", all[0].Secret.Recipient.Label, "the listing names the label")
	require.Equal(t, j1CardUsername, all[0].Secret.Username, "the listing shows the user name")
	value, readErr := f.store.Get(submitted.Card.ReferenceNames[0])
	require.NoError(t, readErr)
	require.Equal(t, j1CardPassword, value, "the password is stored under its reference")
}

// TestWebsiteLogin_Card_Cancel_StoresNothingAndOneTurnOnMessage — covers
// S-024.9's loop half (the row's "the card is open | the person cancels it;
// later the person writes 'go on'"): nothing is stored, no turn starts, and
// the message starts one normal turn. FR-024 flow table, cancel row: "The
// card shows 'Cancelled — nothing was stored.', as every secure card.
// Nothing is sent to the agent; it goes on when the person writes." The
// card-state and nothing-stored halves are the pkg/secretrequest file's
// TestWebsiteLogin_Card_Cancel_StoresNothing; THIS case is the loop half.
// The card's rendered "Cancelled — nothing was stored." sentence is the
// screens pack's assert; the loop truth here is the cancelled state.
func TestWebsiteLogin_Card_Cancel_StoresNothingAndOneTurnOnMessage(t *testing.T) {
	f := newSecretWakeAcceptanceFixture(t, false, false)
	rec := j1WebsiteCard(t, f)
	before := j1TranscriptSnapshot(t, f.al, f.root)

	// The person cancels the card: a submit carrying the cancel flag and no
	// values (the chat's stop is a different path and marks the card
	// stopped, not cancelled).
	cancel := gen.SecretSubmitRequestCancel(true)
	_, err := f.al.SecretRequests().Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
	require.NoError(t, err, "the person cancels the card")
	// The listing is per card owner — the account the ask was bound to at
	// raise time — so the cancelled card is looked up under its own owner.
	states := f.al.SecretRequests().Snapshot(rec.Owner, f.root)
	require.Len(t, states, 1, "the cancelled card stays on the session")
	require.Equal(t, "cancelled", states[0].State, "the card's state is cancelled")

	// The agent received NOTHING at cancel time: no wake, no claim, no turn,
	// no new transcript entry, no stored login.
	f.requireNoSecretWake(t, rec.Card.RequestId)
	require.Equal(t, 0, secretWakeClaimCount(t, f.al, rec), "no continuation at cancel time")
	require.Empty(t, f.provider.calls(f.root), "no turn at cancel time")
	j1RequireConversationPrefixUnchanged(t, before, j1TranscriptSnapshot(t, f.al, f.root),
		"the cancel sends nothing to the agent")
	all, listErr := f.store.CurrentWebsiteLogins(rec.Recipients[0].WorkspaceID, rec.Recipients[0].AgentID)
	require.NoError(t, listErr)
	require.Empty(t, all, "the cancelled card stored no login")

	// The person writes "go on": exactly ONE normal turn starts.
	j1RunPersonTurn(t, f, "go on", 1, "the person's message starts one normal turn")
	require.Eventually(t, func() bool { return len(f.provider.calls(f.root)) == 1 },
		10*time.Second, 50*time.Millisecond, "the person's message starts one normal turn")
	joinGoalFixtureRuns(t, f.al)

	calls := f.provider.calls(f.root)
	require.Len(t, calls, 1, "exactly one turn follows the person's message; got %d", len(calls))
	require.Equal(t, 0, secretWakeClaimCount(t, f.al, rec), "the person's turn is a normal turn, not a secret continuation")
	raw, marshalErr := json.Marshal(calls[0])
	require.NoError(t, marshalErr)
	require.NotContains(t, string(raw), "Secret request "+rec.Card.RequestId+" was submitted.",
		"the person's turn carries no resume injection: the abandoned card is closed")
	f.requireNoSecretWake(t, rec.Card.RequestId)

	// FR-049 conversation-order check 2: every message published before the
	// cancel is unchanged; the person's turn stands after them.
	j1RequireConversationPrefixUnchanged(t, before, j1TranscriptSnapshot(t, f.al, f.root),
		"the person's turn appends after everything published before the cancel")

	// FR-041: the abandoned card's values enter nothing (they were never
	// typed; the pin fails the day a cancel ever stores or echoes them).
	rawEntries, marshalErr := json.Marshal(j1TranscriptSnapshot(t, f.al, f.root))
	require.NoError(t, marshalErr)
	require.NotContains(t, string(rawEntries), j1CardPassword, "the abandoned card's values enter nothing")
}

// TestWebsiteLogin_Card_ConversationOrder_S049Comparator — S-024.17: "the
// card is open | the person saves it; the agent goes on and signs in | All
// messages of the saved conversation from before are the same, in the same
// order; everything new stands after them. Compared as in S-049.7." The
// comparator is the saved transcript, entry by entry, byte for byte — the
// temporary note never persists (it is request-only text), so the saved
// conversation is already compared without it. The sign-in itself is the
// browser half (S-024.3's fill path; hands-on rows); this case owns the
// conversation order across two growth events: the save's continuation and
// a later person's turn.
func TestWebsiteLogin_Card_ConversationOrder_S049Comparator(t *testing.T) {
	f := newSecretWakeAcceptanceFixture(t, false, false)

	// A real conversation grows first: the person writes, the agent answers.
	j1RunPersonTurn(t, f, "please prepare the shop sign-in", 1, "the first person turn runs")
	require.Eventually(t, func() bool { return len(f.provider.calls(f.root)) == 1 },
		10*time.Second, 50*time.Millisecond, "the first person turn runs")
	joinGoalFixtureRuns(t, f.al)

	// The card appears in the chat (step 2), then the person saves (step 3).
	rec := j1WebsiteCard(t, f)
	before := j1TranscriptSnapshot(t, f.al, f.root)
	submitted, wake := j1SubmitWebsiteCard(t, f, rec)

	_, _, err := f.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the save's continuation is dispatched")
	require.Eventually(t, func() bool { return len(f.provider.calls(f.root)) == 2 },
		10*time.Second, 50*time.Millisecond, "the go-on turn runs after the save")
	joinGoalFixtureRuns(t, f.al)
	require.Eventually(t, func() bool {
		for _, e := range j1TranscriptSnapshot(t, f.al, f.root) {
			if e.Role == "assistant" && strings.Contains(e.Content, "secret continuation finished") {
				return true
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond, "the go-on turn published its reply")

	// The comparator, at the save: every earlier entry is the same, in the
	// same order; everything new stands after them.
	after := j1TranscriptSnapshot(t, f.al, f.root)
	j1RequireConversationPrefixUnchanged(t, before, after, "after the save")

	// The new entries' order: the durable resume claim stands after the
	// prefix, and the continuation's reply stands after the claim.
	claimAt := -1
	for i, e := range after {
		if e.ID == "secret-resume-"+submitted.Card.RequestId {
			claimAt = i
			break
		}
	}
	require.Greater(t, claimAt, -1, "the resume claim is in the conversation")
	require.GreaterOrEqual(t, claimAt, len(before), "the claim stands after everything published before the save")
	repliesAfterClaim := 0
	for i, e := range after {
		if i > claimAt && e.Role == "assistant" && strings.Contains(e.Content, "secret continuation finished") {
			repliesAfterClaim++
		}
	}
	require.GreaterOrEqual(t, repliesAfterClaim, 1, "the continuation's reply stands after the claim")

	// The person writes again: the comparator still holds, now at a prefix
	// that includes the continuation.
	j1RunPersonTurn(t, f, "and now sign in", 3, "the second person turn runs")
	require.Eventually(t, func() bool { return len(f.provider.calls(f.root)) == 3 },
		10*time.Second, 50*time.Millisecond, "the second person turn runs")
	joinGoalFixtureRuns(t, f.al)
	j1RequireConversationPrefixUnchanged(t, after, j1TranscriptSnapshot(t, f.al, f.root),
		"after the second person turn")
}
