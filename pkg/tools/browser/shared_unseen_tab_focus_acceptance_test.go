package browser

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 5 §15.14: let a real screenshot bind A, then stall Chrome's
// foreground command for B. When the screenshot returns, the agent can
// already tell that a person used the front tab; it did not photograph B.
func TestSharedScreenshotReportsPersonSwitchBeforeChromeForegroundReturns(t *testing.T) {
	f := newSharedLookFixture(t)
	ctx, resumeShot := newSharedLookPause(t, sharedLookAgentContext())
	shot := &sharedScreenshotBound{sharedLookPause: ctx}
	photographed := make(chan *tools.ToolResult, 1)
	go func() { photographed <- f.w.regAgent.ExecuteWithContext(shot, "browser_screenshot", nil, "", "", nil) }()
	ctx.await(t, photographed)

	focusing, finishFocus := make(chan struct{}), make(chan struct{})
	enteredFocus := sync.OnceFunc(func() { close(focusing) })
	resumeFocus := sync.OnceFunc(func() { close(finishFocus) })
	defer resumeFocus()
	m := f.w.mgr
	m.mu.Lock()
	m.tabFocusFn = func(tab context.Context, actions ...tabAction) error {
		for _, action := range actions {
			if isPlainCommand(action, page.BringToFront.Method) {
				enteredFocus()
				select {
				case <-finishFocus:
				case <-tab.Done():
					return tab.Err()
				}
				break
			}
		}
		return runTab(tab, actions...)
	}
	m.mu.Unlock()
	switched := make(chan error, 1)
	go func() {
		_, err := m.SwitchTabContext(context.Background(), f.sid, f.bID)
		if err == nil {
			m.PersonActedInTabs(f.sid)
		}
		switched <- err
	}()
	select {
	case <-focusing:
	case err := <-switched:
		t.Fatalf("switch finished before reaching Chrome foreground: %v", err)
	case <-time.After(6 * time.Second):
		t.Fatal("the panel did not ask Chrome to put B in front")
	}
	resumeShot()
	out := sharedLookResult(t, photographed)
	select {
	case err := <-switched:
		t.Fatalf("the switch finished before the screenshot returned: %v", err)
	default:
	}
	require.False(t, out.IsError, out.ForLLM)
	body := decodeFirstJSON(t, out.ForLLM)
	require.Equal(t, f.aURL, body["url"], "the in-flight screenshot really returned A, not B")
	require.NotEmpty(t, out.ArtifactTags)
	note, _ := body["person_acted"].(string)
	assert.Contains(t, note, "open now: "+f.bURL, "the agent is told about B without waiting for Chrome foreground")
	resumeFocus()
	select {
	case err := <-switched:
		require.NoError(t, err)
	case <-time.After(6 * time.Second):
		t.Fatal("the switch did not return after foreground was released")
	}
}

// Once the real screenshot has resolved its target, the normal browser
// call binds cancellation to it. Pause that boundary without faking an image.
type sharedScreenshotBound struct{ *sharedLookPause }

func (p *sharedScreenshotBound) Done() <-chan struct{} {
	var pcs [16]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, ".startTabCallAtOnce") {
			p.once.Do(func() { close(p.waiting); <-p.resume })
			break
		}
		if !more {
			break
		}
	}
	return p.Context.Done()
}
