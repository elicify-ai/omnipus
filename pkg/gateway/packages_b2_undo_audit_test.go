package gateway

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// b2WorkCounters are the counters of one removed_with_work row, as the spec
// (revision 7, PackageImportOperation.undo.removed_with_work) lists them. The
// audit entry of the undo run carries the same counts as the result row
// (B2-S-064: "the audit entry carries the same counts"; B2-S-140 likewise).
var b2WorkCounters = []string{"sessions_deleted", "sessions_kept_shared", "tasks_unassigned",
	"workspaces_updated", "delegation_lines_removed", "summaries_removed"}

// b2WorkContent lists the content strings the removal fixtures plant: the task's
// title and prompt, the upload and summary texts and the edited folder files. The
// audit entry carries "IDs, why and counts; no names of chats, no content"
// (DB2-35, Reporting), so none of them may appear in any field of it.
var b2WorkContent = []string{"B2 task", "B2 prompt", "an upload", "the agent's summary",
	"another agent's summary", "a person's notes", "an edited AGENT.md"}

// b2DecodeAuditWork decodes the removed_with_work field of an audit entry.
//
// The spec says the field carries IDs, why and counts (DB2-35, Reporting) but not
// how a map[string]string audit field encodes them; the pack pins the one
// encoding that holds them losslessly: a JSON array of objects with the keys of
// undo.removed_with_work (new_id, why and the six counters; disputes D23). It
// returns an error, never fails a test itself, so the instrument can be tested.
func b2DecodeAuditWork(value string) ([]map[string]any, error) {
	var rows []map[string]any
	if err := json.Unmarshal([]byte(value), &rows); err != nil {
		return nil, fmt.Errorf("the removed_with_work audit field is not a JSON array of objects (%w): %q", err, value)
	}
	for i, row := range rows {
		for _, key := range []string{"new_id", "why"} {
			if s, ok := row[key].(string); !ok || s == "" {
				return nil, fmt.Errorf("removed_with_work[%d] has no %s: %v", i, key, row)
			}
		}
		for _, key := range b2WorkCounters {
			if n, ok := row[key].(float64); !ok || n < 0 || n != math.Trunc(n) {
				return nil, fmt.Errorf("removed_with_work[%d].%s is not a count: %v", i, key, row)
			}
		}
	}
	return rows, nil
}

// b2CheckWorkAudit returns the first way the undo run's audit entries break the
// reporting rule (DB2-35, B2-S-064, B2-S-140), or nil. Exactly one entry carries
// removed_with_work, it is the package_import entry (kind "import" at the
// AuditWrite seam), it names the import and the outcome the record ended in, it
// lists the one removed agent with its why, and each of the six counters equals
// the counter of the result row (row, the undo.removed_with_work row).
func b2CheckWorkAudit(entries []b2AuditEntry, importID, id string, row map[string]any) error {
	var carrying []b2AuditEntry
	for _, e := range entries {
		if _, ok := e.fields["removed_with_work"]; ok {
			carrying = append(carrying, e)
		}
	}
	if len(carrying) != 1 {
		return fmt.Errorf("%d audit entries carry removed_with_work, want exactly one (one package_import entry per undo run): %v", len(carrying), entries)
	}
	entry := carrying[0]
	if entry.kind != "import" {
		return fmt.Errorf("removed_with_work is carried by an entry of kind %q, want \"import\" (the package_import event)", entry.kind)
	}
	if got := entry.fields["import_id"]; got != importID {
		return fmt.Errorf("the audit entry's import_id is %q, want %q", got, importID)
	}
	if got := entry.fields["outcome"]; got != "undone" {
		return fmt.Errorf("the audit entry's outcome is %q, want \"undone\" (the record ended undone)", got)
	}
	rows, err := b2DecodeAuditWork(entry.fields["removed_with_work"])
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return fmt.Errorf("the audit entry lists %d agents removed with their work, want exactly the one: %v", len(rows), rows)
	}
	got := rows[0]
	if got["new_id"] != id {
		return fmt.Errorf("the audit entry names agent %v, want %s", got["new_id"], id)
	}
	if got["why"] != row["why"] {
		return fmt.Errorf("the audit entry's why is %v, the result row's is %v", got["why"], row["why"])
	}
	for _, key := range b2WorkCounters {
		want, ok := row[key].(float64)
		if !ok {
			return fmt.Errorf("the result row carries no %s count: %v", key, row)
		}
		if got[key] != want {
			return fmt.Errorf("the audit entry's %s is %v, the result row's is %v (the entry carries the same counts)", key, got[key], want)
		}
	}
	for key, value := range entry.fields {
		for _, content := range b2WorkContent {
			if strings.Contains(value, content) {
				return fmt.Errorf("the audit field %s carries content %q (IDs, why and counts only)", key, content)
			}
		}
	}
	return nil
}

// b2RequireWorkAudit asserts the reporting rule for the one agent id removed
// with its work: row is its undo.removed_with_work row.
func b2RequireWorkAudit(t *testing.T, audit *[]b2AuditEntry, id string, row map[string]any) {
	t.Helper()
	require.NotNil(t, audit, "the run recorded its audit entries")
	require.NoError(t, b2CheckWorkAudit(*audit, b2ApplyID, id, row),
		"the package_import audit entry of the undo run carries removed_with_work: IDs, why and the same counts as the result")
}

