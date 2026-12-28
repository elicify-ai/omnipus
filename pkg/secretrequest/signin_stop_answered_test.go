// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Once the person's answer is accepted, the waiting call gets that answer and never the
// Stop that comes right after it. Only the card says "stopped".
func TestSignInCard_StopRightAfterTheAnswer(t *testing.T) {
	for name, byTurn := range map[string]bool{"Stop in the chat": false, "the end of the turn": true} {
		t.Run(name, func(t *testing.T) {
			e := j2CardNewEnv(t)
			sid := e.j2CardSession(t, "mia")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			card, rec := openSignIn(t, ctx, e, sid, "mia", true, time.Minute)
			done := e.submitLater(rec, signInCode(signInTestCode))
			require.Eventually(t, func() bool { return len(card.Answer()) == 1 }, 10*time.Second, time.Millisecond,
				"the answer is accepted, and the call has not read it yet")

			if byTurn {
				cancel()
			} else {
				e.registry.StopSignIn(sid)
			}
			status, state := signInStatus(t, (<-done).err)
			require.Equal(t, http.StatusConflict, status)
			require.Equal(t, "stopped", state)

			answer := <-card.Answer()
			require.Equal(t, SignInAnswered, answer.End)
			require.Equal(t, signInTestCode, answer.Code())
			require.Empty(t, card.Answer(), "there is one answer")
		})
	}
}
