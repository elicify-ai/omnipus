package browser

// frames.go: the embedded pages (iframes) of a tab.
//
// The browser runs an embedded page of another site in a process of its own, as a
// target of its own. Commands to the tab don't reach it. An embedded page of
// the same site lives inside the tab, but the page's own scripts can only look
// into it when scheme, host and port are equal, so it is reached through its
// document object and never by a script of the page around it.
//
// pageFrames hides that difference: every embedded page is a pageFrame with a
// context for commands and a handle on its document.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// maxEmbeddedPages is how many embedded pages of a page are looked into. A
	// page with advertising can hold hundreds.
	maxEmbeddedPages = 50
	// maxEmbeddedDepth is how deep embedded pages may be nested.
	maxEmbeddedDepth = 5
	// embeddedPageTimeout is the time one embedded page gets to answer. After
	// it the page is named as not looked into.
	embeddedPageTimeout = 2 * time.Second
	// embeddedPagesAtOnce is how many embedded pages are opened side by side.
	embeddedPagesAtOnce = 8
	// frameTargetPoll is the pause between two tries to attach. The browser can
	// create the target of a frame a moment after its element.
	frameTargetPoll = 20 * time.Millisecond
	// maxShownAddress limits an address in a message to the agent.
	maxShownAddress = 200
)

// ---------------------------------------------------------------------------
// Attaching
// ---------------------------------------------------------------------------

// attachedFrames holds the frames that are attached at the moment. An attached
// frame is used again by later calls, and it is let go when its tab ends.
var attachedFrames = frameSessions{byKey: map[frameKey]*frameSession{}, turns: map[string]bool{}}

// frameKey names a frame in a tab. The attachment of the tab is part of it, so
// a tab that was opened again after a crash never finds a frame of the old one.
type frameKey struct {
	tab   *chromedp.Target
	frame cdp.FrameID
}

type frameSessions struct {
	mu    sync.Mutex
	byKey map[frameKey]*frameSession
	// turns holds the turns whose end lets go of their frames.
	turns map[string]bool
}

// frameSession is one attached frame.
type frameSession struct {
	key frameKey
	// ctx reaches the frame. It ends with the tab or when the frame is let go.
	ctx    context.Context
	cancel context.CancelFunc
	// giveUp ends an attaching that is still going on.
	giveUp context.CancelFunc
	// done closes when attaching has ended. ctx and err are set before.
	done chan struct{}
	err  error
	// unanswered is true while awaitAnswer waits for the page.
	unanswered atomic.Bool
	// users holds the turns that worked in the frame, protected by the lock of
	// frameSessions. Two chats can use the same tab.
	users map[string]bool
}

// tabCall is one tool call on a tab.
type tabCall struct {
	mgr *BrowserManager
	// turn is the context of the tool. It knows the turn and ends with a Stop.
	turn context.Context
	// tab lives as long as the tab.
	tab context.Context
	// call is for commands to the tab. It ends with the tool call.
	call context.Context
	// change knows whether the call made the tab go to another page.
	change *pageChange
}

// startTabCall prepares a tool call on a tab: it ends after limit, with a Stop
// and with the tab.
//
// The tool calls the returned function at its end. When the call has made the
// page go away, it waits for the new page, so that the next call never works on
// the old one. A page that didn't come in time is waited for by the next call.
//
// When a dialog blocks the tab already, the time of the call is over from the
// start: the tool does nothing and names the dialog, as after a dialog that opens
// while it waits. A tool that doesn't need the page uses startTabCallBehindDialog.
// Without a dialog, what an earlier one kept down comes up first.
func startTabCall(mgr *BrowserManager, turn, tab context.Context, limit time.Duration) (tabCall, context.CancelFunc) {
	if mgr.blockedByDialog(tab) == nil {
		c, done := startTabCallBehindDialog(mgr, turn, tab, limit)
		sendOwedReleases(c.call)
		return c, done
	}
	c, done := startTabCallAtOnce(mgr, turn, tab, limit)
	over, cancel := context.WithDeadline(c.call, time.Now())
	c.call = over
	return c, func() { cancel(); done() }
}

// startTabCallBehindDialog is startTabCall for a tool that also works while a
// dialog blocks the page.
func startTabCallBehindDialog(mgr *BrowserManager, turn, tab context.Context, limit time.Duration) (
	tabCall, context.CancelFunc,
) {
	c, done := startTabCallAtOnce(mgr, turn, tab, limit)
	awaitMissingPage(c.call)
	return c, done
}

// startTabCallAtOnce is startTabCall for a tool that must work while the next
// page of the tab is still missing.
func startTabCallAtOnce(mgr *BrowserManager, turn, tab context.Context, limit time.Duration) (tabCall, context.CancelFunc) {
	call, cancel := context.WithTimeout(tab, limit)
	stop := context.AfterFunc(turn, cancel)
	c := tabCall{mgr: mgr, turn: turn, tab: tab, call: call, change: watchPageChange(call)}
	if running, _ := turn.Value(currentCallKey{}).(*browserCall); running != nil && running.scope.mgr != nil {
		c.change.count = running.scope.actions
	}
	return c, func() { c.settle(); stop(); cancel() }
}

