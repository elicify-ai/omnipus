package agent

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

// Keep the old worker inside real final delivery after its terminal commit.
// This neither changes the completed record nor fabricates a revival input.
type choiceHelperFinalGate struct {
	steer.UpwardDeliverer
	child            string
	generation       int
	entered, release chan struct{}
	once             sync.Once
}

func (g *choiceHelperFinalGate) Deliver(ctx context.Context, event steer.UpwardEvent) (steer.Delivery, error) {
	if event.ChildSessionID == g.child && event.Generation == g.generation && event.Outcome == steer.OutcomeFinalAnswer {
		g.once.Do(func() { close(g.entered) })
		select {
		case <-g.release:
		case <-ctx.Done():
			return steer.Delivery{}, ctx.Err()
		}
	}
	return g.UpwardDeliverer.Deliver(ctx, event)
}

func TestModelChoice2162Row24_HumanRevivalWhileHelperFinishesUsesNewChoice(t *testing.T) {
	for _, tc := range []struct{ name, provider, model string }{
		{"explicit replacement", choiceP2, choiceY},
		{"ordinary omission", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &choiceExtPeer{reply: func(_ *http.Request, marker string, n int) (string, string, string) {
				if marker == "start-native" && n == 1 {
					return "", "delegate", `{"action":"run","agent_id":"scope-helper","task":"[scope2162:first-helper-run]","label":"Fixture helper"}`
				}
				return choiceAnswer, "", ""
			}}
			f := newChoiceExtFixture(t, p)
			f.stopLoop()
			f.cfg.Providers[1].Models = append(f.cfg.Providers[1].Models, choiceY)
			f.open(t)
			parent := f.chatSession(t)
			ws := testHarnessWorkspaceMembershipID
			require.NoError(t, f.store.SetMeta(parent, session.MetaPatch{WorkspaceID: &ws}))
			f.turn(t, choiceChat(parent, "start-native", "", ""))
			joinGoalFixtureRuns(t, f.al)
			children, err := f.al.GetSessionLifecycleStore().List(session.LifecycleFilter{SteeringSessionID: parent})
			require.NoError(t, err)
			require.Len(t, children, 1, "a real delegate call created the helper")
			child := children[0]
			require.Equal(t, session.LifecycleCompleted, child.State)
			g := &choiceHelperFinalGate{UpwardDeliverer: f.al.getUpwardDeliverer(), child: child.SessionID, generation: child.Generation + 1, entered: make(chan struct{}), release: make(chan struct{})}
			f.al.SetSteerAudienceDeps(f.al.getSteerAudienceResolver(), steer.NopBoundaryObserver{}, g)
			release := sync.OnceFunc(func() { close(g.release) })
			defer release()
			ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
			defer cancel()
			require.True(t, f.al.deliverHumanHelperInput(choiceChat(child.SessionID, "helper-pick-x", choiceP2, choiceX)))
			select {
			case <-g.entered:
			case <-ctx.Done():
				t.Fatal("the prior human revival did not commit a real final result")
			}
			finished, err := f.al.GetSessionLifecycleStore().Load(child.SessionID)
			require.NoError(t, err)
			require.Equal(t, session.LifecycleCompleted, finished.State, "the worker is still publishing but the old generation has finished")
			require.Equal(t, child.Generation+1, finished.Generation)
			require.True(t, f.al.deliverHumanHelperInput(choiceChat(child.SessionID, "next-helper-instruction", tc.provider, tc.model)))
			release()
			joinGoalFixtureRuns(t, f.al)
			p.assertCalls(t, "first-helper-run", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
			p.assertCalls(t, "helper-pick-x", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
			want := choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit)
			if tc.model != "" {
				want = choiceExtExpected(choiceP2, choiceY, choiceExtLimit)
			}
			p.assertCalls(t, "next-helper-instruction", want)
			revived, err := f.al.GetSessionLifecycleStore().Load(child.SessionID)
			require.NoError(t, err)
			require.Equal(t, finished.Generation+1, revived.Generation)
			require.Equal(t, session.LifecycleCompleted, revived.State)
		})
	}
}
