package browserpages

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The pages of the second step of a sign-in: /two-pages, /code with its
// ?boxes and ?plain variants, and /approve with ?stays. Their elements and
// what they record follow the parity spec's page table for the second step
// of a sign-in: /two-pages asks for the user name and then the password at
// the same address; /code asks for a code, 481516 or 4U15L6, offers "Remember
// this device" and records the code, the tick and how often the page was loaded;
// /approve shows "Approve on your phone. Number: 47" and moves on to the
// signed-in page when the test approves on the server — with ?stays only
// when it is loaded again.

// signinCode and signinCodeLetters are the codes /code accepts, per the page
// table. The one with letters is for tests that look for it in saved files: six
// digits can stand there by chance, in a number of a file or a time.
const (
	signinCode        = "481516"
	signinCodeLetters = "4U15L6"
)

// serveSignin routes the second-step pages; it is part of the main-site
// router chain.
func (s *Server) serveSignin(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case "/two-pages":
		s.pageTwoPages(w, r, site)
	case "/code":
		s.pageCode(w, r, site)
	case "/approve":
		s.pageApprove(w, r, site)
	case "/approve-poll":
		s.approvePoll(w, r)
	case "/code-cue":
		s.codeCuePoll(w, r)
	case "/approve-continue":
		s.approveContinue(w, r, site)
	case "/approve-denied":
		s.approveDenied(w, r, site)
	default:
		return false
	}
	return true
}

// ApproveSignIn lets a test approve on the server: the /approve page moves
// on the next time it checks itself (within about half a second), and the
// ?stays page the next time it is loaded. The address picks the site.
func (s *Server) ApproveSignIn(rawURL string) {
	host := hostOfURL(rawURL)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.approved == nil {
		s.approved = make(map[string]bool)
	}
	s.approved[host] = true
}

// ClearSignInApproval forgets an approval, so the next case starts from a
// page that has not moved on (S-052.4's three asks share one site).
func (s *Server) ClearSignInApproval(rawURL string) {
	host := hostOfURL(rawURL)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.approved, host)
}

func (s *Server) approvedFor(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.approved[host]
}

// hostOfURL returns the host:port of an address ("the site" is scheme,
// host and port, and the pages key their state by the host:port).
func hostOfURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return u.Host
}

// signedInHTML is the page every sign-in ends at, as /login: the cookie is
// set by the caller, the token goes into the local storage.
func signedInHTML() string {
	return pageHeader("Signed in") + `
<h1 id="signed-in">Signed in</h1>
<script>localStorage.setItem('tok', '` + loginMarkerLocal + `');</script>
` + pageFooter
}

// pageTwoPages is the sign-in split over two pages at one address: user
// name and "Next", then password and "Sign in", then as /login.
func (s *Server) pageTwoPages(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		switch r.FormValue("step") {
		case "user":
			// The second page, same address: password and "Sign in".
			fmt.Fprint(w, pageHeader("Sign in")+`
<h1 id="form-title">Sign in</h1>
<form id="login-form" method="POST" action="/two-pages">
  <input type="hidden" name="step" value="password">
  <label for="password">Password</label>
  <input id="password" name="password" type="password">
  <button id="signin" type="submit">Sign in</button>
</form>`+pageFooter)
			return
		case "password":
			ok := r.FormValue("password") == loginPassword
			s.record(site, "/two-pages", "signin", map[string]any{"ok": ok})
			if ok {
				http.SetCookie(w, &http.Cookie{
					Name: "sid", Value: loginMarkerCookie, Path: "/", SameSite: http.SameSiteLaxMode,
				})
				fmt.Fprint(w, signedInHTML())
				return
			}
			fmt.Fprint(w, pageHeader("Sign in")+`
<h1 id="form-title">Sign in</h1>
<p id="wrong">Wrong password</p>
<form id="login-form" method="POST" action="/two-pages">
  <input type="hidden" name="step" value="password">
  <label for="password">Password</label>
  <input id="password" name="password" type="password">
  <button id="signin" type="submit">Sign in</button>
</form>`+pageFooter)
			return
		}
	}
	fmt.Fprint(w, pageHeader("Sign in")+`
<h1 id="form-title">Sign in</h1>
<form id="user-form" method="POST" action="/two-pages">
  <input type="hidden" name="step" value="user">
  <label for="user">User name</label>
  <input id="user" name="user" type="text">
  <button id="next" type="submit">Next</button>
</form>`+pageFooter)
}

