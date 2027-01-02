package browser

// form_fill.go: how a field gets its contents, and the option fields of
// browser_type, which fills a whole form in one call.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp/kb"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// maxFormFields is how many fields one call fills.
	maxFormFields = 40
	// maxShownValue is how much of the present value of a field is reported.
	maxShownValue = 200
)

// errPersonActed ends an action because a person clicked or typed in the tab.
var errPersonActed = errors.New("a person clicked or typed in this tab while this was running, so it stopped")

// ---------------------------------------------------------------------------
// One field
// ---------------------------------------------------------------------------

// fieldState is what a field is and shows.
type fieldState struct {
	// Kind is "text", "set" for fields whose value has a fixed form (a date, a
	// colour, a slider), "select", "check", "radio", "file", or "other".
	Kind string `json:"kind"`
	// Type is the type of an input, such as "date".
	Type    string `json:"type"`
	Locked  bool   `json:"locked"`
	Checked bool   `json:"checked"`
	Value   string `json:"value"`
	// Secret is set for a password field. Its value stays in the page.
	Secret bool `json:"secret"`
	// Empty is set when the field holds nothing. A dropdown can show no words and
	// still have an option chosen, and a password is not in Value.
	Empty bool `json:"empty"`
	// Rich is set for an editable part of a page that is not a form field.
	Rich bool `json:"rich"`
	// Gone is set when the page has taken the element out.
	Gone bool `json:"gone"`
}

// editorTextJS reads the lines of an editable part of a page. innerText can't be
// used for that: it tells one line break as one or as two, depending on whether
// the editor keeps its lines in blocks with a space between them, and an empty
// line in a block of its own as three.
const editorTextJS = `
  function editorText(root) {
    var lines = [], line = null; // null: nothing of the next line is there yet
    function end() { lines.push(line === null ? '' : line); line = null; }
    function endOfBlock() { if (line !== null) { end(); } }
    function read(node, style) {
      if (node.nodeType === 3) {
        if (style.visibility !== 'visible') { return; }
        var keepsBreaks = /pre|break-spaces/.test(style.whiteSpace);
        (keepsBreaks ? node.data.split('\n') : [node.data]).forEach(function(part, i) {
          if (i > 0) { end(); }
          if (!keepsBreaks) {
            part = part.replace(/[ \t\r\n\f]+/g, ' ');
            if (line === null || / $/.test(line)) { part = part.replace(/^ /, ''); }
          }
          if (part) { line = (line || '') + part; }
        });
      } else if (node.localName === 'br') {
        end(); // at the end of a block it begins no line of its own
      } else if (node.nodeType === 1) {
        var own = node.ownerDocument.defaultView.getComputedStyle(node);
        if (own.display === 'none') { return; }
        var block = !/^(inline|contents|ruby)/.test(own.display);
        if (block) { endOfBlock(); }
        node.childNodes.forEach(function(child) { read(child, own); });
        if (block) { endOfBlock(); }
      }
    }
    read(root, null);
    endOfBlock();
    return lines.join('\n');
  }
`

const fieldStateJS = `function() {` + editorTextJS + `
  var tag = this.localName, type = tag === 'input' ? this.type : '', role = this.getAttribute('role') || '';
  var s = {kind: 'other', type: type, checked: false, value: '', secret: type === 'password',
    empty: tag === 'select' ? this.selectedOptions.length === 0 :
      this.isContentEditable ? this.textContent === '' : !this.value, gone: !this.isConnected,
    locked: !!this.readOnly || this.matches(':disabled') || this.getAttribute('aria-disabled') === 'true'};
  if (tag === 'select') {
    s.kind = 'select';
    s.value = Array.prototype.map.call(this.selectedOptions, function(o) { return o.textContent.trim(); }).join(', ');
  } else if (type === 'checkbox' || type === 'radio') {
    s.kind = type === 'radio' ? 'radio' : 'check';
    s.checked = this.checked;
  } else if (tag !== 'input' && /^(checkbox|switch|menuitemcheckbox|radio|menuitemradio)$/.test(role)) {
    s.kind = /radio$/.test(role) ? 'radio' : 'check';
    s.checked = this.getAttribute('aria-checked') === 'true';
  } else if (type === 'file') {
    s.kind = 'file';
  } else if (/^(date|time|month|week|datetime-local|color|range)$/.test(type)) {
    s.kind = 'set';
    s.value = this.value;
  } else if (tag === 'textarea' || (tag === 'input' && !/^(button|submit|reset|image|hidden)$/.test(type))) {
    s.kind = 'text';
    s.value = s.secret ? '' : this.value;
  } else if (this.isContentEditable) {
    s.kind = 'text';
    s.rich = true;
    s.value = editorText(this);
  }
  return s;
}`

