//go:build s1seams

package images

import (
	"context"
	"encoding/json"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/tests/imagefixture"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pictureBodyBarrier struct {
	value any
	wait  func()
}

func (b pictureBodyBarrier) MarshalJSON() ([]byte, error) {
	b.wait()
	return json.Marshal(b.value)
}

// FR-16: a Stop accepted before the outgoing request must prevent that request,
// even if preparation or dial has already begun.
func TestPictureStopBeforeCompleteProviderRequest(t *testing.T) {
	for _, point := range []string{"body encoding", "dial"} {
		t.Run(point, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				stop bool
			}{{"continues without Stop", false}, {"Stop prevents write", true}} {
				t.Run(tc.name, func(t *testing.T) { testPictureWriteBarrier(t, point, tc.stop) })
			}
		})
	}
}

func testPictureWriteBarrier(t *testing.T, point string, stop bool) {
	t.Helper()
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	var seenMu sync.Mutex
	var requests []imagefixture.Request
	snapshot := func() []imagefixture.Request {
		seenMu.Lock()
		defer seenMu.Unlock()
		return append([]imagefixture.Request(nil), requests...)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		var fields map[string]any
		if err != nil || json.Unmarshal(data, &fields) != nil {
			http.Error(w, "incomplete picture request", http.StatusBadRequest)
			return
		}
		seenMu.Lock()
		requests = append(requests, imagefixture.Request{Method: r.Method, Path: r.URL.Path, Fields: fields})
		seenMu.Unlock()
		laneCWrite(t, w, answer)
	}))
	t.Cleanup(server.Close)
	entry := make(chan struct{})
	release := make(chan struct{})
	var once, entered sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var accepted atomic.Bool
	ctx, cancel := context.WithCancel(laneCWithGuard(t))
	defer cancel()
	ctx = WithStopAccepted(ctx, accepted.Load)
	barrier := func() {
		entered.Do(func() { close(entry) })
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	c := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), server.URL, laneCGuard)
	switch point {
	case "body encoding":
		// Pause at the first starting picture's JSON encoding. The row copy
		// delegates to the original encoder and leaves the wire value intact.
		impl, ok := c.(*caller)
		require.True(t, ok, "the connection is the real caller")
		row := *impl.row
		encode := row.image
		require.NotNil(t, encode, "fixture row has an image field encoder")
		row.image = func(dataURL string) any {
			return pictureBodyBarrier{value: encode(dataURL), wait: barrier}
		}
		impl.row = &row
	case "dial":
		// Go's network dial callback is before the connection is usable.
		// There is no fake HTTP transport: the real one still writes the request.
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			ConnectStart: func(_, _ string) { barrier() },
		})
	}
	req := laneCRequest(p)
	req.Images = []Input{{MIMEType: "image/png", Data: picture}}
	type outcome struct {
		result Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := c.Create(ctx, req)
		done <- outcome{res, err}
	}()
	select {
	case <-entry:
	case out := <-done:
		t.Fatalf("caller exited before the %s barrier: %v", point, out.err)
	case <-ctx.Done():
		t.Fatalf("fixture did not reach %s: %v", point, ctx.Err())
	}
	require.Empty(t, snapshot(), "provider has no complete request at the barrier")
	if stop {
		accepted.Store(true)
		require.NoError(t, ctx.Err(), "accepting Stop does not yet hard-cancel the call")
		hardCut := time.AfterFunc(3*time.Second, cancel) // FR-37: existing grace ends about 3 s after Stop.
		defer hardCut.Stop()
	}
	unblock()
	select {
	case out := <-done:
		seen := snapshot()
		if stop {
			assert.Empty(t, seen, "Stop accepted during %s: provider got a complete request", point)
			assert.ErrorIs(t, out.err, context.Canceled)
			assert.Empty(t, out.result.Data, "no new picture can arrive from an unsent request")
			return
		}
		require.Len(t, seen, 1, "same barrier permits one complete provider request without Stop")
		assert.Equal(t, http.MethodPost, seen[0].Method)
		assert.Equal(t, p.editPath, seen[0].Path)
		assert.Equal(t, req.Prompt, seen[0].Fields["prompt"])
		laneCWireImages(t, p, seen[0].Fields, req.Images)
		laneCResult(t, out.result, out.err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
	case <-time.After(laneCGuard):
		t.Fatal("fixture: picture caller did not exit after releasing the barrier")
	}
}
