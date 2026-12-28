package browser

// page_log.go: what the page of a tab wrote to its console, and what it asked
// the network for. browser_get_text shows both, also what happened before the
// agent asked: the log listens from the moment a tab becomes ours.
//
// Headers, and with them cookies and authorization, are never kept, and neither
// is a user name or password in an address.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	browserlog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

const (
	// maxPageMessages and maxPageRequests are how many a tab keeps. The oldest
	// go first and are counted.
	maxPageMessages = 200
	maxPageRequests = 200
	// maxMessageChars is how much of one message is kept.
	maxMessageChars = 1000
	// maxKeptAddress limits an address in the log. An address can hold a whole
	// picture.
	maxKeptAddress = 2000
	// maxAnswerChars is how much of the answer to a request the agent gets.
	maxAnswerChars = 4000
	// answerCutNote goes with an answer that was cut.
	answerCutNote = "this is the beginning: at most 4,000 characters of an answer are returned"
	// logFramesTimeout is the time that the embedded pages get to report what
	// they wrote before.
	logFramesTimeout = 2 * embeddedPageTimeout
)

// ---------------------------------------------------------------------------
// The log of a tab
// ---------------------------------------------------------------------------

// pageMessage is one entry of the page's console.
type pageMessage struct {
	at   time.Time
	kind string
	text string
	// file and line say where it comes from, "" and 0 when the browser didn't say.
	file string
	line int64
	// ordinary is false for errors, warnings and uncaught script errors.
	ordinary bool
}

// pageRequest is one request of the page.
type pageRequest struct {
	number  int
	id      network.RequestID
	loader  cdp.LoaderID
	method  string
	address string
	kind    network.ResourceType
	// source reaches the page that made the request. Its answer is there.
	source context.Context
	// at is when it was sent.
	at time.Time

	started, ended cdp.MonotonicTime
	status         int64
	mime           string
	size           int64
	// failure is the reason, "" when the request didn't fail.
	failure string
	// redirected: the answer sent the page to another address, which is the
	// next request.
	redirected bool
	imitated   bool
}

// pageLog holds what the page that a tab shows now wrote and loaded.
type pageLog struct {
	mu sync.Mutex

	// site is the beginning of the page's address, up to the path.
	site string

	messages []pageMessage
	// droppedMessages is how many didn't fit any more, and droppedProblems how
	// many of them were not ordinary.
	droppedMessages, droppedProblems int

	requests []*pageRequest
	// droppedRequests is how many didn't fit any more, and droppedFiles how many
	// of them were pictures, fonts or styles that had not failed.
	droppedRequests, droppedFiles int
	byID                          map[network.RequestID]*pageRequest
	// lastNumber goes on over all pages of the tab, so the number of an old
	// request never names a new one.
	lastNumber int
	// imitated holds requests that got an imitated answer before the browser
	// announced them.
	imitated map[network.RequestID]bool

	// seen says up to which time the messages of a page were taken over. A page
	// that is attached again sends them all once more.
	seen map[cdp.FrameID]seenMessages
	// cameBack: the tab went back to a page that the browser had kept. What it wrote
	// before it was left is gone.
	cameBack bool
	// failed is the reason why the browser could not be asked for the messages.
	failed error

	// drives are the times in which a person drove the browser with this page
	// open. What the page wrote and loaded then is not kept.
	drives []drive
	// personal holds the numbers of the last requests of these times, over all
	// pages, and nothing else is kept of them.
	personal []int
}

// drive is one time in which a person drove. until is zero while they still do.
type drive struct{ from, until time.Time }

// personDroveNote goes with a list that leaves such a time out.
const personDroveNote = "a person was driving the browser for a while; " +
	"what the page wrote and loaded in that time is not listed"

