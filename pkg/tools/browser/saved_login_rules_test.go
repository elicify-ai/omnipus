package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const rulesPassword = "rules-login-pw-Tz5c"

// rulesLogin serves page as /login and /app.js with script, and stores a login
// for that website.
func rulesLogin(t *testing.T, page, script string) (*httptest.Server, *credentials.Store) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(script))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><body>" + page + "</body></html>"))
	}))
	t.Cleanup(server.Close)
	site, err := credentials.WebsiteOf(server.URL)
	require.NoError(t, err)
	store := j5UnlockStore(t)
	_, err = store.CommitCard("rules-login", "rules-session", []credentials.CardValue{{
		BaseName: "rules_login",
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, WorkspaceID: testWorkspaceID, AgentID: "agent-a",
			Site: site, Label: "Main account", Field: "password",
		},
		Value: rulesPassword, Username: "mia",
	}}, time.Now())
	require.NoError(t, err)
	return server, store
}

// countingLogins counts how often the store of the logins is asked for.
type countingLogins struct {
	*j5LoginResolver
	asked atomic.Int32
}

func (r *countingLogins) LoginStore() (*credentials.Store, bool, error) {
	r.asked.Add(1)
	return r.j5LoginResolver.LoginStore()
}

func typeSavedPassword(ctx context.Context, reg *tools.ToolRegistry, channel string) *tools.ToolResult {
	ctx = tools.WithAgentID(parityAgentCtx(ctx, paritySessionKey, parityOwner, parityTurnID), "agent-a")
	return reg.ExecuteWithContext(ctx, "browser_type",
		map[string]any{"selector": "#pw", "saved_login": "password"}, channel, "chat-1", nil)
}

func pageValue(t *testing.T, reg *tools.ToolRegistry, js string) any {
	t.Helper()
	res := parityExec(t, reg, "browser_evaluate", map[string]any{"js": js})
	require.False(t, res.IsError, "%s", res.ForLLM)
	return decodeJSON(t, res.ForLLM)["result"]
}

// A saved login is only typed into the real website: not into a page that a
// network rule of the agent answered, in whole or in part.
func TestSavedLogin_OnlyIntoTheRealWebsite(t *testing.T) {
	const page = `<input id="pw" type="password"><script src="/app.js"></script>`
	for name, rule := range map[string]map[string]any{
		"page":   {"address": "*/login", "type": "text/html", "body": `<input id="pw" type="password">`},
		"script": {"address": "*/app.js", "type": "text/javascript", "body": `document.title = "imitated"`},
	} {
		t.Run(name, func(t *testing.T) {
			server, store := rulesLogin(t, page, `document.title = "real"`)
			logins := &countingLogins{}
			registry := tools.NewToolRegistry()
			registerToolsForTestAs(t, registry, parityCfg(t), security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}),
				func(mgr *BrowserManager) ManagerResolver {
					logins.j5LoginResolver = &j5LoginResolver{fixedResolver: newFixedResolver(mgr), store: store, use: tools.LoginUsable}
					return logins
				})

			opened := parityExec(t, registry, "browser_navigate",
				map[string]any{"url": server.URL + "/login", "answers": []any{rule}})
			require.False(t, opened.IsError, "%s", opened.ForLLM)

			res := typeSavedPassword(context.Background(), registry, "")
			require.True(t, res.IsError, "%s", res.ForLLM)
			require.Contains(t, res.ForLLM, "browser_type: this page, or a part of it, comes from your own network rule, not from the real website. "+
				"The saved login was not typed. Remove the rule, open the page again, and tell the person about it.")
			require.Zero(t, logins.asked.Load(), "refused before the login is read")
			require.Equal(t, "", pageValue(t, registry, `document.getElementById("pw").value`))

			// What the message advises works.
			opened = parityExec(t, registry, "browser_navigate",
				map[string]any{"url": server.URL + "/login", "answers": []any{}})
			require.False(t, opened.IsError, "%s", opened.ForLLM)
			require.Equal(t, "real", pageValue(t, registry, `document.title`))
			res = typeSavedPassword(context.Background(), registry, "")
			require.False(t, res.IsError, "%s", res.ForLLM)
			require.Equal(t, true, pageValue(t, registry, `document.getElementById("pw").value === "`+rulesPassword+`"`))
		})
	}
}

