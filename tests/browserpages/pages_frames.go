package browserpages

// pages_frames.go — /checkout, /card, /help, /frames, /frame-no, /deep,
// /delete, /ambiguous, /components, /everywhere, /everywhere-sub and the
// second/third sites' pages (spec rows; FR-014 to FR-016).
//
// /everywhere is the fixture of S-014.6: the same six widgets in four places
// — main page M, embedded page of the same site S, of the second site O, and
// open web component C — each with the spec's ids (#field-M, #go-M, #list-M,
// #box-M role=button text "Box M", #log-M region, #file-M) and each printing
// and recording what reaches it. The widget geometry is the fixture's own
// contract and is stated in placeBoxSpec: each place's hover box has a
// different size and colour so "picture has the size and colour of that box"
// (S-014.6) has exact values to assert.

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// BoxSpec is one place's hover-box geometry (fixture contract for S-014.6's
// element-screenshot proof).
type BoxSpec struct {
	W, H   int
	HexRGB string
}

// PlaceBoxSpec is the per-place hover box: main M, same-site S, second-site
// O, component C.
var PlaceBoxSpec = map[string]BoxSpec{
	"M": {W: 120, H: 40, HexRGB: "#b00000"},
	"S": {W: 140, H: 60, HexRGB: "#00b000"},
	"O": {W: 160, H: 80, HexRGB: "#0000b0"},
	"C": {W: 180, H: 100, HexRGB: "#805500"},
}

func (s *Server) serveMainFrames(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case "/checkout":
		s.pageCheckout(w, r, site)
		return true
	case "/help":
		s.pageHelp(w, r, site)
		return true
	case "/frames":
		s.pageFrames(w, r, site)
		return true
	case "/deep":
		s.pageDeep(w, r, site)
		return true
	case "/delete":
		s.pageDelete(w, r, site)
		return true
	case "/delete-row":
		s.receiveDelete(w, r, site)
		return true
	case "/ambiguous":
		s.pageAmbiguous(w, r, site)
		return true
	case "/components":
		s.pageComponents(w, r, site)
		return true
	case "/everywhere":
		s.pageEverywhere(w, r, site)
		return true
	case "/everywhere-sub":
		s.pageEverywhereSub(w, r, site)
		return true
	case "/everywhere-file":
		s.receiveUpload(w, r, site, "/everywhere")
		return true
	}
	return false
}

