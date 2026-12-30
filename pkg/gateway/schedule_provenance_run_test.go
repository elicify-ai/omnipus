package gateway

// I-2 / S-111 (ruling-check-delta "S-111 writers"): a fired schedule's turn
// runs with the schedule's STORED provenance. An agent-created schedule from a
// Telegram-origin turn keeps connector:telegram; it is never laundered into
// independent. Real runner, actual ProcessScheduled, provider-edge observation.
import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/require"
)

func TestScheduleProvenance_RunUsesTheStoredProvenance(t *testing.T) {
	telegram := joborigin.Value("connector:telegram")
	id, ok := telegram.ConnectorID()
	require.True(t, ok)
	require.Equal(t, "telegram", id, "instrument: the row uses a real connector origin")
	for _, row := range []struct {
		name       string
		provenance joborigin.Value
		createdBy  string
		want       joborigin.Value
	}{
		{"agent_created_from_telegram_runs_as_connector_telegram", telegram, "", telegram},
		{"person_created_runs_as_web", joborigin.Web, "alice", joborigin.Web},
		// A missing saved author is not evidence that the app wrote the job.
		{"legacy_person_created_without_provenance_stays_absent", "", "alice", ""},
		{"legacy_app_schedule_without_origin_stays_absent", "", "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newProgramsTaskFixture(t)
			fresh, err := x.al.GetSessionStore().NewScheduledSession("dev")
			require.NoError(t, err)
			inst, registered := x.al.GetRegistry().GetAgent("dev")
			require.True(t, registered)
			inst.Provider = x.provider
			x.provider.setScript(fresh.ID, []providers.LLMResponse{wu5StopGW("S111 scheduled turn completed")})
			before := len(x.provider.observedOrigins(fresh.ID))
			runner := newScheduledRunner(x.al, agentCheckerFunc(func(id string) bool {
				a, ok := x.al.GetRegistry().GetAgent(id)
				return ok && a != nil
			}), x.bus, nil, x.al.GetConfig)
			runner.home = x.home
			job := &cron.CronJob{
				ID: row.name, Name: row.name, AgentID: "dev", SessionID: fresh.ID,
				SessionMode: cron.SessionModeContinue, CreatedBy: row.createdBy, Provenance: row.provenance,
				Payload: cron.CronPayload{Kind: "agent_turn", Message: "Run the scheduled test instruction"},
			}
			sid, err := runner.RunScheduled(context.Background(), job)
			require.NoError(t, err)
			require.Equal(t, fresh.ID, sid, "instrument: the runner admitted the intended session")
			x.waitEnds(t, sid)
			observed := x.provider.observedOrigins(sid)[before:]
			require.Len(t, observed, 1, "instrument: this schedule made one model request")
			require.Equal(t, row.want, observed[0], "I-2/S-111: the scheduled turn runs with the schedule's stored provenance")
		})
	}
}
