// outage_report_test.go — T-27 (notifications spec docs/internal/specs/
// notifications-spec.md §19.1 row T-27; §7.3 operation reportConnectionOutage;
// §14.4 browser↔server outage report; FR-062, FR-073; DS-OUT rows 1–13;
// scenarios S-81, S-82, S-83, S-112).
//
// The endpoint the second half adds: POST /client-events/connection-outage
// (gateway /api/v1 prefix) — authenticated (bearer), body ≤ 4 KiB, enumerated
// fields only (additionalProperties false), 10 reports/min/user → 429 with
// Retry-After, duplicate report ids answered 204 but logged once within the
// stated duplicate bound (the last 1,000 report ids are remembered for 24 h),
// and one WARN "client connection outage" line per accepted report carrying
// user, client_outage_kind, started_at, ended_at, observed_duration_ms
// (= ended − started), max_possible_duration_ms (= ended − last_confirmed),
// reconnect_attempts, page_reloaded (§14.4). No free-text field exists, so
// nothing user-typed reaches the log.
//
// Drive: the real route registration — restAPI.registerAdditionalEndpoints
// with a recording registrar — then every DS-OUT row through the captured
// handler, which is the same auth/body-limit/rate-limit chain production
// registers for the route. Auth exercises the real bearer path (id-tagged
// token entries, bcrypt-verified) against a config snapshot, exactly the way
// withAuthAndBodyLimit reads it.
//
// RED on the pre-change tree: the route does not exist, so the probe fatals
// BLOCKED naming §14.4. The DS-OUT rows behind the probe are the oracle the
// implementation must satisfy once it lands; row 13's 24 h LRU expiry is the
// one deliberate gap (it needs a clock seam to drive in-process and is noted
// in the test-side report).
package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// outageReportRoutePattern is §7.3's operation path (POST
// /client-events/connection-outage) under the gateway /api/v1 prefix, the
// same bare-path convention every other registration in
// registerAdditionalEndpoints uses (e.g. /api/v1/notification-preferences).
const outageReportRoutePattern = "/api/v1/client-events/connection-outage"

// outageTokenID derives the id-tagged bearer id for a drive identity. Token
// ids must not contain underscores: config.TokenIDFromRaw splits the raw
// bearer on the FIRST underscore after the omnipus_ prefix, so an underscore
// inside the id would truncate it.
func outageTokenID(name string) string { return "tk-" + name }

// outageRawToken mints the raw bearer for a token id: "omnipus_<id>_<secret>"
// (SEC-1), with the secret derived exactly as outageUser hashes it.
func outageRawToken(tokenID string) string {
	return "omnipus_" + tokenID + "_" + outageSecret(tokenID)
}

// outageSecret is unique per id, has no underscore and stays under bcrypt's
// 72-byte limit.
func outageSecret(tokenID string) string { return strings.Repeat("7", 32) + tokenID }

// outageUser builds one id-tagged token identity (config.TokenEntry): the
// stored hash covers only the secret body (config.TokenSecret), so
// verification is a single indexed bcrypt compare — the fast path row 13's
// ~2,000-request drive depends on.
func outageUser(t *testing.T, name string) config.UserConfig {
	t.Helper()
	tokenID := outageTokenID(name)
	return config.UserConfig{
		Username: name,
		Tokens: []config.TokenEntry{{
			ID:   tokenID,
			Hash: hashBearer(t, outageSecret(tokenID)),
		}},
	}
}

// outageRouteRecorder captures registerAdditionalEndpoints' registrations so
// a test can drive the exact handler chain production registers for a route
// without starting a listener.
type outageRouteRecorder struct {
	mu       sync.Mutex
	handlers map[string]http.Handler
}

func newOutageRouteRecorder() *outageRouteRecorder {
	return &outageRouteRecorder{handlers: map[string]http.Handler{}}
}

func (r *outageRouteRecorder) RegisterHTTPHandler(pattern string, handler http.Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[pattern] = handler
}