// attachFrame is the only function that attaches to a frame. tab is the
// context of the tab and lives as long as it; limit ends the waiting.
//
// Letting go of the frame must only detach: without WithDetachOnCancel the end
// of the context closes the target, and for a frame the browser then closes the
// person's whole tab.
func attachFrame(tab, limit context.Context, id cdp.FrameID, options ...chromedp.ContextOption) (
	context.Context, context.CancelFunc, error,
) {
	options = append(options, chromedp.WithTargetID(target.ID(id)), chromedp.WithDetachOnCancel())
	for {
		ctx, cancel := chromedp.NewContext(tab, options...)
		// The attachment lives as long as the context of its first command, so
		// the time limit can't be part of that context.
		stop := context.AfterFunc(limit, cancel)
		err := chromedp.Do(ctx)
		if inTime := stop(); err == nil && inTime {
			return ctx, cancel, nil
		}
		cancel()
		if limit.Err() != nil {
			return nil, nil, limit.Err()
		}
		if !isNoSuchTarget(err) {
			return nil, nil, err
		}
		select {
		case <-limit.Done():
			return nil, nil, limit.Err()
		case <-time.After(frameTargetPoll):
		}
	}
}

func isNoSuchTarget(err error) bool {
	var e *cdproto.Error
	return errors.As(err, &e) && strings.HasPrefix(e.Message, "No target with given id")
}

// session returns the attached frame and attaches it when it isn't yet.
// It stays attached until the last turn that used it has ended.
func (s *frameSessions) session(c tabCall, limit context.Context, id cdp.FrameID) (*frameSession, error) {
	tab := chromedp.FromContext(c.tab)
	if tab == nil || tab.Target == nil {
		return nil, errors.New("the tab is not attached")
	}
	key := frameKey{tab: tab.Target, frame: id}
	turn := tools.ToolTurnID(c.turn)

	s.mu.Lock()
	fs, ok := s.byKey[key]
	var attaching context.Context
	if !ok {
		fs = &frameSession{key: key, done: make(chan struct{}), users: map[string]bool{}}
		// Other calls can wait for it as well, so it has its own time and not that
		// of the first call.
		attaching, fs.giveUp = context.WithTimeout(c.tab, embeddedPageTimeout)
		s.byKey[key] = fs
	}
	newTurn := turn != "" && !s.turns[turn]
	if turn != "" {
		fs.users[turn] = true
		s.turns[turn] = true
	}
	s.mu.Unlock()

	if !ok {
		go s.attach(c, attaching, fs)
	}
	if newTurn {
		_, err := c.mgr.atTurnEnd(c.turn, "embedded pages", func(ctx context.Context) error {
			return s.letGoOfTurn(ctx, turn)
		})
		if err != nil {
			return nil, err
		}
	}
	select {
	case <-fs.done:
		if ok && errors.Is(fs.err, context.DeadlineExceeded) && limit.Err() == nil {
			return s.session(c, limit, id) // it began earlier, and this call has time left
		}
		return fs, fs.err
	case <-limit.Done():
		return nil, limit.Err()
	}
}

// attach attaches a new entry and tells the watchers about it. A page that
// doesn't answer can hold up a watcher longer than a caller wants to wait.
func (s *frameSessions) attach(c tabCall, limit context.Context, fs *frameSession) {
	defer close(fs.done)
	defer fs.giveUp()
	fs.ctx, fs.cancel, fs.err = attachFrame(c.tab, limit, fs.key.frame)
	if fs.err != nil {
		s.forget(fs)
		return
	}
	context.AfterFunc(fs.ctx, func() { s.forget(fs) })
	c.mgr.announceFrame(fs.key.tab.TargetID, fs.ctx, target.ID(fs.key.frame))
}

func (s *frameSessions) forget(fs *frameSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byKey[fs.key] == fs {
		delete(s.byKey, fs.key)
	}
}

// letGo detaches a frame whose target has ended or that left the page. The
// caller doesn't wait: a busy page answers late.
func (s *frameSessions) letGo(fs *frameSession) {
	s.forget(fs)
	go fs.cancel()
}

// ofTab returns the frames of the tab that are attached or being attached.
func (s *frameSessions) ofTab(tab *chromedp.Target) []*frameSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []*frameSession
	for key, fs := range s.byKey {
		if key.tab == tab {
			all = append(all, fs)
		}
	}
	return all
}

