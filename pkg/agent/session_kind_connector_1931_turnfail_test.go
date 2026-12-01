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
)

// F-SF1: a turn that starts and then fails inside its detached goroutine must
// withdraw the capture and tell the chat; its error text is suppressed for a
// Main connector turn, so without this nobody hears.
func TestRedirect1931_MainConnectorRedirectTurnFailureIsWithdrawn(t *testing.T) {
	f, _ := bound1931Fixture(t)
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
	all := captures1931(t, f, m.ID)
	require.Len(t, all, 1)
	for _, c := range all {
		require.True(t, c.Discarded, "the failed turn's capture can no longer be answered")
	}
}
