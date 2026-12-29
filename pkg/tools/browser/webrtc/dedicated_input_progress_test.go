package webrtc

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func progressText(control, seq int) generated.BrowserInputFrame {
	epoch, barrier, text := 1, 0, "typed"
	return generated.BrowserInputFrame{Type: "browser_input", Kind: "text", Text: &text, InputEpoch: &epoch, ControlEpoch: &control, ReliableSeq: &seq, GestureBarrier: &barrier}
}

func advanceProgressControl(t *testing.T, q *dedicatedInputQueue, epoch int) {
	t.Helper()
	_, done, err := q.pause(epoch)
	require.NoError(t, err)
	<-done
	require.NoError(t, q.resume(epoch))
}

func TestDedicatedInputWaitsForItsOwnControlCommand(t *testing.T) {
	for _, tc := range []struct {
		name   string
		epoch  int
		paused bool
	}{
		{name: "after command", epoch: 1},
		{name: "before command", epoch: 1},
		{name: "during command", epoch: 1, paused: true},
		{name: "before two commands", epoch: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var gotRecord inputObservationLog[[2]int]
				var failuresRecord inputObservationLog[string]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(_ context.Context, f generated.BrowserInputFrame) {
					gotRecord.add([2]int{*f.ControlEpoch, *f.ReliableSeq})
				}, func(reason string) { failuresRecord.add(reason) })
				defer q.close()
				switch {
				case tc.name == "after command":
					advanceProgressControl(t, q, 1)
					q.submit(false, progressText(1, 1))
				case tc.paused:
					_, done, err := q.pause(1)
					require.NoError(t, err)
					<-done
					q.submit(false, progressText(1, 1))
					synctest.Wait()
					got := gotRecord.snapshot()
					require.Empty(t, got, "an unapplied command must keep its input waiting")
					require.NoError(t, q.resume(1))
				default:
					q.submit(false, progressText(tc.epoch, 1))
					synctest.Wait()
					got := gotRecord.snapshot()
					require.Empty(t, got, "input overtook its control command")
					for epoch := 1; epoch <= tc.epoch; epoch++ {
						advanceProgressControl(t, q, epoch)
						synctest.Wait()
						if epoch < tc.epoch {
							got = gotRecord.snapshot()
							require.Empty(t, got, "input ran after the wrong command")
						}
					}
				}
				q.submit(false, progressText(tc.epoch, 2))
				synctest.Wait()
				failures, got := failuresRecord.snapshot(), gotRecord.snapshot()
				require.Empty(t, failures, "a waiting input must not create a sequence gap")
				require.Equal(t, [][2]int{{tc.epoch, 1}, {tc.epoch, 2}}, got)
			})
		})
	}
}

func TestDedicatedInputSurvivesTwoSecondStallsOnOneQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gotRecord inputObservationLog[int]
		var failuresRecord inputObservationLog[string]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if *f.ReliableSeq%2 != 0 {
				select {
				case <-time.After(2 * time.Second):
				case <-ctx.Done():
					return
				}
			}
			gotRecord.add(*f.ReliableSeq)
		}, func(reason string) { failuresRecord.add(reason) })
		defer q.close()
		for i := 1; i <= 5; i++ {
			q.submit(false, progressText(0, 2*i-1))
			synctest.Wait()
			q.submit(false, progressText(0, 2*i))
			time.Sleep(2 * time.Second)
			synctest.Wait()
			failures, got := failuresRecord.snapshot(), gotRecord.snapshot()
			require.Empty(t, failures, "stall %d is shorter than the input limit", i)
			require.Len(t, got, 2*i, "stall %d lost an input", i)
		}
		got := gotRecord.snapshot()
		require.Equal(t, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, got)
	})
}

func TestDedicatedInputCutsOffAtThreeSecondsAndKeepsQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var startedRecord, endedRecord inputObservationLog[int]
		var failuresRecord inputObservationLog[string]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			seq := *f.ReliableSeq
			startedRecord.add(seq)
			if seq == 1 || seq == 4 {
				<-ctx.Done()
				endedRecord.add(seq)
			}
		}, func(reason string) { failuresRecord.add(reason) })
		defer q.close()
		for _, active := range []int{1, 4} {
			q.submit(false, progressText(0, active))
			synctest.Wait()
			q.submit(false, progressText(0, active+1))
			time.Sleep(3*time.Second - time.Nanosecond)
			synctest.Wait()
			ended := endedRecord.snapshot()
			require.NotContains(t, ended, active, "input ended before 3 s")
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			ended = endedRecord.snapshot()
			require.Contains(t, ended, active, "active input was not cut off at 3 s")
			q.submit(false, progressText(0, active+2))
			synctest.Wait()
		}
		failures, started, ended := failuresRecord.snapshot(), startedRecord.snapshot(), endedRecord.snapshot()
		require.Empty(t, failures, "drop must not fail the connection")
		require.Equal(t, []int{1, 3, 4, 6}, started, "waiting input must not run or replay after a drop")
		require.Equal(t, []int{1, 4}, ended)
	})
}
