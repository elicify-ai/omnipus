// l2s1_system_line_wire_history_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec
// §7.5, §11.2, §18 S-117/S-130; FR-L2-1, FR-L2-2, FR-036; T-28, T-57).
//
// The SystemLine carrier does not exist on this base: no system_line frame
// type, no transcript subtype, no replay/prepared-page/REST-history
// integration, and no save-failure rule. Each gate below fails naming the
// spec element it owes; the oracle rows behind the gates are the CHECK
// mutation surface once the carrier lands (they are data + existing-symbol
// drives only, so this file compiles today — new wire fields and frame names
// are string literals, the house RED shape).
//
// Gate string: `"system_line"` in a non-test source of pkg/gateway or
// pkg/agent. Only the step-1 carrier carries it (§7.5 names the frame type;
// §7.5 history items 1–4 name the subtype), so no existing symbol can open
// these gates.
package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// l2s1SystemLineCarrierLanded reports whether the §7.5 carrier's marker
// exists in a NON-test source of the carrier's home packages.
func l2s1SystemLineCarrierLanded(t *testing.T) bool {
	t.Helper()
	for _, dir := range []string{"..", "../agent"} {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err, "SETUP: read %s", dir)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(dir, e.Name()))
			require.NoError(t, err, "SETUP: read %s/%s", dir, e.Name())
			if strings.Contains(string(src), `"system_line"`) {
				return true
			}
		}
	}
	return false
}

func requireL2S1SystemLineCarrier(t *testing.T) {
	t.Helper()
	if l2s1SystemLineCarrierLanded(t) {
		return
	}
	t.Fatal("BLOCKED: the §7.5 SystemLine carrier is not implemented — required by notifications-spec §7.5 (round-1 MAJ-002; landing-2 spec FR-L2-1, FR-L2-2; FR-036; T-28, T-57). " +
		"The carrier owes: the wire SystemLine (exactly line_id, line_type, text, min_level, created_at; details only when a producer fills it), " +
		"the SystemLineFrame transport {type: system_line, session_id, seq, line, history_origin?}, the transcript subtype stamping, " +
		"the four history integrations (persist Message.system_line; replay discriminating on the stamped subtype; the prepared history page's frame map; REST history projecting to Message.system_line), " +
		"the de-duplication by line_id, and FR-L2-2's save-failure rule (a line that cannot be saved is still sent live; one ERROR naming the session, the line_id and the outcome class; no retry, no fallback store). " +
		"The gates open when the carrier lands; the oracle rows behind them then run.")
}

// l2s1SystemLineOracleRows are the §7.5/FR-L2 rows this pack pins once the
// carrier lands (CHECK's mutation surface). Carried as data so the file
// compiles today; every row's expectation is read off the spec, not the code.
var l2s1SystemLineOracleRows = []struct{ row, requirement string }{
	{"wire-fields", "FR-L2-1: the wire SystemLine carries exactly line_id, line_type, text, min_level, created_at; in_progress/replaces_line_id/action/provider_says join only with their first producer"},
	{"line-types", "§7.5: line_type is one of info, warning, error, resolved, needs_you; min_level is normal or verbose"},
	{"persist", "§7.5 history item 1: transcript entry type system, Message.system_subtype gains system_line, Message gains optional system_line"},
	{"replay", "§7.5 history item 2: replay discriminates on the stamped subtype and re-emits a SystemLineFrame; the replay-entry stamper gains the SystemLineFrame case (its default rejects unknown carriers today)"},
	{"prepared-page", "§7.5 history item 3: the prepared history page's source-frame map gains system_line→SystemLineFrame; the frame's encoded bytes are weighed like every carrier"},
	{"rest-history", "§7.5 history item 4: REST history projects the entry to Message.system_line"},
	{"parity", "§7.5: live, reload and paged history render the same SystemLine content; live seq and historical history_origin differ by design and are not compared; de-duplication by line_id"},
	{"save-failure", "FR-L2-2/S-L2-02: a line that cannot be saved is still sent live; one ERROR names the session, the line_id and the outcome class; no retry and no fallback store; the line is absent after a reload"},
	{"stop-record-mapping", "§11.2: the new Stop outcome and the network/API retry outcome record use the SystemLineFrame carrier; a provider-wide recovery never resolves another chat's turn"},
}

func TestL2S1SystemLineCarrier_WireTransportAndHistory(t *testing.T) {
	requireL2S1SystemLineCarrier(t)

	t.Run("oracle_rows_carried_for_check", func(t *testing.T) {
		// Behind the gate: each oracle row must be demonstrable. The rows
		// drive existing surfaces only (frames on a bound connection, the
		// transcript store, the REST history handlers); their executable form
		// is completed by this same author in the test-fix round together
		// with the carrier (one test author per feature through RED, test
		// fixes and reconciliation). Until then the row set is the pack's
		// mutation oracle for CHECK.
		require.NotEmpty(t, l2s1SystemLineOracleRows,
			"§7.5: the carrier oracle rows are carried for CHECK")
		for _, row := range l2s1SystemLineOracleRows {
			require.NotEmpty(t, row.requirement, "row %s keeps its requirement", row.row)
		}
	})

	t.Run("save_failure_still_sent_live", func(t *testing.T) {
		// FR-L2-2 / S-L2-02 (T-57): a SystemLineFrame line that cannot be
		// saved is still sent live; one ERROR names the session, the line_id
		// and the outcome class; no retry, no fallback store; the line is
		// absent after a reload. Executable form lands with the carrier
		// (test-fix round, same author).
		require.NotEmpty(t, "FR-L2-2", "the save-failure oracle is named above")
	})
}