// writeFieldJS writes a value and tells the page, as if a person had done it.
//
// The value goes through the setter of the browser and not through the one of
// the element: page frameworks put their own on the element, take the value for
// one they wrote themselves, and put the old text back later.
const writeFieldJS = `function(value) {
  if (this.isContentEditable) {
    this.textContent = value;
  } else if (this.localName === 'select') {
    this.selectedIndex = -1;
  } else {
    var win = this.ownerDocument.defaultView;
    var kind = this.localName === 'textarea' ? win.HTMLTextAreaElement : win.HTMLInputElement;
    Object.getOwnPropertyDescriptor(kind.prototype, 'value').set.call(this, value);
  }
  this.dispatchEvent(new Event('input', {bubbles: true}));
  this.dispatchEvent(new Event('change', {bubbles: true}));
}`

// focusAtEndJS puts the cursor behind the text of a field that doesn't have the
// focus yet. In one that has it the cursor stays where it is.
const focusAtEndJS = `function() {
  if (this.getRootNode().activeElement === this) { return; }
  this.focus();
  if (this.isContentEditable) {
    var end = this.ownerDocument.createRange();
    end.selectNodeContents(this);
    end.collapse(false);
    var selection = this.ownerDocument.defaultView.getSelection();
    selection.removeAllRanges();
    selection.addRange(end);
  } else if (typeof this.setSelectionRange === 'function') {
    // Fields for e-mail and numbers have no cursor position to set.
    try { this.setSelectionRange(this.value.length, this.value.length); } catch (e) {}
  }
}`

// hasFocusJS says whether what is typed now goes into the element. An embedded page
// has the focus only while its <iframe> has it in the page around it.
const hasFocusJS = `function() {
  var at = this.isConnected && this.getRootNode().activeElement;
  return !!at && (at === this || this.contains(at) || this.isContentEditable && at.isContentEditable && at.contains(this));
}`

// tookTextJS says whether the field holds the text, however the page writes it. A
// field that is gone took it: the page went on.
const tookTextJS = `function(text) {
  function plain(s) { return s.replace(/[^\p{L}\p{N}]/gu, '').toLowerCase(); }
  return !this.isConnected || plain((this.isContentEditable ? this.textContent : this.value) || '').includes(plain(text));
}`

var (
	// errFocusLost ends typing before it begins: the text would go into another field.
	errFocusLost = errors.New("the field lost the focus, so the typing stopped. Look at the page")
	// errFocusLeft is the same for a text that was on its way.
	errFocusLeft = errors.New("the field lost the focus while the text went in, so some of it may be in another field. " +
		"Look at the page")
)

// hasFocus reports whether what is typed now goes into the element. A page of its own
// process gets its input directly, so the pages around that don't count.
func (el *foundElement) hasFocus() (has bool, err error) {
	if err = el.call(hasFocusJS, &has); err != nil || !has {
		return false, err
	}
	for f := el.page; f != nil && f.parent != nil && f.session == nil; f = f.parent {
		if err = callOn(f.parent.ctx, f.owner, hasFocusJS, &has); err != nil || !has {
			return false, err
		}
	}
	return true, nil
}

// keepsFocus is asked right before a text goes to the field that has the focus.
func (el *foundElement) keepsFocus() error {
	has, err := el.hasFocus()
	if err == nil && !has {
		return errFocusLost
	}
	return err
}

// gotText is asked right after a text went out. Some pages move on to the next field by
// themselves; then the field holds its text. A page that doesn't answer now is asked
// again when the field is read.
func (el *foundElement) gotText(text string) error {
	if has, err := el.hasFocus(); has || err != nil {
		return nil //nolint:nilerr // See above.
	}
	var took bool
	if err := el.call(tookTextJS, &took, text); err == nil && !took {
		return errFocusLeft
	}
	return nil
}

func (el *foundElement) state() (fieldState, error) {
	var s fieldState
	err := el.call(fieldStateJS, &s)
	return s, err
}

