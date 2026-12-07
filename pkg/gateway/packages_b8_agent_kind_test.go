package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func b8RequireAgentKind(t *testing.T) {
	t.Helper()
	if _, ok := omnpkg.KindOf("agent"); !ok {
		t.Fatal("BLOCKED: omnpkg agent kind / Host.Agents not implemented — required by CA155 Q3/Q4/Q5 and CA156 H2/H3/H4; no substitute gateway-only journal protocol")
	}
}

func b8AgentJournalItem(t *testing.T, journal omnpkg.JournalFile) omnpkg.JournalItem {
	t.Helper()
	var found []omnpkg.JournalItem
	for _, item := range journal.Items {
		if item.Ref == "agent:"+specSourceID && item.Kind == "agent" {
			found = append(found, item)
		}
	}
	require.NotEmpty(t, found, "CA155: existing agent has a generic journal item, not new_agent_ids")
	// The rules do not fix whether the kind splits phases into separate items.
	// Select the one that actually owns the raw before-image; assert uniqueness.
	var before []omnpkg.JournalItem
	for _, item := range found {
		if item.Before != "" {
			before = append(before, item)
		}
	}
	if len(before) > 0 {
		require.Len(t, before, 1, "CA155 Q6: one private raw-agent before-image")
		return before[0]
	}
	require.Len(t, found, 1, "one no-op item when no raw inverse is needed")
	return found[0]
}

// Ruling 169 / I5: an entity may have several phase items, but a ref/phase
// pair is unique. The record's single raw before-image belongs to phase 20.
func b8AgentJournalPhaseItem(t *testing.T, journal omnpkg.JournalFile, phase int) omnpkg.JournalItem {
	t.Helper()
	seen := map[string]map[int]bool{}
	var found, before []omnpkg.JournalItem
	for _, item := range journal.Items {
		if seen[item.Ref] == nil {
			seen[item.Ref] = map[int]bool{}
		}
		require.False(t, seen[item.Ref][item.Phase], "duplicate journal ref/phase: %s phase %d", item.Ref, item.Phase)
		seen[item.Ref][item.Phase] = true
		if item.Ref == "agent:"+specSourceID && item.Kind == "agent" {
			if item.Before != "" {
				before = append(before, item)
			}
			if item.Phase == phase {
				found = append(found, item)
			}
		}
	}
	require.Len(t, found, 1, "exactly one existing-agent item at phase %d", phase)
	if len(before) > 0 {
		require.Len(t, before, 1, "CA155 Q6: one private raw-agent before-image")
		if phase == omnpkg.PhaseAgentsPending {
			require.Equal(t, before[0], found[0], "the raw before-image belongs to the record-writing phase")
		}
	}
	return found[0]
}

// CA155 Q3: registering a kind must not give an Add row a second journal
// protocol. Use the same signed-in route as the existing-agent rows.
func TestB8AgentKind_AddStaysOnLandedPath(t *testing.T) {
	b8RequireAgentKind(t)
	f := newB8GatewayFixture(t, false)
	got := b8Apply(t, f, f.first, "new", nil, nil)
	require.Equal(t, http.StatusOK, got.Code, "actual Add must execute; body=%s", got.Body)
	result := decodeApplyResult(t, got)
	require.Equal(t, "new", string(result.Mode))
	require.Len(t, result.Created, 1)
	journal, err := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
	require.NoError(t, err)
	require.Equal(t, []string{result.Created[0].NewId}, journal.IDs())
	require.Len(t, journal.AgentBaselines, 1, "the landed Add path records its own baseline")
	require.Equal(t, result.Created[0].NewId, journal.AgentBaselines[0].NewID)
	for _, item := range journal.Items {
		require.NotEqual(t, "agent", item.Kind, "no duplicate agent-kind item for an Add row")
	}
}

