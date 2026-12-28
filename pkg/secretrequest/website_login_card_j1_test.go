// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

// website_login_card_j1_test.go — the card half of FR-024 (browser-agent-
// parity spec), now real against the website form (pkg/secretrequest/website.go:
// Input.Website + Input.LoginLabel,
// resolveWebsite, cardValues, websiteEntry):
//
//   - TestWebsiteLogin_Card_RequestSecretWithWebsiteAndLoginLabel — the card
//     asks for one website, one agent, one workspace; the site is stored as
//     scheme+host+port (the exact-match storage form); without a label the
//     login is "Main account"; the person's card carries the user name
//     (plain) and the password fields; two agents asking for the same site
//     get their OWN logins.
//   - TestWebsiteLogin_Card_ValueLimitsAtSave — label 1–40, user name 1–200,
//     password 4–16384 bytes without NUL, each refusal value-free (FR-041).
//   - TestWebsiteLogin_Card_Cancel_StoresNothing — the registry's Stop on a
//     pending website card leaves the store without a login (regression PIN:
//     S-024.9's backend half; the loop-level "one normal turn" half stays in
//     the pkg/agent file, blocked).
//   - TestWebsiteLogin_Card_UsernameVisibleOnListings — the user name is
//     stored beside the password and the listing carries it, so agents can
//     choose; never the password itself (FR-041).
//
// Expected values come from the spec (FR-024 field table, storage table,
// match paragraph and flow table), never from these functions.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	j2CardSite     = "https://shop.example"
	j2CardPassword = "j2-card-password-Hr6s-would-leak"
	j2CardUsername = "mia@example.com"
	// The ask's purpose is a required card input; every card in this file
	// carries it so a test stops at the behaviour it owns, never at the
	// purpose check.
	j2CardPurpose = "Order status and returns in the shop account"
)

// j2CardEnv is the listing env plus the store and a registry wired to both —
// the card flow's real admission, submit and stop paths.
type j2CardEnv struct {
	env      j1ListingEnv
	store    *credentials.Store
	sessions *session.UnifiedStore
	registry *Registry
}

func j2CardNewEnv(t *testing.T) j2CardEnv {
	t.Helper()
	cardEnv := j2CardEnv{env: j1ListingNewEnv(t), store: j1ListingStore(t)}
	// The card's save reads the workspace record under the install home,
	// and the ask's registry resolves its home the same way, so the tests
	// run against this env's home.
	t.Setenv("OMNIPUS_HOME", cardEnv.env.home)
	sessions, err := session.NewUnifiedStore(filepath.Join(cardEnv.env.home, "sessions"))
	require.NoError(t, err, "fixture: the session store exists")
	t.Cleanup(func() { require.NoError(t, sessions.Close()) })
	cardEnv.sessions = sessions
	cardEnv.registry = NewRegistry(Options{
		Sessions:            sessions,
		Config:              func() *config.Config { return cardEnv.env.cfg },
		Credentials:         func() (*credentials.Store, error) { return cardEnv.store, nil },
		RecoveryCredentials: func() (*credentials.Store, error) { return cardEnv.store, nil },
		// The save's own truths — the card, the stored values, the store —
		// are this file's subject; the continuation's delivery is the wake
		// tests' subject. This dispatcher accepts the delivery so a save
		// here is not reported as saved-but-unconfirmed.
		Resume: func(Record) error { return nil },
	})
	return cardEnv
}

// j2CardSession creates the root chat session a card runs in and returns its
// id. The registry reads the session's meta before it admits a card
// (registry.go::Create), so a card without its session is refused with
// "secret request session is unavailable" — the session comes first. The
// session carries the asking agent's workspace (a website login belongs to
// one agent in one workspace; without it the card is refused with "this chat
// has no workspace").
func (e j2CardEnv) j2CardSession(t *testing.T, agentID string) string {
	t.Helper()
	meta, err := e.sessions.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err, "fixture: the card's session is created")
	owner := agentID
	workspace := j1ListingWsID
	patch := session.MetaPatch{Owner: &owner, WorkspaceID: &workspace}
	require.NoError(t, e.sessions.SetMeta(meta.ID, patch), "fixture: the session carries owner and workspace")
	return meta.ID
}