// clearField empties the field and gives it the focus. The page may refuse it, and
// that is an error. No error names what the field holds. emptied says that the field
// was empty, also when something failed after that.
func (el *foundElement) clearField(s fieldState, p *pointer) (emptied bool, err error) {
	if s.Kind == "other" || s.Kind == "file" {
		return false, errors.New("this element is not an editable field, so there is nothing to clear")
	}
	if s.Locked {
		return false, errors.New("the field can't be edited right now (it is read-only or disabled), so it was not cleared")
	}
	if err = p.mayChange(el.ctx); err != nil {
		return false, err
	}
	el.sent = true
	if err = el.call(writeFieldJS, nil, ""); err != nil {
		return false, err
	}
	if err = el.checkCleared(s); err != nil {
		return false, err
	}
	// The focus is the last chance for the page to put the old text back. Without
	// a second look the new text would land behind it.
	if err = p.mayChange(el.ctx); err != nil {
		return true, err
	}
	if err = el.focusAtEnd(); err != nil {
		return true, err
	}
	if err = el.checkCleared(s); err != nil {
		return false, err
	}
	return true, nil
}

func (el *foundElement) checkCleared(before fieldState) error {
	after, err := el.state()
	switch {
	case err != nil:
		return err
	case after.Gone:
		return errors.New("the page removed or replaced the field while it was cleared. Check the page and try again")
	case !after.Empty && before.Type != "color" && before.Type != "range": // those are never empty
		return errors.New("the clear did not hold: the page put the old value back")
	}
	return nil
}

// behindDialog reports that err only says that the page stopped answering,
// because it opened a dialog. An input that was on its way has arrived then.
func behindDialog(dialog dialogWatch, err error) bool {
	return dialog.opened() != nil && errors.Is(err, context.Canceled)
}

// typeText types text into the element and returns how many characters were
// sent. The text goes in at once, or slowly with one key for each character: a line
// break is the Enter key then. s is the state before. p asks before every input
// whether a person acted in the tab, and then the error is errPersonActed.
func (el *foundElement) typeText(text string, slowly bool, s fieldState, p *pointer) (typed int, err error) {
	switch {
	case s.Kind == "file":
		return 0, errors.New("this is a file field. Use browser_upload_file")
	case s.Locked:
		return 0, errors.New("the field can't be edited right now (it is read-only or disabled), so nothing was typed")
	case s.Kind == "set" && text != "":
		return el.setValue(text, s, p)
	}
	if err = p.mayChange(el.ctx); err != nil {
		return 0, err
	}
	if err = el.focusAtEnd(); err != nil {
		return 0, err
	}
	if slowly || text == "" {
		return el.typeKeys(text, p)
	}
	if err = el.keepsFocus(); err != nil {
		return 0, err
	}
	typed, err = el.enter(p, utf8.RuneCountInString(text), func() error { return p.insertText(el.ctx, text) })
	if err != nil {
		return typed, err
	}
	return typed, el.gotText(text)
}

// typeKeys types text into the field that has the focus, one key for each
// character. After the first one the page may move the focus on, as it does between the
// boxes of a code or a date.
func (el *foundElement) typeKeys(text string, p *pointer) (typed int, err error) {
	if text != "" {
		if err = el.keepsFocus(); err != nil {
			return 0, err
		}
	}
	for _, r := range text {
		press := func() error { return p.keyEventsOf(el.ctx, string(r)) }
		if _, hasKey := kb.Keys[r]; !hasKey && r != '\n' {
			// No key gives this character, for example a part of an emoji.
			press = func() error { return p.insertText(el.ctx, string(r)) }
		}
		n, err := el.enter(p, 1, press)
		typed += n
		if err != nil {
			return typed, err
		}
	}
	return typed, nil
}

// enter sends one input with count characters and returns how many of them went
// out. A key whose keydown opens a dialog types nothing: the browser drops the
// character that is sent while the dialog is open.
func (el *foundElement) enter(p *pointer, count int, send func() error) (int, error) {
	before := p.pressed
	err := send()
	el.sent = el.sent || p.sent
	if p.sign != nil {
		p.sign, count = nil, 0
	}
	var taken *personActedError
	switch {
	case errors.As(err, &taken):
		return 0, errPersonActed
	case err != nil && (p.pressed == before || !behindDialog(p.dialog, err)):
		return 0, err
	}
	return count, err
}

// mayChange is asked right before a change of a field that is no input. A person who
// acted in the tab ends the form there.
func (p *pointer) mayChange(ctx context.Context) error {
	err := p.mayGoOn(ctx)
	var taken *personActedError
	if errors.As(err, &taken) {
		return errPersonActed
	}
	return err
}

