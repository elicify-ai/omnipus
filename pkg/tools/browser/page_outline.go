package browser

// page_outline.go: the outline that browser_snapshot returns. It is the tree
// that a screen reader gets, one line per element, with the embedded pages in
// their place.

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
)

// outlineLine is one line of an outline.
type outlineLine struct {
	// text ends with a line break and holds the indentation.
	text string
	// parent is the number of the line that this one stands under, -1 for none.
	parent int
	// hasValue: the element holds a value.
	hasValue bool
}

// outliner builds the outline of a tab.
type outliner struct {
	// trees holds what the pages answered.
	trees map[*pageFrame][]*accessibility.Node
	// whole is false when only one page was asked for. The pages in it are then
	// named and not shown.
	whole bool
	lines []outlineLine
	// occurrence counts the elements with the same role and name, over all pages
	// in the order of the outline. A search with index counts the same way.
	occurrence map[string]int
}

// outlineOf returns the outline of the pages: of the whole tab, or of one page
// when frame names it. An embedded page that doesn't answer is named with the
// reason.
func outlineOf(pages *pageFrames, tool, frame string) ([]outlineLine, error) {
	wanted, err := pages.choose(tool, frame)
	if err != nil {
		return nil, err
	}
	o := &outliner{
		trees:      make(map[*pageFrame][]*accessibility.Node, len(wanted)),
		whole:      strings.TrimSpace(frame) == "",
		occurrence: make(map[string]int),
	}
	if first := wanted[0]; first.notLookedInto != "" {
		return nil, fmt.Errorf("%s: the embedded page %s could not be read: %s.", tool, first.withAddress(), first.notLookedInto)
	}

	answers := make([][]*accessibility.Node, len(wanted))
	errs := make([]error, len(wanted))
	var ready, asleep []int
	for i, f := range wanted {
		switch {
		case f.notLookedInto != "":
		case f.session != nil && !f.inView:
			asleep = append(asleep, i)
		default:
			ready = append(ready, i)
		}
	}
	read := func(i int) { answers[i], errs[i] = pages.outline(wanted[i]) }
	atOnce(ready, read)
	// These are scrolled into view first, and only one place can be in view.
	for _, i := range asleep {
		read(i)
	}
	if errs[0] != nil {
		if wanted[0].parent == nil {
			return nil, fmt.Errorf("%s: could not read the page's accessibility tree: %w", tool, errs[0])
		}
		return nil, fmt.Errorf("%s: the embedded page %s could not be read: %s.",
			tool, wanted[0].withAddress(), wanted[0].notLookedInto)
	}
	for i, f := range wanted {
		if errs[i] == nil {
			o.trees[f] = answers[i]
		}
	}
	o.page(wanted[0], 0, -1)
	return o.lines, nil
}

// page adds the lines of one page.
func (o *outliner) page(f *pageFrame, depth, parent int) {
	nodes := o.trees[f]
	byID := make(map[accessibility.NodeID]*accessibility.Node, len(nodes))
	for _, n := range nodes {
		if n != nil {
			byID[n.NodeID] = n
		}
	}
	hasParent := make(map[accessibility.NodeID]bool, len(nodes))
	for _, n := range byID {
		for _, id := range n.ChildIDs {
			hasParent[id] = true
		}
	}
	embedded := make(map[cdp.BackendNodeID]*pageFrame, len(f.children))
	for _, child := range f.children {
		if child.ownerNode != 0 {
			embedded[child.ownerNode] = child
		}
	}
	shown := make(map[*pageFrame]bool, len(f.children))

	var walk func(n *accessibility.Node, depth, parent int)
	walk = func(n *accessibility.Node, depth, parent int) {
		if n == nil {
			return
		}
		if child := embedded[n.BackendDOMNodeID]; child != nil && n.BackendDOMNodeID != 0 && !shown[child] {
			shown[child] = true
			o.embeddedPage(child, depth, parent)
			return
		}
		// The browser marks many wrappers as ignored. What is in them stands at their
		// place, or the outline would show levels that nobody sees.
		if !n.Ignored {
			value := axValueString(n.Value)
			line := renderSnapshotLine(depth, axValueString(n.Role), axValueString(n.Name), value, o.occurrence)
			parent = o.add(line, parent, value != "")
			depth++
		}
		for _, id := range n.ChildIDs {
			walk(byID[id], depth, parent)
		}
	}
	for _, n := range nodes {
		if n != nil && !hasParent[n.NodeID] {
			walk(n, depth, parent)
		}
	}
	// A page whose element has no place in the tree, or that was not opened.
	for _, child := range f.children {
		if !shown[child] {
			o.embeddedPage(child, depth, parent)
		}
	}
}

// embeddedPage adds the line that names an embedded page, and its contents.
func (o *outliner) embeddedPage(f *pageFrame, depth, parent int) {
	line := strings.Repeat(snapshotIndent, depth) + f.in()
	_, answered := o.trees[f]
	switch {
	case f.notLookedInto != "":
		line += ": not looked into, " + f.notLookedInto
	case !o.whole:
		line += ": not shown, name it with frame"
	}
	at := o.add(line+"\n", parent, false)
	if answered {
		o.page(f, depth+1, at)
	}
}

