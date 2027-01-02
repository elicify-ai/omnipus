package browser

// parity_s017_own_tabs_test.go — FR-017 (row 17) "Own tabs while a person
// drives", the acceptance-level scenarios S-017.1 to S-017.5, S-017.7,
// S-017.10, S-017.12, S-017.13 and S-017.14.
//
// Whole-program rows (S-017.6, S-017.8, .9, .11, .15–.21) live in pkg/agent
// and pkg/gateway per the spec's level table and are NOT this file's:
// S-017.6 (the per-turn deferral counter) and S-017.8 (a person's message
// frees the wheel and forgets the three refusals) are rows about the TURN
// engine's ledger, and they are written in pkg/agent
// (browser_deferral_counter_test.go).
//
// Harness: ONE manager, TWO tool registries — the agent's registry resolves
// every call as a chat session (the package's standard fixedResolver), the
// person's registry resolves as the workspace operator. The person "holds
// the wheel" through mgr.Live().TakeControl on the operator's tab set —
// the same seam the package's control-gate tests use. Every call on either
// side carries its role's TURN id: the own set belongs to a turn (ADR-085),
// and a call without one could never close it.
//
// RED shape: today the person-driving refusal is the live-view deferral
// text (not M-67), open_tab is the escape hatch with its own rules, and the
// list payload has two groups, not three.

