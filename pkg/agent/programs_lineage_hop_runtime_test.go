package agent

// Rules 1–3: the real 15/16/17-hop helper chain retains the copied job origin.
import (
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgramProvenance_ActualHelperHopBound(t *testing.T) {
	t.Run("S79_D5_actual_fifteen_sixteen_seventeen_hop_chain", func(t *testing.T) {
		f, root, _ := programsDelegateFixture(t)
		// This is an ordinary configured authority limit, not the Programs
		// provenance limit. It must allow all seventeen actual launches.
		f.al.GetConfig().Performance.MaxDelegationDepth = 32
		positive, result := programsCountInput(t, f, root, "s79-hops-control", programsWebInput())
		require.Equal(t, "16", positive, "instrument: connected web command works before the real chain")
		require.NotContains(t, result, "Connected programs were not used for this command:")
		parent := root
		ids := map[string]bool{root: true}
		for depth := 1; depth <= 17; depth++ {
			child := programsDelegateFromInput(t, f, parent, fmt.Sprintf("s79-hop-launch-%d", depth), programsWebInput())
			require.False(t, ids[child], "instrument: every actual launch minted a distinct child")
			ids[child] = true
			record, err := f.al.GetSessionLifecycleStore().Load(child)
			require.NoError(t, err)
			require.Equal(t, parent, record.SteeringSessionID(), "actual launch at depth%d has the real parent edge", depth)
			require.Equal(t, joborigin.Web, record.Provenance, "actual delegate stores the web job origin")
			parent = child
			if depth < 15 {
				continue
			}
			walk := child
			seen := map[string]bool{}
			for walk != root {
				require.False(t, seen[walk], "instrument: actual chain is not cyclic")
				seen[walk] = true
				r, err := f.al.GetSessionLifecycleStore().Load(walk)
				require.NoError(t, err)
				walk = r.SteeringSessionID()
				require.NotEmpty(t, walk, "instrument: actual chain reaches the original root")
			}
			require.Len(t, seen, depth, "instrument: exact actual persisted hop count")
			inst, ok := f.al.GetRegistry().GetAgent("dev")
			require.True(t, ok)
			delegateProvider := inst.Provider
			observer := &programsGoalOriginProvider{wu5ScriptedProvider: f.provider}
			inst.Provider = observer
			count, result := programsCountInput(t, f, child, fmt.Sprintf("s79-hops-%d", depth), programsWebInput())
			joinGoalFixtureRuns(t, f.al)
			inst.Provider = delegateProvider
			assert.Equal(t, "16", count, "actual %d-hop command byte count", depth)
			assert.NotContains(t, result, "Connected programs were not used for this command:", "readable %d-hop work remains eligible", depth)
			origins := observer.observed()
			require.GreaterOrEqual(t, len(origins), 2)
			for _, actual := range origins[:2] {
				assert.Equal(t, joborigin.Web, actual, "the real %d-hop command uses the launch copy", depth)
			}
			t.Logf("actual persisted helper hops=%d command_ran=true count=%s", depth, count)
		}
	})
}
