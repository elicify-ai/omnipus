// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const signInTestCode = "481516"

// openSignIn raises a card for a code, or for an approval, and returns its record too.
func openSignIn(t *testing.T, ctx context.Context, e j2CardEnv, sid, agentID string, field bool, limit time.Duration) (*SignInCard, Record) {
	t.Helper()
	card, err := e.registry.OpenSignInCard(ctx, SignInRequest{
		SessionID: sid, AgentID: agentID, ChatID: "chat",
		Site: j2CardSite + "/code?step=2", Words: "The website sent a code to your phone.", Field: field, Limit: limit,
	})
	require.NoError(t, err)
	require.NotEmpty(t, card.id, "the card is open")
	rec, err := e.registry.Get(card.id, agentID)
	require.NoError(t, err)
	require.Equal(t, "pending", rec.Card.State)
	return card, rec
}

func signInCode(code string) gen.SecretSubmitRequest {
	values := map[string]string{"code": code}
	return gen.SecretSubmitRequest{Values: &values}
}

func signInStatus(t *testing.T, err error) (int, string) {
	t.Helper()
	var refused *RequestError
	require.ErrorAs(t, err, &refused)
	if refused.State == nil {
		return refused.Status, ""
	}
	return refused.Status, string(refused.State.State)
}

type signInResult struct {
	rec Record
	err error
}

func (e j2CardEnv) submitLater(rec Record, input gen.SecretSubmitRequest) <-chan signInResult {
	done := make(chan signInResult, 1)
	go func() {
		got, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, input)
		done <- signInResult{got, err}
	}()
	return done
}

// The person gets the answer when the code is in the page, or is not; until then
// the other cards work. A second answer changes nothing.
func TestSignInCard_AnswerWaitsForThePage(t *testing.T) {
	for end, state := range map[SignInEnd]string{
		SignInAnswered: "submitted", SignInPageChanged: "refused", SignInTabClosed: "refused", SignInNotTyped: "refused", SignInPersonDrives: "cancelled",
	} {
		t.Run(string(end), func(t *testing.T) {
			e := j2CardNewEnv(t)
			sid := e.j2CardSession(t, "mia")
			card, rec := openSignIn(t, context.Background(), e, sid, "mia", true, time.Minute)
			require.Equal(t, "website_step", rec.Card.Recipient.Kind)
			require.Equal(t, []string{"Site: " + j2CardSite, "Agent: Mia, workspace Sales"}, rec.Card.Recipient.Lines)
			require.Len(t, rec.Card.Fields, 1)

			first := e.submitLater(rec, signInCode(signInTestCode))
			answer := <-card.Answer()
			require.Equal(t, SignInAnswered, answer.End)
			require.Equal(t, signInTestCode, answer.Code())
			second := e.submitLater(rec, signInCode("999999"))

			other := e.j2CardSession(t, "mia")
			login, err := e.registry.Create(context.Background(), other, "mia", "chat", "", Input{Purpose: j2CardPurpose, Website: j2CardSite})
			require.NoError(t, err)
			require.Equal(t, "submitted", e.j2CardSubmit(t, login).Card.State, "a login is saved meanwhile")
			require.Empty(t, first, "the person still waits")
			e.registry.PersonWrote(sid)

			require.Equal(t, end, card.Close(end), "a message doesn't end the card once the answer is taken")
			require.Equal(t, end, card.Close(SignInTabClosed), "a second Close changes nothing")
			got := <-first
			if state == "submitted" {
				require.NoError(t, got.err)
				require.Nil(t, State(got.rec).ReferenceNames)
			} else {
				status, body := signInStatus(t, got.err)
				require.Equal(t, http.StatusConflict, status)
				require.Equal(t, state, body)
			}
			require.Equal(t, state, got.rec.Card.State)
			status, body := signInStatus(t, (<-second).err)
			require.Equal(t, http.StatusConflict, status)
			require.Equal(t, state, body)

			raw, err := e.sessions.ReadSecretRequestState(sid)
			require.NoError(t, err)
			require.NotContains(t, string(raw), signInTestCode)
			require.Contains(t, string(raw), rec.Card.RequestId, "the search would find what is there")
			inventory, err := e.store.CardInventory()
			require.NoError(t, err)
			require.Len(t, inventory, 1, "only the login is in the store")
		})
	}
}

