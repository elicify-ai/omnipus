package browserpages

// pages_status.go — /broken, /imitated, /scripted, /form, /form-submit,
// /rows, /robot, /form-robot, /badge (spec rows; FR-010, FR-011, FR-020,
// FR-025, FR-027, FR-028).

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) serveMainStatus(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case "/broken":
		s.pageBroken(w, r, site)
		return true
	case "/api/basket":
		// The real 404 of /broken and /imitated. Arrival is recorded so a test
		// can prove a request did NOT arrive (S-025.1: an imitated answer means
		// the server got no such request).
		s.record(site, "/api/basket", "request", map[string]any{"method": r.Method})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"basket gone"}`)
		return true
	case "/imitated":
		s.pageImitated(w, r, site)
		return true
	case "/scripted":
		s.pageScripted(w, r, site)
		return true
	case "/form":
		s.pageForm(w, r, site)
		return true
	case "/form-submit":
		s.receiveForm(w, r, site)
		return true
	case "/rows":
		s.pageRows(w, r, site)
		return true
	case "/robot":
		s.pageRobot(w, r, site)
		return true
	case "/form-robot":
		s.pageFormRobot(w, r, site)
		return true
	case "/badge":
		s.pageBadge(w, r, site)
		return true
	}
	return false
}

// pageBroken: script error "total is not a function" while loading; the
// /api/basket request answered 404; warning "old browser" (spec row /broken;
// FR-010, FR-011). The error is uncaught ON PURPOSE so it lands in the page's
// error messages exactly as a real defect would.
func (s *Server) pageBroken(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Broken")+`
<h1 id="form-title">Basket</h1>
<p id="basket">?</p>
<script>
console.warn('old browser');
var total = 5;
total(); // Uncaught TypeError: total is not a function (fixture on purpose)
</script>
<script>
// A script of its own: the uncaught
// error above ends its script, so this fetch never used to run — S-011.1,
// .2, .5 and S-025.1 were red because of the fixture, not the product. The
// page shows the ANSWER BODY, so a test reads what the page really received
// (S-025.1: with an imitated answer it shows {"items":2}).
fetch('/api/basket').then(function (r) { return r.text(); }).then(function (t) {
  document.getElementById('basket').textContent = t;
}).catch(function () {
  document.getElementById('basket').textContent = 'no connection';
});
</script>
`+pageFooter)
}

// pageImitated shows what /api/basket answers and asks again on a button
// (spec row /imitated; FR-025).
func (s *Server) pageImitated(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Imitated")+`
<h1 id="form-title">Imitated</h1>
<pre id="basket">?</pre>
<button id="ask-again" type="button">Ask again</button>
<script>
(function () {
  function ask() {
    fetch('/api/basket').then(function (r) { return r.text(); }).then(function (t) {
      document.getElementById('basket').textContent = t;
      _rec('basket', { answer: t, trusted: true });
    }).catch(function () {
      document.getElementById('basket').textContent = 'no connection';
      _rec('basket', { answer: 'no connection', trusted: true });
    });
  }
  ask();
  document.getElementById('ask-again').addEventListener('click', ask);
})();
</script>
`+pageFooter)
}

// pageScripted: global cart with values; element #total with text "42"
// (spec row /scripted; FR-028, FR-029).
func (s *Server) pageScripted(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Scripted")+`
<div id="total">42</div>
<script>
window.cart = { items: 2, total: '42' };
</script>
`+pageFooter)
}

// pageForm: the eight fields of /form — name, e-mail, phone (reformats to
// "+48 500 100 200"), country, colours (multiple), "I agree", date, comment
// (spec row /form; FR-020, S-020.x). The submit POSTs urlencoded values the
// server records verbatim (S-020.1: the server receives exactly the eight).
func (s *Server) pageForm(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Form")+`
<h1 id="form-title">Form</h1>
<form id="the-form" method="POST" action="/form-submit">
  <label for="f-name">Name</label><input id="f-name" name="name" type="text">
  <label for="f-email">E-mail</label><input id="f-email" name="email" type="text">
  <label for="f-phone">Phone</label><input id="f-phone" name="phone" type="text">
  <label for="f-country">Country</label>
  <select id="f-country" name="country">
    <option></option><option>Poland</option><option>Germany</option><option>France</option>
  </select>
  <label for="f-colours">Colours</label>
  <select id="f-colours" name="colours" multiple size="3">
    <option>red</option><option>green</option><option>blue</option>
  </select>
  <label for="f-agree">I agree</label><input id="f-agree" name="agree" type="checkbox" value="yes">
  <label for="f-date">Date</label><input id="f-date" name="date" type="date">
  <label for="f-comment">Comment</label><textarea id="f-comment" name="comment" rows="2" cols="24"></textarea>
  <button id="send" type="submit">Send</button>