// j2CardSubmit submits user name and password for a pending website card.
func (e j2CardEnv) j2CardSubmit(t *testing.T, rec Record) Record {
	t.Helper()
	values := map[string]string{"username": j2CardUsername, "password": j2CardPassword}
	got, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "submit step failed")
	return got
}

// TestWebsiteLogin_Card_RequestSecretWithWebsiteAndLoginLabel — FR-024 flow
// table steps 1–2 and the match paragraph's storage form.
func TestWebsiteLogin_Card_RequestSecretWithWebsiteAndLoginLabel(t *testing.T) {
	e := j2CardNewEnv(t)

	// The agent asks from Mia's chat in the Sales workspace; path and query
	// of the asked website are dropped at the store. The ask rides a real
	// session of the asking agent: the registry reads the session's meta
	// before it admits a card, so a card without its session is refused
	// before the behaviour under test.
	rec, err := e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-card", "test",
		Input{Website: j2CardSite + "/checkout?x=1", Purpose: j2CardPurpose})
	require.NoError(t, err, "Create must admit the website form")
	require.Len(t, rec.Recipients, 1, "exactly one recipient")
	to := rec.Recipients[0]
	require.Equal(t, credentials.KindWebsiteLogin, to.Kind)
	require.Equal(t, j2CardSite, to.Site, "the site is stored as scheme, host and port — path and query dropped")
	require.Equal(t, j1ListingWsID, to.WorkspaceID, "the login belongs to the asking agent's workspace")
	require.Equal(t, j1ListingAgentID, to.AgentID, "the login belongs to the agent that asked")
	require.Equal(t, "Main account", to.Label, "without a login_label the login is \"Main account\"")

	// The card asks the person for the user name (plain) and the password.
	require.Len(t, rec.Card.Fields, 2, "user name and password are the card's fields")
	require.Equal(t, "username", rec.Card.Fields[0].Key)
	require.NotNil(t, rec.Card.Fields[0].Plain, "the user name is plain text, not masked")
	require.Equal(t, "password", rec.Card.Fields[1].Key)

	// A login_label names the login.
	named, err := e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-card-b", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose, LoginLabel: "Work account"})
	require.NoError(t, err)
	require.Equal(t, "Work account", named.Recipients[0].Label)

	// A website that is no website is refused, value-free.
	_, err = e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-card-c", "test",
		Input{Website: "not a website", Purpose: j2CardPurpose})
	require.ErrorContains(t, err, "not the address of a website")

	// The workspace or agent on the input is refused: the login belongs to
	// the agent that asks, in the workspace of its chat.
	_, err = e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-card-d", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose, WorkspaceID: "other-ws"})
	require.ErrorContains(t, err, "belongs to the agent that asks")

	// Submit stores the login for exactly the asked site, with the user name
	// beside the password (plain, not a secret).
	got := e.j2CardSubmit(t, rec)
	require.NotEmpty(t, got.Card.ReferenceNames, "the submit names the stored reference")
	rows := e.env.rows(t, e.store)
	require.Len(t, rows, 1, "the login is listed once")
	require.NotNil(t, rows[0].Site)
	require.Equal(t, j2CardSite, *rows[0].Site)

	// A second agent asking for the same site gets its OWN login — one per
	// site, label, agent and workspace.
	otherHome := j1ListingNewEnv(t)
	// The ask resolves the acting agent's display name from its home's
	// roster, so the second agent is registered in its own env's roster.
	otherHome.cfg.Agents.List = append(otherHome.cfg.Agents.List,
		config.AgentConfig{ID: "other-agent", Name: "Other Agent", Type: config.AgentTypeCustom})
	otherStore := j1ListingStore(t)
	otherSessions, sessErr := session.NewUnifiedStore(filepath.Join(otherHome.home, "sessions"))
	require.NoError(t, sessErr)
	t.Cleanup(func() { require.NoError(t, otherSessions.Close()) })
	// The second agent asks on a real session of its own in its own home.
	otherMeta, otherSessErr := otherSessions.NewSession(session.SessionTypeChat, "webchat", "other-agent")
	require.NoError(t, otherSessErr, "fixture: the second agent's card session exists")
	otherOwner := "other-agent"
	otherWs := j1ListingWsID
	require.NoError(t, otherSessions.SetMeta(otherMeta.ID, session.MetaPatch{Owner: &otherOwner, WorkspaceID: &otherWs}),
		"fixture: the second agent's session carries owner and workspace")
	otherRegistry := NewRegistry(Options{
		Sessions:            otherSessions,
		Config:              func() *config.Config { return otherHome.cfg },
		Credentials:         func() (*credentials.Store, error) { return otherStore, nil },
		RecoveryCredentials: func() (*credentials.Store, error) { return otherStore, nil },
		// The save's continuation delivery is accepted here as in the first
		// registry, so the second agent's save is not reported as an error
		// after it has stored the login (the wake tests carry the delivery's
		// own behaviour).
		Resume: func(Record) error { return nil },
	})
	otherRec, err := otherRegistry.Create(context.Background(), otherMeta.ID, "other-agent", "chat-j2-other", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose})
	require.NoError(t, err)
	otherValues := map[string]string{"username": "other@example.com", "password": j2CardPassword}
	_, err = otherRegistry.Submit(otherRec.Card.RequestId, otherRec.Owner, gen.SecretSubmitRequest{Values: &otherValues})
	require.NoError(t, err)
	otherRefs := websiteLoginReferences(t, otherStore)
	require.Len(t, otherRefs, 1)
	require.NotEqual(t, got.Card.ReferenceNames[0], otherRefs[0],
		"a second agent's login for the same site is its own reference, never shared")
}

