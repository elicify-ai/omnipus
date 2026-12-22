package gateway

// #1094, CA ruling 232 addendum (9 Dec 2026 17:36Z) and TA-updatedat:
// an undo that changes a kept agent must advance updated_at, just like a
// normal REST edit, so the open agent panel can incorporate the refetch.
// A kept agent that undo does not change must retain its timestamp.
// Real import/PUT/undo/GET and the existing real-reload harness stay intact.
// No parallel rows: the durable-intent hook is process-wide. GREEN and
// mutation proof are deferred to a separate CHECK instance.

import (
	"net/http"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A real revision-protected save establishes T1; never seed the timestamp or
// repair the live roster manually. Assert the PUT stamp is already visible
// in both GET routes before undo has any opportunity to change it.
func undoUpdatedAtPUT(t *testing.T, f *b8GatewayFixture, id, soul string) time.Time {
	t.Helper()
	store := agentstore.New(f.api.homePath)
	before, err := store.PeekRevision(id)
	require.NoError(t, err)
	got := undoRaceCall(t, f, http.MethodPut, "/api/v1/agents/"+id,
		b8JSON(t, gen.AgentUpdateRequest{Revision: before, Soul: strPtr(soul)}))
	require.Equal(t, http.StatusOK, got.Code, "fixture: real SOUL PUT succeeds; body=%s", got.Body)
	edited, err := store.ReadState(id)
	require.NoError(t, err)
	require.NotEqual(t, before, edited.Revision, "instrument: the person's PUT really changed the revision")
	require.Equal(t, soul, edited.Soul, "instrument: the person's SOUL was saved")
	require.NotNil(t, edited.Agent.UpdatedAt, "instrument: real PUT stamps updated_at on disk")
	require.False(t, edited.Agent.UpdatedAt.IsZero(), "instrument: T1 is a real timestamp, not zero")
	detail, row := undoLiveViewRead(t, f, id)
	require.Equal(t, edited.Agent.UpdatedAt, detail.UpdatedAt, "instrument: pre-undo detail serves PUT's T1")
	require.Equal(t, edited.Agent.UpdatedAt, row.UpdatedAt, "instrument: pre-undo list serves PUT's T1")
	return *edited.Agent.UpdatedAt
}

// Read immediately after HTTP undo, before a skill inventory request or any
// manual reload could conceal a stale agent view. The expected relationship
// comes from the brief/CA232, not from whatever timestamp undo returns.
func undoUpdatedAtCheck(t *testing.T, f *b8GatewayFixture, id string, before time.Time, changed bool) {
	t.Helper()
	disk, err := agentstore.New(f.api.homePath).ReadState(id)
	require.NoError(t, err)
	detail, row := undoLiveViewRead(t, f, id)
	observations := []struct {
		name string
		at   *time.Time
	}{
		{"GET detail", detail.UpdatedAt},
		{"GET list", row.UpdatedAt},
		{"disk record", disk.Agent.UpdatedAt},
	}
	for _, observed := range observations {
		require.NotNil(t, observed.at, "%s must retain a present updated_at", observed.name)
		if changed {
			assert.True(t, observed.at.After(before),
				"CA232: %s updated_at must be strictly newer after undo changed the kept agent: before=%s after=%s",
				observed.name, before.Format(time.RFC3339Nano), observed.at.Format(time.RFC3339Nano))
		} else {
			assert.Equal(t, before, *observed.at,
				"control: %s updated_at must NOT bump when undo changes nothing on the kept agent", observed.name)
		}
	}
	assert.Equal(t, disk.Agent.UpdatedAt, detail.UpdatedAt, "CA232/229: detail timestamp equals the final disk record after live reload")
	assert.Equal(t, disk.Agent.UpdatedAt, row.UpdatedAt, "CA232/229: list timestamp equals the final disk record after live reload")
}

func testUndoUpdatedAtChanged(t *testing.T, late bool) {
	t.Helper()
	f := newB8GatewayFixture(t, false)
	id := undoLiveViewImport(t, f, "new")
	undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})
	const soul = "The person changed these instructions through the agent panel.\n"
	var before time.Time
	edit := func() {
		before = undoUpdatedAtPUT(t, f, id, soul)
		undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})
		// The brief permits a few-ms clock gap: equality must not accidentally
		// count as progress, and no elapsed-time upper bound is asserted.
		time.Sleep(10 * time.Millisecond)
	}
	reason := "changed_since_import"
	var calls *int
	if late {
		// The real PUT happens after the durable decision, not before it;
		// never rewrite the import's baseline to make a pre-undo PUT look late.
		calls = undoObligationsAtIntent(t, f, edit)
		reason = "changed_during_undo"
	} else {
		edit()
	}
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	if late {
		require.Equal(t, 1, *calls, "instrument: actual REST SOUL edit occurred after intent and before removal")
	}
	undoLiveViewKept(t, answer, id, reason)
	undoUpdatedAtCheck(t, f, id, before, true)
	undoLiveViewFinal(t, f, id, []string{}, soul, "")
}

func testUndoUpdatedAtUnchanged(t *testing.T) {
	t.Helper()
	f, id, _ := undoRaceImported(t) // Agent-only import: there is no skill to remove.
	const soul = "Keep this person's edit without any undo-owned record change.\n"
	before := undoUpdatedAtPUT(t, f, id, soul)
	store := agentstore.New(f.api.homePath)
	edited, err := store.ReadState(id)
	require.NoError(t, err)
	require.Empty(t, edited.Agent.Skills, "instrument: no skill list can be changed by this undo")
	require.Empty(t, edited.Agent.SkillGrants, "instrument: no skill grant can be removed by this undo")
	time.Sleep(10 * time.Millisecond) // Same distinct-clock opportunity as the changed rows.
	got := undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil)
	undoRaceKept(t, f, id, "changed_since_import", got)
	undoUpdatedAtCheck(t, f, id, before, false)
	retained, err := store.ReadState(id)
	require.NoError(t, err)
	assert.Equal(t, edited.Agent, retained.Agent, "control: keeping alone does not rewrite any agent field")
	assert.Equal(t, edited.Soul, retained.Soul, "control: keeping alone does not rewrite SOUL")
	assert.Equal(t, edited.Revision, retained.Revision, "control: no undo write means no revision change")
}

func TestPackageUndoUpdatedAt(t *testing.T) {
	t.Run("s5_edit_then_undo", func(t *testing.T) { testUndoUpdatedAtChanged(t, false) })
	t.Run("late_soul_edit_during_undo", func(t *testing.T) { testUndoUpdatedAtChanged(t, true) })
	t.Run("control_removed_agent_still_gone", testUndoLiveViewRemoved)
	t.Run("control_kept_agent_without_undo_write", testUndoUpdatedAtUnchanged)
}
