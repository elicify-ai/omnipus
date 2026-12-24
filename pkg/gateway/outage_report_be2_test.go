package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func be2OutageRequest(user string, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/client-events/connection-outage", strings.NewReader(body))
	if user != "" {
		r = r.WithContext(context.WithValue(r.Context(), UserContextKey{}, &config.UserConfig{Username: user}))
	}
	return r
}

func be2Decoder(f outageReportFacts) outageReportDecoder {
	return func([]byte) (outageReportFacts, string, bool) { return f, "", false }
}

func TestBE2Outage_TimeRules(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	ok := outageReportFacts{StartedAt: now.Add(-40 * time.Second), LastConfirmedAt: now.Add(-41 * time.Second), EndedAt: now}
	assert.Empty(t, outageReportTimesInvalid(ok, now))
	zero := outageReportFacts{StartedAt: now, LastConfirmedAt: now, EndedAt: now}
	assert.Empty(t, outageReportTimesInvalid(zero, now), "DS-OUT row 2: 0 ms is accepted")
	for name, f := range map[string]outageReportFacts{
		"end before start":         {StartedAt: now, LastConfirmedAt: now, EndedAt: now.Add(-time.Millisecond)},
		"confirmed after start":    {StartedAt: now.Add(-time.Second), LastConfirmedAt: now, EndedAt: now},
		"longer than 7 days":       {StartedAt: now.Add(-7*24*time.Hour - time.Millisecond), LastConfirmedAt: now.Add(-8 * 24 * time.Hour), EndedAt: now},
		"end 6 min ahead of clock": {StartedAt: now, LastConfirmedAt: now, EndedAt: now.Add(6 * time.Minute)},
	} {
		assert.NotEmpty(t, outageReportTimesInvalid(f, now), name)
	}
}

func TestBE2Outage_HandlerAuthSizeRateIdempotency(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	f := outageReportFacts{ReportID: "r1", Kind: "offline", StartedAt: now.Add(-time.Minute), LastConfirmedAt: now.Add(-time.Minute), EndedAt: now}
	log := newOutageReportLog()

	w := httptest.NewRecorder()
	serveOutageReport(w, be2OutageRequest("", "{}"), log, be2Decoder(f), now)
	assert.Equal(t, http.StatusUnauthorized, w.Code, "DS-OUT row 9")

	w = httptest.NewRecorder()
	serveOutageReport(w, be2OutageRequest("dana", strings.Repeat("x", outageReportMaxBytes+1)), log, be2Decoder(f), now)
	assert.Equal(t, http.StatusBadRequest, w.Code, "DS-OUT row 7")
	assert.Contains(t, w.Body.String(), outageInvalidCode)

	log = newOutageReportLog()
	for i := 0; i < outageReportPerMinute; i++ {
		w = httptest.NewRecorder()
		serveOutageReport(w, be2OutageRequest("dana", "{}"), log, be2Decoder(f), now)
		require.Equal(t, http.StatusNoContent, w.Code, "request %d (repeats of one id answer 204, DS-OUT row 12)", i+1)
	}
	w = httptest.NewRecorder()
	serveOutageReport(w, be2OutageRequest("dana", "{}"), log, be2Decoder(f), now)
	assert.Equal(t, http.StatusTooManyRequests, w.Code, "DS-OUT row 8")
	assert.NotEmpty(t, w.Header().Get("Retry-After"))

	w = httptest.NewRecorder()
	bad := func([]byte) (outageReportFacts, string, bool) {
		return outageReportFacts{}, "unknown field note", false
	}
	serveOutageReport(w, be2OutageRequest("adam", "{}"), log, bad, now)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestBE2Outage_IdempotencyBound(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	l := newOutageReportLog()
	assert.True(t, l.firstSighting("dana", "x", now))
	assert.False(t, l.firstSighting("dana", "x", now), "a repeat is not logged again")
	assert.True(t, l.firstSighting("adam", "x", now), "ids are per person")
	for i := 0; i < outageReportSeenMax; i++ {
		l.firstSighting("dana", "n"+time.Duration(i).String(), now)
	}
	assert.True(t, l.firstSighting("dana", "x", now), "DS-OUT row 13: evicted after 1,000 newer ids")
	assert.True(t, l.firstSighting("eve", "y", now))
	assert.True(t, l.firstSighting("eve", "y", now.Add(outageReportSeenTTL)), "forgotten after 24 h")
}
