package webrtc

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// cutOffFrame is input of the control round before the command.
func cutOffFrame(kind string, seq, barrier int) generated.BrowserInputFrame {
	if kind == "text" {
		f := progressText(0, seq)
		f.GestureBarrier = &barrier
		return f
	}
	return releaseBudgetFrame(kind, seq, barrier)
}

func TestDedicatedInputCutOffByACommandIsReportedOnce(t *testing.T) {
	const reached, notReached, finished, never = "reached", "not reached", "finished", "never started"
	for _, tc := range []struct {
		name string
		// running is the first input, outcome what became of it at the command.
		running, outcome string
		waiting, late    []string
		lost             int
	}{
		{name: "press not handed over", running: "mouse_down", outcome: notReached, lost: 1},
		{name: "press not handed over, release waits", running: "mouse_down", outcome: notReached, waiting: []string{"mouse_up"}, lost: 1},
		{name: "press not handed over, release comes late", running: "mouse_down", outcome: notReached, late: []string{"mouse_up"}, lost: 1},
		{name: "press may have arrived", running: "mouse_down", outcome: reached},
		{name: "press may have arrived, release waits", running: "mouse_down", outcome: reached, waiting: []string{"mouse_up"}},
		{name: "press may have arrived, release comes late", running: "mouse_down", outcome: reached, late: []string{"mouse_up"}},
		{name: "press may have arrived, text waits", running: "mouse_down", outcome: reached, waiting: []string{"mouse_up", "text"}},
		{name: "press may have arrived, text comes late", running: "mouse_down", outcome: reached, late: []string{"mouse_up", "text"}},
		{name: "key may have arrived, release waits", running: "key_down", outcome: reached, waiting: []string{"key_up"}},
		{name: "press finished", running: "mouse_down", outcome: finished},
		{name: "release finished", running: "mouse_up", outcome: finished},
		{name: "release not handed over", running: "mouse_up", outcome: notReached},
		{name: "movement not handed over", running: "mouse_move", outcome: notReached},
		{name: "press finished, release waits", running: "mouse_down", outcome: finished, waiting: []string{"mouse_up"}},
		{name: "press finished, movement and release wait", running: "mouse_down", outcome: finished, waiting: []string{"mouse_move", "mouse_up"}},
		{name: "press finished, release comes late", running: "mouse_down", outcome: finished, late: []string{"mouse_up"}},
		{name: "press finished, text waits", running: "mouse_down", outcome: finished, waiting: []string{"mouse_up", "text"}, lost: 1},
		{name: "press waits with its release", running: "text", outcome: finished, waiting: []string{"mouse_down", "mouse_up"}, lost: 1},
		{name: "press waits, release comes late", running: "text", outcome: finished, waiting: []string{"mouse_down"}, late: []string{"mouse_up"}, lost: 1},
		{name: "source ended before the press started", running: "mouse_down", outcome: never, waiting: []string{"mouse_up"}, lost: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var reports inputObservationLog[inputReport]
				entered, finish := make(chan struct{}), make(chan struct{})
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
					close(entered)
					<-ctx.Done()
					<-finish
					switch tc.outcome {
					case reached:
						require.True(t, ReportInputCutOff(ctx, true), "the source must say that a command ended it")
					case notReached:
						require.True(t, ReportInputCutOff(ctx, false), "the source must say that a command ended it")
					}
				}, func(reason string) { t.Errorf("the connection failed: %s", reason) })
				defer q.close()
				q.mu.Lock()
				q.send = func(report inputReport) error { reports.add(report); return nil }
				if tc.outcome == never {
					q.observeQueue = func(generated.BrowserInputFrame, InputQueueTiming) {
						close(entered)
						<-finish
					}
				}
				q.mu.Unlock()

				seq, barrier := 0, 0
				submit := func(kind string) {
					seq++
					if inputTransition(kind) {
						barrier++
					}
					q.submit(false, cutOffFrame(kind, seq, barrier))
				}
				submit(tc.running)
				<-entered
				for _, kind := range tc.waiting {
					submit(kind)
				}
				_, done, err := q.pause(1)
				require.NoError(t, err)
				for _, kind := range tc.late {
					submit(kind)
				}
				synctest.Wait()
				close(finish)
				<-done
				require.NoError(t, q.resume(1))
				synctest.Wait()

				lost, settled := 0, 0
				for _, report := range reports.snapshot() {
					settled = max(settled, report.seq)
					require.Zero(t, report.control, "a report must name the round of its inputs")
					if report.lost {
						lost++
					}
				}
				require.Equal(t, tc.lost, lost, "times the person reads that input was not carried out: %+v", reports.snapshot())
				require.Equal(t, seq, settled, "the panel waits for each input, and gives up the connection after 10 s: %+v", reports.snapshot())
			})
		})
	}
}

