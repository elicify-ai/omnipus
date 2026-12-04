// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// R3-T1 (be-report.md Round 3, cr-1 window 1; the #2043 race fix 477f0d47a):
// a person's Stop accepted RIGHT AFTER the second redirect's own StopSession
// returned — while that redirect waits for the chat's current turn to end —
// drops the waiting instruction: the chat is told exactly table-L's L-6 line,
// the instruction is never recorded as a transcript entry, no capture is
// admitted, and its turn never runs.
//
// Oracle: the be-report R3-T1 row + spec 00a3b7086 table L (L-6,
// "Stopped. Your instruction was not run.", byte-exact), never this code.
// Arrange (all real flows, bound1931 fixture): the FIRST redirect runs and
// holds inside the model call (the chat's current turn); the SECOND redirect
// stops it, registers its wait and returns; a person's Stop on return lands
// inside the closed window; opening the gate ends the first turn, the wait
// observes the stop, and the second instruction must be dropped.
//
// Red proof: FAILS at 477f0d47a^ — the pre-fix flow never sees a Stop in
// this window, so the second instruction RUNS (a second provider call) and
// no L-6 line is sent; PASSES at 9fc9e8118.
import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/steer"
)

const (
	r3t1FirstInstruction  = "R3T1 first instruction: summarise the inbox"
	r3t1SecondInstruction = "R3T1 second instruction: this one is dropped by the Stop"
	r3t1FirstAnswer       = "the first instruction's answer"
)

func TestR3T1_StopDuringTheRedirectWaitDropsTheInstructionWithL6(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := provider1931(t, f.al, r3t1FirstAnswer)

	// Redirect #1: waits (the chat is idle), claims, and runs — the gated
	// provider holds it as the chat's current turn.
	msg1, err := f.al.ordinaryRedirectMessage(m.ID, r3t1FirstInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg1, 10*time.Second)
	r1AwaitProvider(t, p, 0) // turn 1 is inside the model call

	// Redirect #2: its own Stop stops turn 1, registers the pending wait,
	// and returns with the wait armed.
	msg2, err := f.al.ordinaryRedirectMessage(m.ID, r3t1SecondInstruction, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	go f.al.continueOrdinaryAfterStop(context.Background(), msg2, 10*time.Second)

	// A person's Stop accepted right after the second redirect returned:
	// inside the window the fix closes.
	_, stopErr := f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "person-r3t1"},
	})
	require.NoError(t, stopErr, "the person's Stop must be accepted")

	// Turn 1 ends; the wait observes the stop and the later Stop's mark.
	p.open(0)

	// L-6, byte-exact, one message on the redirect's own route.
	require.Eventually(t, func() bool {
		for {
			out, got := addrDrainOutbound(f.bus)
			if !got {
				return false
			}
			if out.Channel == connInst && out.ChatID == chat1931 &&
				out.Content == "Stopped. Your instruction was not run." {
				return true
			}
		}
	}, 10*time.Second, 20*time.Millisecond, "R3-T1 / table L: the chat is told L-6, byte-exact")

	// The second instruction's turn never runs: the provider was called
	// once (turn 1), never for the dropped instruction.
	require.Never(t, func() bool { return len(p.Requests()) > 1 },
		500*time.Millisecond, 50*time.Millisecond,
		"R3-T1: the dropped instruction's turn must never reach the provider")

	// No capture, and the instruction is never recorded as a transcript
	// entry of the redirected session.
	require.Equal(t, 0, pendingR2RegistryCount(f.al),
		"R3-T1: the dropped ending leaves no pending-registry entry")
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err)
	for _, e := range entries {
		require.False(t, strings.Contains(e.Content, r3t1SecondInstruction),
			"R3-T1: the dropped instruction is never recorded as a transcript entry")
	}
}
