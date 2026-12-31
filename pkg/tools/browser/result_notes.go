package browser

// result_notes.go — lines that belong to every browser result, whatever the
// tool: downloads that ended meanwhile, a page with imitated answers, a
// recording that reached its limit. And the calls themselves, for a feature that
// has to follow them.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// resultNote is one line of a result: `name: value`. In a JSON result it is a
// field with that name.
type resultNote struct {
	name  string
	value any
}

// resultNoter returns the notes for one call that just ended, or none. It runs
// after every browser call that reached a browser, also a failed or a refused
// one, and must be quick: it asks what is already known, not the page. Only the note
// about a new page asks that page. ctx knows the call.
type resultNoter func(ctx context.Context, scope turnScope) []resultNote

// resultNoters is filled while the package is initialized and only read
// afterwards.
var resultNoters []resultNoter

// noteResults adds a noter. Call it from the feature's own file:
//
//	var _ = noteResults(finishedDownloads)
func noteResults(n resultNoter) struct{} {
	resultNoters = append(resultNoters, n)
	return struct{}{}
}

// browserCall is one call of a browser tool.
type browserCall struct {
	scope turnScope
	tool  string
	// args is what the agent sent; read only.
	args map[string]any
	// audit may be nil. It is for something that ends after the call, such as a
	// download.
	audit *audit.Logger
	// ledTab is the tab in which the call led to another page, nil without one. actions is
	// how many calls had acted in its tabs when the input of this one went out, this one
	// included.
	ledTab  context.Context
	actions int
	// silentTab is the tab whose page gave no answer after the call, nil without one.
	silentTab context.Context
	// atEnd runs once when the call has ended, also after a crash.
	atEnd []func()
	// failed says that the call ended with an error.
	failed bool
	// look is the tab that the call got, and when. personActs is how many acts of people
	// it had seen by then.
	look       lastLook
	personActs uint64
	// before is the last look of the chat when the call got its tab.
	before lastLook
	// switchedSet is the group a successful switch moved to. Recording follows it.
	switchedSet string
	// inUse are the tabs that the call works in.
	inUse []context.Context
	// opened says that the page of an address was opened in that tab.
	opened bool
	// unseenTab says that the call was refused because a person had switched the tab.
	unseenTab bool
	// buttonHeld says that a person still held a mouse button when the action began.
	buttonHeld bool
	// viewBehind says that Chrome didn't bring the tab to the front that is active now.
	viewBehind bool
}

func noteViewBehind(ctx context.Context, err error) {
	if call, ok := ctx.Value(currentCallKey{}).(*browserCall); ok && err != nil {
		call.viewBehind = true
	}
}

var _ = noteResults(func(ctx context.Context, _ turnScope) []resultNote {
	if call, _ := ctx.Value(currentCallKey{}).(*browserCall); call == nil || !call.viewBehind || call.failed {
		return nil
	}
	return []resultNote{{"view", "The tab was switched, but the view may still show the previous one. Take a screenshot before you go on."}}
})

// callWatcher follows browser calls. Both functions are optional. A watcher
// that panics is logged and never changes what the tool does or returns.
type callWatcher struct {
	// started runs when the call knows its tabs, before the tool acts, and also
	// for a call that is then refused. It runs again when the tool moves on to
	// other tabs.
	started func(ctx context.Context, call browserCall)
	// ended runs once for every call that started, whatever came of it, and
	// before the notes are added. result is nil when the tool crashed.
	ended func(ctx context.Context, call browserCall, result *tools.ToolResult)
}

// callWatchers is filled while the package is initialized and only read
// afterwards.
var callWatchers []callWatcher

// watchCalls adds a watcher. Call it from the feature's own file:
//
//	var _ = watchCalls(callWatcher{started: ..., ended: ...})
func watchCalls(w callWatcher) struct{} {
	callWatchers = append(callWatchers, w)
	return struct{}{}
}

type currentCallKey struct{}

// openedAddress notes that the call has opened an address in the tab, which it began to
// use at that time.
func openedAddress(ctx context.Context, tab context.Context, at time.Time) {
	if call, ok := ctx.Value(currentCallKey{}).(*browserCall); ok {
		call.opened = true
		if call.look.tab != tab {
			call.look = lastLook{tab, at.UnixNano()}
		}
	}
}

// showedPage reports whether the agent knows from the result what is in call.look's tab:
// it read the page, waited there with success, or opened an address. "Clicked" is none.
func (call *browserCall) showedPage() bool {
	return !call.failed && (call.opened || call.readsPage() || call.tool == "browser_wait")
}

