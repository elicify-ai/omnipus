package browserpages

// pages_login.go — /login, /account, /login-local, /account-local, /a, /b,
// /longtext and the empty-error pages.
//
// Login page contract (spec "Test pages" row /login and FR-024's fixtures):
// user name and password, one button; a correct sign-in sets the cookie
// sid=MARKER-C1 and the local storage tok=MARKER-L1; /account shows
// "Hello Mia" only with BOTH; a wrong password shows "Wrong password";
// /login-local needs only the local storage. The login POST is recorded
// server-side with the user name AND the password, because the scenarios
// assert the exact received password (S-024.3) and its absence everywhere
// else (S-024.12) — the test store is the one place the marker may appear.
// Credentials: mia / MARKER-P1!x (spec S-024, fixed for http://localhost:<P>).

import (
	"fmt"
	"net/http"
	"strings"
)

const loginMarkerCookie = "MARKER-C1"
const loginMarkerLocal = "MARKER-L1"
const loginUserName = "mia"
const loginPassword = "MARKER-P1!x"

// Login constants are exported so the login tests assert the
// spec's exact markers without re-declaring them.
const (
	// LoginUser is the accepted user name (spec: "Hello Mia").
	LoginUser = loginUserName
	// LoginPassword is the accepted password (spec S-024: MARKER-P1!x).
	LoginPassword = loginPassword
	// LoginCookieValue is the sid cookie set on success.
	LoginCookieValue = loginMarkerCookie
	// LoginLocalValue is the tok local-storage entry set on success.
	LoginLocalValue = loginMarkerLocal
)

func (s *Server) serveMain(w http.ResponseWriter, r *http.Request, site string) {
	if s.serveMainFiles(w, r, site) ||
		s.serveMainInteract(w, r, site) ||
		s.serveTyping(w, r, site) ||
		s.serveSignin(w, r, site) ||
		s.serveHold(w, r, site) ||
		s.serveMainFrames(w, r, site) ||
		s.serveA25(w, r, site) ||
		s.serveMainStatus(w, r, site) {
		return
	}
	switch r.URL.Path {
	case "/a":
		s.pageA(w, r, site)
	case "/b":
		s.pageSimple(w, r, site, "/b", "B", `<p id="text">This is B.</p>`)
	case "/login":
		s.pageLogin(w, r, site)
	case "/account":
		s.pageAccount(w, r, site, "/account", true)
	case "/login-local":
		s.pageLoginLocal(w, r, site)
	case "/account-local":
		s.pageAccount(w, r, site, "/account-local", false)
	case "/longtext":
		s.pageLongText(w, r, site)
	case "/err404-empty":
		w.WriteHeader(http.StatusNotFound) // empty body on purpose (S-032.1)
	case "/err503-empty":
		w.WriteHeader(http.StatusServiceUnavailable) // empty body on purpose (S-032.1)
	case "/err404-gone":
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("gone")) // S-032.2
	case "/__record", "/__events":
		// handled by serve()
	default:
		http.NotFound(w, r)
	}
}

// pageA is title "A" with a link to "B" (spec row /a, /b) and a visit count
// the server keeps (S-003.3: "a page that counts its visits").
func (s *Server) pageA(w http.ResponseWriter, r *http.Request, site string) {
	s.mu.Lock()
	s.visitsA++
	n := s.visitsA
	s.mu.Unlock()
	s.record(site, "/a", "visit", map[string]any{"n": float64(n)})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("A")+fmt.Sprintf(`
<h1 id="heading">Page A</h1>
<p id="visits">Visits: %d</p>
<p><a id="to-b" href="/b">B</a></p>
`, n)+pageFooter)
}

// pageSimple is a titled page with one paragraph; used for /b and the
// second/third sites' plain pages. Every serve is recorded (kind
// "page-serve", the page's path) — S-014.7 must wait for the SERVER's record
// of the moved-to page: a frame that navigates itself keeps the iframe's src
// attribute, so the parent's DOM cannot show the move
// (S-014.7).
func (s *Server) pageSimple(w http.ResponseWriter, r *http.Request, site, path, title, body string) {
	s.record(site, path, "page-serve", nil)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader(title)+body+pageFooter)
}

// pageLogin is the login form. The form POSTs urlencoded username/password to
// /login; success sets the cookie and renders a page whose script sets the
// local storage; failure renders "Wrong password".
func (s *Server) pageLogin(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		user := r.FormValue("username")
		pass := r.FormValue("password")
		ok := user == loginUserName && pass == loginPassword
		s.record(site, "/login", "login", map[string]any{
			"username": user, "password": pass, "ok": ok,
		})
		if ok {
			http.SetCookie(w, &http.Cookie{
				Name: "sid", Value: loginMarkerCookie, Path: "/", SameSite: http.SameSiteLaxMode,
			})
			fmt.Fprint(w, pageHeader("Signed in")+`
<h1 id="signed-in">Signed in</h1>
<script>localStorage.setItem('tok', '`+loginMarkerLocal+`');</script>
`+pageFooter)
			return
		}
		fmt.Fprint(w, pageHeader("Sign in")+`
<h1 id="form-title">Sign in</h1>
<p id="wrong">Wrong password</p>
`+loginFormHTML+pageFooter)
		return
	}
	fmt.Fprint(w, pageHeader("Sign in")+`
<h1 id="form-title">Sign in</h1>
`+loginFormHTML+pageFooter)
}

