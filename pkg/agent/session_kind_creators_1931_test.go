package agent

// #1931 T-09. Oracles: FR-009/010 and DS-3 rows 6,7,10.
import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/require"
)

func assert1931EnginePlace(t *testing.T, al *AgentLoop, id string, kind session.UnifiedSessionType) {
	t.Helper()
	store := al.GetSessionStore()
	raw, err := os.ReadFile(filepath.Join(store.BaseDir(), id, "meta.json"))
	require.NoError(t, err)
	var identity map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &identity))
	require.Contains(t, identity, "channel")
	var place string
	require.NoError(t, json.Unmarshal(identity["channel"], &place))
	require.Equal(t, "", place, "FR-009/010: raw engine-created place must be empty")
	cold, err := session.NewUnifiedStore(store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cold.Close()) })
	meta, err := cold.GetMeta(id)
	require.NoError(t, err)
	require.Equal(t, "", meta.Channel)
	require.Equal(t, kind, meta.Type)
}

func TestTaskSessions_EngineCreatedSessionsStoreEmptyChannel(t *testing.T) {
	t.Run("task_executor", func(t *testing.T) {
		al, _ := newSteerAL(t)
		store := task.New(filepath.Join(t.TempDir(), "tasks"))
		tk := &task.Task{Title: "1931 engine task", Prompt: "check place", AgentID: testDefaultAgentID,
			WorkspaceID: "default", Action: task.ActionLLM, Status: task.StatusNext, Priority: 3}
		require.NoError(t, store.Create(tk))
		te := newTaskExecutor(al, store)
		id, err := te.createTaskSessionSyncAs(tk, nil)
		require.NoError(t, err)
		assert1931EnginePlace(t, al, id, session.SessionTypeTask)
	})
	t.Run("plan_engine", func(t *testing.T) {
		al, _ := newSteerAL(t)
		pe := &PlanEngine{agentLoop: al}
		id, err := pe.mintPlanSession(testDefaultAgentID, "1931 plan session")
		require.NoError(t, err)
		assert1931EnginePlace(t, al, id, session.SessionTypeTask)
	})
	t.Run("delegate_unchanged", func(t *testing.T) {
		al, _ := newSteerAL(t)
		parent := newTestSteeringSession(t, al, "ws-1931")
		child, err := NewSteerLauncher(al).Launch(t.Context(), steer.LaunchRequest{
			SteeringSessionID: parent, TargetAgentID: testDefaultAgentID, Task: "1931 delegate control",
			Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "1931-delegate"},
		})
		require.NoError(t, err)
		assert1931EnginePlace(t, al, child.SessionID, session.SessionTypeDelegate)
	})
}
