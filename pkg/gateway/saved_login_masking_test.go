package gateway

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// A login that was saved before the program started is masked from the start,
// without a card in this run.
func TestSavedLogin_MaskedAfterARestart(t *testing.T) {
	const password = "Restart-Pass!42"
	const text = `an alert dialog saying "You typed ` + password + ` here"`
	home, configPath := writeBootWebRolesConfig(t)

	before := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, credentials.Unlock(before))
	_, err := before.CommitCard("earlier-login", "earlier-chat", []credentials.CardValue{{
		BaseName: "earlier_login",
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, WorkspaceID: "workspace-a", AgentID: "agent-a",
			Site: "https://shop.example", Label: "Main account", Field: "password",
		},
		Value: password, Username: "person@shop.example",
	}}, time.Now())
	require.NoError(t, err)
	before.Close()
	require.Contains(t, config.DefaultConfig().FilterSensitiveData(text), password, "nothing is masked before the start")

	cfg, _, store, err := bootCredentials(home, configPath)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	require.Equal(t, `an alert dialog saying "You typed [FILTERED] here"`, cfg.FilterSensitiveData(text))
}