const loginFormHTML = `
<form id="login-form" method="POST" action="/login">
  <label for="username">User name</label>
  <input id="username" name="username" type="text">
  <label for="password">Password</label>
  <input id="password" name="password" type="password">
  <button id="signin" type="submit">Sign in</button>
</form>
`

// pageAccount shows "Hello Mia" only when the cookie AND the local storage
// are both present (the script posts the token, the server checks both).
func (s *Server) pageAccount(w http.ResponseWriter, r *http.Request, site, path string, needCookie bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		tok := r.FormValue("tok")
		cookieOK := !needCookie
		if needCookie {
			c, err := r.Cookie("sid")
			cookieOK = err == nil && c.Value == loginMarkerCookie
		}
		ok := cookieOK && tok == loginMarkerLocal
		s.record(site, path, "account-check", map[string]any{
			"cookie_ok": cookieOK, "tok_ok": tok == loginMarkerLocal, "ok": ok,
		})
		if ok {
			fmt.Fprint(w, `{"greeting":"Hello Mia"}`)
		} else {
			fmt.Fprint(w, `{"greeting":"Not signed in"}`)
		}
		return
	}
	fmt.Fprint(w, pageHeader("Account")+`
<h1 id="form-title">Account</h1>
<p id="greeting">checking…</p>
<script>
(function () {
  var tok = localStorage.getItem('tok') || '';
  fetch('`+path+`', {method:'POST', headers:{'Content-Type':'application/x-www-form-urlencoded'},
    body: 'tok=' + encodeURIComponent(tok)})
    .then(function (r) { return r.json(); })
    .then(function (j) { document.getElementById('greeting').textContent = j.greeting; })
    .catch(function () { document.getElementById('greeting').textContent = 'Not signed in'; });
})();
</script>
`+pageFooter)
}

// pageLoginLocal is the login page that needs only the local storage: the
// script sets tok directly on success and no cookie is set or checked.
func (s *Server) pageLoginLocal(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		user := r.FormValue("username")
		pass := r.FormValue("password")
		ok := user == loginUserName && pass == loginPassword
		s.record(site, "/login-local", "login", map[string]any{
			"username": user, "password": pass, "ok": ok,
		})
		if ok {
			fmt.Fprint(w, pageHeader("Signed in")+`
<h1 id="signed-in">Signed in</h1>
<script>localStorage.setItem('tok', '`+loginMarkerLocal+`');</script>
`+pageFooter)
			return
		}
		fmt.Fprint(w, pageHeader("Sign in")+`
<h1 id="form-title">Sign in</h1>
<p id="wrong">Wrong password</p>
`+localFormHTML("/login-local")+pageFooter)
		return
	}
	fmt.Fprint(w, pageHeader("Sign in")+`
<h1 id="form-title">Sign in</h1>
`+localFormHTML("/login-local")+pageFooter)
}

func localFormHTML(action string) string {
	return strings.ReplaceAll(loginFormHTML, `action="/login"`, `action="`+action+`"`)
}

// pageLongText serves exactly n code points of text inside a <pre> (S-021.5,
// S-021.6: text lengths in code points, multi-code-point emoji around
// position 64,000). Layout: 'a' filler, at code-point position 63,998 the
// two-code-point flag "🇩🇪" followed by the ZWJ family "👨‍👩" (3 code points),
// then 'b' filler to n. The content is deterministic, so a test can compute
// the whole expected text itself.
func (s *Server) pageLongText(w http.ResponseWriter, r *http.Request, site string) {
	n := 64010
	if v := r.URL.Query().Get("n"); v != "" {
		fmt.Sscanf(v, "%d", &n)
	}
	if n < 0 {
		n = 0
	}
	// ?decay=N: after N seconds the page SHRINKS its own text to 100 code
	// points, in the live document — the state S-021.5's "the page has
	// changed" refusal needs, with no reload the tool could mistake for a
	// fresh context.
	decay := 0
	if v := r.URL.Query().Get("decay"); v != "" {
		fmt.Sscanf(v, "%d", &decay)
	}
	text := LongTextCodePoints(n)
	s.record(site, "/longtext", "serve", map[string]any{"codepoints": float64(n)})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	decayJS := ""
	if decay > 0 {
		decayJS = `<script>
setTimeout(function () {
  var t = '';
  for (var i = 0; i < 100; i++) t += String.fromCharCode(99 + (i % 3));
  document.getElementById('body').textContent = t;
  _rec('shrunk', { codepoints: 100 });
}, ` + fmt.Sprintf("%d", decay*1000) + `);
</script>`
	}
	fmt.Fprint(w, pageHeader("Long")+"<pre id=\"body\">"+text+"</pre>"+decayJS+pageFooter)
}

// LongTextCodePoints builds the deterministic /longtext body: exactly n code
// points, with multi-code-point emoji straddling position 64,000 (the first
// rune of the flag sits at index 63,998). Exported because S-021.6's oracle
// (both parts together equal the text) needs the same function, not a copy.
func LongTextCodePoints(n int) string {
	var b strings.Builder
	flag := "🇩🇪"    // 2 code points (two regional indicators)
	family := "👨‍👩" // 3 code points (man, ZWJ, woman)
	head := 63998
	filler := func(r rune, count int) {
		for i := 0; i < count; i++ {
			b.WriteRune(r)
		}
	}
	if n <= head+5 {
		filler('a', n)
		return b.String()
	}
	filler('a', head)       // code points 0..63,997
	b.WriteString(flag)     // 63,998, 63,999
	b.WriteString(family)   // 64,000, 64,001, 64,002
	filler('b', n-(head+5)) // the rest
	return b.String()
}
