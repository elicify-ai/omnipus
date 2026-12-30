package agent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/plan"
)

// Owner and supervision IDs are stored on their plan, not on session journals.
func TestPlanSessionProvenance_OwnerAndSupervisionCarryThePlans(t *testing.T) {
	telegram := joborigin.Value("connector:telegram")
	for _, row := range []struct {
		name       string
		provenance joborigin.Value
		want       joborigin.Value
	}{
		{"telegram_created_plan_runs_as_connector_telegram", telegram, telegram},
		{"person_created_plan_runs_as_independent", joborigin.Web, joborigin.Web},
		{"legacy_plan_has_no_stored_origin", "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			h := newPlanWakeHarness(t)
			withLifecycleStore(t, h)
			p := runningPlanWithDoD("p-"+row.name, "telegram", "chat-1")
			p.Provenance = row.provenance
			require.NoError(t, h.plans.Create(p))
			ownerID, err := h.pe.mintPlanSession(testPlanOwnerAgentID, "Plan: owner")
			require.NoError(t, err)
			supID, err := h.pe.mintPlanSession(testPlanOwnerAgentID, "Plan supervision")
			require.NoError(t, err)
			_, err = h.plans.Update(p.ID, plan.Patch{OwnerSessionID: &ownerID, SupervisionSessionID: &supID})
			require.NoError(t, err)
			_, loadErr := h.al.GetSessionLifecycleStore().Load(ownerID)
			require.Error(t, loadErr, "instrument: the minted owner session has no lifecycle record")

			stored, err := h.plans.Get(p.ID)
			require.NoError(t, err)
			require.Equal(t, ownerID, stored.OwnerSessionID)
			require.NotNil(t, stored.Supervision)
			require.Equal(t, supID, stored.Supervision.SessionID)
			require.Equal(t, row.want, stored.Provenance, "linking the sessions leaves the last writer intact")
			_, err = h.al.GetSessionLifecycleStore().Load(supID)
			require.Error(t, err, "the minted supervision session has no lifecycle record")
		})
	}

	t.Run("a_later_instruction_writer_is_seen", func(t *testing.T) {
		h := newPlanWakeHarness(t)
		withLifecycleStore(t, h)
		p := runningPlanWithDoD("p-join", "telegram", "chat-1")
		p.Provenance = telegram
		require.NoError(t, h.plans.Create(p))
		ownerID, err := h.pe.mintPlanSession(testPlanOwnerAgentID, "Plan: owner")
		require.NoError(t, err)
		web := joborigin.Web
		_, err = h.plans.Update(p.ID, plan.Patch{OwnerSessionID: &ownerID, Provenance: &web})
		require.NoError(t, err)
		stored, err := h.plans.Get(p.ID)
		require.NoError(t, err)
		require.Equal(t, ownerID, stored.OwnerSessionID)
		require.Equal(t, joborigin.Web, stored.Provenance)
	})
}