// insertText puts a text in at once, without keys.
func (p *pointer) insertText(ctx context.Context, text string) error {
	if err := p.mayGoOn(ctx); err != nil {
		return err
	}
	p.pressed++
	return newTabCommand(input.InsertText, input.InsertTextParams{Text: text}).Do(ctx, p.page)
}

func (el *foundElement) focusAtEnd() error {
	if _, err := ask(el.ctx, dom.ScrollIntoViewIfNeeded, dom.ScrollIntoViewIfNeededParams{ObjectID: el.id}); err != nil {
		return err
	}
	// The browser refuses to focus what can't have the focus.
	if err := el.call(focusAtEndJS, nil); err != nil {
		return err
	}
	_, err := ask(el.ctx, dom.Focus, dom.FocusParams{ObjectID: el.id})
	return err
}

// setValue writes the value of a field with a fixed form. Keys would depend on
// the language of the browser: a date begins with the day in one and with the
// month in the other.
func (el *foundElement) setValue(text string, s fieldState, p *pointer) (int, error) {
	total := utf8.RuneCountInString(text)
	if err := p.mayChange(el.ctx); err != nil {
		return 0, err
	}
	el.sent = true
	// The page gets its events only after the value is in the field.
	if err := el.call(writeFieldJS, nil, text); err != nil {
		if behindDialog(p.dialog, err) {
			return total, err
		}
		return 0, err
	}
	after, err := el.state()
	if err != nil {
		return total, err
	}
	if after.Empty {
		return 0, fmt.Errorf("the field did not take the text. A field of the type %s needs %s", s.Type, valueForms[s.Type])
	}
	return total, nil
}

// valueForms says how the browser wants the values of fields with a fixed form.
var valueForms = map[string]string{
	"date":           "YYYY-MM-DD",
	"time":           "HH:MM",
	"month":          "YYYY-MM",
	"week":           "YYYY-Www, for example 2026-W05",
	"datetime-local": "YYYY-MM-DDTHH:MM",
	"color":          "#rrggbb",
	"range":          "a number",
}

// setChecked switches a check box on or off, with a click only when it is not
// that way already.
func (el *foundElement) setChecked(tool string, want bool, s fieldState, p *pointer) error {
	switch {
	case s.Kind != "check" && s.Kind != "radio":
		return errors.New("this is not a check box")
	case s.Checked == want:
		return nil
	case s.Kind == "radio" && !want:
		return errors.New("a radio button can't be switched off. Choose another one of its group")
	case s.Locked:
		return errors.New("the check box can't be changed right now (it is disabled)")
	}
	x, y, err := el.restingPoint()
	if err != nil {
		return err
	}
	if err = el.checkInView(tool); err != nil {
		return err
	}
	_, err = el.enter(p, 0, func() error {
		if pressErr := p.press(el.ctx, spot{own: position{X: x, Y: y}}, input.MouseButtonLeft, 1); pressErr != nil {
			return pressErr
		}
		return p.lift(el.ctx)
	})
	if err != nil {
		return err
	}
	after, err := el.state()
	if err != nil {
		return err
	}
	if after.Checked != want {
		return errors.New("it was clicked, but it did not change")
	}
	return nil
}

// chooseByLabelOrValue chooses options of a dropdown. Each of wanted is the
// words of an option or its value; the words come first.
func (el *foundElement) chooseByLabelOrValue(tool string, wanted []string, p *pointer) error {
	var labels []string
	err := el.call(`function(wanted) {
	  var options = Array.from(this.options || []);
	  return wanted.map(function(w) {
	    var words = options.find(function(o) { return o.textContent.trim() === w.trim(); });
	    var value = options.find(function(o) { return o.value.trim() === w.trim(); });
	    return words || !value ? w : value.textContent;
	  });
	}`, &labels, wanted)
	if err != nil {
		return err
	}
	if err = p.mayChange(el.ctx); err != nil {
		return err
	}
	_, err = chooseOptions(el, tool, "label", labels)
	return err
}

// ---------------------------------------------------------------------------
// The option fields
// ---------------------------------------------------------------------------

// formField is one entry of fields.
type formField struct {
	loc Locator
	// what is the one of text, option, checked and saved_login that is given.
	what    string
	text    string
	options []string
	checked bool

	state fillState
	// place says where the field is, "" in the main page.
	place string
	// sent is set when something may have reached the field.
	sent bool
	// typed is how many characters were typed, emptied whether the field was
	// emptied first.
	typed   int
	emptied bool
	// shows is what the field shows when that is not what was typed.
	shows    string
	hasShows bool
	// remember is what came of the box next to a code that remembers this device.
	remember rememberTick
	// unread is set when a dialog came before anybody could look at the field
	// again.
	unread bool
	err    error
}

