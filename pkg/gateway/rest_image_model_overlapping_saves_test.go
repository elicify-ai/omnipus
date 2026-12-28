//go:build s1seams

package gateway

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

func TestImageModelSaveChecksThePairInUseAfterEarlierWrites(t *testing.T) {
	const provider, a, b = "openrouter", "typed/picture-a", "typed/picture-b"
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider(provider, "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	bodyA, bodyB := laneB2ImagePutBody(t, provider, a), laneB2ImagePutBody(t, provider, b)
	put := func(body string) *httptest.ResponseRecorder {
		return f.request(http.MethodPut, laneB2ImageModelPath, body)
	}
	get := func() *httptest.ResponseRecorder { return f.request(http.MethodGet, laneB2ImageModelPath, "") }
	laneB2ImageExpectModel(t, put(bodyA), provider, a, "ready", "")
	laneB2ImageExpectModel(t, get(), provider, a, "ready", "")
	f.expectDisk(t, provider, a)

	parked, release := make(chan struct{}), make(chan struct{})
	var visits atomic.Int32
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(testseam.SetBeforeImageModelWrite(func(p, model string) {
		if p == provider && model == a && visits.Add(1) == 1 {
			close(parked)
			<-release
		}
	}))
	startPut := func(body string) <-chan *httptest.ResponseRecorder {
		result := make(chan *httptest.ResponseRecorder, 1)
		joined := make(chan struct{})
		t.Cleanup(func() {
			unblock()
			imageHistoryAwait(t, joined, "settings request to exit")
		})
		go func() {
			defer close(joined)
			result <- put(body)
		}()
		return result
	}
	delayed := startPut(bodyA)
	imageHistoryAwait(t, parked, "first save of A reached the writer boundary")

	// Change the running pair, then save A without applying it.
	laneB2ImageExpectModel(t, imageHistoryAwait(t, startPut(bodyB), "save of B while A is parked"), provider, b, "ready", "")
	laneB2ImageExpectModel(t, get(), provider, b, "ready", "")
	f.expectDisk(t, provider, b)
	restoreRoster := blockImageModelRosterRefresh(t, f.api)
	keys := []any{laneB2ImageModelKey}
	laneB2RequireSavedNotRefreshed(t, put(bodyA), keys)
	f.expectDisk(t, provider, a)
	laneB2ImageExpectModel(t, get(), provider, b, "ready", "")

	unblock()
	// The refresh failure is still present. The parked save must not claim A
	// was unchanged and in use just because the disk now contains A again.
	laneB2RequireSavedNotRefreshed(t, imageHistoryAwait(t, delayed, "parked save of A"), keys)
	laneB2ImageExpectModel(t, get(), provider, b, "ready", "")
	f.expectDisk(t, provider, a)
	require.EqualValues(t, 2, visits.Load(), "both requests to save A crossed the writer boundary")
	restoreRoster()
}
