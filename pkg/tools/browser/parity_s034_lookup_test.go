package browser

// parity_s034_lookup_test.go — FR-034 "where was looked", scenario S-034.1.
//
// Spec oracle (FR-034): "browser_get_text and browser_wait MUST find
// elements in embedded pages and open web components. When something is
// really absent, the message says where was looked (M-53) and never claims
// more than that."
//
// M-53: `element <locator> not found after <n> s, neither in the page nor in
// its <n> embedded pages and open web components.` (with parts it could not
// look into, if any)
//
// RED note: today's not-found message covers the page the tab shows only;
// the count of embedded pages is missing, so S-034.1 fails today on the
// message's fixed words — exactly the FR-034 gap.

import (
	"testing"
)

// TestParity_S034_1_NotFoundNamesEmbeddedPages: on /checkout (one embedded
// page), get text `text: Voucher` — really absent everywhere — is refused
// with M-53 saying it looked in the page AND its 1 embedded pages and open
// web components, never claiming more than that.
func TestParity_S034_1_NotFoundNamesEmbeddedPages(t *testing.T) {
	srv := parityPages(t)
	registry, _ := parityRegistry(t)
	parityNavigate(t, registry, srv.MainURL("/checkout"))

	res := parityExec(t, registry, "browser_get_text",
		map[string]any{"text": "Voucher"})
	wantRefusal(t, res, "browser_get_text",
		"element",         // "element <locator> not found …"
		"Voucher",         // the locator as given
		"not found after", // with the seconds it waited
		"neither in the page nor in its",
		"1 embedded page", // the COUNT of embedded pages looked into
		"open web components",
	)
}