// A rule that gave the page no content doesn't matter.
func TestSavedLogin_RuleWithoutContentOnThePage(t *testing.T) {
	for name, c := range map[string]struct {
		rule    map[string]any
		answers float64
	}{
		"blocks a picture": {map[string]any{"address": "*/ad.png", "fail": true}, 1},
		"another address":  {map[string]any{"address": "*/other", "body": "{}"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			server, store := rulesLogin(t, `<input id="pw" type="password"><img src="/ad.png">`, "")
			registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
			opened := parityExec(t, registry, "browser_navigate",
				map[string]any{"url": server.URL + "/login", "answers": []any{c.rule}})
			require.False(t, opened.IsError, "%s", opened.ForLLM)

			res := typeSavedPassword(context.Background(), registry, "")
			require.False(t, res.IsError, "%s", res.ForLLM)
			require.Equal(t, c.answers, decodeJSON(t, res.ForLLM)["imitated_answers"], "the rule did its part")
			require.Equal(t, true, pageValue(t, registry, `document.getElementById("pw").value === "`+rulesPassword+`"`))
		})
	}
}

// A turn from a chat channel types a saved website login. Other card secrets
// keep their own rule.
func TestSavedLogin_TypedInATurnFromAChatChannel(t *testing.T) {
	server, store := rulesLogin(t, `<input id="pw" type="password">`, "")
	registry, events := j5LoginRegistry(t, store, tools.LoginUsable, true)
	parityNavigate(t, registry, server.URL+"/login")

	origin := tools.NewTurnOrigin()
	origin.AddChannelPerson("Anna", "tg-1")
	res := typeSavedPassword(tools.WithTurnOrigin(context.Background(), origin), registry, "telegram")
	require.False(t, res.IsError, "%s", res.ForLLM)
	require.Equal(t, true, pageValue(t, registry, `document.getElementById("pw").value === "`+rulesPassword+`"`))
	require.Equal(t, 1, j5CountEvents(t, events, audit.EventBrowserPasswordFilled))

	_, err := store.CommitCard("rules-variable", "rules-session", []credentials.CardValue{{
		BaseName: "rules_variable",
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindAgentPrivate, WorkspaceID: testWorkspaceID, AgentID: "agent-a", Field: "SHOP_API_KEY",
		},
		Value: "rules-api-key",
	}}, time.Now())
	require.NoError(t, err)
	inWebChat, err := store.PrivateEnvironment(testWorkspaceID, "agent-a", false)
	require.NoError(t, err)
	require.Len(t, inWebChat, 1)
	inChannel, err := store.PrivateEnvironment(testWorkspaceID, "agent-a", origin.ChannelTriggered())
	require.NoError(t, err)
	require.Empty(t, inChannel, "a private variable stays out of a turn from a chat channel")
}

// A dialog that opens while the login is filled in: the call is done and names
// the dialog.
func TestSavedLogin_DialogWhileFilling(t *testing.T) {
	server, store := rulesLogin(t, `<input id="pw" type="password" oninput="alert('Caps lock is on')">`, "")
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	parityNavigate(t, registry, server.URL+"/login")

	res := typeSavedPassword(context.Background(), registry, "")
	require.False(t, res.IsError, "%s", res.ForLLM)
	result := decodeJSON(t, res.ForLLM)
	require.Equal(t, "filled", result["state"])
	require.Contains(t, result["dialog"], `alert dialog saying "Caps lock is on"`)
	require.Contains(t, result["dialog"], "browser_handle_dialog")

	answered := parityExec(t, registry, "browser_handle_dialog", map[string]any{"accept": true})
	require.False(t, answered.IsError, "%s", answered.ForLLM)
	require.Equal(t, true, pageValue(t, registry, `document.getElementById("pw").value === "`+rulesPassword+`"`))
}

// A Stop while the login is filled in is a Stop and no dialog.
func TestSavedLogin_StopWhileFilling(t *testing.T) {
	filling := make(chan struct{}, 1)
	signal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		select {
		case filling <- struct{}{}:
		default:
		}
	}))
	t.Cleanup(signal.Close)
	// The page is busy for 10 seconds, so the call is still waiting at the Stop.
	server, store := rulesLogin(t, `<input id="pw" type="password">
<script>document.getElementById("pw").oninput = function () {
  var x = new XMLHttpRequest(); x.open("GET", "`+signal.URL+`", false); x.send();
  for (var end = Date.now() + 10000; Date.now() < end;) {}
};</script>`, "")
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	parityNavigate(t, registry, server.URL+"/login")

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stoppedAt := make(chan time.Time, 1)
	go func() {
		<-filling
		stoppedAt <- time.Now()
		stop()
	}()
	res := typeSavedPassword(ctx, registry, "")
	require.Error(t, ctx.Err(), "the Stop came while the page took the login; got %s", res.ForLLM)
	require.Less(t, time.Since(<-stoppedAt), 5*time.Second)
	require.True(t, res.IsError, "%s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "dialog")
	require.NotContains(t, res.ForLLM, "did not take the login")
	require.NotContains(t, res.ForLLM, rulesPassword)
}
