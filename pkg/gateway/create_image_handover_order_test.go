//go:build s1seams

package gateway

import (
	"context"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageStopOrdersHandoverOnDirectAndBusRoutes(t *testing.T) {
	for _, route := range []string{"direct", "bus"} {
		t.Run(route, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 105, A: 255})
			peer := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
				return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
			})
			imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
			f := imageHistoryFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), imageHistoryWait)
			defer cancel()
			if route == "bus" {
				manager := f.loop.GetChannelManager()
				// Detach the idle worker before stopping dispatch. The fixture's
				// cleanup also stops the manager, which then owns no worker queues.
				manager.UnregisterChannel("webchat")
				require.NoError(t, manager.StopAll(ctx))
				f.loop.SetChannelManager(nil)
			}
			arrived, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			var handovers atomic.Int32
			f.loop.SetSteerAudienceDeps(nil, imageHandoverObserver(func(b steer.Boundary, sid string, audience steer.Audience) {
				if b != steer.BoundaryMedia || sid != f.sid || audience != steer.AudienceUser {
					return
				}
				if handovers.Add(1) == 2 {
					close(arrived)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
			}), nil)
			const chat = "picture-handover-view"
			view := f.newConn(chat)
			f.h.handleAttachSession(ctx, chat, f.sid, nil, view)
			require.GreaterOrEqual(t, indexOfType(pagingDrain(t, view), "session_snapshot"), 0)
			turn := startImageReviewTurn(t, ctx, f, chat)
			imageHistoryAwait(t, arrived, "second picture at the audience boundary")
			if route == "bus" {
				msg := imageHistoryAwait(t, f.h.msgBus.OutboundMediaChan(), "first picture on the media bus")
				require.Equal(t, f.sid, msg.SessionID)
				require.Equal(t, imageHistoryShownCall, msg.ToolCallID)
				require.Len(t, msg.Parts, 1)
				require.Equal(t, imageHistoryShownCall+".png", msg.Parts[0].Filename)
			}
			out, err := f.loop.RequestCancel(ctx, agent.CancelScope{SessionID: f.sid, TurnOnly: true},
				agent.CancelCanceller{UserID: "fixture-person", Channel: "webchat"}, agent.CancelHooks{})
			unblock()
			require.NoError(t, err)
			require.True(t, out.Fired, "Stop accepted before the second handover")
			require.NoError(t, imageHistoryAwait(t, turn, "picture turn completion"))
			require.Len(t, peer.Requests(), 2)
			assertImageReviewFiles(t, picture)
			require.Equal(t, map[string]int{imagefixture.Model: 2}, imageReviewUsage(t, f))
			if route == "bus" {
				select {
				case got := <-f.h.msgBus.OutboundMediaChan():
					t.Errorf("the stopped picture reached the media bus: call %q", got.ToolCallID)
				default:
				}
			} else {
				assertImageHistoryFrames(t, f.sid, pagingDrain(t, view))
			}
			reopen := f.newConn("picture-handover-reopen")
			f.h.handleAttachSession(ctx, "picture-handover-reopen", f.sid, nil, reopen)
			frames := pagingDrain(t, reopen)
			require.GreaterOrEqual(t, indexOfType(frames, "session_snapshot"), 0)
			assertImageHistoryFrames(t, f.sid, frames)
			assertImageHistoryPage(t, pagingRead(t, pagingAPIForAttach(f), f.sid, ""))
		})
	}
}

type imageHandoverObserver func(steer.Boundary, string, steer.Audience)

func (f imageHandoverObserver) Observe(b steer.Boundary, id string, a steer.Audience) { f(b, id, a) }

func startImageReviewTurn(t *testing.T, ctx context.Context, f *attachFixture, chat string) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	turn, joined := make(chan error, 1), make(chan struct{})
	t.Cleanup(func() {
		cancel()
		imageHistoryAwait(t, joined, "picture turn goroutine exit")
	})
	go func() {
		defer close(joined)
		_, err := f.loop.ProcessScheduled(ctx, "picture-history-agent", f.sid, "Make two pictures.", "webchat", chat)
		turn <- err
	}()
	return turn
}

func assertImageReviewFiles(t *testing.T, picture []byte) {
	t.Helper()
	work, err := workspace.SafeWorkDir(config.OmnipusHomeDir(), testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	files, err := os.ReadDir(filepath.Join(work, "images"))
	require.NoError(t, err)
	require.Len(t, files, 2, "one file for each completed request")
	for _, id := range []string{imageHistoryShownCall, imageHistorySavedCall} {
		assertImageSocketFile(t, work, id+".png", picture)
	}
}

func imageReviewUsage(t *testing.T, f *attachFixture) map[string]int {
	t.Helper()
	meta, err := f.store.GetMeta(f.sid)
	require.NoError(t, err)
	counts := make(map[string]int, len(meta.Stats.ByModel))
	for model, usage := range meta.Stats.ByModel {
		if usage.Pictures != 0 {
			counts[model] = usage.Pictures
		}
	}
	archive, err := session.NewArchiveDayStore(f.store.BaseDir(), f.sid)
	require.NoError(t, err)
	durable := map[string]int{}
	require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if record.Type == session.EntryTypeImageCall {
			durable[record.ModelID]++
		}
		return true
	}))
	require.Equal(t, durable, counts, "reported picture counts agree with the durable records")
	return counts
}