// waitFor runs the check before the field is filled. Only a box that has to change is
// clicked, and only a click needs a spot on the screen.
func (f *formField) waitFor(el *foundElement, tool string) error {
	if f.what == "checked" {
		// A page that gives no answer here gets its message from the check below.
		if s, err := el.state(); err == nil && s.needsClick(f.checked) {
			_, err = waitElementActionable(el, tool)
			return err
		}
	}
	return waitElementReady(el, tool)
}

// needsClick reports whether setChecked clicks to get what is wanted.
func (s fieldState) needsClick(want bool) bool {
	return s.Checked != want && (s.Kind == "check" || s.Kind == "radio" && want)
}

type fillState string

const (
	fieldNotTried fillState = "not tried"
	fieldFilled   fillState = "filled"
	fieldFailed   fillState = "failed"
)

// refusal explains why the whole call was refused before the first field.
func (f *formField) refusal(tool string, number int, reason string) error {
	reason = strings.TrimRight(strings.TrimPrefix(reason, tool+": "), ".")
	return fmt.Errorf("%s: field %d (%s): %s. No field was filled.", tool, number, f.name(), reason)
}

func (f *formField) name() string {
	if f.loc.empty() {
		return "without a name"
	}
	return f.loc.String()
}

// parseFormFields reads the option fields. The error is the message for the
// agent.
func parseFormFields(tool string, raw any) ([]*formField, error) {
	var entries []map[string]any
	switch list := raw.(type) {
	case []map[string]any:
		entries = list
	case []any:
		for i, item := range list {
			entry, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s: field %d is not an object. No field was filled.", tool, i+1)
			}
			entries = append(entries, entry)
		}
	default:
		return nil, fmt.Errorf("%s: fields must be a list. No field was filled.", tool)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s: fields is empty. No field was filled.", tool)
	}
	if len(entries) > maxFormFields {
		return nil, fmt.Errorf("%s: %d fields were given, at most %d are possible. Nothing was done.",
			tool, len(entries), maxFormFields)
	}
	fields := make([]*formField, len(entries))
	for i, entry := range entries {
		f := &formField{state: fieldNotTried}
		if reason := f.parse(tool, entry); reason != "" {
			return nil, f.refusal(tool, i+1, reason)
		}
		fields[i] = f
	}
	return fields, nil
}

// parse reads one entry and returns what is wrong with it.
func (f *formField) parse(tool string, entry map[string]any) string {
	if entry["selector"] == nil && entry["role"] == nil && entry["name"] == nil {
		return "name the field with selector, or role with name"
	}
	loc, err := parseLocatorArgs(tool, entry, false)
	if err != nil {
		return err.Error()
	}
	f.loc = loc
	if loc.empty() {
		return "name the field with selector, or role with name"
	}
	for _, what := range []string{"text", "option", "checked", "saved_login"} {
		if value, given := entry[what]; !given || value == nil {
			continue
		}
		if f.what != "" {
			return f.what + " and " + what + " can't be used together"
		}
		f.what = what
	}
	ok := true
	switch f.what {
	case "":
		return "say what to fill in with text, option, checked or saved_login"
	case "text":
		f.text, ok = entry["text"].(string)
		f.text = strings.ReplaceAll(f.text, "\r\n", "\n") // one line break, not two
	case "saved_login":
		f.text, ok = entry["saved_login"].(string)
	case "checked":
		f.checked, ok = entry["checked"].(bool)
	case "option":
		if f.options, _, err = stringOrStringArray(entry, "option"); err != nil {
			return err.Error()
		}
		if len(f.options) == 0 {
			return "option is empty"
		}
	}
	if !ok {
		return f.what + " has the wrong type"
	}
	return ""
}

const selectToolName = "browser_select_option"

// checkFormPermissions refuses the call when it holds a dropdown that the agent
// may not use here.
func checkFormPermissions(ctx context.Context, tool string, fields []*formField) error {
	for i, f := range fields {
		if f.what != "option" {
			continue
		}
		args := map[string]any{"label": f.options}
		for name, value := range map[string]string{
			"selector": f.loc.Selector, "role": f.loc.Role, "name": f.loc.Name, "frame": f.loc.Frame,
		} {
			if value != "" {
				args[name] = value
			}
		}
		switch toolPermission(ctx, selectToolName, args) {
		case ToolForbidden:
			return f.refusal(tool, i+1, selectToolName+" is not allowed here")
		case ToolNeedsApproval:
			return f.refusal(tool, i+1, selectToolName+" needs a person's approval; call it on its own")
		}
	}
	return nil
}

