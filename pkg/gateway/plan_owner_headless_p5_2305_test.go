package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/stretchr/testify/require"
)

// S-35: POST Stop wakes the real plan owner. A scripted model merely selects
// the real destructive tool; the gateway and runtime decide whether it asks.
func TestAskStaysRefused_PlanOwnerWake(t *testing.T) {
	owner := l11263Script()
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{"mia": owner}, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delete_task"] = "ask"
	})
	victim := h.createTask(t, "").Id
	assignment := patchTask(t, h.api, victim, `{"agent_id":"mia"}`)
	require.Equal(t, http.StatusOK, assignment.Code, "%s", assignment.Body.String())
	const callID = "2305-owner-wake-delete"
	owner.steps = []l11263ModelStep{{call: l11263Call(callID, "delete_task", map[string]any{"task_id": victim})}}
	w := postPlan(t, h.api, testHarnessWorkspaceMembershipID, fmt.Sprintf(`{"workspace_id":%q,"title":"Plan wake refusal","owner_agent_id":"mia","dod":%s}`, testHarnessWorkspaceMembershipID, validDoDJSON))
	require.Equal(t, http.StatusCreated, w.Code, "%s", w.Body.String())
	var created gen.Plan
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	h.createTask(t, created.Id)
	approved := postPlanAction(t, h.api, created.Id, "approve")
	require.Equal(t, http.StatusOK, approved.Code, "%s", approved.Body.String())
	running := plan.StateRunning
	_, err := h.api.planStore.Update(created.Id, plan.Patch{State: &running})
	require.NoError(t, err)
	stopped := postPlanAction(t, h.api, created.Id, "stop")
	require.Equal(t, http.StatusOK, stopped.Code, "%s", stopped.Body.String())
	var refusal gen.PermissionDenied
	require.NoError(t, json.Unmarshal([]byte(requireToolReceipt2305(t, owner, callID)), &refusal))
	require.Equal(t, "permission_denied", refusal.Error)
	require.Equal(t, "delete_task", refusal.Tool)
	require.NotEmpty(t, refusal.Reason)
	_, err = h.api.taskStore.Get(victim)
	require.NoError(t, err, "the refused wake action cannot delete its target")
	h.reg.mu.Lock()
	defer h.reg.mu.Unlock()
	require.Empty(t, h.reg.entries, "the owner wake must not open even a transient approval card")
}
