package browser

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// getTextWaitTimeout is how long browser_wait waits when the call doesn't say.
// It is short on purpose: with the limit for a page load, a selector that matches
// nothing held the turn for 30 seconds.
const getTextWaitTimeout = 8 * time.Second

// --- browser_get_text ---

// GetTextTool reads the text of elements, the messages of a page, or its
// requests.
type GetTextTool struct {
	tools.BaseTool
	// browserAudit receives the registry's audit logger for per-call records.
	browserAudit
	res ManagerResolver
}

func (t *GetTextTool) Name() string                 { return "browser_get_text" }
func (t *GetTextTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *GetTextTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

// What browser_get_text reads.
const (
	sourcePage     = "page"
	sourceMessages = "messages"
	sourceNetwork  = "network"
)

func (t *GetTextTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": withRoleNameParams(map[string]any{
			"selector": map[string]any{
				"type": "string", "description": "CSS selector (:has-text / :text-is may end it).",
			},
			"text": map[string]any{"type": "string", "description": "Visible words (case-insensitive)."},
			"source": map[string]any{
				"type": "string", "enum": []string{sourcePage, sourceMessages, sourceNetwork}, "default": sourcePage,
			},
			"level": map[string]any{"type": "string", "enum": []string{"all"}},
			"request": map[string]any{
				"type": "integer", "description": "Number of a network request; returns its response text.",
			},
			"find": map[string]any{"type": "string"},
			"from": map[string]any{"type": "integer"},
		}),
	}
}

// readOrder is what one call of browser_get_text asks for.
type readOrder struct {
	source string
	// loc names the elements. Without a locator it is the whole page.
	loc Locator
	// all adds ordinary messages, or pictures, fonts and styles.
	all bool
	// request is the number of a request, 0 for the list.
	request int
	// words are what to find, "" to read from the position from.
	words string
	from  int
}

func (t *GetTextTool) parse(args map[string]any) (o readOrder, refused *tools.ToolResult) {
	if refused := onlyOneOf(t.Name(), args, "find", "from"); refused != nil {
		return o, refused
	}
	fail := func(err error) (readOrder, *tools.ToolResult) { return o, tools.ErrorResult(err.Error()) }
	var asked, searching bool
	var err error
	if o.request, asked, err = wholeNumber(t.Name(), args, "request"); err != nil {
		return fail(err)
	}
	if o.from, _, err = wholeNumber(t.Name(), args, "from"); err != nil {
		return fail(err)
	}
	if o.words, searching = args["find"].(string); searching && o.words == "" {
		return fail(fmt.Errorf("%s: find is empty. Nothing was done.", t.Name()))
	}
	if o.loc, err = parseLocatorArgs(t.Name(), args, true); err != nil {
		return fail(err)
	}
	level, _ := args["level"].(string)
	o.all = level == "all"
	o.source, _ = args["source"].(string)
	if o.source == "" {
		o.source = sourcePage
		if asked {
			o.source = sourceNetwork
		}
	}

	source := fmt.Sprintf("source %q", o.source)
	if asked {
		if o.source != sourceNetwork {
			return o, optionsExclude(t.Name(), source, "request")
		}
		if refused := onlyOneOf(t.Name(), args, "request", "find", "from"); refused != nil {
			return o, refused
		}
		if o.request < 1 {
			return fail(noSuchRequestErr(t.Name(), o.request))
		}
	}
	if o.source != sourcePage {
		for _, name := range []string{"selector", "text", "role", "name", "index", "frame"} {
			if _, given := args[name]; given {
				return o, optionsExclude(t.Name(), source, name)
			}
		}
		return o, nil
	}
	if o.all {
		return o, optionsExclude(t.Name(), source, "level")
	}
	if o.loc.empty() {
		if !searching && args["from"] == nil && args["source"] == nil && o.loc.Frame == "" {
			return fail(fmt.Errorf("%s: say what to read: name an element with selector, text, or role with name "+
				"(selector \"body\" is the whole page), or choose a source.", t.Name()))
		}
		o.loc.Selector = "body"
	}
	return o, nil
}

func (t *GetTextTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	o, refused := t.parse(args)
	if refused != nil {
		return refused
	}
	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// Check human control before reading a page a person may be driving.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()

	// The whole call stays with the tab that is active now, also the look for the
	// reason after a failed wait. The active tab can change meanwhile.
	tabCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	start := startTabCall
	if o.source != sourcePage && o.request == 0 {
		start = startTabCallBehindDialog // the browser has written these lists down
	}
	c, cancel := start(mgr, ctx, tabCtx, mgr.PageTimeout())
	defer cancel()

	result, err := t.read(ctx, c, o)
	// A person may have taken the browser meanwhile, and what they type is not
	// for the agent.
	if taken := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); taken != nil {
		return taken
	}
	if err != nil {
		if o.source != sourcePage {
			if gone := tabGone(ctx, t.Name(), sid, c.tab); gone != nil {
				return gone
			}
			return tools.ErrorResult(c.pageError(sid, t.Name(), err))
		}
		return tools.ErrorResult(readError(c, sid, t.Name(), o.loc, err, false))
	}
	return result
}

