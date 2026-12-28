package gateway

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

type laneB2ImageBeforeReply struct {
	slog.Handler
	atAuditWarning func()
}

func (h laneB2ImageBeforeReply) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "audit write failed" {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "event" && a.Value.String() == laneB2ImageAuditEvent {
				h.atAuditWarning()
				return false
			}
			return true
		})
	}
	return h.Handler.Handle(ctx, r)
}

// Concurrent save behavior: the PUT applied its pair,
// another request cleared it before the PUT replied, and the original PUT
// must still return its own pair. Force that ordering, not a timed race.
func TestLaneB22310ImageModelPutAnswersItsSavedPairAfterLaterDelete(t *testing.T) {
	const provider, model = "openrouter", "typed/first-save"
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider(provider, "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	// An actual file logger failure gives a synchronous observation point at
	// the gateway warning (after the write lock has been released). This is
	// best-effort audit; it must not change the setting or its reply.
	require.NoError(t, f.api.auditor.Close())
	savedDefault := slog.Default()
	savedWriter, savedFlags, savedPrefix := log.Writer(), log.Flags(), log.Prefix()
	t.Cleanup(func() {
		slog.SetDefault(savedDefault)
		log.SetOutput(savedWriter)
		log.SetFlags(savedFlags)
		log.SetPrefix(savedPrefix)
	})
	var encountered atomic.Bool
	var beforeDelete, deleted *httptest.ResponseRecorder
	// Keep WARN enabled and write to a private buffer to avoid re-entering package log.
	warnings := slog.NewTextHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn})
	observer := laneB2ImageBeforeReply{Handler: warnings, atAuditWarning: func() {
		if encountered.CompareAndSwap(false, true) {
			beforeDelete = f.request(http.MethodGet, laneB2ImageModelPath, "")
			deleted = f.request(http.MethodDelete, laneB2ImageModelPath, "")
		}
	}}
	require.True(t, observer.Enabled(t.Context(), slog.LevelWarn), "the warning must reach the observer")
	slog.SetDefault(slog.New(observer))
	body := laneB2ImagePutBody(t, provider, model)
	type responses struct{ put, afterDelete *httptest.ResponseRecorder }
	done := make(chan responses, 1)
	go func() {
		put := f.request(http.MethodPut, laneB2ImageModelPath, body)
		done <- responses{put: put, afterDelete: f.request(http.MethodGet, laneB2ImageModelPath, "")}
	}()
	// Bound the entire request sequence, including the nested DELETE. If
	// the warning ever moves inside the write lock, fail rather than hang.
	const waitLimit = 5 * time.Second
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	var got responses
	select {
	case got = <-done:
	case <-deadline.C:
		t.Fatalf("PUT → audit warning → GET → DELETE → PUT reply → GET did not finish in %s", waitLimit)
	}
	require.True(t, encountered.Load(), "instrument: the DELETE must run after the PUT applies but before it replies")
	laneB2ImageExpectModel(t, beforeDelete, provider, model, "ready", "")
	require.Equal(t, http.StatusNoContent, deleted.Code, deleted.Body.String())
	f.expectDisk(t, "", "")
	require.Equal(t, "no image model", laneB2ImageError(t, got.afterDelete, http.StatusNotFound).Error)
	require.Zero(t, f.reloads.Load())
	laneB2ImageExpectModel(t, got.put, provider, model, "ready", "")
}