import (
	"context"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityWheel is one agent-with-a-driving-person harness: the person's
// registry (workspace operator), the agent's registry (a chat session), and
// the person's wheel.
type parityWheel struct {
	regAgent  *tools.ToolRegistry
	regPerson *tools.ToolRegistry
	mgr       *BrowserManager
	capture   *CaptureSession
	frameTS   uint32
}

// The three roles' turn ids. The own set belongs to a TURN (ADR-085), so
// every call carries its role's id — the agent's own tab set, the counter's
// ledger and the closing of both key off it. context.Background() has none,
// and a call without one could never close its set.
const (
	parityTurnAgent  = "parity-turn-agent-2306"
	parityTurnPerson = "parity-turn-person-2306"
	parityTurnHelper = "parity-turn-helper-2306"
)

func newParityWheel(t *testing.T) *parityWheel {
	t.Helper()
	return newParityWheelWithConfig(t, parityCfg(t))
}

// newControlParityWheel is for tests that actually send live person input.
func newControlParityWheel(t *testing.T) *parityWheel {
	t.Helper()
	cfg := parityCfg(t)
	cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true
	return newParityWheelWithConfig(t, cfg)
}

func newParityWheelWithConfig(t *testing.T, cfg BrowserConfig) *parityWheel {
	t.Helper()
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	mgr, err := NewBrowserManager(cfg, ssrf)
	require.NoError(t, err)
	mgr.key = testKey
	t.Cleanup(mgr.Shutdown)

	w := &parityWheel{mgr: mgr}
	w.regAgent = tools.NewToolRegistry()
	require.NoError(t, RegisterTools(w.regAgent, newFixedResolver(mgr), true, t.TempDir(), true))
	w.regPerson = tools.NewToolRegistry()
	require.NoError(t, RegisterTools(w.regPerson, newOperatorResolver(mgr), true, t.TempDir(), true))
	return w
}

// exec runs a tool by name for one of the harness's roles, the way that
// role's call arrives: through registry.ExecuteWithContext with its own
// session key, owner and TURN id.
func (w *parityWheel) exec(t *testing.T, reg *tools.ToolRegistry, turn, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	return parityToolCall(context.Background(), reg, turn, name, parityArgs(t, args))
}

func parityToolCall(ctx context.Context, reg *tools.ToolRegistry, turn, name string, args map[string]any) *tools.ToolResult {
	role := "agent"
	switch turn {
	case parityTurnPerson:
		role = "person"
	case parityTurnHelper:
		role = "helper"
	}
	owner := ""
	if turn == parityTurnPerson {
		owner = "parity-person"
	}
	ctx = tools.WithSessionKey(ctx, "webchat:parity-2306-"+role)
	ctx = tools.WithSessionOwner(ctx, owner)
	return reg.ExecuteWithContext(tools.WithTurnID(ctx, turn), name, args, "", "", nil)
}

// --- S-017.2/.3's person-side instrument (Live().Input plus
// CaptureSession.CommitFrameBoundary typed as the person;
// the page's own frame counter gives the rate; helpers after the issue-695
// trial, 695/logs/zz_trial_695_test.go.txt — no new seam needed). --------

// personCaptureReady does personTakeWheel's setup WITHOUT taking the wheel:
// the live view attach, the capture session, the first frame transition.
// An S-049 row uses it so the person's own input path (personInput) is
// ready while the wheel is still free, and only the mid-action take is
// timed.
func (w *parityWheel) personCaptureReady(t *testing.T) {
	t.Helper()
	sid := sessionKey(testKey, TabOwnerWorkspace())
	live := w.mgr.Live()
	err := live.Attach(sid, "person",
		func(string) {}, func([]Tab, int) {})
	require.NoError(t, err, "the person's panel attaches")
	cs, err := NewCaptureSessionWithDeps(w.mgr, "parity", &fakeRelay{}, nil, nil)
	require.NoError(t, err, "the person's capture session starts")
	t.Cleanup(cs.Stop)
	// The harness's own input path reads the capture through w.capture
	// (personInput's frame-state loop), which crashed there on a nil
	// capture because only mgr.captures was set. Store it.
	w.capture = cs
	w.mgr.captureMu.Lock()
	if w.mgr.captures == nil {
		w.mgr.captures = map[string]*CaptureSession{}
	}
	w.mgr.captures[sid] = cs
	w.mgr.captureMu.Unlock()
	_, first, err := w.mgr.activeTargetSnapshot(sid)
	require.NoError(t, err, "the active tab is known")
	_, err = cs.BeginFrameTransition(string(first), 800, 600, 1)
	require.NoError(t, err, "the first frame transition begins")
	require.NoError(t, live.RefreshCaptureFrameContext(context.Background(), sid, cs))
}

// personInput sends one live input as the person, committing a frame
// boundary when the capture is between frames (the trial's retry loop).
func (w *parityWheel) personInput(t *testing.T, in LiveInput) {
	t.Helper()
	sid := sessionKey(testKey, TabOwnerWorkspace())
	deadline := time.Now().Add(10 * time.Second)
	for {
		f := w.capture.FrameState()
		if !f.Ready && f.Generation > 0 {
			w.frameTS += 3000
			w.capture.CommitFrameBoundary(f.Generation, f.TargetID, w.frameTS)
			f = w.capture.FrameState()
		}
		err := w.mgr.Live().Input(sid, "person", in)
		if err == nil {
			return
		}
		if !IsBenignLiveInputError(err) || time.Now().After(deadline) {
			t.Fatalf("the person's %s input failed: %v (frame %+v)", in.Kind, err, f)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// personTypes types text into the page as the person, letter batch by
// letter batch (the spec's pace: 20 letters per second).
func (w *parityWheel) personTypes(t *testing.T, text string) {
	t.Helper()
	w.personInput(t, LiveInput{Kind: "text", Text: text})
}

// personActivityClick sends an actual click on the page's margin.
func (w *parityWheel) personActivityClick(t *testing.T) {
	t.Helper()
	if w.capture == nil {
		w.personCaptureReady(t)
	}
	w.personClickAt(t, 1, 1)
}

// personClickAt clicks the person's pointer at page coordinates.
func (w *parityWheel) personClickAt(t *testing.T, x, y float64) {
	t.Helper()
	for _, kind := range []string{"mouse_down", "mouse_up"} {
		w.personInput(t, LiveInput{Kind: kind, X: x, Y: y, HasXY: true, Button: "left"})
	}
}

// TestParity_S017_12_ChromeRestartNoExtraTab verifies that the person can
// read their normal tab through the same manager after real Chrome dies.
func TestParity_S017_12_ChromeRestartNoExtraTab(t *testing.T) {
	srv := parityPages(t)
	cfg := parityCfgProfile(t, t.TempDir())
	// A fresh normal set lands on this page; no old target identity or URL is
	// promised to survive a Chrome crash.
	cfg.StartPageURL = srv.MainURL("/keys")
	coord := NewBrowserCoordinator(t.TempDir(), cfg)
	t.Cleanup(coord.Shutdown)

	// Count only successful real launches, not probes or calls to a fake.
	launch := coord.pipeLauncher
	var startsMu sync.Mutex
	var starts []*exec.Cmd
	coord.pipeLauncher = func(ctx context.Context, path string, options pipeLaunchConfig) (*pipeLaunchResult, error) {
		result, err := launch(ctx, path, options)
		if err == nil && result != nil && result.cmd != nil && result.cmd.Process != nil {
			startsMu.Lock()
			starts = append(starts, result.cmd)
			startsMu.Unlock()
		}
		return result, err
	}
	launched := func() []*exec.Cmd {
		startsMu.Lock()
		defer startsMu.Unlock()
		return append([]*exec.Cmd(nil), starts...)
	}

	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	mgr, err := NewBrowserManager(cfg, ssrf)
	require.NoError(t, err)
	mgr.AttachSharedChrome(coord, testKey)
	t.Cleanup(mgr.Shutdown)
	regPerson := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regPerson, newOperatorResolver(mgr), true, t.TempDir(), true))
	w := &parityWheel{regPerson: regPerson, mgr: mgr}

	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "initial navigation failed: %s", res.ForLLM)
	require.Contains(t, w.targetURLs(t), srv.MainURL("/keys"), "premise: the person's page is really in Chrome")

	first := launched()
	require.Len(t, first, 1, "exactly one real Chrome started before the crash")
	firstPID := first[0].Process.Pid
	require.Positive(t, firstPID)
	require.Equal(t, firstPID, coord.PID(), "the coordinator owns the Chrome this test will kill")
	firstRoot, ok := coord.RootContext()
	require.True(t, ok)
	firstBrowser := chromedp.FromContext(firstRoot).Browser
	require.NotNil(t, firstBrowser)
	t.Logf("Chrome start 1: pid=%d", firstPID)
	require.NoError(t, first[0].Process.Kill(), "kill only the test coordinator's first real Chrome")

	// The coordinator must see Chrome's lost pipe and launch a new process.
	require.Eventually(t, func() bool {
		select {
		case <-firstBrowser.LostConnection:
		default:
			return false
		}
		commands := launched()
		if len(commands) != 2 {
			return false
		}
		coord.mu.Lock()
		ready := coord.launched && coord.rootCtx != nil && coord.rootCtx.Err() == nil
		coord.mu.Unlock()
		return ready && coord.PID() == commands[1].Process.Pid && coord.PID() != firstPID
	}, 30*time.Second, 500*time.Millisecond, "the coordinator starts a second real Chrome after the first connection dies")
	second := launched()
	require.Len(t, second, 2, "Chrome must have started twice, not merely returned a non-error answer")
	require.NotEqual(t, firstPID, second[1].Process.Pid)
	t.Logf("Chrome start 2: pid=%d; successful real starts=%d", second[1].Process.Pid, len(second))

	root, ok := coord.RootContext()
	require.True(t, ok)
	browser := chromedp.FromContext(root).Browser
	require.NotNil(t, browser)
	require.NotSame(t, firstBrowser, browser, "the recovered pipe belongs to the second Chrome")
	// Reconnect the person's normal set as the live panel does. Read the page
	// itself: !IsError on a gated navigation is not evidence of recovery.
	connectCtx, cancelConnect := context.WithTimeout(context.Background(), mgr.PageTimeout())
	defer cancelConnect()
	personCtx, err := mgr.SessionContext(connectCtx, mgr.OperatorSessionID())
	require.NoError(t, err, "the person's normal set is usable again through the same manager")
	readCtx, cancelRead := context.WithTimeout(personCtx, 5*time.Second)
	defer cancelRead()
	location, err := chromedp.Run(readCtx, chromedp.Location())
	require.NoError(t, err, "the person's recovered page answers a real browser read")
	require.Equal(t, srv.MainURL("/keys"), location, "the normal set reached its configured recovery page")
	value, err := chromedp.Run(readCtx, chromedp.Value("#in"))
	require.NoError(t, err)
	require.Equal(t, "hello", value, "the recovered normal page really loaded the test fixture")
	state, personTabs, active, err := mgr.ListTabsState(mgr.OperatorSessionID())
	require.NoError(t, err)
	require.Equal(t, TabStateOpen, state, "the person's normal set is restored")
	require.Len(t, personTabs, 1)
	require.Equal(t, 0, active)

	require.Len(t, launched(), 2, "restoring the person's set must not launch a third Chrome")
}

// secondAgentRegistry builds a registry for a SECOND chat of the same agent:
// its resolver addresses another transcript's tab set on the same manager,
// the way two chats of one agent are two tab-set owners (key_test.go's
// TestTabs_OwnerKeyIsTranscriptNotRouting).
func secondAgentRegistry(t *testing.T, w *parityWheel, chat string) *tools.ToolRegistry {
	t.Helper()
	owner, err := TabOwnerSession(chat)
	require.NoError(t, err)
	reg := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(reg, &fixedResolver{mgr: w.mgr, key: testKey, owner: owner},
		true, t.TempDir(), true))
	return reg
}

