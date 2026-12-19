package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

// Traces to CA189 item1 in
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// Upload and Apply use signed-in HTTP. Undo uses its actual load/decide/intent/
// act/answer phases directly, allowing an outside store operation between the
// decision and act without a clock race, fake guard or production hook.
func TestB8Contain_ExternalSessionDeletionAfterDecisionKeepsAgent(t *testing.T) {
	for _, outsideDelete := range []bool{false, true} {
		name := "unchanged_agent_removed"
		if outsideDelete {
			name = "unmarked_session_deletion_keeps_agent"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			applied := b8Apply(t, f, f.first, "new", nil, nil)
			require.Equal(t, http.StatusOK, applied.Code, "actual Apply before Undo; body=%s", applied.Body)
			result := decodeApplyResult(t, applied)
			require.Len(t, result.Created, 1)
			id := result.Created[0].NewId
			store := agentstore.New(f.api.homePath)
			before, err := store.ReadRaw(id)
			require.NoError(t, err)
			require.True(t, before.Entity.Present, "control: the imported agent exists")
			sessions := f.api.agentLoop.GetSessionStore()
			require.NotNil(t, sessions, "actual shared store, not a deletion fake")
			sid, err := session.MainSessionID(f.ws, id)
			require.NoError(t, err)
			meta, err := sessions.GetMeta(sid)
			require.NoError(t, err)
			require.Equal(t, []string{id}, meta.AgentIDs, "control: session belongs solely to this agent")
			require.DirExists(t, filepath.Join(sessions.BaseDir(), sid), "control: session is really stored")
			part := "agent:" + id + "/session:" + sid
			workspacePart := "session:" + sid
			u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
			require.NoError(t, u.load())
			defer u.close()
			require.Empty(t, u.j.Items, "agents-only fixture has no workspace inverse to supply a session mark")
			require.NoError(t, u.decide())
			require.Len(t, u.agents, 1)
			require.Empty(t, u.agents[0].kept, "control: agent was decided removable, not already kept")
			require.Equal(t, meta.UpdatedAt.UTC().Format(time.RFC3339Nano), u.agents[0].approved[part], "control: live session was approved before the outside action")
			require.Equal(t, u.agents[0].base.Parts, u.agents[0].approved, "unchanged imported baseline was actually approved")
			require.NoError(t, u.writeIntent())
			intent, err := omnpkg.ReadJournal(u.dir)
			require.NoError(t, err)
			require.Equal(t, omnpkg.JournalRollingBack, intent.State)
			require.Equal(t, omnpkg.UndoPerson, intent.UndoPolicy)
			require.Empty(t, intent.Items, "no kept agent was persisted at decision time")
			require.NotContains(t, intent.UndoMarks, workspacePart, "this undo has not marked the workspace session absent")
			require.Empty(t, u.loop.UndoMarks(), "no hidden in-memory marks either")
			if outsideDelete {
				// Simulated outside person action through the real shared store,
				// never through this undo's guard or workspace cascade.
				require.NoError(t, sessions.DeleteSession(sid))
				require.NoDirExists(t, filepath.Join(sessions.BaseDir(), sid), "outside action really removed the approved session")
				live, partsErr := f.api.packageAgentParts(id)
				require.NoError(t, partsErr)
				require.NotContains(t, live, part, "real footprint reader observes the missing approved part")
				require.Len(t, live, len(u.agents[0].approved)-1, "only the approved session part disappeared")
				afterOutside, journalErr := omnpkg.ReadJournal(u.dir)
				require.NoError(t, journalErr)
				require.Equal(t, intent, afterOutside, "outside deletion neither writes nor borrows this undo's marks")
			}
			u.act()
			w := httptest.NewRecorder()
			u.answer(w)
			require.Equal(t, http.StatusOK, w.Code, "actual Undo outcome, not a refusal; body=%s", w.Body.String())
			var answer gen.PackageImportUndoResult
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
			require.Equal(t, f.id, answer.StagingId)
			final, err := omnpkg.ReadJournal(u.dir)
			require.NoError(t, err)
			require.Equal(t, omnpkg.JournalRolledBack, final.State)
			require.Equal(t, omnpkg.UndoPerson, final.UndoPolicy)
			require.NotContains(t, final.UndoMarks, workspacePart, "no workspace cascade supplied a matching mark during act")
			if outsideDelete {
				after, err := store.ReadRaw(id)
				require.NoError(t, err, "CA189: unmarked absence cannot authorize removing the agent")
				require.Equal(t, before, after, "CA189: retained agent raw files are unchanged")
				require.Empty(t, answer.RemovedItems, "kept agent must never be reported removed")
				require.Len(t, answer.KeptItems, 1)
				require.Equal(t, "agent:"+specSourceID, answer.KeptItems[0].Ref)
				require.Equal(t, "changed_during_undo", string(answer.KeptItems[0].Reason), "CA189: deletion happened after decision, not before")
				require.NotNil(t, answer.KeptItems[0].TargetId)
				require.Equal(t, id, *answer.KeptItems[0].TargetId)
				require.Len(t, final.Items, 1)
				require.Equal(t, "agent:"+specSourceID, final.Items[0].Ref)
				require.Equal(t, omnpkg.ItemStateKept, final.Items[0].State)
				require.Equal(t, "changed_during_undo", final.Items[0].KeptReason, "kept reason is durable, not response-only")
			} else {
				require.NoFileExists(t, filepath.Join(store.Dir(), id+".json"), "control: unchanged agent really removed")
				require.NoDirExists(t, filepath.Join(sessions.BaseDir(), sid), "control: actual agent cascade removes its session")
				require.Empty(t, answer.KeptItems)
				require.Len(t, answer.RemovedItems, 1)
				require.Equal(t, "agent:"+specSourceID, answer.RemovedItems[0].Ref)
				require.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
				require.Empty(t, final.Items, "control leaves no kept-agent journal item")
			}
		})
	}
}
