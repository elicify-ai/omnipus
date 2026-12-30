package browser

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const wantUnseenTab = "A person has switched to another tab since you last looked (open now: %s). Nothing was done. Look at this page first, or go back to your tab with its tab_id."

type sharedLookFixture struct {
	w                         *parityWheel
	sid, aID, bID, aURL, bURL string
	a, b                      context.Context
}

func newSharedLookFixture(t *testing.T) sharedLookFixture {
	t.Helper()
	w := newSharedTypingPage(t)
	f := sharedLookFixture{w: w, sid: w.mgr.OperatorSessionID(), a: w.personTabCtx(t)}
	f.aURL = sharedTargetAddress(t, f.a)
	f.aID = testTabIDAt(w.mgr, f.sid, 0)
	require.NotEmpty(t, f.aID)
	f.bURL = a16PageServer(t).serveAt(t, "/look-at-b", sharedTypingPage)
	opened := sharedSuccessfulResult(t, f.agent(t, "browser_open_tab", map[string]any{"url": f.bURL}))
	f.bID, _ = opened["tab_id"].(string)
	require.NotEmpty(t, f.bID)
	f.b = w.personTabCtx(t)
	require.Equal(t, f.bURL, sharedTargetAddress(t, f.b))
	sharedSuccessfulResult(t, f.agent(t, "browser_switch_tab", map[string]any{"tab_id": f.aID}))
	read := sharedSuccessfulResult(t, f.agent(t, "browser_get_text", map[string]any{"selector": "#clicks"}))
	require.Equal(t, "0", read["text"], "last agent look is at untouched A")
	require.Equal(t, f.aURL, sharedTargetAddress(t, w.personTabCtx(t)))
	return f
}

func (f sharedLookFixture) agent(t *testing.T, tool string, args map[string]any) *tools.ToolResult {
	t.Helper()
	return f.w.exec(t, f.w.regAgent, parityTurnAgent, tool, args)
}

// Match the panel's two calls: switch the target, then mark user activity.
func (f sharedLookFixture) panelSwitch(t *testing.T, id, address string) {
	t.Helper()
	_, err := f.w.mgr.SwitchTabContext(context.Background(), f.sid, id)
	require.NoError(t, err)
	f.w.mgr.PersonActedInTabs(f.sid)
	require.Equal(t, address, sharedTargetAddress(t, f.w.personTabCtx(t)))
}

func sharedLookClickArgs() map[string]any { return map[string]any{"selector": "#start"} }

func sharedLookClicks(t *testing.T, tab context.Context) string {
	t.Helper()
	var value string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#clicks').value", &value)))
	return value
}

func requireSharedLookRefusal(t *testing.T, tool, address string, res *tools.ToolResult) {
	t.Helper()
	require.NotNil(t, res)
	assert.True(t, res.IsError, "the agent must be told the action was refused")
	assert.Nil(t, res.Deferred)
	assert.Equal(t, tool+": "+fmt.Sprintf(wantUnseenTab, address), res.ForLLM)
}

// Round 5 §15.1: both pages have the selector, so a wrong-target click is
// physically possible and the DOM counter can independently expose it.
func TestSharedClickRefusesAViewThePersonSwitchedTo(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	res := f.agent(t, "browser_click", sharedLookClickArgs())
	assert.Equal(t, "0", sharedLookClicks(t, f.a), "A received no click")
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "unseen B received no click")
	requireSharedLookRefusal(t, "browser_click", f.bURL, res)
}

// Round 5 §15.2: the first cancellation subscription is made when the
// click waits for quiet. Hold that subscription only until the actual
// panel switch finishes; the context is never canceled for the refusal.
func TestSharedClickRechecksTheViewAfterThePersonPause(t *testing.T) {
	f := newSharedLookFixture(t)
	f.w.mgr.PersonActedInTabs(f.sid) // Start a quiet interval while A is still selected.
	wait, resume := newSharedLookPause(t, sharedLookAgentContext())
	click := &ClickTool{res: newOperatorResolver(f.w.mgr)}
	finished := make(chan *tools.ToolResult, 1)
	go func() { finished <- click.ExecuteTool(wait, click, sharedLookClickArgs()) }()
	wait.await(t, finished)
	f.panelSwitch(t, f.bID, f.bURL)
	resume()
	res := sharedLookResult(t, finished)
	assert.Equal(t, "0", sharedLookClicks(t, f.a), "the interrupted plan did not click A")
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "the pending click did not fall through to B")
	requireSharedLookRefusal(t, "browser_click", f.bURL, res)
}

