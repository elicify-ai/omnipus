package gateway

// A person editing a plan's instructions replaces the prior saved author.
import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/plan"
)

func TestPlanPut_PersonInstructionEditReplacesStoredOrigin(t *testing.T) {
	for _, row := range []struct {
		name  string
		prior joborigin.Value
	}{
		{"as_created_by_the_rest_create", joborigin.Web},
		{"previous_telegram_writer", joborigin.Connector("telegram")},
		{"legacy_record_without_origin", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			api := newTestRestAPIWithPlans(t)
			wsID := createTestWorkspace(t, api, "Plans WS")
			w := postPlan(t, api, wsID, `{"workspace_id":"`+wsID+`","title":"Edited by a person","owner_agent_id":"`+testPlansAgentID+`"}`)
			require.Equal(t, http.StatusCreated, w.Code, "body=%s", w.Body.String())
			var created gen.Plan
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
			if row.prior != joborigin.Web {
				_, err := api.planStore.Update(created.Id, plan.Patch{Provenance: &row.prior})
				require.NoError(t, err)
			}
			before, err := api.planStore.Get(created.Id)
			require.NoError(t, err)
			require.Equal(t, row.prior, before.Provenance, "instrument: original plan origin")

			wPut := putPlan(t, api, created.Id, `{"title":"Renamed by a person","objective":"A changed objective written by a person"}`)
			require.Equal(t, http.StatusOK, wPut.Code, "body=%s", wPut.Body.String())

			after, err := api.planStore.Get(created.Id)
			require.NoError(t, err)
			require.Equal(t, "Renamed by a person", after.Title, "instrument: the person's instruction edit was applied")
			require.Equal(t, "A changed objective written by a person", after.Objective)
			assert.Equal(t, joborigin.Web, after.Provenance, "the latest instruction writer used the app")
		})
	}
}
