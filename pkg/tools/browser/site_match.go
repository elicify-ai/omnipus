package browser

// site_match.go: which website a page and a cookie belong to.

import (
	"context"
	"net/url"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// pageSiteJS returns the site of the page whose element or script runs it, as
// the browser sees it. A page can't change its window.location. It could change
// what an element says about its page, so the element is not asked.
const pageSiteJS = `function() {
  var at = window.location;
  return at.origin === 'null' ? at.href.slice(0, 200) : at.origin;
}`

// siteOf returns the website of the page that ctx reaches: scheme, host and
// port. ok is false for a page that belongs to no website, such as an empty
// tab; site then names the page.
func siteOf(ctx context.Context) (site string, ok bool, err error) {
	var at string
	if err := runTab(ctx, evaluateScript("("+pageSiteJS+")()", &at)); err != nil {
		return "", false, err
	}
	site, ok = asSite(at)
	return site, ok, nil
}

// siteOf returns the website of the page that holds the element.
func (el *foundElement) siteOf() (site string, ok bool, err error) {
	var at string
	if err := el.call(pageSiteJS, &at); err != nil {
		return "", false, err
	}
	site, ok = asSite(at)
	return site, ok, nil
}

func asSite(at string) (site string, ok bool) {
	site, err := credentials.WebsiteOf(at)
	if err != nil {
		return at, false
	}
	return site, true
}

// cookieReaches reports whether a browser sends a cookie of this domain to the
// site. A domain with a dot in front is shared with the host's sub-sites.
// Cookies don't tell ports apart.
func cookieReaches(site, domain string) bool {
	u, err := url.Parse(site)
	if err != nil {
		return false
	}
	host := strings.Trim(u.Hostname(), "[]")
	domain = strings.ToLower(strings.Trim(domain, "[]"))
	shared, isShared := strings.CutPrefix(domain, ".")
	return host == shared || isShared && strings.HasSuffix(host, "."+shared)
}
