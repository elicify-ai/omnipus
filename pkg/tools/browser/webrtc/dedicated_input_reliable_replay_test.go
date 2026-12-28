package webrtc

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestDedicatedReliableInputIgnoresReplayedSequence(t *testing.T) {
	down, up := releaseBudgetFrame("mouse_down", 1, 1), releaseBudgetFrame("mouse_up", 2, 2)
	down.Type, up.Type = "browser_input", "browser_input"
	text := func(seq, barrier int, payload string) generated.BrowserInputFrame {
		frame := progressText(0, seq)
		frame.GestureBarrier, frame.Text = &barrier, &payload
		return frame
	}
	first := text(1, 0, "first")
	for _, tc := range []struct {
		name      string
		originals []generated.BrowserInputFrame
		replays   []generated.BrowserInputFrame
		next      generated.BrowserInputFrame
		holdFirst bool
	}{
		{
			name: "repeated_press_and_release", originals: []generated.BrowserInputFrame{down, up},
			replays: []generated.BrowserInputFrame{up, down}, next: text(3, 2, "after click"),
		},
		{
			name: "older_number_with_different_text", originals: []generated.BrowserInputFrame{first, text(2, 0, "second"), text(3, 0, "third")},
			replays: []generated.BrowserInputFrame{text(1, 0, "replayed content")}, next: text(4, 0, "fourth"),
		},
		{
			name: "duplicate_of_running_input", originals: []generated.BrowserInputFrame{first},
			replays: []generated.BrowserInputFrame{first}, next: text(2, 0, "after running input"), holdFirst: true,
		},
	} {
		for _, boundary := range []string{"queue", "peer"} {
			t.Run(boundary+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					checkDedicatedReliableInputReplay(t, boundary == "peer", tc.originals, tc.replays, tc.next, tc.holdFirst)
				})
			})
		}
	}
}

func TestDedicatedReliableInputReplayDoesNotCancelRunningMouseUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		type input struct {
			kind string
			seq  int
		}
		var started, completed inputObservationLog[input]
		var releaseSource inputObservationCell[context.Context]
		var reports inputObservationLog[inputReport]
		var failures inputObservationLog[string]
		finish := make(chan struct{})
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			id := input{kind: f.Kind, seq: *f.ReliableSeq}
			started.add(id)
			if f.Kind == "mouse_up" {
				releaseSource.store(ctx)
				select {
				case <-finish:
				case <-ctx.Done():
					return
				}
			}
			if ctx.Err() == nil {
				completed.add(id)
			}
		}, failures.add)
		defer q.close()
		q.mu.Lock()
		q.send = func(report inputReport) error { reports.add(report); return nil }
		q.mu.Unlock()

		down, up := releaseBudgetFrame("mouse_down", 1, 1), releaseBudgetFrame("mouse_up", 2, 2)
		down.Type, up.Type = "browser_input", "browser_input"
		q.submit(false, down)
		q.submit(false, up)
		synctest.Wait()
		wantStarted := append(make([]input, 0, 3), input{"mouse_down", 1}, input{"mouse_up", 2})
		wantReports := append(make([]inputReport, 0, 3), inputReport{control: 0, seq: 1, finished: true})
		require.Equal(t, wantStarted, started.snapshot(), "the original release must reach Chrome before replay")
		require.Equal(t, wantStarted[:1], completed.snapshot(), "Chrome must still be holding the release")
		source := releaseSource.snapshot()
		require.NotNil(t, source, "the held release must have a dispatch source")
		require.NoError(t, source.Err(), "the release must be live before replay")
		require.Equal(t, wantReports, reports.snapshot(), "only the press has finished")

		q.submit(false, up)
		synctest.Wait()
		require.NoError(t, source.Err(), "a repeated mouse-up must not cancel the running release")
		require.Equal(t, wantStarted, started.snapshot(), "the duplicate must not reach Chrome")
		require.Equal(t, wantStarted[:1], completed.snapshot(), "the original release is still held")
		require.Equal(t, wantReports, reports.snapshot(), "the duplicate must not produce feedback")

		close(finish)
		synctest.Wait()
		require.Equal(t, wantStarted, completed.snapshot(), "Chrome must finish the original release normally, exactly once")
		require.NoError(t, source.Err(), "the original release must end without cancellation")
		next := progressText(0, 3)
		barrier := *up.GestureBarrier
		next.GestureBarrier = &barrier
		q.submit(false, next)
		synctest.Wait()
		wantStarted = append(wantStarted, input{"text", 3})
		wantReports = append(wantReports, inputReport{control: 0, seq: 2, finished: true}, inputReport{control: 0, seq: 3, finished: true})
		require.Equal(t, wantStarted, started.snapshot(), "only one release reaches Chrome and the next input still runs")
		require.Equal(t, wantStarted, completed.snapshot(), "the same queue completes the next input")
		require.Equal(t, wantReports, reports.snapshot(), "only the three genuine inputs report completion")
		require.Empty(t, failures.snapshot(), "the connection must stay healthy")
	})
}

