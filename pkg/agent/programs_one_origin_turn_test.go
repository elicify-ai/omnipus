package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func (w *oneOriginWorld) start(t *testing.T, msg bus.InboundMessage) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), oneOriginWait)
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, _, err = w.al.processMessage(ctx, msg)
	}()
	t.Cleanup(func() { cancel(); oneOriginAwait(t, done, "turn shutdown") })
	return func() {
		oneOriginAwait(t, done, "turn completion")
		if err != nil {
			t.Fatal("the inbound message did not finish its turn")
		}
	}
}

func (w *oneOriginWorld) sawInput(t *testing.T, index int, text string) {
	t.Helper()
	w.model.mu.Lock()
	defer w.model.mu.Unlock()
	prompts := w.model.prompts[w.lead]
	require.Greater(t, len(prompts), index, "the post-input command must come from a subsequent model request")
	for _, msg := range prompts[index] {
		if strings.Contains(msg.Content, text) {
			return
		}
	}
	t.Fatal("the real turn did not consume the joining input before issuing the command")
}

func (w *oneOriginWorld) inbound(t *testing.T, matches func(bus.InboundMessage) bool) bus.InboundMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), oneOriginWait)
	defer cancel()
	for {
		select {
		case msg := <-w.bus.InboundChan():
			if matches(msg) {
				return msg
			}
		case <-ctx.Done():
			t.Fatal("the expected wake was not published")
			return bus.InboundMessage{}
		}
	}
}

func oneOriginJoinedHuman(t *testing.T, first, second string, wantFirst, wantSecond bool) {
	t.Helper()
	w := newOneOriginWorld(t, false)
	gate := oneOriginHold(t)
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead && n == 1 {
			return gate.wait(ctx)
		}
		return nil
	})
	w.model.setScript(w.lead, []providers.LLMResponse{
		oneOriginProbe("before-join"),
		wu5Stop("The initial command finished."),
		oneOriginProbe("after-join"),
		wu5Stop("joined work finished"),
	})
	finish := w.start(t, w.input(t, first, "Start the command work."))
	oneOriginAwait(t, gate.entered, "model request after the first command")
	const joiningText = "While working, run the second command too."
	require.NoError(t, w.al.enqueueSteeringFromMessage(w.input(t, second, joiningText)))
	gate.open()
	finish()
	w.sawInput(t, 2, joiningText)
	oneOriginCheck(t, w.model.resultForCall(w.lead, "before-join"), wantFirst, first)
	origin := first
	if second == "web" {
		origin = second
	}
	oneOriginCheck(t, w.model.resultForCall(w.lead, "after-join"), wantSecond, origin)
}

func TestOneOrigin02WebKeepsLoginWhenDisabledConnectorJoins(t *testing.T) {
	oneOriginJoinedHuman(t, "web", oneOriginOff, true, true)
}

func TestOneOrigin03DisabledConnectorWithholdsAndNamesConnection(t *testing.T) {
	w := newOneOriginWorld(t, false)
	w.scriptProbe("web-control")
	w.run(t, w.input(t, "web", "Run the connected-program control."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "web-control"), true, "")
	w.scriptProbe("connector-command")
	w.run(t, w.input(t, oneOriginOff, "Run the same command from this chat."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "connector-command"), false, oneOriginOff)
}

func TestOneOrigin04IdleNoticeKeepsDisabledConnection(t *testing.T) {
	w := newOneOriginWorld(t, false)
	w.scriptProbe("before-notice")
	w.run(t, w.input(t, oneOriginOff, "Start and finish a command from this chat."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "before-notice"), false, oneOriginOff)
	require.Nil(t, w.al.liveTurnForSession(w.lead), "the command turn must finish before the notice")
	w.scriptProbe("after-notice")
	delivery, err := w.al.WakeSession(context.Background(), w.lead, "creator_notice", "disabled-chat-followup", "A saved job has an update.")
	require.NoError(t, err)
	require.Equal(t, steer.DeliveryWoke, delivery.Outcome)
	w.run(t, w.inbound(t, func(msg bus.InboundMessage) bool {
		return msg.Channel == "system" && msg.AsyncTranscriptSessionID == w.lead
	}))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "after-notice"), false, oneOriginOff)
}

func TestOneOrigin05WebJoinAllowsNextCommand(t *testing.T) {
	oneOriginJoinedHuman(t, oneOriginOff, "web", false, true)
}

func TestOneOrigin10FirstConnectorDecidesRunningJob(t *testing.T) {
	t.Run("enabled_then_disabled", func(t *testing.T) { oneOriginJoinedHuman(t, oneOriginOn, oneOriginOff, true, true) })
	t.Run("disabled_then_enabled", func(t *testing.T) { oneOriginJoinedHuman(t, oneOriginOff, oneOriginOn, false, false) })
}

type oneOriginApprover struct{ questions atomic.Int32 }

func (a *oneOriginApprover) RequestApproval(context.Context, PolicyApprovalReq) (bool, string, bool) {
	a.questions.Add(1)
	return false, "the test does not answer approval prompts", false
}

