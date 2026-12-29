package webrtc

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestDedicatedWheelContinuationSurvivesSlowAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		var deliveredRecord inputObservationLog[generated.BrowserInputFrame]
		var failuresRecord inputObservationLog[string]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			if *f.ReliableSeq == 1 {
				close(entered)
				select {
				case <-time.After(2 * time.Second):
				case <-ctx.Done():
					return
				}
			}
			deliveredRecord.add(f)
		}, func(reason string) { failuresRecord.add(reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, pressureWheel(1, 0, 10))
		<-entered
		for seq := 2; seq <= 21; seq++ {
			q.submit(false, pressureWheel(seq, 0, 10))
		}
		time.Sleep(2*time.Second + time.Nanosecond)
		synctest.Wait()
		failures, delivered := failuresRecord.snapshot(), deliveredRecord.snapshot()
		require.Empty(t, failures)
		require.Len(t, delivered, 2)
		require.Equal(t, 10.0, *delivered[0].DeltaY)
		require.Equal(t, 200.0, *delivered[1].DeltaY, "pending meaningful deltas must not be lost")
		require.Equal(t, 1, *delivered[0].ReliableSeq, "active wheel must not be replayed")
		q.submit(false, pressureWheel(22, 0, 10))
		synctest.Wait()
		delivered = deliveredRecord.snapshot()
		require.Len(t, delivered, 3, "merged sequence must preserve next input admission")
	})
}

func TestDedicatedWheelContinuationRetainsActiveDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var startedRecord inputObservationLog[int]
		var endedRecord inputObservationCell[bool]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			seq := *f.ReliableSeq
			startedRecord.add(seq)
			if seq == 1 {
				<-ctx.Done()
				endedRecord.store(true)
			}
		}, func(reason string) { t.Errorf("wheel cutoff failed the connection: %q", reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, pressureWheel(1, 0, 10))
		synctest.Wait()
		q.submit(false, pressureWheel(2, 0, 10))
		time.Sleep(time.Second)
		q.submit(false, pressureWheel(3, 0, 20))
		time.Sleep(2*time.Second - time.Nanosecond)
		synctest.Wait()
		ended, started := endedRecord.snapshot(), startedRecord.snapshot()
		require.False(t, ended, "compatible merge shortened the active deadline")
		require.Equal(t, []int{1}, started)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		ended, started = endedRecord.snapshot(), startedRecord.snapshot()
		require.True(t, ended, "compatible merge extended the active deadline")
		require.Equal(t, []int{1}, started, "waiting batch must not run")
		q.submit(false, pressureWheel(4, 0, 30))
		synctest.Wait()
		started = startedRecord.snapshot()
		require.Equal(t, []int{1, 4}, started, "same connection continues without replay")
	})
}

func TestDedicatedWheelContinuationBoundariesRemainStrict(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*generated.BrowserInputFrame)
	}{
		{"direction", func(f *generated.BrowserInputFrame) { v := -10.0; f.DeltaY = &v }},
		{"position", func(f *generated.BrowserInputFrame) { v := 121.0; f.X = &v }},
		{"modifiers", func(f *generated.BrowserInputFrame) { v := 2; f.Modifiers = &v }},
		{"click", func(f *generated.BrowserInputFrame) { f.Kind = "mouse_down"; v := 1; f.GestureBarrier = &v }},
		{"key", func(f *generated.BrowserInputFrame) { f.Kind = "key_down"; v := 1; f.GestureBarrier = &v }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var startedRecord inputObservationLog[int]
				var failuresRecord inputObservationLog[string]
				var endedRecord inputObservationCell[int]
				q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
					startedRecord.add(*f.ReliableSeq)
					if *f.ReliableSeq == 1 {
						<-ctx.Done()
						endedRecord.update(func(value int) int { return value + 1 })
					}
				}, func(reason string) { failuresRecord.add(reason) })
				defer q.close()
				q.setActiveDispatchBudget(3 * time.Second)
				q.submit(false, pressureWheel(1, 0, 10))
				synctest.Wait()
				next := pressureWheel(2, 0, 10)
				tc.change(&next)
				q.submit(false, next)
				time.Sleep(3*time.Second - time.Nanosecond)
				synctest.Wait()
				ended, started, failures := endedRecord.snapshot(), startedRecord.snapshot(), failuresRecord.snapshot()
				require.Zero(t, ended, "incompatible waiting input shortened the running budget")
				require.Equal(t, []int{1}, started)
				require.Empty(t, failures)
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				ended, started, failures = endedRecord.snapshot(), startedRecord.snapshot(), failuresRecord.snapshot()
				require.Equal(t, 1, ended, "the dissimilar input must not extend the budget")
				require.Equal(t, []int{1}, started, "waiting input must not run")
				require.Empty(t, failures, "a scoped drop is not a connection failure")
				fresh := progressText(0, 3)
				fresh.GestureBarrier = next.GestureBarrier
				q.submit(false, fresh)
				synctest.Wait()
				started, failures = startedRecord.snapshot(), failuresRecord.snapshot()
				require.Equal(t, []int{1, 3}, started)
				require.Empty(t, failures)
			})
		})
	}
}