// TestWebsiteLogin_Card_ValueLimitsAtSave — storage table: label 1–40, user
// name 1–200, password 4–16384 bytes. The card submit is the enforcement
// point; every refusal names the field and never echoes the value (FR-041).
func TestWebsiteLogin_Card_ValueLimitsAtSave(t *testing.T) {
	e := j2CardNewEnv(t)
	rec, err := e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-limits", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose})
	require.NoError(t, err, "fixture: the card is admitted")

	// Label boundaries live at admission: 1 and 40 accepted, 41 refused.
	for _, label := range []string{"W", strings.Repeat("w", 40)} {
		_, labelErr := e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-"+label, "test",
			Input{Website: j2CardSite, Purpose: j2CardPurpose, LoginLabel: label})
		require.NoError(t, labelErr, "label of %d characters is admitted", len([]rune(label)))
	}
	_, err = e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-limits-41", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose, LoginLabel: strings.Repeat("w", 41)})
	require.ErrorContains(t, err, "login_label must be 1 to 40 characters on one line")

	// User name and password boundaries live at the submit: the card's
	// cardValues turns the submitted fields into store values.
	submit := func(username, password string) error {
		fields := []gen.SecretRequestField{
			{Key: "username", Label: "User name", Plain: new(bool)},
			{Key: "password", Label: "Password"},
		}
		probe := Record{Card: gen.SessionStateSecretRequest{Fields: fields}, Recipients: rec.Recipients}
		values, valuesErr := cardValues(probe, map[string]string{"username": username, "password": password})
		if valuesErr == nil {
			require.Len(t, values, 1, "the accepted submit carries one value")
		}
		return valuesErr
	}
	require.NoError(t, submit("u", strings.Repeat("p", 16384)), "1-rune user name and 16384-byte password are accepted")
	require.ErrorContains(t, submit("", j2CardPassword), "the user name must be 1–200 characters on one line")
	require.ErrorContains(t, submit(strings.Repeat("u", 201), j2CardPassword),
		"the user name must be 1–200 characters on one line")
	require.ErrorContains(t, submit(j2CardUsername, strings.Repeat("p", 16385)),
		"each requested value must be 4–16384 UTF-8 bytes without NUL")
	require.ErrorContains(t, submit(j2CardUsername, "abc"),
		"each requested value must be 4–16384 UTF-8 bytes without NUL")
	require.ErrorContains(t, submit(j2CardUsername, "pa\x00ss"),
		"each requested value must be 4–16384 UTF-8 bytes without NUL")

	// The refusals carry the 400 status the person's card shows.
	fields := []gen.SecretRequestField{{Key: "username", Label: "User name"}, {Key: "password", Label: "Password"}}
	probe := Record{Card: gen.SessionStateSecretRequest{Fields: fields}, Recipients: rec.Recipients}
	_, err = cardValues(probe, map[string]string{"username": "", "password": j2CardPassword})
	var refused *RequestError
	require.True(t, errors.As(err, &refused), "the refusal is a RequestError")
	require.Equal(t, http.StatusBadRequest, refused.Status)
}

