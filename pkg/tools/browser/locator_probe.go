package browser

// locator_probe.go: what one page says about a locator. The search runs as one
// script on the document of the page and returns the elements themselves, so
// the element that was found is also the one that is acted on, and nothing is
// written into the page.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/runtime"
)

// Facts about a match, as bits in the result of findJS.
const (
	matchVisible = 1 << iota
	// matchExact: the words of the element are the text and nothing more.
	matchExact
	// matchField: a field was found by its label.
	matchField
)

// findQuery is what findJS looks for.
type findQuery struct {
	// Selector limits the search to elements that match it, "" for all.
	Selector string `json:"selector"`
	// Text is the text to find, "" for a search by selector only.
	Text string `json:"text"`
	// Exact leaves out elements that say more than the text.
	Exact bool `json:"exact"`
	// Fields is a selector for the fields that the text may name by their
	// label, "" when a label stands only for itself.
	Fields string `json:"fields"`
	// Given is set when the elements to look at are passed as arguments.
	Given bool `json:"given"`
}

// findJS runs on a document. frames is the result of listFramesJS for it, given
// the elements that another search found (Given).
//
// els holds the matches in document order, marks for each one its facts and how
// many of the embedded pages stand before it. That puts the matches of several
// pages into one order.
//
// A text belongs to the innermost visible element that contains it. A branch of
// the document without the text is left out early, except where it holds words
// that its innerText doesn't: an open component or the value of a button.
const findJS = `function(q, frames, ...given) {` + domHelpersJS + `
  function norm(s) { return String(s == null ? '' : s).replace(/\s+/g, ' ').trim().toLowerCase(); }
  function isButtonInput(el) { return el.localName === 'input' && /^(submit|button|reset)$/.test(el.type); }
  var needle = norm(q.text), scope = q.selector, hits = new Map(), labels = [], doc = this;

  function hit(el, words) {
    if (words.indexOf(needle) < 0 || (q.exact && words !== needle)) { return false; }
    hits.set(el, (hits.get(el) || 0) | (words === needle ? 2 : 0));
    return true;
  }

  function searchFields(all) {
    all.forEach(function(el) {
      if (!el.matches(q.fields) || (scope && !el.matches(scope))) { return; }
      var names = Array.prototype.slice.call(el.labels || []);
      (el.getAttribute('aria-labelledby') || '').split(/\s+/).forEach(function(id) {
        var by = id && el.getRootNode().getElementById(id);
        if (by) { names.push(by); }
      });
      var words = names.map(function(l) { return l.innerText || l.textContent; });
      words.push(el.getAttribute('aria-label'));
      var found = false;
      words.forEach(function(w) { found = hit(el, norm(w).replace(/[\s:*]+$/, '')) || found; });
      if (found) { hits.set(el, hits.get(el) | 4); labels = labels.concat(names); }
    });
  }

  function searchText(all) {
    var inside = new Set();
    all.forEach(function(el) {
      if (!el.shadowRoot && !isButtonInput(el)) { return; }
      for (var n = el; n; n = n.parentNode || n.host) {
        if (inside.has(n)) { break; }
        inside.add(n);
      }
    });
    // visit reports whether the text was found in the branch.
    function visit(el) {
      var words = norm(isButtonInput(el) ? el.value : el.innerText);
      var has = words.indexOf(needle) >= 0;
      if (!has && !inside.has(el)) { return false; }
      // The options of a closed list are not on the page to be seen.
      if (!scope && el.localName === 'select') { return has; }
      var below = false;
      if (el.shadowRoot) { below = visitAll(el.shadowRoot) || below; }
      below = visitAll(el) || below;
      if (below || !has) { return below; }
      // Words that nobody can see are not a match, and neither is what is around
      // them only because of these words.
      if (!seen(el)) { return el.getClientRects().length > 0; }
      if (labels.some(function(l) { return l.contains(el); })) { return true; }
      if (scope && !el.matches(scope)) { return false; }
      return hit(el, words) || !scope;
    }
    function visitAll(parent) {
      var found = false;
      for (var c = parent.firstElementChild; c; c = c.nextElementSibling) { found = visit(c) || found; }
      return found;
    }
    visitAll(doc);
  }

  var all = [];
  eachElement(doc, function(el) { all.push(el); });
  if (q.given) {
    given.forEach(function(n) { hits.set(n.nodeType === 1 ? n : n.parentElement, 0); });
  } else if (needle) {
    if (q.fields) { searchFields(all); }
    searchText(all);
  }

  var els = [], marks = [], before = 0, pages = new Set(frames.els);
  all.forEach(function(el) {
    var bits = hits.get(el);
    if (bits === undefined && !needle && !q.given && el.matches(scope)) { bits = 0; }
    if (bits !== undefined) {
      els.push(el);
      marks.push([bits | (visible(el) ? 1 : 0), before]);
    }
    if (pages.has(el)) { before++; }
  });
  return {els: els, marks: marks};
}`

