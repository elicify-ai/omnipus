package gateway

import (
	"container/list"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// Bounds of the §14.4 browser outage report (notifications spec §14.4,
// FR-073, DS-OUT).
const (
	outageReportMaxBytes    = 4 << 10            // body at most 4 KiB
	outageReportMaxDuration = 7 * 24 * time.Hour // an outage longer than 7 days is rejected
	// outageReportClockSkew is how far ended_at may lie ahead of the server
	// clock (DS-OUT row 6 rejects 6 minutes ahead).
	outageReportClockSkew = 5 * time.Minute
	outageReportSeenMax   = 1000           // idempotency LRU: last 1,000 ids per process
	outageReportSeenTTL   = 24 * time.Hour // each kept 24 h
	outageReportPerMinute = 10             // per user
	outageInvalidCode     = "invalid_outage_report"
)

// outageReportLog is the process-wide idempotency LRU and per-user limiter.
type outageReportLog struct {
	mu    sync.Mutex
	order *list.List               // front = newest; values are outageSeen
	ids   map[string]*list.Element // key user + "\x00" + report_id
	rate  map[string][]time.Time   // per-user accepted request times within the last minute
}

type outageSeen struct {
	key string
	at  time.Time
}

var outageReports = &outageReportLog{order: list.New(), ids: map[string]*list.Element{}, rate: map[string][]time.Time{}}

// allow applies the per-user limit; it returns the seconds to wait when the
// user already sent outageReportPerMinute reports in the last minute.
func (l *outageReportLog) allow(user string, now time.Time) (retryAfter int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.rate[user][:0]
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
	if len(kept) == 0 {
		kept = nil
	}
	l.rate[user] = append(kept, now)
	return 0, true
}

// firstSighting records (user, id) and reports whether it was not already
// among the kept ids. Ids older than 24 h and beyond the newest 1,000 are
// forgotten (the stated duplicate boundary).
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

// HandleConnectionOutageReport serves POST /api/v1/client-events/connection-outage
// (notifications spec §14.4, reportConnectionOutage). It validates the
// generated ConnectionOutageReport, writes one WARN "client connection outage"
// per (user, report_id) and stores nothing.
func (a *restAPI) HandleConnectionOutageReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	user, ok := r.Context().Value(UserContextKey{}).(*config.UserConfig)
	if !ok || user == nil {
		jsonErr(w, http.StatusUnauthorized, "invalid token")
		return
	}
	now := time.Now()
	if wait, allowed := outageReports.allow(user.Username, now); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		jsonErr(w, http.StatusTooManyRequests, "too many outage reports")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, outageReportMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			jsonErrCode(w, http.StatusBadRequest, "outage report is larger than 4 KiB", outageInvalidCode)
			return
		}
		jsonErrCode(w, http.StatusBadRequest, "outage report could not be read", outageInvalidCode)
		return
	}
	if msg, _ := validateBodyAgainstSchema("ConnectionOutageReport", raw); msg != "" {
		jsonErrCode(w, http.StatusBadRequest, msg, outageInvalidCode)
		return
	}
	var report gen.ConnectionOutageReport
	if err := json.Unmarshal(raw, &report); err != nil {
		jsonErrCode(w, http.StatusBadRequest, "outage report is not valid JSON", outageInvalidCode)
		return
	}
	if msg := outageReportTimesInvalid(report, now); msg != "" {
		jsonErrCode(w, http.StatusBadRequest, msg, outageInvalidCode)
		return
	}
	if outageReports.firstSighting(user.Username, report.ReportId.String(), now) {
		slog.Warn("client connection outage",
			"user", user.Username,
			"client_outage_kind", string(report.Kind),
			"started_at", report.StartedAt.UTC().Format(time.RFC3339Nano),
			"ended_at", report.EndedAt.UTC().Format(time.RFC3339Nano),
			"observed_duration_ms", report.EndedAt.Sub(report.StartedAt).Milliseconds(),
			"max_possible_duration_ms", report.EndedAt.Sub(report.LastConfirmedAt).Milliseconds(),
			"reconnect_attempts", report.ReconnectAttempts,
			"page_reloaded", report.PageReloaded,
		)
	}
	w.WriteHeader(http.StatusNoContent)
}

// outageReportTimesInvalid checks the time order the schema cannot express;
// it returns the rejection text, or "".
func outageReportTimesInvalid(r gen.ConnectionOutageReport, now time.Time) string {
	switch {
	case r.EndedAt.Before(r.StartedAt):
		return "ended_at is before started_at"
	case r.LastConfirmedAt.After(r.StartedAt):
		return "last_confirmed_at is after started_at"
	case r.EndedAt.Sub(r.StartedAt) > outageReportMaxDuration:
		return "the outage is longer than 7 days"
	case r.EndedAt.After(now.Add(outageReportClockSkew)):
		return "ended_at is in the future"
	}
	return ""
}
