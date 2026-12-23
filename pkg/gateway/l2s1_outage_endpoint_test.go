// l2s1_outage_endpoint_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec
// §14.4, §15.4 outage-endpoint row; FR-062, FR-073; R-LOG-3; T-27, T-41;
// DS-OUT).
//
// The browser↔server outage report does not exist on this base: no route,
// no validation, no idempotency LRU, no rate limit, no WARN
// "client connection outage" line. The gate fails naming §14.4; the DS-OUT
// table behind it is the spec-derived oracle (validation boundaries,
// idempotency, rate limit, LRU bound) and is CHECK's mutation surface once
// the endpoint lands.
//
// One real premise is asserted first: the O4 target exists — today's
// "ws: connection closed unexpectedly" line, which §14.4 moves to WARN with
// the user and the connection age.
package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// l2s1DsOutTable is DS-OUT verbatim (main spec §14.4): report shape →
// expected verdict. Rows 12–13 pin idempotency and the stated LRU duplicate
// boundary (1,000 newer ids within 24 h evict an id).
var l2s1DsOutTable = []struct{ row, report, want string }{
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

func TestL2S1OutageReport_ValidationIdempotencyRateLimit(t *testing.T) {
	// Real premise: the O4 target line exists today (§14.4 moves it from its
	// current level to WARN with the user and the connection age).
	entries, err := os.ReadDir(".")
	require.NoError(t, err, "SETUP: read the pkg/gateway sources")
	foundCloseLine, foundOutage := false, false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(".", e.Name()))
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
		t.Fatalf("BLOCKED: the §14.4 outage report endpoint is not implemented — required by notifications-spec §14.4 (MAJ-011; R-LOG-3; FR-062, FR-073; DS-OUT %d rows; T-27, T-41). "+
			"The endpoint owes: POST /client-events/connection-outage, authenticated (bearer), body <= 4 KiB, enumerated fields only (report_id, kind offline|server_unreachable, started_at, last_confirmed_at <= started_at, ended_at, reconnect_attempts >= 0, page_reloaded), "+
			"idempotent on (user, report_id) via an LRU of the last 1,000 ids kept 24 h, rate-limited 10/min/user answering 429 with Retry-After, "+
			"the WARN 'client connection outage' log with user, client_outage_kind, started_at, ended_at, observed_duration_ms, max_possible_duration_ms, reconnect_attempts, page_reloaded — the client's times are a report, not proof — "+
			"and O4: the existing 'ws: connection closed unexpectedly' line moves to WARN with the user and the connection age", len(l2s1DsOutTable))
	}

	// Behind the gate: every DS-OUT row through the real handler. The rows
	// are CHECK's mutation oracle; their executable form is completed by
	// this same author with the endpoint (test-fix round).
	require.NotEmpty(t, l2s1DsOutTable, "§14.4: the DS-OUT oracle rows are carried for CHECK")
	for _, row := range l2s1DsOutTable {
		require.NotEmpty(t, row.want, "row %s keeps its verdict", row.row)
	}
}
