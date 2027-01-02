// outage_report.go — the server side of the browser outage report
// (notifications spec §14.4, FR-062, FR-073, DS-OUT): POST
// /api/v1/client-events/connection-outage. Only a signed-in person may call
// it (the route sits behind withAuth, and the handler refuses a request
// without a user); the body is at most 4 KiB; each person may send at most
// 10 reports a minute (429 with Retry-After); a repeated report id within
// the bounds of the idempotency memory answers 204 and logs nothing new. It
// stores nothing: an accepted report is one WARN "client connection outage"
// line with only enumerated fields, so nothing the person typed reaches the
// log.
//
// The request body is decoded by the caller-supplied decoder, which reads
// the generated ConnectionOutageReport type once the contract carries it
// (Hard Constraint #8); this file holds every rule that does not depend on
// the wire shape.
package gateway

import (
	"container/list"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Bounds of the §14.4 outage report (DS-OUT).
const (
	outageReportMaxBytes    = 4 << 10            // body at most 4 KiB (DS-OUT row 7)
	outageReportMaxDuration = 7 * 24 * time.Hour // longer than 7 days is rejected (row 5)
	// outageReportClockSkew is how far ended_at may lie ahead of the server
	// clock (row 6 rejects 6 minutes ahead).
	outageReportClockSkew = 5 * time.Minute
	outageReportSeenMax   = 1000           // idempotency memory: the last 1,000 ids per process
	outageReportSeenTTL   = 24 * time.Hour // each kept 24 h
	outageReportPerMinute = 10             // per person (row 8)
	outageInvalidCode     = "invalid_outage_report"
)

// outageReportFacts are one decoded report's facts (§14.4 server bullet 2).
// not-wire-format: an in-process value filled from the generated
// ConnectionOutageReport by the decoder; it is never encoded.
type outageReportFacts struct {
	ReportID          string
	Kind              string
	StartedAt         time.Time
	LastConfirmedAt   time.Time
	EndedAt           time.Time
	ReconnectAttempts int
	PageReloaded      bool
}

// outageReportDecoder validates raw against the ConnectionOutageReport
// schema and decodes it. msg is the 400 rejection text ("" on success);
// serverErr marks a server-side failure (500), such as a schema that cannot
// be compiled.
type outageReportDecoder func(raw []byte) (facts outageReportFacts, msg string, serverErr bool)

// outageReportLog is the process-wide idempotency memory and per-person
// limiter.
type outageReportLog struct {
	mu    sync.Mutex
	order *list.List               // front = newest; values are outageSeen
	ids   map[string]*list.Element // key user + "\x00" + report_id
	rate  map[string][]time.Time   // per-person accepted request times within the last minute
}

type outageSeen struct {
	key string
	at  time.Time
}

func newOutageReportLog() *outageReportLog {
	return &outageReportLog{order: list.New(), ids: map[string]*list.Element{}, rate: map[string][]time.Time{}}
}

// outageReports is the one log of the gateway process.
var outageReports = newOutageReportLog()

// allow applies the per-person limit. It returns the seconds to wait when
// the person already sent outageReportPerMinute reports in the last minute.
func (l *outageReportLog) allow(user string, now time.Time) (retryAfter int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var kept []time.Time
	for _, t := range l.rate[user] {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	if len(kept) >= outageReportPerMinute {
		l.rate[user] = kept
		wait := time.Minute - now.Sub(kept[0])
		return max(1, int((wait+time.Second-1)/time.Second)), false
	}
	l.rate[user] = append(kept, now)
	return 0, true
}

// firstSighting records (user, id) and reports whether it was not already
// remembered. Ids older than 24 h, and beyond the newest 1,000, are
// forgotten: the stated duplicate boundary (§14.4).
func (l *outageReportLog) firstSighting(user, id string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for back := l.order.Back(); back != nil; back = l.order.Back() {
		seen, _ := back.Value.(outageSeen)
		if now.Sub(seen.at) < outageReportSeenTTL {
			break
		}
		l.order.Remove(back)
		delete(l.ids, seen.key)
	}
	key := user + "\x00" + id
	if _, dup := l.ids[key]; dup {
		return false
	}
	l.ids[key] = l.order.PushFront(outageSeen{key: key, at: now})
	for l.order.Len() > outageReportSeenMax {
		back := l.order.Back()
		seen, _ := back.Value.(outageSeen)
		l.order.Remove(back)
		delete(l.ids, seen.key)
	}
	return true
}

// serveOutageReport is the handler body: method, signed-in person, rate
// limit, size limit, schema and decode (decode), time order, idempotency,
// then the WARN line and 204.
func serveOutageReport(w http.ResponseWriter, r *http.Request, reports *outageReportLog, decode outageReportDecoder, now time.Time) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	user, ok := r.Context().Value(UserContextKey{}).(*config.UserConfig)
	if !ok || user == nil || user.Username == "" {
		jsonErr(w, http.StatusUnauthorized, "sign in to send an outage report")
		return
	}
	if wait, allowed := reports.allow(user.Username, now); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		jsonErr(w, http.StatusTooManyRequests, "too many outage reports; try again after the Retry-After time")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, outageReportMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			jsonErrCode(w, http.StatusBadRequest, "the outage report is larger than 4 KiB", outageInvalidCode)
			return
		}
		jsonErrCode(w, http.StatusBadRequest, "the outage report could not be read", outageInvalidCode)
		return
	}
	facts, msg, serverErr := decode(raw)
	if serverErr {
		jsonErr(w, http.StatusInternalServerError, msg)
		return
	}
	if msg != "" {
		jsonErrCode(w, http.StatusBadRequest, msg, outageInvalidCode)
		return
	}
	if msg := outageReportTimesInvalid(facts, now); msg != "" {
		jsonErrCode(w, http.StatusBadRequest, msg, outageInvalidCode)
		return
	}
	if reports.firstSighting(user.Username, facts.ReportID, now) {
		logClientOutage(user.Username, facts)
	}
	w.WriteHeader(http.StatusNoContent)
}

// outageReportTimesInvalid checks the time rules the schema cannot express
// (DS-OUT rows 3 to 6); it returns the rejection text, or "".
func outageReportTimesInvalid(f outageReportFacts, now time.Time) string {
	switch {
	case f.EndedAt.Before(f.StartedAt):
		return "ended_at is before started_at"
	case f.LastConfirmedAt.After(f.StartedAt):
		return "last_confirmed_at is after started_at"
	case f.EndedAt.Sub(f.StartedAt) > outageReportMaxDuration:
		return "the outage is longer than 7 days"
	case f.EndedAt.After(now.Add(outageReportClockSkew)):
		return "ended_at is more than 5 minutes ahead of the server clock"
	}
	return ""
}

// logClientOutage writes the one §14.4 WARN line: enumerated fields only.
func logClientOutage(user string, f outageReportFacts) {
	slog.Warn("client connection outage",
		"user", user,
		"client_outage_kind", f.Kind,
		"started_at", f.StartedAt.UTC().Format(time.RFC3339Nano),
		"ended_at", f.EndedAt.UTC().Format(time.RFC3339Nano),
		"observed_duration_ms", f.EndedAt.Sub(f.StartedAt).Milliseconds(),
		"max_possible_duration_ms", f.EndedAt.Sub(f.LastConfirmedAt).Milliseconds(),
		"reconnect_attempts", f.ReconnectAttempts,
		"page_reloaded", f.PageReloaded,
	)
}
