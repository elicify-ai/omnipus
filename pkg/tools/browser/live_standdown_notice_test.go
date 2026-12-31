package browser

import (
	"testing"
	"time"
)

const wantAskedToAnswerCheck = "I stopped and asked the person to answer it in the browser."

// captureHandoverNotices observes the production sink. Don't use it in a
// parallel test: there is one sink for the browser package.
func captureHandoverNotices(t *testing.T) <-chan HandoverNotice {
	t.Helper()
	ch := make(chan HandoverNotice, 16)
	SetHandoverNoticeSink(func(n HandoverNotice) error { ch <- n; return nil })
	t.Cleanup(func() { SetHandoverNoticeSink(nil) })
	return ch
}

func receiveHandoverNotice(t *testing.T, ch <-chan HandoverNotice) HandoverNotice {
	t.Helper()
	select {
	case notice := <-ch:
		return notice
	case <-time.After(3 * time.Second):
		t.Fatal("no handover request reached the notice sink")
		return HandoverNotice{}
	}
}

func requireNoHandoverNotice(t *testing.T, ch <-chan HandoverNotice) {
	t.Helper()
	// Delivery is asynchronous. Give a wrongly emitted notice the same
	// observation interval as the old stand-down sink check.
	select {
	case n := <-ch:
		t.Fatalf("unexpected handover request for chat %q", n.ChatSessionID)
	case <-time.After(150 * time.Millisecond):
	}
}
