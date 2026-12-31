// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// The race test hits the deadline by chance. These tests place each step on a
// known side of it, by parking the turn at an event it has just published.
const (
	// The first save is released this long before the deadline.
	wsStopDeadlineLead = 400 * time.Millisecond
	// Steps that must precede the deadline must do so by this much.
	wsStopDeadlineMargin = 100 * time.Millisecond
	// A turn that is only slow goes on this long after the deadline, which is
	// well inside the one second it is given.
	wsStopDeadlineSlow = 300 * time.Millisecond
	// #2486 B7: the live ending is out by the hard-cut bound plus one second;
	// a slow turn has the same second for its ordinary done.
	wsStopDeadlineGrace = time.Second
)

// wsStopDeadlinePark holds the goroutine that published one matching event,
// after the browser's copy of that event has been queued.
type wsStopDeadlinePark struct {
	at   chan time.Time
	gate chan struct{}
	open func()
}

func parkWSStopEvent(t *testing.T, h *WSHandler, match func(agent.Event) bool) *wsStopDeadlinePark {
	t.Helper()
	p := &wsStopDeadlinePark{at: make(chan time.Time, 1), gate: make(chan struct{})}
	p.open = sync.OnceFunc(func() { close(p.gate) })
	var taken atomic.Bool
	h.agentLoop.SetEventSyncTap(func(event agent.Event) {
		h.hubSyncTap(event)
		if match(event) && taken.CompareAndSwap(false, true) {
			p.at <- time.Now()
			<-p.gate
		}
	})
	t.Cleanup(func() {
		p.open()
		h.agentLoop.SetEventSyncTap(h.hubSyncTap)
	})
	return p
}

func (p *wsStopDeadlinePark) await(t *testing.T, by time.Time, why string) {
	t.Helper()
	select {
	case at := <-p.at:
		require.True(t, at.Before(by), "%s; it came %s too late", why, at.Sub(by))
	case <-time.After(time.Until(by)):
		t.Fatal(why)
	}
}

func wsStopToolEnd(sid, callID string) func(agent.Event) bool {
	return func(event agent.Event) bool {
		p, ok := event.Payload.(agent.ToolExecEndPayload)
		return ok && p.SessionID == sid && string(p.ToolCallID) == callID
	}
}

func wsStopTurnEnd(sid string) func(agent.Event) bool {
	return func(event agent.Event) bool {
		p, ok := event.Payload.(agent.TurnEndPayload)
		return ok && p.SessionID == sid
	}
}

// readUntil keeps every frame up to a fixed moment, whatever it is.
func (c *wsStopRaceChat) readUntil(at time.Time) {
	c.read.wait(at, func(wsStopExpiryFrame) bool { return false })
}

func (c *wsStopRaceChat) sawDone() bool {
	for _, f := range c.read.frames[c.start:] {
		if f.kind == "done" {
			return true
		}
	}
	return false
}

// TestWSStopDeadline_SecondSaveNotBegun_EndsTheOldTurnAsExpired covers the
// moment between two saves: at the deadline the first end is saved and the
// second has not begun. The turn is parked right after it showed the first
// result and before it hands over to the next end, so the hard cut, which saves
// the ends in reply order, cannot begin the second one.
func TestWSStopDeadline_SecondSaveNotBegun_EndsTheOldTurnAsExpired(t *testing.T) {
	r := startWSStopRace(t, 0, 1, wsStopRaceLanes)
	c := r.chats[0]
	c.offset = -wsStopDeadlineLead
	park := parkWSStopEvent(t, r.h, wsStopToolEnd(c.sid, wsStopExpiryA))
	c.stopWithHeldSave(t)
	c.awaitHardCut(t)

	c.readUntil(c.deadline.Add(-wsStopDeadlineLead))
	c.hold.release()
	park.await(t, c.deadline.Add(-wsStopDeadlineMargin), c.setup("the first save must finish before the deadline"))
	require.Zero(t, c.secondSaves.Load(), c.setup("the second save must not have begun"))

	_, ended := c.read.wait(c.deadline.Add(wsStopDeadlineGrace), wsStopExpiryKind("done"))
	assert.True(t, ended, "#2486 B7: the old turn must end within one second of the deadline, while it is still parked")
	assert.Zero(t, c.secondSaves.Load(), "#2486 B7: the second save must not begin at or after the deadline")

	park.open()
	r.drain(t)
	assert.Equal(t, wsStopRaceExpiry, c.judge(t, r.provider), "#2486 B7: an end that was not yet being saved counts as expired")
	assert.Zero(t, c.secondSaves.Load(), "#2486 B7: an expired cut never saves a later end")
}