func TestSignInCard_LengthOfTheCode(t *testing.T) {
	e := j2CardNewEnv(t)
	sid := e.j2CardSession(t, "mia")
	for _, code := range []string{"1234", strings.Repeat("é", 200)} {
		card, rec := openSignIn(t, context.Background(), e, sid, "mia", true, time.Minute)
		t.Cleanup(func() { card.Close(SignInStopped) })
		for _, tc := range []struct {
			kind  string
			input gen.SecretSubmitRequest
		}{
			{"too-short code", signInCode("123")},
			{"too-long code", signInCode(strings.Repeat("1", 201))},
			{"multiline code", signInCode("12\n345")},
			{"empty fields", gen.SecretSubmitRequest{Values: &map[string]string{}}},
			{"wrong field", gen.SecretSubmitRequest{Values: &map[string]string{"password": "123456"}}},
		} {
			done := e.submitLater(rec, tc.input)
			select {
			case got := <-done:
				var refusal *RequestError
				require.True(t, errors.As(got.err, &refusal), "%s: expected a request refusal", tc.kind)
				require.Equal(t, http.StatusBadRequest, refusal.Status, "%s: expected a bad request", tc.kind)
			case <-time.After(10 * time.Second):
				t.Fatalf("%s: submit did not reject within ten seconds; the page never acknowledges an invalid submission", tc.kind)
			}
			require.Empty(t, card.answer, "%s: no answer should reach the page", tc.kind)
		}
		done := e.submitLater(rec, signInCode(code))
		select {
		case answer := <-card.Answer():
			require.True(t, answer.Code() == code, "valid boundary code reached the page unchanged (value withheld)")
		case <-time.After(10 * time.Second):
			t.Fatal("valid boundary code did not reach the page within ten seconds")
		}
		card.Close(SignInAnswered)
		select {
		case got := <-done:
			require.True(t, got.err == nil, "the valid boundary submission should succeed")
		case <-time.After(10 * time.Second):
			t.Fatal("valid boundary submission did not finish after the page acknowledged it")
		}
	}
}

// Without a field "I've confirmed it" ends the card at once.
func TestSignInCard_Approval(t *testing.T) {
	e := j2CardNewEnv(t)
	sid := e.j2CardSession(t, "mia")
	card, rec := openSignIn(t, context.Background(), e, sid, "mia", false, time.Minute)
	require.NotNil(t, rec.Card.Fields, "an empty list, not null, on the wire")
	require.Empty(t, rec.Card.Fields)
	got, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &map[string]string{}})
	require.NoError(t, err)
	require.Equal(t, "submitted", got.Card.State)
	require.Equal(t, SignInAnswered, (<-card.Answer()).End)

	card, rec = openSignIn(t, context.Background(), e, sid, "mia", false, time.Minute)
	require.Equal(t, SignInMovedOn, card.Close(SignInMovedOn))
	require.Equal(t, SignInMovedOn, (<-card.Answer()).End)
	got, err = e.registry.Get(rec.Card.RequestId, rec.Owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", got.Card.State)
}