var _ = watchWheel(wheelWatcher{
	name: "page messages and requests",
	changed: func(ctx context.Context, m *BrowserManager, tabSet string, held bool) error {
		at, _ := ctx.Value(wheelChangeKey{}).(time.Time)
		sets, _ := m.tabSetsByTarget()
		for tab, set := range sets {
			if l := pageLogOf(tab); l != nil && set == tabSet {
				l.driven(held, at)
			}
		}
		return nil
	},
})

// driven notes that a person took the browser or gave it back, and drops what was
// recorded meanwhile.
func (l *pageLog) driven(held bool, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	last := len(l.drives) - 1
	switch open := last >= 0 && l.drives[last].until.IsZero(); {
	case held && !open:
		// Chrome's times are in milliseconds.
		l.drives = append(l.drives, drive{from: at.Truncate(time.Millisecond)})
	case !held && open:
		l.drives[last].until = at
	case !held:
		l.drives = append(l.drives, drive{until: at}) // the tab was opened meanwhile
	}
	l.messages = slices.DeleteFunc(l.messages, func(m pageMessage) bool { return l.isPersonal(m.at) })
	l.requests = slices.DeleteFunc(l.requests, func(r *pageRequest) bool {
		if !l.isPersonal(r.at) {
			return false
		}
		if l.byID[r.id] == r {
			delete(l.byID, r.id)
		}
		l.leaveOut(r.number)
		return true
	})
}

// leaveOut keeps the number of a request that is not listed. The caller holds l.mu.
func (l *pageLog) leaveOut(number int) {
	if len(l.personal) == maxPageRequests {
		l.personal = slices.Delete(l.personal, 0, 1)
	}
	l.personal = append(l.personal, number)
}

// isPersonal reports whether a person drove at that time. The caller holds l.mu.
func (l *pageLog) isPersonal(at time.Time) bool {
	return slices.ContainsFunc(l.drives, func(d drive) bool {
		return !at.Before(d.from) && (d.until.IsZero() || !at.After(d.until))
	})
}

// seenMessages holds the time of the last message of the two lists that the browser
// keeps: what scripts wrote, and what the browser itself wrote about the page.
type seenMessages struct{ scripts, chrome runtime.Timestamp }

// pageLogs holds the logs of the open tabs.
var pageLogs = struct {
	mu    sync.Mutex
	byTab map[target.ID]*pageLog
}{byTab: make(map[target.ID]*pageLog)}

var _ = watchBrowsers(browserWatcher{
	name: "page messages and requests",
	tabOpened: func(ctx context.Context, _ *BrowserManager, tab context.Context, id target.ID) error {
		l := newPageLog()
		pageLogs.mu.Lock()
		pageLogs.byTab[id] = l
		pageLogs.mu.Unlock()
		context.AfterFunc(tab, func() {
			pageLogs.mu.Lock()
			defer pageLogs.mu.Unlock()
			if pageLogs.byTab[id] == l {
				delete(pageLogs.byTab, id)
			}
		})
		// The main page of a tab has the id of the tab.
		return l.follow(ctx, tab, cdp.FrameID(id), true)
	},
	frameAttached: func(ctx context.Context, _ *BrowserManager, tab target.ID, frame context.Context, id target.ID) error {
		l := pageLogOf(tab)
		if l == nil {
			return errors.New("the tab of the embedded page has no log")
		}
		return l.follow(ctx, frame, cdp.FrameID(id), false)
	},
})

func newPageLog() *pageLog {
	return &pageLog{
		byID:     make(map[network.RequestID]*pageRequest),
		imitated: make(map[network.RequestID]bool),
		seen:     make(map[cdp.FrameID]seenMessages),
	}
}

// pageLogOf returns the log of a tab, nil when the tab is not followed.
func pageLogOf(tab target.ID) *pageLog {
	pageLogs.mu.Lock()
	defer pageLogs.mu.Unlock()
	return pageLogs.byTab[tab]
}