func (o *outliner) add(text string, parent int, hasValue bool) int {
	o.lines = append(o.lines, outlineLine{text: applySensitiveReplacer(text), parent: parent, hasValue: hasValue})
	return len(o.lines) - 1
}

// outlinePart returns the part of the outline that starts at the position from
// and has at most limit characters.
func outlinePart(tool string, lines []outlineLine, from, limit int) (snapshotRender, error) {
	var all strings.Builder
	for _, l := range lines {
		all.WriteString(l.text)
	}
	part, err := partOf(tool, all.String(), from, limit)
	if err != nil {
		return snapshotRender{}, err
	}
	text := part.text
	if before := all.String()[:byteOffset(all.String(), part.from)]; text != "" && before != "" && !strings.HasSuffix(before, "\n") {
		text = "..." + text // the rest of a line; words of the page never begin one
	}
	r := snapshotRender{Text: text, Truncated: part.cut(), chars: part.next - part.from}
	at := 0
	for _, l := range lines {
		end := at + utf8.RuneCountInString(l.text)
		if end > part.from && at < part.next {
			r.NodeCount++
			if l.hasValue {
				r.ValueNodes++
			}
		} else {
			r.OmittedCount++
		}
		at = end
	}
	if part.cut() {
		r.Text += "\n[" + part.name() + "]"
	}
	r.OutputBytes = len(r.Text)
	return r, nil
}

// maxLineAbove limits a line that a found line stands under. The name of a table
// row, for example, holds the text of all its cells.
const maxLineAbove = 200

// outlineSearch returns the lines with the words, ignoring case, each with the
// lines that it stands under, and at most limit characters of them.
//
// The words of a text are also the name of the button or row around it. Such a
// line is not a place of its own: it is shown above the one in it.
func outlineSearch(tool string, lines []outlineLine, words string, limit int) (snapshotRender, error) {
	hits := make([]bool, len(lines))
	above := make([]bool, len(lines))
	for i, l := range lines {
		each(l.text, words, func(int, int) { hits[i] = true })
		if hits[i] {
			for p := l.parent; p >= 0 && !above[p]; p = lines[p].parent {
				above[p] = true
			}
		}
	}

	r := snapshotRender{}
	var places strings.Builder
	at, found, shown := 0, 0, 0
	inResult := make(map[int]bool)
	for i, l := range lines {
		if hits[i] && !above[i] {
			found++
			// Once a place finds no room, none after it is shown.
			if shown == found-1 && shown < maxPlaces {
				place, path := outlinePlace(lines, i, words, at)
				size := utf8.RuneCountInString(place)
				if shown == 0 || r.chars+size <= limit {
					shown++
					r.chars += size
					places.WriteString(place)
					for _, p := range path {
						inResult[p] = true
					}
				}
			}
		}
		at += utf8.RuneCountInString(l.text)
	}
	if found == 0 {
		return r, notFoundIn(tool, words, at)
	}
	r.Text = fmt.Sprintf("%s found, %d shown, in an outline of %d characters\n", count(found, "place"), shown, at) +
		places.String()
	for i := range inResult {
		r.NodeCount++
		if lines[i].hasValue {
			r.ValueNodes++
		}
	}
	r.OmittedCount = len(lines) - r.NodeCount
	r.Truncated = found > shown
	r.OutputBytes = len(r.Text)
	return r, nil
}

// outlinePlace is one place of a search: the line number i, which starts at the
// position at, under the lines that it stands in. path holds the numbers of all
// of them, the found one first.
func outlinePlace(lines []outlineLine, i int, words string, at int) (place string, path []int) {
	for p := i; p >= 0; p = lines[p].parent {
		path = append(path, p)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "\nposition %d:\n", at)
	for k := len(path) - 1; k > 0; k-- {
		out.WriteString(shorten(strings.TrimSuffix(lines[path[k]].text, "\n"), maxLineAbove) + "\n")
	}
	out.WriteString(aroundWords(lines[i].text, words))
	return out.String(), path
}

// aroundWords returns a line, or of a long one its beginning and the text around
// the first place of words.
func aroundWords(line, words string) string {
	runes := []rune(line)
	if len(runes) <= maxPlaceLine {
		return line
	}
	first, length := -1, 0
	each(line, words, func(at, n int) {
		if first < 0 {
			first, length = at, n
		}
	})
	from := max(first-placeChars, 0)
	to := min(first+length+placeChars, len(runes))
	var out strings.Builder
	if from > placeChars {
		out.WriteString(string(runes[:placeChars]) + "...")
	} else {
		from = 0
	}
	out.WriteString(string(runes[from:to]))
	if to < len(runes) {
		out.WriteString("...\n")
	}
	return out.String()
}

// maxPlaceLine is the longest line that a search shows whole.
const maxPlaceLine = 500