// describeJS runs on an element and says what a person would call it: role,
// name, the words around it and the open component it is in.
const describeJS = `function() {
  function norm(s, max) {
    s = String(s == null ? '' : s).replace(/\s+/g, ' ').trim();
    return s.length > max ? s.slice(0, max) + '...' : s;
  }
  var el = this.closest('a[href],button,input,select,textarea,summary,[role]') || this;
  var tag = el.localName, type = tag === 'input' ? el.type : '';
  var roles = {a: 'link', button: 'button', select: 'combobox', textarea: 'textbox', summary: 'button',
    img: 'image', h1: 'heading', h2: 'heading', h3: 'heading', h4: 'heading', h5: 'heading', h6: 'heading',
    li: 'list item', p: 'paragraph', label: 'label', td: 'cell', th: 'column header', iframe: 'embedded page'};
  var types = {button: 'button', submit: 'button', reset: 'button', image: 'button', checkbox: 'checkbox',
    radio: 'radio', range: 'slider', number: 'spinbutton', search: 'searchbox', file: 'file field'};
  var role = el.getAttribute('role') || types[type] || (tag === 'input' ? 'textbox' : roles[tag]) || '<' + tag + '>';
  var isButton = types[type] === 'button';
  var by = (el.getAttribute('aria-labelledby') || '').split(/\s+/).map(function(id) {
    var n = id && el.getRootNode().getElementById(id);
    return n ? n.innerText || n.textContent : '';
  }).join(' ');
  var label = el.labels && el.labels[0];
  var field = tag === 'select' || tag === 'textarea' || (tag === 'input' && !isButton);
  var name = by.trim() || el.getAttribute('aria-label') || (label && (label.innerText || label.textContent)) ||
    (isButton && el.value) || (!field && el.innerText) || el.getAttribute('alt') || el.getAttribute('title') ||
    el.getAttribute('placeholder') || '';
  name = norm(name, 80);

  // The nearest piece of the page around it that says something more.
  var near = '';
  for (var p = el.parentElement || el.getRootNode().host; p && p.localName !== 'body'; p = p.parentElement || p.getRootNode().host) {
    var words = norm(p.innerText, 80);
    if (words && words !== name) { near = words; break; }
  }
  var host = this.getRootNode().host;
  return {role: role, name: name, near: near, component: host ? '<' + host.localName + '>' : ''};
}`

// elementFacts is what describeJS returns.
type elementFacts struct {
	Role      string `json:"role"`
	Name      string `json:"name"`
	Near      string `json:"near"`
	Component string `json:"component"`
}

// pageMatches is the result of a search in one page.
type pageMatches struct {
	page  *pageFrame
	found runtime.RemoteObjectID // the result of findJS
	marks [][2]int
}

// match is one element that a locator fits.
type match struct {
	in *pageMatches
	at int
}

func (m match) is(fact int) bool { return m.in.marks[m.at][0]&fact != 0 }

// object returns a handle on the element.
func (m match) object(ctx context.Context) (runtime.RemoteObjectID, error) {
	return callForObject(ctx, m.in.found, `function(i) { return this.els[i]; }`, m.at)
}

// search looks for the elements in one page.
func (f *pageFrame) search(ctx context.Context, q findQuery, given ...runtime.RemoteObjectID) (*pageMatches, error) {
	args := make([]any, 0, 2+len(given))
	args = append(args, q, f.listed)
	for _, id := range given {
		args = append(args, id)
	}
	found, err := callForObject(ctx, f.doc, findJS, args...)
	if err != nil {
		return nil, err
	}
	m := &pageMatches{page: f, found: found}
	if err := callOn(ctx, found, `function() { return this.marks; }`, &m.marks); err != nil {
		return nil, err
	}
	return m, nil
}

// plainName is a name without the spaces at its ends and with one space for
// every other run of spaces and line breaks. Some versions of Chrome report
// "Search plants " for a field inside its label. A name of nothing but spaces
// stays as it is, so that it doesn't match every element.
func plainName(name string) string {
	if plain := onOneLine(name); plain != "" {
		return plain
	}
	return name
}

// searchRole looks for the elements with a role and an accessible name in one
// page. hidden is how many are hidden from assistive technology and can't be
// found this way.
func (f *pageFrame) searchRole(ctx context.Context, role, name string) (m *pageMatches, hidden int, err error) {
	about, err := ask(ctx, dom.DescribeNode, dom.DescribeNodeParams{ObjectID: f.doc})
	if err != nil {
		return nil, 0, err
	}
	// Asked for both at once, the browser misses a file field: it compares another name
	// than the one that it returns. Asked for a name alone, it leaves out spaces in the
	// text of a label, but not those in the name that it is asked for.
	name = plainName(name)
	query := accessibility.QueryAXTreeParams{ObjectID: f.doc, Role: role}
	if role == "" {
		query.AccessibleName = name
	}
	tree, err := ask(ctx, accessibility.QueryAXTree, query)
	if err != nil {
		return nil, 0, err
	}
	var nodes []cdp.BackendNodeID
	for _, n := range tree.Nodes {
		switch {
		case n == nil || n.BackendDOMNodeID == 0:
		case role != "" && name != "" && plainName(axValueString(n.Name)) != name:
		case n.FrameID != "" && about.Node != nil && about.Node.FrameID != "" && n.FrameID != about.Node.FrameID:
			// Part of an embedded page, which is searched by itself.
		case n.Ignored:
			hidden++
		default:
			nodes = append(nodes, n.BackendDOMNodeID)
		}
	}
	given := make([]runtime.RemoteObjectID, len(nodes))
	errs := make([]error, len(nodes))
	at := make([]int, len(nodes))
	for i := range at {
		at[i] = i
	}
	atOnce(at, func(i int) { given[i], errs[i] = resolveNode(ctx, f.ctx, nodes[i], f.group) })
	kept := given[:0]
	for i, id := range given {
		switch {
		case errs[i] == nil:
			kept = append(kept, id)
		case !isPageGone(errs[i]):
			return nil, 0, errs[i]
		}
	}
	m, err = f.search(ctx, findQuery{Given: true}, kept...)
	return m, hidden, err
}

