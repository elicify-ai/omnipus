package agent

// A real registered update_plan instruction replaces the writer and governs the next run.
import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

const programsPlanUpdateCall = "s111-plan-update"

// newProgramsPlanUpdateFixture is newProgramsPlanFixture with update_plan
// allowed as well; same real stores, engine and loop pump.
func newProgramsPlanUpdateFixture(t *testing.T) *programsPlanFixture {
	t.Helper()
	f := newProgramsTurnFixtureFor(t, func(cfg *config.Config) {
		cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": {Type: "telegram", WorkspaceID: "sales", ProgramsAllowed: false}}
		cfg.Sandbox.ToolPolicies["create_plan"] = "allow"
		cfg.Sandbox.ToolPolicies["update_plan"] = "allow"
	})
	programsWireMessaging(t, f)
	plans := plan.New(filepath.Join(f.home, "plans"))
	f.al.SetPlanStore(plans)
	tasks := GetTaskStore(f.al)
	require.NotNil(t, tasks)
	pe := NewPlanEngine(f.al, plans, tasks, nil)
	f.al.SetPlanEngine(pe)
	return &programsPlanFixture{wu5Fixture: f, plans: plans, pe: pe}
}

// updatePlanTitle drives the REGISTERED update_plan tool through one real turn
// of the given origin and returns the tool's answer. The title change is an
// instruction field (S-111: title, objective, description, DoD, bounds, owner).
func (x *programsPlanFixture) updatePlanTitle(planID, title string, input bus.InboundMessage) string {
	x.t.Helper()
	sid := x.mainSession("sales", "dev")
	call := providers.LLMResponse{ToolCalls: []providers.ToolCall{{ID: programsPlanUpdateCall, Type: "function", Name: "update_plan", Arguments: map[string]any{"plan_id": planID, "title": title}}}}
	x.provider.setScript(sid, []providers.LLMResponse{call, wu5Stop("plan updated")})
	input.SessionID, input.ChatID, input.Content = sid, sid, "rename the plan"
	_, _, err := x.al.processMessage(context.Background(), input)
	require.NoError(x.t, err)
	x.waitForCalls(sid, 2, "the real update_plan call") // setScript restarts the counter
	result := x.provider.resultForCall(sid, programsPlanUpdateCall)
	var out struct {
		PlanID string `json:"plan_id"`
	}
	require.NoError(x.t, json.Unmarshal([]byte(result), &out), "instrument: update_plan answered with its success object, a refusal cannot satisfy the row: %q", result)
	require.Equal(x.t, planID, out.PlanID)
	return result
}

func TestPlanUpdateProvenance_AgentInstructionWriterReplacesTheOrigin(t *testing.T) {
	telegram := joborigin.Connector("telegram")

	t.Run("telegram_turn_updating_a_web_plan_replaces_the_origin", func(t *testing.T) {
		x := newProgramsPlanUpdateFixture(t)
		planID := x.createPlan(programsWebInput())
		created, err := x.plans.Get(planID)
		require.NoError(t, err)
		require.Equal(t, joborigin.Web, created.Provenance, "instrument: the plan starts as web only")

		x.updatePlanTitle(planID, "Renamed from Telegram", programsConnectorInput())
		stored, err := x.plans.Get(planID)
		require.NoError(t, err)
		require.Equal(t, "Renamed from Telegram", stored.Title, "instrument: the instruction change itself was applied")
		assert.Equal(t, telegram, stored.Provenance, "the latest instruction writer replaces web")
	})

	t.Run("owner_wake_after_a_telegram_update_of_a_web_plan_prints_0_with_the_telegram_notice", func(t *testing.T) {
		x := newProgramsPlanUpdateFixture(t)
		planID := x.createPlan(programsWebInput())
		x.updatePlanTitle(planID, "Renamed from Telegram", programsConnectorInput())

		count, result := x.ownerCount(planID)
		assert.Equal(t, "0", count, "S144/I-2: the owner of a plan whose instructions Telegram changed prints 0 (web alone would print 16)")
		assert.Contains(t, result, programsTelegramNotice, "FR-012: the notice names Telegram, not a trusted web origin")
	})

	t.Run("damaged_origin_is_not_replaced_by_web", func(t *testing.T) {
		x := newProgramsPlanUpdateFixture(t)
		planID := x.createPlan(programsWebInput())
		damagedTurn := bus.InboundMessage{Channel: "webchat", Provenance: joborigin.Damaged}
		x.updatePlanTitle(planID, "Renamed by an unconfirmed turn", damagedTurn)
		stored, err := x.plans.Get(planID)
		require.NoError(t, err)
		require.Equal(t, "Renamed by an unconfirmed turn", stored.Title, "instrument: the instruction change itself was applied")
		assert.Equal(t, joborigin.Damaged, stored.Provenance, "the damaged author must not inherit the previous web author")

		count, result := x.ownerCount(planID)
		assert.Equal(t, "0", count)
		assert.Contains(t, result, programsDamagedOriginNotice)
	})

	t.Run("instrument_same_origin_update_keeps_the_plan_web_and_the_owner_prints_16", func(t *testing.T) {
		x := newProgramsPlanUpdateFixture(t)
		planID := x.createPlan(programsWebInput())
		x.updatePlanTitle(planID, "Renamed from web", programsWebInput())
		stored, err := x.plans.Get(planID)
		require.NoError(t, err)
		assert.Equal(t, joborigin.Web, stored.Provenance, "joining the same origin adds nothing")

		count, result := x.ownerCount(planID)
		assert.Equal(t, "16", count, "monotone restriction only: a web-only plan stays eligible")
		assert.NotContains(t, result, "Connected programs were not used for this command:")
	})
}