// letGoOfEnded detaches the frames of the tab that the browser has ended. present
// names the ones that were just seen in the page. The others are asked and not
// simply dropped, because another call may have attached one a moment ago. One that
// still owes an answer is not asked: when its target has ended, the wait ends too.
func (s *frameSessions) letGoOfEnded(tab *chromedp.Target, present map[cdp.FrameID]bool) {
	for _, fs := range s.ofTab(tab) {
		if present[fs.key.frame] {
			continue
		}
		<-fs.done
		if fs.err != nil || fs.unanswered.Load() {
			continue
		}
		ctx, cancel := context.WithTimeout(fs.ctx, embeddedPageTimeout)
		_, err := ask(ctx, runtime.Evaluate, runtime.EvaluateParams{Expression: "0"})
		cancel()
		if isPageGone(err) {
			s.letGo(fs)
		}
	}
}

// letGoOfTurn detaches the frames that only this turn used and returns when
// they are detached. The tab and the pages in it stay as they are.
func (s *frameSessions) letGoOfTurn(ctx context.Context, turn string) error {
	s.mu.Lock()
	delete(s.turns, turn)
	var last []*frameSession
	for key, fs := range s.byKey {
		if !fs.users[turn] {
			continue
		}
		delete(fs.users, turn)
		if len(fs.users) == 0 {
			last = append(last, fs)
			delete(s.byKey, key)
		}
	}
	s.mu.Unlock()

	detached := make(chan struct{})
	go func() {
		defer close(detached)
		atOnce(last, func(fs *frameSession) {
			fs.giveUp()
			<-fs.done
			if fs.err == nil {
				fs.cancel()
			}
		})
	}()
	select {
	case <-detached:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("embedded pages are still attached: %w", ctx.Err())
	}
}

// awaitAnswer is for a page that owes an answer to a call that didn't wait for it.
// The browser can't take a question back, so this one is the last until the page
// answers: it frees what the late answers hold in the page. The wait ends when the
// frame is let go.
func (fs *frameSession) awaitAnswer(group string) {
	if fs.unanswered.Swap(true) {
		return
	}
	go func() {
		defer fs.unanswered.Store(false)
		_ = runTab(fs.ctx, newTabCommand(runtime.ReleaseObjectGroup,
			runtime.ReleaseObjectGroupParams{ObjectGroup: group}))
	}()
}

// callContext returns the frame's context, ended by the call as well: its
// time limit, a Stop, a closed tab.
func (fs *frameSession) callContext(call context.Context) (context.Context, context.CancelFunc) {
	ctx, cancelCause := context.WithCancelCause(fs.ctx)
	stop := context.AfterFunc(call, func() { cancelCause(context.Cause(call)) })
	cancel := func() { stop(); cancelCause(context.Canceled) }
	if limit, ok := call.Deadline(); ok {
		limited, cancelLimit := context.WithDeadline(ctx, limit)
		return limited, func() { cancelLimit(); cancel() }
	}
	return ctx, cancel
}

// ---------------------------------------------------------------------------
// The pages of a tab
// ---------------------------------------------------------------------------

// pageFrame is the main page of a tab or one embedded page.
type pageFrame struct {
	// ctx reaches the page. An embedded page without a target of its own
	// shares the context of the page around it.
	ctx context.Context
	// parent is the page around this one, nil for the main page.
	parent   *pageFrame
	children []*pageFrame
	depth    int

	id cdp.FrameID
	// owner is the <iframe> element in the page around this one.
	owner     runtime.RemoteObjectID
	ownerNode cdp.BackendNodeID
	// doc is the document of the page, listed the result of listFramesJS.
	doc, listed runtime.RemoteObjectID
	// group names the handles that this look takes on objects of the page.
	group string
	// session is set when the page has a target of its own.
	session *frameSession

	title, name, address string
	// inView is false when no part of the element is in the visible part of the
	// tab.
	inView bool

	// notLookedInto says why the page could not be read, "" when it could.
	notLookedInto string
}

// pageFrames is the main page of a tab with its embedded pages, as one tool
// call sees them.
type pageFrames struct {
	tabCall

	main *pageFrame
	// embedded holds the embedded pages in document order, each followed by the
	// pages in it, and also those that were not looked into.
	embedded []*pageFrame

	// silent holds the pages that used up their time in an earlier look.
	silent map[cdp.FrameID]string
	joined map[*frameSession]joinedFrame
	mu     sync.Mutex // protects silent and joined
}

type joinedFrame struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// lookNumber gives every look a group of handles of its own, so letting go of
// one look never takes the elements of another.
var lookNumber atomic.Uint64

// newPageFrames prepares the look at the pages of a tab. close must run when
// the tool call ends.
func newPageFrames(c tabCall) *pageFrames {
	return &pageFrames{
		tabCall: c,
		silent:  map[cdp.FrameID]string{},
		joined:  map[*frameSession]joinedFrame{},
	}
}

// close gives back the handles. The frames stay attached for the next call.
func (p *pageFrames) close() {
	p.release()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, j := range p.joined {
		j.cancel()
	}
	p.joined = map[*frameSession]joinedFrame{}
}