// noteImitatedAnswer marks a request that got an imitated answer. id is the
// network id of the request that the browser held back.
func noteImitatedAnswer(tab target.ID, id network.RequestID) {
	l := pageLogOf(tab)
	if l == nil || id == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if r := l.byID[id]; r != nil {
		r.imitated = true
		return
	}
	l.imitated[id] = true
}

// ---------------------------------------------------------------------------
// Listening
// ---------------------------------------------------------------------------

// logSource is one page that writes into the log: the main page with the
// embedded pages in its process, or an embedded page of another site.
type logSource struct {
	log  *pageLog
	ctx  context.Context
	page cdp.FrameID
	main bool
	// before is what the log already has of this page.
	before seenMessages
	// ready is set when the messages may be taken over.
	ready atomic.Bool
}

// follow adds a page to the log. ctx is for the commands, source lives as long
// as the page.
//
// The browser keeps the messages of a page and sends them again when they are
// switched on. chromedp has switched them on already, so they are switched off
// and on once: that brings what the page wrote before we listened. What arrives
// in between is part of it and is therefore left out.
func (l *pageLog) follow(ctx, source context.Context, id cdp.FrameID, main bool) error {
	l.mu.Lock()
	s := &logSource{log: l, ctx: source, page: id, main: main, before: l.seen[id]}
	l.mu.Unlock()
	listenTab(source, s.event)
	err := runTab(ctx,
		newTabCommand(runtime.Disable, cdp.Empty{}),
		newTabCommand(browserlog.Disable, cdp.Empty{}),
		tabActionFunc(func(context.Context, cdp.Session) error { s.ready.Store(true); return nil }),
		newTabCommand(runtime.Enable, cdp.Empty{}),
		newTabCommand(browserlog.Enable, cdp.Empty{}),
	)
	if err != nil {
		l.mu.Lock()
		l.failed = err
		l.mu.Unlock()
	}
	return err
}

// event takes over one event of the page. It must not block.
func (s *logSource) event(ev any) {
	switch e := ev.(type) {
	case *runtime.EventConsoleAPICalled, *runtime.EventExceptionThrown, *browserlog.EventEntryAdded:
		if s.ready.Load() {
			s.message(ev)
		}
	case *page.EventFrameNavigated:
		if s.main && e.Frame != nil && e.Frame.ID == s.page {
			s.log.newPage(e.Frame, e.Type == page.NavigationTypeBackForwardCacheRestore)
		}
	case *network.EventRequestWillBeSent:
		s.log.sent(s.ctx, e)
	case *network.EventResponseReceived:
		s.log.answered(s.ctx, e)
	case *network.EventDataReceived:
		s.log.change(e.RequestID, func(r *pageRequest) { r.size += e.DataLength })
	case *network.EventLoadingFinished:
		s.log.change(e.RequestID, func(r *pageRequest) { r.ended, r.source = e.Timestamp, s.ctx })
	case *network.EventLoadingFailed:
		s.log.change(e.RequestID, func(r *pageRequest) { r.ended, r.failure = e.Timestamp, failureReason(e) })
	}
}

// message takes over one message, unless the log has it already.
func (s *logSource) message(ev any) {
	var m pageMessage
	var at runtime.Timestamp
	chrome := false
	switch e := ev.(type) {
	case *runtime.EventConsoleAPICalled:
		if e.Type == runtime.ConsoleAPICalledTypeClear || e.Type == runtime.ConsoleAPICalledTypeEndGroup {
			return // says nothing
		}
		m, at = consoleMessage(e), e.Timestamp
	case *runtime.EventExceptionThrown:
		if e.ExceptionDetails == nil {
			return
		}
		m, at = scriptError(e.ExceptionDetails), e.Timestamp
	case *browserlog.EventEntryAdded:
		if e.Entry == nil {
			return
		}
		m, at, chrome = chromeMessage(e.Entry), e.Entry.Timestamp, true
	}
	m.at = time.UnixMicro(int64(at.Float64() * 1000))
	m.text = shorten(m.text, maxMessageChars)
	m.file = shorten(withoutUser(m.file), maxShownAddress)

	l := s.log
	l.mu.Lock()
	defer l.mu.Unlock()
	seen, before := l.seen[s.page], s.before.scripts
	if chrome {
		seen.chrome, before = max(seen.chrome, at), s.before.chrome
	} else {
		seen.scripts = max(seen.scripts, at)
	}
	l.seen[s.page] = seen
	if at <= before || l.isPersonal(m.at) {
		return
	}
	// An embedded page that is attached late brings messages that are older than
	// the last ones here.
	i := len(l.messages)
	for i > 0 && l.messages[i-1].at.After(m.at) {
		i--
	}
	l.messages = slices.Insert(l.messages, i, m)
	if len(l.messages) > maxPageMessages {
		l.droppedMessages++
		if !l.messages[0].ordinary {
			l.droppedProblems++
		}
		l.messages = slices.Delete(l.messages, 0, 1)
	}
}

