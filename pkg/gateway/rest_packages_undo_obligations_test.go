package gateway

// TA-UNDO obligations, #1094: independent oracles are CA rulings 224/225/226
// and the lead's 9 Dec 2026 09:58Z brief. Real imports/HTTP Undo, guards,
// stores and recovery remain real. Only external reload and existing atomic
// write fault edges are injected. No parallel tests: those seams are global.
// GREEN and mutation proof belong to the separate lead/CHECK executions.

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const undoObligationsPrivate = "CANARY_PRIVATE_UNDO_CONTENT_1094"
const undoObligationsSoul = "A person's late SOUL edit.\n" + undoObligationsPrivate + "\r\n"
const undoObligationsGrantFault = "undo-obligation post-agent grant write denied"

// Captured negative diagnostics are printed ONLY if this enclosing test fails,
// never as child output inside a passing test (the CI trap-word rule).
func undoObligationsLogs(t *testing.T) func() []map[string]any {
	t.Helper()
	capture := b6CaptureRecoveryLog(t)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("server diagnostics for failed obligation:\n%s", capture())
		}
	})
	read := func() []map[string]any {
		t.Helper()
		raw := capture()
		assert.NotContains(t, raw, undoObligationsPrivate, "CA224: diagnostics must not disclose raw record/SOUL content")
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		rows := make([]map[string]any, 0, len(lines)) // not-wire-format: captured server log observations.
		controls := 0
		for _, line := range lines {
			var row map[string]any
			require.NoError(t, json.Unmarshal([]byte(line), &row), "instrument: every captured structured log decodes")
			if row["msg"] == "b6 log instrument control" && row["pass"] == float64(-1) {
				controls++
			}
			rows = append(rows, row)
		}
		require.Equal(t, 1, controls, "instrument: this actual slog capture observes a known diagnostic")
		return rows
	}
	read()
	return read
}

// Mutate once at the durable intent sync: the real decision has completed,
// but neither kind nor agent removal has begun. Never alter the guard/marks.
// Compose later observers here because the directory-sync seam holds one hook.
func undoObligationsAtIntent(t *testing.T, f *b8GatewayFixture, edit func(), observers ...func(string) error) *int {
	t.Helper()
	dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
	calls := new(int)
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(syncDir string) error {
		if syncDir != dir {
			return nil
		}
		if *calls == 0 {
			j, err := omnpkg.ReadJournal(dir)
			if err != nil {
				return err
			}
			if j.State == omnpkg.JournalRollingBack && j.UndoPolicy == omnpkg.UndoPerson && len(j.UndoMarks) == 0 {
				(*calls)++
				edit()
			}
		}
		for _, observe := range observers {
			if err := observe(syncDir); err != nil {
				return err
			}
		}
		return nil
	}))
	return calls
}

// Values come from the independently established before/after fixture, not
// from the diagnostic under test. SOUL is SHA-256; revision includes SOUL, so
// either truthful part name is allowed by the lead's explicit "or" oracle.
func undoObligationsChangedLog(t *testing.T, rows []map[string]any, id string, hashes map[string][2]string) {
	t.Helper()
	found := 0
	for _, row := range rows {
		part, _ := row["part"].(string)
		want, relevant := hashes[part]
		if !relevant || row["agent_id"] != id {
			continue
		}
		found++
		assert.Equal(t, "WARN", row["level"], "CA224: the actual guard refusal is diagnosed")
		assert.NotEqual(t, want[0], want[1], "instrument: the person's edit really changed this part")
		assert.Equal(t, want[0], row["approved"], "CA224: log the exact hash approved before the person's edit")
		assert.Equal(t, want[1], row["live"], "CA224: log the exact live hash that refused removal")
	}
	assert.Equal(t, 1, found, "CA224: one captured refusal must name the changed agent part and BOTH hashes")
}

