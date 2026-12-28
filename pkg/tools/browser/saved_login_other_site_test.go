package browser

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Saving under a name that is taken replaces the copy of the same website only. The
// two websites here differ in the port alone.
func TestSavedLogin_ANameBelongsToOneWebsite(t *testing.T) {
	shop, other := onePageSite(t, "shop"), onePageSite(t, "other")
	registry, events := j5LoginRegistry(t, j6UnlockStore(t), tools.LoginUsable, true)
	login := func(action, name string) *tools.ToolResult {
		return j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": action, "name": name})
	}
	saved := func(name, site string, replaced bool) {
		t.Helper()
		res := login("save", name)
		require.False(t, res.IsError, "got: %s", res.ForLLM)
		result := decodeJSON(t, res.ForLLM)
		require.Equal(t, replaced, result["replaced"])
		require.Equal(t, []any{site}, result["sites"])
	}
	loads := func(name, site string) {
		t.Helper()
		res := login("load", name)
		require.False(t, res.IsError, "got: %s", res.ForLLM)
		require.Equal(t, []any{site}, decodeJSON(t, res.ForLLM)["sites"])
	}

	parityNavigate(t, registry, shop.URL+"/first")
	saved("main", shop.URL, false)

	parityNavigate(t, registry, other.URL+"/first")
	refused := login("save", "main")
	require.True(t, refused.IsError, "another website has this name; got: %s", refused.ForLLM)
	require.Equal(t, fmt.Sprintf("browser_login: the name \"main\" is already used for a saved login of %s. "+
		"Nothing was saved. Use another name.", shop.URL), refused.ForLLM)
	require.Equal(t, 1, j5CountEvents(t, events, audit.EventBrowserLoginSaved), "a refused save is not recorded as one")
	loads("main", shop.URL)
	saved("second", other.URL, false)

	parityNavigate(t, registry, shop.URL+"/second")
	saved("main", shop.URL, true)
	loads("main", shop.URL)
	loads("second", other.URL)
}
