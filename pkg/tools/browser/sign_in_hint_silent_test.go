package browser

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// openWithEmbedded opens a page around an embedded page of another website that has a
// login. The embedded page stops answering when the test says so. It returns the
// website of the embedded page.
func (s *signInTest) openWithEmbedded(t *testing.T, more string) (site string) {
	t.Helper()
	inner := strings.Replace(s.pages.serveAt(t, "/embedded", "<!doctype html>"+loginForm+`<script>
onmessage = (e) => {
  parent.postMessage('busy', '*');
  setTimeout(() => { for (const end = Date.now() + e.data; Date.now() < end;) {} }, 0);
};</script>`), "127.0.0.1", "localhost", 1)
	s.open(t, `<title>Shop</title><script>onmessage = () => { document.title = 'busy'; };</script><iframe src="`+inner+`"></iframe>`+more)
	return strings.TrimSuffix(inner, "/embedded")
}

// withoutLine runs the tool alone, so nothing looks for a sign-in after it.
func (s *signInTest) withoutLine(t *testing.T, name string, args map[string]any) (*tools.ToolResult, time.Duration) {
	t.Helper()
	tool, ok := s.registry.Get(name)
	require.True(t, ok, name)
	ctx := parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID)
	start := time.Now()
	res := tool.Execute(ctx, parityArgs(t, args))
	took := time.Since(start)
	require.False(t, res.IsError, "%s: %s", name, res.ForLLM)
	return res, took
}

// silence makes the embedded page stop answering for so long.
func (s *signInTest) silence(t *testing.T, long time.Duration) {
	t.Helper()
	s.withoutLine(t, "browser_evaluate", map[string]any{
		"js": fmt.Sprintf("frames[0].postMessage(%d, '*'); 'x'", long.Milliseconds()),
	})
	require.Eventually(t, func() bool {
		res, _ := s.withoutLine(t, "browser_evaluate", map[string]any{"js": "document.title"})
		return strings.Contains(res.ForLLM, "busy")
	}, 5*time.Second, 20*time.Millisecond)
}

func TestSignInHint_NeverWaitsForAnEmbeddedPage(t *testing.T) {
	for name, seenBefore := range map[string]bool{"seen before": true, "never seen": false} {
		t.Run(name, func(t *testing.T) {
			s := newSignInTest(t, "")
			s.card.mayAsk = true
			site := s.openWithEmbedded(t, "")
			if seenBefore {
				require.Equal(t, fmt.Sprintf(lineLogin, site), s.read(t, context.Background()))
			}
			s.silence(t, 2*time.Minute)
			for _, tool := range []string{"browser_evaluate", "browser_get_text", "browser_screenshot", "browser_snapshot"} {
				_, alone := s.withoutLine(t, tool, pageCalls[tool])
				start := time.Now()
				res := s.chat(t, context.Background(), tool, pageCalls[tool])
				took := time.Since(start)
				t.Logf("%s: %v alone, %v with the look for a sign-in", tool, alone, took)
				require.False(t, res.IsError, res.ForLLM)
				if res.Hint != "" {
					t.Errorf("%s: nobody knows what the embedded page asks for; got: %s", tool, res.Hint)
				}
				if took > alone+500*time.Millisecond {
					t.Errorf("%s took %v, and %v without the look for a sign-in", tool, took, alone)
				}
			}
		})
	}
}

func TestSignInHint_LooksAgainWhenThePageAnswers(t *testing.T) {
	s := newSignInTest(t, "")
	s.card.mayAsk = true
	site := s.openWithEmbedded(t, "")
	require.Equal(t, fmt.Sprintf(lineLogin, site), s.read(t, context.Background()))
	s.silence(t, 6*time.Second)
	require.Empty(t, s.read(t, context.Background()))
	require.Eventually(t, func() bool { return s.read(t, context.Background()) == fmt.Sprintf(lineLogin, site) },
		20*time.Second, 100*time.Millisecond)
}

func TestSignInHint_AnotherEmbeddedPageAnswers(t *testing.T) {
	s := newSignInTest(t, "")
	s.card.mayAsk = true
	s.openWithEmbedded(t, `<iframe src="`+s.pages.serveAt(t, "/second", "<!doctype html>"+loginForm)+`"></iframe>`)
	s.silence(t, time.Minute)
	require.Equal(t, fmt.Sprintf(lineLogin, s.pages.url), s.read(t, context.Background()))
}