// newPage starts the log again for the page that the tab shows now. Of the
// requests, the one that brought the page stays: it was sent before.
func (l *pageLog) newPage(frame *cdp.Frame, cameBack bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.site = ""
	if u, err := url.Parse(frame.URL); err == nil && u.Host != "" {
		l.site = u.Scheme + "://" + u.Host
	}
	l.messages, l.droppedMessages, l.droppedProblems = nil, 0, 0
	l.cameBack = cameBack
	l.drives = slices.DeleteFunc(l.drives, func(d drive) bool { return !d.until.IsZero() })

	old := l.requests
	l.requests, l.droppedRequests, l.droppedFiles = nil, 0, 0
	clear(l.byID)
	clear(l.seen)
	clear(l.imitated)
	for _, r := range old {
		if r.loader == frame.LoaderID && r.kind == network.ResourceTypeDocument {
			l.requests = append(l.requests, r)
			l.byID[r.id] = r
		}
	}
}

// sent adds a request. A redirect comes as a second request with the same id
// and brings the answer to the first.
func (l *pageLog) sent(source context.Context, e *network.EventRequestWillBeSent) {
	if e.Request == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	first := l.byID[e.RequestID]
	if first != nil {
		if e.RedirectResponse == nil {
			return // told by two connections
		}
		first.status, first.mime = e.RedirectResponse.Status, e.RedirectResponse.MimeType
		first.ended, first.redirected = e.Timestamp, true
	}
	l.lastNumber++
	r := &pageRequest{
		number: l.lastNumber, id: e.RequestID, loader: e.LoaderID, source: source,
		at:     time.UnixMicro(int64(e.WallTime.Float64() * 1e6)),
		method: e.Request.Method, address: shorten(withoutUser(e.Request.URL), maxKeptAddress),
		kind: e.Type, started: e.Timestamp, imitated: l.imitated[e.RequestID],
	}
	delete(l.imitated, e.RequestID)
	// Sent on from a request that is not here: that one was the person's.
	sentOn := first == nil && e.RedirectResponse != nil && len(l.drives) > 0
	if sentOn || l.isPersonal(r.at) {
		delete(l.byID, r.id)
		l.leaveOut(r.number)
		return
	}
	l.byID[r.id] = r
	if len(l.requests) == maxPageRequests {
		oldest := l.requests[0]
		l.droppedRequests++
		if oldest.isFile() {
			l.droppedFiles++
		}
		if l.byID[oldest.id] == oldest {
			delete(l.byID, oldest.id)
		}
		l.requests = slices.Delete(l.requests, 0, 1)
	}
	l.requests = append(l.requests, r)
}

func (l *pageLog) answered(source context.Context, e *network.EventResponseReceived) {
	if e.Response == nil {
		return
	}
	l.change(e.RequestID, func(r *pageRequest) {
		r.status, r.mime, r.source = e.Response.Status, e.Response.MimeType, source
		if e.Type != "" {
			r.kind = e.Type
		}
	})
}

