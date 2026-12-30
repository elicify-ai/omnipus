package gateway

// Exercise the real schedule runner without a saved origin.
import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

func TestScheduleProvenance_LegacyJobKeepsMissingOriginAbsent(t *testing.T) {
	for _, row := range []struct {
		name      string
		createdBy string
		want      joborigin.Value
	}{
		{"legacy_person_created_schedule_without_saved_origin", "alice", ""},
		{"legacy_unattributed_schedule_without_saved_origin", "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newProgramsTaskFixture(t)
			fresh, err := x.al.GetSessionStore().NewScheduledSession("dev")
			require.NoError(t, err)
			inst, registered := x.al.GetRegistry().GetAgent("dev")
			require.True(t, registered)
			inst.Provider = x.provider
			x.provider.setScript(fresh.ID, []providers.LLMResponse{wu5StopGW("legacy scheduled turn completed")})
			before := len(x.provider.observedOrigins(fresh.ID))
			runner := newScheduledRunner(x.al, agentCheckerFunc(func(id string) bool {
				a, ok := x.al.GetRegistry().GetAgent(id)
				return ok && a != nil
			}), x.bus, nil, x.al.GetConfig)
			runner.home = x.home
			job := &cron.CronJob{
				ID: row.name, Name: row.name, AgentID: "dev", SessionID: fresh.ID,
				SessionMode: cron.SessionModeContinue, CreatedBy: row.createdBy, // no Provenance: a record older than the field
				Payload: cron.CronPayload{Kind: "agent_turn", Message: "Run the legacy scheduled instruction"},
			}
			sid, err := runner.RunScheduled(context.Background(), job)
			require.NoError(t, err)
			require.Equal(t, fresh.ID, sid, "instrument: the runner admitted the intended session")
			x.waitEnds(t, sid)
			observed := x.provider.observedOrigins(sid)[before:]
			require.Len(t, observed, 1, "instrument: this schedule made one model request")
			require.Equal(t, row.want, observed[0], "the runner does not infer a login grant from a missing saved origin")
		})
	}
}
