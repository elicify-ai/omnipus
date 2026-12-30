// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// HO-14 (hands-on row): web chat, a long turn, `/stop-redirect <text>`, a
// second Stop at once. Pass when: the chat says
// "Stopped. Your instruction was not run."; no new turn. The amendment
// (spec 00a3b7086, FR-036, table L's L-6) adds: the line reaches the chat
// that typed the redirect, and nothing is written — no transcript entry
// (web path), no capture, no turn.
//
// This file pins the WEB CHAT half at the transcript store: exactly ONE
// saved system line with the row's wording, surviving a reload (a fresh
// store over the same data), no user entry with the dropped instruction,
// and no new turn. The tester's FAIL (uat-2043 tester/REPORT.md HO-14 row;
// validator attempt 6): the line was never shown or saved. On the broken
// head the line is only SENT to the chat as plain reply content — the web
// app drops it after a Stop and nothing saves it — so the transcript half
// here is red for exactly that reason.
//
// Arrange: the landed r3 window technique (stop_redirect_window_r3t1_test.go)
// — turn 1 holds inside an UNCANCELLABLE model call so the redirect's own
// Stop stays blocked and the registered window stays open; the person's Stop
// lands in it; ending turn 1's one call then lets both Stops resolve in a
// deterministic order. The only fake is the model edge.
import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

const (
	ho14LongTurnMessage = "HO14: write a 1500-word story about a lighthouse, in 10 numbered parts"
	ho14DropInstruction = "HO14 redirect: now only the lighthouse's last night, on one page"
	ho14PersonID        = "person-ho14"
)

// ho14StartWebRedirect issues a /stop-redirect on the web chat (the reply
// route the gateway frame states: "web") through the production entry, on a
// goroutine, and returns the outcome channel after the registration settle.
// The redirect registers its wait BEFORE its own Stop (stop_redirect_root.go),
// so once the wait is issued the window cannot close before this test acts:
// the redirect's own Stop is blocked inside turn A's uncancellable model call.
func ho14StartWebRedirect(t *testing.T, f *addrFixture, sessionID, instruction string) <-chan error {
	t.Helper()
	errCh := make(chan error, 1)
	go func() {
		errCh <- f.al.redirectOrdinarySession(context.Background(), sessionID, instruction, ho14PersonID, "web", "")
	}()
	time.Sleep(1 * time.Second) // the wait is registered; its own Stop is in flight (r3StartSecondRedirect's settle)
	return errCh
}

// T2 — HO-14: a web chat has a redirect waiting, and a second Stop is
// accepted. The transcript gets exactly ONE system line saying the
// instruction was not run, which survives a reload. No user entry with the
// instruction is saved and no new turn starts. The wording is the row's own
// (the tester brief's "Pass when" text = spec table L's L-6), pinned
// byte-exact.
func TestHO14_ASecondStopDropsTheWaitingInstructionAndSavesOneNotRunLine(t *testing.T) {
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newR3StopAwareProvider(t, f.al)

	// Turn A: the first redirect's instruction turn, holding in the model call.
	require.NoError(t, f.al.redirectOrdinarySession(context.Background(), m.ID, ho14LongTurnMessage, ho14PersonID, "web", ""),
		"arrange: the long turn starts")
	require.Eventually(t, func() bool { return p.count() > 0 },
		10*time.Second, 20*time.Millisecond, "arrange: turn A is inside the model call")

	// The redirect under test waits (registered) while turn A holds.
	redirectErr := ho14StartWebRedirect(t, f, m.ID, ho14DropInstruction)

	// The person's second Stop lands in the registered window; ending turn A's
	// one call then lets both Stops resolve in a deterministic order.
	stopErr := r3StopWithLingeringTurn(t, f, p, m, ho14PersonID, time.Now())
	require.NoError(t, stopErr, "the second Stop must be accepted")
	require.NoError(t, <-redirectErr, "the redirect's own Stop resolves once the lingering turn ends")

	// Fixture guard (both heads): the drop told the chat its line — FR-036's
	// delivery half, working before and after the fix (the r3t1 guard leg).
	require.Eventually(t, func() bool {
		for {
			out, ok := addrDrainOutbound(f.bus)
			if !ok {
				return false
			}
			if out.Channel == "webchat" && strings.Contains(out.Content, lineL6) {
				return true
			}
		}
	}, 10*time.Second, 20*time.Millisecond, "arrange guard: the drop told the chat the not-run line (FR-036)")

	store := f.al.GetSessionStore()
	entries, err := store.ReadTranscript(m.ID)
	require.NoError(t, err, "read the web chat's transcript")
	var saved []session.TranscriptEntry
	var userCopies []session.TranscriptEntry
	for _, e := range entries {
		if e.Type == session.EntryTypeSystem && strings.Contains(e.Content, lineL6) {
			saved = append(saved, e)
		}
		if e.Role == "user" && strings.Contains(e.Content, ho14DropInstruction) {
			userCopies = append(userCopies, e)
		}
	}
	require.Len(t, saved, 1,
		"HO-14: the transcript must hold exactly one saved system line saying the instruction was not run")
	require.Equal(t, lineL6, saved[0].Content,
		"HO-14: the row's wording, byte-exact (spec table L, line L-6)")
	require.Empty(t, userCopies,
		"HO-14: the dropped instruction must not be saved as a user entry")

	// It survives a reload: a fresh store over the same data reads it too.
	reloaded, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err, "arrange: open a fresh store for the reload read")
	closeLoopAndStoreAtCleanup(t, nil, reloaded)
	reloadedEntries, err := reloaded.ReadTranscript(m.ID)
	require.NoError(t, err, "read the reloaded transcript")
	reloadedSaved := 0
	for _, e := range reloadedEntries {
		if e.Type == session.EntryTypeSystem && strings.Contains(e.Content, lineL6) {
			reloadedSaved++
		}
	}
	require.Equal(t, 1, reloadedSaved,
		"HO-14: the not-run line must survive a reload — exactly one saved system line after re-reading from disk")

	// No new turn starts for the dropped instruction.
	require.Never(t, func() bool { return p.count() > 1 }, 1200*time.Millisecond, 100*time.Millisecond,
		"HO-14: no new turn may start for the dropped instruction")
	p.open() // let any stray holder unwind (none expected after the drop)
}

