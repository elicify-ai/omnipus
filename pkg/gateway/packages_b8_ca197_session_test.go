package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// CA197: a chat continued after check/marks and before cascade deletion must
// not be lost merely because the agent record is locked. The wrapper delegates
// every read/delete to the one real shared session store; it only schedules the
// outside producer at the existing cascade-list boundary.
func TestCA197AgentUndo_ConcurrentSessionWriteBeforeCascade(t *testing.T) {
	x := ca197PrepareUndo(t)
	edge := &ca197SessionEdge{AgentSessionStore: x.sessions}
	wrote := false
	edge.beforeList = func(call int) {
		if call != 2 {
			return
		}
		j, err := omnpkg.ReadJournal(x.u.dir)
		require.NoError(t, err)
		require.Equal(t, []string{omnpkg.UndoEndAbsent}, j.UndoMarks[packageAgentPart(x.id, "session:"+x.sid)], "instrument: original comparison and synced mark happened before this write")
		ca197AppendConcurrently(t, x)
		wrote = true
	}
	g := x.u.agents[0]
	err := removeAgentGuarded(x.f.api.homePath, edge, nil, x.id,
		g.approved[packageAgentPart(x.id, "revision")], omnpkg.AgentRemovalCheck(x.id, g.approved, x.u.loop.Guard(g.approved)))
	require.True(t, wrote, "the late session write really ran at the second, destructive list")
	require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval, "CA197: a session write between check and cascade keeps the agent and its chat")
	require.True(t, x.u.settleAgent(g, err))
	ca197RequireKept(t, x, ca197Answer(t, x))
}
