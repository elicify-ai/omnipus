package webrtc

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestDedicatedInputQueueRejectsInvalidResume(t *testing.T) {
	checkDedicatedInputResumeRefusals(t, false)
}

func TestDedicatedInputPeerRejectsInvalidResume(t *testing.T) {
	checkDedicatedInputResumeRefusals(t, true)
}

func checkDedicatedInputResumeRefusals(t *testing.T, throughPeer bool) {
	t.Helper()
	const old, next = 0, 1
	const wrongEpoch = "input epoch is not resumable"
	for _, tc := range []struct {
		name       string
		unpaused   bool
		stillInRun bool
		resumeAt   int
		wantError  string
	}{
		{name: "active_dispatch", stillInRun: true, resumeAt: next, wantError: "previous input dispatch still active"},
		{name: "not_paused", unpaused: true, resumeAt: old, wantError: wrongEpoch},
		{name: "old_epoch", resumeAt: old, wantError: wrongEpoch},
		{name: "future_epoch", resumeAt: next + 1, wantError: wrongEpoch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var dispatched inputObservationLog[[2]int]
				var failures inputObservationLog[string]
				var drops inputObservationLog[inputReport]
				canceled := make(chan struct{})
				finish := make(chan struct{})
				var finishOnce sync.Once
				releaseDispatch := func() { finishOnce.Do(func() { close(finish) }) }
				sink := func(ctx context.Context, frame generated.BrowserInputFrame) {
					id := [2]int{*frame.ControlEpoch, *frame.ReliableSeq}
					dispatched.add(id)
					if tc.stillInRun && id == [2]int{old, 1} {
						<-ctx.Done()
						close(canceled)
						<-finish
					}
				}

				var q *dedicatedInputQueue
				var pause func(int) (context.Context, <-chan struct{}, error)
				var resume func(int) error
				if throughPeer {
					peer := NewDedicatedInputPeer(context.Background(), Config{}, 1, old, sink, nil, failures.add)
					defer func() {
						peer.Close()
						<-peer.Closed()
					}()
					q, pause, resume = peer.queue, peer.PauseControl, peer.ResumeControl
				} else {
					q = newDedicatedInputQueue(context.Background(), 1, old, sink, failures.add)
					defer q.close()
					pause, resume = q.pause, q.resume
				}
				defer releaseDispatch()
				// Use the real queue and control calls. Replace only the outgoing
				// report transport; no native connection is needed for these calls.
				q.mu.Lock()
				q.send = func(report inputReport) error {
					if !report.finished {
						drops.add(report)
					}
					return nil
				}
				q.mu.Unlock()

				q.submit(false, progressText(old, 1))
				synctest.Wait()
				oldOnly := [][2]int{{old, 1}}
				require.Equal(t, oldOnly, dispatched.snapshot(), "old input must have entered dispatch")

				var done <-chan struct{}
				if !tc.unpaused {
					source, oldDone, err := pause(next)
					require.NoError(t, err, "pause the old epoch")
					require.ErrorIs(t, source.Err(), context.Canceled, "pause must cancel the old input source")
					done = oldDone
					synctest.Wait()
					if tc.stillInRun {
						select {
						case <-canceled:
						default:
							t.Fatal("old dispatch did not observe cancellation")
						}
						select {
						case <-done:
							t.Fatal("old dispatch joined before its callback was released")
						default:
						}
					} else {
						requireDedicatedInputDispatchJoined(t, done)
					}
				}

				q.submit(false, progressText(next, 1))
				require.EqualError(t, resume(tc.resumeAt), tc.wantError)
				synctest.Wait()
				require.Equal(t, oldOnly, dispatched.snapshot(), "refused resume must not dispatch the waiting input")

				if tc.unpaused {
					var err error
					_, done, err = pause(next)
					require.NoError(t, err, "a legitimate pause must still work after refusal")
				}
				releaseDispatch()
				synctest.Wait()
				requireDedicatedInputDispatchJoined(t, done)
				require.NoError(t, resume(next), "the matching resume must succeed after the old dispatch joins")

				q.submit(false, progressText(old, 2))
				q.submit(false, progressText(next, 2))
				synctest.Wait()
				require.Empty(t, failures.snapshot(), "late old input must not damage the live queue")
				require.Equal(t, []inputReport{{control: old, seq: 2, lost: true}}, drops.snapshot(), "report the late packet against its old epoch")
				require.Equal(t, [][2]int{{old, 1}, {next, 1}, {next, 2}}, dispatched.snapshot(), "dispatch both current inputs in order and never the late old input")
			})
		})
	}
}

