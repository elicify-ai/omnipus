package browser

// page_storage.go: the signed-in state of a website in the browser, that is its
// cookies and its local storage: read it, remove it, put it back.
//
// Only a page of the website can reach its local storage. For a website that is
// not open, a hidden page of it is used. Omnipus answers that page itself, so
// the website hears nothing of it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

const (
	// maxSavedLoginBytes is how large a saved login may be.
	maxSavedLoginBytes = 5 * 1000 * 1000
	// hiddenPageTimeout is the time a hidden page gets to open and to do its work.
	hiddenPageTimeout = 15 * time.Second
	// signOutTimeout is the time for signing out after a load that failed.
	signOutTimeout = 15 * time.Second
)

// errPageChanged: another page came while the state was read.
var errPageChanged = errors.New("the open page changed while its login was being read")

// errSiteTooLarge: the site holds more than a saved login may.
var errSiteTooLarge = errors.New("browser: the login of the site is too large")

// siteState is the signed-in state of one website.
type siteState struct {
	Site    string            `json:"site"`
	Cookies []*network.Cookie `json:"cookies"`
	// Storage is the local storage as JSON text, a list of pairs of key and
	// value. It stays the text the page wrote: values can hold characters that
	// Go can't keep.
	Storage string `json:"storage"`
	Entries int    `json:"entries"`
}

// pageLoadedJS says when the page was loaded. No two pages of a tab have the same
// answer, also when they have the same address.
const pageLoadedJS = `performance.timeOrigin`

// readStorageJS returns the local storage of the page and, from the same moment,
// which page it is. A storage over the limit is not returned: each character
// takes at least one byte.
const readStorageJS = `(function(limit) {
  var pairs = [], size = 0, page = {at: (` + pageSiteJS + `)(), loaded: ` + pageLoadedJS + `};
  for (var i = 0; i < localStorage.length; i++) {
    var key = localStorage.key(i), value = localStorage.getItem(key);
    size += key.length + value.length;
    if (size > limit) { page.tooLarge = true; return page; }
    pairs.push([key, value]);
  }
  page.entries = pairs.length;
  page.storage = JSON.stringify(pairs);
  return page;
})(%d)`

// readSite reads the state of the website whose page ctx reaches. loaded is for
// pageStayed: only with it does the whole state belong to one page.
func readSite(ctx context.Context, site string) (state *siteState, loaded float64, err error) {
	state = &siteState{Site: site}
	readingNext(ctx, storageLocal)
	var in struct {
		At       string  `json:"at"`
		Loaded   float64 `json:"loaded"`
		TooLarge bool    `json:"tooLarge"`
		Entries  int     `json:"entries"`
		Storage  string  `json:"storage"`
	}
	if readErr := runTab(ctx, evaluateScript(fmt.Sprintf(readStorageJS, maxSavedLoginBytes), &in)); readErr != nil {
		return nil, 0, fmt.Errorf("the local storage could not be read: %w", readErr)
	}
	if at, _ := asSite(in.At); at != site {
		return nil, 0, errPageChanged
	}
	if in.TooLarge {
		return nil, 0, errSiteTooLarge
	}
	state.Entries, state.Storage = in.Entries, in.Storage
	readingNext(ctx, storageCookies)
	if state.Cookies, err = siteCookies(ctx, site); err != nil {
		return nil, 0, err
	}
	return state, in.Loaded, nil
}

// pageStayed returns an error unless the page that was loaded at this moment is
// still the open one.
func pageStayed(ctx context.Context, loaded float64) error {
	var now float64
	if err := runTab(ctx, evaluateScript(pageLoadedJS, &now)); err != nil {
		return fmt.Errorf("the open page did not answer: %w", err)
	}
	if now != loaded {
		return errPageChanged
	}
	return nil
}

// usesDatabase reports whether the page's site has a database in the browser
// (IndexedDB), which a saved login doesn't cover.
func usesDatabase(ctx context.Context) (bool, error) {
	readingNext(ctx, storageDatabase)
	var uses bool
	err := runTab(ctx, evaluateScript(
		`indexedDB.databases().then(function(all) { return all.length > 0; })`, &uses, chromedp.EvalAwaitPromise))
	return uses, err
}

// siteCookies returns all cookies the browser sends to the site, whatever their
// path.
func siteCookies(ctx context.Context, site string) ([]*network.Cookie, error) {
	browser, contextID, err := browserOf(ctx)
	if err != nil {
		return nil, err
	}
	r, err := cdp.Call(ctx, browser, storage.GetCookies, storage.GetCookiesParams{BrowserContextID: contextID})
	if err != nil {
		return nil, fmt.Errorf("the cookies could not be read: %w", err)
	}
	return slices.DeleteFunc(r.Cookies, func(c *network.Cookie) bool {
		return !cookieReaches(site, c.Domain) || c.PartitionKeyOpaque
	}), nil
}