// b2RequireWorkCounts asserts the counters the fixture fixes independently of
// the implementation (from what the fixture planted, and the numbers the spec
// states for the row); a counter not in want is not constrained here, but
// b2RequireWorkAudit still requires the audit entry to carry it unchanged.
func b2RequireWorkCounts(t *testing.T, row map[string]any, want map[string]int) {
	t.Helper()
	for key := range want {
		require.Contains(t, b2WorkCounters, key, "fixture: %s is not a removed_with_work counter", key)
	}
	for _, key := range b2WorkCounters {
		if n, ok := want[key]; ok {
			require.EqualValues(t, n, b2WorkCount(t, row, key), "removed_with_work.%s", key)
		}
	}
}

// b2WorkExpect is the independent expectation of a fixture: the four counters
// that count sessions, shared sessions, tasks and summaries are zero unless the
// fixture planted that work, and set overrides or adds counters. delegation_lines_removed
// and workspaces_updated are left to the caller: the spec does not say whether
// the import's own self-row and team entry are counted (disputes D9, D23).
func b2WorkExpect(set map[string]int) map[string]int {
	want := map[string]int{"sessions_deleted": 0, "sessions_kept_shared": 0, "tasks_unassigned": 0, "summaries_removed": 0}
	for key, n := range set {
		want[key] = n
	}
	return want
}

// TestPackagesB2WorkAuditInstrument proves the audit check can fail: each case
// breaks one clause of the reporting rule in an otherwise correct pair of audit
// entries and result row, and the check must name it. The control case passes.
// Instrument test: it exercises test code only and passes on the unchanged base.
func TestPackagesB2WorkAuditInstrument(t *testing.T) {
	const id = "11111111-1111-4111-8111-00000000000a"
	resultRow := func() map[string]any {
		row := map[string]any{"new_id": id, "name": "Agent 1", "why": "used"}
		for i, key := range b2WorkCounters {
			row[key] = float64(i) // six different counts, so a swapped counter is seen
		}
		return row
	}
	entriesFor := func(row map[string]any) []b2AuditEntry {
		auditRow := map[string]any{}
		for k, v := range row {
			if k != "name" {
				auditRow[k] = v
			}
		}
		raw, err := json.Marshal([]map[string]any{auditRow})
		require.NoError(t, err)
		return []b2AuditEntry{
			{kind: "upload", fields: map[string]string{"staging_id": "s"}},
			{kind: "import", fields: map[string]string{"import_id": b2ApplyID, "outcome": "undone", "removed_with_work": string(raw)}},
		}
	}
	// setAudit edits the single audit row in place.
	setAudit := func(entries []b2AuditEntry, edit func(map[string]any)) {
		var rows []map[string]any
		require.NoError(t, json.Unmarshal([]byte(entries[1].fields["removed_with_work"]), &rows))
		edit(rows[0])
		raw, err := json.Marshal(rows)
		require.NoError(t, err)
		entries[1].fields["removed_with_work"] = string(raw)
	}
	cases := []struct {
		name   string
		mutate func(entries []b2AuditEntry, row map[string]any) []b2AuditEntry
		want   string // substring of the error; "" means the check passes
	}{
		{"control: a correct entry passes", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry { return e }, ""},
		{"another event kind carries the field", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			e[1].kind = "recovery"
			return e
		}, `kind "recovery"`},
		{"no entry carries the field", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry { return e[:1] }, "0 audit entries"},
		{"two entries carry the field", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry { return append(e, e[1]) }, "2 audit entries"},
		{"wrong import id", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			e[1].fields["import_id"] = "another"
			return e
		}, "import_id"},
		{"outcome is not undone", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			e[1].fields["outcome"] = "needs_attention"
			return e
		}, "outcome"},
		{"the field is not JSON", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			e[1].fields["removed_with_work"] = id + " used"
			return e
		}, "not a JSON array"},
		{"a counter is missing from the audit row", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			setAudit(e, func(r map[string]any) { delete(r, "summaries_removed") })
			return e
		}, "summaries_removed is not a count"},
		{"a counter differs from the result row", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			setAudit(e, func(r map[string]any) { r["sessions_deleted"] = float64(9) })
			return e
		}, "sessions_deleted"},
		{"two counters are swapped", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			setAudit(e, func(r map[string]any) {
				r["tasks_unassigned"], r["sessions_kept_shared"] = r["sessions_kept_shared"], r["tasks_unassigned"]
			})
			return e
		}, "sessions_kept_shared"},
		{"the result row lacks a counter", func(e []b2AuditEntry, row map[string]any) []b2AuditEntry {
			delete(row, "workspaces_updated")
			return e
		}, "no workspaces_updated count"},
		{"the audit names another agent", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			setAudit(e, func(r map[string]any) { r["new_id"] = "another" })
			return e
		}, "names agent another"},
		{"the audit's why differs", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			setAudit(e, func(r map[string]any) { r["why"] = "changed" })
			return e
		}, "why"},
		{"the audit lists a second agent", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			var rows []map[string]any
			require.NoError(t, json.Unmarshal([]byte(e[1].fields["removed_with_work"]), &rows))
			raw, err := json.Marshal(append(rows, rows[0]))
			require.NoError(t, err)
			e[1].fields["removed_with_work"] = string(raw)
			return e
		}, "lists 2 agents"},
		{"the entry carries content", func(e []b2AuditEntry, _ map[string]any) []b2AuditEntry {
			e[1].fields["note"] = "removed a task named B2 task"
			return e
		}, "carries content"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := resultRow()
			entries := tc.mutate(entriesFor(row), row)
			err := b2CheckWorkAudit(entries, b2ApplyID, id, row)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err, "the check must fail for: %s", tc.name)
			require.Contains(t, err.Error(), tc.want)
		})
	}
}