// A fresh packet number completes once. A replay of that same identity has no
// separate ending to send to the panel (M1/M2); it is only a server diagnostic.
func checkDedicatedReliableInputReplay(t *testing.T, throughPeer bool, originals, replays []generated.BrowserInputFrame, next generated.BrowserInputFrame, holdFirst bool) {
	t.Helper()
	type input struct {
		kind string
		seq  int
		text string
	}
	identify := func(f generated.BrowserInputFrame) input {
		id := input{kind: f.Kind, seq: *f.ReliableSeq}
		if f.Text != nil {
			id.text = *f.Text
		}
		return id
	}
	var dispatched inputObservationLog[input]
	var reports inputObservationLog[inputReport]
	var failures inputObservationLog[string]
	var firstSource inputObservationCell[context.Context]
	finish := make(chan struct{})
	sink := func(ctx context.Context, f generated.BrowserInputFrame) {
		dispatched.add(identify(f))
		if holdFirst && *f.ReliableSeq == 1 {
			firstSource.store(ctx)
			select {
			case <-finish:
			case <-ctx.Done():
			}
		}
	}

	var q *dedicatedInputQueue
	if throughPeer {
		peer := NewDedicatedInputPeer(context.Background(), Config{}, 1, 0, sink, nil, failures.add)
		q = peer.queue
		defer func() {
			peer.Close()
			<-peer.Closed()
		}()
	} else {
		q = newDedicatedInputQueue(context.Background(), 1, 0, sink, failures.add)
		defer q.close()
	}
	// Receive at the decoded-frame ingress without Pion; only the transport
	// of the outgoing reports is replaced, not admission, dispatch or feedback.
	q.mu.Lock()
	q.send = func(report inputReport) error { reports.add(report); return nil }
	q.mu.Unlock()

	wantInputs := make([]input, 0, len(originals)+1)
	var wantReports []inputReport
	for _, original := range originals {
		id := identify(original)
		wantInputs = append(wantInputs, id)
		if !holdFirst {
			wantReports = append(wantReports, inputReport{control: 0, seq: id.seq, finished: true})
		}
		q.submit(false, original)
		synctest.Wait()
	}
	require.Equal(t, wantInputs, dispatched.snapshot(), "each genuine input starts once in order")
	require.Equal(t, wantReports, reports.snapshot(), "genuine inputs alone report their endings")
	var running context.Context
	if holdFirst {
		running = firstSource.snapshot()
		require.NotNil(t, running, "first dispatch must be inside the sink before replay")
		require.NoError(t, running.Err(), "first dispatch was canceled before replay")
	}

	for _, replay := range replays {
		q.submit(false, replay)
		synctest.Wait()
		id := identify(replay)
		require.Empty(t, failures.snapshot(), "replay of %s %d must not fail the connection", id.kind, id.seq)
		if holdFirst {
			require.NoError(t, running.Err(), "a duplicate must not cancel the original dispatch")
		}
		require.Equal(t, wantInputs, dispatched.snapshot(), "replay of %s %d must not dispatch", id.kind, id.seq)
		require.Equal(t, wantReports, reports.snapshot(), "replay of %s %d must not send M1 or M2", id.kind, id.seq)
	}

	if holdFirst {
		close(finish)
		synctest.Wait()
		wantReports = append(wantReports, inputReport{control: 0, seq: 1, finished: true})
		require.Equal(t, wantReports, reports.snapshot(), "only the original may finish when released")
	}
	q.submit(false, next)
	synctest.Wait()
	wantInputs = append(wantInputs, identify(next))
	wantReports = append(wantReports, inputReport{control: 0, seq: *next.ReliableSeq, finished: true})
	require.Equal(t, wantInputs, dispatched.snapshot(), "same queue must dispatch the next valid input, without any replay")
	require.Equal(t, wantReports, reports.snapshot(), "only the original inputs and their valid successor produce M1")
	require.Empty(t, failures.snapshot(), "same connection must stay healthy")
}
