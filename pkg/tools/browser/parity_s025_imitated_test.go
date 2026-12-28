package browser

// parity_s025_imitated_test.go — FR-025 (row 25), "Imitated answers", the
// acceptance-level scenarios S-025.1 to S-025.7.
//
// Spec oracles (spec §"FR-025 (row 25) Imitated answers"):
//   - a matching request is not sent; the page gets the given answer;
//     `fail: true` is "no connection";
//   - the mark belongs to the LOADED PAGE, not to the rules: a page loaded,
//     or given any answer, while rules were active stays marked until it is
//     loaded again without rules — also after `answers: []`, after a
//     handover, and in the next turn;
//   - every browser result about such a page carries
//     `imitated_answers: <number>`;
//   - `url` is checked first (FR-042): an imitated answer does not make a
//     refused address usable.
//
// Instruments: the /imitated fixture fetches /api/basket on load and on its
// button, and records every answer it shows (kind "basket", the answer
// text); the real endpoint records its arrivals (kind "request"), so a test
// can prove a request did NOT arrive. The page's own #basket text is read
// directly in Chrome.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityTurnAgent2 is the SECOND turn of the same agent (S-025.7's "the next
// turn").
const parityTurnAgent2 = "parity-turn-agent-2-2306"

// basketRule is the imitated answer every row uses: /api/basket answers
// {"items":2}, the spec's S-025.1 body.
func basketRule() map[string]any {
	return map[string]any{"address": "*/api/basket*", "body": `{"items":2}`}
}

// waitBasketAnswer waits until the page records the answer it shows in
// #basket, and returns that answer text.
func waitBasketAnswer(t *testing.T, srv *browserpages.Server, base int) string {
	t.Helper()
	var answer string
	require.Eventually(t, func() bool {
		of := srv.Of("basket")
		if len(of) <= base {
			return false
		}
		text, _ := of[len(of)-1].Det["answer"].(string)
		answer = text
		return answer != ""
	}, 10*time.Second, 20*time.Millisecond, "the page never recorded what /api/basket answered")
	return answer
}

// basketShownIn reads the given tab set's #basket text directly in Chrome.
// The read is bounded: an unbounded chromedp.Text on a set whose tab does
// not hold the page stalls until the row's whole deadline, so a
// wrong-set mistake must fail fast instead.
func basketShownIn(t *testing.T, w *parityWheel, sid string) string {
	t.Helper()
	ctx, err := w.mgr.Session(sid)
	require.NoError(t, err, "the tab set exists in Chrome")
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	text, err := chromedp.Run(readCtx, chromedp.Text("#basket"))
	require.NoError(t, err, "reading #basket directly")
	return text
}

// basketShown reads the set the wheel's calls act in. A call that carries no
// tab of its own works in the SESSION's set — the resolver hands every
// ordinary call TabOwnerSession(transcript session id) as its home set
// (register.go's ManagerFor doc) — so the imitated page lives there. A
// turn-owned set exists only for tabs the agent opened for itself with
// browser_open_tab, and none of these rows opens one: reading the turn set
// asked Chrome for a set that never existed, and the read failed with "your
// own tab is gone".
func basketShown(t *testing.T, w *parityWheel) string {
	t.Helper()
	return basketShownIn(t, w, testSessionID)
}

// TestParity_S025_1_ImitatedBasketOnBroken: navigate to /broken with the
// spec's rule — the page shows the imitated body ({"items":2}, "2 items"),
// the server got no such request, and the result says imitated_answers: 1.
// The /broken fixture fetches /api/basket while loading and shows the
// answer BODY in #basket on purpose (4f706d459), so the spec's oracle is
// readable; nothing is recorded on /broken, so the body is read directly in
// Chrome.
func TestParity_S025_1_ImitatedBasketOnBroken(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	baseRequests := len(srv.Of("request"))
	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     srv.MainURL("/broken"),
		"answers": []any{basketRule()},
	})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	// The page shows 2 items. No Fatal inside the condition (Eventually
	// runs it in its own goroutine); the loud Equal follows on the test
	// goroutine, in the set the wheel's calls act in — the session's set
	// (see basketShown).
	sid := testSessionID
	require.Eventually(t, func() bool {
		ctx, err := w.mgr.Session(sid)
		if err != nil {
			return false
		}
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		text, err := chromedp.Run(readCtx, chromedp.Text("#basket"))
		return err == nil && text == `{"items":2}`
	}, 10*time.Second, 20*time.Millisecond,
		"the page never showed the imitated body")
	require.Equal(t, `{"items":2}`, basketShown(t, w),
		"the page shows 2 items: the imitated body")

	// The server got no such request: no arrival recorded in this window.
	for _, r := range srv.Of("request")[baseRequests:] {
		require.NotEqual(t, "/api/basket", r.Page,
			"a matching request must not be sent; got an arrival: %+v", r)
	}

	// The result says imitated_answers: 1 (the notes are merged into the
	// result's JSON as fields, result_notes.go::withNotes).
	require.EqualValues(t, 1, decodeJSON(t, res.ForLLM)["imitated_answers"],
		"the navigate result itself says imitated_answers: 1; got: %s", res.ForLLM)
}