// A connection that ends can't report any more. It knows whether input was lost that the
// person hasn't heard of.
func TestDedicatedInputLostWithItsConnectionIsKnown(t *testing.T) {
	for _, tc := range []struct {
		name, running string
		waiting       []string
		reached, lost bool
	}{
		{name: "nothing waited"},
		{name: "press not handed over", running: "mouse_down", lost: true},
		{name: "press may have arrived", running: "mouse_down", reached: true},
		{name: "press may have arrived, text waits", running: "mouse_down", reached: true, waiting: []string{"mouse_up", "text"}},
		{name: "release not handed over", running: "mouse_up"},
		{name: "releases only", running: "mouse_up", waiting: []string{"key_up"}},
		{name: "press waits behind a release", running: "mouse_up", waiting: []string{"mouse_down"}, lost: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
					<-ctx.Done()
					if CountsAsLostInput(f.Kind) {
						ReportInputCutOff(ctx, tc.reached)
					}
				}, func(reason string) { t.Errorf("the connection failed: %s", reason) })
				if tc.running != "" {
					q.submit(false, cutOffFrame(tc.running, 1, 1))
					synctest.Wait()
				}
				barrier := 1
				for i, kind := range tc.waiting {
					if inputTransition(kind) {
						barrier++
					}
					q.submit(false, cutOffFrame(kind, i+2, barrier))
				}
				p := &DedicatedInputPeer{queue: q}
				q.close()
				<-q.done
				q.close() // the peer closes it twice
				require.Equal(t, tc.lost, p.TakeLostInput())
				require.False(t, p.TakeLostInput(), "the person is told once")
			})
		})
	}
}

// Nothing of the round may bring the usual message after the person was told to check,
// also when it comes only after the command has been applied.
func TestDedicatedInputLateAfterAnUnclearCutOffStaysQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var drops inputObservationLog[inputReport]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, _ generated.BrowserInputFrame) {
			<-ctx.Done()
			ReportInputCutOff(ctx, true)
		}, func(reason string) { t.Errorf("the connection failed: %s", reason) })
		defer q.close()
		q.mu.Lock()
		q.send = func(report inputReport) error { drops.add(report); return nil }
		q.mu.Unlock()
		q.submit(false, cutOffFrame("mouse_down", 1, 1))
		synctest.Wait()
		advanceProgressControl(t, q, 1)
		q.submit(false, cutOffFrame("mouse_up", 2, 2))
		q.submit(false, cutOffFrame("text", 3, 2))
		synctest.Wait()
		require.Equal(t, []inputReport{{seq: 1}, {seq: 2}, {seq: 3}}, drops.snapshot())
	})
}

// At the time limit a waiting release alone still brings the message: without it, a
// click that hangs would end without a word.
func TestDedicatedInputTimeLimitReportsAHangingClickOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reports inputObservationLog[inputReport]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if f.Kind == "mouse_down" {
				<-ctx.Done()
				require.False(t, ReportInputCutOff(ctx, true), "the time limit is no command")
			}
		}, func(reason string) { t.Errorf("the connection failed: %s", reason) })
		defer q.close()
		q.mu.Lock()
		q.send = func(report inputReport) error { reports.add(report); return nil }
		q.mu.Unlock()
		q.submit(false, cutOffFrame("mouse_down", 1, 1))
		q.submit(false, cutOffFrame("mouse_up", 2, 2))
		synctest.Wait()
		require.Empty(t, reports.snapshot())
		time.Sleep(InputLimit)
		synctest.Wait()
		require.Equal(t, []inputReport{{seq: 1, finished: true}, {seq: 2, lost: true}}, reports.snapshot())
	})
}
