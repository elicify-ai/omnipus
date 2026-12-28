package browser

// parity_s050_m90_read_test.go — S-050.6's missing half.
//
// Spec S-050.6 (browser-agent-parity-spec.md, 01b1e0c31): the server never
// answers the form; click "Send", then read. Not an error, M-89; the read is
// M-90; the form was sent once. The row's other run (Stop after 1 s, the call
// ends within 1 s) is TestA25_NeverAnsweringServer_DoneNotThereYet_StopEndsTheWait.
// This file is the follow-up read.
//
// M-90, message table: "the next page is still loading and isn't there yet.
// Nothing was done."
// M-89, message table: "This call was done, don't repeat it. The next page is
// still loading; your next call waits for it."
// FR-050: M-90 is what the next call says once its own limit has passed too.
// The read must come back by then, not hang on past the call's limit.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// m90NotThereYet is M-90 word for word (spec message table).
const m90NotThereYet = "the next page is still loading and isn't there yet. Nothing was done."

// m90ClockMargin is only the time the call needs to notice its own deadline
// and return. The limit is the browser's page timeout. FR-050: M-90 once
// that limit passes. A return a couple of milliseconds past the deadline is
// the clock, not a longer wait.
const m90ClockMargin = 500 * time.Millisecond

// m89DoneNotThereYet is M-89 word for word (spec message table).
const m89DoneNotThereYet = "This call was done, don't repeat it. The next page is still loading; your next call waits for it."

// TestParity_S050_6_FollowUpRead_M90_WithinTheCallLimit — after the click on a
// form whose server never answers, the follow-up read answers with M-90, and
// that read ends within the call's own limit (FR-050: the limit passes, then
// M-90). The click itself is not an error (M-89) and the form was sent once.
func TestParity_S050_6_FollowUpRead_M90_WithinTheCallLimit(t *testing.T) {
	registry, mgr := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	turn, stop := context.WithCancel(testsBaseAgentCtx("s050-6-read"))

	a25Nav(t, registry, turn, s, "/form25?to=/never25")
	answerCh := make(chan *tools.ToolResult, 1)
	go func() {
		answerCh <- registry.Execute(turn, "browser_click", map[string]any{"selector": "#send"})
	}()
	time.Sleep(1200 * time.Millisecond) // the form has gone out; the page has not come
	stopBegan := time.Now()
	stop()

	var click *tools.ToolResult
	select {
	case click = <-answerCh:
		require.Less(t, time.Since(stopBegan), time.Second,
			"S-050.6: Stop ends the click within 1 s; took %s", time.Since(stopBegan))
	case <-time.After(10 * time.Second):
		t.Fatal("S-050.6: the click did not end within 10 s of Stop")
	}
	require.False(t, click.IsError, "S-050.6: the click is not an error; got: %s", click.ForLLM)
	got := decodeFirstJSON(t, click.ForLLM)
	require.Equal(t, m89DoneNotThereYet, got["page_change"],
		"S-050.6: M-89 word for word; got: %s", click.ForLLM)
	a25ArrivedOnce(t, s, "/never25")

	// The follow-up read is a new call. The page is still not there.
	readTurn := testsBaseAgentCtx("s050-6-follow-up")
	readCh := make(chan *tools.ToolResult, 1)
	readBegan := time.Now()
	go func() {
		readCh <- registry.Execute(readTurn, "browser_get_text", map[string]any{"selector": "body"})
	}()
	limit := mgr.PageTimeout()
	var read *tools.ToolResult
	select {
	case read = <-readCh:
	case <-time.After(limit + time.Second):
		t.Fatalf("S-050.6: the follow-up read did not end when its limit passed (limit %s, still running after %s)",
			limit, time.Since(readBegan).Round(time.Millisecond))
	}
	require.LessOrEqual(t, time.Since(readBegan), limit+m90ClockMargin,
		"S-050.6 / FR-050: the follow-up read ends when the call's own limit passes (plus %s to return); took %s, limit %s",
		m90ClockMargin, time.Since(readBegan), limit)
	require.True(t, read.IsError, "S-050.6: M-90 is a refusal (nothing was done); got: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, m90NotThereYet,
		"S-050.6: the follow-up read is M-90 word for word; got: %s", read.ForLLM)
	require.Equal(t, 1, s.arrivals("/never25"),
		"S-050.6: the form was sent once; the read must not send it again")
}