func TestOneOrigin12AutoRunsWithoutQuestionOrLogin(t *testing.T) {
	w := newOneOriginWorld(t, true)
	approver := &oneOriginApprover{}
	w.al.SetToolApprover(approver)
	w.scriptProbe("auto-web-control")
	w.run(t, w.input(t, "web", "Check that the command can receive the login."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "auto-web-control"), true, "")
	w.scriptProbe("auto-disabled-chat")
	w.run(t, w.input(t, oneOriginOff, "Run the same command from this chat."))
	if got := approver.questions.Load(); got != 0 {
		t.Errorf("approval questions = %d, want 0", got)
	}
	oneOriginCheck(t, w.model.resultForCall(w.lead, "auto-disabled-chat"), false, oneOriginOff)
}

func (w *oneOriginWorld) helperID(t *testing.T, parent, call string) string {
	t.Helper()
	var response gen.DelegateSessionResponse
	if err := json.Unmarshal([]byte(w.model.resultForCall(parent, call)), &response); err != nil || response.SessionId == "" || response.SessionId == parent {
		t.Fatal("real delegate tool did not return a distinct helper session ID")
	}
	return response.SessionId
}

func (w *oneOriginWorld) installHelperScript(ctx context.Context, sid string, n int, responses ...providers.LLMResponse) error {
	if n != 0 {
		return nil
	}
	meta, err := w.al.GetSessionStore().GetMeta(sid)
	if err != nil || meta == nil || meta.ParentSessionID == "" {
		return fmt.Errorf("helper model request has no parent session: %w", err)
	}
	w.model.setScript(sid, responses)
	return ctx.Err()
}

func TestOneOrigin06EnabledConnectionReachesBothHelperLevels(t *testing.T) {
	w := newOneOriginWorld(t, false)
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead || n != 0 {
			return nil
		}
		meta, err := w.al.GetSessionStore().GetMeta(sid)
		if err != nil || meta == nil || meta.ParentSessionID == "" {
			return fmt.Errorf("cannot identify helper level: %w", err)
		}
		script := []providers.LLMResponse{oneOriginProbe("helper-command")}
		if meta.ParentSessionID == w.lead {
			script = append(script, oneOriginDelegate("launch-nested"))
		}
		script = append(script, wu5Stop("helper finished"))
		return w.installHelperScript(ctx, sid, n, script...)
	})
	w.model.setScript(w.lead, []providers.LLMResponse{oneOriginProbe("lead-command"), oneOriginDelegate("launch-helper"), wu5Stop("delegated work")})
	w.run(t, w.input(t, oneOriginOn, "Run the command and delegate it down two levels."))
	joinGoalFixtureRuns(t, w.al)
	helper := w.helperID(t, w.lead, "launch-helper")
	nested := w.helperID(t, helper, "launch-nested")
	require.NotEqual(t, w.lead, nested)
	for _, row := range []struct{ name, sid, call string }{{"lead", w.lead, "lead-command"}, {"helper", helper, "helper-command"}, {"nested_helper", nested, "helper-command"}} {
		t.Run(row.name, func(t *testing.T) { oneOriginCheck(t, w.model.resultForCall(row.sid, row.call), true, "") })
	}
}

func TestOneOrigin07IdleLeadUsesReportingHelpersOrigin(t *testing.T) {
	w := newOneOriginWorld(t, false)
	helperGate := oneOriginHold(t)
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead || n != 0 {
			return nil
		}
		if err := helperGate.wait(ctx); err != nil {
			return err
		}
		return w.installHelperScript(ctx, sid, n, oneOriginProbe("held-helper-command"), wu5Stop("The helper has finished the requested command."))
	})
	w.model.setScript(w.lead, []providers.LLMResponse{oneOriginDelegate("launch-held-helper"), wu5Stop("helper launched")})
	w.run(t, w.input(t, oneOriginOff, "Launch a helper from this chat."))
	helper := w.helperID(t, w.lead, "launch-held-helper")
	oneOriginAwait(t, helperGate.entered, "helper launched before the web turn")
	w.scriptProbe("later-web-command")
	w.run(t, w.input(t, "web", "Use the login in this separate web job."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "later-web-command"), true, "")
	require.Nil(t, w.al.liveTurnForSession(w.lead), "the intervening web turn has ended; the lead is idle")
	w.scriptProbe("wake-command")
	helperGate.open()
	wake := w.inbound(t, func(msg bus.InboundMessage) bool {
		return msg.Channel == "system" && msg.AsyncTranscriptSessionID == w.lead && strings.Contains(msg.Content, "The helper has finished the requested command.")
	})
	w.run(t, wake)
	joinGoalFixtureRuns(t, w.al)
	oneOriginCheck(t, w.model.resultForCall(helper, "held-helper-command"), false, oneOriginOff)
	oneOriginCheck(t, w.model.resultForCall(w.lead, "wake-command"), false, oneOriginOff)
}