func browserOf(ctx context.Context) (*chromedp.Browser, cdp.BrowserContextID, error) {
	c := chromedp.FromContext(ctx)
	if c == nil || c.Browser == nil {
		return nil, "", errors.New("browser: no connected browser")
	}
	return c.Browser, c.BrowserContextID, nil
}

const (
	storageLocal    = "local_storage"
	storageDatabase = "indexeddb"
	storageCookies  = "cookies"
)

// signOutOf removes the site's cookies, its local storage and its database,
// where some sites keep their login. page is any page of the browser.
func signOutOf(page context.Context, site string) error {
	if err := removeCookies(page, site); err != nil {
		return err
	}
	return removeStorage(page, site, storageLocal+","+storageDatabase)
}

// stepFailed names a step that failed. The words of the browser or of the page
// stay out: they could repeat a part of the login.
func stepFailed(page context.Context, what string) error {
	if page.Err() != nil {
		return errors.New(what + " in time")
	}
	return errors.New(what)
}

func removeCookies(page context.Context, site string) error {
	cookies, err := siteCookies(page, site)
	if err != nil {
		return err
	}
	for _, c := range cookies {
		if err := runTab(page, newTabCommand(network.DeleteCookies, network.DeleteCookiesParams{
			Name: c.Name, Domain: c.Domain, Path: c.Path, PartitionKey: c.PartitionKey,
		})); err != nil {
			return stepFailed(page, "a cookie could not be removed")
		}
	}
	return nil
}

func removeStorage(page context.Context, site, kinds string) error {
	if err := runTab(page, newTabCommand(storage.ClearDataForOrigin, storage.ClearDataForOriginParams{
		Origin: site, StorageTypes: kinds,
	})); err != nil {
		return stepFailed(page, "the site's storage could not be removed")
	}
	return nil
}

// cookieToSet makes the cookie as it was. It names no address: a cookie can come
// from another port of the host or from http, and with an address that doesn't fit,
// Chrome refuses all cookies. A domain without a dot in front stays a single host.
func cookieToSet(c *network.Cookie) *network.CookieParam {
	set := &network.CookieParam{
		Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Secure: c.Secure, HTTPOnly: c.HTTPOnly,
		SameSite: c.SameSite, Priority: c.Priority, SourceScheme: c.SourceScheme, SourcePort: c.SourcePort,
		PartitionKey: c.PartitionKey,
	}
	if !c.Session {
		set.Expires = cdp.TimeSinceEpoch(c.Expires)
	}
	return set
}

// writeStorageJS puts the saved entries into the local storage of the page.
const writeStorageJS = `(function(saved) {
  JSON.parse(saved).forEach(function(pair) { localStorage.setItem(pair[0], pair[1]); });
})(%s)`

// replaceSite signs the browser out of the site and puts a saved state there.
// The old state is gone before the first new entry comes, so there is never a
// mix of two logins. page is a page of the site. It returns how many entries it
// put there and how many cookies had expired.
func replaceSite(page context.Context, state *siteState, now time.Time) (loaded, expired int, err error) {
	// The page itself empties the storage: only then is it certain that this
	// happens before the page writes.
	if err := runTab(page, evaluateScript(`localStorage.clear()`, nil)); err != nil {
		return 0, 0, stepFailed(page, "the local storage could not be removed")
	}
	if err := removeStorage(page, state.Site, storageDatabase); err != nil {
		return 0, 0, err
	}
	if err := removeCookies(page, state.Site); err != nil {
		return 0, 0, err
	}

	var cookies []*network.CookieParam
	for _, c := range state.Cookies {
		if !c.Session && c.Expires <= float64(now.Unix()) {
			expired++
			continue
		}
		cookies = append(cookies, cookieToSet(c))
	}
	if len(cookies) > 0 {
		if err := runTab(page, newTabCommand(network.SetCookies, network.SetCookiesParams{Cookies: cookies})); err != nil {
			return 0, expired, stepFailed(page, "the cookies could not be set")
		}
	}
	if hook := betweenCookiesAndStorage; hook != nil {
		if err := hook(); err != nil {
			return 0, expired, err
		}
	}
	if state.Entries > 0 {
		saved, err := json.Marshal(state.Storage)
		if err != nil {
			return 0, expired, err
		}
		if err := runTab(page, evaluateScript(fmt.Sprintf(writeStorageJS, saved), nil)); err != nil {
			return 0, expired, stepFailed(page, "the local storage could not be written")
		}
	}
	return len(cookies) + state.Entries, expired, nil
}

