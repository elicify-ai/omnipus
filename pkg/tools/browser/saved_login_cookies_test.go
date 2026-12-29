package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/security"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	pkgsecurity "github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The browser opens on a start page that sets a cookie of its own, on the same host
// but another port. A website on this host gets that cookie too, so it is saved with
// the login, and loading must work with it.
func TestSavedLogin_LoadsWithACookieFromAnotherPortOfTheHost(t *testing.T) {
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "startpage=1; Path=/; Max-Age=86400; SameSite=Strict")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Start</title>"))
	}))
	t.Cleanup(start.Close)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/signin" {
			w.Header().Set("Set-Cookie", "sid=1; Path=/; HttpOnly; SameSite=Lax")
			_, _ = w.Write([]byte("<!doctype html><script>localStorage.setItem('tok', '1')</script>"))
			return
		}
		who := "Not signed in"
		if c, err := r.Cookie("sid"); err == nil && c.Value == "1" {
			who = "Hello Mia"
		}
		_, _ = w.Write([]byte("<!doctype html><title>" + who + "</title>"))
	}))
	t.Cleanup(site.Close)
	onLocalhost := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost", 1) }
	siteURL := onLocalhost(site.URL)

	registry := tools.NewToolRegistry()
	store := j6UnlockStore(t)
	registerToolsForTestAs(t, registry, parityCfg(t), pkgsecurity.NewSSRFChecker([]string{"127.0.0.1", "localhost"}),
		func(mgr *BrowserManager) ManagerResolver {
			return &j5LoginResolver{fixedResolver: newFixedResolver(mgr), store: store, use: tools.LoginUsable, mayAsk: true}
		})
	login := func(action string) *tools.ToolResult {
		args := map[string]any{"action": action}
		if action != "clear" {
			args["name"] = "shop"
		}
		return j5ExecAsAgent(t, registry, "agent-a", "browser_login", args)
	}
	title := func() any {
		res := j5ExecAsAgent(t, registry, "agent-a", "browser_navigate", map[string]any{"url": siteURL + "/account"})
		require.False(t, res.IsError, "got: %s", res.ForLLM)
		return decodeJSON(t, res.ForLLM)["title"]
	}

	for _, address := range []string{onLocalhost(start.URL) + "/", siteURL + "/signin"} {
		res := j5ExecAsAgent(t, registry, "agent-a", "browser_navigate", map[string]any{"url": address})
		require.False(t, res.IsError, "got: %s", res.ForLLM)
	}
	res := login("save")
	require.False(t, res.IsError, "got: %s", res.ForLLM)
	require.EqualValues(t, 2, decodeJSON(t, res.ForLLM)["cookies"], "premise: the start page's cookie is saved too")

	// While signed in, and again after a sign-out.
	for _, first := range []string{"", "clear"} {
		if first != "" {
			res = login(first)
			require.False(t, res.IsError, "got: %s", res.ForLLM)
			require.Equal(t, "Not signed in", title())
		}
		res = login("load")
		require.False(t, res.IsError, "got: %s", res.ForLLM)
		require.EqualValues(t, 3, decodeJSON(t, res.ForLLM)["entries_loaded"], "two cookies and one storage entry")
		require.Equal(t, "Hello Mia", title())
	}
}

// Loading gives back the cookies of an https website exactly as they were, also when
// one of them was set over http: a secure one stays secure and no other becomes so,
// and what belongs to one host doesn't reach its sub-sites.
func TestSavedLogin_CookiesComeBackAsTheyWere(t *testing.T) {
	sent := make(chan []string, 8)
	handler := func(set ...string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/set":
				w.Header()["Set-Cookie"] = set
			case "/sent":
				names := make([]string, 0, len(r.Cookies()))
				for _, c := range r.Cookies() {
					names = append(names, c.Name)
				}
				slices.Sort(names)
				sent <- names
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!doctype html>"))
		})
	}
	secure := httptest.NewTLSServer(handler(
		"host=1; Path=/; Secure; HttpOnly; SameSite=Lax",
		"plain=1; Path=/",
		"__Host-id=1; Path=/; Secure; SameSite=Strict",
		"shared=1; Path=/; Secure; Domain=shop.localhost; Max-Age=86400",
	))
	t.Cleanup(secure.Close)
	insecure := httptest.NewServer(handler("old=1; Path=/; Max-Age=86400"))
	t.Cleanup(insecure.Close)
	at := func(server *httptest.Server, host string) string {
		u, err := url.Parse(server.URL)
		require.NoError(t, err)
		return u.Scheme + "://" + host + ":" + u.Port()
	}
	site := at(secure, "shop.localhost")

	for name, tc := range map[string]struct {
		setAt []string
		names []string
	}{
		"set over https":        {[]string{site}, []string{"__Host-id", "host", "plain", "shared"}},
		"one of them over http": {[]string{site, at(insecure, "shop.localhost")}, []string{"__Host-id", "host", "old", "plain", "shared"}},
	} {
		t.Run(name, func(t *testing.T) {
			mgr, err := NewBrowserManager(parityCfg(t),
				pkgsecurity.NewSSRFChecker([]string{"127.0.0.1", "shop.localhost", "sub.shop.localhost"}))
			require.NoError(t, err)
			t.Cleanup(mgr.Shutdown)
			session, err := mgr.Session(testSessionID)
			require.NoError(t, err)
			tab, cancel := context.WithTimeout(session, 30*time.Second)
			defer cancel()
			require.NoError(t, runTab(tab, newTabCommand(security.SetIgnoreCertificateErrors,
				security.SetIgnoreCertificateErrorsParams{Ignore: true})))
			open := func(address string) {
				t.Helper()
				require.NoError(t, chromedp.Do(tab, chromedp.Navigate(address)))
			}
			requireSent := func(names []string, address string) {
				t.Helper()
				open(address + "/sent")
				require.Equal(t, names, <-sent, "sent to %s", address)
			}
			for _, address := range tc.setAt {
				open(address + "/set")
			}
			open(site + "/")
			saved, _, err := readSite(tab, site)
			require.NoError(t, err)
			requireSent(tc.names, site)
			requireSent([]string{"shared"}, at(secure, "sub.shop.localhost"))
			contents, err := json.Marshal(saved)
			require.NoError(t, err)
			require.NoError(t, signOutOf(tab, site))
			requireSent([]string{}, site)

			var stored siteState
			require.NoError(t, json.Unmarshal(contents, &stored))
			err = onHiddenPage(tab, tab, site, func(page context.Context) error {
				_, _, loadErr := replaceSite(page, &stored, time.Now())
				return loadErr
			})
			require.NoError(t, err)

			now, err := siteCookies(tab, site)
			require.NoError(t, err)
			require.ElementsMatch(t, inWholeSeconds(saved.Cookies), inWholeSeconds(now))
			requireSent(tc.names, site)
			requireSent([]string{"shared"}, at(secure, "sub.shop.localhost"))
		})
	}
}

// inWholeSeconds copies the cookies without the fractions of a second in their end
// time, which don't survive the way through Chrome exactly.
func inWholeSeconds(cookies []*network.Cookie) []network.Cookie {
	all := make([]network.Cookie, 0, len(cookies))
	for _, c := range cookies {
		rounded := *c
		rounded.Expires = float64(int64(c.Expires))
		all = append(all, rounded)
	}
	return all
}