// TestWebsiteLogin_Card_Cancel_StoresNothing — S-024.9's backend half: the
// person cancels the pending card; nothing is stored. The visible text
// "Cancelled — nothing was stored." is the SPA's rendering of the cancelled
// state (pinned by the screens pack); the loop-level "the person's message
// starts one normal turn" half stays in the pkg/agent file. Regression PIN:
// green by design today, and it fails the day a cancel ever stores.
func TestWebsiteLogin_Card_Cancel_StoresNothing(t *testing.T) {
	e := j2CardNewEnv(t)
	sess := e.j2CardSession(t, j1ListingAgentID)
	rec, err := e.registry.Create(context.Background(), sess, j1ListingAgentID, "chat-j2-cancel", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose})
	require.NoError(t, err, "fixture: the card is admitted")
	// The admitted card is the website login for the exact site (S-024.1's
	// backend half: the card shows site, agent and the name "Main account").
	require.Len(t, rec.Recipients, 1, "the card asks for one login")
	require.Equal(t, credentials.KindWebsiteLogin, rec.Recipients[0].Kind, "the card's kind is website login")
	require.Equal(t, j2CardSite, rec.Recipients[0].Site, "the card carries the exact site")
	require.Contains(t, rec.Card.Recipient.Lines, "Site: "+j2CardSite, "the card's display lines show the site")

	// Positive control first: the pending card is on the session.
	pending := e.registry.Snapshot(j1ListingAgentID, sess)
	require.Len(t, pending, 1, "positive control: the card is pending on the session")

	// The person's cancel at the card is a submit carrying the cancel flag
	// and no values; the chat's stop is a different path and marks the card
	// stopped, not cancelled.
	cancel := gen.SecretSubmitRequestCancel(true)
	_, err = e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
	require.NoError(t, err, "the person cancels the card")

	states := e.registry.Snapshot(j1ListingAgentID, sess)
	require.Len(t, states, 1, "the cancelled card stays on the session")
	require.Equal(t, "cancelled", states[0].State, "the card's state is cancelled")

	require.Empty(t, websiteLoginReferences(t, e.store),
		"the cancelled card stored no login; refs=%v", websiteLoginReferences(t, e.store))
}

