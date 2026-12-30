// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"time"

	"github.com/elicify-ai/omnipus/pkg/secretrequest"
)

// signin_card.go — how a browser tool asks a person, on a secure card in the
// chat, for the second step of a website's sign-in: a code, or an
// approval on another device. The call waits, so the page stays open.

// SignInCards shows such cards. The program behind the browser tools has it.
type SignInCards interface {
	// OpenSignInCard shows a card for the agent and the chat of ctx, and
	// returns at once. Where no card may be shown (nobody there, one is still
	// open, the person has not written since the last one ended without an
	// answer), the returned card has already ended with that reason. An error
	// means that the program could not show one; its text is safe to pass on.
	//
	// The card also ends by itself: when the time is up, when a person writes
	// to this agent, and as stopped when ctx ends.
	OpenSignInCard(ctx context.Context, ask SignInAsk) (SignInCard, error)
}

// NobodyForSignIn says why nobody can answer such a card in the turn of ctx, "" when
// somebody can.
func NobodyForSignIn(ctx context.Context) SignInEnd {
	switch {
	case ToolTurnOrigin(ctx).ChannelTriggered():
		return SignInNobodyFromChannel
	case ToolScheduledRun(ctx):
		return SignInNobodyInRun
	case ToolChannel(ctx) != "webchat" && ToolDelegateSessionID(ctx) == "":
		return SignInNobodyFromChannel
	}
	return ""
}

// SignInAsk is what the card shows and asks for.
type SignInAsk struct {
	Site  string // scheme, host and port of the page that asks
	Words string // what is needed, in the agent's words, 1 to 500 characters
	Field bool   // true: a field for the code; false: only "I've confirmed it"
}

// SignInCard is one card.
type SignInCard interface {
	// Answer gives exactly one answer: what the person did, or why the card
	// ended or never was. With End SignInAnswered and a field the card is NOT
	// over yet: the person waits until Close says what became of the code.
	Answer() <-chan SignInAnswer
	// Close ends the card and returns how it really ended: what happened first
	// counts, and a second Close changes nothing. Two uses:
	//   - after an answer with a code: SignInAnswered when the code is in the
	//     page, otherwise why not (SignInPageChanged, SignInTabClosed,
	//     SignInPersonDrives, SignInNotTyped);
	//   - while the card is open, because of what happened in the browser:
	//     SignInMovedOn, SignInPageChanged, SignInTabClosed, SignInPersonDrives.
	// A tool calls it on every way out, also after an error.
	Close(end SignInEnd) SignInEnd
}

// The answer of a card and its ends, see pkg/secretrequest.
type (
	SignInEnd    = secretrequest.SignInEnd
	SignInAnswer = secretrequest.SignInAnswer
)

const (
	SignInAnswered          = secretrequest.SignInAnswered
	SignInCancelled         = secretrequest.SignInCancelled
	SignInExpired           = secretrequest.SignInExpired
	SignInPersonWrote       = secretrequest.SignInPersonWrote
	SignInStopped           = secretrequest.SignInStopped
	SignInMovedOn           = secretrequest.SignInMovedOn
	SignInPageChanged       = secretrequest.SignInPageChanged
	SignInTabClosed         = secretrequest.SignInTabClosed
	SignInPersonDrives      = secretrequest.SignInPersonDrives
	SignInNotTyped          = secretrequest.SignInNotTyped
	SignInNobodyInRun       = secretrequest.SignInNobodyInRun
	SignInNobodyFromChannel = secretrequest.SignInNobodyFromChannel
	SignInAlreadyOpen       = secretrequest.SignInAlreadyOpen
)

// NewSignInAnswer makes an answer. code is "" unless a person entered one.
func NewSignInAnswer(end SignInEnd, timeToAnswer time.Duration, code string) SignInAnswer {
	return secretrequest.NewSignInAnswer(end, timeToAnswer, code)
}