// T5, Main-web-chat half — HO-3/HO-14: the saved redirect instruction shows
// live as the person's bubble, exactly once, in the Main chat. On the
// broken head nothing publishes the saved entry on the web redirect's
// hand-over, so the person's instruction appears only after a reload (the
// HO-1/HO-3 tester note). The task-chat half lives in
// ho3_task_redirect_red_test.go.
func TestHO14_TheSavedRedirectInstructionShowsLiveInTheMainChat(t *testing.T) {
	f, deps := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	p := newR3StopAwareProvider(t, f.al)

	// Turn A holds inside the model call.
	require.NoError(t, f.al.redirectOrdinarySession(context.Background(), m.ID, ho14LongTurnMessage, ho14PersonID, "web", ""),
		"arrange: the long turn starts")
	require.Eventually(t, func() bool { return p.count() > 0 },
		10*time.Second, 20*time.Millisecond, "arrange: turn A is inside the model call")

	// The redirect under test hands off once turn A ends (no second Stop).
	redirectErr := ho14StartWebRedirect(t, f, m.ID, ho14DropInstruction)
	p.r3EndCall(0) // turn A ends → the wait hands the instruction over
	require.NoError(t, <-redirectErr, "the redirect hands the instruction over once the turn ends")
	require.Eventually(t, func() bool { return p.count() > 1 },
		10*time.Second, 20*time.Millisecond,
		"arrange: the instruction's own turn was admitted (the model was asked with it)")

	// Fixture guard (both heads): the instruction IS saved as the chat's user
	// entry — the hand-over's transcript write predates the fix.
	entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
	require.NoError(t, err, "read the Main chat's transcript")
	saved := 0
	for _, e := range entries {
		if e.Role == "user" && strings.Contains(e.Content, ho14DropInstruction) {
			saved++
		}
	}
	require.Equal(t, 1, saved, "arrange guard: the instruction is saved in the Main chat's transcript on both heads")

	// Oracle: the saved instruction published live, exactly once, as the
	// person's bubble.
	hits := 0
	deps.pmu.Lock()
	for _, e := range deps.published {
		if e.Role == "user" && strings.TrimSpace(e.Content) == ho14DropInstruction {
			hits++
		}
	}
	deps.pmu.Unlock()
	require.Equal(t, 1, hits,
		"HO-3/HO-14: the saved instruction must show live in the Main chat as the person's bubble, exactly once — not only after a reload")

	p.open() // let the handed-over turn answer and unwind
}
