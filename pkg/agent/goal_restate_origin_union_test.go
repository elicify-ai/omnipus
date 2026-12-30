package agent

// Prose and marker-only restatements replace the latest instruction writer.
import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestGoalRestateProvenance_WriterOriginJoinsTheRecord(t *testing.T) {
	telegram := joborigin.Connector("telegram")
	for _, restate := range []struct {
		name     string
		command  string
		prompt   string // the working prompt / record prompt the restate must install
		criteria int    // exact criteria count after the restate (business assertion)
	}{
		{"prose_restate", "/goal " + e1BetaIntent, e1BetaIntent, 0},
		{"marker_only_restate", "/goal [search: 2] [tests pass]", "", 2},
	} {
		for _, row := range []struct {
			name       string
			recorded   joborigin.Value
			writer     joborigin.Value
			wantRecord joborigin.Value
			wantWake   joborigin.Value
		}{
			{"web_goal_restated_from_telegram", joborigin.Web, telegram, telegram, telegram},
			{"telegram_goal_restated_from_web", telegram, joborigin.Web, joborigin.Web, joborigin.Web},
			{"damaged_origin_stays_nonpermissive", joborigin.Web, joborigin.Damaged, joborigin.Damaged, joborigin.Damaged},
			{"instrument_same_origin_keeps_the_record", joborigin.Web, joborigin.Web, joborigin.Web, joborigin.Web},
		} {
			t.Run(restate.name+"/"+row.name, func(t *testing.T) {
				al, _ := newGoalLoopTestLoop(t, &noCallProvider{t: t}, nil)
				agentInst, _ := al.GetRegistry().GetAgent("native-agent")
				agentInst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
					"bash": config.ToolPolicyAllow, "search_web": config.ToolPolicyAllow,
				}})
				store, sid := newGoalTestSession(t, al, agentInst.ID)
				_, rerr := al.ensureOrdinaryRootRecord(al.GetSessionLifecycleStore(), sid, store)
				require.NoError(t, rerr)
				opts := processOptions{
					TranscriptStore: store, TranscriptSessionID: sid,
					Channel: "webchat", ChatID: "c-prov", SessionKey: "sk-prov", UserInitiated: true,
				}
				first := e1AlphaIntent
				if restate.criteria != 0 {
					first = "[tests pass]"
				}
				matched, handled, _ := al.applyGoalCommandPrompt(context.Background(),
					bus.InboundMessage{Content: "/goal " + first, UserInitiated: true}, agentInst, &opts)
				require.True(t, matched, "instrument: the first /goal activates")
				require.False(t, handled)
				g := goalRecordForSession(t, sid)

				// Record the goal with origin A, as a registered goal carries it
				// (the goal's first registration seeds the origin set).
				_, err := goal.NewStore(config.OmnipusHomeDir()).Update(g.GoalID, goal.Write{Mutate: func(cur *goal.Goal) error {
					cur.Provenance = row.recorded
					return nil
				}})
				require.NoError(t, err)

				// The restating message's origin B is the turn's input origin.
				opts.InputOrigin = inputOrigin{provenance: row.writer}
				matched, handled, reply := al.applyGoalCommandPrompt(context.Background(),
					bus.InboundMessage{Content: restate.command, UserInitiated: true}, agentInst, &opts)
				require.True(t, matched)
				if restate.criteria != 0 {
					require.True(t, handled, "instrument: the marker-only restate answers synchronously, reply=%q", reply)
				} else {
					require.False(t, handled, "instrument: the prose restate continues into the turn, reply=%q", reply)
				}

				// Durable reload: a fresh store over the same home, nothing cached.
				after, err := goal.NewStore(config.OmnipusHomeDir()).Get(g.GoalID)
				require.NoError(t, err)
				assert.Equal(t, g.GoalID, after.GoalID, "business: a restate keeps the goal id")
				if restate.prompt != "" {
					assert.Equal(t, restate.prompt, after.Prompt, "business: the restated intent replaces the prompt")
				}
				assert.Len(t, after.Criteria, restate.criteria, "business: restated criteria")
				assert.Equal(t, row.wantRecord, after.Provenance, "the same persisted write records the latest instruction writer")

				// Keeper-wake observation (what every goal wake turn is stamped with).
				assert.Equal(t, row.wantWake, goalWakeProvenance(g.GoalID),
					"the keeper wake uses the latest saved instruction origin")
			})
		}
	}
}