func sharedLookAgentContext() context.Context {
	ctx := tools.WithSessionKey(context.Background(), "webchat:parity-2306-agent")
	return tools.WithTurnID(ctx, parityTurnAgent)
}

// sharedLookPause observes and briefly holds the call's cancellation
// subscription. It is an execution barrier, not an alternative wait policy.
type sharedLookPause struct {
	context.Context
	waiting chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func newSharedLookPause(t *testing.T, ctx context.Context) (*sharedLookPause, func()) {
	t.Helper()
	p := &sharedLookPause{Context: ctx, waiting: make(chan struct{}), resume: make(chan struct{})}
	resume := sync.OnceFunc(func() { close(p.resume) })
	t.Cleanup(resume)
	return p, resume
}

func (p *sharedLookPause) Done() <-chan struct{} {
	// Ignore cancellation subscriptions made by the registry or by Chrome.
	// The switch must occur during the actual person wait, not merely during a tool call.
	var pcs [12]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, ".(*BrowserManager).waitForPerson") {
			p.once.Do(func() {
				close(p.waiting)
				<-p.resume
			})
			break
		}
		if !more {
			break
		}
	}
	return p.Context.Done()
}

func (p *sharedLookPause) await(t *testing.T, finished <-chan *tools.ToolResult) {
	t.Helper()
	select {
	case <-p.waiting:
	case res := <-finished:
		t.Fatalf("agent finished before reaching the waiting boundary: %s", res.ForLLM)
	case <-time.After(6 * time.Second):
		t.Fatal("agent did not reach the waiting boundary")
	}
}

func sharedLookResult(t *testing.T, finished <-chan *tools.ToolResult) *tools.ToolResult {
	t.Helper()
	select {
	case res := <-finished:
		return res
	case <-time.After(6 * time.Second):
		t.Fatal("agent did not return after the panel switch")
		return nil
	}
}

// Round 5 §15.4: visiting B and returning is not enough to refuse a click
// on still-seen A. A second switch to unseen B is the failing-first control.
func TestSharedClickStillWorksAfterThePersonSwitchesAwayAndBack(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	f.panelSwitch(t, f.aID, f.aURL)
	sharedSuccessfulResult(t, f.agent(t, "browser_click", sharedLookClickArgs()))
	require.Equal(t, "1", sharedLookClicks(t, f.a), "the agent is still acting on the page it saw")
	require.Equal(t, "0", sharedLookClicks(t, f.b))
	f.panelSwitch(t, f.bID, f.bURL)
	res := f.agent(t, "browser_click", sharedLookClickArgs())
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "remaining on B needs a look first")
	requireSharedLookRefusal(t, "browser_click", f.bURL, res)
}

// Round 5 §15.5: a screenshot is a real look. The unchanged click then
// works on B; one more switch without a look is the negative control.
func TestSharedScreenshotLetsTheAgentClickTheNewlySeenPage(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	picture := f.agent(t, "browser_screenshot", map[string]any{})
	require.False(t, picture.IsError, picture.ForLLM)
	require.Nil(t, picture.Deferred)
	shown := decodeFirstJSON(t, picture.ForLLM)
	require.Equal(t, f.bURL, shown["url"], "actual screenshot is of B")
	require.NotEmpty(t, picture.ArtifactTags, "the tool saved a picture")
	assert.Equal(t, fmt.Sprintf(sharedPersonReadNote, f.bURL), shown["person_acted"])
	sharedSuccessfulResult(t, f.agent(t, "browser_click", sharedLookClickArgs()))
	require.Equal(t, "1", sharedLookClicks(t, f.b), "a real look permits a real click in B")
	f.panelSwitch(t, f.aID, f.aURL)
	res := f.agent(t, "browser_click", sharedLookClickArgs())
	assert.Equal(t, "0", sharedLookClicks(t, f.a), "a switch after the screenshot needs a new look")
	requireSharedLookRefusal(t, "browser_click", f.aURL, res)
}
