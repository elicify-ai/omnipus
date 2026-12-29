package browser

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedSignInCardStaysOpenWhenPersonClicks(t *testing.T) {
	s := newSignInTest(t, `<button id="seen" onclick="this.value = 'clicked'">Continue</button><input id="code">`)
	tab, err := s.mgr.Session(testSessionID)
	require.NoError(t, err)
	const viewer = "card-viewer"
	live := s.mgr.Live()
	require.NoError(t, live.Attach(testSessionID, viewer, func(string) {}, func([]Tab, int) {}))
	t.Cleanup(func() { live.Detach(testSessionID, viewer) })
	applied, err := live.SetViewerSizeContext(context.Background(), testSessionID, viewer, 800, 600, 1)
	require.NoError(t, err)
	require.True(t, applied, "the viewer needs known bounds before clicking")
	p := spotOn(t, tab, "seen").own

	open := make(chan struct{})
	s.card.open = func() *tools.SignInAnswer { close(open); return nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *tools.ToolResult, 1)
	go func() { done <- parityExecCtx(t, s.registry, "browser_type", ctx, askCode(nil)) }()
	select {
	case <-open:
	case early := <-done:
		t.Fatalf("the code call ended without opening the card: %s", early.ForLLM)
	case <-time.After(5 * time.Second):
		t.Fatal("no sign-in card opened")
	}
	for _, kind := range []string{"mouse_down", "mouse_up"} {
		require.NoError(t, live.Input(testSessionID, viewer, LiveInput{Kind: kind, Button: "left", X: p.X, Y: p.Y, HasXY: true}))
	}
	var seen string
	require.NoError(t, runTab(tab, evaluateScript("document.querySelector('#seen').value", &seen)))
	require.Equal(t, "clicked", seen, "the actual panel click must reach the page while the card is open")
	select {
	case early := <-done:
		t.Fatalf("the page click ended the pending card: %s", early.ForLLM)
	default:
	}
	s.card.answer <- *answered(tools.SignInAnswered, testCode)()
	select {
	case res := <-done:
		assert.False(t, res.IsError, "the same card must accept the code after the click")
		assert.False(t, res.ParksTurn)
		assert.False(t, containsSignInFixture(res), "the reply must not include the code")
		require.Len(t, s.card.asked, 1, "only the original card should open")
		require.NotEmpty(t, s.card.closed, "the card must have finished")
		// testCard.Close returns the first terminal state even on cleanup calls.
		assert.Equal(t, tools.SignInAnswered, s.card.closed[0], "the first terminal state is the one visible to the person")
		assert.True(t, s.eval(t, "document.querySelector('#code').value") == testCode, "the code must reach its original field")
	case <-time.After(5 * time.Second):
		t.Fatal("the card never accepted its answer")
	}
}

func TestSharedSignInTypingStopsAfterFirstPart(t *testing.T) {
	s := newSignInTest(t, codeBoxes(`<input type="text">`, `box.addEventListener('input', () => { if (i === 0) {
  const request = new XMLHttpRequest(); request.open('GET', '/pause-entry', false); request.send(); } });`))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.pages.mux.HandleFunc("/pause-entry", func(http.ResponseWriter, *http.Request) { cancel() })
	s.card.open = answered(tools.SignInAnswered, testCode)
	res := parityExecCtx(t, s.registry, "browser_type", ctx, askCode(nil))
	require.ErrorIs(t, ctx.Err(), context.Canceled, "the first typed part must reach the page and request Stop")
	assert.True(t, res.IsError, "the interrupted call must not report a successful fill")
	assert.False(t, containsSignInFixture(res), "the interrupted reply must not include the code")
	assert.Equal(t, []tools.SignInEnd{tools.SignInNotTyped}, s.card.closed)
	assert.True(t, s.eval(t, "boxes.map(box => box.value).join()") == testCode[:1]+",,,,,", "exactly the first part should remain")
}

func containsSignInFixture(res *tools.ToolResult) bool {
	return strings.Contains(res.ForLLM, testCode) || strings.Contains(res.Hint, testCode)
}