// TestParity_S025_2_FailRuleShowsNoConnection: navigate /imitated with a
// `fail: true` rule for /api/basket — the page shows its own "no
// connection" text, and the server got no such request.
func TestParity_S025_2_FailRuleShowsNoConnection(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	baseRequests := len(srv.Of("request"))
	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     srv.MainURL("/imitated"),
		"answers": []any{map[string]any{"address": "*/api/basket*", "fail": true}},
	})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	answer := waitBasketAnswer(t, srv, 0)
	require.Equal(t, "no connection", answer,
		"the page shows its own no-connection text; got: %q", answer)
	require.Equal(t, "no connection", basketShown(t, w),
		"#basket itself shows it too")

	// The server got no such request: no arrival recorded in this window.
	for _, r := range srv.Of("request")[baseRequests:] {
		require.NotEqual(t, "/api/basket", r.Page,
			"a matching request must not be sent; got an arrival: %+v", r)
	}
}

// TestParity_S025_3_EmptyAnswersStillMarkedThenReal: a rule was active on
// /imitated; `answers: []` removes the rules, the READ is still marked,
// then opening the address again shows the real answer without a mark.
func TestParity_S025_3_EmptyAnswersStillMarkedThenReal(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     srv.MainURL("/imitated"),
		"answers": []any{basketRule()},
	})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, `{"items":2}`, waitBasketAnswer(t, srv, 0),
		"the page got the imitated body")
	require.Contains(t, res.ForLLM, "imitated_answers",
		"the navigate result itself is marked; got: %s", res.ForLLM)

	// answers: [] removes the rules (a navigate may carry answers without a
	// url and so stands still).
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate",
		map[string]any{"answers": []any{}})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	// The read is still marked: the mark belongs to the loaded page.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text",
		map[string]any{"selector": "#basket"})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "imitated_answers",
		"still marked after answers: []; got: %s", res.ForLLM)

	// Open the address again: the real answer, without a mark.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{"url": srv.MainURL("/imitated")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, `{"error":"basket gone"}`, waitBasketAnswer(t, srv, 1),
		"the real answer arrived this time")
	require.NotContains(t, res.ForLLM, "imitated_answers",
		"the reload without rules is not marked; got: %s", res.ForLLM)
}

// TestParity_S025_4_RefusedAddressWithRuleSaysM50: navigate to a refused
// address with a rule for it — M-50, and no imitated page: the url is
// checked first, and an imitated answer does not make a refused address
// usable. The address is 10.0.0.1, one the protection refuses outright:
// a made-up name like refused.example is refused by the NAME check, not
// by the protection, and the row would pass for the wrong reason
// (S-025.4).
func TestParity_S025_4_RefusedAddressWithRuleSaysM50(t *testing.T) {
	parityPages(t)
	w := newParityWheel(t)

	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     "http://10.0.0.1/secret",
		"answers": []any{map[string]any{"address": "*10.0.0.1*", "body": "you made it"}},
	})
	require.True(t, res.IsError, "the navigate must be refused; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "refused by the address protection",
		"M-50, never another reason; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "10.0.0.1", "M-50 names the address")
	require.NotContains(t, res.ForLLM, "imitated_answers",
		"no imitated page exists; got: %s", res.ForLLM)
}

// TestParity_S025_5_MarkSurvivesHandover: a rule was active and the page is
// loaded; `answers: []`, the page not loaded again; a person takes the wheel
// and gives it back; the read is still marked.
func TestParity_S025_5_MarkSurvivesHandover(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     srv.MainURL("/imitated"),
		"answers": []any{basketRule()},
	})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	marked := waitBasketAnswer(t, srv, 0)
	require.Equal(t, `{"items":2}`, marked, "premise: the page holds the imitated body")

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate",
		map[string]any{"answers": []any{}})
	require.False(t, res.IsError, "got: %s", res.ForLLM)

	// The person takes the wheel and gives it back.
	w.personTakeWheel(t)
	w.giveWheelBack(t)

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text",
		map[string]any{"selector": "#basket"})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "imitated_answers",
		"still marked after the handover; got: %s", res.ForLLM)
}