// TestWebsiteLogin_Card_UsernameVisibleOnListings — the storage table: the
// user name is stored beside the password, plain, not masked; FR-024: the
// listings carry it so the agent can choose; FR-041: never the password.
func TestWebsiteLogin_Card_UsernameVisibleOnListings(t *testing.T) {
	e := j2CardNewEnv(t)
	// The version family is the program's own per-recipient choice, not a
	// caller-provided name: two logins of one site that differ by their
	// name are two recipients and two families, so both stay the current
	// version. Committing both under one family would make the second a
	// new version of the first.
	mainBase := ReferenceBase(credentials.CardRecipient{
		Kind: credentials.KindWebsiteLogin, AgentID: j1ListingAgentID,
		WorkspaceID: j1ListingWsID, Site: j2CardSite, Label: "Main account",
	})
	workBase := ReferenceBase(credentials.CardRecipient{
		Kind: credentials.KindWebsiteLogin, AgentID: j1ListingAgentID,
		WorkspaceID: j1ListingWsID, Site: j2CardSite, Label: "Work account",
	})
	commitWithUsername(t, e.store, mainBase, "Main account", j2CardUsername)
	commitWithUsername(t, e.store, workBase, "Work account", "work@example.com")

	rows := e.env.rows(t, e.store)
	require.Len(t, rows, 2, "both logins are listed")
	usernames := map[string]string{}
	for _, row := range rows {
		require.NotNil(t, row.Username, "the listing carries the user name")
		require.NotNil(t, row.Site, "the listing carries the site")
		require.NotNil(t, row.Label, "the listing carries the label")
		usernames[*row.Label] = *row.Username
		require.Equal(t, gen.SecretNameEntryStateSelected, row.State, "a fresh login is the current one")
	}
	require.Equal(t, j2CardUsername, usernames["Main account"])
	require.Equal(t, "work@example.com", usernames["Work account"],
		"two logins for one site are distinguishable by the user name alone")

	raw := jsonMarshalRows(t, rows)
	require.NotContains(t, raw, j2CardPassword, "FR-041: the listing never carries the password")
}

