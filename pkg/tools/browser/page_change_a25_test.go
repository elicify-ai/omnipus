package browser

// page_change_a25_test.go — A25: a page change
// that has begun is waited for. Playwright 1.61.1's rule; the measured defect:
// after a click that sends a form, the next
// call read the OLD page in 5 to 8 of 10 cases, and a page opened right after
// was overtaken by the form's page in 7 to 8 of 10.
//
// The oracles are A25's rule, never the code:
//   1. an announced page change of the main page during an action (click, key,
//      typing, dropdown, script, a step of browser_steps) is waited for before
//      the page is read or used again — until the new page is there, or it
//      turns out to be a download, an empty answer or a "leave this page?"
//      dialog, or Stop, at most the call's own limit;
//   2. no announced change: no wait and no extra command;
//   3. the action itself has happened: if the new page is not there within the
//      limit, the answer says the action was done and the page is not there
//      yet — never a failed action (the agent would send the form twice);
//   4. a page that moves on by itself later (a timer) cannot be foreseen;
//   5. browser_navigate naming the real address has its own test, it is not asserted here.
//
// The product part is page_change.go.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// The fixture pages' own words — they only make the states tellable; what the
// rows expect comes from A25.
const (
	a25FormMarker  = "The form page is still here."
	a25SlowMarker  = "The slow page answered."
	a25OtherMarker = "The other page is the tab's page."
)

// a25Server serves the A25 pages. POST targets record their arrival before
// anything else, so "the form was sent exactly once" is countable even when
// the answer never comes.
type a25Server struct {
	url string

	mu    sync.Mutex
	hits  map[string]int
	srv   *httptest.Server
	stage chan struct{} // the never-answering target blocks on it
}

func a25NewServer(t *testing.T) *a25Server {
	t.Helper()
	s := &a25Server{hits: map[string]int{}, stage: make(chan struct{})}
	mux := http.NewServeMux()

	form := func(to string) string {
		return "<html><body><p>" + a25FormMarker + "</p>" +
			`<form method="post" action="` + to + `">` +
			`<input name="who" value="a25"><button id="send" type="submit">Send</button></form>` +
			"</body></html>"
	}
	mux.HandleFunc("/form25", func(w http.ResponseWriter, r *http.Request) {
		to := r.URL.Query().Get("to")
		if to == "" {
			to = "/slow25"
		}
		fmt.Fprint(w, form(to))
	})
	mux.HandleFunc("/other25", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body><p>"+a25OtherMarker+"</p></body></html>")
	})
	// A page with a beforeunload handler: its leave button raises the
	// "leave this page?" dialog (A25 rule 1's dialog branch).
	mux.HandleFunc("/dialog25", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body><p>"+a25FormMarker+"</p>"+
			`<button id="leave" onclick="location.href='/slow25'">Leave</button>`+
			`<script>window.addEventListener('beforeunload', function (e) {`+
			`e.preventDefault(); e.returnValue = 'leave this page?'; });</script>`+
			"</body></html>")
	})
	// A page whose button stays put: no navigation is announced (A25 rule 2).
	mux.HandleFunc("/static25", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body><p>Nothing changed on this page.</p>"+
			`<button id="noop" onclick="document.getElementById('seen').textContent='clicked'">`+
			"Do nothing</button><p id=\"seen\"></p></body></html>")
	})
	// A page whose button opens an alert; and one that opens a confirm.
	// Neither navigates: the press has gone out and the page answers with a
	// dialog (A28).
	mux.HandleFunc("/alert25", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body><p>Nothing changed on this page.</p>"+
			`<button id="ring" onclick="alert('Ready?')">Ring</button></body></html>`)
	})
	mux.HandleFunc("/confirm25", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body><p>Nothing changed on this page.</p>"+
			`<button id="ask" onclick="confirm('Sure?')">Ask</button></body></html>`)
	})
	// arrive records a POST arrival; the path key is the count's.
	arrive := func(path string) {
		s.mu.Lock()
		s.hits[path]++
		s.mu.Unlock()
	}
	mux.HandleFunc("/slow25", func(w http.ResponseWriter, r *http.Request) {
		arrive("/slow25")
		time.Sleep(400 * time.Millisecond) // A25's measured shape: the answer comes late
		fmt.Fprint(w, "<html><body><p>"+a25SlowMarker+"</p></body></html>")
	})
	mux.HandleFunc("/never25", func(w http.ResponseWriter, r *http.Request) {
		arrive("/never25")
		<-s.stage // never answers
	})
	mux.HandleFunc("/dl25", func(w http.ResponseWriter, r *http.Request) {
		arrive("/dl25")
		w.Header().Set("Content-Disposition", `attachment; filename="a25.txt"`)
		fmt.Fprint(w, "a25 download")
	})
	mux.HandleFunc("/20425", func(w http.ResponseWriter, r *http.Request) {
		arrive("/20425")
		w.WriteHeader(http.StatusNoContent) // an empty answer: the page stays
	})

	s.srv = httptest.NewServer(mux)
	s.url = s.srv.URL
	t.Cleanup(s.srv.Close)
	t.Cleanup(func() { close(s.stage) }) // unblocks a hung handler at test end
	return s
}

