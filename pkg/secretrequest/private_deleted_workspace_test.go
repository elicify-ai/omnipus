// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// A card for an agent's private API key saves it while the workspace exists. Of a
// deleted workspace it saves nothing and says so, like a login card, and stays open
// for the person to cancel.
func TestPrivateVariableCard_DeletedWorkspaceSavesNothing(t *testing.T) {
	const value = "sk-test-0001-key"
	for _, deleted := range []bool{false, true} {
		name := "workspace there"
		if deleted {
			name = "workspace deleted"
		}
		t.Run(name, func(t *testing.T) {
			e := j2CardNewEnv(t)
			rec, err := e.registry.Create(context.Background(), e.j2CardSession(t, "mia"), "mia", "chat", "",
				Input{Variable: "SHOP_API_KEY", Purpose: "read the orders"})
			require.NoError(t, err)
			if deleted {
				require.NoError(t, os.Remove(filepath.Join(e.env.home, "workspaces", j1ListingWsID+".json")))
			}

			values := map[string]string{"value": value}
			got, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
			inventory, readErr := e.store.CardInventory()
			require.NoError(t, readErr)
			if !deleted {
				require.NoError(t, err)
				require.Equal(t, "submitted", got.Card.State)
				require.Len(t, inventory, 1)
				stored, storedErr := e.store.Get(got.Card.ReferenceNames[0])
				require.NoError(t, storedErr)
				require.Equal(t, value, stored)
				return
			}
			var refused *RequestError
			require.ErrorAs(t, err, &refused)
			require.Equal(t, http.StatusBadRequest, refused.Status)
			require.Equal(t, "The workspace of this card no longer exists, so nothing was saved.", refused.Message)
			require.Nil(t, refused.State, "the person sees the message, not only a state")
			require.Empty(t, inventory)
			open, err := e.registry.Get(rec.Card.RequestId, rec.Owner)
			require.NoError(t, err)
			require.Equal(t, "pending", open.Card.State)

			cancel := gen.SecretSubmitRequestCancel(true)
			got, err = e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
			require.NoError(t, err)
			require.Equal(t, "cancelled", got.Card.State)
		})
	}
}