// TestWSStopDeadline_EverySaveInTime_KeepsTheOrdinaryDone: once every end is
// saved in time, the deadline is no reason for an error or a failed turn, even
// if the turn, or the cut itself, needs a moment longer to notice.
func TestWSStopDeadline_EverySaveInTime_KeepsTheOrdinaryDone(t *testing.T) {
	for _, tc := range []struct {
		name string
		// slowAt is where the work goes on past the deadline.
		slowAt func(sid string) func(agent.Event) bool
	}{
		{"the turn is slow to finish", wsStopTurnEnd},
		{"the cut notices the last save late", func(sid string) func(agent.Event) bool {
			return wsStopToolEnd(sid, wsStopExpiryB)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := startWSStopRace(t, 0, 1, wsStopRaceLanes)
			c := r.chats[0]
			c.offset = -wsStopRaceCutLimit // the first save is released at the hard cut
			park := parkWSStopEvent(t, r.h, tc.slowAt(c.sid))
			c.stopWithHeldSave(t)
			c.awaitHardCut(t)
			c.hold.release()
			park.await(t, c.deadline.Add(-wsStopDeadlineMargin), c.setup("every save must finish before the deadline"))
			require.Equal(t, int32(1), c.secondSaves.Load(), c.setup("the second end must have been saved once"))

			c.readUntil(c.deadline.Add(wsStopDeadlineSlow))
			require.Less(t, time.Since(c.deadline), wsStopDeadlineGrace-wsStopDeadlineSlow,
				c.setup("the turn must go on well inside its extra second"))
			park.open()
			if !c.sawDone() {
				// A missing done is reported by judge, together with all frames.
				c.read.wait(c.deadline.Add(2*wsStopDeadlineGrace), wsStopExpiryKind("done"))
			}
			r.drain(t)
			assert.Equal(t, wsStopRaceRelease, c.judge(t, r.provider), "#2486 B7: a turn with every end saved in time ends normally")
			assert.Equal(t, int32(1), c.secondSaves.Load(), "one saved end for the second call")
		})
	}
}

// wsStopDeadlineHook aborts the turn as soon as a tool has returned. This is a
// hard cut that no person's Stop asked for.
type wsStopDeadlineHook struct{}

func (wsStopDeadlineHook) BeforeTool(_ context.Context, call *agent.ToolCallHookRequest) (*agent.ToolCallHookRequest, agent.HookDecision, error) {
	return call, agent.HookDecision{Action: agent.HookActionContinue}, nil
}

func (wsStopDeadlineHook) AfterTool(_ context.Context, result *agent.ToolResultHookResponse) (*agent.ToolResultHookResponse, agent.HookDecision, error) {
	return result, agent.HookDecision{Action: agent.HookActionHardAbort, Reason: "B7 hook abort"}, nil
}

// TestWSStopDeadline_CutWithoutStop_ShowsTheSaveError: a cut that runs out of
// time while it saves blames the save, never the model provider.
func TestWSStopDeadline_CutWithoutStop_ShowsTheSaveError(t *testing.T) {
	r := startWSStopRace(t, 0, 1, wsStopRaceLanes)
	c := r.chats[0]
	c.hold.want.status = "cancelled" // this cut itself saves the first end
	require.NoError(t, r.h.agentLoop.MountHook(agent.NamedHook("b7-deadline-abort", wsStopDeadlineHook{})))

	c.a.release()
	c.hold.await(t, time.Now().Add(busDeliveryTimeout))
	// The cut had started when its first save arrived at the hold.
	c.deadline = time.Now().Add(wsStopRaceCutLimit)
	c.readUntil(c.deadline.Add(wsStopDeadlineGrace))

	var notices []generated.ErrorFrame
	for _, f := range c.read.frames[c.start:] {
		if f.kind == "error" {
			notices = append(notices, decodeWSStopExpiry[generated.ErrorFrame](t, f))
		}
	}
	seen := describeWSStopRace(c.read.frames[c.start:], c.deadline)
	if assert.Len(t, notices, 1, "one error while the save is held; frames seen:\n%s", seen) {
		assert.Equal(t, agent.MessageNotSavedReply, notices[0].Message, "the sentence shown; frames seen:\n%s", seen)
		if assert.NotNil(t, notices[0].Payload, "the error names its code; frames seen:\n%s", seen) {
			assert.Equal(t, string(agent.CodeUnknown), notices[0].Payload.LlmError.Code, "the save error's code")
			assert.Equal(t, agent.MessageNotSavedReply, notices[0].Payload.LlmError.Message, "the save error's sentence")
		}
	}

	c.hold.release()
	r.drain(t)
	for _, f := range c.read.frames[c.start:] {
		assert.NotContains(t, string(f.data), wsStopRaceProviderText, "no %s may blame the model provider", f.kind)
		assert.NotContains(t, string(f.data), string(agent.CodeTurnTimedOut), "no %s may report a provider timeout", f.kind)
	}
}