func (r *outageRouteRecorder) handlerFor(pattern string) (http.Handler, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, ok := r.handlers[pattern]
	return h, ok
}

// outageRegisteredRoutes registers every additional endpoint on a minimal
// test restAPI and returns the recorder.
func outageRegisteredRoutes(t *testing.T) *outageRouteRecorder {
	t.Helper()
	api, cleanup := newTestRestAPI(t)
	t.Cleanup(cleanup)
	rec := newOutageRouteRecorder()
	api.registerAdditionalEndpoints(rec)
	return rec
}

// mustOutageHandler returns the registered outage handler or fatals BLOCKED.
func mustOutageHandler(t *testing.T, rec *outageRouteRecorder) http.Handler {
	t.Helper()
	h, ok := rec.handlerFor(outageReportRoutePattern)
	if !ok {
		t.Fatalf("BLOCKED: the §14.4 outage report endpoint is not registered — required by notifications spec §7.3 (reportConnectionOutage POST /client-events/connection-outage), §14.4, FR-062, FR-073; DS-OUT rows 1–13 have no drive. No route, no invalid_outage_report code, no idempotency LRU (last 1,000 report ids / 24 h), no WARN \"client connection outage\" line with user, client_outage_kind, started_at, ended_at, observed_duration_ms, max_possible_duration_ms, reconnect_attempts, page_reloaded")
	}
	return h
}

// outagePost drives one request through the captured handler. ip isolates
// requests from each other under an IP-keyed rate limiter; the token id
// isolates them under a per-user one.
func outagePost(t *testing.T, h http.Handler, cfg *config.Config, rawToken, ip string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, outageReportRoutePattern, bytes.NewReader(body))
	if rawToken != "" {
		r.Header.Set("Authorization", "Bearer "+rawToken)
	}
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = ip
	ctx := r.Context()
	if cfg != nil {
		ctx = putConfigSnapshot(ctx, cfg)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r.WithContext(ctx))
	return rr
}

// outageBody builds a ConnectionOutageReport per §7.3's enumerated shape
// (report_id UUID required, kind offline|server_unreachable, started_at,
// last_confirmed_at ≤ started_at, ended_at, reconnect_attempts ≥ 0,
// page_reloaded).
func outageBody(reportID string, started, lastConfirmed, ended time.Time, attempts int, reloaded bool) []byte {
	b, err := json.Marshal(map[string]any{
		"report_id":          reportID,
		"kind":               "server_unreachable",
		"started_at":         started.UTC().Format(time.RFC3339Nano),
		"last_confirmed_at":  lastConfirmed.UTC().Format(time.RFC3339Nano),
		"ended_at":           ended.UTC().Format(time.RFC3339Nano),
		"reconnect_attempts": attempts,
		"page_reloaded":      reloaded,
	})
	if err != nil {
		panic(err) // map of JSON-native values cannot fail to marshal
	}
	return b
}

// outageUUID mints the seq-th syntactically valid UUID (version nibble 4,
// variant 8) — §7.3 types report_id as a UUID.
func outageUUID(seq *int) string {
	*seq++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", *seq)
}

// captureOutageLog redirects the default slog handler into buf at debug level
// so WARN-line assertions read exactly what the handler logged.
func captureOutageLog(t *testing.T, buf *bytes.Buffer) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

// outageWarnLines returns the captured "client connection outage" lines.
func outageWarnLines(buf *bytes.Buffer) []string {
	var lines []string
	for _, ln := range strings.Split(buf.String(), "\n") {
		if strings.Contains(ln, "client connection outage") {
			lines = append(lines, ln)
		}
	}
	return lines
}

