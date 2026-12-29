package browserpages

// pages_serve_check_test.go — every page of the spec's "Test pages" table is
// checked against WHAT THE SPEC SAYS IT CONTAINS, on every site it claims,
// and the recorder is checked against what it claims to record. These checks
// run without Chrome (plain HTTP): a page that does not serve its spec'd
// elements fails here before any browser is spent on it.

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// postJSON posts a JSON body to the recorder and reports whether it was
// accepted.
func (s *Server) postJSON(t *testing.T, rawURL, body string) bool {
	t.Helper()
	resp, err := s.client().Post(rawURL, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("browserpages: POST %s: %v", rawURL, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

// do sends a prepared request through the loopback client and returns the
// status and body.
func (s *Server) do(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	resp, err := s.client().Do(req)
	if err != nil {
		t.Fatalf("browserpages: %s %s: %v", req.Method, req.URL, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("browserpages: read body: %v", err)
	}
	return resp.StatusCode, string(b)
}

// newFormPost builds a POST request with a urlencoded body.
func newFormPost(t *testing.T, rawURL, body string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("browserpages: build POST %s: %v", rawURL, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// TestPages_Serve_SpecMarkers serves every main-site page and asserts the
// exact markers the spec's "Test pages" rows name. Each row cites its spec
// line; the expected strings are the spec's words, not what happens to be
// in the file.
func TestPages_Serve_SpecMarkers(t *testing.T) {
	srv := Start(t)

	type page struct {
		path    string
		markers []string
	}
	pages := []page{
		{"/upload", []string{`id="photo"`, `>Photo<`, `id="pick"`, `>Choose files<`, `>Drop here<`, `id="drop"`,
			// S-001.6's plain button with no picker, and its click counter.
			`id="info"`, `>Info<`, `id="info-count"`}},
		{"/downloads", []string{`id="export"`, `>Export<`, `>Slow<`, `>Broken<`, `>Huge<`, `>Odd name<`, `id="many"`, `>Many<`,
			// S-002.7's 25 instant downloads in five groups of five, and the
			// "download" attribute both script kinds need to start a download
			// instead of a page change.
			`id="burst"`, `>Burst<`, `burstGroup`, `a.download`}},
		{"/a", []string{`<title>A</title>`, `id="to-b"`, `href="/b"`, `id="visits"`}},
		{"/b", []string{`<title>B</title>`}},
		{"/clicks", []string{`id="map"`, `id="ctx-menu"`, `id="rename"`, `>Rename<`, `id="left-count"`, `id="right-count"`, `id="dbl-count"`, `id="held"`}},
		{"/board", []string{`id="todo"`, `>To do<`, `id="done"`, `>Done<`, `>Buy milk<`, `id="slider-handle"`}},
		{"/keys", []string{`id="in"`, `value="hello"`, `id="area"`, `id="keylog"`, `id="esc-box"`, `window.frames_`, `requestAnimationFrame(frame)`}},
		{"/scroll", []string{`height:6000px`, `id="log"`, `role="region"`, `aria-label="Log"`}},
		{"/loader", []string{`id="loading"`, `>Loading<`, `id="stuck"`, `>Stuck<`}},
		{"/tiles", []string{`id="red"`, `background:red`, `id="blue"`, `background:blue`}},
		{"/broken", []string{`total is not a function` /* the comment names the intended error */, `console.warn('old browser')`, `/api/basket`}},
		{"/responsive", []string{`id="w"`, `id="touch"`, `id="scheme"`, `id="menu-btn"`, `>Menu<`}},
		{"/popups", []string{`id="pop"`, `>Open a window<`, `window.open('/b', '_blank')`}},
		{"/slowfields", []string{`id="slow-fields"`, `for="sf-' + n + '"`, `n * 1000`}},
		{"/checkout", []string{`title="Payment"`, `/card`}},
		{"/checkout?two", []string{`title="Payment"`, `title="Help"`, `/help`}},
		{"/checkout?small", []string{`top:1800px`, `transform:scale(0.8)`}},
		{"/deep", []string{`/deep?d=4`}},
		{"/delete", []string{`>Anna<`, `>Ben<`, `>Cleo<`, `>Delete<`, `display:none`, `>Dave<`, `id="deleted-count"`}},
		{"/ambiguous", []string{`>The list<`, `>the news<`, `>the end<`, `id="the-list"`, `id="the-news"`, `id="the-end"`}},
		{"/components", []string{`<x-outer>`, `<x-closed>`, `'open'`, `'closed'`, `>Save<`, `>Secret<`}},
		{"/form", []string{`id="f-name"`, `id="f-email"`, `id="f-phone"`, `id="f-country"`, `<option>Poland</option>`, `id="f-colours"`, `multiple`, `id="f-agree"`, `I agree`, `id="f-date"`, `id="f-comment"`}},
		{"/rows", []string{`Invoice 1042`, `id="row-4321"`}},
		{"/login", []string{`id="username"`, `id="password"`, `>Sign in<`}},
		{"/login-local", []string{`id="username"`, `id="password"`, `action="/login-local"`}},
		{"/robot", []string{`verify you are human`, `id="captcha"`}},
		{"/form-robot", []string{`id="name"`, `I am not a robot`, `id="im-human"`}},
		{"/badge", []string{`id="badge"`, `aria-hidden="true"`}},
		{"/everywhere", []string{`id="field-M"`, `id="go-M"`, `id="list-M"`, `id="box-M"`, `>Box M<`, `id="log-M"`, `id="file-M"`,
			// The dropdown and the file field carry labels: the spec's
			// S-014.6 cases name a dropdown or file field by its label.
			`>List M</label>`, `>File M</label>`,
			`title="Everywhere S"`, `title="Everywhere O"`, `<x-everywhere>`}},
		{"/imitated", []string{`id="basket"`, `id="ask-again"`, `>Ask again<`}},
		{"/scripted", []string{`id="total"`, `>42<`, `window.cart`}},
		{"/longtext?n=64010", []string{`id="body"`}},
	}
	for _, p := range pages {
		code, body := srv.Fetch(t, srv.MainURL(p.path))
		require.Equal(t, 200, code, "%s must serve on the main site", p.path)
		for _, m := range p.markers {
			require.Contains(t, body, m, "%s must contain %q (spec 'Test pages')", p.path, m)
		}
	}
}

// TestPages_Serve_SecondAndThirdSites checks the second site's pages
// (127.0.0.1) and the third site's page (c.localhost) with their markers.
func TestPages_Serve_SecondAndThirdSites(t *testing.T) {
	srv := Start(t)
	code, body := srv.Fetch(t, srv.SecondURL("/card"))
	require.Equal(t, 200, code)
	require.Contains(t, body, "<title>Payment</title>", "/card's title is \"Payment\" (spec /checkout row)")
	require.Contains(t, body, `id="card-number"`, "field \"Card number\" (spec /checkout row)")
	require.Contains(t, body, `id="pay"`, `button "Pay" (spec /checkout row)`)

	_, body = srv.Fetch(t, srv.SecondURL("/card?leave=frame"))
	require.Contains(t, body, "/card2", "?leave=frame moves to another page of its site (S-014.7)")
	_, body = srv.Fetch(t, srv.SecondURL("/card?leave=site"))
	require.Contains(t, body, "/card3", "?leave=site moves to the third site (S-014.7)")
	_, body = srv.Fetch(t, srv.SecondURL("/card?leave=main"))
	require.Contains(t, body, "/help", "?leave=main moves to the main site's own page (S-014.7)")

	code, body = srv.Fetch(t, srv.ThirdURL("/card3"))
	require.Equal(t, 200, code)
	require.Contains(t, body, "<title>Card three</title>")

	// /checkout embeds the card FROM the second site (a different site for
	// Chrome, so the embedded page runs in its own process — spec FR-014).
	_, body = srv.Fetch(t, srv.MainURL("/checkout"))
	require.Contains(t, body, srv.SecondURL("/card"), "/checkout must embed the second site's /card")

	// ?pay2 — two embedded pages both titled "Payment" (S-014.8: M-27 must
	// be able to list both addresses).
	_, body = srv.Fetch(t, srv.MainURL("/checkout?pay2"))
	require.Equal(t, 2, strings.Count(body, `title="Payment"`),
		"?pay2 must carry exactly two Payment frames (S-014.8)")
	require.Contains(t, body, srv.SecondURL("/card2"), "?pay2's second Payment frame is /card2")

	// ?stall — the payment frame's document arrives ~6 s late (S-014.12:
	// "silent when searched by role", forced).
	_, body = srv.Fetch(t, srv.MainURL("/checkout?stall&small"))
	require.Contains(t, body, "/stall", "?stall's Payment frame points at the stalling document (S-014.12)")
}

// TestPages_Serve_RecordsArrivals proves the recorder records what pages
// claim: a posted event lands with its site, page and kind, in order.
func TestPages_Serve_RecordsArrivals(t *testing.T) {
	srv := Start(t)
	// Simulate exactly what a page's _rec helper posts.
	require.True(t, srv.postJSON(t, srv.MainURL("/__record"), `{"page":"/clicks","kind":"click","id":"item","button":"left"}`))
	require.True(t, srv.postJSON(t, srv.SecondURL("/__record"), `{"page":"/card","kind":"card-input","value":"4111"}`))

	recs := srv.Records()
	require.Len(t, recs, 2, "both posted events must be recorded")
	require.Equal(t, "main", recs[0].Site)
	require.Equal(t, "/clicks", recs[0].Page)
	require.Equal(t, "click", recs[0].Kind)
	require.Equal(t, "item", recs[0].Str("id"))
	require.Equal(t, "left", recs[0].Str("button"))
	require.Equal(t, "second", recs[1].Site)
	require.Equal(t, "4111", recs[1].Str("value"))

	srv.Reset()
	require.Empty(t, srv.Records(), "Reset clears the recording")
}

// TestPages_Download_ExactClaims checks the download endpoints' claims by
// their own headers and bytes — the values the spec fixes (S-002.x):
// report.csv is exactly 12 bytes "a;b\n1;2\n3;4\n"; the odd name's suggested
// name is "../../x:y?.csv"; Huge announces 600 MB; Broken announces 5 MB.
func TestPages_Download_ExactClaims(t *testing.T) {
	srv := Start(t)

	code, disp, body := srv.FetchHdr(t, srv.MainURL("/dl/report.csv"))
	require.Equal(t, 200, code)
	require.Contains(t, disp, "attachment", "report.csv is an attachment (a download)")
	require.Contains(t, disp, "report.csv")
	require.Equal(t, ExportCSVBody, body, "S-002.1: exactly the 12 bytes a;b\\n1;2\\n3;4\\n")
	require.Len(t, body, 12, "S-002.1: 12 bytes")

	code, disp, _ = srv.FetchHdr(t, srv.MainURL("/dl/odd.csv"))
	require.Equal(t, 200, code)
	require.Contains(t, disp, "attachment")
	// The suggested name the spec's odd-name button sends (S-002.3).
	require.Contains(t, disp, "UTF-8''%2E%2E%2F%2E%2E%2Fx%3Ay%3F.csv",
		"suggested name is ../../x:y?.csv (S-002.3)")

	code, disp, _ = srv.FetchHead(t, srv.MainURL("/dl/broken.csv"))
	require.Equal(t, 200, code)
	require.Contains(t, disp, "broken.csv")

	// Broken announces 5 MB but sends less (the announcement is the claim the
	// tool reads); Huge announces 600 MB (S-002.5's M-08 boundary is 500 MB).
	_, _, announcedBroken := srv.FetchHead(t, srv.MainURL("/dl/broken.csv"))
	require.Equal(t, int64(BrokenAnnouncedBytes), announcedBroken, "Broken announces 5 MB")
	_, _, announcedHuge := srv.FetchHead(t, srv.MainURL("/dl/huge.csv"))
	require.Equal(t, int64(HugeAnnouncedBytes), announcedHuge, "Huge announces 600 MB")
	require.Greater(t, announcedHuge, int64(500<<20), "Huge is past the 500 MB limit")

	// BigA/BigB announce 400 MB each and really complete (S-002.13): the
	// announcement is under the 500 MB per-file limit.
	_, _, announcedBig := srv.FetchHead(t, srv.MainURL("/dl/big-a.csv"))
	require.Equal(t, int64(BigAnnouncedBytes), announcedBig, "BigA announces 400 MB")
	require.Less(t, announcedBig, int64(500<<20), "BigA is under the 500 MB per-file limit")

	// The Burst buttons' downloads are instant and tiny: 25 of them END
	// quickly (S-002.7 needs 25 ENDED downloads).
	code, disp, body = srv.FetchHdr(t, srv.MainURL("/dl/burst-7.csv"))
	require.Equal(t, 200, code)
	require.Contains(t, disp, "attachment")
	require.Contains(t, disp, "burst-7.csv")
	require.Equal(t, "burst\n", body)

	// The long-text page's decay variant shrinks its own text to 100 code
	// points in the live document (S-021.5's "the page shrank").
	code, body = srv.Fetch(t, srv.MainURL("/longtext?n=64010&decay=2"))
	require.Equal(t, 200, code)
	require.Contains(t, body, "setTimeout", "the decay variant schedules the shrink")
	require.Contains(t, body, "_rec('shrunk'", "the shrink is recorded")

	// The status/error pages of S-032.
	code, body = srv.Fetch(t, srv.MainURL("/err404-empty"))
	require.Equal(t, 404, code)
	require.Empty(t, strings.TrimSpace(body), "S-032.1: 404 with an empty body")
	code, body = srv.Fetch(t, srv.MainURL("/err503-empty"))
	require.Equal(t, 503, code)
	require.Empty(t, strings.TrimSpace(body), "S-032.1: 503 with an empty body")
	code, body = srv.Fetch(t, srv.MainURL("/err404-gone"))
	require.Equal(t, 404, code)
	require.Equal(t, "gone", body, "S-032.2: 404 with the text \"gone\"")
}

// TestPages_LongText_ExactConstruction is the oracle of S-021.6: the page's
// text is exactly n code points with multi-code-point emoji around 64,000,
// and the exported builder matches what the page serves.
func TestPages_LongText_ExactConstruction(t *testing.T) {
	srv := Start(t)
	want := LongTextCodePoints(64010)
	require.Equal(t, 64010, len([]rune(want)), "S-021.6: exactly 64,010 code points")
	// The flag starts at code-point index 63,998 (two code points), the ZWJ
	// family follows (three): positions 64,000 and 64,001 are inside emoji.
	runes := []rune(want)
	require.Equal(t, rune(0x1F1E9), runes[63998], "regional indicator D at 63,998")
	require.True(t, runes[64000] == '👨' || runes[64000] == 0x200D,
		"position 64,000 is inside a multi-code-point emoji")
	require.NotEqual(t, rune('a'), runes[64002], "the emoji block ends after 5 code points")

	code, body := srv.Fetch(t, srv.MainURL("/longtext?n=64010"))
	require.Equal(t, 200, code)
	require.Contains(t, body, want, "the page serves exactly the constructed text")
}

// TestPages_LoginFlow_NoBrowser drives the login flow with plain HTTP posts
// (the server-side half of /login's claim): correct credentials set the
// cookie, the account check needs cookie AND token, a wrong password shows
// "Wrong password". The browser-level check of the same flow is
// TestPages_LoginFlow_Browser.
func TestPages_LoginFlow_NoBrowser(t *testing.T) {
	srv := Start(t)

	// Wrong password first: the page shows "Wrong password" (spec /login row).
	code, body := srv.PostForm(t, srv.MainURL("/login"), map[string]string{
		"username": LoginUser, "password": "nope",
	})
	require.Equal(t, 200, code)
	require.Contains(t, body, "Wrong password", "spec /login row: a wrong password shows \"Wrong password\"")
	logins := srv.Of("login")
	require.Len(t, logins, 1, "the login POST is recorded")
	require.False(t, logins[0].Bool("ok"))

	// Correct credentials: cookie set, local storage page served.
	client := srv.client()
	form := "username=" + LoginUser + "&password=" + LoginPassword
	resp, err := client.Post(srv.MainURL("/login"), "application/x-www-form-urlencoded", strings.NewReader(form))
	require.NoError(t, err)
	bodyBytes := make([]byte, 0, 1024)
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		bodyBytes = append(bodyBytes, buf[:n]...)
		if rerr != nil {
			break
		}
	}
	_ = resp.Body.Close()
	require.Contains(t, string(bodyBytes), "Signed in")
	var sid *string
	for _, c := range resp.Cookies() {
		if c.Name == "sid" {
			v := c.Value
			sid = &v
		}
	}
	require.NotNil(t, sid, "a correct sign-in sets the sid cookie")
	require.Equal(t, LoginCookieValue, *sid, "the cookie value is the spec's MARKER-C1")

	// The account check posts the token; with cookie + token it is ok.
	req := newFormPost(t, srv.MainURL("/account"), "tok="+LoginLocalValue)
	req.AddCookie(&http.Cookie{Name: "sid", Value: LoginCookieValue})
	code2, body2 := srv.do(t, req)
	require.Equal(t, 200, code2)
	require.Contains(t, body2, "Hello Mia", "spec /login row: /account shows \"Hello Mia\" only with both")
	checks := srv.Of("account-check")
	require.Len(t, checks, 1)
	require.True(t, checks[0].Bool("ok"))

	// Without the cookie it is not.
	req = newFormPost(t, srv.MainURL("/account"), "tok="+LoginLocalValue)
	_, body3 := srv.do(t, req)
	require.Contains(t, body3, "Not signed in", "/account without the cookie shows nothing")
}

// TestPages_FormReceive_RecordsValues drives the form submit server-side and
// asserts the exact eight recorded values (the shape S-020.1 asserts).
func TestPages_FormReceive_RecordsValues(t *testing.T) {
	srv := Start(t)
	values := map[string]string{
		"name": "Anna Nowak", "email": "anna@example.com",
		"phone": "+48 500 100 200", "country": "Poland",
		"colours": "red,blue", "agree": "yes",
		"date": "2026-12-26", "comment": "hi",
	}
	code, body := srv.PostForm(t, srv.MainURL("/form-submit"), values)
	require.Equal(t, 200, code)
	require.Contains(t, body, "Thank you", "the submit answer names the thanks (S-022.1)")
	forms := srv.Of("form")
	require.Len(t, forms, 1, "the submit is recorded")
	got, _ := forms[0].Det["values"].(map[string]any)
	for k, v := range values {
		require.Equal(t, v, got[k], "form value %s must arrive exactly", k)
	}
}

// TestPages_FramesCounter counts /frame-no serves: /frames?60 requests the
// second site's page 60 times (S-014.11's fixture).
func TestPages_FramesCounter(t *testing.T) {
	srv := Start(t)
	// Loading /frames?60 in a browser requests /frame-no n times; without a
	// browser, fetch the frame page directly 3 times and check the counter.
	for i := 0; i < 3; i++ {
		code, body := srv.Fetch(t, srv.SecondURL("/frame-no"))
		require.Equal(t, 200, code)
		require.Contains(t, body, "Frame ", "each frame page shows its own number")
	}
	require.Equal(t, int64(3), srv.FrameNumbers())
}

// TestPages_BrokenArrivals records /api/basket's arrival so S-025.1 ("the
// server got no such request") can assert absence against a known baseline:
// a plain fetch of the page produces exactly one request record.
func TestPages_BrokenArrivals(t *testing.T) {
	srv := Start(t)
	_, _ = srv.Fetch(t, srv.MainURL("/api/basket"))
	reqs := srv.Of("request")
	require.Len(t, reqs, 1, "one plain fetch arrives once")
	require.Equal(t, "/api/basket", reqs[0].Page)
}