// change changes a request that is still in the log.
func (l *pageLog) change(id network.RequestID, set func(*pageRequest)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r := l.byID[id]; r != nil {
		set(r)
	}
}

// ---------------------------------------------------------------------------
// Reading the browser's events
// ---------------------------------------------------------------------------

const (
	kindError       = "error"
	kindWarning     = "warning"
	kindScriptError = "uncaught script error"
	kindOrdinary    = "message"
)

func consoleMessage(e *runtime.EventConsoleAPICalled) pageMessage {
	m := pageMessage{kind: kindOrdinary, ordinary: true}
	switch e.Type {
	case runtime.ConsoleAPICalledTypeError, runtime.ConsoleAPICalledTypeAssert:
		m.kind, m.ordinary = kindError, false
	case runtime.ConsoleAPICalledTypeWarning:
		m.kind, m.ordinary = kindWarning, false
	}
	words := make([]string, len(e.Args))
	for i, arg := range e.Args {
		words[i] = consoleValue(arg)
	}
	m.text = strings.Join(words, " ")
	m.file, m.line = placeIn(e.StackTrace)
	return m
}

// consoleValue shows one value that a script wrote, as the console does.
func consoleValue(v *runtime.RemoteObject) string {
	switch {
	case v == nil:
		return ""
	case v.Type == runtime.RemoteObjectTypeString:
		var text string
		if err := json.Unmarshal(v.Value, &text); err == nil {
			return text
		}
		return string(v.Value)
	case v.UnserializableValue != "":
		return string(v.UnserializableValue)
	case v.Preview != nil && v.Subtype != runtime.RemoteObjectSubtypeError:
		return previewOf(v.Preview)
	case v.Description != "":
		return v.Description
	case len(v.Value) > 0:
		return string(v.Value)
	default:
		return string(v.Type)
	}
}

