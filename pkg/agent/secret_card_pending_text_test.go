// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// An agent hears of a secure card again only when the person submits it: a cancelled
// or stopped one ends silently. The result that raised the card says so, or the agent
// would call a closed card open.
func TestSecretCard_TheResultSaysWhatTheAgentWillHear(t *testing.T) {
	for state, end := range map[string]func(*secretWakeAcceptanceFixture, secretrequest.Record) error{
		"cancelled": func(f *secretWakeAcceptanceFixture, rec secretrequest.Record) error {
			cancel := gen.SecretSubmitRequestCancel(true)
			_, err := f.al.SecretRequests().Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
			return err
		},
		"stopped": func(f *secretWakeAcceptanceFixture, rec secretrequest.Record) error {
			return f.al.SecretRequests().Stop(rec.Card.SessionId)
		},
		"submitted": func(f *secretWakeAcceptanceFixture, rec secretrequest.Record) error {
			values := map[string]string{"username": j1CardUsername, "password": j1CardPassword}
			_, err := f.al.SecretRequests().Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
			return err
		},
	} {
		t.Run(state, func(t *testing.T) {
			f := newSecretWakeAcceptanceFixture(t, false, false)
			cards := f.al.SecretRequests()
			ctx := tools.WithToolContext(context.Background(), "webchat", "acceptance-chat")
			ctx = tools.WithTranscriptSessionID(tools.WithAgentID(ctx, "omnipus"), f.root)
			res := tools.NewRequestSecretTool(func() *secretrequest.Registry { return cards }, nil).Execute(ctx,
				map[string]any{"website": j1CardSite, "purpose": j1CardPurpose})
			require.False(t, res.IsError, res.ForLLM)

			meta, err := f.al.GetSessionStore().GetMeta(f.root)
			require.NoError(t, err)
			open := cards.Snapshot(meta.Owner, f.root)
			require.Len(t, open, 1)
			rec, err := cards.Get(open[0].RequestId, meta.Owner)
			require.NoError(t, err)
			require.Equal(t, "Secret request pending (request_id="+rec.Card.RequestId+"). Wait for the person to submit or "+
				"cancel the secure card. You are told only when they submit it. If they write to you instead, the card may be "+
				"closed already, so don't say that it is still open.", res.ForLLM)

			require.NoError(t, end(f, rec))
			require.Equal(t, state, cards.Snapshot(meta.Owner, f.root)[0].State)
			if state == "submitted" {
				require.Contains(t, f.takeWake(t, rec.Card.RequestId).Content, "was submitted")
				return
			}
			f.requireNoSecretWake(t, rec.Card.RequestId)
			require.Empty(t, f.provider.calls(f.root), "no turn starts")
		})
	}
}
