package browser

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// --- browser_wait (US-5) ---

type WaitTool struct {
	tools.BaseTool
	// browserAudit receives the registry's audit logger for per-call records.
	browserAudit
	res ManagerResolver
}

func (t *WaitTool) Name() string                 { return "browser_wait" }
func (t *WaitTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *WaitTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *WaitTool) Parameters() map[string]any {
	props := elementParams()
	props["state"] = map[string]any{"type": "string", "enum": waitStates, "default": waitVisible}
	props["timeout_ms"] = map[string]any{
		"type": "integer", "description": "Wait cap in milliseconds, 100-60000 (default 8000).",
	}
	props["ask_person"] = map[string]any{
		"type":        "string",
		"description": "What to ask on the card, in your words (for example \"Tap 47 on your phone\").",
	}
	return map[string]any{"type": "object", "properties": props}
}

// The values of the option state.
const (
	waitVisible  = "visible"
	waitGoneFor  = "gone"
	waitDownload = "download"
)

var waitStates = []string{waitVisible, waitGoneFor, waitDownload}

func (t *WaitTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	state := waitVisible
	if given := args["state"]; given != nil {
		state, _ = given.(string)
		if !slices.Contains(waitStates, state) {
			return noSuchOption(t.Name(), fmt.Sprint(given), waitStates)
		}
	}
	words, asked, refused := personAsk(t.Name(), args)
	if refused != nil {
		return refused
	}
	loc, lerr := parseLocatorArgs("browser_wait", args, true)
	if lerr != nil {
		return tools.ErrorResult(lerr.Error())
	}
	switch {
	case state == waitDownload && asked:
		return optionsExclude(t.Name(), "ask_person", `state "download"`)
	case state == waitDownload:
		for _, name := range []string{"selector", "text", "role", "name", "index", "frame"} {
			if given := args[name]; given != nil && given != "" {
				return optionsExclude(t.Name(), `state "download"`, name)
			}
		}
	case loc.empty():
		return tools.ErrorResult("browser_wait: name the element with selector, text, or role with name")
	}

	if asked {
		return t.askForApproval(ctx, loc, state, words)
	}

	// `timeout_ms` lets the caller extend the wait beyond the
	// previously-hardcoded 8s budget, which used to make "wait longer than
	// 8s" impossible — the whole reason this tool exists for slow-rendering
	// content. Defaults to getTextWaitTimeout (8s) when omitted, matching
	// prior behavior exactly for existing callers.
	waitTimeout := getTextWaitTimeout
	ms, given, err := wholeNumber(t.Name(), args, "timeout_ms")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if given {
		if ms < 100 || ms > 60000 {
			return tools.ErrorResult("browser_wait: 'timeout_ms' must be between 100 and 60000")
		}
		waitTimeout = time.Duration(ms) * time.Millisecond
	}

	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	mgr, sid := scope.mgr, scope.sid
	// Keep the browser in use until this call returns so the pool cannot close it.
	defer mgr.EnterCall()()
	if state == waitDownload {
		return waitForDownloads(ctx, scope, waitTimeout)
	}

	// Keep the starting tab's context for diagnosis after a failed wait, rather
	// than reading whichever tab is active later. The turn context carries Stop.
	startTabCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_wait: %s", err))
	}

	if !given {
		waitTimeout = min(waitTimeout, mgr.PageTimeout())
	}
	// The search ends the wait itself and needs a moment more to say what it saw.
	c, cancel := startTabCall(mgr, ctx, startTabCtx, waitTimeout+embeddedPageTimeout+refusalMargin)
	defer cancel()

	if state == waitGoneFor {
		wasThere, goneErr := waitGone(c, t.Name(), loc, waitTimeout)
		if goneErr != nil {
			return tools.ErrorResult(readError(c, sid, t.Name(), loc, goneErr, true))
		}
		return jsonResult(map[string]any{"gone": true, "was_there": wasThere})
	}

	found, done, err := findElements(c, t.Name(), loc, lookToWait, waitTimeout)
	defer done()
	if err != nil {
		return tools.ErrorResult(readError(c, sid, t.Name(), loc, err, true))
	}
	return jsonResult(found.els[0].addPlace(map[string]any{"found": true, "matches": found.total}))
}

