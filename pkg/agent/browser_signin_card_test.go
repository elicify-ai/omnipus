// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Where nobody can be asked there is no card and no waiting. Elsewhere the card
// waits, and a message to the agent ends it.
func TestSignInCard_WhoIsAsked(t *testing.T) {
	f := newSecretWakeAcceptanceFixture(t, false, false)
	f.al.GetConfig().Gateway.ToolApprovalTimeout = 90
	cards, ok := f.al.browserResolver().(tools.SignInCards)
	require.True(t, ok)
	turn := func(channel string) context.Context {
		ctx := tools.WithToolContext(context.Background(), channel, "chat")
		return tools.WithAgentID(tools.WithTranscriptSessionID(ctx, f.root), "omnipus")
	}
	ask := tools.SignInAsk{Site: "https://shop.example", Words: "The website sent a code.", Field: true}
	fromChannel := tools.NewTurnOrigin()
	fromChannel.AddChannelPerson("Ann", "Telegram")
	for name, c := range map[string]struct {
		ctx context.Context
		end tools.SignInEnd
	}{
		"channel message":      {tools.WithTurnOrigin(turn("webchat"), fromChannel), tools.SignInNobodyFromChannel},
		"chat outside the app": {turn("telegram"), tools.SignInNobodyFromChannel},
	} {
		card, err := cards.OpenSignInCard(c.ctx, ask)
		require.NoError(t, err, name)
		t.Cleanup(func() { card.Close(tools.SignInStopped) })
		answer := signInAnswerWithin(t, card, name)
		require.Equal(t, c.end, answer.End, name)
		require.Equal(t, c.end, card.Close(tools.SignInMovedOn), name)
		require.Empty(t, f.al.SecretRequests().Snapshot("", f.root), name)
	}

	card, err := cards.OpenSignInCard(turn("webchat"), ask)
	require.NoError(t, err)
	t.Cleanup(func() { card.Close(tools.SignInStopped) })
	f.al.releaseBrowserWheelDuringTurn(bus.InboundMessage{SessionID: f.root, Channel: "helper"})
	require.Empty(t, card.Answer(), "not a person's message")
	f.al.releaseBrowserWheelDuringTurn(bus.InboundMessage{SessionID: f.root, Channel: "webchat", OperatorPrompt: true})
	answer := signInAnswerWithin(t, card, "person's message during a running turn")
	require.Equal(t, tools.SignInPersonWrote, answer.End)
	require.Equal(t, 90*time.Second, answer.TimeToAnswer)

	t.Run("a_message_starting_a_turn", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(turn("webchat"), 10*time.Second)
		defer cancel()
		pending, err := cards.OpenSignInCard(ctx, ask)
		require.NoError(t, err)
		reg := f.al.SecretRequests()
		meta, err := f.al.GetSessionStore().GetMeta(f.root)
		require.NoError(t, err)
		require.Equal(t, []string{f.root}, reg.SignInWaits(f.root), "fixture: the real card is pending before either turn")

		startTurn := func(person bool, content string) {
			t.Helper()
			before := len(f.provider.calls(f.root))
			msg := bus.InboundMessage{
				Channel: "webchat", ChatID: "chat", SessionID: f.root, Content: content,
				OperatorPrompt: person, Metadata: map[string]string{"agent_id": "omnipus"},
			}
			if person {
				msg.GatewayUserID = meta.Owner
			}
			_, _, err := f.al.processMessage(ctx, msg)
			require.NoError(t, err)
			require.Len(t, f.provider.calls(f.root), before+1, "the inbound message really started a turn in the card's session")
		}
		startTurn(false, "The background check has finished.")
		require.Equal(t, []string{f.root}, reg.SignInWaits(f.root), "a program message that starts a turn leaves the card pending")
		require.Empty(t, pending.Answer(), "the program message must not deliver a card answer")

		startTurn(true, "I'll finish signing in myself.")
		answer := signInAnswerWithin(t, pending, "person's message starting a new turn")
		require.Equal(t, tools.SignInPersonWrote, answer.End)
		require.Equal(t, 90*time.Second, answer.TimeToAnswer)
		require.Empty(t, reg.SignInWaits(f.root), "the person's message ends the card")
	})
}

// signInProbeTool is a real tool call inside a scheduled task run: it opens
// the sign-in card the way a browser tool does and reports how it ended.
type signInProbeTool struct {
	interruptibleTool
	cards tools.SignInCards
	done  chan signInProbeResult
}

type signInProbeResult struct {
	err    error
	answer tools.SignInEnd
	closed tools.SignInEnd
}

func (p *signInProbeTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": true}
}

