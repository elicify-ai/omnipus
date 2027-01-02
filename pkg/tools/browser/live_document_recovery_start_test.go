package browser

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocumentRecoveryStartedByConnectedCommandRefusal(t *testing.T) {
	for _, source := range []string{"size_change", "different_tab"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, encoder, health := newAttachedDocumentRecovery(t)
				var idx int
				var expectedTarget = f.before.TargetID
				if source == "different_tab" {
					// Use real tab selection. The fixture's original tabs callback
					// is attached to its empty registry, so only the dedicated
					// command's explicit measured refresh below requests media.
					opened, err := f.mgr.OpenTab(testSessionID)
					require.NoError(t, err)
					require.True(t, opened.Active)
					idx = opened.Index
					_, target, err := f.mgr.activeTargetSnapshot(testSessionID)
					require.NoError(t, err)
					expectedTarget = string(target)
					require.NotEqual(t, f.before.TargetID, expectedTarget)
					_, err = f.mgr.SwitchTabContext(context.Background(), testSessionID, testTabIDAt(f.mgr, testSessionID, 0))
					require.NoError(t, err)
					require.Empty(t, documentRecaptures(f), "tab setup must not use the transport under test")
				}
				encoder.bind(t, f.cs, context.Background(), func(n int, _ context.Context) error {
					if n == 1 {
						return errDocumentRecoveryTestRefusal
					}
					return nil
				})
				var err error
				if source == "size_change" {
					var applied bool
					applied, err = f.reg.SetViewportContext(context.Background(), testSessionID, f.measuredW, f.measuredH, f.measuredScale)
					require.True(t, applied, "Chrome must acknowledge the new browser size before ingest refuses it")
				} else {
					chosen, switchErr := f.mgr.SwitchTabContext(context.Background(), testSessionID, testTabIDAt(f.mgr, testSessionID, idx))
					require.NoError(t, switchErr)
					require.Equal(t, idx, chosen.Index)
					require.True(t, chosen.Active)
					// This is the refresh whose error the dedicated tab command
					// returns to its caller, not an ordinary recapture substitute.
					err = f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs)
				}
				assert.ErrorContains(t, err, "measured recapture was not admitted", "background recovery must not hide a connected command's refusal")
				synctest.Wait()
				due := f.cs.FrameState()
				require.Equal(t, expectedTarget, due.TargetID)
				require.Equal(t, f.measuredW, due.Width)
				require.Equal(t, f.measuredH, due.Height)
				require.Greater(t, due.Generation, f.before.Generation)
				requireDocumentRequests(t, encoder, due, 2)
				requireDocumentRecoveryBoundary(t, f, health, due, 114)
				advanceDocumentRecovery(documentRecoveryObservation)
				requireDocumentRequests(t, encoder, due, 2)
				require.Zero(t, health.count(VideoHealthUnrecoverable))
			})
		})
	}
}

func TestDocumentRecoveryRetryAfterExhaustionAsksOnce(t *testing.T) {
	const originalAndRepeats = 1 + documentAutomaticRepeats
	t.Run("refusal_allows_the_next_retry_but_not_automatic_repeats", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, encoder, health := newAttachedDocumentRecovery(t)
			detach := attachToEstablishedDocumentView(t, f, "retrying")
			encoder.bind(t, f.cs, context.Background(), func(n int, _ context.Context) error {
				if n == 1 {
					return nil
				}
				return errDocumentRecoveryTestRefusal
			})
			due := exhaustDocumentRecoveryFromIngestLoss(t, f, encoder, health, "still-missing")
			for i := 1; i <= 2; i++ {
				detach()
				detach = attachToEstablishedDocumentView(t, f, "retrying")
				// A refused manual start is allowed to return an error. The
				// count, identity and absence of another series are the oracle.
				_ = f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs)
				synctest.Wait()
				requireDocumentRequests(t, encoder, due, originalAndRepeats+i)
				advanceDocumentRecovery(documentRecoveryObservation)
				requireDocumentRequests(t, encoder, due, originalAndRepeats+i)
				requireDocumentTerminal(t, health, due)
			}
		})
	})
	for _, start := range []string{"same_viewer_retry", "second_viewer_joins"} {
		t.Run(start, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, encoder, health := newAttachedDocumentRecovery(t)
				detach := func() {}
				if start == "same_viewer_retry" {
					detach = attachToEstablishedDocumentView(t, f, "retrying")
				}
				encoder.bind(t, f.cs, context.Background(), acceptDocumentRecoveryRequest)
				due := exhaustDocumentRecoveryFromIngestLoss(t, f, encoder, health, "same-page-same-size")
				detach()
				attachToEstablishedDocumentView(t, f, "retrying")
				require.NoError(t, f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs))
				synctest.Wait()
				requireDocumentRequests(t, encoder, due, originalAndRepeats+1)
				require.False(t, f.cs.FrameState().Ready, "accepting a request does not yet prove a picture")
				advanceDocumentRecovery(11 * time.Second) // Still inside the accepted request's 12 s window.
				attachToEstablishedDocumentView(t, f, "joining-during-start")
				require.NoError(t, f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs))
				synctest.Wait()
				assert.Len(t, encoder.snapshot(), originalAndRepeats+1, "an already accepted request is on its way; another start within 12 s must not ask again")
				requireDocumentRecoveryBoundary(t, f, health, due, 115)
				confirmed := f.cs.FrameState()
				attachToEstablishedDocumentView(t, f, "joining-after-picture")
				require.NoError(t, f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs))
				advanceDocumentRecovery(documentRecoveryObservation)
				require.Len(t, encoder.snapshot(), originalAndRepeats+1, "a healthy picture must not be re-requested for another viewer")
				require.Equal(t, confirmed, f.cs.FrameState(), "joining must preserve the confirmed picture and its number")
				require.Equal(t, 1, health.count(VideoHealthUnrecoverable), "manual start must not open another automatic series")
				require.Equal(t, 1, health.count(VideoHealthRecovered))
			})
		})
	}
}