// TestParity_S017_16_TwoChatsSameAgentIsolated verifies that two chats
// with the same agent list and act only on their own normal tabs.
func TestParity_S017_16_TwoChatsSameAgentIsolated(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	regB := secondAgentRegistry(t, w, "parity-chat-b-2306")

	// Each chat opens its own tab before the workspace tab exists.
	res := w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "chat A opens its normal tab; got: %s", res.ForLLM)
	require.Equal(t, "this_chat_session", decodeJSON(t, res.ForLLM)["tab_set"])
	res = w.exec(t, regB, parityTurnHelper, "browser_open_tab", map[string]any{"url": srv.MainURL("/b")})
	require.False(t, res.IsError, "chat B opens its normal tab; got: %s", res.ForLLM)
	require.Equal(t, "this_chat_session", decodeJSON(t, res.ForLLM)["tab_set"])
	res = w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "the workspace tab opens after both chat tabs; got: %s", res.ForLLM)

	// B lists its tabs: its own /b is there, A's /a is not.
	res = w.exec(t, regB, parityTurnHelper, "browser_list_tabs", map[string]any{})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "/b", "B sees its own tab")
	require.NotContains(t, res.ForLLM, "/a", "B must not see A's tab")

	// B reads without switching: its own tab is the active one, and it never
	// shows A's page. A call names an element to read (selector "body").
	res = w.exec(t, regB, parityTurnHelper, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "This is B.", "B reads its own tab")
	require.NotContains(t, res.ForLLM, "Page A", "B never reads A's tab")

	// B attempts to close the second tab in A's set by its ID.
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": srv.MainURL("/a")})
	require.False(t, res.IsError, "chat A opens a second normal tab; got: %s", res.ForLLM)
	before, _, err := w.mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Len(t, before, 2, "premise: index 1 belongs to A")
	require.Equal(t, 1, before[1].Index)
	res = w.exec(t, regB, parityTurnHelper, "browser_close_tab", map[string]any{"tab_id": before[1].ID})
	// The row's oracle is that A's tabs survive it.
	require.NotNil(t, res, "the close answered at all")
	after, _, err := w.mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Equal(t, before, after, "B cannot close or replace A's tab")

	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "A's tab survives everything B did; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Page A", "A's page is intact")

	// Ending A's turn does not disturb B's normal tab.
	w.mgr.EndTurn(parityTurnAgent)
	res = w.exec(t, regB, parityTurnHelper, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "the second turn's tab is still there and answers; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "This is B.", "the second turn's own page")
}

