// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
)

// signin.go — the second step of a website sign-in: a card with which
// a person enters a code, or confirms an approval on another device, while the
// call that asked waits. Unlike the other cards it stores nothing: what the
// person enters goes to the waiting call in memory and nowhere else.

const (
	kindSignInStep    = "website_step"
	signInCodeField   = "code"
	minSignInCode     = 4
	maxSignInCode     = 200
	msgSignInNotTyped = "the page has changed or did not take the answer"
)

// SignInEnd says how a sign-in card ended, or why there was none. It is never
// empty in an answer.
type SignInEnd string

const (
	// The person entered the code, or clicked "I've confirmed it". Given to
	// Close: the code is in the page.
	SignInAnswered SignInEnd = "answered"
	// The person closed the card, or nobody answered in time. A later
	// call gets the same end at once until the person has written.
	SignInCancelled SignInEnd = "cancelled"
	SignInExpired   SignInEnd = "expired"
	// The person wrote a message instead.
	SignInPersonWrote SignInEnd = "person_wrote"
	// The turn was stopped.
	SignInStopped SignInEnd = "stopped"

	// The ends a tool gives to Close: the page went on by itself or changed,
	// its tab was closed, or a person took the wheel.
	SignInMovedOn      SignInEnd = "moved_on"
	SignInPageChanged  SignInEnd = "page_changed"
	SignInTabClosed    SignInEnd = "tab_closed"
	SignInPersonDrives SignInEnd = "person_drives"
	// Typing the code failed for another reason.
	SignInNotTyped SignInEnd = "not_typed"

	// There was no card: nobody can be asked in this run or from this channel,
	// or a card of this agent is still open in this chat.
	SignInNobodyInRun       SignInEnd = "nobody_in_run"
	SignInNobodyFromChannel SignInEnd = "nobody_from_channel"
	SignInAlreadyOpen       SignInEnd = "already_open"
)

// signInState is the state of the card for each way it can end.
func signInState(end SignInEnd) string {
	switch end {
	case SignInAnswered, SignInMovedOn:
		return "submitted"
	case SignInCancelled, SignInPersonWrote, SignInPersonDrives:
		return "cancelled"
	case SignInExpired:
		return "expired"
	case SignInStopped:
		return "stopped"
	}
	return "refused"
}

// SignInAnswer is the answer of a card. The code a person entered is only here,
// in memory; it is not part of any text or JSON made from this value.
type SignInAnswer struct {
	End SignInEnd
	// TimeToAnswer is how long the card waits for an answer.
	TimeToAnswer time.Duration

	code string

	stoppedByTurn bool
}

// StoppedByTurn reports whether an accepted Stop ended the waiting card.
// A context ending or a shutdown can also produce SignInStopped, without this mark.
func (a SignInAnswer) StoppedByTurn() bool { return a.stoppedByTurn }

// NewSignInAnswer makes an answer. code is "" unless a person entered one.
func NewSignInAnswer(end SignInEnd, timeToAnswer time.Duration, code string) SignInAnswer {
	return SignInAnswer{End: end, TimeToAnswer: timeToAnswer, code: code}
}

// Code is what the person entered. It goes into the page and nowhere else.
func (a SignInAnswer) Code() string { return a.code }

// String and GoString leave the code out.
func (a SignInAnswer) String() string   { return "sign-in card: " + string(a.End) }
func (a SignInAnswer) GoString() string { return a.String() }

// SignInCard is the card of one waiting call. Registry.mu guards it.
type SignInCard struct {
	r       *Registry // nil for a card that never was
	id      string
	chat    string // the chat the card stands in
	limit   time.Duration
	answer  chan SignInAnswer
	taken   bool          // the person's answer is accepted; only Close or Stop ends the card now
	end     SignInEnd     // "" while the card is open
	final   Record        // the record after the end
	ended   chan struct{} // closed at the end
	release func()        // gives timer and context back

	stoppedByTurn bool // only set by StopSignIn, before releasing the waiting call
}

// EndedSignInCard is the answer for a call that may not raise a card.
func EndedSignInCard(end SignInEnd, limit time.Duration) *SignInCard {
	c := &SignInCard{end: end, answer: make(chan SignInAnswer, 1)}
	c.answer <- NewSignInAnswer(end, limit, "")
	return c
}

// Answer gives exactly one answer.
func (c *SignInCard) Answer() <-chan SignInAnswer { return c.answer }

// Close ends the card and returns how it really ended.
func (c *SignInCard) Close(end SignInEnd) SignInEnd {
	if c.r == nil {
		return c.end
	}
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	if end == SignInAnswered && !c.taken {
		end = SignInNotTyped // nobody has answered, so there is nothing in the page
	}
	c.r.endSignInLocked(c, end, signInState(end), "")
	return c.end
}