func TestDedicatedWheelAndLateMixedActionShareUniformDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var endedRecord inputObservationCell[bool]
		var dispatchedRecord inputObservationLog[int]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
			seq := *frame.ReliableSeq
			dispatchedRecord.add(seq)
			if seq == 1 {
				<-ctx.Done()
				endedRecord.store(true)
			}
		}, func(reason string) { t.Errorf("mixed input failed the connection: %q", reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, pressureWheel(1, 0, 10))
		synctest.Wait()
		q.submit(false, pressureWheel(2, 0, 10))
		time.Sleep(1100 * time.Millisecond)
		q.submit(false, releaseBudgetFrame("key_down", 3, 1))
		time.Sleep(1900*time.Millisecond - time.Nanosecond)
		synctest.Wait()
		ended, dispatched := endedRecord.snapshot(), dispatchedRecord.snapshot()
		require.False(t, ended, "late mixed input shortened the running deadline")
		require.Equal(t, []int{1}, dispatched)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		ended, dispatched = endedRecord.snapshot(), dispatchedRecord.snapshot()
		require.True(t, ended, "late mixed input extended the running deadline")
		require.Equal(t, []int{1}, dispatched, "waiting wheel and key must be dropped, not replayed")
	})
}

func TestDedicatedWheelWithHeldInputUsesUniformDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var deliveredRecord inputObservationLog[string]
		var endedRecord inputObservationCell[bool]
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, f generated.BrowserInputFrame) {
			deliveredRecord.add(f.Kind)
			if f.Kind == "wheel" {
				<-ctx.Done()
				endedRecord.store(true)
			}
		}, func(reason string) { t.Errorf("wheel with held input failed the connection: %q", reason) })
		defer q.close()
		q.setActiveDispatchBudget(3 * time.Second)
		q.submit(false, releaseBudgetFrame("key_down", 1, 1))
		synctest.Wait()
		barrier := 1
		for seq := 2; seq <= 3; seq++ {
			item := pressureWheel(seq, 0, 10)
			item.GestureBarrier = &barrier
			q.submit(false, item)
			synctest.Wait()
		}
		time.Sleep(3*time.Second - time.Nanosecond)
		synctest.Wait()
		ended, delivered := endedRecord.snapshot(), deliveredRecord.snapshot()
		require.False(t, ended, "held input must not shorten the wheel's budget")
		require.Equal(t, []string{"key_down", "wheel"}, delivered)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		ended = endedRecord.snapshot()
		require.True(t, ended)
		fresh := progressText(0, 4)
		fresh.GestureBarrier = &barrier
		q.submit(false, fresh)
		synctest.Wait()
		delivered = deliveredRecord.snapshot()
		require.Equal(t, []string{"key_down", "wheel", "text"}, delivered)
	})
}