// release lets the pages free the objects of the last look. It doesn't wait,
// and a handle that is not released goes away with its page.
func (p *pageFrames) release() {
	if p.main == nil {
		return
	}
	group := p.main.group
	targets := []context.Context{p.tab}
	for _, f := range p.embedded {
		if f.session != nil {
			targets = append(targets, f.session.ctx)
		}
	}
	p.main, p.embedded = nil, nil
	go atOnce(targets, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, embeddedPageTimeout)
		defer cancel()
		_ = runTab(ctx, newTabCommand(runtime.ReleaseObjectGroup,
			runtime.ReleaseObjectGroupParams{ObjectGroup: group}))
	})
}

// look finds the pages of the tab as they are now. An error means that the main
// page didn't answer; an embedded page that didn't answer says so itself.
func (p *pageFrames) look() error {
	main, err := p.lookAtMain()
	if err != nil {
		return err
	}

	found := 0
	for level := main.children; len(level) > 0; {
		open := level[:0:0]
		for _, f := range level {
			switch {
			case f.depth > maxEmbeddedDepth:
				f.notLookedInto = fmt.Sprintf("nested more than %d deep", maxEmbeddedDepth)
			case found == maxEmbeddedPages:
				f.notLookedInto = fmt.Sprintf("only %d embedded pages are looked into", maxEmbeddedPages)
			default:
				found++
				open = append(open, f)
			}
		}
		atOnce(open, p.open)
		level = nil
		for _, f := range open {
			level = append(level, f.children...)
		}
	}

	p.keep(main)
	return nil
}

// lookAtMain begins a look with the main page. Its children are the embedded pages
// in it, which nobody has asked yet.
func (p *pageFrames) lookAtMain() (*pageFrame, error) {
	p.release()
	main := &pageFrame{
		ctx: p.call, inView: true,
		group: fmt.Sprintf("omnipus-look-%d", lookNumber.Add(1)),
	}
	if c := chromedp.FromContext(p.tab); c != nil && c.Target != nil {
		// The main page of a tab has the id of the tab.
		main.id = cdp.FrameID(c.Target.TargetID)
	}
	doc, err := documentOf(p.call, main.group)
	if err != nil {
		return nil, err
	}
	main.doc = doc
	if err := main.read(p.call); err != nil {
		return nil, err
	}
	return main, nil
}

// keep notes the pages of a finished look and lets go of the frames that have ended.
func (p *pageFrames) keep(main *pageFrame) {
	p.main = main
	p.embedded = nil
	present := map[cdp.FrameID]bool{}
	var add func(*pageFrame)
	add = func(f *pageFrame) {
		for _, c := range f.children {
			p.embedded = append(p.embedded, c)
			present[c.id] = true
			add(c)
		}
	}
	add(main)
	if c := chromedp.FromContext(p.tab); c != nil && c.Target != nil {
		go attachedFrames.letGoOfEnded(c.Target, present)
	}
}

// lookWhenLoaded is look for a tool that needs the contents of all pages: it
// gives embedded pages that are still loading their time.
func (p *pageFrames) lookWhenLoaded() error {
	end := time.Now().Add(embeddedPageTimeout)
	for {
		if err := p.look(); err != nil {
			return err
		}
		loading := false
		for _, f := range p.embedded {
			loading = loading || f.notLookedInto == stillLoading
		}
		if !loading || time.Now().After(end) {
			return nil
		}
		select {
		case <-p.call.Done():
			return p.call.Err()
		case <-time.After(textResolvePollInterval):
		}
	}
}

const (
	stillLoading = "still loading"
	noAnswer     = "it did not answer"
)

// open connects to an embedded page and reads what is in it.
func (p *pageFrames) open(f *pageFrame) {
	limit, cancel := context.WithTimeout(p.call, embeddedPageTimeout)
	defer cancel()

	err := p.connect(f, limit)
	if err == nil {
		err = f.read(limit)
	}
	if err == nil {
		return
	}
	f.children = nil
	p.failed(f, err, limit)
}

// failed notes that an embedded page could not be read. limit is the context
// of the time that it had.
func (p *pageFrames) failed(f *pageFrame, err error, limit context.Context) {
	f.notLookedInto = noAnswer
	switch {
	case errors.Is(err, errPageLoading):
		f.notLookedInto = stillLoading
	case isPageGone(err):
		// It moved or went away while it was read. The next look finds it as it
		// is then.
		f.notLookedInto = "it was just changing"
		if f.session != nil && errors.Is(err, chromedp.ErrTargetDetached) {
			attachedFrames.letGo(f.session)
		}
	case limit.Err() != nil && p.call.Err() == nil && f.id != "":
		// Don't spend the time again in the next look of this call.
		p.mu.Lock()
		p.silent[f.id] = noAnswer
		p.mu.Unlock()
	}
}

var errPageLoading = errors.New("the embedded page is still loading")