// TestParity_S017_17_AgentAndHelperEachInTheirOwnTab checks that concurrent
// typing in two normal tab sets never writes into the other set.
func TestParity_S017_17_AgentAndHelperEachInTheirOwnTab(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	const helperChat = "parity-helper-2306"
	regHelper := secondAgentRegistry(t, w, helperChat)

	// Establish both normal tab sets before a workspace tab can take the calls.
	for _, side := range []struct {
		reg  *tools.ToolRegistry
		turn string
	}{{w.regAgent, parityTurnAgent}, {regHelper, parityTurnHelper}} {
		res := boundedParityTabCall(t, side.reg, side.turn, "browser_open_tab", map[string]any{"url": srv.MainURL("/form")})
		require.False(t, res.IsError, "%s must open its own tab; got: %s", side.turn, res.ForLLM)
		require.Equal(t, "this_chat_session", decodeJSON(t, res.ForLLM)["tab_set"], side.turn)
	}
	res := boundedParityTabCall(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": srv.MainURL("/keys")})
	require.False(t, res.IsError, "the workspace page must open after both chats; got: %s", res.ForLLM)

	results := typeInTwoParityTabs(t, w.regAgent, regHelper)
	for i, result := range results {
		require.False(t, result.IsError, "chat %d must type successfully; got: %s", i, result.ForLLM)
	}
	helperOwner, err := TabOwnerSession(helperChat)
	require.NoError(t, err)
	for i, sid := range []string{testSessionID, sessionKey(testKey, helperOwner)} {
		tab, tabErr := w.mgr.activeTabContext(sid)
		require.NoError(t, tabErr, "chat %d must still have its original active tab", i)
		value, readErr := readParityTabField(t.Context(), tab)
		require.NoError(t, readErr, "chat %d: read #f-name from its own tab within 20 seconds", i)
		require.Equal(t, parityTabTexts[i], value, "text must not cross into another tab set")
	}
}

// S-017.20 has MOVED to pkg/agent (browser_agent_deleted_reload_test.go): the row is about the
// reload of the configuration that deleting an agent triggers, and that
// seam is the agent loop's (loop_wire.go's prune pass), not a parity-wheel
// seam — and the reload must keep the workspace's
// running browser, its tabs and the person's wheel, while the deleted
// agent's own tab goes. Ending the turn here covered only the second half.

// targetURLs lists every page target's URL in the shared Chrome, read on
// the browser's own CDP connection through the person's set (the set that
// survives the rows' turn ends) — the oracle surface for "no tab stays"
// and "the person's tab is unchanged".
func (w *parityWheel) targetURLs(t *testing.T) []string {
	t.Helper()
	ctx := w.personTabCtx(t)
	browser := chromedp.FromContext(ctx).Browser
	require.NotNil(t, browser, "the browser's own CDP connection")
	listCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := cdp.Call(listCtx, browser, target.GetTargets, target.GetTargetsParams{})
	require.NoError(t, err, "Chrome's target list")
	urls := make([]string, 0, len(res.TargetInfos))
	for _, ti := range res.TargetInfos {
		if ti.Type == "page" {
			urls = append(urls, ti.URL)
		}
	}
	return urls
}

// TestParity_S017_15_OtherAgentSeesAndReachesNothing verifies that another
// agent in a different chat cannot list or close the first chat's normal tabs.
func TestParity_S017_15_OtherAgentSeesAndReachesNothing(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	workspace := w.mgr.OperatorSessionID()
	operatorTabs, _, err := w.mgr.ListTabs(workspace)
	require.NoError(t, err)
	require.Empty(t, operatorTabs, "premise: the person's group has no page yet")

	a := srv.MainURL("/a")
	wantIDs := make([]string, 0, 2)
	for range 2 {
		opened := w.exec(t, w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": a})
		require.False(t, opened.IsError, "agent A's normal tab opens: %s", opened.ForLLM)
		body := decodeToolJSON(t, opened)
		require.Equal(t, "this_chat_session", body["tab_set"])
		id, ok := body["tab_id"].(string)
		require.True(t, ok, "the open result names the tab")
		require.NotEmpty(t, id)
		wantIDs = append(wantIDs, id)
	}
	require.NotEqual(t, wantIDs[0], wantIDs[1], "A opened two distinct tabs")
	before, _, err := w.mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Len(t, before, 2, "premise: both tabs belong to A's chat")
	for i, tab := range before {
		require.Equal(t, wantIDs[i], tab.ID)
		require.Equal(t, a, tab.URL)
	}

	regB := secondAgentRegistry(t, w, "parity-agent-b-2306")
	checkHidden := func() *tools.ToolResult {
		listed := w.exec(t, regB, parityTurnAgent2, "browser_list_tabs", map[string]any{})
		require.False(t, listed.IsError, "got: %s", listed.ForLLM)
		require.NotContains(t, listed.ForLLM, "/a", "B sees none of A's tabs; got: %s", listed.ForLLM)
		for _, id := range wantIDs {
			require.NotContains(t, listed.ForLLM, id, "B must not see either of A's tab IDs")
		}
		return listed
	}
	checkHidden()

	personPage := srv.MainURL("/keys")
	res := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": personPage})
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	stillA, _, err := w.mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Equal(t, before, stillA, "opening the workspace page does not move A's tabs")
	listed := checkHidden()
	require.Contains(t, listed.ForLLM, personPage, "B can see the workspace page, not A's private group")

	// B names the second tab in A's set. It must refuse both actions.
	for _, tool := range []string{"browser_switch_tab", "browser_close_tab"} {
		res = w.exec(t, regB, parityTurnAgent2, tool, map[string]any{"tab_id": before[1].ID})
		require.NotNil(t, res, "%s answered", tool)
		require.True(t, res.IsError, "%s must not act in A's chat", tool)
		require.Equal(t, tool+": That tab is no longer open. List the tabs again.", res.ForLLM)
	}
	after, _, err := w.mgr.ListTabs(testSessionID)
	require.NoError(t, err)
	require.Equal(t, before, after, "B's close did not alter A's tabs")
	res = w.exec(t, w.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"selector": "body"})
	require.False(t, res.IsError, "A's tab survives everything B did; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "Page A", "A's page is intact")
}