// pageCode asks for the code. One field with autocomplete="one-time-code";
// ?boxes: six fields with maxlength="1" that move on after each key event;
// ?plain: six such fields without the mark. The right code signs in as
// /login; a wrong one shows "Wrong code" with the fields emptied. The page
// server records every load, and with every try the code and the tick.
func (s *Server) pageCode(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	variant := ""
	if r.URL.Query().Has("boxes") {
		variant = "boxes"
	}
	if r.URL.Query().Has("plain") {
		variant = "plain"
	}
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		if variant == "" {
			variant = r.FormValue("variant")
		}
		code := r.FormValue("code")
		digits := ""
		if variant != "" {
			parts := make([]string, 0, 6)
			var b strings.Builder
			for i := 1; i <= 6; i++ {
				part := r.FormValue(fmt.Sprintf("box%d", i))
				parts = append(parts, part)
				b.WriteString(part)
			}
			code = b.String()
			digits = strings.Join(parts, ",")
		}
		tick := r.FormValue("remember") == "on"
		ok := code == signinCode || code == signinCodeLetters
		det := map[string]any{
			"code": code, "tick": tick, "ok": ok, "variant": variant,
		}
		if digits != "" {
			det["digits"] = digits
		}
		s.record(site, "/code", "code", det)
		if ok {
			http.SetCookie(w, &http.Cookie{
				Name: "sid", Value: loginMarkerCookie, Path: "/", SameSite: http.SameSiteLaxMode,
			})
			fmt.Fprint(w, signedInHTML())
			return
		}
		// A wrong code: the page says so with the fields emptied.
		fmt.Fprint(w, codePageHTML(variant, false, false)+`<p id="wrong">Wrong code</p>`+pageFooter)
		return
	}
	// Forced page events for the whole-program rows (spec S-052.10/.11).
	// ?goaway and ?dropafter name the event. The page does not run it from
	// the moment it loads: it polls, and the test arms the cue once the card
	// is open, the way /approve waits for ApproveSignIn.
	watchGo := r.URL.Query().Has("goaway")
	watchDrop := r.URL.Query().Has("dropafter")
	// Every load is recorded, so a test can count how often the page was
	// loaded (spec S-052.1: "the page was loaded once").
	s.record(site, "/code", "code-load", map[string]any{"variant": variant})
	fmt.Fprint(w, codePageHTML(variant, watchGo, watchDrop)+pageFooter)
}

// codePageHTML renders the code screen for one variant, fields empty.
// watchGo and watchDrop make the page poll for a cue the test arms after
// the card is open: go sends the tab to the second site, drop removes the
// code field.
func codePageHTML(variant string, watchGo, watchDrop bool) string {
	var fields string
	switch variant {
	case "boxes":
		for i := 1; i <= 6; i++ {
			fields += fmt.Sprintf("  <input id=\"b%d\" name=\"box%d\" type=\"text\" maxlength=\"1\">\n", i, i)
		}
	case "plain":
		for i := 1; i <= 6; i++ {
			fields += fmt.Sprintf("  <input id=\"p%d\" name=\"box%d\" type=\"text\">\n", i, i)
		}
	default:
		fields = "  <input id=\"code\" name=\"code\" type=\"text\" autocomplete=\"one-time-code\">\n"
	}
	// The page table: six fields with maxlength="1" that move on after each
	// key, and six such fields without maxlength. "Such" means the plain
	// fields move on too (S-052.2, slowly: true).
	moveOn := ""
	var boxIDs string
	switch variant {
	case "boxes":
		boxIDs = `'b1','b2','b3','b4','b5','b6'`
	case "plain":
		boxIDs = `'p1','p2','p3','p4','p5','p6'`
	}
	if boxIDs != "" {
		moveOn = `
<script>
(function () {
  var ids = [` + boxIDs + `];
  ids.forEach(function (id, i) {
    document.getElementById(id).addEventListener('input', function () {
      if (this.value && i < ids.length - 1) document.getElementById(ids[i + 1]).focus();
    });
  });
})();
</script>`
	}
	return pageHeader("Enter the code") + `
<h1 id="code-title">Enter the code</h1>
<form id="code-form" method="POST" action="/code">
  <input type="hidden" name="variant" value="` + variant + `">
` + fields + `  <label for="remember">Remember this device</label>
  <input id="remember" name="remember" type="checkbox">
  <button id="verify" type="submit">Verify</button>
</form>` + moveOn + forcedEvents(watchGo, watchDrop)
}

