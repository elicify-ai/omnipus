package browser

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"
)

func TestRefusedDocumentPictureStartsBoundedRecovery(t *testing.T) {
	for _, alwaysRefused := range []bool{false, true} {
		name := "next picture succeeds"
		if alwaysRefused {
			name = "every picture refused"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const settle = 100 * time.Millisecond
				shrinkRecoveryTiming(t, settle, settle)
				f := newDocumentEventFixture(t)
				health := &healthRecorder{}
				f.cs.SetOnVideoHealth(health.observe)
				var attemptsMu sync.Mutex
				var recordedAttempts []CaptureFrameState
				snapshotAttempts := func() []CaptureFrameState {
					attemptsMu.Lock()
					defer attemptsMu.Unlock()
					return slices.Clone(recordedAttempts)
				}
				_, _, err := f.cs.BindIngestRecaptureContext(context.Background(), func(string, *string, int, int, int) error { return nil }, func(_ context.Context, frame CaptureFrameState, current func() bool) error {
					if !current() {
						return context.Canceled
					}
					attemptsMu.Lock()
					defer attemptsMu.Unlock()
					recordedAttempts = append(recordedAttempts, frame)
					if len(recordedAttempts) == 1 || alwaysRefused {
						return errors.New("encoder refused the new picture")
					}
					return nil
				}, func() {})
				require.NoError(t, err)
				f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "next"})
				f.commit("next")
				close(f.paint)
				synctest.Wait()
				attempts := snapshotAttempts()
				require.Len(t, attempts, 2, "refusal must issue one immediate repeat before the clock advances")
				require.Equal(t, attempts[0].TargetID, attempts[1].TargetID)
				require.Equal(t, attempts[0].Generation, attempts[1].Generation)
				require.False(t, f.cs.FrameState().Ready, "requesting a replacement is not proof of a picture")
				if !alwaysRefused {
					require.True(t, f.cs.CommitFrameBoundary(attempts[1].Generation, attempts[1].TargetID, 99))
				}
				time.Sleep(15 * time.Second)
				synctest.Wait()
				attempts = snapshotAttempts()
				if alwaysRefused {
					require.Len(t, attempts, 1+maxIngestRecoveryAttempts, "one refused original plus the existing retry budget")
					require.Equal(t, 1, health.count(VideoHealthUnrecoverable))
					terminal, ok := health.last(VideoHealthUnrecoverable)
					require.True(t, ok, "exhaustion must emit the terminal video-health state")
					require.Equal(t, attempts[0].Generation, terminal.Frame.Generation, "the failure must name the still-missing picture")
					require.Equal(t, attempts[0].TargetID, terminal.Frame.TargetID)
					require.Equal(t, maxIngestRecoveryAttempts, terminal.MaxAttempts)
					require.False(t, f.cs.FrameState().Ready)
				} else {
					require.Len(t, attempts, 2, "confirmed picture stops retries")
					require.True(t, f.cs.FrameState().Ready)
					require.Equal(t, 0, health.count(VideoHealthUnrecoverable))
				}
			})
		})
	}
}

func TestInteractiveBrowserInputHasThreeSecondBudget(t *testing.T) {
	require.Equal(t, 3*time.Second, InteractiveInputDispatchBudget)
}