// ---------------------------------------------------------------------------
// Waiting until something is gone
// ---------------------------------------------------------------------------

// waitGone waits until no visible element fits the locator. Only a complete
// search can say so: the element can be in an embedded page that doesn't answer,
// so the wait goes on for as long as there is one. wasThere is false when there
// never was an element.
//
// An error is a complete message for the agent, except when the tab did not
// answer: then it is the error of the call's context.
func waitGone(c tabCall, tool string, loc Locator, limit time.Duration) (wasThere bool, err error) {
	kind, err := validateLocator(tool, loc)
	if err != nil {
		return false, err
	}
	l := &lookup{
		tool: tool, loc: loc, want: lookToWait, limit: limit, started: time.Now(),
		pages: newPageFrames(c), awake: map[cdp.FrameID]bool{},
	}
	defer l.pages.close()
	if kind == locatorKindCSS {
		if l.query, err = cssQuery(tool, loc); err != nil {
			return false, err
		}
	}

	checked, onlyExact := l.query.Selector == "", false
	var last error
	var unread string // what the last look could not look into
	for {
		var all []match
		err = nil
		if !checked {
			checked, err = l.checkSelector()
		}
		if err == nil {
			all, err = l.look(kind)
		}
		last, unread = nil, ""
		var final *finalError
		switch {
		case errors.As(err, &final):
			if len(l.pages.fitting(loc.Frame)) > 0 {
				return wasThere, final.err
			}
			// A page that doesn't answer doesn't tell its title either, so it can
			// be the one that frame names.
			if unread = unreadPart(l.pages.embedded); unread != "" {
				break
			}
			if wasThere {
				return true, nil // the embedded page is gone, and with it the element
			}
			return false, final.err
		case c.call.Err() != nil:
			return wasThere, c.call.Err()
		case err != nil:
			last = err // the page is loading or answers late
		default:
			var there bool
			if there, onlyExact = l.stillThere(all, onlyExact); there {
				wasThere = true
				break
			}
			if unread = unreadPart(l.searched); unread == "" {
				return wasThere, nil
			}
		}
		if time.Since(l.started) >= limit {
			break
		}
		if unread != "" {
			clear(l.pages.silent) // ask a page again that gave no answer
		}
		select {
		case <-c.call.Done():
			return wasThere, c.call.Err()
		case <-time.After(min(textResolvePollInterval, limit-time.Since(l.started))):
		}
	}
	switch {
	case last != nil:
		return wasThere, fmt.Errorf("%s: element %s could not be looked for: %w", tool, loc, last)
	case unread != "":
		return wasThere, fmt.Errorf("%s: %s was not seen, but %s could not be looked into, so it is not known whether it is gone.",
			tool, loc, unread)
	}
	return wasThere, fmt.Errorf("%s: %s is still visible after %d ms.", tool, loc, limit.Milliseconds())
}

// unreadPart names the embedded pages that could not be looked into, "" when
// there are none: "the embedded page Payment (pay.example)".
func unreadPart(pages []*pageFrame) string {
	const shown = 10
	var names []string
	for _, f := range pages {
		if f.notLookedInto != "" {
			names = append(names, fmt.Sprintf("%s (%s)", f.label(), f.site()))
		}
	}
	switch n := len(names); {
	case n == 0:
		return ""
	case n == 1:
		return "the embedded page " + names[0]
	case n > shown:
		names = append(names[:shown], fmt.Sprintf("%d more", n-shown))
	}
	return "the embedded pages " + strings.Join(names, ", ")
}

// stillThere reports whether an element of the wait is visible. "Pay" means the
// button that says Pay. Once such an exact match was there, another one that says
// Payment doesn't keep the wait going.
func (l *lookup) stillThere(all []match, onlyExact bool) (there, exact bool) {
	fits := l.fitting(all)
	isExact := len(fits) > 0 && fits[0].is(matchExact)
	if onlyExact && !isExact {
		return false, true
	}
	if i := l.loc.Index; i != nil && *i >= len(fits) {
		return false, onlyExact
	}
	return len(fits) > 0, isExact
}
