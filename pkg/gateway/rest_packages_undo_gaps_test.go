package gateway

// #1094 gap rows c/f/g and CA's extra h, from the lead's 9 Dec 2026
// authoring brief. Oracles: FR-044, PackageImportUndoResult (CA225/226/229),
// PackageItemRow.workspace_id and the explicit wording in that brief.
// Real upload/undo/recovery, stores and live HTTP views; only the external
// reload outcome is faulted. Serial: existing reload seams are global.
// The author's real-code run is smoke only. RED, mutation-kill proof and
// authoritative GREEN remain OPEN for a separate CHECK in a scratch clone.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPackageUndoGaps(t *testing.T) {
	t.Run("unfinished_import_found_on_skill_only_upload", testUndoGapsUnfinishedUpload)
	t.Run("recovery_pass2_reloads_when_only_agent_records_were_written", testUndoGapsRecoveryRecords)
	t.Run("reload_failed_text_depends_on_the_case", testUndoGapsReloadText)
	t.Run("replace_then_undo_result_has_no_workspace_id", testUndoGapsRestoredWorkspace)
}

func testUndoGapsUnfinishedUpload(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	const earlier = "stg-undo-gaps-unfinished"
	writeStagingJournal(t, f.api.homePath, earlier, specSourceID, f.ws, omnpkg.JournalRollbackIncomplete)
	before := b8ChainCatalogIDs(t, f.api.homePath)

	// Agent-bearing upload is the route control. Both uploads must carry the
	// same earlier-import warning; neither applies the previewed package.
	control := b8UploadBundle(t, f, skillOnlyPackage(t, true))
	require.Len(t, control.WillAdd, 1, "instrument: control has one agent")
	require.Equal(t, specSourceID, control.WillAdd[0].SourceId)
	preview := b8UploadBundle(t, f, skillOnlyPackage(t, false))
	skillOnlyRequirePreview(t, preview)
	require.NotEqual(t, earlier, preview.StagingId, "the warning concerns an earlier import, not this upload")

	for _, tc := range []struct {
		name    string
		preview gen.PackageImportPreview
	}{{"agent-bearing control", control}, {"skill-only subject", preview}} {
		matches := 0
		for _, warning := range tc.preview.Warnings {
			if warning.Code != "unfinished_import_found" {
				continue
			}
			matches++
			require.NotNil(t, warning.Items, "FR-044: %s names the earlier agent and staging", tc.name)
			require.ElementsMatch(t, []string{specSourceID, earlier}, *warning.Items, "FR-044: %s identifies exactly the unfinished import", tc.name)
		}
		require.Equal(t, 1, matches, "FR-044: %s must include exactly one unfinished_import_found warning", tc.name)
	}
	journal, err := omnpkg.ReadJournal(filepath.Join(f.api.homePath, "backups", ".staging", earlier))
	require.NoError(t, err, "upload does not discard an unfinished earlier import")
	require.Equal(t, omnpkg.JournalRollbackIncomplete, journal.State)
	require.NoDirExists(t, filepath.Join(f.api.homePath, "skills", skillOnlySourceID), "upload is still only a preview")
	require.ElementsMatch(t, before, b8ChainCatalogIDs(t, f.api.homePath), "neither preview creates or removes an agent")
}

func testUndoGapsRecoveryRecords(t *testing.T) {
	undoObligationsLogs(t)
	f := newB8GatewayFixture(t, false)
	id := undoLiveViewImport(t, f, "new")
	undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})
	before := b8ChainCatalogIDs(t, f.api.homePath)
	// Reinstall only the dispatcher/counter, without refreshing the roster.
	// The actual import already loaded the skill on both live GET surfaces.
	reloads := undoRaceReload(t, f.api)
	require.Zero(t, *reloads, "instrument: setting the counter did not reload")
	undoObligationsIntent(t, f)
	dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
	journal, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalRollingBack, journal.State, "instrument: real durable Undo intent precedes recovery")
	require.Equal(t, omnpkg.UndoPerson, journal.UndoPolicy)
	const soul = "The person changed these instructions after durable Undo intent.\n"
	require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "agents", id, "SOUL.md"), []byte(soul), 0o600))

	f.api.recoverImportsBeforeListener(packageCtx(t))
	details := undoObligationsRecoveryAudit(t, f)
	require.Equal(t, []any{"changed_during_undo:agent:" + specSourceID}, details["leftovers"], "CA226: only the edited agent is kept; skill grant cleanup completes")
	require.Equal(t, float64(1), details["leftover_count"])
	require.ElementsMatch(t, before, b8ChainCatalogIDs(t, f.api.homePath), "instrument: recovery removed no agent")
	assert.Equal(t, 1, *reloads, "CA229 / mutant F: pass 2 reloads once even when it only wrote agent records")
	// Durable state is checked before either live GET; no manual reload here.
	undoLiveViewFinal(t, f, id, []string{}, soul, "")
	require.NoDirExists(t, dir, "J3: the settled recovery retires its staging")
}