// holdsAnyOf reports whether the browser still has something of a saved state.
// It looks for the names of the entries: sites renew the values all the time.
func holdsAnyOf(tab, call context.Context, state *siteState) (bool, error) {
	cookies, err := siteCookies(tab, state.Site)
	if err != nil {
		return false, err
	}
	for _, now := range cookies {
		if slices.ContainsFunc(state.Cookies, func(saved *network.Cookie) bool {
			return saved.Name == now.Name && saved.Domain == now.Domain && saved.Path == now.Path
		}) {
			return true, nil
		}
	}
	if state.Entries == 0 {
		return false, nil
	}
	saved, err := json.Marshal(state.Storage)
	if err != nil {
		return false, err
	}
	var holds bool
	err = onHiddenPage(tab, call, state.Site, func(page context.Context) error {
		return runTab(page, evaluateScript(fmt.Sprintf(
			`JSON.parse(%s).some(function(pair) { return localStorage.getItem(pair[0]) !== null; })`, saved), &holds))
	})
	return holds, err
}

// sharedDomains names the domains whose cookies also reach the site's sub-sites.
func sharedDomains(cookies []*network.Cookie) []string {
	var domains []string
	for _, c := range cookies {
		if strings.HasPrefix(c.Domain, ".") && !slices.Contains(domains, c.Domain) {
			domains = append(domains, c.Domain)
		}
	}
	slices.Sort(domains)
	return domains
}

// betweenCookiesAndStorage lets a test break off a load in the middle. It is
// nil in the program.
var betweenCookiesAndStorage func() error

// beforeReading lets a test open another page between two reads of a login. next
// says what is read next. It is nil in the program.
var beforeReading func(page context.Context, next string)

func readingNext(page context.Context, next string) {
	if hook := beforeReading; hook != nil {
		hook(page, next)
	}
}

// ---------------------------------------------------------------------------
// A hidden page of a site
// ---------------------------------------------------------------------------

// onHiddenPage runs do on an empty page of the site that nobody sees. Every
// request of the page is answered here, also when the site has a worker of its
// own in the browser. tab is any tab of the browser and call ends the work.
func onHiddenPage(tab, call context.Context, site string, do func(page context.Context) error) error {
	browser, contextID, err := browserOf(tab)
	if err != nil {
		return err
	}
	limit, cancelLimit := context.WithTimeout(call, hiddenPageTimeout)
	defer cancelLimit()
	yes := true
	created, err := cdp.Call(limit, browser, target.CreateTarget, target.CreateTargetParams{
		URL: "about:blank", BrowserContextID: contextID, Hidden: &yes, Background: &yes,
	})
	if err != nil {
		return fmt.Errorf("a hidden page could not be opened: %w", err)
	}
	life, closePage := chromedp.NewContext(tab, chromedp.WithTargetID(created.TargetID))
	defer closePage()
	page, cancel := within(limit, life)
	defer cancel()
	if attachErr := chromedp.Do(page); attachErr != nil {
		closeTargetBestEffort(browser, created.TargetID, "attaching to the hidden page did not complete")
		return fmt.Errorf("a hidden page could not be opened: %w", attachErr)
	}
	listenTab(page, func(ev any) {
		if paused, ok := ev.(*fetch.EventRequestPaused); ok {
			go answerEmpty(page, paused.RequestID)
		}
	})
	if loadErr := runTab(page,
		newTabCommand(network.SetBypassServiceWorker, network.SetBypassServiceWorkerParams{Bypass: true}),
		newTabCommand(fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: "*"}}}),
		tabStep(chromedp.Navigate(site+"/")),
	); loadErr != nil {
		return fmt.Errorf("a hidden page of %s could not be opened: %w", site, loadErr)
	}
	at, _, err := siteOf(page)
	if err != nil {
		return err
	}
	if at != site {
		return fmt.Errorf("a hidden page of %s could not be opened", site)
	}
	return do(page)
}

func answerEmpty(page context.Context, id fetch.RequestID) {
	_, err := chromedp.Call(page, fetch.FulfillRequest, fetch.FulfillRequestParams{
		RequestID: id, ResponseCode: 200,
		ResponseHeaders: []*fetch.HeaderEntry{{Name: "Content-Type", Value: "text/html"}},
		Body:            []byte("<!doctype html>"),
	})
	if err != nil && page.Err() == nil {
		logger.WarnCF("browser", "Could not answer the request of a hidden page", map[string]any{"error": err.Error()})
	}
}
