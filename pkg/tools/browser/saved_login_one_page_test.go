package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// onePageSite serves a website that keeps its name in the local storage. /first
// and /second are two pages of it.
func onePageSite(t *testing.T, name string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<!doctype html><html><body><p id=%q>%s</p>
<script>localStorage.setItem('kept', %q);</script></body></html>`, r.URL.Path[1:], name, name)
	}))
	t.Cleanup(server.Close)
	return server
}

// A saved login belongs to one page. When the page goes on to another one between
// two reads, nothing is saved: neither under the name of the first website nor in
// place of the copy that is there.
func TestSavedLogin_PageGoesOnBetweenTheReads_NothingIsSaved(t *testing.T) {
	shop, other := onePageSite(t, "shop"), onePageSite(t, "other")
	store := j6UnlockStore(t)
	registry, events := j5LoginRegistry(t, store, tools.LoginUsable, true)
	t.Cleanup(func() { beforeReading = nil })
	save := func(name string) *tools.ToolResult {
		return j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "save", "name": name})
	}
	kept := func(name string) (string, error) {
		_, contents, err := credentials.NewSavedLogins(store).Read(testWorkspaceID, "agent-a", name)
		return string(contents), err
	}
	// goOn makes the open page go to another address just before that is read.
	goOn := func(before, to string) *int {
		went := new(int)
		beforeReading = func(page context.Context, next string) {
			if next != before {
				return
			}
			*went++
			require.NoError(t, runTab(page,
				evaluateScript(fmt.Sprintf(`location.assign(%q)`, to), nil),
				tabStep(chromedp.WaitVisible(chromedp.CSS("#second"))),
			), "the page goes on")
		}
		return went
	}

	parityNavigate(t, registry, shop.URL+"/first")
	res := save("old")
	require.False(t, res.IsError, "a page that stays is saved; got: %s", res.ForLLM)
	copied, err := kept("old")
	require.NoError(t, err)
	require.Contains(t, copied, "shop", "the copy holds the storage of the website")
	require.Equal(t, 1, j5CountEvents(t, events, audit.EventBrowserLoginSaved))

	for _, row := range []struct{ name, before, to string }{
		{"another website before the storage", storageLocal, other.URL + "/second"},
		{"another website before the cookies", storageCookies, other.URL + "/second"},
		{"another website before the database", storageDatabase, other.URL + "/second"},
		{"another page of the website before the cookies", storageCookies, shop.URL + "/second"},
	} {
		for _, name := range []string{"old", "new"} {
			t.Run(row.name+", "+name, func(t *testing.T) {
				beforeReading = nil
				parityNavigate(t, registry, shop.URL+"/first")
				went := goOn(row.before, row.to)
				saved := save(name)
				require.Equal(t, 1, *went, "the page went on during the save")
				require.True(t, saved.IsError, "the page changed; got: %s", saved.ForLLM)
				require.Equal(t, "browser_login: the open page changed while its login was being read. Nothing was saved.", saved.ForLLM)

				now, err := kept("old")
				require.NoError(t, err)
				require.Equal(t, copied, now, "the copy that is there stays as it is")
				_, err = kept("new")
				require.ErrorIs(t, err, credentials.ErrNoSavedLogin)
				require.Equal(t, 1, j5CountEvents(t, events, audit.EventBrowserLoginSaved), "no save is recorded")
			})
		}
	}

	// Another page of the same website before the first read: everything is read
	// from that one page.
	beforeReading = nil
	parityNavigate(t, registry, shop.URL+"/first")
	went := goOn(storageLocal, shop.URL+"/second")
	res = save("new")
	require.Equal(t, 1, *went, "the page went on during the save")
	require.False(t, res.IsError, "all of it belongs to one page; got: %s", res.ForLLM)
}
