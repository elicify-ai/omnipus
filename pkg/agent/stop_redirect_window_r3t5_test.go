// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T5 (be-report.md Round 3, sfh-3): a repeat Stop on an already-stopped
// session while a redirect waits is COUNTED AS ACCEPTED — it drops the
// waiting instruction exactly once (L-6, byte-exact, one message) and the
// second Stop is itself accepted without error.
//
// Oracle: the be-report R3-T5 row + spec 00a3b7086 table L, never this code.
// Arrange: the R3-T1 double-redirect shape (redirect #1 running inside the
// model call, redirect #2 waiting); the person presses Stop twice in quick
// succession — the second press is the repeat on an already-(being-)
// stopped session. Both must be accepted; the waiting instruction is
// dropped once.
//
// Red proof: FAILS at 477f0d47a^ (no machinery sees any Stop in the wait:
// no L-6 at all, and the second instruction runs), PASSES at 9fc9e8118.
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
	p := provider1931(t, f.al, r3t1FirstAnswer)

	msg1, err := f.al.ordinaryRedirectMessage(m.ID, r3t1FirstInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg1, 10*time.Second)
	r1AwaitProvider(t, p, 0) // turn 1 held inside the model call

	msg2, err := f.al.ordinaryRedirectMessage(m.ID, r3t1SecondInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg2, 10*time.Second)

	// The person presses Stop twice: the second press is the repeat.
	person := steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t5"}
	for i := 0; i < 2; i++ {
		_, stopErr := f.al.StopSession(context.Background(), StopRequest{
			SessionID: m.ID,
			By:        person,
		})
		require.NoError(t, stopErr, "R3-T5: every Stop press is accepted (press %d)", i+1)
	}

	p.open(0) // turn 1 ends; the wait observes the stop and the drop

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
	require.Never(t, func() bool { return len(p.Requests()) > 1 },
		500*time.Millisecond, 50*time.Millisecond,
		"R3-T5: the dropped instruction's turn must never reach the provider")
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err)
	for _, e := range entries {
		require.False(t, strings.Contains(e.Content, r3t1SecondInstruction),
			"R3-T5: the dropped instruction is never recorded as a transcript entry")
	}
}