// TestParity_S025_6_PersonReloadSeesRealAnswer: a rule active; a person
// takes the wheel and RELOADS — while they hold the wheel the rules do not
// apply to what they themselves load, so the page is loaded again without
// rules and the person sees the real answer. The reload is the person's own
// act on the live view: the input path's "reload" on the set they hold, as
// the panel sends it. A browser_navigate through a person-side registry is
// NOT that: while the person holds the wheel the control gate defers every
// action on the set they hold (the gate asks the set, not the sender), and a
// person never sends tool calls at all — the deferred navigate loaded
// nothing and no answer ever arrived.
func TestParity_S025_6_PersonReloadSeesRealAnswer(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     srv.MainURL("/imitated"),
		"answers": []any{basketRule()},
	})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, `{"items":2}`, waitBasketAnswer(t, srv, 0), "premise: imitated first")

	// The person takes the wheel over the set the page lives in (the wheel's
	// calls act in the session's set — see basketShown) and reloads its
	// active tab through the live input path.
	sid := testSessionID
	live := w.mgr.Live()
	_, err := live.Attach(sid, "person",
		func(string) {}, func(bool) {}, func([]Tab, int) {})
	require.NoError(t, err, "the person's panel attaches to the set")
	require.True(t, live.TakeControl(sid, "person"), "the person took the wheel")
	require.NoError(t, live.Input(sid, "person", LiveInput{Kind: "reload"}),
		"the person's reload input")

	// The page is loaded again while the person drives: the real answer,
	// no rules — and the tab they drive shows it.
	require.Equal(t, `{"error":"basket gone"}`, waitBasketAnswer(t, srv, 1),
		"the person's reload got the real answer")
	require.Equal(t, `{"error":"basket gone"}`,
		basketShownIn(t, w, sid),
		"the person sees the real answer in the tab they drive")

	// The wheel goes back: the hold and the stand-down it caused end.
	live.ReleaseControl(sid, "person")
	live.ReleaseAllStoodDown()

	// The mark-gone-after-a-clean-load side of the spec is S-025.3's and
	// S-025.7's oracle; this row's subject is the person's own reload.
}

// TestParity_S025_7_MarkSurvivesTurnEnd: /imitated shows an imitated answer;
// the turn ends (the rules go with it); the next turn reads the page — the
// same page, not loaded again: imitated contents, still marked; then it
// opens the address again and gets the real answer without a mark.
func TestParity_S025_7_MarkSurvivesTurnEnd(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     srv.MainURL("/imitated"),
		"answers": []any{basketRule()},
	})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, `{"items":2}`, waitBasketAnswer(t, srv, 0), "premise: imitated first")

	// The turn ends: the rules hold only until the turn ends.
	w.mgr.EndTurn(parityTurnAgent)

	// The next turn reads the same page, not loaded again. The read's text
	// is decoded first: ForLLM is JSON, so the body's quotes arrive escaped
	// and a literal Contains can never match them (S-025.7).
	res = w.exec(t, w.regAgent, parityTurnAgent2, "browser_get_text",
		map[string]any{"selector": "#basket"})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
	require.Contains(t, text, `{"items":2}`,
		"the imitated contents are still what the page shows; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "imitated_answers",
		"still marked in the next turn; got: %s", res.ForLLM)

	// Then it opens the address again: the real answer, without a mark.
	res = w.exec(t, w.regAgent, parityTurnAgent2, "browser_navigate", map[string]any{"url": srv.MainURL("/imitated")})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Equal(t, `{"error":"basket gone"}`, waitBasketAnswer(t, srv, 1),
		"the real answer after the re-open")
	require.NotContains(t, res.ForLLM, "imitated_answers",
		"the fresh load is not marked; got: %s", res.ForLLM)
	require.False(t, strings.Contains(basketShown(t, w), `"items":2`),
		"the page really reloaded to the real answer")
}

// TestParity_S025_8_RuleMatchingNothing_ImitatedAnswersZero: navigate to /a
// with a rule for an address the page never asks for — the page is loaded
// while rules are active, so it stays marked, and its result says
// imitated_answers: 0 (spec S-025.8; FR-025: "0 is shown too", so an
// unmarked result can never hide behind a missing field).
//
// Planted mistake: a page that got no imitated answer is not marked at all
// (the field missing), or the field shows a number other than the real 0.
func TestParity_S025_8_RuleMatchingNothing_ImitatedAnswersZero(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)

	// The rule matches /api/basket; /a fetches nothing, so no request ever
	// meets it.
	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_navigate", map[string]any{
		"url":     srv.MainURL("/a"),
		"answers": []any{basketRule()},
	})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the navigation must succeed; got: %s", res.ForLLM)

	require.EqualValues(t, 0, decodeJSON(t, res.ForLLM)["imitated_answers"],
		"the result says imitated_answers: 0 — the page is marked, zero answers imitated (spec S-025.8); got: %s", res.ForLLM)
}