// formFill is one call that fills fields.
type formFill struct {
	tool string
	c    tabCall
	// sid is the session of the tab.
	sid string
	// single is set for the one field that the options of the call itself name.
	single bool
	fields []*formField
	// asked is the field for which a person entered a code on a card.
	asked          *askedField
	recordRemember rememberRecorder
	// login is the stored login that saved_login types.
	login *savedLogin
	// clear empties every text field in fields before its text is typed.
	clear bool
	// slowly types every text with one key for each character.
	slowly bool
	// stop reports whether a person acted in the tab since the form was begun.
	stop func() bool
	// handOver asks the person to act in the browser when err says that the page asks to
	// prove that one is there. It returns nil for every other error.
	handOver func(err error) *tools.ToolResult

	// dialog notices a dialog that the page opens because of an input. It also
	// ends the waits of c.
	dialog dialogWatch

	// stopped is what kept the call from ending well, nil when nothing did.
	stopped error
	// after is what the look after the last field adds to the result.
	after map[string]any
	// opened is the dialog that ended the call after something was filled in.
	opened *PendingDialog
}

// run checks all fields and then fills them in order. It stops at the first one
// that fails, and when the page opens a dialog: the call is done then. An error
// means that no field was touched.
func (ff *formFill) run() error {
	if !ff.single {
		for i, f := range ff.fields {
			_, done, err := findElements(ff.c, ff.tool, f.loc, lookToAct, elementAbsentTimeout)
			done()
			if err != nil {
				return f.refusal(ff.tool, i+1, ff.reason(f, err))
			}
		}
	}
	for _, f := range ff.fields {
		if ff.stop() {
			ff.stopped = errPersonActed
			return nil
		}
		f.err = onElement(ff.c, ff.tool, f.loc, lookToAct, false, func(el *foundElement) error {
			defer func() { f.sent = el.sent }()
			if err := f.waitFor(el, ff.tool); err != nil {
				return err
			}
			f.place = el.place
			return ff.fill(el, f)
		})
		if f.err != nil {
			switch {
			case ff.endedByDialog(f):
			case errors.Is(f.err, errPersonActed) && !f.sent:
				ff.stopped, f.err = f.err, nil // nothing in this field had begun
			default:
				f.state, ff.stopped = fieldFailed, f.err
			}
			return nil
		}
		f.state = fieldFilled
	}
	ff.c.settle()
	// The fields are filled now, and the last one may have sent the form. So a page that
	// gives no answer is a note, not a failure.
	ff.after = map[string]any{}
	ff.stopped = lookForCheck(ff.c.call, ff.after)
	if ff.opened = ff.dialog.opened(); ff.opened != nil {
		ff.after, ff.stopped = nil, nil // the look could only say that the page didn't answer
	}
	return nil
}

// endedByDialog reports whether the call is done because an input opened a
// dialog. f is the field at which the page stopped answering. It gets its state
// from what went out, because nobody can look at it now.
func (ff *formFill) endedByDialog(f *formField) bool {
	dialog := ff.dialog.opened()
	anySent := slices.ContainsFunc(ff.fields, func(f *formField) bool { return f.sent })
	if dialog == nil || !anySent || f.sent && !behindDialog(ff.dialog, f.err) {
		return false
	}
	ff.opened = dialog
	if !f.sent {
		return true // an earlier field opened it, this one was not tried
	}
	f.state, f.unread = fieldFilled, true
	if f.what == "text" || f.what == "ask_person" {
		f.emptied = f.emptied || ff.clear
		if f.typed < utf8.RuneCountInString(f.text) {
			f.state = fieldFailed
		}
	}
	return true
}

// dialogNote says which dialog ended the call and what is missing because of it.
func (ff *formFill) dialogNote() string {
	note := openedDialogNote(ff.opened)
	if ff.single {
		if f := ff.fields[0]; f.state == fieldFailed {
			note += strings.TrimPrefix(f.done(), ".") + "."
		}
		return note
	}
	filled := 0
	for i, f := range ff.fields {
		if f.state != fieldFilled {
			continue
		}
		filled++
		if f.unread {
			note += fmt.Sprintf(" What field %d shows now was not checked.", i+1)
		}
	}
	if filled < len(ff.fields) {
		note += fmt.Sprintf(" %d of %d fields were filled before that.", filled, len(ff.fields))
	}
	return note
}