func undoObligationsRevision(t *testing.T, f *b8GatewayFixture, id string) string {
	t.Helper()
	revision, err := agentstore.New(f.api.homePath).PeekRevision(id)
	require.NoError(t, err)
	require.Regexp(t, "^[0-9a-f]{64}$", revision, "instrument: read an actual agent-state hash")
	return revision
}

func undoObligationsKept(t *testing.T, answer gen.PackageImportUndoResult, id string) {
	t.Helper()
	require.Len(t, answer.KeptItems, 1, "CA226: the person's changed agent is retained")
	row := answer.KeptItems[0]
	assert.Equal(t, "agent:"+specSourceID, row.Ref)
	assert.Equal(t, "agent", row.Kind)
	require.NotNil(t, row.TargetId)
	assert.Equal(t, id, *row.TargetId)
	assert.Equal(t, "changed_during_undo", string(row.Reason))
	require.Len(t, answer.RemovedItems, 1, "CA226: the independent skill is still removed")
	assert.Equal(t, "skill:"+undoRaceSkill, answer.RemovedItems[0].Ref)
	assert.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
}

func undoObligationsRetained(t *testing.T, f *b8GatewayFixture, id string, grantRemoved bool) {
	t.Helper()
	kept, err := agentstore.New(f.api.homePath).Get(id)
	require.NoError(t, err, "CA226: the changed agent remains in the real store")
	assert.Equal(t, undoObligationsSoul, string(fileBytes(t, filepath.Join(f.api.homePath, "agents", id, "SOUL.md"))), "the person's edit survives byte-for-byte")
	assert.NoDirExists(t, filepath.Join(f.api.homePath, "skills", undoRaceSkill), "instrument: the imported skill really is gone")
	if grantRemoved {
		assert.Empty(t, kept.Skills, "CA226.3: kept agent must not list the removed skill")
		assert.Empty(t, kept.SkillGrants, "CA226.3: kept agent must not hold its removed incarnation")
	} else {
		assert.Equal(t, []string{undoRaceSkill}, kept.Skills, "instrument: injected unsaved write leaves the dangling grant")
		assert.Contains(t, kept.SkillGrants, undoRaceSkill, "instrument: failure is real, not a warning about an already removed grant")
	}
}

// Observe the real kept-agent checkpoint at journal directory sync, then fail
// ONLY the subsequent agent record write. The latch survives recovery retiring
// the staging before audit. Earlier grant writes cannot trigger this fault.
func undoObligationsFailGrantWrite(t *testing.T, f *b8GatewayFixture, id string) (*int, func(string) error) {
	t.Helper()
	journalDir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
	recordPath := filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json")
	keptCheckpoint := false
	calls := new(int)
	observeKept := func(syncDir string) error {
		if syncDir != journalDir || keptCheckpoint {
			return nil
		}
		j, err := omnpkg.ReadJournal(journalDir)
		if err != nil {
			return err
		}
		for _, item := range j.Items {
			if item.Kind == "agent" && item.Target == id && item.State == omnpkg.ItemStateKept {
				keptCheckpoint = true
			}
		}
		return nil
	}
	t.Cleanup(fileutil.SetWriteFaultForTest(func(path string, data []byte) error {
		if path != recordPath || !keptCheckpoint {
			return nil
		}
		var proposed config.AgentConfig
		require.NoError(t, json.Unmarshal(data, &proposed), "instrument: post-agent write is a real agent record")
		require.Empty(t, proposed.Skills, "instrument: this write removes the skill, not an unrelated record edit")
		require.Empty(t, proposed.SkillGrants)
		(*calls)++
		return errors.New(undoObligationsGrantFault)
	}))
	return calls, observeKept
}

func undoObligationsGrantError(t *testing.T, rows []map[string]any) {
	t.Helper()
	found := 0
	for _, row := range rows {
		cause, _ := row["error"].(string)
		if row["level"] == "ERROR" && strings.Contains(cause, undoObligationsGrantFault) {
			found++
		}
	}
	assert.Equal(t, 1, found, "CA226.3: actual post-agent grant failure is logged once at Error, never swallowed/demoted")
}