// commitWithUsername commits one website login version with its user name
// through the real card commit the submit path uses.
func commitWithUsername(t *testing.T, store *credentials.Store, baseName, label, username string) {
	t.Helper()
	_, err := store.CommitCard(baseName+"-"+label+"-"+username, "j2-card-session", []credentials.CardValue{{
		BaseName: baseName,
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     j1ListingAgentID,
			WorkspaceID: j1ListingWsID,
			Site:        j2CardSite,
			Label:       label,
			Field:       "password",
		},
		Value:    j2CardPassword,
		Username: username,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the website login with its user name")
}

// websiteLoginReferences lists the website login references in a store.
func websiteLoginReferences(t *testing.T, store *credentials.Store) []string {
	t.Helper()
	inventory, err := store.CardInventory()
	require.NoError(t, err)
	refs := []string{}
	for _, entry := range inventory {
		if entry.Secret.Recipient.Kind == credentials.KindWebsiteLogin {
			refs = append(refs, entry.Reference)
		}
	}
	return refs
}

// TestWebsiteLogin_Card_ReAskReplaces_S024_10 — S-024.10's card half: after
// the wrong password the agent asks again, and the second submit replaces
// the first: the new login is the selected one, the old is superseded, and
// both values stay distinguishable under their own references.
func TestWebsiteLogin_Card_ReAskReplaces_S024_10(t *testing.T) {
	e := j2CardNewEnv(t)
	submit := func(rec Record, user, pass string) Record {
		values := map[string]string{"username": user, "password": pass}
		got, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
		require.NoError(t, err, "submit failed")
		return got
	}

	rec1, err := e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-re1", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose})
	require.NoError(t, err, "first ask admitted")
	old := submit(rec1, "old@example.com", "j2-wrong-pw-0001")

	rec2, err := e.registry.Create(context.Background(), e.j2CardSession(t, j1ListingAgentID), j1ListingAgentID, "chat-j2-re2", "test",
		Input{Website: j2CardSite, Purpose: j2CardPurpose})
	require.NoError(t, err, "the re-ask after the wrong password is admitted")
	fresh := submit(rec2, "new@example.com", "j2-right-pw-0002")
	// The submit answer is the card itself in its stored state, carrying the
	// new version's reference name (the contract's ReferenceNames, present
	// only when submitted).
	require.Equal(t, "submitted", fresh.Card.State, "the second submit stored the new version")
	require.NotEmpty(t, fresh.Card.ReferenceNames, "the submit answer names the new version's reference")

	rows := e.env.rows(t, e.store)
	require.Len(t, rows, 2, "both versions of the one destination are listed")
	for _, row := range rows {
		require.Equal(t, "Main account", *row.Label, "both carry the default label")
		switch *row.Username {
		case "new@example.com":
			require.Equal(t, gen.SecretNameEntryStateSelected, row.State,
				"the second submit's login is the selected one")
		case "old@example.com":
			require.Equal(t, gen.SecretNameEntryStateSuperseded, row.State,
				"the wrong password's login is superseded, not selected")
		default:
			t.Fatalf("unexpected user name in the listing: %q", *row.Username)
		}
	}

	// Both values stay under their own references; the selection moved.
	refs := websiteLoginReferences(t, e.store)
	require.Len(t, refs, 2, "two references exist")
	require.NotContains(t, refs, old.Card.RequestId, "sanity: the references are store refs, not request ids")
	for _, ref := range refs {
		value, getErr := e.store.Get(ref)
		require.NoError(t, getErr, "both logins stay readable under their reference")
		require.Contains(t, []string{"j2-wrong-pw-0001", "j2-right-pw-0002"}, value,
			"the stored value is one of the two submitted passwords")
	}
}

// TestWebsiteLogin_Card_WorkspaceGone_M98 — covers S-024.21: the card is
// open; its workspace no longer exists; the person saves it. The save is
// refused with the card's sentence and nothing is stored; with the
// workspace there, the same card saves. The sentence's rendering on the
// card is the screens pack's subject; this row owns the save path.
func TestWebsiteLogin_Card_WorkspaceGone_M98(t *testing.T) {
	e := j2CardNewEnv(t)
	wsFile := filepath.Join(e.env.home, "workspaces", j1ListingWsID+".json")
	values := map[string]string{"username": j2CardUsername, "password": j2CardPassword}

	// With the workspace there, the card saves.
	sessThere := e.j2CardSession(t, j1ListingAgentID)
	rec, err := e.registry.Create(context.Background(), sessThere, j1ListingAgentID, "chat-j1", "",
		Input{Website: j2CardSite, Purpose: j2CardPurpose})
	require.NoError(t, err, "the first card is admitted while the workspace exists")
	submitted, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "with the workspace there the card saves")
	require.Len(t, submitted.Card.ReferenceNames, 1, "one stored reference")
	logins, err := e.store.CurrentWebsiteLogins(j1ListingWsID, j1ListingAgentID)
	require.NoError(t, err, "the store reads back")
	require.Len(t, logins, 1, "the saved login is in the store")

	// The second card is open while the workspace still exists; its
	// workspace is gone when the person saves.
	sessGone := e.j2CardSession(t, j1ListingAgentID)
	recGone, err := e.registry.Create(context.Background(), sessGone, j1ListingAgentID, "chat-j1", "",
		Input{Website: j2CardSite, Purpose: j2CardPurpose})
	require.NoError(t, err, "the second card is open")
	require.NoError(t, os.Remove(wsFile), "fixture: the workspace record is gone")

	_, err = e.registry.Submit(recGone.Card.RequestId, recGone.Owner, gen.SecretSubmitRequest{Values: &values})
	require.Error(t, err, "the save is refused when the workspace is gone")
	require.Contains(t, err.Error(),
		"The workspace of this card no longer exists, so nothing was saved.",
		"the card's sentence, word for word; got: %v", err)

	logins, err = e.store.CurrentWebsiteLogins(j1ListingWsID, j1ListingAgentID)
	require.NoError(t, err, "the store reads back")
	require.Len(t, logins, 1, "nothing new was stored")
}