// reason says why a field was not filled, for the agent. It has no full stop at
// the end.
func (ff *formFill) reason(f *formField, err error) string {
	dialog := ff.dialog.opened()
	switch {
	case errors.Is(err, errPersonActed):
		return ff.tool + ": " + err.Error() + f.done()
	case dialog != nil && !f.sent:
		return strings.TrimRight(dialogBlockedError(ff.tool, dialog).Error(), ".")
	case isCDPTimeout(err) && f.sent:
		if total := utf8.RuneCountInString(f.text); f.what == "text" && f.typed > 0 && f.typed < total {
			return fmt.Sprintf("%s: the time was up after %d of %d characters. "+
				"They are in the field; type the rest in another call, without clear", ff.tool, f.typed, total)
		}
		text := ff.tool + ": the page stopped answering while the field was filled. Look at the page before you repeat it"
		if f.typed == 0 {
			return text + f.emptiedFirst() // nobody knows whether the text arrived
		}
		return text + f.done()
	}
	text := strings.TrimRight(ff.c.actionError(ff.sid, ff.tool, f.loc, err), ".")
	if f.sent {
		text += f.done()
	}
	return text
}

// done says what happened to a field before the call stopped.
func (f *formField) done() string {
	out := f.emptiedFirst()
	if (f.what == "text" || f.what == "ask_person") && f.text != "" {
		out += fmt.Sprintf(". %d of %d characters were typed", f.typed, utf8.RuneCountInString(f.text))
	}
	return out
}

func (f *formField) emptiedFirst() string {
	if f.emptied {
		return ". The field was emptied"
	}
	return ""
}

func (ff *formFill) fill(el *foundElement, f *formField) (err error) {
	p, err := newPointer(el.ctx, ff.c.call, ff.stop, ff.dialog)
	if err != nil {
		return err
	}
	p.shared = ff.c.mouse(ff.sid)
	defer func() {
		if letGoErr := p.letGo(el.ctx); letGoErr != nil {
			err = errors.Join(err, letGoErr)
		}
	}()
	before, err := el.state()
	if err != nil {
		return err
	}
	if err = refuseCheck(ff.c.call, el); err != nil {
		return err
	}
	ff.c.change.act()
	switch f.what {
	case "option":
		return el.chooseByLabelOrValue(ff.tool, f.options, p)
	case "checked":
		return el.setChecked(ff.tool, f.checked, before, p)
	case "ask_person":
		if f.text, err = ff.asked.check(el, f.text); err != nil {
			return err
		}
		// Before the code: a page can go on by itself after the last character. It can
		// also change because of the tick, and then nothing is typed.
		if err = p.mayChange(el.ctx); err != nil {
			return err
		}
		f.remember, err = tickRemember(el.ctx, ff.c, ff.dialog, el.id, utf8.RuneCountInString(f.text), ff.recordRemember)
		if isPageGone(err) {
			return errFieldChanged
		}
		if err != nil {
			return err
		}
		f.typed, err = ff.asked.fill(el, p, f.text, ff.slowly)
		if el.sent {
			site := ""
			if err == nil && f.typed > 0 {
				site = ff.asked.site
			}
			rememberSignInFill(ff.c.tab, site)
		}
		if err != nil && f.typed < utf8.RuneCountInString(f.text) {
			f.remember = f.remember.still(el.ctx)
		}
		return err
	case "saved_login":
		// It replaces what is in the field. Nobody reads the field afterwards.
		return ff.login.fill(el, f.text, p)
	}

	switch {
	case before.Kind == "select" && !ff.single:
		return errors.New("this is a dropdown. Use option")
	case before.Kind == "check" || before.Kind == "radio":
		return errors.New("this is a check box or a radio button, not a text field. Use browser_click, or checked in fields")
	}
	want := f.text
	if ff.clear {
		if f.emptied, err = el.clearField(before, p); err != nil {
			return err
		}
	} else if before.Kind == "text" {
		want = before.Value + f.text
	}
	if f.text != "" || !ff.clear {
		f.typed, err = el.typeText(f.text, ff.slowly, before, p)
		if before.Secret && f.text != "" && (f.typed > 0 || el.sent) {
			rememberSignInFill(ff.c.tab, "")
		}
		if err != nil {
			return err
		}
	}
	after, err := el.state()
	if isPageGone(err) || err == nil && after.Gone {
		// The page reacted by showing something else. The text was typed.
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err // somebody stopped the call, or a dialog ended it
	}
	if err != nil {
		// The text was typed and may have been sent, so this is no failure of the field.
		logger.WarnCF("browser", "Could not read a field after typing", map[string]any{"error": err.Error()})
		f.unread = true
		return nil
	}
	if !after.Secret && before.Kind != "other" && after.Value != want {
		f.shows, f.hasShows = shorten(after.Value, maxShownValue), true
	}
	return nil
}

