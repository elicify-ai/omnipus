// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
)

// openSignInHTTP replaces the fixture's card with a sign-in card.
func openSignInHTTP(t *testing.T, f *cardMatrixHTTP) *secretrequest.SignInCard {
	t.Helper()
	sid := f.rec.Card.SessionId
	require.NoError(t, f.al.SecretRequests().Stop(sid))
	card, err := f.al.SecretRequests().OpenSignInCard(context.Background(), secretrequest.SignInRequest{
		SessionID: sid, AgentID: "omnipus", ChatID: "http-card",
		Site: "https://shop.example", Words: "The website sent a code.", Field: true, Limit: time.Minute,
	})
	require.NoError(t, err)
	for _, saved := range f.al.SecretRequests().Snapshot(f.rec.Owner, sid) {
		if saved.State == "pending" {
			f.rec, err = f.al.SecretRequests().Get(saved.RequestId, f.rec.Owner)
			require.NoError(t, err)
			return card
		}
	}
	t.Fatal("no open card")
	return nil
}

// The person's request is answered when the code is in the page, or is not. Until
// then neither the settings nor the other cards wait for it.
func TestSignInCard_RequestWaitsForThePage(t *testing.T) {
	for end, want := range map[secretrequest.SignInEnd]struct {
		status int
		state  gen.SecretRequestStateState
	}{
		secretrequest.SignInAnswered:    {http.StatusOK, "submitted"},
		secretrequest.SignInPageChanged: {http.StatusConflict, "refused"},
	} {
		t.Run(string(end), func(t *testing.T) {
			f := newCardMatrixHTTP(t, secretrequest.Input{}, nil)
			card := openSignInHTTP(t, f)
			body := f.valuesBody(t, map[string]string{"code": "481516"})
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- f.call(t, http.MethodPost, body) }()
			require.Equal(t, "481516", (<-card.Answer()).Code())
			require.True(t, f.api.configMu.TryLock(), "the settings are not locked")
			f.api.configMu.Unlock()
			require.Empty(t, done)
			card.Close(end)
			got := requireCardMatrixState(t, <-done, want.status, f.rec.Card.RequestId, want.state)
			require.Nil(t, got.ReferenceNames)
			f.requireNoCommitOrResume(t)
		})
	}
}

// A card for a website raises the notice of a question; it is handled when the
// card ends. Other secure cards raise none.
func TestSignInCard_Notice(t *testing.T) {
	f := newCardMatrixHTTP(t, secretrequest.Input{}, nil)
	sid, owner := f.rec.Card.SessionId, f.rec.Owner
	require.NoError(t, f.al.SecretRequests().Stop(sid))
	h := newWSHandler(f.bus, f.al, "")
	h.notifStore = notifications.NewStore(t.TempDir())
	notice := func(id string) (notifications.Notification, bool) {
		return t3EntryByKey(t, h.notifStore, owner, notifications.TypeQuestionAsked, "secret:"+id)
	}
	reg := f.al.SecretRequests()

	other, err := reg.Create(context.Background(), sid, "omnipus", "chat", "", secretrequest.Input{Purpose: "key", Endpoint: secretCardEndpoint})
	require.NoError(t, err)
	_, found := notice(other.Card.RequestId)
	require.False(t, found)
	require.NoError(t, reg.Stop(sid))

	login, err := reg.Create(context.Background(), sid, "omnipus", "chat", "", secretrequest.Input{Purpose: "sign in", Website: "https://shop.example"})
	require.NoError(t, err)
	entry, found := notice(login.Card.RequestId)
	require.True(t, found)
	require.Equal(t, "Omnipus asked you a question", entry.Title)
	require.Zero(t, entry.ResolvedAtMs)
	require.NoError(t, reg.Stop(sid))
	entry, _ = notice(login.Card.RequestId)
	require.NotZero(t, entry.ResolvedAtMs)

	card := openSignInHTTP(t, f)
	entry, found = notice(f.rec.Card.RequestId)
	require.True(t, found)
	require.Zero(t, entry.ResolvedAtMs)
	card.Close(secretrequest.SignInMovedOn)
	entry, _ = notice(f.rec.Card.RequestId)
	require.NotZero(t, entry.ResolvedAtMs)
}
