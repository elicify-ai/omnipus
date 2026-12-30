package agent

// A new person message starts its own job in an old conversation (rules 1 and 6).
import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/joborigin"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// programsLegacyRecord writes a lifecycle record the way a pre-feature build
// did: no provenance_mode, no stored provenance.
func programsLegacyRecord(t *testing.T, f *wu5Fixture, id string, origin *session.Origin) {
	t.Helper()
	require.NoError(t, f.al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: id, Generation: 1, State: session.LifecycleRunning, OwnerScopeKind: session.OwnerScopeHuman,
		WorkspaceID: "sales", AgentID: "dev", Origin: origin,
	}))
}

// programsLegacySession mints a parentless session of kind with workspace and
// owner stamped, as the seeded re-entry rows do, and returns its id.
func programsLegacySession(t *testing.T, f *wu5Fixture, kind session.UnifiedSessionType, taskID string) string {
	t.Helper()
	store := f.al.GetSessionStore()
	meta, err := store.NewSession(kind, "webchat", "dev")
	require.NoError(t, err)
	workspaceID, owner := "sales", wu5Owner
	patch := session.MetaPatch{WorkspaceID: &workspaceID, Owner: &owner}
	if taskID != "" {
		patch.TaskID = &taskID
	}
	require.NoError(t, store.SetMeta(meta.ID, patch))
	return meta.ID
}

func TestProgramProvenance_LegacyRecordsRuntime(t *testing.T) {
	t.Run("parentless_task_record_accepts_new_web_job", func(t *testing.T) {
		f := newProgramsTurnFixture(t)
		programsWireMessaging(t, f)
		control, _ := programsCountInput(t, f, f.mainSession("sales", "dev"), "s144-task-control", programsWebInput())
		require.Equal(t, "16", control, "instrument: the connected identity receives the token on a trusted web turn in a root")
		const taskID = "s144-legacy-task"
		sid := programsLegacySession(t, f, session.SessionTypeTask, taskID)
		programsLegacyRecord(t, f, sid, &session.Origin{Kind: session.OriginKindTask, TaskID: taskID})
		count, result := programsCountInput(t, f, sid, "s144-legacy-task", programsWebInput())
		assert.Equal(t, "16", count, "the new person message starts a web job")
		assert.NotContains(t, result, programsDamagedOriginNotice, "absence is not damaged storage")
	})

	t.Run("main_record_saves_the_new_web_job_origin", func(t *testing.T) {
		f := newProgramsTurnFixture(t)
		programsWireMessaging(t, f)
		sid := f.mainSession("sales", "dev")
		programsLegacyRecord(t, f, sid, &session.Origin{Kind: session.OriginKindMain})
		count, result := programsCountInput(t, f, sid, "s144-legacy-main", programsWebInput())
		assert.Equal(t, "16", count, "S144: the old main session is root, so a web turn in it reaches the token")
		assert.NotContains(t, result, "Connected programs were not used for this command:")
		record, err := f.al.GetSessionLifecycleStore().Load(sid)
		require.NoError(t, err)
		assert.Equal(t, joborigin.Web, record.Provenance, "the session stores its last job origin")
	})

	t.Run("record_without_old_work_kind_accepts_new_web_job", func(t *testing.T) {
		f := newProgramsTurnFixture(t)
		programsWireMessaging(t, f)
		control, _ := programsCountInput(t, f, f.mainSession("sales", "dev"), "s144-origin-control", programsWebInput())
		require.Equal(t, "16", control, "instrument: the connected identity receives the token on a trusted web turn in a root")
		sid := programsLegacySession(t, f, session.SessionTypeChat, "")
		programsLegacyRecord(t, f, sid, nil)
		count, result := programsCountInput(t, f, sid, "s144-legacy-no-origin", programsWebInput())
		assert.Equal(t, "16", count, "the new person message starts a web job")
		assert.NotContains(t, result, programsDamagedOriginNotice, "absence is not damaged storage")
	})
}
