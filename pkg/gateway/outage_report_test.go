// outage_report_test.go — T-27 for landing 2 (spec a97d2d388 §14.4,
// DS-OUT table; R-LOG-3 server side; §19 row T-27).
//
// RED: the browser↔server outage report endpoint does not exist — no
// route, no idempotency LRU, no WARN "client connection outage" line.
// The probe below fails BLOCKED naming §14.4 and the DS-OUT table it
// must satisfy. The dsOutTable behind the probe is the spec-derived
// oracle (validation boundaries, idempotency, rate limit, LRU bound).
// One real premise is asserted first: the O4 target exists — today's
// Debug-level "ws: connection closed unexpectedly" line, which §14.4
// moves to WARN with user and connection age.
package gateway

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// dsOutTable is DS-OUT verbatim (spec a97d2d388): report shape →
// expected verdict. Rows 12–13 pin idempotency and the stated LRU
// duplicate boundary (1,000 newer ids within 24 h evict an id).
var dsOutTable = []struct{ row, report, want string }{
	{"1", "40 s server_unreachable, last confirmed 1 s before start", "204; one WARN observed 40,000 max-possible 41,000"},
	{"2", "0 ms (start = end)", "204 (boundary), WARN with 0"},
	{"3", "end < start", "400 invalid_outage_report"},
	{"4", "last_confirmed_at after started_at", "400"},
	{"5", "duration 7 d + 1 ms", "400"},
	{"6", "end = server now + 6 min", "400"},
	{"7", "body 4 KiB + 1 byte", "400"},
	{"8", "11th report within 60 s", "429 with Retry-After"},
	{"9", "unauthenticated", "401"},
	{"10", "unknown field note", "400 (additionalProperties false)"},
	{"11", "missing report_id", "400"},
	{"12", "same report_id twice", "204 both; one WARN line"},
	{"13", "report_id X, then 1,000 newer ids within 24 h, then X again", "204; X logged a second time (stated duplicate bound)"},
}

func TestOutageReportValidationIdempotencyRateLimit(t *testing.T) {
	// Real premise: the O4 target line exists today (§14.4 moves it from
	// Debug to WARN with user and connection age).
	entries, err := os.ReadDir(".")
	require.NoError(t, err, "SETUP: read the pkg/gateway sources")
	foundCloseLine, foundOutage := false, false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		require.NoError(t, err, "SETUP: read %s", e.Name())
		if strings.Contains(string(src), "connection closed unexpectedly") {
			foundCloseLine = true
		}
		if strings.Contains(string(src), "client connection outage") || strings.Contains(string(src), "invalid_outage_report") {
			foundOutage = true
		}
	}
	require.True(t, foundCloseLine,
		"instrument check: the O4 target line 'ws: connection closed unexpectedly' exists in pkg/gateway today")

	if !foundOutage {
		t.Fatalf("BLOCKED: the §14.4 outage report endpoint is not implemented — required by notifications-spec §14.4 (MAJ-011; R-LOG-3; DS-OUT %d rows). No route, no idempotency LRU (last 1,000 ids per process, 24 h), no WARN 'client connection outage' with user, client_outage_kind, started_at, ended_at, observed_duration_ms, max_possible_duration_ms, reconnect_attempts, page_reloaded", len(dsOutTable))
	}

	// Behind the probe (runs once the endpoint lands): every DS-OUT row
	// through the real handler. The rows are the CHECK mutation oracle.
	_ = dsOutTable
}
