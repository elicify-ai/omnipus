package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// B8T-30 / D8-18 / K5. Only committing can establish forward completion
// from Present; a recorded reverse intent always wins. The supplied journals
// are durable crash INPUT, not evidence that a fabricated Apply ran.
func TestB8Present_RecoveryCompletionBoundary(t *testing.T) {
	cases := []struct {
		name                      string
		journal                   omnpkg.JournalState
		action, state, body, want string
	}{
		{"before_committing", omnpkg.JournalStarted, "replace", omnpkg.ItemStateWritten, "imported", "before"},
		{"committing_complete", omnpkg.JournalCommitting, "replace", omnpkg.ItemStateWritten, "imported", "imported"},
		{"committed_tolerance", omnpkg.JournalCommitted, "replace", omnpkg.ItemStateWritten, "imported", "imported"},
		{"reverse_incomplete", omnpkg.JournalRollbackIncomplete, "replace", omnpkg.ItemStateWritten, "imported", "before"},
		{"committing_false_present", omnpkg.JournalCommitting, "replace", omnpkg.ItemStateWritten, "outside later write", "before"},
		{"committing_without_final_marker", omnpkg.JournalCommitting, "merge", omnpkg.ItemStateApplying, "imported", "imported"},
		{"unchanged_merge_after_edit", omnpkg.JournalCommitting, "merge", omnpkg.ItemStateUnchanged, "outside later write", "outside later write"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			dir, j := b8SeedProbeJournal(t, api, tc.journal, "", 0)
			for i := range j.Items {
				j.Items[i].Action, j.Items[i].State = tc.action, tc.state
				require.NoError(t, os.WriteFile(b8ProbePath(api.homePath, j.Items[i].Target), []byte(tc.body), 0o600))
			}
			require.NoError(t, omnpkg.WriteJournal(dir, j))
			// Prove the observer can see a call and rejects mismatched content,
			// on a different synthetic target so recovery cannot inherit a call.
			control := j.Items[0]
			control.Target, control.Action, control.State = "control", "replace", omnpkg.ItemStateWritten
			require.NoError(t, os.WriteFile(b8ProbePath(api.homePath, "control"), []byte("not imported"), 0o600))
			present, err := newB8ProbeKind().Present(packageCtx(t), api.newPackageHost("alice", nil), control)
			require.NoError(t, err)
			require.False(t, present, "instrument detects a false Present")
			require.Equal(t, "replace", string(fileBytes(t, filepath.Join(api.homePath, "b8-probe", "present-control"))))
			var audits *[]b2AuditEntry
			if tc.name == "committing_without_final_marker" {
				audits = b2RecordAudit(t)
			}
			require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))
			for _, it := range j.Items {
				assert.Equal(t, tc.want, string(fileBytes(t, b8ProbePath(api.homePath, it.Target))), "K5 outcome for %s", it.Ref)
				if tc.journal == omnpkg.JournalCommitting && tc.state != omnpkg.ItemStateApplying {
					assert.FileExists(t, filepath.Join(api.homePath, "b8-probe", "present-"+it.Target), "forward completion must consult the registered kind, not only its journal state")
				}
			}
			if audits != nil {
				// Ruling 169 / P2 / K5: undo the incomplete import, but never
				// restore an unprovable applying in-place Merge. Name each one.
				require.Len(t, *audits, 1, "instrument: exactly one actual startup recovery audit")
				b2WantRecoveryAudit(t, *audits, j.StagingID, string(omnpkg.JournalRolledBack))
				fields := (*audits)[0].fields
				require.Equal(t, omnpkg.RecoveryRolledBackMessage, fields["message"])
				wantLeftovers := make([]string, 0, len(j.Items))
				for _, it := range j.Items {
					wantLeftovers = append(wantLeftovers, "unverified_item:"+it.Ref)
					require.Empty(t, b8ProbeObservations(t, api.homePath, it.Target), "P2: no inverse call for markerless %s", it.Ref)
				}
				var leftovers []string
				require.NoError(t, json.Unmarshal([]byte(fields["leftovers"]), &leftovers), "actual audit carries its JSON leftovers")
				require.Equal(t, wantLeftovers, leftovers, "every kept markerless item reported by exact ref and input order")
				require.Equal(t, "3", fields["leftover_count"], "three markerless fixture items, not a truncated or invented list")
			}
		})
	}
}