// ExecuteTool runs one call, tells the watchers, and adds the notes to its
// result. The registry uses it in place of a direct call. Every browser tool has
// it through the embedded browserAudit.
func (b *browserAudit) ExecuteTool(ctx context.Context, tool tools.Tool, args map[string]any) *tools.ToolResult {
	call := &browserCall{tool: tool.Name(), args: args, audit: b.auditLogger()}
	callCtx := context.WithValue(ctx, currentCallKey{}, call)
	var result *tools.ToolResult
	func() {
		defer func() { callEnded(ctx, call, result) }() // also when the tool panics
		defer func() {
			for _, end := range call.atEnd {
				end()
			}
		}()
		result = tool.Execute(callCtx, args)
	}()
	if result == nil || call.scope.mgr == nil {
		return result
	}
	call.failed = result.IsError
	if call.look.tab != nil && call.showedPage() {
		call.scope.mgr.looked(callCtx, call.scope.sid, call)
	}
	var notes []resultNote
	for _, n := range resultNoters {
		notes = append(notes, n(callCtx, call.scope)...)
	}
	hint := signInHint(ctx, call, result)
	if len(notes) == 0 && hint == "" {
		return result
	}
	noted := *result
	if hint != "" {
		noted.Hint = hint
	}
	if len(notes) == 0 {
		return &noted
	}
	// The page that is open now stands first, where no cut reaches it.
	slices.SortStableFunc(notes, func(a, b resultNote) int {
		return cmp.Compare(noteOrder(a), noteOrder(b))
	})
	noted.ForLLM = withNotes(llmText(result), notes)
	if opened, ok := notes[0].value.(*newPage); ok {
		noted.Lead = notes[0].name + ": " + opened.short()
	}
	return &noted
}

func noteOrder(note resultNote) int {
	if note.name == newPageNote {
		return 0
	}
	return 1
}

func llmText(result *tools.ToolResult) string {
	if result.ForLLM == "" {
		return result.ContentForLLM() // an error may stand only in Err
	}
	return result.ForLLM
}

// rememberCallScope lets ExecuteTool know which tabs the call is about. A tool
// that moves on to other tabs calls it again.
func rememberCallScope(ctx context.Context, scope turnScope) {
	call, ok := ctx.Value(currentCallKey{}).(*browserCall)
	if !ok {
		return
	}
	call.scope = scope
	scope.mgr.personInputOf(scope.sid).seen.LoadOrStore(agentInChat(ctx), lastLook{})
	if tab, err := scope.mgr.chatTab(ctx, scope.sid); err == nil {
		scope.mgr.agentsComeTo(scope.sid, tab.ctx) // what a person does while the first call waits is news too
	}
	for _, w := range callWatchers {
		if w.started != nil {
			guardWatcher(call.tool, func() { w.started(ctx, *call) })
		}
	}
}

// atCallEnd runs end when the browser call of ctx has ended, or at once when ctx
// belongs to none.
func atCallEnd(ctx context.Context, end func()) {
	call, ok := ctx.Value(currentCallKey{}).(*browserCall)
	if !ok {
		end()
		return
	}
	call.atEnd = append(call.atEnd, end)
}

func callEnded(ctx context.Context, call *browserCall, result *tools.ToolResult) {
	if call.scope.mgr == nil {
		return
	}
	for _, w := range callWatchers {
		if w.ended != nil {
			guardWatcher(call.tool, func() { w.ended(ctx, *call, result) })
		}
	}
}

func guardWatcher(toolName string, watch func()) {
	defer func() {
		if r := recover(); r != nil {
			logger.ErrorCF("browser", "A watcher of browser calls crashed", map[string]any{
				"tool": toolName, "panic": fmt.Sprint(r), "stack": string(debug.Stack()),
			})
		}
	}()
	watch()
}

// withNotes puts the notes in front of the fields of a JSON object, where a
// later cut of a long result does not reach them, and behind any other text, unless
// that is so long that browser_steps cuts it. An image at the end of a text stays
// last: the text right behind its data URL would be taken for a part of the image.
func withNotes(text string, notes []resultNote) string {
	fields := make([]string, 0, len(notes))
	lines := make([]string, 0, len(notes))
	for _, note := range notes {
		value, err := json.Marshal(note.value)
		if err != nil {
			value = []byte(strconv.Quote("not available: " + err.Error()))
		}
		fields = append(fields, strconv.Quote(note.name)+":"+string(value))
		lines = append(lines, note.name+": "+string(value))
	}
	rest, ok := strings.CutPrefix(text, "{")
	if !ok || !json.Valid([]byte(text)) {
		image := ""
		if i := strings.LastIndex(text, "\ndata:image/"); i >= 0 {
			text, image = text[:i], text[i:]
		}
		all := strings.Join(lines, "\n")
		if utf8.RuneCountInString(text+"\n"+all) > middleResultChars {
			return all + "\n" + text + image
		}
		return text + "\n" + all + image
	}
	if strings.TrimSpace(rest) != "}" {
		fields = append(fields, rest)
		return "{" + strings.Join(fields, ",")
	}
	return "{" + strings.Join(fields, ",") + "}"
}