func testUndoGapsReloadText(t *testing.T) {
	// Literal comes from the brief, not observed output. Also pin the named
	// production constant so changing both a branch and its text cannot hide it.
	const refreshText = "The undo finished, but Omnipus could not refresh its agent list. Restart Omnipus to see the final state."
	require.Equal(t, refreshText, packageUndoReloadFailedMessage, "CA229 / lead brief: exact no-deletion wording")
	// CA225 and PackageImportUndoResult require exactly normal-delete's text.
	require.Equal(t, "agent was deleted from storage but runtime activation failed; retry reload before treating it as inactive", agentDeleteActivationFailedMessage)
	require.Equal(t, "agent was deleted from storage but runtime activation was not confirmed", agentDeleteActivationUnconfirmedMessage)
	for _, tc := range []struct {
		name         string
		removedAgent bool
		unconfirmed  bool
		message      string
	}{
		{"record_write_reload_failed", false, false, refreshText},
		{"record_write_reload_unconfirmed", false, true, refreshText},
		{"agent_removed_reload_failed", true, false, agentDeleteActivationFailedMessage},
		{"agent_removed_reload_unconfirmed", true, true, agentDeleteActivationUnconfirmedMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Expected fault logs remain available on a failure, not emitted as
			// misleading failure text inside an otherwise successful test run.
			undoObligationsLogs(t)
			var f *b8GatewayFixture
			var id string
			const soul = "The person's changed agent must remain after this Undo.\n"
			if tc.removedAgent {
				f, id, _ = undoRaceImported(t)
			} else {
				f = newB8GatewayFixture(t, false)
				id = undoLiveViewImport(t, f, "new")
				undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})
				require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "agents", id, "SOUL.md"), []byte(soul), 0o600))
			}

			fault := errors.New("undo-gap external reload unavailable")
			if tc.unconfirmed {
				fault = nil
				previous := reloadWaitTimeout
				reloadWaitTimeout = 0 // Exercise the existing unconfirmed edge without a wall-clock assertion.
				t.Cleanup(func() {
					reloadWaitTimeout = previous
					f.api.agentLoop.ClearReloadPending()
				})
			}
			calls := 0
			f.api.agentLoop.SetReloadFunc(func() error {
				calls++
				if tc.unconfirmed {
					f.api.agentLoop.MarkReloadPending()
				}
				return fault
			})
			packageT5.Reload = func() (bool, error) { return false, fault }
			answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
			require.Equal(t, 1, calls, "instrument: the actual Undo invoked the faulted reload exactly once")
			if tc.removedAgent {
				require.Empty(t, answer.KeptItems)
				require.Len(t, answer.RemovedItems, 1, "CA225: failed activation does not undo storage deletion")
				row := answer.RemovedItems[0]
				require.Equal(t, "agent:"+specSourceID, row.Ref)
				require.Equal(t, gen.PackageItemRowActionRemoved, row.Action)
				require.NotNil(t, row.NewId)
				require.Equal(t, id, *row.NewId)
				require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"))
			} else {
				undoLiveViewKept(t, answer, id, "changed_since_import")
				stored, err := agentstore.New(f.api.homePath).ReadState(id)
				require.NoError(t, err, "CA229: this agent was NOT deleted")
				require.Equal(t, soul, stored.Soul)
				require.Empty(t, stored.Agent.Skills, "instrument: Undo actually wrote the kept agent's record")
				require.Empty(t, stored.Agent.SkillGrants, "instrument: its removed skill's grant is gone on disk")
				require.NoDirExists(t, filepath.Join(f.api.homePath, "skills", undoRaceSkill))
			}
			require.NotNil(t, answer.Warnings, "CA225/229: failed or unconfirmed activation is not a clean answer")
			require.Len(t, *answer.Warnings, 1, "one reload_failed warning, not duplicate/audit warnings")
			warning := (*answer.Warnings)[0]
			require.Equal(t, "reload_failed", warning.Code)
			require.Equal(t, tc.message, warning.Message, "CA225/229 / mutant G: exact text must distinguish a retained agent from a deleted agent")
			require.Nil(t, warning.ElementSourceId)
			require.Nil(t, warning.Items)
			if !tc.removedAgent {
				wire, err := json.Marshal(warning)
				require.NoError(t, err)
				requireWarningFixture(t, "undoNotRefreshed", wire)
			}
		})
	}
}

func testUndoGapsRestoredWorkspace(t *testing.T) {
	f := newB8GatewayFixture(t, true)
	before, err := agentstore.New(f.api.homePath).ReadState(b8LiveAgentID)
	require.NoError(t, err)
	id := undoLiveViewImport(t, f, "replace")
	undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	require.Empty(t, answer.KeptItems, "untouched replacement is restored, not kept")
	require.Len(t, answer.RemovedItems, 2, "the replacement is restored and the imported skill removed")
	row := b8Row(t, &answer.RemovedItems, "agent:"+specSourceID)
	require.Equal(t, gen.PackageItemRowActionRestore, row.Action)
	require.Nil(t, row.WorkspaceId, "CA row h: putting the replaced agent back is not a new workspace join")
	undoLiveViewFinal(t, f, id, []string{}, before.Soul, before.Revision)
}