// After a card that ended without an answer there is no other one in this chat
// until the person has written there.
func TestSignInCard_NoLoop(t *testing.T) {
	for _, end := range []SignInEnd{SignInCancelled, SignInExpired} {
		t.Run(string(end), func(t *testing.T) {
			e := j2CardNewEnv(t)
			sid := e.j2CardSession(t, "mia")
			limit := time.Minute
			if end == SignInExpired {
				limit = 50 * time.Millisecond
			}
			card, rec := openSignIn(t, context.Background(), e, sid, "mia", true, limit)
			if end == SignInCancelled {
				cancel := gen.SecretSubmitRequestCancel(true)
				_, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
				require.NoError(t, err)
			}
			answer := <-card.Answer()
			require.Equal(t, end, answer.End)
			require.Equal(t, limit, answer.TimeToAnswer)
			got, err := e.registry.Get(rec.Card.RequestId, rec.Owner)
			require.NoError(t, err)
			require.Equal(t, string(end), got.Card.State)

			again, err := e.registry.OpenSignInCard(context.Background(), SignInRequest{SessionID: sid, AgentID: "mia", Site: j2CardSite, Words: "x", Field: true, Limit: limit})
			require.NoError(t, err)
			require.Equal(t, end, (<-again.Answer()).End)
			require.Len(t, e.registry.Snapshot(rec.Owner, sid), 1, "one card in all")
			_, err = e.registry.Submit(rec.Card.RequestId, rec.Owner, signInCode(signInTestCode))
			status, state := signInStatus(t, err)
			require.Equal(t, http.StatusConflict, status)
			require.Equal(t, string(end), state)

			e.registry.PersonWrote(sid)
			openSignIn(t, context.Background(), e, sid, "mia", true, time.Minute)
		})
	}
}

// A helper's card stands in the main chat. A message closes only the card of the
// agent it goes to, and one agent has one card.
func TestSignInCard_HelperAndMessage(t *testing.T) {
	e := j2CardNewEnv(t)
	e.env.cfg.Agents.List = append(e.env.cfg.Agents.List, config.AgentConfig{ID: "ray", Name: "Ray", Type: config.AgentTypeCustom})
	main := e.j2CardSession(t, "mia")
	meta, err := e.sessions.NewSession(session.SessionTypeDelegate, "webchat", "ray")
	require.NoError(t, err)
	owner, workspace := "mia", j1ListingWsID
	require.NoError(t, e.sessions.SetMeta(meta.ID, session.MetaPatch{Owner: &owner, WorkspaceID: &workspace, ParentSessionID: &main}))

	mainCard, _ := openSignIn(t, context.Background(), e, main, "mia", true, time.Minute)
	helperCard, helperRec := e.openHelper(t, meta.ID)
	require.Equal(t, main, *helperRec.Card.RootSessionId)
	second, err := e.registry.OpenSignInCard(context.Background(), SignInRequest{SessionID: main, AgentID: "mia", Site: j2CardSite, Words: "x", Limit: time.Minute})
	require.NoError(t, err)
	require.Equal(t, SignInAlreadyOpen, (<-second.Answer()).End)

	e.registry.PersonWrote(main)
	require.Equal(t, SignInPersonWrote, (<-mainCard.Answer()).End)
	require.Empty(t, helperCard.answer)
	done := e.submitLater(helperRec, signInCode(signInTestCode))
	require.Equal(t, signInTestCode, (<-helperCard.Answer()).Code())
	helperCard.Close(SignInAnswered)
	require.NoError(t, (<-done).err)
}

func (e j2CardEnv) openHelper(t *testing.T, sid string) (*SignInCard, Record) {
	t.Helper()
	card, err := e.registry.OpenSignInCard(context.Background(), SignInRequest{SessionID: sid, AgentID: "ray", Site: j2CardSite, Words: "x", Field: true, Limit: time.Minute})
	require.NoError(t, err)
	rec, err := e.registry.Get(card.id, "mia")
	require.NoError(t, err)
	return card, rec
}

