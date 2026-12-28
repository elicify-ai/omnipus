package browserpages

// pages_typing.go — /suggest and /ten (spec rows; FR-039).

import (
	"fmt"
	"net/http"
	"strings"
)

// serveTyping routes the typing pages; called from the main switch.
func (s *Server) serveTyping(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case "/suggest":
		s.pageSuggest(w, r, site)
		return true
	case "/ten":
		s.pageTen(w, r, site)
		return true
	case "/ten-submit":
		s.receiveTen(w, r, site)
		return true
	}
	return false
}

// pageSuggest: field "City" that opens a list of matching cities only on
// key events; a click on one puts it into the field (spec row /suggest;
// FR-039/S-039.4). The list is rebuilt on every keyup — a value that goes
// in at once fires no key event, so no list opens for it.
func (s *Server) pageSuggest(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("City")+`
<h1 id="form-title">City</h1>
<label for="city">City</label>
<input id="city" type="text" autocomplete="off">
<ul id="city-list"></ul>
<script>
(function () {
  var cities = ['Paris', 'Parma', 'Parsippany'];
  var input = document.getElementById('city');
  var list = document.getElementById('city-list');
  function show() {
    var v = input.value.toLowerCase();
    list.innerHTML = '';
    var matches = cities.filter(function (c) {
      return c.toLowerCase().indexOf(v) === 0;
    });
    matches.forEach(function (c) {
      var li = document.createElement('li');
      li.id = 'city-' + c;
      li.textContent = c;
      li.addEventListener('click', function () {
        input.value = c;
        list.innerHTML = '';
        _rec('suggest', { part: 'picked', city: c, trusted: true });
      });
      list.appendChild(li);
    });
    if (matches.length) {
      _rec('suggest', { part: 'list', matches: matches.join(','), trusted: true });
    }
  }
  input.addEventListener('keyup', show);
})();
</script>`+pageFooter)
}

// pageTen: ten text fields "Field A" to "Field J" and "Send" (spec row
// /ten; FR-039/S-039.5, .6). The page counts the key events it sees, so a
// row can prove that a whole form went in without one.
func (s *Server) pageTen(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var fields strings.Builder
	for _, name := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"} {
		id := "f" + strings.ToLower(name)
		fmt.Fprintf(&fields, `<label for="%s">Field %s</label><input id="%s" name="%s" type="text">`+"\n",
			id, name, id, id)
	}
	fmt.Fprint(w, pageHeader("Ten")+`
<h1 id="form-title">Ten</h1>
<form id="ten-form" method="POST" action="/ten-submit">
`+fields.String()+`<button id="send" type="submit">Send</button>
</form>
<script>
(function () {
  window.__keys = 0;
  ['keydown', 'keyup'].forEach(function (t) {
    document.addEventListener(t, function () { window.__keys++; });
  });
})();
</script>`+pageFooter)
}

// receiveTen records the exact posted values (S-039.5) and answers with a
// page the agent can read back.
func (s *Server) receiveTen(w http.ResponseWriter, r *http.Request, site string) {
	_ = r.ParseForm()
	values := map[string]any{}
	for k, v := range r.PostForm {
		values[k] = strings.Join(v, ",")
	}
	s.record(site, "/ten", "ten-form", map[string]any{"values": values})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Sent")+"<p id=\"thanks\">Thank you</p>"+pageFooter)
}