func (s *Server) serveSecond(w http.ResponseWriter, r *http.Request, site string) {
	switch r.URL.Path {
	case "/card":
		s.pageCard(w, r, site)
	case "/card-pay":
		s.receiveCardPay(w, r, site)
	case "/stall":
		// The payment frame's document, ~30 s late (S-014.12 forces a frame
		// that cannot answer a search in time; the engine must name it as
		// not looked into inside its own 2 s budget, not wait for this).
		time.Sleep(30 * time.Second)
		s.pageCard(w, r, site)
	case "/card2":
		s.pageSimple(w, r, site, "/card2", "Card two",
			`<p id="text">Another page of the payment site.</p>
			 <button id="pay" type="button">Pay</button>
			 <script>document.getElementById('pay').addEventListener('click',function(e){_rec('pay-click',{which:'card2',trusted:_trust(e)});});</script>`)
	case "/frame-no":
		n := s.frameNo.Add(1)
		s.pageSimple(w, r, site, "/frame-no", "Frame page",
			fmt.Sprintf(`<p id="no">Frame %d</p>`, n))
	case "/everywhere-sub":
		s.pageEverywhereSub(w, r, site)
	case "/b2":
		s.pageSimple(w, r, site, "/b2", "B two", `<p id="text">Second-site B.</p>`)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveThird(w http.ResponseWriter, r *http.Request, site string) {
	switch r.URL.Path {
	case "/card3":
		s.pageSimple(w, r, site, "/card3", "Card three",
			`<p id="text">Third-site payment page.</p>
			 <button id="pay" type="button">Pay</button>
			 <script>document.getElementById('pay').addEventListener('click',function(e){_rec('pay-click',{which:'card3',trusted:_trust(e)});});</script>`)
	default:
		http.NotFound(w, r)
	}
}

// pageCheckout embeds /card from the second site (title "Payment"), and with
// ?two a /help frame from the main site holding a second "Pay" button; with
// ?small the payment frame sits at 80 % size, 1,800 px down (spec row
// /checkout).
func (s *Server) pageCheckout(w http.ResponseWriter, r *http.Request, site string) {
	q := r.URL.Query()
	// ?two, ?small, ?pay2 and ?stall are valueless flags: presence, not a
	// value, decides.
	var small, two, pay2, stall bool
	_, small = q["small"]
	_, two = q["two"]
	_, pay2 = q["pay2"]
	_, stall = q["stall"]
	cardSrc := s.SecondURL("/card")
	switch {
	case stall:
		// The payment frame is ADDED BY SCRIPT when the page's load event
		// fires, and its document then stalls ~30 s (S-014.12: "silent when
		// searched by role", forced). This order makes the forcing
		// deterministic: the main page loads and browser_navigate returns
		// while the frame's element exists but its document has NOT arrived,
		// so a search that looks into the frame cannot get an answer inside
		// its own budget and must name it as not looked into.
		cardSrc = s.SecondURL("/stall")
	case pay2:
		// The SECOND "Payment" frame is another page of the payment site
		// (S-014.8: two embedded pages titled "Payment" — M-27 lists both
		// addresses; /card2 holds its own "Pay" button).
		cardSrc = s.SecondURL("/card2")
	}
	if leave := q.Get("leave"); leave != "" && !stall && !pay2 {
		cardSrc += "?leave=" + leave
	}
	var frames strings.Builder
	if stall {
		// The placeholder takes the frame's place in the layout; the script
		// below fills it when the page has loaded.
		frames.WriteString(`<div id="stall-slot"></div>
<script>
window.addEventListener('load', function () {
  var f = document.createElement('iframe');
  f.id = 'pay-frame';
  f.title = 'Payment';
  f.src = ` + fmt.Sprintf("%q", cardSrc) + `;
  f.style.width = '360px';
  f.style.height = '300px';
  document.getElementById('stall-slot').appendChild(f);
});
</script>`)
	} else {
		fmt.Fprintf(&frames, `<iframe id="pay-frame" title="Payment" src=%q style="width:360px;height:300px;"></iframe>`, cardSrc)
	}
	if pay2 {
		fmt.Fprintf(&frames, `<iframe id="pay-frame-2" title="Payment" src=%q style="width:360px;height:300px;"></iframe>`,
			s.SecondURL("/card2"))
	}
	if two {
		fmt.Fprintf(&frames, `<iframe id="help-frame" title="Help" src=%q style="width:360px;height:200px;"></iframe>`,
			s.MainURL("/help"))
	}
	var layout string
	if small {
		layout = `<div id="small-wrap" style="position:relative;height:2400px;">
  <div style="position:absolute; top:1800px; transform:scale(0.8); transform-origin:top left;">` +
			frames.String() + `</div>
</div>`
	} else {
		layout = frames.String()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Checkout")+`
<h1 id="form-title">Checkout</h1>
`+layout+pageFooter)
}

// pageCard is the payment page of the second site: field "Card number",
// button "Pay" (spec row /checkout). ?leave=N makes the frame move on its own
// after 800 ms — to another page of its site (frame), to the third site
// (site) or to the main site's /help (main) — for S-014.7's forced runs.
func (s *Server) pageCard(w http.ResponseWriter, r *http.Request, site string) {
	leave := r.URL.Query().Get("leave")
	var move string
	switch leave {
	case "frame":
		move = "setTimeout(function(){location.href='" + s.SecondURL("/card2") + "';},800);"
	case "site":
		move = "setTimeout(function(){location.href='" + s.ThirdURL("/card3") + "';},800);"
	case "main":
		move = "setTimeout(function(){location.href='" + s.MainURL("/help") + "';},800);"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Payment")+`
<h1 id="form-title">Payment</h1>
<label for="card-number">Card number</label>
<input id="card-number" name="card-number" type="text">
<button id="pay" type="button">Pay</button>
<p id="paid">not paid</p>
<script>
(function () {
  document.getElementById('card-number').addEventListener('input', function (e) {
    _rec('card-input', { value: e.target.value, trusted: _trust(e) });
  });
  document.getElementById('pay').addEventListener('click', function (e) {
    var r = document.getElementById('pay').getBoundingClientRect();
    // Where the click really landed, against the button's middle — S-014.10
    // allows at most 1 pixel off.
    _rec('pay-point', { dx: e.clientX - (r.left + r.width / 2),
                        dy: e.clientY - (r.top + r.height / 2),
                        trusted: _trust(e) });
    var v = document.getElementById('card-number').value;
    fetch('/card-pay', { method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: 'card=' + encodeURIComponent(v) })
      .then(function () {
        document.getElementById('paid').textContent = 'paid';
      });
  });
`+move+`
})();
</script>
`+pageFooter)
}

// receiveCardPay records what the payment POST actually carried (S-014.1:
// "The second site's server receives 4111 after Pay").
func (s *Server) receiveCardPay(w http.ResponseWriter, r *http.Request, site string) {
	_ = r.ParseForm()
	card := r.FormValue("card")
	s.record(site, "/card", "card-pay", map[string]any{"card": card})
	w.WriteHeader(http.StatusNoContent)
}

// pageHelp is the main-site page with a second "Pay" button (?two embeds it,
// S-014.4: only the payment page counted a click). Its serve is recorded
// ("page-serve") like pageSimple's — S-014.7's "main" move lands here.
func (s *Server) pageHelp(w http.ResponseWriter, r *http.Request, site string) {
	s.record(site, "/help", "page-serve", nil)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Help")+`
<h1 id="form-title">Help</h1>
<button id="pay" type="button">Pay</button>
<script>
document.getElementById('pay').addEventListener('click', function (e) {
  _rec('pay-click', { which: 'help', trusted: _trust(e) });
});
</script>
`+pageFooter)
}

// pageFrames serves n embedded pages of the second site, all with the same
// address (/frames?60 — the raw query is the count; S-014.11). The server
// gives each /frame-no request its own number.
func (s *Server) pageFrames(w http.ResponseWriter, r *http.Request, site string) {
	n := 20
	if raw := strings.TrimSpace(r.URL.RawQuery); raw != "" {
		if v, err := strconv.Atoi(strings.TrimSuffix(raw, "&")); err == nil {
			n = v
		}
	}
	var sb strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, `<iframe class="f" title="Frame page" src=%q style="width:160px;height:60px;"></iframe>`+"\n",
			s.SecondURL("/frame-no"))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Frames")+"<h1 id=\"form-title\">Frames</h1>\n"+sb.String()+pageFooter)
}

// pageDeep serves embedded pages five deep; the innermost has button "Inner"
// (spec row /deep). /deep → ?d=4 → … → ?d=0 (the innermost).
func (s *Server) pageDeep(w http.ResponseWriter, r *http.Request, site string) {
	d := 5
	if v := r.URL.Query().Get("d"); v != "" {
		fmt.Sscanf(v, "%d", &d)
	}
	// The chain's proof: every serve of the chain is recorded with its depth
	// (top page d=5 down to the innermost d=0; S-014.3's five-deep claim).
	s.record(site, "/deep", "deep-serve", map[string]any{"d": float64(d)})
	var inner string
	if d <= 0 {
		inner = `<button id="inner" type="button">Inner</button>
<script>
document.getElementById('inner').addEventListener('click', function (e) {
  _rec('inner-click', { trusted: _trust(e) });
});
</script>`
	} else {
		inner = fmt.Sprintf(`<iframe id="deep-frame" title="Deep %d" src="/deep?d=%d" style="width:400px;height:200px;"></iframe>`, d-1, d-1)
	}
	title := "Deep"
	if d != 5 {
		title = fmt.Sprintf("Deep %d", d-1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader(title)+inner+pageFooter)
}

// pageDelete: three visible "Delete" buttons beside Anna, Ben and Cleo, one
// hidden; the page counts what was deleted (spec row /delete; FR-015).
func (s *Server) pageDelete(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Delete")+`
<table id="rows">
  <tr class="row"><td class="name">Anna</td><td><button class="del" data-who="Anna" type="button">Delete</button></td></tr>
  <tr class="row"><td class="name">Ben</td><td><button class="del" data-who="Ben" type="button">Delete</button></td></tr>
  <tr class="row"><td class="name">Cleo</td><td><button class="del" data-who="Cleo" type="button">Delete</button></td></tr>
  <tr class="row" style="display:none;"><td class="name">Dave</td><td><button class="del" data-who="Dave" type="button">Delete</button></td></tr>
</table>
<p>deleted: <span id="deleted-count">0</span></p>
<script>
(function () {
  var count = 0;
  Array.prototype.forEach.call(document.querySelectorAll('button.del'), function (b) {
    b.addEventListener('click', function () {
      var who = b.getAttribute('data-who');
      fetch('/delete-row', { method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: 'who=' + encodeURIComponent(who) })
        .then(function () {
          count++;
          document.getElementById('deleted-count').textContent = String(count);
          var row = b.closest('tr');
          if (row) row.remove();
        });
    });
  });
})();
</script>
`+pageFooter)
}

func (s *Server) receiveDelete(w http.ResponseWriter, r *http.Request, site string) {
	_ = r.ParseForm()
	s.record(site, "/delete", "delete", map[string]any{"who": r.FormValue("who")})
	w.WriteHeader(http.StatusNoContent)
}

// pageAmbiguous: "The list" (heading), "the news" (heading), "the end"
// (paragraph); each records a click on it (spec row /ambiguous; the #1033
// case text: the, S-015.6).
func (s *Server) pageAmbiguous(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Ambiguous")+`
<h2 id="the-list">The list</h2>
<h2 id="the-news">the news</h2>
<p id="the-end">the end</p>
<script>
// Exactly the three elements of the spec's page row record a click, so
// S-015.6's "text: the" matches these three and nothing else.
document.querySelectorAll('#the-list, #the-news, #the-end').forEach(function (el) {
  el.addEventListener('click', function (e) {
    _rec('click', { id: el.id, text: el.textContent.trim(), trusted: _trust(e) });
  });
});
</script>
`+pageFooter)
}

// pageComponents: an open component with button "Save" in a component within
// it; a closed component with button "Secret" (spec row /components; FR-016).
func (s *Server) pageComponents(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Components")+`
<h1 id="form-title">Components</h1>
<x-outer></x-outer>
<x-closed></x-closed>
<script>
(function () {
  class XInner extends HTMLElement {
    connectedCallback() {
      var sh = this.attachShadow({ mode: 'open' });
      sh.innerHTML = '<button id="save">Save</button>';
      sh.getElementById('save').addEventListener('click', function (e) {
        _rec('click', { id: 'save', text: 'Save', component: 'x-inner', trusted: _trust(e) });
      });
    }
  }
  class XOuter extends HTMLElement {
    connectedCallback() {
      var sh = this.attachShadow({ mode: 'open' });
      sh.innerHTML = '<x-inner></x-inner>';
    }
  }
  class XClosed extends HTMLElement {
    connectedCallback() {
      var sh = this.attachShadow({ mode: 'closed' });
      sh.innerHTML = '<button id="secret">Secret</button>';
      var b = sh.getElementById('secret');
      b.addEventListener('click', function (e) {
        _rec('click', { id: 'secret', text: 'Secret', component: 'x-closed', trusted: _trust(e) });
      });
      this._secretButton = b;
    }
  }
  customElements.define('x-inner', XInner);
  customElements.define('x-outer', XOuter);
  customElements.define('x-closed', XClosed);
})();
</script>
`+pageFooter)
}

// placeWidgetsHTML is the six widgets of one place of /everywhere (spec row
// /everywhere): text field, button, dropdown (One, Two), hover box with role
// button, scroll box (region), file field — ids carry the place letter.
func placeWidgetsHTML(place string) string {
	box := PlaceBoxSpec[place]
	return fmt.Sprintf(`
<div class="place place-%[1]s">
  <label for="field-%[1]s">Field %[1]s</label>
  <input id="field-%[1]s" type="text">
  <button id="go-%[1]s" type="button">Go %[1]s</button>
  <label for="list-%[1]s">List %[1]s</label>
  <select id="list-%[1]s"><option>One</option><option>Two</option></select>
  <div id="box-%[1]s" role="button" style="width:%[2]dpx;height:%[3]dpx;background:%[4]s;">Box %[1]s</div>
  <div id="log-%[1]s" role="region" aria-label="Log %[1]s" style="height:120px;width:220px;overflow:auto;border:1px solid #333;">
    <div style="height:600px;">Log %[1]s contents</div>
  </div>
  <label for="file-%[1]s">File %[1]s</label>
  <input id="file-%[1]s" type="file">
  <pre id="picked-%[1]s">nothing chosen</pre>
</div>`, place, box.W, box.H, box.HexRGB)
}

// widgetsJS is the shared client script of /everywhere: it defines
// widgetsHTML(place) (the six widgets' markup, box geometry baked in from
// PlaceBoxSpec) and attachWidgets(root, place, filePost) (their recording
// behaviour). The main page and both sub-pages include it; the component
// uses both inside its shadow root.
func widgetsJS() string {
	mJS := "{ M: [120,40,'#b00000'], S: [140,60,'#00b000'], O: [160,80,'#0000b0'], C: [180,100,'#805500'] }"
	if len(PlaceBoxSpec) != 4 {
		panic("browserpages: PlaceBoxSpec must hold all four places")
	}
	return `
function widgetsHTML(place) {
  var b = ` + mJS + `[place];
  return '<div class="place place-' + place + '">' +
    '<label for="field-' + place + '">Field ' + place + '</label>' +
    '<input id="field-' + place + '" type="text">' +
    '<button id="go-' + place + '" type="button">Go ' + place + '</button>' +
    '<label for="list-' + place + '">List ' + place + '</label>' +
    '<select id="list-' + place + '"><option>One</option><option>Two</option></select>' +
    '<div id="box-' + place + '" role="button" style="width:' + b[0] + 'px;height:' + b[1] + 'px;background:' + b[2] + ';">Box ' + place + '</div>' +
    '<div id="log-' + place + '" role="region" aria-label="Log ' + place + '" style="height:120px;width:220px;overflow:auto;border:1px solid #333;">' +
      '<div style="height:600px;">Log ' + place + ' contents</div></div>' +
    '<label for="file-' + place + '">File ' + place + '</label>' +
    '<input id="file-' + place + '" type="file">' +
    '<pre id="picked-' + place + '">nothing chosen</pre>' +
  '</div>';
}
function attachWidgets(root, place, filePost) {
  var q = function (sel) { return root.querySelector(sel); };
  q('#field-' + place).addEventListener('input', function (e) {
    _rec('input', { place: place, id: 'field-' + place, value: e.target.value, trusted: _trust(e) });
  });
  var go = q('#go-' + place);
  go.addEventListener('click', function (e) {
    _rec('go-click', { place: place, pointerType: (e.pointerType || ''),
      trusted: _trust(e) });
  });
  go.addEventListener('dragover', function (e) { e.preventDefault(); });
  go.addEventListener('drop', function (e) {
    e.preventDefault();
    _rec('drag', { place: place, from: 'box', to: 'go',
      data: e.dataTransfer.getData('text/plain'), trusted: _trust(e) });
  });
  q('#list-' + place).addEventListener('change', function (e) {
    _rec('change', { place: place, id: 'list-' + place, value: e.target.value, trusted: _trust(e) });
  });
  var box = q('#box-' + place);
  box.setAttribute('draggable', 'true');
  box.addEventListener('dragstart', function (e) {
    e.dataTransfer.setData('text/plain', 'box-' + place);
  });
  box.addEventListener('mouseenter', function (e) {
    _rec('hover', { place: place, id: 'box-' + place, trusted: _trust(e) });
  });
  var log = q('#log-' + place);
  log.addEventListener('scroll', function () {
    _rec('scroll', { place: place, target: 'log-' + place,
      top: Math.round(log.scrollTop),
      atEnd: Math.abs(log.scrollTop + log.clientHeight - log.scrollHeight) < 2, trusted: true });
  });
  q('#file-' + place).addEventListener('change', function (e) {
    var files = Array.prototype.slice.call(e.target.files);
    _rec('file-chosen', { place: place, id: 'file-' + place,
      files: files.map(function (f) { return { name: f.name, size: f.size }; }), trusted: _trust(e) });
    q('#picked-' + place).textContent =
      files.map(function (f) { return f.name + ' ' + f.size; }).join('\n') || 'nothing chosen';
    if (filePost && files.length) {
      var fd = new FormData();
      files.forEach(function (f) { fd.append('file', f, f.name); });
      fd.append('place', place);
      fetch(filePost, { method: 'POST', body: fd });
    }
  });
}
`
}

// pageEverywhere: place M in the main page, S in a same-site frame, O in a
// second-site frame, C in an open web component (spec row /everywhere).
func (s *Server) pageEverywhere(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Everywhere M")+`
<h1 id="form-title">Everywhere</h1>
`+placeWidgetsHTML("M")+`
<iframe id="frame-s" title="Everywhere S" src="/everywhere-sub?place=S" style="width:420px;height:420px;"></iframe>
<iframe id="frame-o" title="Everywhere O" src="`+s.SecondURL("/everywhere-sub?place=O")+`" style="width:420px;height:420px;"></iframe>
<x-everywhere></x-everywhere>
<script>
`+widgetsJS()+`
attachWidgets(document, 'M', '');
(function () {
  class XEverywhere extends HTMLElement {
    connectedCallback() {
      var sh = this.attachShadow({ mode: 'open' });
      sh.innerHTML = widgetsHTML('C');
      attachWidgets(sh, 'C', '');
    }
  }
  customElements.define('x-everywhere', XEverywhere);
})();
</script>
`+pageFooter)
}

// pageEverywhereSub serves the six widgets of one frame place (S on the main
// site, O on the second site).
func (s *Server) pageEverywhereSub(w http.ResponseWriter, r *http.Request, site string) {
	place := r.URL.Query().Get("place")
	if place != "S" && place != "O" {
		place = "S"
	}
	filePost := "/everywhere-file"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Everywhere "+place)+placeWidgetsHTML(place)+`
<script>
`+widgetsJS()+`
attachWidgets(document, '`+place+`', '`+filePost+`');
</script>
`+pageFooter)
}
