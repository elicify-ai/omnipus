package agent

// #1960 / S1 #1991, Chief Architect ruling addendum 10:58Z and review note N1:
// a card raised inside a steered (delegated helper) session resumes on channel
// `system` through the steering wake path. For a secret-resume wake only, the
// woken turn's input origin must be the card's stored RaisedFromOrigin
// (processSteeredSystemWake / reconstructSteeredTurn today leave it zero, so
// the whole turn is "could not be confirmed" although the helper's own lineage
// is web chat). The real chain is driven: real SteerLauncher.Launch + Dispatch,
// the helper's real request_secret call, real Submit, the real system wake.
import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const s1HelperCommandCall = "s1-helper-resume-count"

type s1HelperRun struct {
	f         *wu5Fixture
	root      string
	child     string
	submitted secretrequest.Record
	wake      bus.InboundMessage
	countPath string
}

// s1HelperRaise launches a real helper whose lineage is `lineage`, lets it
// raise the program card through request_secret, parks, and submits the card.
// The continuation wake is returned unprocessed.
func s1HelperRaise(t *testing.T, lineage joborigin.Value) *s1HelperRun {
	t.Helper()
	stubMemory(t, false, true)
	f := newProgramsTurnFixtureFor(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["request_secret"] = "allow"
		cfg.Sandbox.ToolPolicies["delegate"] = "allow"
		cfg.Sandbox.ToolPolicies["message_parent"] = "allow"
		cfg.Performance = config.DefaultConfig().Performance
		cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": {Type: "telegram", WorkspaceID: "sales", ProgramsAllowed: false}}
		// A helper's card appears in the Omnipus main chat (root agent omnipus).
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: "omnipus", Name: "Omnipus", Type: config.AgentTypeCore})
	})
	programsWireMessaging(t, f)
	f.al.SetSteerAudienceDeps(NewSteerAudienceResolver(NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())), steer.NopBoundaryObserver{}, NewSteerUpwardDeliverer())
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al))
	require.NoError(t, workspace.SaveRecord(f.home, workspace.Workspace{ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{"omnipus", "dev", "mia"}}))
	require.NoError(t, workspace.SaveDelegation(f.home, "sales", []workspace.DelegationEdge{{FromAgent: "omnipus", ToAgent: "dev"}}))
	root := f.mainSession("sales", "omnipus")
	work := filepath.Join(f.home, "workspaces", "sales", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	run := &s1HelperRun{f: f, root: root, countPath: filepath.Join(work, "helper-resume-count")}

	origin := tools.NewTurnOrigin()
	origin.SetProgramOrigin(lineage)
	child, err := NewSteerLauncher(f.al).Launch(tools.WithTurnOrigin(context.Background(), origin), steer.LaunchRequest{
		SteeringSessionID: root, TargetAgentID: "dev", Task: "connect GitHub", Label: "connect GitHub",
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "s1-helper-launch"},
	})
	require.NoError(t, err)
	run.child = child.SessionID

	command := fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'HELPER_RESUME_CHILD_RAN'", run.countPath)
	f.provider.setScript(child.SessionID, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: "s1-helper-ask", Type: "function", Name: "request_secret",
			Arguments: map[string]any{"purpose": "connect GitHub", "program": "github"}}}},
		wu5BashCall(s1HelperCommandCall, command),
		wu5Stop("helper resume probe completed"),
	})
	cards := make(chan secretrequest.Record, 1)
	f.al.SecretRequests().SetSink(func(rec secretrequest.Record) {
		if rec.Card.State == "pending" {
			cards <- rec
		}
	})
	dispatch, err := NewSteerLauncher(f.al).Dispatch(context.Background(), child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, dispatch.State)
	var pending secretrequest.Record
	select {
	case pending = <-cards:
	case <-time.After(10 * time.Second):
		t.Fatal("instrument: the helper did not raise its pending program card")
	}
	joinGoalFixtureRuns(t, f.al)
	require.Equal(t, child.SessionID, pending.Card.SessionId, "the card belongs to the helper session")
	run.submitted = f.submitPrivate(pending, s1ResumeToken)
	run.wake = f.takeWake(run.submitted.Card.RequestId)
	require.Equal(t, "system", run.wake.Channel, "instrument: a card raised in a steered session resumes on the steering system path")
	return run
}

// s1HelperRunWake processes a continuation wake and returns the token byte
// count and the result text of the helper's first resumed command.
func s1HelperRunWake(t *testing.T, run *s1HelperRun, wake bus.InboundMessage) (string, string) {
	t.Helper()
	_, _, err := run.f.al.processMessage(context.Background(), wake)
	require.NoError(t, err)
	run.f.waitForCalls(run.child, 3, "the resumed helper ran its first command")
	joinGoalFixtureRuns(t, run.f.al)
	result := run.f.provider.resultForCall(run.child, s1HelperCommandCall)
	require.Contains(t, result, "HELPER_RESUME_CHILD_RAN", "a tool denial is not proof the child got no token")
	raw, err := os.ReadFile(run.countPath)
	require.NoError(t, err)
	return strings.TrimSpace(string(raw)), result
}

// Control-for-the-fixture and RED: helper lineage is web chat, programs on.
// Fails today for the stated reason: the wake's input origin is zero, so the
// first resumed helper command gets no token and the unresolved notice.
func TestS1ResumeProvenance_HelperRaisedWebCardGetsTokenAfterSubmit(t *testing.T) {
	run := s1HelperRaise(t, joborigin.Web)
	require.Equal(t, joborigin.Web, run.submitted.RaisedFromOrigin, "instrument: the helper's card stored the web origin of its raising turn")
	count, result := s1HelperRunWake(t, run, run.wake)
	require.NotContains(t, result, programsUnresolvedNotice, "the helper's web-origin continuation is not withheld as unconfirmed")
	require.Equal(t, "16", count, "the resumed helper's first bash command gets the program token the person just saved")
}

// Control: the stored origin is missing (planted/legacy record) -> the steered
// continuation stays unresolved even though the helper lineage is web chat.
// Passes today and must keep passing: nothing is widened.
func TestS1ResumeProvenance_HelperRaisedCardWithoutStoredOriginStaysUnresolved(t *testing.T) {
	run := s1HelperRaise(t, joborigin.Web)
	planted := s1ResumeClearRaisedFrom(t, run.submitted)
	require.NoError(t, run.f.al.dispatchSecretResume(planted))
	wake := run.f.takeWake(run.submitted.Card.RequestId)
	require.Equal(t, "system", wake.Channel)
	count, result := s1HelperRunWake(t, run, wake)
	require.Equal(t, "0", count, "fail closed: no stored origin, no program")
	require.Contains(t, result, programsDamagedOriginNotice, "a missing stored origin reports the unreadable-origin notice")
}

// A helper whose lineage is the telegram connection (programs off there)
// raises a card. After submit the helper stays withheld with the connection's
// own notice, not the unresolved one and never the web rule (web programs are
// on in this fixture, so any widening would give the token). RED only for the
// notice: today the count is already 0.
func TestS1ResumeProvenance_HelperRaisedConnectionCardStaysWithheldWithConnectionNotice(t *testing.T) {
	run := s1HelperRaise(t, joborigin.Connector("telegram"))
	require.Equal(t, joborigin.Connector("telegram"), run.submitted.RaisedFromOrigin, "instrument: the card stored the connection origin")
	count, result := s1HelperRunWake(t, run, run.wake)
	require.Equal(t, "0", count, "no widening to the web-chat rule")
	require.Contains(t, result, programsTelegramNotice, "withheld with the origin's own notice")
	require.NotContains(t, result, programsUnresolvedNotice)
}