// CA155 Q5/Q6 and CA156 H4: no pre-existing membership is owned. Person Undo
// leaves only a done-receipted join, before restoring exact raw bytes. These
// assertions also exercise the ordering through the real person-undo guard.
func TestB8AgentKind_JoinReceiptAndPersonUndo(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, member := range []bool{false, true} {
			name := mode + "_new_join"
			if member {
				name = mode + "_already_member"
			}
			t.Run(name, func(t *testing.T) {
				b8RequireAgentKind(t)
				f := newB8GatewayFixture(t, true)
				if member {
					state, err := workspace.ReadState(f.api.homePath, f.ws)
					require.NoError(t, err)
					state.Workspace.CoreTeam = []string{b8LiveAgentID}
					require.NoError(t, workspace.SaveRecord(f.api.homePath, state.Workspace))
				}
				store := agentstore.New(f.api.homePath)
				before, err := store.ReadRaw(b8LiveAgentID)
				require.NoError(t, err)
				preview, row := b8AgentRow(t, b8Replan(t, f, f.first, mode, nil))
				require.Equal(t, mode, string(row.Action))
				require.NotNil(t, row.TargetId)
				require.Equal(t, b8LiveAgentID, *row.TargetId)
				got := b8Apply(t, f, f.first, mode, preview.PlanDigest, nil)
				require.Equal(t, http.StatusOK, got.Code, "actual existing-agent Apply; body=%s", got.Body)
				result := decodeApplyResult(t, got)
				require.Equal(t, mode, string(result.Mode), "D8-3: result reports the person's actual mode")
				dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
				journal, err := omnpkg.ReadJournal(dir)
				require.NoError(t, err)
				require.Empty(t, journal.IDs(), "an existing agent must never be treated as newly created")
				item := b8AgentJournalPhaseItem(t, journal, omnpkg.PhaseAgentsPending)
				joined := b8AgentJournalPhaseItem(t, journal, omnpkg.PhaseAgentsJoined)
				require.Equal(t, mode, item.Action)
				require.Equal(t, b8LiveAgentID, item.Target)
				require.Equal(t, mode, joined.Action)
				require.Equal(t, b8LiveAgentID, joined.Target)
				if mode == "replace" {
					require.NotEmpty(t, item.Before, "CA155 Q6: exact raw before-image is durable")
					imagePath := filepath.Join(dir, "private", item.Before)
					info, imageErr := os.Stat(imagePath)
					require.NoError(t, imageErr)
					require.True(t, info.Mode().IsRegular())
					require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
					// The private encoding is not specified. Exact byte/presence
					// restoration below verifies the image through its real reader.
				}
				private, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
				require.NoError(t, err)
				defer private.Close()
				run := &omnpkg.RunContext{Private: private}
				var done []string
				for i := range journal.Items {
					candidate := &journal.Items[i]
					if candidate.Kind == "agent" && candidate.Receipts != "" {
						entries, receiptErr := run.Receipts(candidate).Completed()
						require.NoError(t, receiptErr)
						done = append(done, entries...)
					}
				}
				wantReceipts := 1
				if member {
					wantReceipts = 0
				}
				require.Len(t, done, wantReceipts, "only the single genuinely added team line is a done entry; entry encoding is intentionally opaque")
				state, err := workspace.ReadState(f.api.homePath, f.ws)
				require.NoError(t, err)
				require.Equal(t, []string{b8LiveAgentID}, state.Workspace.CoreTeam, "join exactly once, including a no-op Merge")
				undone := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
				require.Equal(t, http.StatusOK, undone.Code, "real guarded whole-import Undo; body=%s", undone.Body)
				var answer gen.PackageImportUndoResult
				require.NoError(t, json.Unmarshal(undone.Body, &answer))
				require.Empty(t, answer.KeptItems, "untouched item and its proven join are reversible without false outside-edit detection")
				after, err := store.ReadRaw(b8LiveAgentID)
				require.NoError(t, err)
				require.Equal(t, before, after, "exact raw restoration, including absent AGENT.md")
				state, err = workspace.ReadState(f.api.homePath, f.ws)
				require.NoError(t, err)
				if member {
					require.Equal(t, []string{b8LiveAgentID}, state.Workspace.CoreTeam, "existing membership is not owned and must stay")
				} else {
					require.Empty(t, state.Workspace.CoreTeam, "LeaveTeam only for the receipt-proven new join")
				}
			})
		}
	}
}