// arrivals reads the recorded arrivals of a POST target.
func (s *a25Server) arrivals(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// a25ArrivedOnce waits up to 2 s for exactly one recorded arrival and then
// re-checks after a pause: exactly once, never twice (A25 rule 3's reason —
// a failed action would make the agent send the form a second time).
func a25ArrivedOnce(t *testing.T, s *a25Server, path string) {
	t.Helper()
	require.Eventually(t, func() bool { return s.arrivals(path) == 1 },
		2*time.Second, 20*time.Millisecond, "exactly one arrival of %s", path)
	time.Sleep(150 * time.Millisecond) // a late duplicate would land here
	require.Equal(t, 1, s.arrivals(path), "%s was reached again — the form was sent twice", path)
}

// a25Nav drives browser_navigate under ctx and fails the test on an error.
func a25Nav(t *testing.T, registry *tools.ToolRegistry, ctx context.Context, s *a25Server, path string) {
	t.Helper()
	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": s.url + path})
	require.False(t, res.IsError, "navigate to %s must succeed: %s", path, res.ForLLM)
}

// a25Read drives browser_get_text over the whole body and returns the answer.
func a25Read(t *testing.T, registry *tools.ToolRegistry, ctx context.Context) *tools.ToolResult {
	t.Helper()
	return mustGetTool(t, registry, "browser_get_text").Execute(ctx,
		map[string]any{"selector": "body"})
}

// (a) A25 rule 1: after a click that sends a form, the next call reads the NEW
// page — the announced change is waited for. Ten rounds: every round reads the
// slow page, 10 of 10 (the measured defect read the old page in 5 to 8 of 10).
func TestA25_ClickThenReadAtOnce_ReadsTheNewPage_TenOfTen(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a25-read")

	for round := 1; round <= 10; round++ {
		a25Nav(t, registry, ctx, s, "/form25")
		res := mustGetTool(t, registry, "browser_click").Execute(ctx,
			map[string]any{"selector": "#send"})
		require.False(t, res.IsError, "round %d: the form click is an action that happened: %s", round, res.ForLLM)

		read := a25Read(t, registry, ctx)
		require.False(t, read.IsError, "round %d: the read must succeed: %s", round, read.ForLLM)
		require.Contains(t, read.ForLLM, a25SlowMarker,
			"round %d of 10: the announced change is waited for, so the read at once sees the "+
				"NEW page (A25 rule 1); got: %s", round, read.ForLLM)
	}
}

// (b) A25 rules 1 and 3: the click sends the form (announced change), the
// navigate to another address still runs — the tab ends THERE, and the server
// got the form exactly once. (Rule 5's naming of the overtaken navigate has its
// own test and is not asserted here.)
func TestA25_ClickThenNavigate_FormArrivesOnce_TabEndsAtTheAddress(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a25-nav")

	a25Nav(t, registry, ctx, s, "/form25")
	res := mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#send"})
	require.False(t, res.IsError, "the form click is an action that happened: %s", res.ForLLM)

	res = mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": s.url + "/other25"})
	require.NotNil(t, res)

	read := a25Read(t, registry, ctx)
	require.False(t, read.IsError, "the read must succeed: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, a25OtherMarker,
		"the tab ends at the navigated address (A25(b)); got: %s", read.ForLLM)
	a25ArrivedOnce(t, s, "/slow25")
}

// a25StepRunner runs steps the way an agent's call does: through the
// registry, under the step's own limit.
type a25StepRunner struct{ registry *tools.ToolRegistry }

func (r *a25StepRunner) CheckStep(string, map[string]any) (ToolPermission, string) {
	return ToolPermitted, ""
}

func (r *a25StepRunner) RunStep(limit context.Context, tool string, args map[string]any) StepResult {
	res := r.registry.ExecuteWithContext(limit, tool, args, "", "", nil)
	return StepResult{Result: res, Text: func(int) string { return res.ForLLM }}
}

// PersonWrote: no person's message waits in this row — the steps run alone.
func (r *a25StepRunner) PersonWrote() bool { return false }

// (c) A25 rule 1 names "a step of browser_steps" as an action: a click step's
// announced change is waited for, so the read step that follows sees the new
// page (FR-022: the steps run in order, the last result is complete).
func TestA25_StepsClickThenRead_ReadSeesTheNewPage(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a25-steps")

	a25Nav(t, registry, ctx, s, "/form25")
	ctx = WithStepRunner(ctx, &a25StepRunner{registry: registry})
	res := mustGetTool(t, registry, "browser_steps").Execute(ctx,
		map[string]any{"steps": []any{
			map[string]any{"tool": "browser_click",
				"arguments": map[string]any{"selector": "#send"}},
			map[string]any{"tool": "browser_get_text",
				"arguments": map[string]any{"selector": "body"}},
		}})
	require.False(t, res.IsError, "the two steps must succeed: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, a25SlowMarker,
		"the read step sees the NEW page: a step's announced change is waited for (A25 rule 1); got: %s", res.ForLLM)
}

// (d) The wait ends when the change turns out to be a download or an empty
// answer (A25 rule 1): the page that stayed is used again, with no long wait
// — the click does not sit out its whole 15 s limit for an answer that has
// resolved itself. The 5 s bound is the load-tolerant reading of "no long
// wait": the run's calm click time is well under a second.
func TestA25_DownloadAnswer_TheStayingPageIsUsed(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a25-dl")

	a25Nav(t, registry, ctx, s, "/form25?to=/dl25")
	start := time.Now()
	res := mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#send"})
	require.Less(t, time.Since(start), 5*time.Second,
		"the change resolved as a download: no long wait (A25 rule 1); took %s", time.Since(start))
	require.False(t, res.IsError, "the action happened: %s", res.ForLLM)

	read := a25Read(t, registry, ctx)
	require.False(t, read.IsError, "the read must succeed: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, a25FormMarker,
		"the next call works on the page that stayed (A25(d)); got: %s", read.ForLLM)
	a25ArrivedOnce(t, s, "/dl25")
}

func TestA25_EmptyAnswer204_TheStayingPageIsUsed(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a25-204")

	a25Nav(t, registry, ctx, s, "/form25?to=/20425")
	start := time.Now()
	res := mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#send"})
	require.Less(t, time.Since(start), 5*time.Second,
		"the change resolved as an empty answer: no long wait (A25 rule 1); took %s", time.Since(start))
	require.False(t, res.IsError, "the action happened: %s", res.ForLLM)

	read := a25Read(t, registry, ctx)
	require.False(t, read.IsError, "the read must succeed: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, a25FormMarker,
		"the next call works on the page that stayed (A25(d)); got: %s", read.ForLLM)
	a25ArrivedOnce(t, s, "/20425")
}

// (e) A25 rules 1 and 3: the server never answers. The click is reported as
// DONE, the page as not there yet — never a failed action, and the form was
// sent exactly once. Stop ends the wait at once (rule 1's Stop branch), so
// the row cancels the turn after a second and expects the answer within 1 s
// of the Stop itself (setup excluded), as the spec allows.
func TestA25_NeverAnsweringServer_DoneNotThereYet_StopEndsTheWait(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	turn, stop := context.WithCancel(testsBaseAgentCtx("a25-never"))

	a25Nav(t, registry, turn, s, "/form25?to=/never25")
	// The way agents call it: through the registry, where the page_change
	// field is added to the answer.
	answerCh := make(chan *tools.ToolResult, 1)
	go func() {
		answerCh <- registry.Execute(turn, "browser_click",
			map[string]any{"selector": "#send"})
	}()
	time.Sleep(1200 * time.Millisecond) // the wait is running
	started := time.Now()
	stop() // the Stop

	var res *tools.ToolResult
	select {
	case res = <-answerCh:
		require.Less(t, time.Since(started), time.Second,
			"Stop ends the wait at once, inside the 1 s the spec allows, measured from the Stop (A25 rule 1); took %s", time.Since(started))
	case <-time.After(10 * time.Second):
		t.Fatal("Stop did not end the wait: no answer within 10 s")
	}

	require.False(t, res.IsError,
		"A25 rule 3: never a failed action — the agent would send the form twice; got: %s", res.ForLLM)
	m := decodeFirstJSON(t, res.ForLLM)
	require.Equal(t,
		"This call was done, don't repeat it. The next page is still loading; your next call waits for it.",
		m["page_change"],
		"A25 rule 3, the text word for word, in the page_change field; got: %s", res.ForLLM)
	a25ArrivedOnce(t, s, "/never25")
}

// (g) A25 rule 1's dialog branch: the wait ends at a "leave this page?"
// dialog; after it is ACCEPTED, browser_handle_dialog waits for the page that
// comes — so the next read shows the new page.
func TestA25_AcceptedLeaveDialog_NextReadShowsTheNewPage(t *testing.T) {
	registry, mgr := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a25-dialog")

	a25Nav(t, registry, ctx, s, "/dialog25")
	res := mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#leave"})
	require.NotNil(t, res)
	// The click is an action that happened; whether its own answer names the
	// dialog or resolves at it is the wait's wording, not this row's oracle.
	require.False(t, res.IsError, "the leave click is an action that happened: %s", res.ForLLM)

	// The dialog is recorded on the tab (waited on the RECORDED state, never
	// a sleep, as the dialog e2e file does).
	var dlg *PendingDialog
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if d := mgr.PendingDialogOn(testSessionID); d != nil {
			dlg = d
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	require.NotNil(t, dlg, "the leave this page? dialog is recorded on the tab within 10 s")

	res = mustGetTool(t, registry, "browser_handle_dialog").Execute(ctx,
		map[string]any{"accept": true})
	require.False(t, res.IsError, "accepting the dialog must succeed: %s", res.ForLLM)

	read := a25Read(t, registry, ctx)
	require.False(t, read.IsError, "the read must succeed: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, a25SlowMarker,
		"after an accepted leave dialog the next read shows the new page (A25); got: %s", read.ForLLM)
}

// (h) A28: once the press has gone out and
// the page opens a dialog (alert, confirm), the click ends at once as done,
// no error. The result names the dialog (kind and text) and says that
// browser_handle_dialog answers it; it never says "retry" — the click has
// happened. The 5 s bound is the load-tolerant reading of "at once" (the
// same bound A25(f) uses for "no wait").
func TestA28_ClickOpensAlert_TheClickIsDone(t *testing.T) {
	a28DialogRow(t, "/alert25", "#ring", "alert", "Ready?")
}

// (i) A28, the confirm kind.
func TestA28_ClickOpensConfirm_TheClickIsDone(t *testing.T) {
	a28DialogRow(t, "/confirm25", "#ask", "confirm", "Sure?")
}

// a28DialogRow is the one A28 row body for both kinds.
func a28DialogRow(t *testing.T, page, button, kind, text string) {
	t.Helper()
	registry, mgr := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a28-" + kind)

	a25Nav(t, registry, ctx, s, page)
	start := time.Now()
	res := mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": button})
	elapsed := time.Since(start)
	require.False(t, res.IsError, "the click is done, no error (A28); got: %s", res.ForLLM)
	require.Less(t, elapsed, 5*time.Second,
		"the click ends at once when the page opens the dialog; took %s", elapsed)
	require.Contains(t, res.ForLLM, kind, "the result names the dialog's kind; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, text, "the result names the dialog's text; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "browser_handle_dialog",
		"the result says browser_handle_dialog answers it; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "retry",
		"it never says retry: the click has happened (A28); got: %s", res.ForLLM)

	// The dialog is recorded on the tab, so the next call can answer it.
	require.Eventually(t, func() bool {
		return mgr.PendingDialogOn(testSessionID) != nil
	}, 10*time.Second, 25*time.Millisecond, "the dialog is recorded on the tab")
}

// (f) A25 rule 2: a click WITHOUT an announced page change stays quick — no
// wait, no extra command. The 3 s bound is the load-tolerant ceiling for "no
// wait" (the run's calm click time is well under a second; the loaded-machine
// snapshot find saw 1.26 s once); the WAIT case is (a)'s row, not this one.
func TestA25_NoPageChange_StaysQuick(t *testing.T) {
	registry, _ := testsBaseRealChromeRegistry(t)
	s := a25NewServer(t)
	ctx := testsBaseAgentCtx("a25-quick")

	a25Nav(t, registry, ctx, s, "/static25")
	start := time.Now()
	res := mustGetTool(t, registry, "browser_click").Execute(ctx,
		map[string]any{"selector": "#noop"})
	require.False(t, res.IsError, "a stay-put click must succeed: %s", res.ForLLM)
	require.Less(t, time.Since(start), 3*time.Second,
		"no announced change: no wait (A25 rule 2); took %s", time.Since(start))

	read := a25Read(t, registry, ctx)
	require.False(t, read.IsError, "the read must succeed: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, "Nothing changed on this page.",
		"the same page is still the one being read (A25 rule 2); got: %s", read.ForLLM)
}
