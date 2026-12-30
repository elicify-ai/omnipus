package gateway

// Real workspace heartbeat -> cron job -> admitted command.
import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// programsRealHeartbeatCount fires Ops's real workspace heartbeat once and
// returns the counted token length, the command result and the provenance of the
// two model requests the heartbeat turn made.
func programsRealHeartbeatCount(t *testing.T, x *programsTaskFixture, call string) (string, string, []joborigin.Value) {
	t.Helper()
	ws, err := readWorkspaceFile(x.home, "sales")
	require.NoError(t, err)
	ws.MemberConfigs = map[string]workspace.MemberConfig{"ops": {Heartbeat: &workspace.MemberHeartbeat{Enabled: true, IntervalMinutes: 15, Body: "Count the connected token."}}}
	require.NoError(t, workspace.SaveRecord(x.home, ws))
	persisted, err := listWorkspaceFiles(x.home)
	require.NoError(t, err)
	cs := cron.NewCronService(filepath.Join(x.home, "cron", call+".json"))
	t.Cleanup(cs.Stop)
	runner := newScheduledRunner(x.al, agentCheckerFunc(func(id string) bool {
		inst, ok := x.al.GetRegistry().GetAgent(id)
		return ok && inst != nil
	}), x.bus, nil, x.al.GetConfig)
	runner.home = x.home
	cs.SetRunner(runner)
	require.NoError(t, ReconcileHeartbeatSchedules(cs, persisted, configOnlyIsWorker(x.al.GetConfig())))
	jobs := cs.ListJobs(true)
	require.Len(t, jobs, 1, "instrument: the saved workspace heartbeat created exactly one real cron job")
	require.Equal(t, "heartbeat:sales:ops", jobs[0].Name)
	require.Equal(t, "heartbeat", jobs[0].Payload.Kind)
	require.Equal(t, cron.SessionModeMain, jobs[0].SessionMode)
	path := x.scriptCount(x.ops, call)
	// The fixture's own setup already ran a web turn in this session, so only
	// the requests made after this point belong to the heartbeat.
	before := len(x.provider.observedOrigins(x.ops))
	status, sid, err := cs.RunNow(jobs[0].ID)
	require.NoError(t, err, "instrument: the real heartbeat completed, not a setup or admission failure")
	require.Equal(t, "ok", status)
	require.Equal(t, x.ops, sid, "instrument: the real heartbeat ran in Sales/Ops's own session")
	x.waitEnds(t, sid)
	count, result := programsPeerCount(t, x.programsPeerFixture, path, call)
	origins := x.provider.observedOrigins(sid)[before:]
	require.GreaterOrEqual(t, len(origins), 2, "instrument: the heartbeat requested the command and consumed its real result")
	return count, result, origins[:2]
}

func TestProgramProvenance_ActualHeartbeatSession(t *testing.T) {
	x := newProgramsTaskFixture(t)
	count, result, origins := programsRealHeartbeatCount(t, x, "s144-heartbeat")
	for _, actual := range origins {
		assert.Equal(t, joborigin.Web, actual, "the real heartbeat is app-origin work")
	}
	assert.Equal(t, "16", count, "the real heartbeat can use the enabled program")
	assert.NotContains(t, result, "Connected programs were not used for this command:")
}