// Stop ends the card also while the code is typed. So does the end of the turn.
func TestSignInCard_Stop(t *testing.T) {
	e := j2CardNewEnv(t)
	sid := e.j2CardSession(t, "mia")
	card, rec := openSignIn(t, context.Background(), e, sid, "mia", true, time.Minute)
	done := e.submitLater(rec, signInCode(signInTestCode))
	<-card.Answer()
	require.NoError(t, e.registry.Stop(sid))
	require.Equal(t, []string{sid}, e.registry.SignInWaits(sid), "the card waits until the turn is stopped")
	e.registry.StopSignIn(sid)
	status, state := signInStatus(t, (<-done).err)
	require.Equal(t, http.StatusConflict, status)
	require.Equal(t, "stopped", state)
	require.Equal(t, SignInStopped, card.Close(SignInAnswered))

	ctx, cancel := context.WithCancel(context.Background())
	card, _ = openSignIn(t, ctx, e, sid, "mia", true, time.Minute)
	cancel()
	require.Equal(t, SignInStopped, (<-card.Answer()).End)
}

// Open cards of all three kinds are over after a restart, a shutdown ends them as
// well, and a new card works. The answers that were given start no turn.
func TestSignInCard_Restart(t *testing.T) {
	for _, how := range []string{"crash", "shutdown"} {
		t.Run(how, func(t *testing.T) {
			e := j2CardNewEnv(t)
			records := make([]Record, 0, 3)
			for _, field := range []bool{true, false} {
				sid := e.j2CardSession(t, "mia")
				answered, _ := openSignIn(t, context.Background(), e, sid, "mia", false, time.Minute)
				answered.Close(SignInMovedOn)
				require.NoError(t, e.registry.Stop(sid))
				_, rec := openSignIn(t, context.Background(), e, sid, "mia", field, time.Minute)
				records = append(records, rec)
			}
			login, err := e.registry.Create(context.Background(), e.j2CardSession(t, "mia"), "mia", "chat", "", Input{Purpose: j2CardPurpose, Website: j2CardSite})
			require.NoError(t, err)
			records = append(records, login)
			if how == "shutdown" {
				e.registry.InterruptSignIns()
				refused, refusedErr := e.registry.OpenSignInCard(context.Background(), SignInRequest{SessionID: records[0].Card.SessionId, AgentID: "mia", Site: j2CardSite, Words: "x", Limit: time.Minute})
				require.NoError(t, refusedErr)
				require.Equal(t, SignInStopped, (<-refused.Answer()).End)
			}

			opts := e.registry.opts
			resumed := 0
			opts.Resume = func(Record) error { resumed++; return nil }
			boot := NewRegistry(opts)
			require.NoError(t, boot.Recover())
			require.NoError(t, boot.RetryResumes())
			require.Zero(t, resumed)
			for _, rec := range records {
				got, getErr := boot.Get(rec.Card.RequestId, rec.Owner)
				require.NoError(t, getErr)
				require.Equal(t, "interrupted", got.Card.State)
				require.NotNil(t, got.Card.Fields)
			}
			_, err = boot.Submit(records[0].Card.RequestId, records[0].Owner, signInCode(signInTestCode))
			status, state := signInStatus(t, err)
			require.Equal(t, http.StatusConflict, status)
			require.Equal(t, "interrupted", state)
			_, err = boot.Create(context.Background(), records[2].Card.SessionId, "mia", "chat", "", Input{Purpose: j2CardPurpose, Website: j2CardSite})
			require.NoError(t, err)
		})
	}
}

// An answer without values saves nothing on a login card and leaves it open.
func TestWebsiteLoginCard_EmptyValues(t *testing.T) {
	e := j2CardNewEnv(t)
	rec, err := e.registry.Create(context.Background(), e.j2CardSession(t, "mia"), "mia", "chat", "", Input{Purpose: j2CardPurpose, Website: j2CardSite})
	require.NoError(t, err)
	_, err = e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &map[string]string{}})
	status, _ := signInStatus(t, err)
	require.Equal(t, http.StatusBadRequest, status)
	inventory, err := e.store.CardInventory()
	require.NoError(t, err)
	require.Empty(t, inventory)
	require.Equal(t, "submitted", e.j2CardSubmit(t, rec).Card.State)
}