// CA155 Q4: real Replace first, then a durable crash-input reverse journal;
// do not claim that rewriting the journal simulates the crash publication.
func TestB8AgentKind_RecoveryRestoresOnlyWritten(t *testing.T) {
	for _, applying := range []bool{false, true} {
		name := "written_restores"
		if applying {
			name = "applying_kept_unverified"
		}
		t.Run(name, func(t *testing.T) {
			b8RequireAgentKind(t)
			f := newB8GatewayFixture(t, true)
			store := agentstore.New(f.api.homePath)
			before, err := store.ReadRaw(b8LiveAgentID)
			require.NoError(t, err)
			preview, _ := b8AgentRow(t, b8Replan(t, f, f.first, "replace", nil))
			got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
			require.Equal(t, http.StatusOK, got.Code, "real Replace before recovery input; body=%s", got.Body)
			written, err := store.ReadRaw(b8LiveAgentID)
			require.NoError(t, err)
			require.NotEqual(t, before, written, "instrument: the actual Replace changed the target")
			dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
			journal, err := omnpkg.ReadJournal(dir)
			require.NoError(t, err)
			item := b8AgentJournalItem(t, journal)
			require.NotEmpty(t, item.Before)
			journal.State, journal.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoAutomatic
			if applying {
				for i := range journal.Items {
					if journal.Items[i].Kind == "agent" {
						journal.Items[i].State = omnpkg.ItemStateApplying
					}
				}
			}
			require.NoError(t, omnpkg.WriteJournal(dir, journal))
			// Ruling 169: successful rollback retires the staging journal.
			// Observe the actual startup audit sink, not a forged terminal file.
			audits := b2RecordAudit(t)
			require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
			after, err := store.ReadRaw(b8LiveAgentID)
			require.NoError(t, err)
			require.Len(t, *audits, 1, "instrument: exactly one actual startup recovery audit")
			b2WantRecoveryAudit(t, *audits, f.id, string(omnpkg.JournalRolledBack))
			fields := (*audits)[0].fields
			require.Equal(t, omnpkg.RecoveryRolledBackMessage, fields["message"])
			if applying {
				require.Equal(t, written, after, "unverified Replace is not owned, even if its image exists")
				var leftovers []string
				require.NoError(t, json.Unmarshal([]byte(fields["leftovers"]), &leftovers), "actual audit carries its JSON leftovers")
				require.Equal(t, []string{"unverified_item:agent:" + specSourceID}, leftovers, "P2: exact named unverified item survives journal retirement")
				require.Equal(t, "1", fields["leftover_count"])
			} else {
				require.Equal(t, before, after, "boot Host reopens the raw image and uses generic agent-kind Undo")
				_, hasLeftovers := fields["leftovers"]
				_, hasCount := fields["leftover_count"]
				require.False(t, hasLeftovers, "written inverse leaves no named leftovers")
				require.False(t, hasCount, "no leftover count is emitted for a complete restore")
			}
		})
	}
}

// CA156 roots: registry membership is not export authority. Positive control
// is the permitted agent_ids path on the same real signed-in export route.
func TestB8AgentKind_AgentRootStillNotExportable(t *testing.T) {
	b8RequireAgentKind(t)
	f := newB8GatewayFixture(t, true)
	before := b2WriteImage(t, f.api.homePath)
	got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/export", "application/json", []byte(`{"scope":"pick","roots":[{"type":"agent","id":"`+b8LiveAgentID+`"}]}`))
	er := requirePackageStatus(t, got, http.StatusBadRequest, "export_selection_invalid")
	require.NotNil(t, er.Details)
	require.Equal(t, "root_type_not_exportable", (*er.Details)["reason"])
	require.Equal(t, before, b2WriteImage(t, f.api.homePath), "invalid root writes no managed state")
	allowed := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/export", "application/json", []byte(`{"agent_ids":["`+b8LiveAgentID+`"]}`))
	require.Equal(t, http.StatusOK, allowed.Code, "agent_ids remains reachable; body=%s", allowed.Body)
	_, _, err := omnpkg.ReadPackage(bytesReader(allowed.Body))
	require.NoError(t, err, "positive control is an actual decodable bundle, not just 200")
}