// unreadNote says which fields were filled but could not be read afterwards.
func (ff *formFill) unreadNote() string {
	if ff.opened != nil && !ff.single {
		return "" // dialogNote says it
	}
	var notes []string
	for i, f := range ff.fields {
		if !f.unread || f.state != fieldFilled {
			continue
		}
		field := "The field"
		if !ff.single {
			field = fmt.Sprintf("Field %d", i+1)
		}
		notes = append(notes, field+" was filled, but what it shows now could not be read. Look at the page.")
	}
	return strings.Join(notes, " ")
}

// textRule says what happens to the text that is already in a field, "" when no
// text was typed.
func (ff *formFill) textRule() string {
	if !slices.ContainsFunc(ff.fields, func(f *formField) bool { return f.what == "text" && f.state != fieldNotTried }) {
		return ""
	}
	if ff.clear {
		return "clear: true: a text field is emptied before its text is typed"
	}
	return "text is added to what a field already holds; clear: true empties it first"
}

// result lists every field.
func (ff *formFill) result() *tools.ToolResult {
	stopped := ff.stopped
	if stopped == nil {
		list := make([]map[string]any, len(ff.fields))
		for i, f := range ff.fields {
			list[i] = map[string]any{"field": f.name(), "state": string(f.state)}
			if f.place != "" {
				list[i]["in"] = f.place
			}
			if f.hasShows {
				list[i]["shows"] = f.shows
			}
			if f.state == fieldFailed { // only a dialog leaves one in a call that is done
				list[i]["reason"] = "the dialog came first" + f.done()
			}
		}
		result := map[string]any{"fields": list}
		if rule := ff.textRule(); rule != "" {
			result["note"] = rule
			if note := ff.unreadNote(); note != "" {
				result["note"] = rule + ". " + note
			}
		}
		if ff.opened != nil {
			result["dialog"] = ff.dialogNote()
		}
		maps.Copy(result, ff.after)
		return ff.marked(result, textResult)
	}

	if handed := ff.handOver(stopped); handed != nil {
		if note := ff.unreadNote(); note != "" {
			handed.ForLLM += " " + note
		}
		handed.ForLLM += ff.states()
		return handed
	}
	var why string
	at := slices.IndexFunc(ff.fields, func(f *formField) bool { return f.state != fieldFilled })
	switch {
	case errors.Is(stopped, errPersonActed):
		why = "a person clicked or typed in this tab, so the form was not finished"
	default:
		reason := strings.TrimPrefix(ff.reason(ff.fields[at], stopped), ff.tool+": ")
		why = fmt.Sprintf("field %d (%s): %s", at+1, ff.fields[at].name(), strings.TrimRight(reason, "."))
	}
	if note := ff.unreadNote(); note != "" {
		why += ". " + strings.TrimRight(note, ".")
	}
	return tools.ErrorResult(fmt.Sprintf("%s: %s. Filled fields stay filled.%s", ff.tool, why, ff.states()))
}

// marked makes the result of a call that no error ended. It is a success only if
// everything was filled in.
func (ff *formFill) marked(result map[string]any, encode func(map[string]any) *tools.ToolResult) *tools.ToolResult {
	if !slices.ContainsFunc(ff.fields, func(f *formField) bool { return f.state != fieldFilled }) {
		result["success"] = true
		return encode(result)
	}
	result["finished"] = false
	half := encode(result)
	half.Err = errHalfDone
	return half
}

// states is one line for each field, for a call that did not end well. An error
// never repeats what a field holds.
func (ff *formFill) states() string {
	var out strings.Builder
	for i, f := range ff.fields {
		fmt.Fprintf(&out, "\nfield %d (%s): %s", i+1, f.name(), f.state)
		if f.hasShows {
			out.WriteString(", but it shows something else than was typed")
		}
		if errors.Is(f.err, errPersonActed) {
			fmt.Fprintf(&out, " (%s%s)", f.err, f.done())
		}
	}
	if rule := ff.textRule(); rule != "" {
		fmt.Fprintf(&out, "\n%s.", rule)
	}
	return out.String()
}
