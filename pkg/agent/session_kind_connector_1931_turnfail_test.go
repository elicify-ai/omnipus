// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// panicProvider2 makes the turn panic inside processMessage.
type panicProvider2 struct{}

func (panicProvider2) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	panic("1931 test: provider panic")
}
func (panicProvider2) GetDefaultModel() string { return "panic-1931" }

// Final-gate finding: a person's Stop on the redirected turn is not a failure.
// The turn returns a cancellation error; the capture is withdrawn silently (no
// "not applied, send it again", the Stop already answered the chat) and no
// plain-answer refusal or owner-wake follows.
func TestRedirect1931_MainConnectorRedirectStoppedTurnIsWithdrawnSilently(t *testing.T) {
	f, deps := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	p := provider1931(t, f.al, "never delivered")
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.al.continueOrdinaryAfterStop(context.Background(), msg, 5*time.Second)
	}()
	select {
	case <-p.entered:
	case <-time.After(15 * time.Second):
		t.Fatal("the redirected turn never reached the provider")
	}
	_, err = f.al.StopSession(context.Background(), StopRequest{
		SessionID: m.ID, By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: "telegram:42"}, Channel: connInst,
	})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		for _, c := range captures1931(t, f, m.ID) {
			if !c.Discarded {
				return false
			}
		}
		return len(captures1931(t, f, m.ID)) == 1
	}, 15*time.Second, 50*time.Millisecond, "a stopped redirect's capture must be withdrawn")
	<-done
	time.Sleep(300 * time.Millisecond)
	for {
		out, sent := addrDrainOutbound(f.bus)
		if !sent {
			break
		}
		require.NotContains(t, out.Content, "Redirect was not applied", "a Stop is not a failed redirect: %q", out.Content)
	}
	require.Empty(t, deps.errorFrames(), "a stopped turn is not a plain answer that was held back")
	wake, woke := addrDrainInbound(t, f.bus)
	require.False(t, woke, "no owner-wake for a stopped request: %+v", wake)
}

// F-SF1 (panic path): a panic in the detached turn withdraws the capture and
// tells the chat once, and raises no plain-answer refusal either.
func TestRedirect1931_MainConnectorRedirectTurnPanicIsWithdrawn(t *testing.T) {
	f, deps := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	inst.Provider = panicProvider2{}
	f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
	var out bus.OutboundMessage
	require.Eventually(t, func() bool {
		var got bool
		out, got = addrDrainOutbound(f.bus)
		return got
	}, 10*time.Second, 20*time.Millisecond, "the chat must be told the instruction was not applied")
	assert1931Notice(t, out, m.ID)
	require.Contains(t, out.Content, "the instruction could not be started")
	time.Sleep(300 * time.Millisecond)
	require.Empty(t, deps.errorFrames(), "a panicked turn is not a plain answer that was held back")
	wake, woke := addrDrainInbound(t, f.bus)
	require.False(t, woke, "no owner-wake for a withdrawn request: %+v", wake)
	extra, sent := addrDrainOutbound(f.bus)
	require.False(t, sent, "only one notice reaches the chat: %+v", extra)
	for _, c := range captures1931(t, f, m.ID) {
		require.True(t, c.Discarded)
	}
}

// F-SF1: a turn that starts and then fails inside its detached goroutine must
// withdraw the capture and tell the chat; its error text is suppressed for a
// Main connector turn, so without this nobody hears.
func TestRedirect1931_MainConnectorRedirectTurnFailureIsWithdrawn(t *testing.T) {
	f, deps := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	// No staged answer: the provider's first call fails, so the turn errors.
	provider1931(t, f.al)
	f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
	var out bus.OutboundMessage
	require.Eventually(t, func() bool {
		var ok bool
		out, ok = addrDrainOutbound(f.bus)
		return ok
	}, 10*time.Second, 20*time.Millisecond, "the chat must be told the instruction was not applied")
	assert1931Notice(t, out, m.ID)
	require.Contains(t, out.Content, "the instruction could not be started")
	// The withdrawn request must not also raise the plain-answer refusal: no
	// "Not sent" frame in the web view and no owner-wake turn against it.
	time.Sleep(300 * time.Millisecond)
	require.Empty(t, deps.errorFrames(), "a failed turn is not a plain answer that was held back")
	wake, woke := addrDrainInbound(t, f.bus)
	require.False(t, woke, "no owner-wake for a withdrawn request: %+v", wake)
	extra, sent := addrDrainOutbound(f.bus)
	require.False(t, sent, "only one notice reaches the chat: %+v", extra)
	all := captures1931(t, f, m.ID)
	require.Len(t, all, 1)
	for _, c := range all {
		require.True(t, c.Discarded, "the failed turn's capture can no longer be answered")
	}
}