// connect sets the frame's id, document and context.
func (p *pageFrames) connect(f *pageFrame, limit context.Context) error {
	node, err := describeElement(limit, f.parent.ctx, f.owner)
	if err != nil {
		return err
	}
	f.id, f.ownerNode = node.FrameID, node.BackendNodeID
	p.mu.Lock()
	reason := p.silent[f.id]
	p.mu.Unlock()
	if reason != "" {
		return errors.New(reason)
	}

	if node.ContentDocument != nil {
		// Same process as the page around it.
		f.ctx = f.parent.ctx
		f.doc, err = resolveNode(limit, f.ctx, node.ContentDocument.BackendNodeID, f.group)
		return err
	}

	fs, err := attachedFrames.session(p.tabCall, limit, f.id)
	if err != nil {
		return err
	}
	f.session = fs
	p.mu.Lock()
	j, ok := p.joined[fs]
	if !ok {
		j.ctx, j.cancel = fs.callContext(p.call)
		p.joined[fs] = j
	}
	p.mu.Unlock()
	f.ctx = j.ctx
	ctx, cancel := within(limit, f.ctx)
	defer cancel()
	f.doc, err = documentOf(ctx, f.group)
	return err
}

// pageContents is what listFramesJS returns.
type pageContents struct {
	Title  string `json:"title"`
	URL    string `json:"url"`
	Frames []struct {
		Title  string `json:"title"`
		Name   string `json:"name"`
		Src    string `json:"src"`
		InView bool   `json:"inView"`
	} `json:"frames"`
}

// domHelpersJS holds the helpers that the scripts of this package share.
//
// visible: the element has a box with a size and is not hidden. seen: it is also
// not fully transparent. A transparent field over a drawn one is common, and it
// takes the clicks, so only words and pages need to be seen. eachElement: every
// element below root in document order, also those in open web components.
const domHelpersJS = `
  function visible(el) {
    var rects = el.getClientRects(), sized = false;
    for (var i = 0; i < rects.length && !sized; i++) { sized = rects[i].width > 0 && rects[i].height > 0; }
    if (!sized) { return false; }
    return el.ownerDocument.defaultView.getComputedStyle(el).visibility !== 'hidden';
  }
  function seen(el) {
    return visible(el) && !(parseFloat(el.ownerDocument.defaultView.getComputedStyle(el).opacity) <= 0);
  }
  function eachElement(root, visit) {
    var all = root.querySelectorAll('*');
    for (var i = 0; i < all.length; i++) {
      visit(all[i]);
      if (all[i].shadowRoot) { eachElement(all[i].shadowRoot, visit); }
    }
  }
`

// listFramesJS runs on a document. It returns the visible embedded pages in it;
// frames of one pixel, which sites use for counting, are not pages to look at.
const listFramesJS = `function() {` + domHelpersJS + `
  var els = [], frames = [], win = this.defaultView;
  eachElement(this, function(el) {
    if ((el.localName !== 'iframe' && el.localName !== 'frame') || !seen(el)) { return; }
    var box = el.getBoundingClientRect();
    if (box.width <= 1 || box.height <= 1) { return; }
    els.push(el);
    frames.push({
      title: el.getAttribute('title') || '', name: el.getAttribute('name') || '', src: el.src || '',
      inView: box.bottom > 0 && box.right > 0 && box.top < win.innerHeight && box.left < win.innerWidth
    });
  });
  return {els: els, info: {title: this.title, url: this.URL, frames: frames}};
}`

// read reads title and address of the page and lists the pages in it.
func (f *pageFrame) read(limit context.Context) error {
	ctx, cancel := within(limit, f.ctx)
	defer cancel()

	listed, err := callForObject(ctx, f.doc, listFramesJS)
	if err != nil {
		return err
	}
	f.listed = listed
	var in pageContents
	if infoErr := callOn(ctx, listed, `function() { return this.info; }`, &in); infoErr != nil {
		return infoErr
	}
	if f.parent != nil && in.URL == "about:blank" && loadsPage(f.address) {
		// The element is there, its page has not arrived.
		return errPageLoading
	}
	if f.title == "" {
		f.title = onOneLine(in.Title)
	}
	f.address = in.URL

	if len(in.Frames) == 0 {
		return nil
	}
	owners, err := objectsIn(ctx, listed, "els")
	if err != nil {
		return err
	}
	if len(owners) != len(in.Frames) {
		return fmt.Errorf("the page listed %d embedded pages and gave %d", len(in.Frames), len(owners))
	}
	f.children = make([]*pageFrame, len(owners))
	for i, info := range in.Frames {
		f.children[i] = &pageFrame{
			parent: f, depth: f.depth + 1, owner: owners[i], group: f.group,
			title: onOneLine(info.Title), name: onOneLine(info.Name),
			address: info.Src, inView: f.inView && info.InView,
		}
	}
	return nil
}

// loadsPage reports whether an iframe with this address fetches a page.
func loadsPage(src string) bool {
	return strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "file://")
}