// countHidden counts the elements that have the role or the name but are hidden
// from assistive technology.
func (f *pageFrame) countHidden(ctx context.Context, role, name string) int {
	most := 0
	for _, q := range []accessibility.QueryAXTreeParams{{Role: role}, {AccessibleName: plainName(name)}} {
		if q.Role == "" && q.AccessibleName == "" {
			continue
		}
		q.ObjectID = f.doc
		tree, err := ask(ctx, accessibility.QueryAXTree, q)
		if err != nil {
			continue
		}
		n := 0
		for _, node := range tree.Nodes {
			if node != nil && node.Ignored {
				n++
			}
		}
		most = max(most, n)
	}
	return most
}

// showInTab scrolls the element of an embedded page into view and waits until
// the page draws. The browser doesn't draw an embedded page of another site that is
// out of view, and such a page answers a search by role late or not at all.
func (f *pageFrame) showInTab(limit context.Context) error {
	for p := f; p.parent != nil; p = p.parent {
		ctx, cancel := within(limit, p.parent.ctx)
		_, err := ask(ctx, dom.ScrollIntoViewIfNeeded, dom.ScrollIntoViewIfNeededParams{ObjectID: p.owner})
		cancel()
		if err != nil {
			return err
		}
	}
	ctx, cancel := within(limit, f.ctx)
	defer cancel()
	return callOn(ctx, f.doc, `function() {
  var win = this.defaultView;
  return new Promise(function(done) { win.requestAnimationFrame(function() { done(true); }); });
}`, nil)
}

// countClosed counts the closed web components in the page. No script can look
// into them.
func (f *pageFrame) countClosed(ctx context.Context) int {
	all := int64(-1)
	inside := true
	r, err := ask(ctx, dom.DescribeNode, dom.DescribeNodeParams{ObjectID: f.doc, Depth: &all, Pierce: &inside})
	if err != nil || r.Node == nil {
		return 0
	}
	n := 0
	var walk func(*cdp.Node)
	walk = func(node *cdp.Node) {
		for _, root := range node.ShadowRoots {
			if root.ShadowRootType == cdp.ShadowRootTypeClosed {
				n++
			}
			walk(root)
		}
		for _, c := range node.Children {
			walk(c)
		}
	}
	walk(r.Node)
	return n
}

// readableSelector asks the browser whether it understands a CSS selector.
func readableSelector(ctx context.Context, group, selector string) (bool, error) {
	doc, err := documentOf(ctx, group)
	if err != nil {
		return false, err
	}
	var ok bool
	err = callOn(ctx, doc, `function(s) {
  try { this.createDocumentFragment().querySelector(s); return true; } catch (e) { return false; }
}`, &ok, selector)
	return ok, err
}

// inOrder brings the matches of a page and of the pages in it into document
// order.
func inOrder(f *pageFrame, found map[*pageFrame]*pageMatches) []match {
	var all []match
	own := found[f]
	next := 0
	upTo := func(pagesBefore int) {
		if own == nil {
			return
		}
		for ; next < len(own.marks) && own.marks[next][1] <= pagesBefore; next++ {
			all = append(all, match{in: own, at: next})
		}
	}
	for i, c := range f.children {
		upTo(i)
		all = append(all, inOrder(c, found)...)
	}
	upTo(len(f.children))
	return all
}

// describe says what the match is and where: `button "Delete", near "Anna
// Delete", in embedded page Payment (pay.example)`.
func (m match) describe(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var facts elementFacts
	id, err := m.object(ctx)
	if err == nil {
		err = callOn(ctx, id, describeJS, &facts)
	}
	if err != nil {
		return "an element that has just changed"
	}
	text := facts.Role
	if facts.Name != "" {
		text += fmt.Sprintf(" %q", facts.Name)
	}
	if facts.Near != "" {
		text += fmt.Sprintf(", near %q", facts.Near)
	}
	if in := placeOf(m.in.page, facts.Component); in != "" {
		text += ", in " + in
	}
	return text
}

// placeOf names where an element is, "" for the page itself outside of any
// component.
func placeOf(page *pageFrame, component string) string {
	var parts []string
	if component != "" {
		parts = append(parts, "open web component "+component)
	}
	if in := page.in(); in != "" {
		parts = append(parts, in)
	}
	return strings.Join(parts, " in ")
}
