package browserpages

// pages_interact.go — /clicks, /board, /keys, /scroll, /loader, /tiles and
// /responsive (spec rows; FR-004 to FR-009, FR-012).

import (
	"fmt"
	"net/http"
)

func (s *Server) serveMainInteract(w http.ResponseWriter, r *http.Request, site string) bool {
	switch r.URL.Path {
	case "/clicks":
		s.pageClicks(w, r, site)
		return true
	case "/board":
		s.pageBoard(w, r, site)
		return true
	case "/keys":
		s.pageKeys(w, r, site)
		return true
	case "/scroll":
		s.pageScroll(w, r, site)
		return true
	case "/loader":
		s.pageLoader(w, r, site)
		return true
	case "/tiles":
		s.pageTiles(w, r, site)
		return true
	case "/responsive":
		s.pageResponsive(w, r, site)
		return true
	case "/popups":
		s.pagePopups(w, r, site)
		return true
	case "/slowfields":
		s.pageSlowFields(w, r, site)
		return true
	}
	return false
}

// pageSlowFields: five text fields that appear one second apart, one after
// another after the page's load (spec row /slowfields; S-020.11's "five
// fields that take 1 s each"). Field N is there N seconds after the load, so
// filling all five takes at least 4 s of waiting beyond the first one.
func (s *Server) pageSlowFields(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Slow fields")+`
<h1 id="form-title">Slow fields</h1>
<div id="slow-fields"></div>
<script>
(function () {
  for (var i = 1; i <= 5; i++) {
    (function (n) {
      setTimeout(function () {
        var d = document.createElement('div');
        d.innerHTML = '<label for="sf-' + n + '">Field ' + n + '</label>' +
          '<input id="sf-' + n + '" type="text">';
        document.getElementById('slow-fields').appendChild(d);
      }, n * 1000);
    })(i);
  }
})();
</script>`+pageFooter)
}

// pageClicks: counters for left, right, double click and held keys; own
// context menu "Rename"; canvas "Map" that prints the clicked point
// (spec row /clicks; S-004.x).
func (s *Server) pageClicks(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Clicks")+`
<h1 id="form-title">Clicks</h1>
<div id="item" style="padding:12px; border:1px solid #333;">Item</div>
<div id="open" style="padding:12px; border:1px solid #333;">Open</div>
<p>left: <span id="left-count">0</span>
   right: <span id="right-count">0</span>
   double: <span id="dbl-count">0</span>
   held: <span id="held">none</span></p>
<p>last click: <span id="last-click">nothing</span></p>
<div id="ctx-menu" style="display:none; position:absolute; border:1px solid #333; background:#fff;">
  <div id="rename" style="padding:6px 16px;">Rename</div>
</div>
<canvas id="map" aria-label="Map" width="300" height="200" style="border:1px solid #333;"></canvas>
<p id="map-out">nothing</p>
<script>
(function () {
  var left = 0, right = 0, dbl = 0;
  function heldText(e) {
    var keys = [];
    if (e.shiftKey) keys.push('Shift');
    if (e.ctrlKey) keys.push('Ctrl');
    if (e.altKey) keys.push('Alt');
    if (e.metaKey) keys.push('Cmd');
    return keys.length ? keys.join('+') : 'none';
  }
  document.addEventListener('keydown', function (e) {
    if (['Shift','Control','Alt','Meta'].indexOf(e.key) >= 0) {
      document.getElementById('held').textContent = heldText(e);
    }
  });
  document.addEventListener('keyup', function (e) {
    if (['Shift','Control','Alt','Meta'].indexOf(e.key) >= 0) {
      document.getElementById('held').textContent = heldText(e);
    }
  });
  document.addEventListener('click', function (e) {
    if (e.button !== 0) return;
    left++;
    document.getElementById('left-count').textContent = String(left);
    // The spec's own print (S-004.3): the held keys and the button of the
    // click itself, as one word — "shift+left" for a shift click, "left"
    // for a plain one.
    var held = heldText(e);
    document.getElementById('last-click').textContent =
      (held === 'none' ? '' : held.toLowerCase() + '+') + 'left';
    _rec('click', { id: e.target.id, text: (e.target.textContent || '').trim(),
      button: 'left', dbl: false, modifiers: heldText(e),
      pointerType: (e.pointerType || ''),
      x: e.pageX, y: e.pageY, trusted: _trust(e) });
  });
  document.addEventListener('dblclick', function (e) {
    dbl++;
    document.getElementById('dbl-count').textContent = String(dbl);
    _rec('dblclick', { id: e.target.id, text: (e.target.textContent || '').trim(), trusted: _trust(e) });
  });
  document.addEventListener('contextmenu', function (e) {
    right++;
    document.getElementById('right-count').textContent = String(right);
    _rec('click', { id: e.target.id, text: (e.target.textContent || '').trim(),
      button: 'right', trusted: _trust(e) });
    e.preventDefault();
    var menu = document.getElementById('ctx-menu');
    menu.style.left = e.pageX + 'px';
    menu.style.top = e.pageY + 'px';
    menu.style.display = 'block';
    _rec('context-menu', { opened: true, trusted: _trust(e) });
  });
  document.getElementById('rename').addEventListener('click', function (e) {
    e.stopPropagation();
    _rec('rename-click', { trusted: _trust(e) });
  });
  var map = document.getElementById('map');
  map.addEventListener('click', function (e) {
    var x = Math.round(e.offsetX), y = Math.round(e.offsetY);
    var ctx = map.getContext('2d');
    ctx.fillStyle = '#000';
    ctx.fillRect(x, y, 2, 2);
    document.getElementById('map-out').textContent = x + ',' + y;
    _rec('map-click', { x: x, y: y, trusted: _trust(e) });
  });
})();
</script>
`+pageFooter)
}

// pageBoard: columns "To do" (card "Buy milk") and "Done", driven by the
// HTML5 drag events; a slider 0..100 that follows the mouse (spec row
// /board; FR-005, S-005.x).
func (s *Server) pageBoard(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Board")+`
<h1 id="form-title">Board</h1>
<div id="todo" style="width:240px; min-height:80px; border:1px solid #333; padding:8px;">
  <h2>To do</h2>
  <div id="card" draggable="true" style="border:1px solid #333; padding:6px;">Buy milk</div>
</div>
<div id="done" style="width:240px; min-height:80px; border:1px solid #333; padding:8px; margin-top:16px;">
  <h2>Done</h2>
</div>
<div id="slider-track" style="position:relative; width:300px; height:24px; border:1px solid #333; margin-top:24px;">
  <div id="slider-handle" style="position:absolute; width:20px; height:24px; background:#456; left:0;"></div>
</div>
<p>slider: <span id="slider-val">0</span></p>
<script>
(function () {
  var card = document.getElementById('card');
  card.addEventListener('dragstart', function (e) {
    e.dataTransfer.setData('text/plain', 'buy-milk');
    e.dataTransfer.effectAllowed = 'move';
    _rec('dragstart', { trusted: _trust(e) });
  });
  ['todo', 'done'].forEach(function (col) {
    var el = document.getElementById(col);
    el.addEventListener('dragover', function (e) {
      // A slower page (S-049.2): a real page dwells on each dragover,
      // and each dragover dispatch waits for the page, so the drag's own
      // path stretches and a wheel take can land between its parts — where
      // the product must notice the wheel. Bounded; the drag behaviour
      // (preventDefault, drop, records) is unchanged.
      var until = Date.now() + 30;
      while (Date.now() < until) {}
      e.preventDefault();
    });
    el.addEventListener('drop', function (e) {
      e.preventDefault();
      if (e.dataTransfer.getData('text/plain') !== 'buy-milk') return;
      el.appendChild(card);
      _rec('drag', { from: card.parentElement === el ? '' : 'other', to: col,
        card: 'Buy milk', trusted: _trust(e) });
    });
    el.addEventListener('dragend', function () {});
  });
  var track = document.getElementById('slider-track');
  var handle = document.getElementById('slider-handle');
  var dragging = false;
  function setFrom(clientX) {
    var rect = track.getBoundingClientRect();
    var v = Math.round((clientX - rect.left) / rect.width * 100);
    if (v < 0) v = 0; if (v > 100) v = 100;
    handle.style.left = (rect.width - 20) * v / 100 + 'px';
    document.getElementById('slider-val').textContent = String(v);
    return v;
  }
  handle.addEventListener('mousedown', function (e) {
    dragging = true;
    e.preventDefault();
    _rec('slider-press', { trusted: _trust(e) });
  });
  document.addEventListener('mousemove', function (e) {
    if (dragging) setFrom(e.clientX);
  });
  document.addEventListener('mouseup', function (e) {
    if (dragging) {
      dragging = false;
      var v = setFrom(e.clientX);
      _rec('slider', { value: v, trusted: _trust(e) });
    }
  });
})();
</script>
`+pageFooter)
}

// pagePopups: a button that opens another page of the same site in a new
// window (window.open), so a row can prove where a popup of the agent's own
// tab lands (spec S-017.18). The opened record says whether the click was
// trusted, as every click record here does.
func (s *Server) pagePopups(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Popups")+`
<h1 id="form-title">Popups</h1>
<button id="pop" style="border:1px solid #333; padding:6px;">Open a window</button>
<script>
(function () {
  document.getElementById('pop').addEventListener('click', function (e) {
    window.open('/b', '_blank');
    _rec('popup-opened', { trusted: _trust(e) });
  });
})();
</script>
`+pageFooter)
}

// pageKeys: a text field with "hello", a text area, every key event printed
// with its held keys, cut/undo/redo observed through input events, a box that
// closes on Escape (spec row /keys; FR-006, S-006.x).
func (s *Server) pageKeys(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Keys")+`
<h1 id="form-title">Keys</h1>
<input id="in" type="text" value="hello">
<input id="selword" type="text" value="Hello world">
<textarea id="area" rows="3" cols="30"></textarea>
<div id="esc-box" style="border:1px solid #333; padding:8px;">Box (Escape closes me)</div>
<pre id="keylog"></pre>
<script>
(function () {
  function heldKeys(e) {
    var keys = [];
    if (e.ctrlKey) keys.push('Ctrl');
    if (e.shiftKey) keys.push('Shift');
    if (e.altKey) keys.push('Alt');
    if (e.metaKey) keys.push('Cmd');
    return keys;
  }
  ['keydown', 'keyup'].forEach(function (type) {
    document.addEventListener(type, function (e) {
      var line = type + ': ' + e.key + ' (' + e.code + ')';
      var held = heldKeys(e);
      if (held.length) line += ' + ' + held.join('+');
      var log = document.getElementById('keylog');
      log.textContent += line + '\n';
      _rec('key', { type: type, key: e.key, code: e.code, ctrl: e.ctrlKey,
        shift: e.shiftKey, alt: e.altKey, meta: e.metaKey,
        target: e.target.id, trusted: _trust(e) });
      if (type === 'keydown' && e.key === 'Escape' && e.target.id !== 'in' && e.target.id !== 'area') {
        document.getElementById('esc-box').style.display = 'none';
        _rec('escape', { trusted: _trust(e) });
      }
    });
  });
  // 'input' and 'change' are recorded beside the edit events so a row can
  // count them per call (FR-039: one beforeinput and one input for text put
  // in at once; change when the field is left).
  ['cut', 'copy', 'paste', 'beforeinput', 'input', 'change'].forEach(function (type) {
    document.addEventListener(type, function (e) {
      _rec('edit', { type: type, inputType: e.inputType || '', target: e.target.id, trusted: _trust(e) });
    });
  });
  // The page's own render counter (S-017.3's rate instrument): one rAF tick
  // per frame, no recording — a test reads window.frames_ twice and divides.
  window.frames_ = 0;
  (function frame() { window.frames_++; requestAnimationFrame(frame); })();
})();
</script>
`+pageFooter)
}

// pageScroll: a 6,000-pixel page — the spec's height, exactly (S-007.1
// asserts height 6,000): every element sits inside one 6,000-pixel box, the
// shared body margin is off for this page alone, and the page has an END
// (S-007.4: the old load-more block kept appending 1,000 pixels each time
// the end was reached, so the page never ended and moved was never 0; the
// spec's "unless the page loaded more" exception must not be reachable on
// this fixture). The "Log" box of 200 pixels with 2,000 pixels of contents
// sits near the bottom, absolutely positioned so it adds no height (spec
// row /scroll; FR-007, S-007.x).
func (s *Server) pageScroll(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Scroll")+`
<style>body { margin: 0; }</style>
<div style="position:relative; height:6000px; overflow:hidden;">
  <p style="margin:0;">top</p>
  <a id="deep-link" href="#" style="position:absolute; top:5500px;">deep link</a>
  <h2 id="a-heading" style="position:absolute; top:5400px; margin:0;">A heading</h2>
  <div id="log" role="region" aria-label="Log" style="position:absolute; top:5700px; left:12px; height:200px; width:300px; overflow:auto; border:1px solid #333;">
    <div id="log-content" style="height:2000px;">log contents</div>
  </div>
</div>
<script>
(function () {
  function report(target, el) {
    _rec('scroll', { target: target, top: Math.round(el.scrollTop),
      left: Math.round(el.scrollLeft), height: Math.round(el.scrollHeight),
      atEnd: Math.abs(el.scrollTop + el.clientHeight - el.scrollHeight) < 2,
      trusted: true });
  }
  var log = document.getElementById('log');
  log.addEventListener('scroll', function () { report('log', log); });
  window.addEventListener('scroll', function () {
    report('page', document.scrollingElement);
  });
})();
</script>
`+pageFooter)
}

// pageLoader: "Loading" disappears after 1 s; "Stuck" never (spec row
// /loader; FR-008, S-008.x).
func (s *Server) pageLoader(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Loader")+`
<div id="loading">Loading</div>
<div id="stuck">Stuck</div>
<script>
setTimeout(function () {
  document.getElementById('loading').style.display = 'none';
  _rec('loading-gone', {});
}, 1000);
</script>
`+pageFooter)
}

// pageTiles: a red box of 200 x 100 at the top, a blue box of 200 x 100 at
// 3,000 pixels (spec row /tiles; FR-009, S-009.x).
func (s *Server) pageTiles(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Tiles")+`
<div id="red" style="width:200px; height:100px; background:red;"></div>
<div style="height:2900px;"></div>
<div id="blue" style="width:200px; height:100px; background:blue;"></div>
`+pageFooter)
}

// pageResponsive: prints width, touch and colour scheme; the menu button is
// visible only under 600 px (spec row /responsive; FR-012, S-012.x). Clicks
// on the menu button record whether they arrived as touch.
func (s *Server) pageResponsive(w http.ResponseWriter, r *http.Request, site string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, pageHeader("Responsive")+`
<p>width: <span id="w">0</span>, touch: <span id="touch">no</span>, scheme: <span id="scheme">?</span></p>
<button id="menu-btn" style="border:1px solid #333;">Menu</button>
<style>
@media (min-width: 600px) { #menu-btn { display: none; } }
</style>
<script>
(function () {
  function report() {
    document.getElementById('w').textContent = String(window.innerWidth);
    document.getElementById('touch').textContent =
      (navigator.maxTouchPoints > 0) ? 'yes' : 'no';
    document.getElementById('scheme').textContent =
      window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  report();
  window.addEventListener('resize', report);
  document.getElementById('menu-btn').addEventListener('pointerdown', function (e) {
    _rec('menu-down', { pointerType: e.pointerType, trusted: _trust(e) });
  });
  document.getElementById('menu-btn').addEventListener('click', function (e) {
    _rec('menu-click', { pointerType: (e.pointerType || ''),
      touch: navigator.maxTouchPoints > 0, trusted: _trust(e) });
  });
})();
</script>
`+pageFooter)
}