// ---------------------------------------------------------------------------
// Naming a page
// ---------------------------------------------------------------------------

// label is the title of an embedded page, or what comes closest to one.
func (f *pageFrame) label() string {
	switch {
	case f.title != "":
		return f.title
	case f.name != "":
		return f.name
	default:
		return "without a title"
	}
}

// site is the host of the page. A page without an address of its own belongs to
// the page around it.
func (f *pageFrame) site() string {
	if u, err := url.Parse(f.address); err == nil && u.Host != "" {
		return u.Host
	}
	if f.parent != nil {
		return f.parent.site()
	}
	return f.address
}

// in names an embedded page in a result: "embedded page Payment (pay.example)".
// It is "" for the main page.
func (f *pageFrame) in() string {
	if f.parent == nil {
		return ""
	}
	return fmt.Sprintf("embedded page %s (%s)", f.label(), f.site())
}

// withAddress names an embedded page with its whole address, to tell it from others.
func (f *pageFrame) withAddress() string {
	address := f.address
	if r := []rune(address); len(r) > maxShownAddress {
		address = string(r[:maxShownAddress]) + "..."
	}
	return fmt.Sprintf("%s (%s)", f.label(), address)
}

func listPages(pages []*pageFrame) string {
	if len(pages) == 0 {
		return "no embedded pages"
	}
	names := make([]string, len(pages))
	for i, f := range pages {
		names[i] = f.withAddress()
	}
	return strings.Join(names, ", ")
}

// frameTop is the value of the option frame that means the main page only.
const frameTop = "top"

// choose returns the pages that the option frame names: all without it, the
// main page for "top", else the one embedded page whose title, name or address
// contains it.
func (p *pageFrames) choose(tool, frame string) ([]*pageFrame, error) {
	switch strings.ToLower(strings.TrimSpace(frame)) {
	case "":
		return append([]*pageFrame{p.main}, p.embedded...), nil
	case frameTop:
		return []*pageFrame{p.main}, nil
	}
	fits := p.fitting(frame)
	switch len(fits) {
	case 1:
		return fits, nil
	case 0:
		return nil, fmt.Errorf("%s: no embedded page matches %q. This page has: %s.",
			tool, frame, listPages(p.embedded))
	default:
		return nil, fmt.Errorf("%s: %q fits %d embedded pages: %s. Use a longer part of the title or address.",
			tool, frame, len(fits), listPages(fits))
	}
}

// fitting returns the embedded pages whose title, name or address contains
// frame. When only one has it as its whole title or name, it is that one: no
// longer part would tell it from the others.
func (p *pageFrames) fitting(frame string) []*pageFrame {
	want := strings.ToLower(strings.TrimSpace(frame))
	var fits, whole []*pageFrame
	for _, f := range p.embedded {
		title, name := strings.ToLower(f.label()), strings.ToLower(f.name)
		if strings.Contains(title, want) || strings.Contains(name, want) ||
			strings.Contains(strings.ToLower(f.address), want) {
			fits = append(fits, f)
		}
		if title == want || name == want {
			whole = append(whole, f)
		}
	}
	if len(whole) == 1 {
		return whole
	}
	return fits
}

// notLookedInto names the pages that could not be read, "" when there are none:
// "10 embedded pages were not looked into: ...".
func notLookedInto(pages []*pageFrame) string {
	const shown = 10
	var names []string
	n := 0
	for _, f := range pages {
		if f.notLookedInto == "" {
			continue
		}
		if n++; n <= shown {
			names = append(names, fmt.Sprintf("%s (%s): %s", f.label(), f.site(), f.notLookedInto))
		}
	}
	if n == 0 {
		return ""
	}
	verb := "embedded pages were"
	if n == 1 {
		verb = "embedded page was"
	}
	text := fmt.Sprintf("%d %s not looked into: %s", n, verb, strings.Join(names, "; "))
	if n > shown {
		text += "; and " + strconv.Itoa(n-shown) + " more"
	}
	return text
}

// openPage looks at the tab once and returns the page that the option frame
// names, the main page without it. done must run when the tool no longer needs
// the page.
func openPage(c tabCall, tool, frame string) (*pageFrames, *pageFrame, func(), error) {
	p := newPageFrames(c)
	fail := func(err error) (*pageFrames, *pageFrame, func(), error) {
		p.close()
		return nil, nil, nil, err
	}
	if frame == "" {
		frame = frameTop
	}
	started := time.Now()
	for {
		if err := p.look(); err != nil {
			return fail(err)
		}
		pages, err := p.choose(tool, frame)
		switch {
		case err == nil && pages[0].notLookedInto == "":
			return p, pages[0], p.close, nil
		case time.Since(started) < embeddedPageTimeout:
			// It may still be on its way.
		case err != nil:
			return fail(err)
		default:
			return fail(fmt.Errorf("%s: the embedded page %s could not be read: %s.",
				tool, pages[0].withAddress(), pages[0].notLookedInto))
		}
		select {
		case <-c.call.Done():
			return fail(c.call.Err())
		case <-time.After(textResolvePollInterval):
		}
	}
}