// SignInRequest is what one call asks for.
type SignInRequest struct {
	JobOrigin                               joborigin.Value
	SessionID, AgentID, ChatID, OriginLabel string

	Site  string // scheme, host and port of the page that asks
	Words string // what is needed, in the agent's words
	Field bool   // with a field for the code
	Limit time.Duration
}

// errCardPending refuses a second card of one agent in one chat.
var errCardPending = errors.New("a secret request is already pending in this session")

// errNoWebChat refuses a card where no person can see it.
var errNoWebChat = errors.New("open the web app and ask the agent there")

// OpenSignInCard shows the card and returns at once. The card ends as stopped
// when ctx ends, and by itself when the time is up.
func (r *Registry) OpenSignInCard(ctx context.Context, ask SignInRequest) (*SignInCard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return EndedSignInCard(SignInStopped, ask.Limit), nil
	}
	if r.opts.Sessions == nil {
		return nil, errors.New("secret request service is unavailable")
	}
	ancestry, err := r.opts.Sessions.ResolveInteractionContext(ask.SessionID)
	if err != nil {
		return nil, errors.New("the chat of this call could not be read")
	}
	if end, waits := r.signInPause[ancestry.RootSessionID]; waits {
		return EndedSignInCard(end, ask.Limit), nil
	}
	rec, err := r.createLocked(ctx, ask.SessionID, ask.AgentID, ask.ChatID, ask.OriginLabel,
		Input{Purpose: ask.Words, SignInSite: ask.Site, SignInField: ask.Field, JobOrigin: ask.JobOrigin})
	switch {
	case errors.Is(err, errCardPending):
		return EndedSignInCard(SignInAlreadyOpen, ask.Limit), nil
	case errors.Is(err, errNoWebChat):
		return EndedSignInCard(SignInNobodyInRun, ask.Limit), nil
	case err != nil:
		return nil, err
	}
	card := &SignInCard{
		r: r, id: rec.Card.RequestId, chat: ancestry.RootSessionID, limit: ask.Limit,
		answer: make(chan SignInAnswer, 1), ended: make(chan struct{}),
	}
	timer := time.AfterFunc(ask.Limit, func() { r.endWaitingSignIn(card, SignInExpired) })
	stop := context.AfterFunc(ctx, func() { card.Close(SignInStopped) })
	card.release = func() { timer.Stop(); stop() }
	r.signIns[card.id] = card
	return card, nil
}

// PersonWrote tells the cards that a person wrote a message to the agent of
// sessionID: its open card ends, and in that chat cards may be raised again. Call
// it when the message is where the agent finds it.
func (r *Registry) PersonWrote(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.signInPause, sessionID)
	for id, card := range r.signIns {
		if !card.taken && r.entries[id].Card.SessionId == sessionID {
			r.endSignInLocked(card, SignInPersonWrote, signInState(SignInPersonWrote), "")
		}
	}
}

// SignInWaits lists the sessions with an open card that a Stop of sessionID can
// end: that session, and every session whose card stands in its chat. Among the
// latter the caller leaves the run of a task alone when the Stop does not mean it.
func (r *Registry) SignInWaits(sessionID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var waits []string
	for id, card := range r.signIns {
		if own := r.entries[id].Card.SessionId; own == sessionID || card.chat == sessionID {
			waits = append(waits, own)
		}
	}
	return waits
}

// SignInOwners lists the sessions with an open sign-in card.
func (r *Registry) SignInOwners() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	owners := make([]string, 0, len(r.signIns))
	for id := range r.signIns {
		owners = append(owners, r.entries[id].Card.SessionId)
	}
	return owners
}

// StopSignIn ends the open card of a session whose turn is stopped. The waiting
// call goes on at once, so call it when the turn knows of the Stop.
func (r *Registry) StopSignIn(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, card := range r.signIns {
		if r.entries[id].Card.SessionId == sessionID {
			card.stoppedByTurn = true
			r.endSignInLocked(card, SignInStopped, signInState(SignInStopped), "")
		}
	}
}

// InterruptSignIns ends every open card because Omnipus is shutting down, and
// lets no new one open: nobody could answer it any more.
func (r *Registry) InterruptSignIns() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closing = true
	for _, card := range r.signIns {
		r.endSignInLocked(card, SignInStopped, "interrupted", "restart")
	}
}

// endWaitingSignIn ends a card that still waits for the person.
func (r *Registry) endWaitingSignIn(card *SignInCard, end SignInEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !card.taken {
		r.endSignInLocked(card, end, signInState(end), "")
	}
}