func requireDedicatedInputDispatchJoined(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	default:
		t.Fatal("old dispatch has not joined")
	}
}

func TestDedicatedInputQueueRefusesResumeAfterShutdown(t *testing.T) {
	for _, tc := range []struct {
		name       string
		closeQueue bool
	}{
		{name: "closed_queue_with_live_parent", closeQueue: true},
		{name: "ended_parent_before_queue_close"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const old, next = 0, 1
				parent, cancel := context.WithCancel(context.Background())
				defer cancel()
				var dispatched inputObservationLog[[2]int]
				var failures inputObservationLog[string]
				q := newDedicatedInputQueue(parent, 1, old, func(_ context.Context, f generated.BrowserInputFrame) {
					dispatched.add([2]int{*f.ControlEpoch, *f.ReliableSeq})
				}, failures.add)
				defer q.close()
				q.submit(false, progressText(old, 1))
				synctest.Wait()
				require.Equal(t, [][2]int{{old, 1}}, dispatched.snapshot(), "old queue must dispatch before shutdown")
				require.Empty(t, failures.snapshot())

				_, done, err := q.pause(next)
				require.NoError(t, err, "matching resume must otherwise be eligible")
				synctest.Wait()
				requireDedicatedInputDispatchJoined(t, done)
				if tc.closeQueue {
					q.close()
					require.NoError(t, parent.Err(), "closing the standalone queue must leave its parent live")
				} else {
					// With the standalone queue, no peer callback closes it on cancel.
					cancel()
					require.ErrorIs(t, parent.Err(), context.Canceled)
				}
				require.EqualError(t, q.resume(next), "input epoch is not resumable")
			})
		})
	}
}

func TestDedicatedInputPeerResumesWithFreshSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const old, next = 0, 1
		type dispatch struct {
			epoch, seq int
			source     context.Context
		}
		var dispatched inputObservationLog[dispatch]
		var failures inputObservationLog[string]
		finish := make(chan struct{})
		var finishOnce sync.Once
		release := func() { finishOnce.Do(func() { close(finish) }) }
		peer := NewDedicatedInputPeer(context.Background(), Config{}, 1, old, func(ctx context.Context, f generated.BrowserInputFrame) {
			epoch, seq := *f.ControlEpoch, *f.ReliableSeq
			dispatched.add(dispatch{epoch: epoch, seq: seq, source: ctx})
			if epoch == old {
				<-finish
			}
		}, nil, failures.add)
		defer func() {
			release()
			peer.Close()
			<-peer.Closed()
		}()
		// Accept reports at the transport edge without a native data channel.
		peer.queue.mu.Lock()
		peer.queue.send = func(inputReport) error { return nil }
		peer.queue.mu.Unlock()

		peer.queue.submit(false, progressText(old, 1))
		synctest.Wait()
		got := dispatched.snapshot()
		require.Len(t, got, 1, "the old dispatch must be running before pause")
		first := got[0]
		require.Equal(t, [2]int{old, 1}, [2]int{first.epoch, first.seq})
		require.NoError(t, first.source.Err(), "the running source is live before pause")

		retired, done, err := peer.PauseControl(next)
		require.NoError(t, err)
		require.Same(t, first.source, retired, "pause must return the actual source for releasing held input")
		require.ErrorIs(t, retired.Err(), context.Canceled)
		release()
		synctest.Wait()
		requireDedicatedInputDispatchJoined(t, done)
		require.NoError(t, peer.ResumeControl(next))

		peer.queue.submit(false, progressText(next, 1))
		synctest.Wait()
		got = dispatched.snapshot()
		require.Len(t, got, 2, "exactly one new dispatch must run")
		fresh := got[1]
		require.Equal(t, [2]int{next, 1}, [2]int{fresh.epoch, fresh.seq})
		require.NotSame(t, retired, fresh.source, "resume must not reuse the retired source")
		require.NoError(t, fresh.source.Err(), "resumed dispatch needs a live source")
		require.Empty(t, failures.snapshot())
	})
}
