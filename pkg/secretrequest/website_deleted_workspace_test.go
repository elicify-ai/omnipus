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

// A login card of a deleted workspace saves nothing and says so. The person can
// still cancel it.
func TestWebsiteLoginCard_DeletedWorkspaceSavesNothing(t *testing.T) {
	e := j2CardNewEnv(t)
	t.Setenv("OMNIPUS_HOME", e.env.home)
	session := e.j2CardSession(t, j1ListingAgentID)
	rec, err := e.registry.Create(context.Background(), session, j1ListingAgentID, "chat", "test", Input{Website: j2CardSite, Purpose: "sign in"})
	require.NoError(t, err)

	require.NoError(t, os.Remove(filepath.Join(e.env.home, "workspaces", j1ListingWsID+".json")))
	values := map[string]string{"username": j2CardUsername, "password": j2CardPassword}
	_, err = e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
	var refused *RequestError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, http.StatusBadRequest, refused.Status)
	require.Equal(t, "The workspace of this card no longer exists, so nothing was saved.", refused.Message)
	require.Nil(t, refused.State, "the person sees the message, not only a state")
	inventory, err := e.store.CardInventory()
	require.NoError(t, err)
	require.Empty(t, inventory)

	cancel := gen.SecretSubmitRequestCancel(true)
	got, err := e.registry.Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Cancel: &cancel})
	require.NoError(t, err)
	require.Equal(t, "cancelled", got.Card.State)
}