// outageWarnLinesWithObserved filters WARN lines to one observed duration —
// rows pick durations no other report in the same drive uses, so the count
// identifies that report's lines.
func outageWarnLinesWithObserved(buf *bytes.Buffer, observedMS int64) []string {
	needle := "observed_duration_ms=" + strconv.FormatInt(observedMS, 10)
	var lines []string
	for _, ln := range outageWarnLines(buf) {
		if strings.Contains(ln, needle) {
			lines = append(lines, ln)
		}
	}
	return lines
}

// TestOutageReportRouteRegistered — the endpoint exists, registered on the
// real chain, and the instrument can see the difference: today's Debug-level
// "connection closed unexpectedly" line (§14.4's O4 target) is present in
// pkg/gateway, so a passing scan means the scan works, and the route probe
// that follows fails loudly while the endpoint is missing.
func TestOutageReportRouteRegistered(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err, "SETUP: read the pkg/gateway sources")
	foundCloseLine := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		require.NoError(t, err, "SETUP: read %s", e.Name())
		if strings.Contains(string(src), "connection closed unexpectedly") {
			foundCloseLine = true
		}
	}
	require.True(t, foundCloseLine,
		"instrument check: the O4 target line 'connection closed unexpectedly' exists in pkg/gateway today (§14.4 moves it to WARN with user and connection age)")

	rec := outageRegisteredRoutes(t)
	h, ok := rec.handlerFor(outageReportRoutePattern)
	if !ok {
		t.Fatalf("BLOCKED: route %q is not registered — required by notifications spec §7.3 (reportConnectionOutage POST /client-events/connection-outage), §14.4, FR-073 (authenticated, enumerated fields only, ≤ 4 KiB, ≤ 10/min/user with Retry-After)", outageReportRoutePattern)
	}
	require.NotNil(t, h)
}

