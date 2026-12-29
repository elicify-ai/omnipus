package webrtc

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestWaitingInputExpiryDoesNotCancelYoungerRunningInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var startedRecord, completedRecord, canceledRecord inputObservationLog[int]
		startedFirst, startedSecond := make(chan struct{}), make(chan struct{})
		finishFirst, finishSecond := make(chan struct{}), make(chan struct{})
		q := newDedicatedInputQueue(context.Background(), 1, 0, func(ctx context.Context, frame generated.BrowserInputFrame) {
			seq := *frame.ReliableSeq
			startedRecord.add(seq)
			var until <-chan struct{}
			switch seq {
			case 1:
				close(startedFirst)
				until = finishFirst
			case 2:
				close(startedSecond)
				until = finishSecond
			}
			if until != nil {
				select {
				case <-until:
				case <-ctx.Done():
					canceledRecord.add(seq)
					return
				}
			}
			completedRecord.add(seq)
		}, func(reason string) { t.Errorf("waiting expiry must not fail the connection: %q", reason) })
		defer q.close()
		q.submit(false, progressText(0, 1))
		<-startedFirst
		q.submit(false, progressText(0, 2))
		q.submit(false, progressText(0, 3))
		time.Sleep(500 * time.Millisecond)
		close(finishFirst)
		<-startedSecond
		time.Sleep(2500*time.Millisecond - time.Nanosecond)
		synctest.Wait()
		canceled, started := canceledRecord.snapshot(), startedRecord.snapshot()
		require.Empty(t, canceled, "nothing has reached its three-second limit yet")
		require.Equal(t, []int{1, 2}, started)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		canceled = canceledRecord.snapshot()
		require.Empty(t, canceled, "input 2 has run only 2.5 seconds even though input 3 has waited 3 seconds")
		close(finishSecond)
		synctest.Wait()
		q.submit(false, progressText(0, 4))
		synctest.Wait()
		started = startedRecord.snapshot()
		require.Equal(t, []int{1, 2, 4}, started)
		completed := completedRecord.snapshot()
		require.Equal(t, started, completed)
	})
}