// askForTree asks the browser for the accessibility tree of one page. On a long page
// the answer takes most of the time of a snapshot. Tests replace it to count the
// requests.
var askForTree = func(ctx context.Context, page accessibility.GetFullAXTreeParams) (accessibility.GetFullAXTreeResult, error) {
	return ask(ctx, accessibility.GetFullAXTree, page)
}

// outline returns the accessibility tree of one page. The pages in it are not
// part of it: each of their <iframe> elements is a node with the ownerNode of
// the page as its DOM node. A page that gives no answer in time is marked as not
// looked into.
func (p *pageFrames) outline(f *pageFrame) ([]*accessibility.Node, error) {
	if f.parent == nil {
		r, err := askForTree(f.ctx, accessibility.GetFullAXTreeParams{})
		return r.Nodes, err
	}
	limit, cancelLimit := context.WithTimeout(p.call, embeddedPageTimeout)
	defer cancelLimit()
	ctx, cancel := within(limit, f.ctx)
	defer cancel()
	var err error
	if f.session != nil && !f.inView {
		err = f.showInTab(ctx)
	}
	var tree accessibility.GetFullAXTreeResult
	if err == nil {
		tree, err = askForTree(ctx, accessibility.GetFullAXTreeParams{FrameID: f.id})
	}
	if err != nil {
		p.failed(f, err, ctx)
	}
	return tree.Nodes, err
}

// worldOf returns the id of the world that the scripts of an embedded page run
// in, for a page that shares the target of the page around it. The browser tells the
// ids of all pages of a target to everyone who attaches to it.
func (p *pageFrames) worldOf(f *pageFrame) (string, error) {
	around := f.parent
	for around.parent != nil && around.session == nil {
		around = around.parent
	}
	limit, cancel := context.WithTimeout(p.call, embeddedPageTimeout)
	defer cancel()
	var mu sync.Mutex
	world := ""
	_, letGo, err := attachFrame(p.tab, limit, around.id, chromedp.WithListener(func(ev any) {
		created, ok := ev.(*runtime.EventExecutionContextCreated)
		if !ok || created.Context == nil {
			return
		}
		var about struct {
			FrameID   cdp.FrameID `json:"frameId"`
			IsDefault bool        `json:"isDefault"`
		}
		if json.Unmarshal(created.Context.AuxData, &about) == nil && about.IsDefault && about.FrameID == f.id {
			mu.Lock()
			world = created.Context.UniqueID
			mu.Unlock()
		}
	}))
	if err != nil {
		return "", err
	}
	letGo()
	mu.Lock()
	defer mu.Unlock()
	if world == "" {
		return "", errors.New("the embedded page runs no scripts")
	}
	return world, nil
}

// ---------------------------------------------------------------------------
// Talking to objects of a page
// ---------------------------------------------------------------------------

// within returns ctx with the time limit of limit, and ends when limit ends.
func within(limit, ctx context.Context) (context.Context, context.CancelFunc) {
	joined, cancelCause := context.WithCancelCause(ctx)
	stop := context.AfterFunc(limit, func() { cancelCause(context.Cause(limit)) })
	end, ok := limit.Deadline()
	if !ok {
		return joined, func() { stop(); cancelCause(context.Canceled) }
	}
	limited, cancel := context.WithDeadline(joined, end)
	return limited, func() { stop(); cancel(); cancelCause(context.Canceled) }
}

// atOnce runs do for every item, a few side by side, and waits for all.
func atOnce[T any](items []T, do func(T)) {
	slots := make(chan struct{}, embeddedPagesAtOnce)
	var wg sync.WaitGroup
	for _, item := range items {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			do(item)
		})
	}
	wg.Wait()
}

// ask sends one command and returns its result.
func ask[P, R any](ctx context.Context, cmd cdp.Command[P, R], params P) (R, error) {
	var res R
	err := runTab(ctx, tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		var err error
		res, err = cdp.Call(ctx, s, cmd, params)
		return err
	}))
	return res, err
}

// documentOf returns a handle on the document of the page that ctx reaches.
//
// DOM.getDocument must not be used for this: it makes the browser forget the node
// numbers that chromedp keeps for the tab, and the next action on an element
// then waits until its time limit.
func documentOf(ctx context.Context, group string) (runtime.RemoteObjectID, error) {
	r, err := ask(ctx, runtime.Evaluate, runtime.EvaluateParams{Expression: "document", ObjectGroup: group})
	if err != nil {
		return "", err
	}
	return objectID(r.Result, r.ExceptionDetails)
}

func objectID(obj *runtime.RemoteObject, exception *runtime.ExceptionDetails) (runtime.RemoteObjectID, error) {
	if exception != nil {
		return "", &chromedp.ExceptionError{ExceptionDetails: exception}
	}
	if obj == nil || obj.ObjectID == "" {
		return "", ErrEmptyAXTree
	}
	return obj.ObjectID, nil
}