// answerSignInLocked takes the person's answer. A code is handed to the waiting
// call, and the person gets the result of typing it: until then the lock is free.
// A second answer waits for the same result and is refused with it.
func (r *Registry) answerSignInLocked(card *SignInCard, rec Record, input gen.SecretSubmitRequest) (Record, error) {
	first := !card.taken
	if first {
		if input.Cancel != nil && bool(*input.Cancel) && input.Values == nil {
			r.endSignInLocked(card, SignInCancelled, signInState(SignInCancelled), "")
			return cloneRecord(card.final), nil
		}
		if input.Cancel != nil || input.Values == nil || len(*input.Values) != len(rec.Card.Fields) {
			r.auditRefusalLocked(rec, "invalid_payload")
			return rec, failure(http.StatusBadRequest, "submit exactly the requested fields, or cancel")
		}
		code := (*input.Values)[signInCodeField]
		if n := utf8.RuneCountInString(code); len(rec.Card.Fields) == 1 &&
			(n < minSignInCode || n > maxSignInCode || !utf8.ValidString(code) || strings.ContainsFunc(code, unicode.IsControl)) {
			r.auditRefusalLocked(rec, "invalid_value_shape")
			return rec, failure(http.StatusBadRequest, "the code must be 4–200 characters on one line")
		}
		card.taken = true
		card.answer <- NewSignInAnswer(SignInAnswered, card.limit, code)
		if len(rec.Card.Fields) == 0 {
			r.endSignInLocked(card, SignInAnswered, signInState(SignInAnswered), "")
		}
	}
	r.mu.Unlock()
	<-card.ended
	r.mu.Lock()
	switch {
	case !first:
		return cloneRecord(card.final), r.conflict(card.final, "secret request is not pending")
	case card.final.Card.State != "submitted":
		return cloneRecord(card.final), r.conflict(card.final, msgSignInNotTyped)
	}
	return cloneRecord(card.final), nil
}

// endSignInLocked ends a card, once: it saves and shows the state, and tells the
// waiting call and the person's request. If the state can't be saved, the card has
// ended all the same; after a restart it is shown as interrupted. reason is for the
// audit log, "" for end itself.
func (r *Registry) endSignInLocked(card *SignInCard, end SignInEnd, state, reason string) {
	if card.end != "" {
		return
	}
	rec := r.entries[card.id]
	rec.Card.State, rec.Card.UpdatedAt = state, time.Now().UTC().Format(time.RFC3339Nano)
	if rec.ReasonCode = reason; reason == "" {
		rec.ReasonCode = string(end)
	}
	r.entries[card.id] = rec
	if err := r.persistLocked(rec.Card.SessionId); err != nil {
		logStorageFault("state_publication", card.id, rec.Card.SessionId, err, repairSessionStorage)
	}
	r.notifyLocked(rec, rec.Card.State)
	r.releaseSignInLocked(card, rec, end)
}

// releaseSignInLocked tells the waiting call and the person's request that the card
// has ended; rec is its last record.
func (r *Registry) releaseSignInLocked(card *SignInCard, rec Record, end SignInEnd) {
	card.end, card.final = end, rec
	if end == SignInCancelled || end == SignInExpired {
		r.signInPause[card.chat] = end
	}
	if !card.taken {
		card.answer <- SignInAnswer{End: end, TimeToAnswer: card.limit, stoppedByTurn: card.stoppedByTurn}
	}
	delete(r.signIns, card.id)
	close(card.ended)
	card.release()
}

// IsWebsiteCard reports whether the card belongs to a website's sign-in: the login
// or its second step.
func IsWebsiteCard(rec Record) bool { return isWebsiteLogin(rec) || IsSignInStep(rec) }

// IsSignInStep reports whether the card is for the second step of a sign-in.
func IsSignInStep(rec Record) bool { return rec.Card.Recipient.Kind == kindSignInStep }

// resolveSignIn is the display and the field of a sign-in card. It has no
// recipient: nothing is stored.
func resolveSignIn(in Input) ([]credentials.CardRecipient, []gen.SecretRequestField, gen.SecretRecipientDisplay, error) {
	site, err := credentials.WebsiteOf(in.SignInSite)
	if err != nil || utf8.RuneCountInString(site) > maxWebsiteRunes {
		return nil, nil, gen.SecretRecipientDisplay{}, errors.New("the page that asks is " + credentials.ErrNotAWebsite.Error())
	}
	fields := []gen.SecretRequestField{}
	if in.SignInField {
		plain := true
		fields = append(fields, gen.SecretRequestField{Key: signInCodeField, Label: "Code", Plain: &plain})
	}
	return nil, fields, gen.SecretRecipientDisplay{Kind: kindSignInStep, Lines: []string{"Site: " + site}}, nil
}

// signInAgentLine is the card's line for the agent that asks.
func signInAgentLine(agent, home, workspaceID string) string {
	if workspaceID == "" {
		return "Agent: " + agent
	}
	return "Agent: " + agent + ", workspace " + workspaceTitle(home, workspaceID)
}
