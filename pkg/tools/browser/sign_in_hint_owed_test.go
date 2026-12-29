package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// activeTab returns the one tab of the test.
func (s *signInTest) activeTab(t *testing.T) context.Context {
	t.Helper()
	s.mgr.mu.Lock()
	defer s.mgr.mu.Unlock()
	for _, session := range s.mgr.sessions {
		if tab := session.active(); tab != nil {
			return tab.ctx
		}
	}
	t.Fatal("no tab is open")
	return nil
}

// The browser can't take a question back, so a page that owes an answer gets no new one.
func TestSignInHint_APageThatOwesAnAnswerIsNotAskedAgain(t *testing.T) {
	s := newSignInTest(t, "")
	s.openWithEmbedded(t, "")
	s.read(t, context.Background())
	s.silence(t, 10*time.Second)
	s.read(t, context.Background())

	tab := s.activeTab(t)
	frames := attachedFrames.ofTab(chromedp.FromContext(tab).Target)
	require.Len(t, frames, 1)
	require.True(t, frames[0].unanswered.Load(), "the page owes an answer")
	fastest := time.Minute
	for range 5 {
		start := time.Now()
		asks, err := lookForSignIn(parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID), s.mgr, tab)
		fastest = min(fastest, time.Since(start))
		require.NoError(t, err)
		require.Equal(t, 1, asks.leftOut)
	}
	require.Less(t, fastest, hintEmbeddedTime, "whoever asks the page waits for all of this time")
	require.Eventually(t, func() bool { return !frames[0].unanswered.Load() }, 30*time.Second, 50*time.Millisecond)
}

// Nothing stays behind when the turn ends while the page still gives no answer.
func TestSignInHint_TheEndOfTheTurnTakesEverythingBack(t *testing.T) {
	for name, seenBefore := range map[string]bool{"seen before": true, "never seen": false} {
		t.Run(name, func(t *testing.T) {
			s := newSignInTest(t, "")
			s.openWithEmbedded(t, "")
			if seenBefore {
				s.read(t, context.Background())
			}
			s.silence(t, time.Minute)
			target := chromedp.FromContext(s.activeTab(t)).Target
			s.read(t, context.Background())
			frames := attachedFrames.ofTab(target)
			require.Len(t, frames, 1)
			require.Equal(t, seenBefore, frames[0].unanswered.Load())

			start := time.Now()
			s.mgr.EndTurn(parityTurnID)
			require.Less(t, time.Since(start), embeddedPageTimeout-hintEmbeddedTime, "the turn doesn't wait for the page")
			require.Empty(t, attachedFrames.ofTab(target))
			require.Eventually(t, func() bool { return !frames[0].unanswered.Load() }, 5*time.Second, 20*time.Millisecond,
				"nobody waits for the page any more")
		})
	}
}

// A call that needs what is in the embedded page gives it all of its time, also when
// the look for a sign-in began to connect to it a moment before.
func TestSignInHint_TheNextCallKeepsItsTime(t *testing.T) {
	s := newSignInTest(t, "")
	s.openWithEmbedded(t, "")
	s.silence(t, time.Minute)
	res := s.chat(t, context.Background(), "browser_evaluate", pageCalls["browser_evaluate"])
	require.Empty(t, res.Hint)
	time.Sleep(time.Second)
	res, took := s.withoutLine(t, "browser_snapshot", pageCalls["browser_snapshot"])
	require.Contains(t, res.ForLLM, noAnswer)
	require.GreaterOrEqual(t, took, embeddedPageTimeout-50*time.Millisecond)
}