// describeElement asks for the facts about an element, for an <iframe> also the
// id of its frame and, in the same process, its document.
func describeElement(limit, ctx context.Context, id runtime.RemoteObjectID) (*cdp.Node, error) {
	ctx, cancel := within(limit, ctx)
	defer cancel()
	r, err := ask(ctx, dom.DescribeNode, dom.DescribeNodeParams{ObjectID: id})
	if err != nil {
		return nil, err
	}
	if r.Node == nil || r.Node.FrameID == "" {
		return nil, errPageLoading
	}
	return r.Node, nil
}

// resolveNode returns a handle on a node of the page.
func resolveNode(limit, ctx context.Context, id cdp.BackendNodeID, group string) (runtime.RemoteObjectID, error) {
	ctx, cancel := within(limit, ctx)
	defer cancel()
	r, err := ask(ctx, dom.ResolveNode, dom.ResolveNodeParams{BackendNodeID: id, ObjectGroup: group})
	if err != nil {
		return "", err
	}
	return objectID(r.Object, nil)
}

// callArguments encodes values for a function in the page. A RemoteObjectID
// becomes the object itself. Everything else travels as JSON data and can never
// become part of the script.
func callArguments(args []any) ([]*runtime.CallArgument, error) {
	out := make([]*runtime.CallArgument, len(args))
	for i, a := range args {
		if id, ok := a.(runtime.RemoteObjectID); ok {
			out[i] = &runtime.CallArgument{ObjectID: id}
			continue
		}
		data, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		out[i] = &runtime.CallArgument{Value: data}
	}
	return out, nil
}

// callOn runs a function with the object as its "this" and decodes the result
// into res. A promise is waited for.
func callOn(ctx context.Context, id runtime.RemoteObjectID, function string, res any, args ...any) error {
	arguments, err := callArguments(args)
	if err != nil {
		return err
	}
	yes := true
	r, err := ask(ctx, runtime.CallFunctionOn, runtime.CallFunctionOnParams{
		FunctionDeclaration: function, ObjectID: id, Arguments: arguments,
		ReturnByValue: &yes, AwaitPromise: &yes,
	})
	if err != nil {
		return err
	}
	if r.ExceptionDetails != nil {
		return &chromedp.ExceptionError{ExceptionDetails: r.ExceptionDetails}
	}
	return decodeScriptResult(r.Result, res)
}

// callForObject is callOn for a function that returns an object of the page. The
// new handle belongs to the group of id.
func callForObject(ctx context.Context, id runtime.RemoteObjectID, function string, args ...any) (runtime.RemoteObjectID, error) {
	arguments, err := callArguments(args)
	if err != nil {
		return "", err
	}
	r, err := ask(ctx, runtime.CallFunctionOn, runtime.CallFunctionOnParams{
		FunctionDeclaration: function, ObjectID: id, Arguments: arguments,
	})
	if err != nil {
		return "", err
	}
	return objectID(r.Result, r.ExceptionDetails)
}

// objectsIn returns handles on the entries of a list that is a field of the
// object, in the order of the list.
func objectsIn(ctx context.Context, id runtime.RemoteObjectID, field string) ([]runtime.RemoteObjectID, error) {
	list, err := callForObject(ctx, id, `function(field) { return this[field]; }`, field)
	if err != nil {
		return nil, err
	}
	yes := true
	r, err := ask(ctx, runtime.GetProperties, runtime.GetPropertiesParams{ObjectID: list, OwnProperties: &yes})
	if err != nil {
		return nil, err
	}
	var ids []runtime.RemoteObjectID
	for _, prop := range r.Result {
		if _, err := strconv.Atoi(prop.Name); err == nil && prop.Value != nil {
			ids = append(ids, prop.Value.ObjectID)
		}
	}
	return ids, nil
}

// pageGoneMessages are the answers of the browser for something that is no longer
// there because the page moved or was replaced.
var pageGoneMessages = []string{
	"Cannot find context with specified id",
	"Could not find object with given id",
	"Could not find node with given id",
	"No node with given id found",
	"No node found for given backend id",
	"Node with given id does not belong to the document",
	"Node is detached from document",
	"Execution context was destroyed",
	"Inspected target navigated or closed",
	"Session with given id not found",
}

// isPageGone reports whether a command failed because its page or element is no
// longer there. It is an answer, so nobody needs to wait for a time limit.
func isPageGone(err error) bool {
	var gone *elementGoneError
	if errors.Is(err, chromedp.ErrTargetDetached) || errors.As(err, &gone) {
		return true
	}
	var e *cdproto.Error
	if !errors.As(err, &e) {
		return false
	}
	for _, m := range pageGoneMessages {
		if strings.Contains(e.Message, m) {
			return true
		}
	}
	return false
}
