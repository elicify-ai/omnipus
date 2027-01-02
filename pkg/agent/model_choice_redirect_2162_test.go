package agent

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row22_StopWithInstructionKeepsPickedModel(t *testing.T) {
	const redirectAnswer = "scope-2162-redirect-complete"
	entered, canceled := make(chan struct{}), make(chan struct{})
	p := &choiceExtPeer{reply: func(r *http.Request, marker string, n int) (string, string, string) {
		switch marker {
		case "picked-before-redirect":
			if n == 1 {
				close(entered)
				<-r.Context().Done()
				close(canceled)
			}
		case "redirect-instruction":
			return redirectAnswer, "", ""
		}
		return choiceAnswer, "", ""
	}}
	f := newChoiceExtFixture(t, p)
	sid := f.chatSession(t)
	first := choiceChat(sid, "picked-before-redirect", choiceP2, choiceX)
	target, err := f.al.buildContinuationTarget(first)
	require.NoError(t, err)
	w := newSessionWorker(target.SessionKey, f.al, func() {})
	go w.runLoop()
	t.Cleanup(func() { w.cancel(); <-w.done })
	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	require.True(t, w.enqueue(first))
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("the selected live turn did not reach provider")
	}
	// Deliberately use the configured pair in a different chat while the
	// selected turn is held. A shared mutable choice would now be wrong.
	f.turn(t, choiceChat(f.chatSession(t), "unrelated-chat", choiceP1, choiceDefault))
	require.NoError(t, f.al.RedirectSessionTurn(ctx, sid, choicePrompt("redirect-instruction"), "daniel", "webchat"))
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("the real Stop did not close the old request")
	}
	for {
		select {
		case msg := <-f.bus.OutboundChan():
			if msg.Content == redirectAnswer {
				require.Equal(t, sid, msg.SessionID, "redirect replies in the original chat")
				p.assertCalls(t, "picked-before-redirect", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
				p.assertCalls(t, "unrelated-chat", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
				p.assertCalls(t, "redirect-instruction", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
				return
			}
		case <-ctx.Done():
			t.Fatal("redirect did not produce the real reply")
		}
	}
}