// TestOutageReportValidationIdempotencyRateLimit — T-27's DS-OUT rows 1–13
// through the registered handler. Each row drives its own bearer identity and,
// where a limiter could interfere, its own source IP or a fixed one — so no
// row's verdict can be caused by another row's requests whichever way the
// limiter keys callers (§14.4 states 10/min/user).
func TestOutageReportValidationIdempotencyRateLimit(t *testing.T) {
	rec := outageRegisteredRoutes(t)
	h := mustOutageHandler(t, rec)

	// Identities: dana for the WARN-line field assertions (§14.4 logs the
	// user), one identity per validation row, a flood identity for row 8, and
	// 205 rotation identities for row 13's fillers (≤ 10 requests each, so a
	// per-user 10/min budget can never produce a verdict there) plus lru-x,
	// which sends row 13's tracked reports.
	names := []string{"dana", "row2", "row3", "row4", "row5", "row6", "row7", "row9", "row10", "row11", "row12", "flood8", "lru-x"}
	for i := 0; i < 205; i++ {
		names = append(names, fmt.Sprintf("lru-u%d", i))
	}
	cfg := &config.Config{}
	for _, name := range names {
		cfg.Gateway.Users = append(cfg.Gateway.Users, outageUser(t, name))
	}

	var buf bytes.Buffer
	captureOutageLog(t, &buf)

	idSeq := 0
	ipSeq := 0
	nextIP := func() string {
		ipSeq++
		return fmt.Sprintf("203.0.113.%d.%d", ipSeq/250, ipSeq%250)
	}
	freshIP := func() string { return nextIP() }           // a distinct IP per request
	fixedIP := func() string { return "198.51.100.7:443" } // one IP across a drive

	// send drives one request as the named identity from its own fresh IP.
	send := func(name string, body []byte) *httptest.ResponseRecorder {
		return outagePost(t, h, cfg, outageRawToken(outageTokenID(name)), freshIP(), body)
	}
	// sendAll drives every request as one identity from one fixed IP — the
	// shape a rate limiter must react to (row 8).
	sendAll := func(name string, body []byte) *httptest.ResponseRecorder {
		return outagePost(t, h, cfg, outageRawToken(outageTokenID(name)), fixedIP(), body)
	}

	t.Run("row1_accepts_40s_outage_and_warns_both_durations", func(t *testing.T) {
		start := time.Now().Add(-40 * time.Second)
		resp := send("dana", outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), time.Now(), 2, false))
		require.Equal(t, http.StatusNoContent, resp.Code,
			"DS-OUT row 1 / S-81: a 40 s outage with last confirmation 1 s before start is accepted")

		lines := outageWarnLinesWithObserved(&buf, 40_000)
		require.Len(t, lines, 1,
			"§14.4: exactly one WARN \"client connection outage\" for the accepted report")
		ln := lines[0]
		for _, want := range []string{
			"level=WARN",
			`msg="client connection outage"`,
			"user=dana",
			"client_outage_kind=server_unreachable",
			"observed_duration_ms=40000",
			"max_possible_duration_ms=41000", // ended − last_confirmed (§14.4)
			"reconnect_attempts=2",
			"page_reloaded=false",
			"started_at=",
			"ended_at=",
		} {
			require.Contains(t, ln, want,
				"§14.4: the WARN line carries the full field set (user, client_outage_kind, started_at, ended_at, observed_duration_ms, max_possible_duration_ms, reconnect_attempts, page_reloaded)")
		}
	})

	t.Run("row2_zero_duration_boundary_accepted", func(t *testing.T) {
		start := time.Now()
		resp := send("row2", outageBody(outageUUID(&idSeq), start, start, start, 0, false))
		require.Equal(t, http.StatusNoContent, resp.Code,
			"DS-OUT row 2: start = end is the accepted 0 ms boundary")
		lines := outageWarnLinesWithObserved(&buf, 0)
		require.Len(t, lines, 1, "§14.4: the 0 ms boundary is logged with observed_duration_ms 0")
		require.Contains(t, lines[0], "max_possible_duration_ms=0")
	})

	t.Run("row3_end_before_start_rejected", func(t *testing.T) {
		start := time.Now().Add(-time.Minute)
		resp := send("row3", outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), start.Add(-2*time.Minute), 0, false))
		require.Equal(t, http.StatusBadRequest, resp.Code, "DS-OUT row 3 / S-82: end < start is rejected")
		require.Equal(t, "invalid_outage_report", errBodyCode(t, resp),
			"§7.3: the endpoint's 400 carries code invalid_outage_report")
	})

	t.Run("row4_last_confirmed_after_started_rejected", func(t *testing.T) {
		start := time.Now().Add(-time.Minute)
		resp := send("row4", outageBody(outageUUID(&idSeq), start, start.Add(5*time.Second), time.Now(), 0, false))
		require.Equal(t, http.StatusBadRequest, resp.Code, "DS-OUT row 4: last_confirmed_at after started_at is rejected")
		require.Equal(t, "invalid_outage_report", errBodyCode(t, resp))
	})

	t.Run("row5_duration_over_seven_days_rejected", func(t *testing.T) {
		start := time.Now().Add(-7*24*time.Hour - time.Millisecond)
		resp := send("row5", outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), time.Now(), 0, false))
		require.Equal(t, http.StatusBadRequest, resp.Code, "DS-OUT row 5: a 7 d + 1 ms outage exceeds the accepted maximum and is rejected")
	})

	t.Run("row6_end_after_server_now_rejected", func(t *testing.T) {
		start := time.Now().Add(-time.Minute)
		resp := send("row6", outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), time.Now().Add(6*time.Minute), 0, false))
		require.Equal(t, http.StatusBadRequest, resp.Code, "DS-OUT row 6: an end 6 min in the future is rejected")
	})

	t.Run("row7_body_over_4kib_rejected_and_4kib_boundary_accepted", func(t *testing.T) {
		start := time.Now().Add(-time.Minute)
		// Whitespace padding keeps the report itself valid, so a 400 can only
		// come from the size bound (§14.4: body ≤ 4 KiB) — never from the
		// schema.
		padded := func(target int) []byte {
			base := outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), time.Now(), 0, false)
			require.GreaterOrEqual(t, target, len(base), "SETUP: padding target below the JSON size")
			return append(append([]byte{}, base...), bytes.Repeat([]byte(" "), target-len(base))...)
		}
		over := send("row7", padded(4<<10+1))
		require.Equal(t, http.StatusBadRequest, over.Code,
			"DS-OUT row 7 / FR-073: a 4 KiB + 1 byte body is rejected")
		at := send("row7", padded(4<<10))
		require.Equal(t, http.StatusNoContent, at.Code,
			"§14.4: exactly 4 KiB is inside the bound (body ≤ 4 KiB)")
	})

	t.Run("row8_eleventh_report_in_a_minute_is_rate_limited", func(t *testing.T) {
		start := time.Now().Add(-30 * time.Second)
		for i := 1; i <= 11; i++ {
			resp := sendAll("flood8", outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), time.Now(), 0, false))
			if i <= 10 {
				require.Equal(t, http.StatusNoContent, resp.Code,
					"DS-OUT row 8: the first ten reports within the window are accepted")
				continue
			}
			require.Equal(t, http.StatusTooManyRequests, resp.Code,
				"DS-OUT row 8 / S-83 / FR-073: the 11th report within 60 s is refused")
			require.NotEmpty(t, resp.Header().Get("Retry-After"),
				"§14.4: the 429 carries Retry-After")
		}
	})

	t.Run("row9_unauthenticated_rejected_without_logging", func(t *testing.T) {
		before := len(outageWarnLines(&buf))
		start := time.Now().Add(-time.Minute)
		resp := send("", outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), time.Now(), 0, false))
		require.Equal(t, http.StatusUnauthorized, resp.Code,
			"DS-OUT row 9 / FR-073: an unauthenticated report is refused")
		require.Len(t, outageWarnLines(&buf), before,
			"§14.4: a refused report logs no outage line")
	})

	t.Run("row10_unknown_field_rejected", func(t *testing.T) {
		start := time.Now().Add(-time.Minute)
		body := outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), time.Now(), 0, false)
		var fields map[string]any
		require.NoError(t, json.Unmarshal(body, &fields))
		fields["note"] = "user-typed text must never reach the log"
		extended, err := json.Marshal(fields)
		require.NoError(t, err)
		resp := send("row10", extended)
		require.Equal(t, http.StatusBadRequest, resp.Code,
			"DS-OUT row 10: additionalProperties false — an unknown field is rejected")
		require.Equal(t, "invalid_outage_report", errBodyCode(t, resp))
	})

	t.Run("row11_missing_report_id_rejected", func(t *testing.T) {
		start := time.Now().Add(-time.Minute)
		body, err := json.Marshal(map[string]any{
			"kind":               "server_unreachable",
			"started_at":         start.UTC().Format(time.RFC3339Nano),
			"last_confirmed_at":  start.Add(-time.Second).UTC().Format(time.RFC3339Nano),
			"ended_at":           time.Now().UTC().Format(time.RFC3339Nano),
			"reconnect_attempts": 0,
			"page_reloaded":      false,
		})
		require.NoError(t, err)
		resp := send("row11", body)
		require.Equal(t, http.StatusBadRequest, resp.Code,
			"DS-OUT row 11: report_id is required")
	})

	t.Run("row12_same_report_id_answered_204_logged_once", func(t *testing.T) {
		start := time.Now().Add(-50 * time.Second)
		// The browser re-sends its stored report unchanged (§14.4), so a
		// logged retry carries the same duration and is counted below.
		report := outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), start.Add(50*time.Second), 0, false)
		first := send("row12", report)
		require.Equal(t, http.StatusNoContent, first.Code, "DS-OUT row 12: the first report is accepted")
		second := send("row12", report)
		require.Equal(t, http.StatusNoContent, second.Code,
			"DS-OUT row 12 / S-112 / §7.3: 204 also for a repeated report_id")
		require.Len(t, outageWarnLinesWithObserved(&buf, 50_000), 1,
			"S-112: the retry is recognised; the log still has exactly one outage line")
	})

	// Row 13 — the stated duplicate bound (§14.4): the duplicate check
	// remembers the last 1,000 report ids for 24 h. Driven through a
	// rotation of identities (≤ 10 requests each) with a fresh source IP per
	// request, so neither per-user nor per-IP rate limiting can produce a
	// verdict here. The boundary is driven at 999 newer ids (still inside the
	// set — no second line) and 1,001 newer ids (evicted — logged again); the
	// exactly-1,000 point is deliberately skipped because the two spec
	// sentences phrasing the bound ("remembers the last 1,000 ids",
	// "after more than 1,000 newer ids") can be read differently there. The
	// 24 h expiry half of the bound needs a clock seam to drive in-process
	// and is a recorded gap.
	t.Run("row13_duplicate_bound_lru_eviction", func(t *testing.T) {
		lruSeq := 0
		// lruSend rotates identities at ten requests each, independently of
		// the other rows' counters.
		lruSend := func(body []byte) *httptest.ResponseRecorder {
			tokenID := outageTokenID(fmt.Sprintf("lru-u%d", lruSeq/10))
			lruSeq++
			return outagePost(t, h, cfg, outageRawToken(tokenID), freshIP(), body)
		}
		filler := func(reportID string, observedMS int64) []byte {
			start := time.Now().Add(-time.Duration(observedMS) * time.Millisecond)
			return outageBody(reportID, start, start.Add(-time.Second), time.Now(), 0, false)
		}
		driveFillers := func(count int) {
			for i := 0; i < count; i++ {
				resp := lruSend(filler(outageUUID(&idSeq), int64(1_000+i%40_000)))
				require.Equal(t, http.StatusNoContent, resp.Code,
					"row 13 premise: every filler report is accepted (a 429 here would be a rate-limit fault, not an LRU result)")
			}
		}

		// The duplicate key is (user, report_id) (§14.4): X1 and X2 and
		// their retries all come from one person, and each retry is the
		// stored report sent again unchanged.
		sendTracked := func(body []byte) *httptest.ResponseRecorder {
			return outagePost(t, h, cfg, outageRawToken(outageTokenID("lru-x")), freshIP(), body)
		}

		start := time.Now().Add(-77 * time.Second)
		x1 := outageBody(outageUUID(&idSeq), start, start.Add(-time.Second), start.Add(77*time.Second), 0, false)
		first := sendTracked(x1)
		require.Equal(t, http.StatusNoContent, first.Code, "row 13: X1 accepted")
		require.Len(t, outageWarnLinesWithObserved(&buf, 77_000), 1)

		driveFillers(999)
		repeat := sendTracked(x1)
		require.Equal(t, http.StatusNoContent, repeat.Code,
			"row 13: 204 also for the repeated id (§7.3)")
		require.Len(t, outageWarnLinesWithObserved(&buf, 77_000), 1,
			"§14.4: after 999 newer ids X1 is still inside the last-1,000 set — the repeat is suppressed, not logged again")

		start2 := time.Now().Add(-87 * time.Second)
		x2 := outageBody(outageUUID(&idSeq), start2, start2.Add(-time.Second), start2.Add(87*time.Second), 0, false)
		second := sendTracked(x2)
		require.Equal(t, http.StatusNoContent, second.Code, "row 13: X2 accepted")
		require.Len(t, outageWarnLinesWithObserved(&buf, 87_000), 1)

		driveFillers(1_001)
		repeat2 := sendTracked(x2)
		require.Equal(t, http.StatusNoContent, repeat2.Code)
		require.Len(t, outageWarnLinesWithObserved(&buf, 87_000), 2,
			"§14.4 / S-112: after more than 1,000 newer ids within 24 h the old id is evicted and a repeat is logged again — the stated duplicate bound")
	})
}
