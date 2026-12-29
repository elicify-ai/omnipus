// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// A login card has two fields and one place in the store. It must not keep the
// secure cards of the whole installation from working after a restart, in
// whatever state it was saved.
func TestWebsiteLogin_Card_SurvivesARestart(t *testing.T) {
	for name, end := range map[string]string{"open": "interrupted", "saved": "submitted", "stopped": "stopped"} {
		t.Run(name, func(t *testing.T) {
			e := j2CardNewEnv(t)
			sid := e.j2CardSession(t, "mia")
			rec, err := e.registry.Create(context.Background(), sid, "mia", "chat", "", Input{Purpose: j2CardPurpose, Website: j2CardSite})
			require.NoError(t, err)
			switch name {
			case "saved":
				e.j2CardSubmit(t, rec)
			case "stopped":
				require.NoError(t, e.registry.Stop(sid))
			}

			boot := NewRegistry(e.registry.opts)
			require.NoError(t, boot.Recover())
			got, err := boot.Get(rec.Card.RequestId, rec.Owner)
			require.NoError(t, err)
			require.Equal(t, end, got.Card.State)

			other := e.j2CardSession(t, "mia")
			_, err = boot.Create(context.Background(), other, "mia", "chat", "", Input{Purpose: j2CardPurpose, Website: j2CardSite})
			require.NoError(t, err, "a new card is possible after the restart")
		})
	}
}