func undoObligationsIntent(t *testing.T, f *b8GatewayFixture) {
	t.Helper()
	u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
	require.NoError(t, u.load())
	defer u.close()
	require.NoError(t, u.decide())
	require.Len(t, u.agents, 1)
	require.Empty(t, u.agents[0].kept, "instrument: agent was approved before the late edit")
	require.NotEmpty(t, u.agents[0].approved)
	require.NoError(t, u.writeIntent())
}

func undoObligationsRecoveryAudit(t *testing.T, f *b8GatewayFixture) map[string]any {
	t.Helper()
	entries := b2RecoveryAudit(t, f.api.homePath)
	require.Len(t, entries, 1, "instrument: real recovery persisted exactly one audit entry")
	details := entries[0].Details
	assert.Equal(t, f.id, details["staging_id"])
	assert.Equal(t, float64(2), details["pass"], "actual before-listener recovery, not pass 1")
	assert.Equal(t, "rolled_back", details["outcome"])
	return details
}

func TestPackageUndoObligations(t *testing.T) {
	t.Run("changed_revision_logs_part_and_both_hashes_without_content", func(t *testing.T) {
		logs := undoObligationsLogs(t)
		f, id, _ := undoRaceImported(t)
		before := undoObligationsRevision(t, f, id)
		var after string
		calls := undoObligationsAtIntent(t, f, func() {
			_, err := agentstore.New(f.api.homePath).MutateState(id, before, func(a *config.AgentConfig) error {
				a.Description = undoObligationsPrivate
				return nil
			}, nil)
			require.NoError(t, err, "fixture: a real person's record edit after the decision")
			after = undoObligationsRevision(t, f, id)
		})
		undoRaceKept(t, f, id, "changed_during_undo", undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
		require.Equal(t, 1, *calls, "instrument: the edit occurred inside the actual Undo")
		undoObligationsChangedLog(t, logs(), id, map[string][2]string{"agent:" + id + "/revision": {before, after}})
	})

	t.Run("late_SOUL_edit_keeps_agent_but_removes_skill_grant_and_logs_hashes", func(t *testing.T) {
		logs := undoObligationsLogs(t)
		f, id := undoRaceWithKinds(t, true, false)
		path := filepath.Join(f.api.homePath, "agents", id, "SOUL.md")
		beforeSoul := fileBytes(t, path)
		before := undoObligationsRevision(t, f, id)
		var after string
		calls := undoObligationsAtIntent(t, f, func() {
			require.NoError(t, os.WriteFile(path, []byte(undoObligationsSoul), 0o600))
			after = undoObligationsRevision(t, f, id)
		})
		answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
		require.Equal(t, 1, *calls, "instrument: real durable intent precedes the SOUL edit")
		undoObligationsKept(t, answer, id)
		undoObligationsRetained(t, f, id, true)
		assert.Empty(t, answer.Warnings, "a successful second grant pass has no failure warning")
		undoObligationsChangedLog(t, logs(), id, map[string][2]string{
			"agent:" + id + "/revision": {before, after},
			"agent:" + id + "/SOUL.md":  {fmt.Sprintf("%x", sha256.Sum256(beforeSoul)), fmt.Sprintf("%x", sha256.Sum256([]byte(undoObligationsSoul)))},
		})
	})

	t.Run("live_post_agent_grant_failure_has_one_warning_and_Error", func(t *testing.T) {
		logs := undoObligationsLogs(t)
		f, id := undoRaceWithKinds(t, true, false)
		faults, observeKept := undoObligationsFailGrantWrite(t, f, id)
		calls := undoObligationsAtIntent(t, f, func() {
			require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "agents", id, "SOUL.md"), []byte(undoObligationsSoul), 0o600))
		}, observeKept)
		answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
		require.Equal(t, 1, *calls)
		undoObligationsKept(t, answer, id)
		assert.Equal(t, 1, *faults, "CA226.3: exactly one post-agent grant-removal write must be attempted")
		undoObligationsRetained(t, f, id, false)
		undoObligationsGrantError(t, logs())
		require.NotNil(t, answer.Warnings, "CA226.3: failed second-pass grant removal must not be a clean success")
		require.Len(t, *answer.Warnings, 1, "one failure yields exactly one warning, not duplicates")
		warning := (*answer.Warnings)[0]
		assert.Equal(t, "skill_grant_not_removed", warning.Code)
		require.NotNil(t, warning.Items)
		assert.Equal(t, []string{undoRaceSkill}, *warning.Items, "warning identifies the removed skill whose grant remains")
		assert.Nil(t, warning.ElementSourceId)
		require.NotEmpty(t, warning.Message, "the failure needs a human-readable explanation")
		wire, err := json.Marshal(warning)
		require.NoError(t, err)
		requireWarningFixture(t, "undoGrantNotRemoved", wire)
	})

	for _, failGrant := range []bool{false, true} {
		name := "recovery_keeps_late_SOUL_edit_and_removes_skill_grant"
		if failGrant {
			name = "recovery_post_agent_grant_failure_is_an_audit_leftover_and_Error"
		}
		t.Run(name, func(t *testing.T) {
			logs := undoObligationsLogs(t)
			f, id := undoRaceWithKinds(t, true, false)
			faults := new(int)
			if failGrant {
				var observeKept func(string) error
				faults, observeKept = undoObligationsFailGrantWrite(t, f, id)
				t.Cleanup(fileutil.SetDirSyncFaultForTest(observeKept))
			}
			undoObligationsIntent(t, f)
			require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "agents", id, "SOUL.md"), []byte(undoObligationsSoul), 0o600))
			f.api.recoverImportsBeforeListener(packageCtx(t))
			undoObligationsRetained(t, f, id, !failGrant)
			details := undoObligationsRecoveryAudit(t, f)
			want := []any{"changed_during_undo:agent:" + specSourceID}
			if failGrant {
				assert.Equal(t, 1, *faults, "CA226.3: recovery attempts post-agent grant cleanup exactly once")
				want = append(want, "skill_grant:"+undoRaceSkill)
				undoObligationsGrantError(t, logs())
			} else {
				logs()
			}
			assert.Equal(t, want, details["leftovers"], "CA226.3: persisted recovery leftovers identify every kept item and failed grant, once")
			assert.Equal(t, float64(len(want)), details["leftover_count"])
		})
	}

	t.Run("recovery_pass_2_reload_failure_is_logged_at_Error", func(t *testing.T) {
		logs := undoObligationsLogs(t)
		f, id, _ := undoRaceImported(t)
		undoObligationsIntent(t, f)
		calls := 0
		fault := errors.New("undo-obligation recovery reload unavailable")
		f.api.agentLoop.SetReloadFunc(func() error { calls++; return fault })
		packageT5.Reload = func() (bool, error) { return false, fault }
		f.api.recoverImportsBeforeListener(packageCtx(t))
		assert.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "instrument: recovery removed the actual agent despite failed activation")
		assert.Equal(t, 1, calls, "CA223/226: recovery pass 2 must attempt its runtime reload")
		details := undoObligationsRecoveryAudit(t, f)
		assert.NotContains(t, details, "leftovers", "reload failure does not undo the completed storage deletion")
		found := 0
		for _, row := range logs() {
			msg, _ := row["msg"].(string)
			if row["level"] == "ERROR" && row["pass"] == float64(2) && strings.Contains(msg, "reload") {
				found++
				assert.Equal(t, id, row["agent_ids"], "CA226: Error identifies the affected removed agent")
			}
		}
		assert.Equal(t, 1, found, "CA225/226: a failed pass-2 reload requires an actual Error diagnostic, never a clean summary or Warn")
	})
}
