// Omnipus - Ultra-lightweight personal agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T5 (be-report.md Round 3, sfh-3 companion): a repeat Stop on an
// already-stopped session while a redirect's wait is REGISTERED is COUNTED AS
// ACCEPTED — the waiting instruction is dropped exactly once (one L-6 line,
// byte-exact) and BOTH presses are accepted without error.
//
// Oracle: the be-report R3-T5 row + spec 00a3b7086 table L, never this code.
//
// Arrange: the R3-T1 shape through the production redirect entry (redirect
// OrdinarySession registers the second redirect's wait; its own Stop is
// blocked inside turn 1's model call when the presses land). Proof shape:
// GUARD leg — the drop-on-repeat works before AND after 477f0d47a (the
// pre-fix code marked on arrival), so this passes at 477f0d47a^ and at
// 9fc9e8118.
import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/steer"
)

func TestR3T5_RepeatStopWhileARedirectWaitsIsAcceptedAndDropsOnce(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newR3StopAwareProvider(t, f.al)
	zero := time.Now()

	r3StartFirstRedirect(t, f, p, m.ID, r3t1FirstInstruction)

	errCh := r3StartSecondRedirect(t, f, m.ID, r3t1SecondInstruction)

	// Press 1 runs against the still-running turn (r3StopWithLingeringTurn
	// ends the call so every blocked cancel can return); press 2 is the
	// repeat on an already-stopped session — turn 1 is dead by then, so it
	// returns directly.
	require.NoError(t, r3StopWithLingeringTurn(t, f, p, m, "person-r3t5", zero),
		"R3-T5: the first Stop press is accepted")
	r3AwaitRedirectOutcome(t, errCh)
	_, stopErr := f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t5"},
	})
	require.NoError(t, stopErr, "R3-T5: the repeat Stop press is accepted")

	// Exactly ONE L-6 line reaches the chat, byte-exact.
	l6Count := 0
	require.Eventually(t, func() bool {
		for {
			out, got := addrDrainOutbound(f.bus)
			if !got {
				break
			}
			if out.Channel == connInst && out.ChatID == chat1931 &&
				out.Content == "Stopped. Your instruction was not run." {
				l6Count++
			}
		}
		return l6Count > 0
	}, 10*time.Second, 20*time.Millisecond, "R3-T5: the chat is told L-6")
	time.Sleep(300 * time.Millisecond)
	for {
		out, got := addrDrainOutbound(f.bus)
		if !got {
			break
		}
		if out.Channel == connInst && out.ChatID == chat1931 &&
			out.Content == "Stopped. Your instruction was not run." {
			l6Count++
		}
	}
	require.Equal(t, 1, l6Count,
		"R3-T5: the waiting instruction is dropped exactly once — one L-6 line (got %d)", l6Count)

	// The second instruction never runs and is never recorded.
	require.Never(t, func() bool { return p.count() > 1 },
		500*time.Millisecond, 50*time.Millisecond,
		"R3-T5: the dropped instruction's turn must never reach the provider")
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err)
	for _, e := range entries {
		require.False(t, strings.Contains(e.Content, r3t1SecondInstruction),
			"R3-T5: the dropped instruction is never recorded as a transcript entry")
	}
}
