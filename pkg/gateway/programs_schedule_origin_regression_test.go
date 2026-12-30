package gateway

// Probe real app job types with a missing stored origin, not a fake runner.
import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/require"
)

func TestProgramProvenance_ScheduleOriginRegression(t *testing.T) {
	for _, row := range []struct {
		name, kind string
		want       joborigin.Value
	}{
		{"S124_workspace_heartbeat_is_web", "heartbeat", joborigin.Web},
		{"S124_other_schedule_without_saved_origin", "task", ""},
		{"S124_untyped_schedule_without_saved_origin", "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newProgramsTaskFixture(t)
			expectedSID, mode := x.dev, cron.SessionModeMain
			if row.kind != "heartbeat" {
				// A user schedule need not own a standing main. Use the real
				// continue-session path; creating its empty record writes no origin.
				fresh, createErr := x.al.GetSessionStore().NewScheduledSession("dev")
				require.NoError(t, createErr)
				expectedSID, mode = fresh.ID, cron.SessionModeContinue
			}
			inst, registered := x.al.GetRegistry().GetAgent("dev")
			require.True(t, registered)
			inst.Provider = x.provider // The existing process-edge scripted model, not the task-only wrapper.
			x.provider.setScript(expectedSID, []providers.LLMResponse{wu5StopGW("S124 actual scheduled turn completed")})
			before := len(x.provider.observedOrigins(expectedSID))
			runner := newScheduledRunner(x.al, agentCheckerFunc(func(id string) bool {
				registeredAgent, ok := x.al.GetRegistry().GetAgent(id)
				return ok && registeredAgent != nil
			}), x.bus, nil, x.al.GetConfig)
			runner.home = x.home
			var saved joborigin.Value
			if row.kind == "heartbeat" {
				saved = joborigin.Web // The app heartbeat writer stamps web at creation.
			}
			job := &cron.CronJob{Provenance: saved, ID: row.name, Name: "heartbeat:sales:dev", AgentID: "dev", SessionID: expectedSID, SessionMode: mode, Payload: cron.CronPayload{Kind: row.kind, Message: "Run the scheduled test instruction"}}
			sid, err := runner.RunScheduled(context.Background(), job)
			require.NoError(t, err)
			require.Equal(t, expectedSID, sid, "instrument: actual scheduled runner admitted the intended real session")
			x.waitEnds(t, sid)
			observed := x.provider.observedOrigins(sid)[before:]
			require.Len(t, observed, 1, "instrument: this actual schedule made one model request")
			require.Equal(t, row.want, observed[0], "the admitted schedule carries its stored origin without guessing an author")
		})
	}
}
