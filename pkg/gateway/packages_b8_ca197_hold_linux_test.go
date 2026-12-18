//go:build linux

package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// CA197 O1: real footprint read/check must run inside deletion's store hold.
// This Linux-specific OS-lock probe cannot mistake a scheduling delay for a hold.
func TestCA197AgentUndo_CheckInsideHold(t *testing.T) {
	x := ca197PrepareUndo(t)
	probe, err := os.OpenFile(filepath.Join(agentstore.New(x.f.api.homePath).Dir(), x.id+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, probe.Close()) })
	// Positive control: this independent open really detects an available lock.
	require.NoError(t, unix.Flock(int(probe.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	require.NoError(t, unix.Flock(int(probe.Fd()), unix.LOCK_UN))
	edge := &ca197SessionEdge{AgentSessionStore: x.sessions}
	edge.beforeList = func(call int) {
		require.Equal(t, 1, call, "refused check must never reach the cascade's second list")
		lockErr := unix.Flock(int(probe.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if lockErr == nil {
			require.NoError(t, unix.Flock(int(probe.Fd()), unix.LOCK_UN))
		}
		require.ErrorIs(t, lockErr, unix.EWOULDBLOCK, "CA197 O1: footprint read/check must run INSIDE deletion's agent-store hold")
		// Real outside chat producer, after approval but before act-time comparison.
		ca197AppendConcurrently(t, x)
	}
	g := x.u.agents[0]
	guard := x.u.loop.Guard(g.approved)
	err = removeAgentGuarded(x.f.api.homePath, edge, nil, x.id,
		g.approved[packageAgentPart(x.id, "revision")], omnpkg.AgentRemovalCheck(x.id, g.approved, guard))
	require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval, "the real check sees the joined session write")
	require.Equal(t, 1, edge.calls)
	require.True(t, x.u.settleAgent(g, err), "real Undo maps the change to kept, not failure")
	ca197RequireKept(t, x, ca197Answer(t, x))
	// Same probe must become available again: no leaked lock or always-busy oracle.
	require.NoError(t, unix.Flock(int(probe.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	require.NoError(t, unix.Flock(int(probe.Fd()), unix.LOCK_UN))
}
