//go:build s1seams

package agent

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageWriteReceiptRequiresACompleteRequest(t *testing.T) {
	const marker = "fixture-only-image-prompt-marker"
	const payloadSize = 12 << 20 // Must exceed the TCP buffers before the receiver resets the socket.
	picture := imagefixture.Picture(t, color.NRGBA{G: 79, A: 255})
	for _, row := range []struct {
		name, reason, instruction string
		partial                   bool
	}{
		{"not-reached", "I can't reach OpenRouter, so no picture was made. Check your network or proxy.", loopImageNoRequest, false},
		{"dropped", "The connection to OpenRouter dropped before the picture arrived. It may have been charged, so I didn't try again.", loopImageMayCharge, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			readLog := captureLogFile(t, logger.INFO)
			server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			args := map[string]any{"name": "unsaved.png", "prompt": marker}
			if row.partial {
				args["images"] = []string{"starting.png"}
			}
			f := newLoopImageFixture(t,
				loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
				loopImageStep(loopFixtureCall(row.name, "create_image", args)), loopImageTerminal())
			loopImageControl(t, f, server, picture)
			if row.partial {
				a2WriteLargeStartingPNG(t, filepath.Join(f.workDir, "starting.png"))
			}
			require.Equal(t, []string{"picture request written out", "picture call ended"}, a2PictureLogMessages(loopImageLogForCall(t, readLog(), "control")))

			var entered atomic.Int32
			var reset atomic.Bool
			address := a2RefusedImageAddress(t)
			if row.partial {
				peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					entered.Add(1)
					if r.ContentLength <= payloadSize {
						t.Error("fixture request is not large enough to hold open a partial upload")
						return
					}
					if _, err := io.ReadFull(r.Body, make([]byte, 1)); err != nil {
						t.Errorf("fixture could not read the first uploaded byte: %v", err)
						return
					}
					conn, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						t.Errorf("fixture could not take the loopback connection: %v", err)
						return
					}
					tcp, ok := conn.(*net.TCPConn)
					if !ok {
						t.Error("fixture did not get a TCP connection")
					} else if err := tcp.SetLinger(0); err != nil {
						t.Errorf("fixture could not enable a TCP reset: %v", err)
					} else {
						reset.Store(true)
					}
					if err := conn.Close(); err != nil {
						t.Errorf("fixture could not close the socket: %v", err)
					}
				}))
				t.Cleanup(peer.Close)
				address = peer.URL
			}
			imagefixture.WithAddress(t, func(_, _ string) string { return address })
			meta := imageRecordingSession(t, f)
			ctx, cancel := context.WithTimeout(t.Context(), loopImageWait)
			defer cancel()
			var connected, attempted, writeCount atomic.Int32
			writes := make(chan error, 1)
			ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
				ConnectDone: func(_, _ string, _ error) { attempted.Add(1) },
				GotConn:     func(httptrace.GotConnInfo) { connected.Add(1) },
				WroteRequest: func(info httptrace.WroteRequestInfo) {
					if writeCount.Add(1) == 1 {
						writes <- info.Err
					}
				},
			})
			_, err := f.loop.runAgentLoop(ctx, f.tool, processOptions{
				SessionKey: meta.ID, Channel: loopImageChat, ChatID: meta.ID, WorkspaceID: testHarnessWorkspaceMembershipID,
				UserMessage: "Make the requested picture.", DefaultResponse: defaultResponse, TranscriptSessionID: meta.ID, TranscriptStore: f.store,
			})
			require.NoError(t, err)
			require.Equal(t, int32(1), attempted.Load(), "a real dial is attempted once")
			if row.partial {
				require.Equal(t, int32(1), entered.Load(), "some bytes reached exactly one HTTP request")
				require.Equal(t, int32(1), connected.Load())
				require.True(t, reset.Load())
				require.Error(t, loopImageAwait(t, writes, "the incomplete request write"))
				require.Equal(t, int32(1), writeCount.Load(), "the partial upload was never retried")
			} else {
				require.Zero(t, connected.Load(), "the connection never opened")
				require.Zero(t, writeCount.Load(), "the client never wrote a request")
			}
			for _, carrier := range assertLoopImageFailure(t, f, meta.ID, row.name, "connection_dropped", row.reason, row.instruction) {
				require.NotContains(t, carrier, marker)
			}
			receipts := loopImageLogForCall(t, readLog(), row.name)
			require.Equal(t, []string{"picture call ended"}, a2PictureLogMessages(receipts))
			require.Equal(t, "connection_dropped", receipts[0]["kind"])
			require.Equal(t, float64(0), receipts[0]["status"], "neither fault returned an HTTP status")
			require.NotContains(t, readLog(), marker)
			f.assertDisk(t, "unsaved.png", nil)
			f.assertCount(t, meta.ID, 0)
			require.Empty(t, f.mediaFor(t, meta.ID))
			assertLoopImageRequests(t, server, "control")
		})
	}
}

func a2WriteLargeStartingPNG(t *testing.T, path string) {
	t.Helper()
	const side = 2048
	noise := rand.New(rand.NewPCG(13, 27))
	picture := image.NewNRGBA(image.Rect(0, 0, side, side))
	for i := 0; i < len(picture.Pix); i += 4 {
		rgb := noise.Uint32()
		picture.Pix[i], picture.Pix[i+1], picture.Pix[i+2], picture.Pix[i+3] = byte(rgb), byte(rgb>>8), byte(rgb>>16), 255
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	writeErr := encoder.Encode(out, picture)
	require.NoError(t, out.Close())
	require.NoError(t, writeErr, "a real PNG below the input limit creates a body larger than socket buffers")
}

func a2RefusedImageAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	address := "http://" + listener.Addr().String()
	require.NoError(t, listener.Close())
	return address
}

func a2PictureLogMessages(lines []map[string]any) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		text, _ := line["message"].(string)
		out = append(out, text)
	}
	return out
}