func (p *signInProbeTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	card, err := p.cards.OpenSignInCard(ctx, tools.SignInAsk{
		Site: "https://shop.example", Words: "The website sent a code.", Field: true,
	})
	if err != nil {
		p.done <- signInProbeResult{err: err}
		return tools.ErrorResult(err.Error())
	}
	answer := <-card.Answer()
	closed := card.Close(tools.SignInMovedOn)
	p.done <- signInProbeResult{answer: answer.End, closed: closed}
	return tools.ErrorResult(string(answer.End))
}

// A scheduled task run has nobody to ask, so a sign-in call opens no card and
// ends at once with nobody in the run.
func TestSignInCard_InAScheduledTaskRun(t *testing.T) {
	w := newParityFireLoop(t, false)
	cards, ok := w.al.browserResolver().(tools.SignInCards)
	require.True(t, ok)
	probe := &signInProbeTool{cards: cards, done: make(chan signInProbeResult, 1)}
	probe.name = "signin_probe"
	w.al.RegisterTool(probe)
	offerToolLevels(w.al.GetConfig(), "signin_probe")
	w.allow(t, "goal_claim", "signin_probe")
	const taskID = "signin-card-task"
	criteria := []task.AcceptanceCriterion{behaviorCriterion("the sign-in probe ran", "signin_probe")}
	w.taskWithGoal(t, taskID, criteria, criteria)
	sid := w.startTask(t, taskID)
	w.provider.setScript(sid, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("signin-probe", "signin_probe", `{}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("signin-probe-claim", "goal_claim",
			`{"status":"blocked","evidence":"the sign-in card ended with nobody in the run"}`)}},
		{Content: "done", FinishReason: "stop"},
	})
	var got signInProbeResult
	select {
	case got = <-probe.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the sign-in probe call did not finish")
	}
	require.NoError(t, got.err)
	require.Equal(t, tools.SignInNobodyInRun, got.answer)
	require.Equal(t, tools.SignInNobodyInRun, got.closed)
	require.Empty(t, w.al.SecretRequests().Snapshot("", sid))
	_ = waitForUnattendedRunEnd(t, w.al, taskID)
}

func signInAnswerWithin(t *testing.T, card tools.SignInCard, kind string) tools.SignInAnswer {
	t.Helper()
	select {
	case answer := <-card.Answer():
		return answer
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: the card did not return its expected ending within ten seconds", kind)
		return tools.SignInAnswer{}
	}
}

// After a cancelled card there is no other one, until a message of the person
// starts a new turn.
func TestSignInCard_MessageThatStartsATurn(t *testing.T) {
	f := newSecretWakeAcceptanceFixture(t, false, false)
	cards, ok := f.al.browserResolver().(tools.SignInCards)
	require.True(t, ok)
	ctx := tools.WithToolContext(context.Background(), "webchat", "chat")
	ctx = tools.WithAgentID(tools.WithTranscriptSessionID(ctx, f.root), "omnipus")
	ask := tools.SignInAsk{Site: "https://shop.example", Words: "The website sent a code.", Field: true}
	meta, err := f.al.GetSessionStore().GetMeta(f.root)
	require.NoError(t, err)
	reg := f.al.SecretRequests()
	send := func(person bool) {
		_, _, sendErr := f.al.processMessage(context.Background(), bus.InboundMessage{
			Channel: "webchat", ChatID: "chat", SessionID: f.root, Content: "now", GatewayUserID: meta.Owner, OperatorPrompt: person,
			Metadata: map[string]string{"agent_id": "omnipus"},
		})
		require.NoError(t, sendErr)
	}

	card, err := cards.OpenSignInCard(ctx, ask)
	require.NoError(t, err)
	cancel := gen.SecretSubmitRequestCancel(true)
	_, err = reg.Submit(reg.Snapshot(meta.Owner, f.root)[0].RequestId, meta.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
	require.NoError(t, err)
	require.Equal(t, tools.SignInCancelled, (<-card.Answer()).End)

	send(false)
	card, err = cards.OpenSignInCard(ctx, ask)
	require.NoError(t, err)
	require.Equal(t, tools.SignInCancelled, (<-card.Answer()).End, "not a person's message")

	send(true)
	card, err = cards.OpenSignInCard(ctx, ask)
	require.NoError(t, err)
	require.Empty(t, card.Answer(), "a new card waits")
	require.Len(t, reg.Snapshot(meta.Owner, f.root), 2)
}

// signInWaitTool waits on a sign-in card, as the browser tools do. It takes the
// place of the tool that the fixture's model calls once.
type signInWaitTool struct {
	interruptibleTool
	cards tools.SignInCards
	turn  atomic.Pointer[turnState]
	open  chan error
	ended chan tools.SignInEnd
}

// The fixture's model fills in the arguments of the tool it takes the place of.
func (w *signInWaitTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": true}
}

func (w *signInWaitTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	w.turn.Store(turnStateFromContext(ctx))
	card, err := w.cards.OpenSignInCard(ctx, tools.SignInAsk{Site: "https://shop.example", Words: "The website sent a code.", Field: true})
	w.open <- err
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	answer := <-card.Answer()
	w.ended <- answer.End
	return tools.ErrorResult(string(answer.End))
}

// signInTurn is a turn that waits on a sign-in card in the chat f.root: of the
// chat's agent, or of a helper.
type signInTurn struct {
	*secretWakeAcceptanceFixture
	tool  *signInWaitTool
	sid   string // the session that waits
	owner string
	done  chan struct{} // closed at the end of the turn
}

func startSignInTurn(t *testing.T, helper bool) *signInTurn {
	t.Helper()
	f := &signInTurn{secretWakeAcceptanceFixture: newSecretWakeAcceptanceFixture(t, false, true), done: make(chan struct{})}
	cards, ok := f.al.browserResolver().(tools.SignInCards)
	require.True(t, ok)
	f.tool = &signInWaitTool{cards: cards, open: make(chan error, 1), ended: make(chan tools.SignInEnd, 1)}
	f.tool.name = "request_secret"
	f.al.RegisterTool(f.tool)
	meta, err := f.al.GetSessionStore().GetMeta(f.root)
	require.NoError(t, err)
	f.sid, f.owner = f.root, meta.Owner
	if helper {
		child := f.launch(t, "sign-in-helper")
		f.sid = child.SessionID
		dispatch, err := NewSteerLauncher(f.al).Dispatch(context.Background(), child.SessionID, child.Generation)
		require.NoError(t, err)
		require.Equal(t, steer.DispatchRunning, dispatch.State)
		go func() { defer close(f.done); f.al.steerAdmission().turns.Wait() }()
	} else {
		go func() {
			defer close(f.done)
			_, _, _ = f.al.processMessage(context.Background(), bus.InboundMessage{
				Channel: "webchat", ChatID: "chat", SessionID: f.root, Content: "sign in", GatewayUserID: f.owner, OperatorPrompt: true,
				Metadata: map[string]string{"agent_id": "omnipus"},
			})
		}()
	}
	receiveSignIn[error](t, f.tool.open, nil)
	require.Equal(t, []string{f.sid}, f.al.SecretRequests().SignInWaits(f.root))
	return f
}

// stop is a person's Stop in the chat.
func (f *signInTurn) stop(t *testing.T) {
	t.Helper()
	res, err := f.al.StopSession(context.Background(), StopRequest{
		SessionID: f.root, By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: f.owner}, Channel: "web",
	})
	require.NoError(t, err)
	require.True(t, res.rootStopAccepted(f.root))
	receiveSignIn(t, f.tool.ended, tools.SignInStopped)
	select {
	case <-f.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn did not end")
	}
}

// Stop ends the turn that waits on a card, also that of a helper in the stopped
// chat. The turn knows of the Stop when the card ends, so the model is not asked
// again.
func TestSignInCard_StopEndsTheTurn(t *testing.T) {
	for name, helper := range map[string]bool{"agent": false, "helper": true} {
		t.Run(name, func(t *testing.T) {
			f := startSignInTurn(t, helper)
			var ended, knew atomic.Bool
			turn := f.tool.turn.Load()
			f.al.SecretRequests().SetSink(func(rec secretrequest.Record) {
				ended.Store(rec.Card.State == "stopped")
				knew.Store(turn.cancelFired.Load() || turn.hardAbortRequested())
			})
			f.stop(t)
			require.True(t, ended.Load(), "the card says stopped")
			require.True(t, knew.Load(), "the turn knows of the Stop when the card ends")
			require.Len(t, f.provider.calls(f.sid), 1, "the model is not asked again")
		})
	}
}

// A Stop that is refused, here because it names nobody, leaves the card open.
func TestSignInCard_RefusedStop(t *testing.T) {
	f := startSignInTurn(t, false)
	res, err := f.al.StopSession(context.Background(), StopRequest{SessionID: f.root, Channel: "web"})
	require.NoError(t, err)
	require.False(t, res.rootStopAccepted(f.root))
	require.Equal(t, []string{f.root}, f.al.SecretRequests().SignInWaits(f.root))
	f.stop(t)
}

func receiveSignIn[T any](t *testing.T, from <-chan T, want T) {
	t.Helper()
	select {
	case got := <-from:
		require.Equal(t, want, got)
	case <-time.After(10 * time.Second):
		t.Fatal("nothing came")
	}
}