func (t *GetTextTool) read(ctx context.Context, c tabCall, o readOrder) (*tools.ToolResult, error) {
	var log logText
	var err error
	switch {
	case o.source == sourcePage:
		text, about, readErr := readElements(c, t.Name(), o.loc)
		if readErr != nil {
			return nil, readErr
		}
		return showText(ctx, t.Name(), text, about, o)
	case o.request > 0:
		text, about, readErr := requestDetails(c, t.Name(), o.request)
		if readErr != nil {
			return nil, readErr
		}
		return showAnswer(ctx, t.Name(), text, about)
	case o.source == sourceMessages:
		log, err = readMessages(c, t.Name(), o.all)
	default:
		log, err = readRequests(c, t.Name(), o.all)
	}
	if err != nil {
		return nil, err
	}
	if log.text == "" && len(log.notes) == 0 {
		return tools.SilentResult(t.Name() + ": " + nothingListed(o)), nil
	}
	return showText(ctx, t.Name(), log.text, log.addTo(map[string]any{}), o)
}

// showAnswer returns the beginning of the text that came back for a request.
// Without a text, about holds the reason.
func showAnswer(ctx context.Context, tool, text string, about map[string]any) (*tools.ToolResult, error) {
	return fitText(ctx, func(limit int) (*tools.ToolResult, int, error) {
		// Cut after hiding what must be hidden: a cut could leave half of it.
		part, err := partOf(tool, text, 0, min(limit, maxAnswerChars))
		if err != nil {
			return nil, 0, err
		}
		result := maps.Clone(about)
		if _, none := about["note"]; !none {
			result["text"] = part.text
		}
		if part.cut() {
			result["truncated"], result["total"], result["note"] = true, part.total, answerCutNote
		}
		return textResult(result), part.next, nil
	})
}

// nothingListed is the answer when nothing is listed and nothing is missing.
func nothingListed(o readOrder) string {
	switch {
	case o.source == sourceNetwork:
		return "the page made no requests since it was opened."
	case o.all:
		return "the page wrote no messages since it was opened."
	}
	return "the page wrote no error messages or warnings since it was opened."
}

// showText returns the part of a text that the call asks for, or the places of
// its words. about is what else the result says.
func showText(ctx context.Context, tool, text string, about map[string]any, o readOrder) (*tools.ToolResult, error) {
	if o.words == "" {
		return fitText(ctx, func(limit int) (*tools.ToolResult, int, error) {
			part, err := partOf(tool, text, o.from, limit)
			if err != nil {
				return nil, 0, err
			}
			return markCut(textResult(part.addTo(maps.Clone(about))), part.cut()), part.next - part.from, nil
		})
	}
	places, count, err := findIn(tool, text, o.words)
	if err != nil {
		return nil, err
	}
	return fitText(ctx, func(limit int) (*tools.ToolResult, int, error) {
		shown, chars := 0, 0
		for _, p := range places {
			size := utf8.RuneCountInString(p.Text)
			if shown > 0 && chars+size > limit {
				break
			}
			shown++
			chars += size
		}
		result := maps.Clone(about)
		result["places"], result["count"] = places[:shown], count
		result["total"] = utf8.RuneCountInString(text)
		if shown < count {
			result["shown"] = shown
		}
		return markCut(textResult(result), shown < count), chars, nil
	})
}

// presentTextJS is what an element shows: for a field its present value. A
// password is only shown as dots, always the same number of them.
const presentTextJS = `function() {
  var tag = this.localName, type = tag === 'input' ? this.type : '';
  if (type === 'password') { return this.value ? '••••••••' : ''; }
  if (type === 'file') { return Array.from(this.files).map(function(f) { return f.name; }).join(', '); }
  if (/^(checkbox|radio|hidden)$/.test(type)) { return ''; }
  if (tag === 'input' || tag === 'textarea') { return this.value; }
  if (tag === 'select') {
    return Array.from(this.selectedOptions).map(function(o) { return o.textContent.trim(); }).join(', ');
  }
  // What has no box has no innerText of its own, for example an SVG.
  return typeof this.innerText === 'string' ? this.innerText : this.textContent;
}`

// readElements returns the text of all elements that loc names, numbered as
// index counts when there are several. about says where they are and how many.
//
// Reading changes nothing, so it starts again when the page replaces an element
// meanwhile.
func readElements(c tabCall, tool string, loc Locator) (text string, about map[string]any, err error) {
	started := time.Now()
	for {
		found, done, err := findElements(c, tool, loc, lookToRead, elementAbsentTimeout)
		if err != nil {
			return "", nil, err
		}
		texts := make([]string, len(found.els))
		errs := make([]error, len(found.els))
		at := make([]int, len(found.els))
		for i := range at {
			at[i] = i
		}
		atOnce(at, func(i int) { errs[i] = found.els[i].call(presentTextJS, &texts[i]) })
		done()
		err = errors.Join(errs...)
		switch {
		case err == nil:
			text, about = joinTexts(found, texts)
			return applySensitiveReplacer(text), about, nil
		case c.call.Err() != nil:
			return "", nil, c.call.Err()
		case !slices.ContainsFunc(errs, isPageGone):
			return "", nil, err
		case time.Since(started) >= elementAbsentTimeout:
			return "", nil, fmt.Errorf("%s: element %s was found, but the page kept replacing it for %s s.",
				tool, loc, seconds(time.Since(started)))
		}
	}
}

func joinTexts(found *foundElements, texts []string) (string, map[string]any) {
	about := map[string]any{}
	if len(found.els) == 1 {
		return texts[0], found.els[0].addPlace(about)
	}
	var out strings.Builder
	for i, text := range texts {
		if i > 0 {
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "%d. ", i)
		if place := found.els[i].place; place != "" {
			out.WriteString("(in " + place + ") ")
		}
		out.WriteString(text)
	}
	about["matches"] = found.total
	if found.total > len(texts) {
		about["note"] = fmt.Sprintf("only the first %d matches were read. Narrow the locator", len(texts))
	}
	return out.String(), about
}