// forcedEvents is the script of the page's own forced events. It polls; it
// does not start a timer at load. The test arms the cue once the card is open.
func forcedEvents(watchGo, watchDrop bool) string {
	if !watchGo && !watchDrop {
		return ""
	}
	goJS, dropJS := "false", "false"
	if watchGo {
		goJS = "true"
	}
	if watchDrop {
		dropJS = "true"
	}
	return fmt.Sprintf(`
<script>
(function () {
  var wantGo = %s, wantDrop = %s, n = 0;
  var timer = setInterval(function () {
    n++;
    fetch('/code-cue').then(function (r) { return r.json(); }).then(function (j) {
      if (wantGo && j.go) {
        clearInterval(timer);
        location.href = 'http://127.0.0.1:' + location.port + '/account';
      } else if (wantDrop && j.drop) {
        clearInterval(timer);
        var el = document.getElementById('code');
        if (el) el.remove();
      }
    }).catch(function () {});
    if (n > 1200) clearInterval(timer);
  }, 100);
})();
</script>`, goJS, dropJS)
}

// ArmCodeLeave tells a watching /code page to go to the second site.
func (s *Server) ArmCodeLeave(rawURL string) { s.setCodeCue(rawURL, "go") }

// ArmCodeDrop tells a watching /code page to remove the code field.
func (s *Server) ArmCodeDrop(rawURL string) { s.setCodeCue(rawURL, "drop") }

func (s *Server) setCodeCue(rawURL, cue string) {
	host := hostOfURL(rawURL)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.codeCue == nil {
		s.codeCue = make(map[string]string)
	}
	s.codeCue[host] = cue
}

func (s *Server) codeCueFor(host string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.codeCue[host]
}

// codeCuePoll answers the page's check: has the test armed the cue?
func (s *Server) codeCuePoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch s.codeCueFor(r.Host) {
	case "go":
		fmt.Fprint(w, `{"go":true,"drop":false}`)
	case "drop":
		fmt.Fprint(w, `{"go":false,"drop":true}`)
	default:
		fmt.Fprint(w, `{"go":false,"drop":false}`)
	}
}

// pageApprove asks for an approval on another device: "Approve on your
// phone. Number: 47". The page checks itself about twice a second and moves
// on when the test has approved on the server. With ?stays it moves on only
// when it is loaded again. With ?away it moves on to another address — the
// second site's account page — because a page may go on somewhere else
// after an approval.
func (s *Server) pageApprove(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	stays := r.URL.Query().Has("stays")
	away := r.URL.Query().Has("away")
	denied := r.URL.Query().Has("denied")
	host := r.Host
	if r.Method == http.MethodGet {
		s.record(site, "/approve", "approve-load", map[string]any{"stays": stays, "away": away, "denied": denied})
		if stays && s.approvedFor(host) {
			http.SetCookie(w, &http.Cookie{
				Name: "sid", Value: loginMarkerCookie, Path: "/", SameSite: http.SameSiteLaxMode,
			})
			s.record(site, "/approve", "signin", map[string]any{"ok": true, "how": "loaded"})
			fmt.Fprint(w, signedInHTML())
			return
		}
	}
	poll := ""
	if !stays {
		target := "'/approve-continue'"
		if away {
			// Another address: the same port, the other loopback host.
			target = "'http://127.0.0.1:' + location.port + '/account'"
		}
		if denied {
			// The phone says no: the page moves on to a refusal.
			target = "'/approve-denied'"
		}
		poll = `
<script>
(function () {
  var n = 0;
  var timer = setInterval(function () {
    n++;
    fetch('/approve-poll').then(function (r) { return r.json(); }).then(function (j) {
      if (j.approved) { clearInterval(timer); location.href = ` + target + `; }
    }).catch(function () {});
    if (n > 1200) clearInterval(timer);
  }, 500);
})();
</script>`
	}
	fmt.Fprint(w, pageHeader("Approve")+`
<h1 id="approve-title">Approve on your phone</h1>
<p id="approve-note">Number: 47</p>`+poll+pageFooter)
}

// approvePoll answers the page's check: has the test approved?
func (s *Server) approvePoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.approvedFor(r.Host) {
		fmt.Fprint(w, `{"approved":true}`)
		return
	}
	fmt.Fprint(w, `{"approved":false}`)
}

// approveContinue is where the checking page moves on: signed in as /login.
func (s *Server) approveContinue(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.SetCookie(w, &http.Cookie{
		Name: "sid", Value: loginMarkerCookie, Path: "/", SameSite: http.SameSiteLaxMode,
	})
	s.record(site, "/approve", "signin", map[string]any{"ok": true, "how": "moved"})
	fmt.Fprint(w, signedInHTML())
}

// approveDenied is the refusal the ?denied page moves on to: the phone said
// no, and the page reads "Sign-in was denied". The tool result may only say
// that the page moved on — this page never signs anything in.
func (s *Server) approveDenied(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.record(site, "/approve", "denied", map[string]any{"ok": false})
	fmt.Fprint(w, pageHeader("Denied")+`
<h1 id="denied">Sign-in was denied</h1>
<p id="denied-note">The approval was refused on the phone.</p>`+pageFooter)
}