</form>
<p id="after">not sent</p>
<script>
(function () {
  var phone = document.getElementById('f-phone');
  phone.addEventListener('input', function () {
    // S-020.2: the old script
    // could never show "+48 500 100 200" — typed key by key it stayed at
    // "+48 485", put in at once it gave "+48 500 100". This one reformats
    // "+48 500 100 200" both ways.
    var v = phone.value, d = v.replace(/\D/g, '');
    if (v.charAt(0) !== '+' || d.length <= 2) return;
    phone.value = '+' + d.slice(0, 2) + ' ' + d.slice(2, 11).replace(/(\d{3})(?=\d)/g, '$1 ');
  });
  document.getElementById('the-form').addEventListener('submit', function () {
    document.getElementById('after').textContent = 'sent';
  });
  ['f-name','f-email','f-phone','f-country','f-colours','f-agree','f-date','f-comment'].forEach(function (id) {
    document.getElementById(id).addEventListener('change', function (e) {
      var v = e.target.value;
      if (e.target.type === 'select-multiple') {
        v = Array.prototype.map.call(e.target.selectedOptions, function (o) { return o.value; }).join(',');
      }
      if (e.target.type === 'checkbox') { v = e.target.checked ? 'yes' : 'no'; }
      _rec('change', { place: 'form', id: id, value: v, trusted: _trust(e) });
    });
  });
})();
</script>
`+pageFooter)
}

// receiveForm records the exact posted values (S-020.1) and answers with the
// page the agent reads back ("Thank you", S-022.1).
func (s *Server) receiveForm(w http.ResponseWriter, r *http.Request, site string) {
	_ = r.ParseForm()
	values := map[string]any{}
	for k, v := range r.PostForm {
		values[k] = strings.Join(v, ",")
	}
	s.record(site, "/form", "form", map[string]any{"values": values})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Sent")+"<p id=\"thanks\">Thank you</p>"+pageFooter)
}

// pageRows: 5,000 rows; row 4,321 contains "Invoice 1042" (spec row /rows;
// FR-021, FR-038, S-021.x).
func (s *Server) pageRows(w http.ResponseWriter, r *http.Request, site string) {
	// ?many=<n> scales the table up: a read of the whole page then takes
	// long enough that a person's take can land in the middle of it, which
	// is what the capture-interruption row needs from the page.
	many := 5000
	if v := r.URL.Query().Get("many"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 5000 && n <= 200000 {
			many = n
		}
	}
	var sb strings.Builder
	sb.WriteString(pageHeader("Rows"))
	sb.WriteString(`<table id="rows-table"><tbody>`)
	for i := 1; i <= many; i++ {
		text := fmt.Sprintf("Row %d of the long table", i)
		if i == 4321 {
			text = "Invoice 1042"
		}
		fmt.Fprintf(&sb, `<tr class="row" id="row-%d"><td>%s</td></tr>`+"\n", i, text)
	}
	sb.WriteString(`</tbody></table>`)
	sb.WriteString(pageFooter)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, sb.String())
}

// pageRobot: the whole page is a check ("verify you are human"), built like
// the real ones (spec row /robot; FR-027). Every event inside the check is
// recorded with its trusted mark, so "the check got no event" (S-027.1) is a
// fact the server can prove.
func (s *Server) pageRobot(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Robot")+`
<div id="captcha" style="border:1px solid #333; padding:24px; width:300px;">
  <p>verify you are human</p>
  <div id="captcha-box" role="checkbox" aria-checked="false" tabindex="0"
       style="width:28px;height:28px;border:2px solid #456;"></div>
</div>
<script>
(function () {
  var box = document.getElementById('captcha');
  ['click', 'mousedown', 'keydown', 'pointerdown', 'touchstart'].forEach(function (type) {
    box.addEventListener(type, function (e) {
      _rec('captcha-event', { type: type, target: e.target.id, trusted: _trust(e) });
    }, true);
  });
})();
</script>
`+pageFooter)
}

// pageFormRobot: a form with a check box built like the real ones (spec row
// /form-robot; S-027.2, S-027.3).
func (s *Server) pageFormRobot(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Form robot")+`
<h1 id="form-title">Form robot</h1>
<form id="the-form" onsubmit="return false;">
  <label for="name">Name</label><input id="name" name="name" type="text">
  <div id="check-area" style="border:1px solid #333; padding:8px; margin-top:8px;">
    <label><input type="checkbox" id="im-human"> I am not a robot</label>
  </div>
</form>
<script>
(function () {
  var area = document.getElementById('check-area');
  ['click', 'mousedown', 'keydown', 'pointerdown'].forEach(function (type) {
    area.addEventListener(type, function (e) {
      _rec('captcha-event', { type: type, target: e.target.id, trusted: _trust(e) });
    }, true);
  });
  document.getElementById('name').addEventListener('input', function (e) {
    _rec('input', { place: 'form-robot', id: 'name', value: e.target.value, trusted: _trust(e) });
  });
})();
</script>
`+pageFooter)
}

// pageBadge: an invisible badge without a task (spec row /badge; S-027.4: a
// normal result without mention). It has NO event handlers — nothing can be
// recorded from it.
func (s *Server) pageBadge(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Badge")+`
<p id="text">A normal page.</p>
<div id="badge" aria-hidden="true"
     style="position:absolute;width:1px;height:1px;overflow:hidden;opacity:0;">protected by badge</div>
`+pageFooter)
}