// previewOf shows an object with the values that the browser sent along.
func previewOf(p *runtime.ObjectPreview) string {
	if len(p.Properties) == 0 {
		return p.Description
	}
	list := p.Subtype == runtime.ObjectPreviewSubtypeArray
	parts := make([]string, len(p.Properties), len(p.Properties)+1)
	for i, property := range p.Properties {
		value := property.Value
		if property.Type == runtime.PropertyPreviewTypeString {
			value = strconv.Quote(value)
		}
		if !list {
			value = property.Name + ": " + value
		}
		parts[i] = value
	}
	if p.Overflow {
		parts = append(parts, "...")
	}
	if list {
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func scriptError(d *runtime.ExceptionDetails) pageMessage {
	m := pageMessage{kind: kindScriptError, text: d.Text}
	if d.Exception != nil {
		// The description of an error ends with the list of calls. File and line
		// say what matters of it.
		what, _, _ := strings.Cut(consoleValue(d.Exception), "\n    at ")
		m.text = what
		if strings.HasSuffix(d.Text, "(in promise)") {
			m.text = "in a promise: " + what
		}
	}
	m.file, m.line = placeIn(d.StackTrace)
	if m.file == "" {
		m.file, m.line = d.URL, d.LineNumber+1
	}
	return m
}

func chromeMessage(e *browserlog.Entry) pageMessage {
	m := pageMessage{kind: kindOrdinary, ordinary: true, text: e.Text, file: e.URL}
	switch e.Level {
	case browserlog.EntryLevelError:
		m.kind, m.ordinary = kindError, false
	case browserlog.EntryLevelWarning:
		m.kind, m.ordinary = kindWarning, false
	}
	if file, line := placeIn(e.StackTrace); file != "" {
		m.file, m.line = file, line
	} else if e.LineNumber > 0 {
		// The browser counts from 0 and leaves the number out when there is no line.
		m.line = e.LineNumber + 1
	}
	return m
}

// placeIn returns the file and the line, counted from 1, of the innermost call
// that has a file.
func placeIn(trace *runtime.StackTrace) (file string, line int64) {
	if trace == nil {
		return "", 0
	}
	for _, call := range trace.CallFrames {
		if call != nil && call.URL != "" {
			return call.URL, call.LineNumber + 1
		}
	}
	return "", 0
}

// withoutUser takes the user name and the password out of an address.
func withoutUser(address string) string {
	scheme, rest, ok := strings.Cut(address, "://")
	if !ok || strings.ContainsAny(scheme, ":/?#,") {
		return address
	}
	host := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		host = rest[:end]
	}
	return scheme + "://" + rest[strings.LastIndex(host, "@")+1:]
}

// failureReason says in words why a request failed.
func failureReason(e *network.EventLoadingFailed) string {
	switch {
	case e.BlockedReason != "":
		return "blocked by the browser: " + string(e.BlockedReason)
	case e.CorsErrorStatus != nil:
		return "blocked by the browser: the other site does not allow it (" + string(e.CorsErrorStatus.CorsError) + ")"
	}
	name := strings.TrimPrefix(e.ErrorText, "net::")
	switch name {
	case "ERR_NAME_NOT_RESOLVED", "ERR_NAME_RESOLUTION_FAILED", "ERR_ICANN_NAME_COLLISION":
		return "name not found"
	case "ERR_CONNECTION_REFUSED", "ERR_CONNECTION_RESET", "ERR_CONNECTION_CLOSED", "ERR_CONNECTION_FAILED",
		"ERR_CONNECTION_ABORTED", "ERR_CONNECTION_TIMED_OUT", "ERR_ADDRESS_UNREACHABLE",
		"ERR_INTERNET_DISCONNECTED", "ERR_NETWORK_CHANGED", "ERR_TIMED_OUT":
		return "no connection"
	case "ERR_ABORTED":
		return "cancelled"
	}
	if e.Canceled {
		return "cancelled"
	}
	if name == "" {
		return "unknown reason"
	}
	return name
}

// ---------------------------------------------------------------------------
// Answering
// ---------------------------------------------------------------------------

// logOfTab returns the log of the tab that ctx reaches.
func logOfTab(tool string, tab context.Context) (*pageLog, error) {
	if c := chromedp.FromContext(tab); c != nil && c.Target != nil {
		if l := pageLogOf(c.Target.TargetID); l != nil {
			return l, nil
		}
	}
	return nil, fmt.Errorf("%s: messages and requests of this tab are not recorded. Open the page in a new tab.", tool)
}

// logText is what a tool shows of the log.
type logText struct {
	text string
	// notes are remarks on what is missing.
	notes []string
}

// addTo puts the remarks into the result of a tool.
func (t logText) addTo(result map[string]any) map[string]any {
	if len(t.notes) > 0 {
		result["note"] = strings.Join(t.notes, ". ")
	}
	return result
}

// readMessages returns what the page and the pages in it wrote, one entry per
// line, the oldest first. Without all, ordinary messages are left out.
func readMessages(c tabCall, tool string, all bool) (logText, error) {
	l, err := logOfTab(tool, c.tab)
	if err != nil {
		return logText{}, err
	}
	// Embedded pages of other sites have a connection of their own. Making it
	// brings what they wrote so far. The messages of the main page are here
	// already, so a page that doesn't answer is no reason to fail.
	short := c
	var cancel context.CancelFunc
	short.call, cancel = context.WithTimeout(c.call, logFramesTimeout)
	defer cancel()
	var missing string
	pages := newPageFrames(short)
	defer pages.close()
	if err := pages.lookWhenLoaded(); err != nil {
		if c.call.Err() != nil {
			return logText{}, c.call.Err()
		}
		missing = "the page does not answer, so messages of embedded pages may be missing"
	} else {
		missing = notLookedInto(pages.embedded)
	}
	out := l.showMessages(all)
	if missing != "" {
		out.notes = append(out.notes, missing)
	}
	return out, nil
}

func (l *pageLog) showMessages(all bool) logText {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out logText
	var lines strings.Builder
	for _, m := range l.messages {
		if m.ordinary && !all {
			continue
		}
		lines.WriteString(m.at.UTC().Format(time.RFC3339) + " " + m.kind + ": " + m.text)
		if m.file != "" {
			lines.WriteString(" (" + m.file)
			if m.line > 0 {
				lines.WriteString(":" + strconv.FormatInt(m.line, 10))
			}
			lines.WriteString(")")
		}
		lines.WriteString("\n")
	}
	out.text = applySensitiveReplacer(lines.String())
	dropped := l.droppedMessages
	if !all {
		dropped = l.droppedProblems
	}
	if dropped > 0 {
		out.notes = append(out.notes, olderDropped(dropped))
	}
	if l.cameBack {
		out.notes = append(out.notes, "the browser showed this page again as it was left; what happened before that is not listed")
	}
	if len(l.drives) > 0 {
		out.notes = append(out.notes, personDroveNote)
	}
	if l.failed != nil {
		out.notes = append(out.notes, "messages may be missing, the browser did not send all of them: "+l.failed.Error())
	}
	return out
}

func olderDropped(n int) string {
	if n == 1 {
		return "1 older one dropped"
	}
	return strconv.Itoa(n) + " older ones dropped"
}

// readRequests lists the requests of the page, one per line, the oldest first.
// Without all, pictures, fonts and styles are left out unless they failed.
func readRequests(c tabCall, tool string, all bool) (logText, error) {
	l, err := logOfTab(tool, c.tab)
	if err != nil {
		return logText{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var out logText
	var lines strings.Builder
	left := 0
	for _, r := range l.requests {
		if r.isFile() && !all {
			left++
			continue
		}
		lines.WriteString(r.line(l.site) + "\n")
	}
	out.text = applySensitiveReplacer(lines.String())
	dropped := l.droppedRequests
	if !all {
		dropped -= l.droppedFiles
	}
	if dropped > 0 {
		out.notes = append(out.notes, olderDropped(dropped))
	}
	if left > 0 {
		out.notes = append(out.notes, count(left, "file")+" (pictures, fonts, styles) not listed; level: all shows them")
	}
	if l.cameBack {
		out.notes = append(out.notes, "the browser showed this page again as it was left; what happened before that is not listed")
	}
	if len(l.drives) > 0 {
		out.notes = append(out.notes, personDroveNote)
	}
	if l.site != "" && lines.Len() > 0 {
		out.notes = append(out.notes, "addresses that begin with / belong to "+l.site)
	}
	return out, nil
}

// isFile reports whether the request is for a picture, a font or a style that
// did not fail.
func (r *pageRequest) isFile() bool {
	switch r.kind {
	case network.ResourceTypeImage, network.ResourceTypeFont, network.ResourceTypeStylesheet:
		return r.failure == "" && r.status < 400
	}
	return false
}

// line shows a request: "4 GET /api/basket 404 fetch, 23 bytes, 5 ms".
func (r *pageRequest) line(site string) string {
	address := r.address
	if path := strings.TrimPrefix(address, site); site != "" && strings.HasPrefix(path, "/") {
		address = path
	}
	line := fmt.Sprintf("%d %s %s ", r.number, r.method, shorten(address, maxShownAddress))
	if r.status != 0 {
		line += strconv.FormatInt(r.status, 10) + " "
	}
	line += strings.ToLower(string(r.kind))
	switch {
	case r.failure != "":
		line += ", failed: " + r.failure
	case r.ended == 0:
		line += ", not finished"
	case r.redirected:
		line += ", sent on to the next address"
	default:
		line += fmt.Sprintf(", %d bytes", r.size)
	}
	if r.ended != 0 {
		line += fmt.Sprintf(", %.0f ms", (r.ended.Float64()-r.started.Float64())*1000)
	}
	if r.imitated {
		line += ", imitated"
	}
	return line
}

func answerGoneErr(tool string, number int) error {
	return fmt.Errorf("%s: the answer to request %d is no longer available. Repeat the action and ask again.", tool, number)
}

func noSuchRequestErr(tool string, number int) error {
	return fmt.Errorf("%s: there is no request %d in this tab. source \"network\" lists them with their numbers.", tool, number)
}

// answerGoneMessages are the browser's answers when it holds the text no longer.
var answerGoneMessages = []string{
	"No resource with given identifier found", // the page has changed
	"No data found for resource with given identifier",
	"Request content was evicted from inspector cache",
}

// answerErr says why the text of a request could not be read. That it is no longer
// available is only one of the reasons.
func answerErr(tool string, r pageRequest, err error) error {
	var e *cdproto.Error
	dropped := errors.As(err, &e) && slices.ContainsFunc(answerGoneMessages, func(m string) bool {
		return strings.Contains(e.Message, m)
	})
	// The text goes with the embedded page that asked for it.
	if dropped || isPageGone(err) || r.source.Err() != nil {
		return answerGoneErr(tool, r.number)
	}
	return fmt.Errorf("%s: the answer to request %d could not be read: %w", tool, r.number, err)
}

// requestDetails returns the text that came back for the request with the number,
// whole, and what else is to say about the request.
func requestDetails(c tabCall, tool string, number int) (text string, about map[string]any, err error) {
	// While a dialog blocks the tab, the time of the call is over from the start.
	if err = c.call.Err(); err != nil {
		return "", nil, err
	}
	l, err := logOfTab(tool, c.tab)
	if err != nil {
		return "", nil, err
	}
	l.mu.Lock()
	var r pageRequest
	for _, kept := range l.requests {
		if kept.number == number {
			r = *kept
			break
		}
	}
	known, personal := number <= l.lastNumber, slices.Contains(l.personal, number)
	l.mu.Unlock()
	switch {
	case !known:
		return "", nil, noSuchRequestErr(tool, number)
	case personal:
		return "", nil, fmt.Errorf("%s: request %d was sent while a person was driving the browser, so it is not shown.", tool, number)
	case r.number == 0:
		return "", nil, answerGoneErr(tool, number)
	}

	about = map[string]any{"request": r.line(""), "address": r.address}
	switch {
	case r.redirected:
		about["note"] = "this answer has no text: it sent the page on to another address, which is a request of its own"
		return "", about, nil
	case r.failure != "":
		about["note"] = "this request has no answer: " + r.failure
		return "", about, nil
	case r.ended == 0:
		about["note"] = "this request is not finished. Ask again later"
		return "", about, nil
	case r.isMedia():
		about["note"] = "this answer has no text: it is " + r.mime
		return "", about, nil
	case r.kind == network.ResourceTypePreflight:
		about["note"] = "this answer has no text: with this request the browser asked the other site for permission"
		return "", about, nil
	}

	ctx, cancel := within(c.call, r.source)
	defer cancel()
	body, err := ask(ctx, network.GetResponseBody, network.GetResponseBodyParams{RequestID: r.id})
	switch {
	case err == nil:
	case c.call.Err() != nil:
		return "", nil, c.call.Err()
	case isCDPTimeout(err):
		return "", nil, err
	default:
		return "", nil, answerErr(tool, r, err)
	}
	if !utf8.Valid(body.Body) || slices.Contains(body.Body, 0) {
		about["note"] = "this answer has no text: it is " + r.mime
		return "", about, nil
	}
	return applySensitiveReplacer(string(body.Body)), about, nil
}

// isMedia reports whether the answer is a picture, a sound, a film or a font. A
// drawing in SVG is text.
func (r *pageRequest) isMedia() bool {
	what, _, _ := strings.Cut(r.mime, "/")
	switch what {
	case "image", "audio", "video", "font":
		return !strings.HasPrefix(r.mime, "image/svg")
	}
	return r.kind == network.ResourceTypeFont || r.kind == network.ResourceTypeMedia
}
