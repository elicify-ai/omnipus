package browser

// downloads.go: every file that a page hands out in the agent's tabs lands in
// downloads/ in the working folder, and the agent is told.
//
// The browser writes a running download into a staging folder inside the browser's
// own profile. A complete one is moved into the working folder in one step, so
// an unfinished or refused file is never seen there. Whose working folder that
// is, is decided by the call that last used the tab.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Download limits are variables so that tests can lower them. The
// free space that always stays on the disk is omnpkg.LedgerMarginBytes.
var (
	// maxDownloadBytes is the largest file that is kept.
	maxDownloadBytes int64 = 500 << 20
	// maxRunningDownloads is how many may run at once in one workspace.
	maxRunningDownloads = 5
	// maxNamedDownloads is how many ended downloads one result names.
	maxNamedDownloads = 20
	// downloadStartGrace is how long a wait looks for a download that the action
	// before it has only just caused.
	downloadStartGrace = 3 * time.Second
)

const (
	// downloadsFolder is the folder in the working folder.
	downloadsFolder = "downloads"
	// downloadStagingFolder is the folder in the browser's profile.
	downloadStagingFolder = "omnipus-downloads"
	// downloadCommandTimeout bounds one question to the browser about a download.
	downloadCommandTimeout = 2 * time.Second
	// maxRememberedDownloads bounds the list of ended ones that nobody asked for.
	maxRememberedDownloads = 200
)

var (
	_ = watchBrowsers(browserWatcher{name: "downloads", browserStarted: followDownloads})
	_ = watchCalls(callWatcher{started: noteDownloadOwner})
	_ = noteResults(downloadNotes)
)

// ---------------------------------------------------------------------------
// The downloads of one workspace
// ---------------------------------------------------------------------------

// downloads holds what one workspace's browser downloads. It outlives the
// manager, which a reload of the settings replaces while the browser keeps running.
type downloads struct {
	staging string
	ledger  *omnpkg.DiskLedger

	mu sync.Mutex
	// changed closes at the next change and is then replaced.
	changed  chan struct{}
	mgr      *BrowserManager
	followed map[*chromedp.Browser]bool
	// broken says for a connected browser why its downloads could not be set up.
	broken map[*chromedp.Browser]error
	items  []*download
	// owners holds the last call of each tab set, latest the newest of all.
	owners map[string]*downloadOwner
	latest string
	// turns holds the running turns whose end is registered.
	turns map[string]bool
}

// downloadOwner is the call whose files a download belongs to.
type downloadOwner struct {
	ctx   context.Context // does not end with the call
	scope turnScope
	turn  string
	audit *audit.Logger
}

type downloadState int

const (
	downloadRuns downloadState = iota
	// downloadComplete: on its way into the owner's working folder. Without an
	// owner it stays aside: a person can start a download before any agent has
	// used the tab, and then nobody's working folder is known yet.
	downloadComplete
	downloadEnded
)

type download struct {
	browser *chromedp.Browser
	guid    string
	name    string
	address string
	frame   cdp.FrameID
	tabSet  string
	// turn is the turn that ends this download with it, or "".
	turn  string
	owner *downloadOwner
	disk  *omnpkg.Reservation
	begun time.Time

	state    downloadState
	received int64
	// path is where the file was saved, for read_file; "" when it was not.
	path string
	size int64
	// problem says why nothing was saved.
	problem string

	// What the agent has been told: that it began, that it ended, and that it
	// ended in answer to a wait.
	toldBegin, toldEnd, toldWait bool
}

var knownDownloads = struct {
	mu        sync.Mutex
	byStaging map[string]*downloads
	// ledgers holds one account of the free space per profile root. Workspaces
	// share the disk, so they share the account.
	ledgers map[string]*omnpkg.DiskLedger
}{byStaging: map[string]*downloads{}, ledgers: map[string]*omnpkg.DiskLedger{}}

// downloadsOf returns the downloads of the browser that m drives, or nil when it
// has no profile folder.
func downloadsOf(m *BrowserManager) *downloads {
	m.mu.Lock()
	profile := m.cfg.ProfileDir
	m.mu.Unlock()
	if profile == "" {
		return nil
	}
	profile = filepath.Clean(profile)
	staging, root := filepath.Join(profile, downloadStagingFolder), filepath.Dir(profile)

	knownDownloads.mu.Lock()
	defer knownDownloads.mu.Unlock()
	d := knownDownloads.byStaging[staging]
	if d == nil {
		ledger := knownDownloads.ledgers[root]
		if ledger == nil {
			ledger = omnpkg.NewDiskLedger(root)
			knownDownloads.ledgers[root] = ledger
		}
		d = &downloads{
			staging: staging, ledger: ledger, mgr: m,
			changed:  make(chan struct{}),
			followed: map[*chromedp.Browser]bool{},
			broken:   map[*chromedp.Browser]error{},
			owners:   map[string]*downloadOwner{},
			turns:    map[string]bool{},
		}
		knownDownloads.byStaging[staging] = d
	}
	return d
}

func (d *downloads) changedLocked() {
	close(d.changed)
	d.changed = make(chan struct{})
}

// clearLeftDownloads empties the staging folders that an earlier run of the
// program left behind. refused names the workspaces that another running program
// holds; theirs stay.
func (p *BrowserPool) clearLeftDownloads(refused []string) {
	root := p.profileRoot()
	profiles, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		logger.WarnCF("browser", "Could not look for unfinished downloads of an earlier run",
			map[string]any{"error": err.Error()})
		return
	}
	for _, profile := range profiles {
		workspace, ok := strings.CutPrefix(profile.Name(), browsingProfileSegmentPrefix)
		if !ok || !profile.IsDir() {
			continue
		}
		key, err := newBrowsingKey(workspace)
		if err != nil || slices.Contains(refused, key.String()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, profile.Name(), downloadStagingFolder)); err != nil {
			logger.WarnCF("browser", "Could not remove unfinished downloads of an earlier run",
				map[string]any{"workspace": workspace, "error": err.Error()})
		}
	}
}

// unfinished reports whether a wait has to go on for this download.
func (it *download) unfinished() bool {
	return it.state == downloadRuns || it.state == downloadComplete && it.owner != nil
}

// ---------------------------------------------------------------------------
// Following the browser
// ---------------------------------------------------------------------------

// downloadEvents passes the browser's events on in their order. The goroutine that
// reads the browser connection delivers them and must never wait.
type downloadEvents struct {
	mu     sync.Mutex
	events []any
	ready  chan struct{}
}

func (q *downloadEvents) put(ev any) {
	switch ev.(type) {
	case *browser.EventDownloadWillBegin, *browser.EventDownloadProgress:
	default:
		return
	}
	q.mu.Lock()
	q.events = append(q.events, ev)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *downloadEvents) take() []any {
	q.mu.Lock()
	defer q.mu.Unlock()
	events := q.events
	q.events = nil
	return events
}

// followDownloads makes a browser that just started save into the staging
// folder. life ends with the connection to it.
func followDownloads(ctx context.Context, m *BrowserManager, life context.Context) error {
	c := chromedp.FromContext(life)
	if c == nil || c.Browser == nil {
		return errors.New("the browser is not connected")
	}
	d := downloadsOf(m)
	if d == nil {
		return errors.New("the browser has no profile folder to keep unfinished downloads in")
	}
	d.mu.Lock()
	d.mgr = m
	known, first := d.followed[c.Browser], len(d.followed) == 0
	d.followed[c.Browser] = true
	d.mu.Unlock()
	if known {
		return nil // a new manager for a browser that kept running
	}
	err := d.follow(ctx, life, c.Browser, first)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err == nil {
		delete(d.broken, c.Browser)
		return nil
	}
	delete(d.followed, c.Browser)
	if d.broken[c.Browser] == nil {
		context.AfterFunc(life, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			delete(d.broken, c.Browser)
		})
	}
	d.broken[c.Browser] = err
	return err
}

// unavailable says why the browser of these tabs downloads nothing, or "". Its
// next new tab tries the set-up again.
func (d *downloads) unavailable(scope turnScope) string {
	tab, err := scope.mgr.activeTabContext(scope.sid)
	if err != nil {
		return "" // no tab, so no browser that could download
	}
	c := chromedp.FromContext(tab)
	if c == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.broken[c.Browser]; err != nil {
		return fmt.Sprintf("downloads don't work in this browser: %s. Opening a new tab tries to set them up again.", err)
	}
	return ""
}

func (d *downloads) follow(ctx, life context.Context, b *chromedp.Browser, first bool) error {
	if first {
		if err := os.RemoveAll(d.staging); err != nil {
			return fmt.Errorf("unfinished downloads of an earlier run could not be removed: %w", err)
		}
	}
	if err := os.MkdirAll(d.staging, 0o700); err != nil {
		return err
	}
	listening, stop := context.WithCancel(life)
	events := &downloadEvents{ready: make(chan struct{}, 1)}
	if err := chromedp.ListenBrowser(listening, events.put); err != nil {
		stop()
		return err
	}
	tellEvents := true
	_, err := cdp.Call(ctx, b, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
		Behavior:      browser.SetDownloadBehaviorBehaviorAllowAndName,
		DownloadPath:  d.staging,
		EventsEnabled: &tellEvents,
	})
	if err != nil {
		stop()
		return err
	}
	go func() {
		defer stop()
		for {
			select {
			case <-life.Done():
				d.browserGone(b)
				return
			case <-events.ready:
				for _, ev := range events.take() {
					switch ev := ev.(type) {
					case *browser.EventDownloadWillBegin:
						d.began(life, b, ev)
					case *browser.EventDownloadProgress:
						d.progressed(life, b, ev)
					}
				}
			}
		}
	}()
	return nil
}

// browserGone ends what still ran in a browser that closed or crashed.
func (d *downloads) browserGone(b *chromedp.Browser) {
	d.mu.Lock()
	delete(d.followed, b)
	var cut []*download
	for _, it := range d.items {
		if it.browser == b && it.state == downloadRuns {
			cut = append(cut, it)
		}
	}
	d.mu.Unlock()
	for _, it := range cut {
		d.fail(it, brokeOff(it))
		d.removeStaged(it)
	}
}

func (d *downloads) find(guid string) *download {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, it := range slices.Backward(d.items) {
		if it.guid == guid {
			return it
		}
	}
	return nil
}

// began takes in a new download, or cancels it at once.
func (d *downloads) began(life context.Context, b *chromedp.Browser, ev *browser.EventDownloadWillBegin) {
	it := &download{
		browser: b, guid: ev.GUID, name: downloadName(ev.SuggestedFilename), address: ev.URL,
		frame: ev.FrameID, begun: time.Now(),
	}
	it.tabSet = d.tabSetOf(life, b, ev.FrameID)
	d.mu.Lock()
	m := d.mgr
	d.mu.Unlock()
	personDrives := it.tabSet != "" && m.Live().IsStoodDown(it.tabSet)
	// Before anyone hears of the download, so that a refused one never counts as
	// started. Its events wait here, so nothing of it is saved meanwhile either.
	refusal := refusedDownload(life, m, it)

	d.mu.Lock()
	it.owner = d.owners[it.tabSet]
	// A download of a person who is driving does not end with the agent's turn.
	if it.owner != nil && !personDrives && d.turns[it.owner.turn] {
		it.turn = it.owner.turn
	}
	running := 0
	for _, other := range d.items {
		if other.state == downloadRuns {
			running++
		}
	}
	d.items = append(d.items, it)
	d.forgetOldLocked()
	d.changedLocked()
	d.mu.Unlock()

	if refusal != "" {
		d.cancel(life, it, refusal)
		return
	}
	if running >= maxRunningDownloads {
		d.cancel(life, it, fmt.Sprintf("%d downloads are already running in this workspace. The download of %s was "+
			"cancelled. Wait with browser_wait and state \"download\", then start it again.", maxRunningDownloads, quoted(it.name)))
		return
	}
	disk, err := d.ledger.Reserve(0)
	if err != nil {
		d.cancel(life, it, noRoom(it, err))
		return
	}
	d.mu.Lock()
	it.disk = disk
	d.mu.Unlock()
}

// refusedDownload applies the address check of browser_navigate to the address
// that the file comes from, which the browser names after all redirects. It returns why
// the file may not come from there, or "".
func refusedDownload(ctx context.Context, m *BrowserManager, it *download) string {
	scheme, _, _ := strings.Cut(it.address, ":")
	if scheme == "blob" || scheme == "data" {
		return "" // made by the loaded page itself, no address is opened for it
	}
	err := m.checkAddress(ctx, it.address)
	var lookup *net.DNSError
	if err == nil || errors.As(err, &lookup) { // no answer from the name server is no refusal
		return ""
	}
	return fmt.Sprintf("%s The download of %s was cancelled. Nothing was saved.",
		strings.TrimPrefix(addressFailureText("", it.address, err), ": "), quoted(it.name))
}

// progressed keeps a running download within the limits and takes in its end.
func (d *downloads) progressed(life context.Context, b *chromedp.Browser, ev *browser.EventDownloadProgress) {
	it := d.find(ev.GUID)
	if it == nil {
		return
	}
	d.mu.Lock()
	state, disk := it.state, it.disk
	received, total := int64(ev.ReceivedBytes), int64(ev.TotalBytes)
	more := received - it.received
	it.received = received
	d.mu.Unlock()
	if state != downloadRuns {
		// Cancelled by us. The browser says so when it has let go of the file.
		if ev.State != browser.DownloadProgressStateInProgress {
			d.removeStaged(it)
		}
		return
	}

	if ev.State == browser.DownloadProgressStateCanceled {
		d.fail(it, brokeOff(it))
		d.removeStaged(it)
		return
	}
	if max(received, total) > maxDownloadBytes {
		d.cancel(life, it, fmt.Sprintf("the download of %s is larger than %d MB and was cancelled. Nothing was saved.",
			quoted(it.name), maxDownloadBytes>>20))
		return
	}
	if ev.State == browser.DownloadProgressStateCompleted {
		d.arrived(it)
		return
	}
	disk.Wrote(more)
	err := disk.Ensure(max(received, total))
	if err == nil {
		// Something else may fill the disk meanwhile.
		_, err = d.ledger.Reserve(0)
	}
	if err != nil {
		d.cancel(life, it, noRoom(it, err))
	}
}

// arrived saves a complete download, or keeps it aside until an agent uses the
// tab that it came from.
func (d *downloads) arrived(it *download) {
	d.mu.Lock()
	if it.state != downloadRuns {
		d.mu.Unlock()
		d.removeStaged(it) // the turn ended in this moment
		return
	}
	if it.owner == nil {
		it.owner = d.owners[it.tabSet]
	}
	owner := it.owner
	it.state = downloadComplete // from here on the end of the turn leaves it alone
	d.changedLocked()
	d.mu.Unlock()
	if owner != nil {
		d.save(it)
	}
}

// save moves the complete file into the owner's working folder.
func (d *downloads) save(it *download) {
	staged := filepath.Join(d.staging, it.guid)
	path, size, err := moveToDownloads(it.owner, staged, it.name)
	if err != nil {
		problem := fmt.Sprintf("the download of %s could not be saved: %s. Nothing was saved.", quoted(it.name), err)
		if errors.Is(err, tools.ErrOutsideScope) {
			problem = fmt.Sprintf("the folder %q leads out of your working folder. Nothing was saved.", downloadsFolder)
		}
		d.fail(it, problem)
		d.removeStaged(it)
		return
	}
	d.removeStaged(it)
	d.end(it, path, size, "")
}

// cancel stops a download in the browser and says why.
func (d *downloads) cancel(ctx context.Context, it *download, problem string) {
	d.fail(it, problem)
	d.stopInChrome(ctx, it)
}

func (d *downloads) stopInChrome(ctx context.Context, it *download) {
	ctx, cancel := context.WithTimeout(ctx, downloadCommandTimeout)
	defer cancel()
	_, err := cdp.Call(ctx, it.browser, browser.CancelDownload, browser.CancelDownloadParams{GUID: it.guid})
	select {
	case <-it.browser.LostConnection: // it runs no download anymore
	default:
		if err != nil {
			logger.WarnCF("browser", "Chrome did not confirm that a download was cancelled",
				map[string]any{"file": it.name, "error": err.Error()})
		}
	}
	d.removeStaged(it)
}

func (d *downloads) fail(it *download, problem string) { d.end(it, "", it.received, problem) }

// end records how a download ended, once. The first reason counts.
func (d *downloads) end(it *download, path string, size int64, problem string) {
	d.mu.Lock()
	if it.state == downloadEnded {
		d.mu.Unlock()
		return
	}
	it.state, it.path, it.size, it.problem = downloadEnded, path, size, problem
	disk, owner := it.disk, it.owner
	d.changedLocked()
	d.mu.Unlock()
	if disk != nil {
		_ = disk.Release(nil) // without a remover it cannot fail
	}
	if owner == nil || owner.audit == nil {
		return
	}
	details := map[string]any{
		"workspace_id": owner.scope.key.WorkspaceID(),
		"browsing_key": owner.scope.key.String(),
		"tab_owner":    owner.scope.owner.String(),
		"file":         it.name,
		"size":         size,
		"site":         downloadSite(it.address),
	}
	decision := audit.DecisionAllow
	if problem != "" {
		decision, details["reason"] = audit.DecisionDeny, problem
	} else {
		details["file"] = path
	}
	err := owner.audit.Log(&audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     audit.EventBrowserDownload,
		Decision:  decision,
		AgentID:   tools.ToolAgentID(owner.ctx),
		SessionID: tools.ToolTranscriptSessionID(owner.ctx),
		Details:   details,
	})
	if err != nil {
		logger.ErrorCF("browser", "The audit entry of a download could not be written",
			map[string]any{"file": it.name, "error": err.Error()})
	}
}

// removeStaged removes what the browser wrote for a download, complete or not.
func (d *downloads) removeStaged(it *download) {
	for _, name := range []string{it.guid, it.guid + ".crdownload"} {
		if err := os.Remove(filepath.Join(d.staging, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.WarnCF("browser", "An unfinished download could not be removed from the staging folder",
				map[string]any{"file": it.name, "error": err.Error()})
		}
	}
}

// forgetOldLocked drops the oldest ended downloads that the agent knows about.
func (d *downloads) forgetOldLocked() {
	over := len(d.items) - maxRememberedDownloads
	if over <= 0 {
		return
	}
	d.items = slices.DeleteFunc(d.items, func(it *download) bool {
		if over <= 0 || it.state != downloadEnded || !it.toldEnd {
			return false
		}
		over--
		return true
	})
}

// ---------------------------------------------------------------------------
// Whose download it is
// ---------------------------------------------------------------------------

// tabSetOf names the tab set that a download came from. The browser names the frame:
// usually a tab, else an embedded page or a tab that only opened for the file.
func (d *downloads) tabSetOf(life context.Context, b *chromedp.Browser, frame cdp.FrameID) string {
	d.mu.Lock()
	m, latest := d.mgr, d.latest
	d.mu.Unlock()
	tabs, contexts := m.tabSetsByTarget()
	if set, ok := tabs[target.ID(frame)]; ok {
		return set
	}

	ctx, cancel := context.WithTimeout(life, downloadCommandTimeout)
	defer cancel()
	if list, err := cdp.Call(ctx, b, target.GetTargets, target.GetTargetsParams{}); err == nil {
		above := make(map[target.ID][]target.ID, len(list.TargetInfos))
		for _, info := range list.TargetInfos {
			above[info.TargetID] = []target.ID{info.ParentID, target.ID(info.ParentFrameID), info.OpenerID}
		}
		seen := map[target.ID]bool{}
		for next := []target.ID{target.ID(frame)}; len(next) > 0; next = next[1:] {
			id := next[0]
			if set, ok := tabs[id]; ok {
				return set
			}
			if id != "" && !seen[id] {
				seen[id] = true
				next = append(next, above[id]...)
			}
		}
	}
	for id, tab := range contexts {
		c := chromedp.FromContext(tab)
		if c == nil || c.Target == nil {
			continue
		}
		tree, err := cdp.Call(ctx, c.Target, page.GetFrameTree, cdp.Empty{})
		if err == nil && inFrameTree(tree.FrameTree, frame) {
			return tabs[id]
		}
	}
	return latest
}

func inFrameTree(tree *page.FrameTree, frame cdp.FrameID) bool {
	if tree == nil {
		return false
	}
	if tree.Frame != nil && tree.Frame.ID == frame {
		return true
	}
	return slices.ContainsFunc(tree.ChildFrames, func(t *page.FrameTree) bool { return inFrameTree(t, frame) })
}

// tabSetsByTarget returns the tab set and the context of every tab.
func (m *BrowserManager) tabSetsByTarget() (map[target.ID]string, map[target.ID]context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sets, contexts := map[target.ID]string{}, map[target.ID]context.Context{}
	for set, se := range m.sessions {
		for _, tab := range se.tabs {
			sets[tab.targetID], contexts[tab.targetID] = set, tab.ctx
		}
	}
	return sets, contexts
}

// noteDownloadOwner remembers, before a tool acts, whose files a download in
// these tabs belongs to, and makes the end of the turn end its downloads.
func noteDownloadOwner(ctx context.Context, call browserCall) {
	m, set := call.scope.mgr, call.scope.sid
	d := downloadsOf(m)
	if d == nil {
		return
	}
	turn := tools.ToolTurnID(ctx)
	owner := &downloadOwner{ctx: context.WithoutCancel(ctx), scope: call.scope, turn: turn, audit: call.audit}

	d.mu.Lock()
	d.mgr = m
	d.owners[set], d.latest = owner, set
	var waiting []*download
	for _, it := range d.items {
		if it.state == downloadComplete && it.owner == nil && it.tabSet == set {
			it.owner = owner
			waiting = append(waiting, it)
		}
	}
	register := turn != "" && !d.turns[turn]
	if register {
		d.turns[turn] = true
	}
	d.mu.Unlock()

	if register {
		_, err := m.atTurnEnd(ctx, "running downloads", func(ctx context.Context) error {
			d.endTurn(ctx, turn)
			return nil
		})
		if err != nil {
			logger.WarnCF("browser", "A browser call came after its turn had ended",
				map[string]any{"turn_id": turn, "error": err.Error()})
		}
	}
	for _, it := range waiting {
		d.save(it)
	}
}

// endTurn cancels what the turn still downloads. After the turn nobody is left to
// tell.
func (d *downloads) endTurn(ctx context.Context, turn string) {
	goesOn := turnGoesOn(ctx)
	d.mu.Lock()
	delete(d.turns, turn)
	var running []*download
	for _, it := range d.items {
		if it.turn == turn && it.state == downloadRuns {
			it.toldEnd, it.toldWait = !goesOn, !goesOn
			running = append(running, it)
		}
	}
	d.mu.Unlock()
	var wg sync.WaitGroup
	for _, it := range running {
		why := "the turn ended before the download was complete"
		if goesOn {
			why = fmt.Sprintf("the download of %s was cancelled: the browser was restarted or switched off. "+
				"Nothing was saved.", quoted(it.name))
		}
		wg.Go(func() { d.cancel(ctx, it, why) })
	}
	wg.Wait()
}

// ---------------------------------------------------------------------------
// Telling the agent
// ---------------------------------------------------------------------------

// downloadNotes names, in every result, the downloads that began and that ended
// since the result before, and says when the browser can't download.
func downloadNotes(_ context.Context, scope turnScope) []resultNote {
	if scope.mgr.Live().IsStoodDown(scope.sid) {
		return nil // what the person downloads is told when they give back
	}
	d := downloadsOf(scope.mgr)
	if d == nil {
		return nil
	}
	unavailable := d.unavailable(scope)
	d.mu.Lock()
	defer d.mu.Unlock()
	var running, ended []*download
	for _, it := range d.items {
		switch {
		case it.tabSet != scope.sid:
		case it.state == downloadEnded && !it.toldEnd:
			it.toldEnd, it.toldBegin = true, true
			ended = append(ended, it)
		case it.unfinished() && !it.toldBegin:
			it.toldBegin = true
			running = append(running, it)
		}
	}
	var notes []resultNote
	if unavailable != "" {
		notes = append(notes, resultNote{"downloads_unavailable", unavailable})
	}
	saved, failed := endedLines(ended)
	if len(saved) > 0 {
		notes = append(notes, resultNote{"downloads", saved})
	}
	if len(failed) > 0 {
		notes = append(notes, resultNote{"downloads_not_saved", failed})
	}
	if len(running) > 0 {
		notes = append(notes, resultNote{"downloads_running", runningLines(running)})
	}
	return notes
}

// endedLines names at most maxNamedDownloads downloads, saved ones first, and
// then the number of the rest.
func endedLines(ended []*download) (saved, failed []string) {
	named, rest := 0, 0
	for _, it := range ended {
		if it.path == "" {
			continue
		}
		if named++; named > maxNamedDownloads {
			rest++
			continue
		}
		saved = append(saved, fmt.Sprintf("%s (%s)", it.path, fileSize(it.size)))
	}
	if rest > 0 {
		saved = append(saved, fmt.Sprintf("%d more", rest))
	}
	rest = 0
	for _, it := range ended {
		if it.path != "" {
			continue
		}
		if named++; named > maxNamedDownloads {
			rest++
			continue
		}
		failed = append(failed, it.problem)
	}
	if rest > 0 {
		failed = append(failed, fmt.Sprintf("%d more", rest))
	}
	return saved, failed
}

func runningLines(running []*download) []string {
	shown := running[:min(len(running), maxNamedDownloads)]
	lines := make([]string, 0, len(shown)+1)
	for _, it := range shown {
		lines = append(lines, it.name)
	}
	if more := len(running) - len(shown); more > 0 {
		lines = append(lines, fmt.Sprintf("%d more", more))
	}
	return lines
}

// waitForDownloads is browser_wait with the state "download". It waits until
// none of the agent's downloads runs, at most limit, and names those that ended
// since the last wait. Only when nothing at all was saved it is an error.
func waitForDownloads(ctx context.Context, scope turnScope, limit time.Duration) *tools.ToolResult {
	const tool = "browser_wait"
	d := downloadsOf(scope.mgr)
	if d == nil {
		return tools.ErrorResult(tool + ": downloads are not available, the browser has no profile folder")
	}
	started := time.Now()
	timeUp := time.NewTimer(limit)
	defer timeUp.Stop()
	for {
		unavailable := d.unavailable(scope)
		d.mu.Lock()
		changed := d.changed
		var running, ended []*download
		for _, it := range d.items {
			switch {
			case it.tabSet != scope.sid:
			case it.unfinished():
				running = append(running, it)
			case it.state == downloadEnded && !it.toldWait:
				ended = append(ended, it)
			}
		}
		if unavailable != "" && len(running) == 0 && len(ended) == 0 {
			d.mu.Unlock()
			return tools.ErrorResult(tool + ": " + unavailable)
		}
		grace := time.Until(started.Add(min(limit, downloadStartGrace)))
		over := time.Since(started) >= limit
		if over || len(running) == 0 && (len(ended) > 0 || grace <= 0) {
			result := waitedResult(tool, running, ended)
			d.mu.Unlock()
			return result
		}
		d.mu.Unlock()

		var startsLate <-chan time.Time
		if len(running) == 0 {
			startsLate = time.After(grace)
		}
		select {
		case <-changed:
		case <-startsLate:
		case <-timeUp.C:
		case <-ctx.Done():
			return tools.ErrorResult(fmt.Sprintf("%s: the wait was stopped: %s", tool, context.Cause(ctx)))
		}
	}
}

// waitedResult builds the answer and marks what it names. The caller holds d.mu.
func waitedResult(tool string, running, ended []*download) *tools.ToolResult {
	for _, it := range ended {
		it.toldBegin, it.toldEnd, it.toldWait = true, true, true
	}
	for _, it := range running {
		it.toldBegin = true
	}
	saved, failed := endedLines(ended)
	if len(saved) == 0 && len(running) == 0 && len(failed) > 0 {
		return tools.ErrorResult(tool + ": " + strings.Join(failed, " "))
	}
	result := map[string]any{"finished": len(running) == 0, "downloads": append([]string{}, saved...)}
	if len(failed) > 0 {
		result["downloads_not_saved"] = failed
	}
	if len(running) > 0 {
		result["downloads_running"] = runningLines(running)
	}
	return jsonResult(result)
}

// downloadOfAddress names the download that began because the address opened in
// a tab is a file. since is the moment before the address was opened.
func downloadOfAddress(ctx context.Context, m *BrowserManager, tab target.ID, since time.Time) (name string, ok bool) {
	d := downloadsOf(m)
	if d == nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, downloadCommandTimeout)
	defer cancel()
	for {
		d.mu.Lock()
		changed := d.changed
		for _, it := range slices.Backward(d.items) {
			if it.frame == cdp.FrameID(tab) && !it.begun.Before(since) {
				if it.problem != "" { // cancelled at once; the note says why
					d.mu.Unlock()
					return "", false
				}
				it.toldBegin = true
				d.mu.Unlock()
				return it.name, true
			}
		}
		d.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return "", false
		}
	}
}

// ---------------------------------------------------------------------------
// Into the working folder
// ---------------------------------------------------------------------------

// moveToDownloads moves a complete file into downloads/ of the owner's working
// folder, through the same path check as the agent's file tools. It never
// overwrites a file. path is relative to the working folder, as read_file takes
// it.
func moveToDownloads(owner *downloadOwner, staged, name string) (path string, size int64, err error) {
	info, err := os.Stat(staged)
	if err != nil {
		return "", 0, fmt.Errorf("the browser did not leave the file where it was told to: %w", err)
	}
	policy, err := tools.ResolveTurnFSPolicy(owner.ctx, owner.scope.files.agentHome, owner.scope.files.restrict)
	if err != nil {
		return "", 0, err
	}
	resolve := func(path string) (*tools.PathHandle, error) {
		return tools.ResolvePath(owner.ctx, policy, audit.EventBrowserDownload, "", tools.FSOpWrite, path)
	}
	folder, err := resolve(downloadsFolder)
	if err != nil {
		return "", 0, err
	}
	defer folder.Close()
	if mkdirErr := folder.MkdirAll(0o755); mkdirErr != nil {
		return "", 0, mkdirErr
	}
	place, err := folder.RealPath()
	if err != nil {
		return "", 0, err
	}
	file, err := publish(staged, place, name)
	if err != nil {
		return "", 0, err
	}
	path = downloadsFolder + "/" + file
	// First the name in the browser profile goes: the path check refuses a file
	// that has a second name elsewhere in the data folder.
	if err = os.Remove(staged); err == nil {
		// The folder may have been replaced by a link in the meantime.
		var check *tools.PathHandle
		if check, err = resolve(path); err == nil {
			_, err = check.Stat()
			_ = check.Close()
		}
	}
	if err != nil {
		return "", 0, errors.Join(err, os.Remove(filepath.Join(place, file)))
	}
	return path, info.Size(), nil
}

// Variables so that a test can act as another disk.
var (
	linkFile   = os.Link
	renameFile = os.Rename
)

// publish gives a complete file the first free name in folder and returns that
// name. It appears there only when the whole file is there, also when the folder
// is on another disk. staged may still be there afterwards.
func publish(staged, folder, name string) (file string, err error) {
	from, give := staged, linkFile
	file = name
	for n := 1; ; {
		err := give(from, filepath.Join(folder, file))
		switch {
		case err == nil:
			return file, nil
		case errors.Is(err, fs.ErrExist):
			file = shortened(name, fmt.Sprintf(" (%d)", n))
			n++
		case from == staged: // another disk, or a file system without links
			if from, err = copyInto(folder, staged); err != nil {
				return "", err
			}
			defer removeCopy(from)
			give = nameCopy
		default:
			return "", err
		}
	}
}

// copyInto copies a file into folder under a hidden name, which it returns.
func copyInto(folder, from string) (hidden string, err error) {
	in, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(folder, ".omnipus-download-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return "", errors.Join(err, os.Remove(out.Name()))
	}
	return out.Name(), nil
}

// nameCopy names a complete file in the folder where it lies. The error is
// fs.ErrExist when the name is taken. Only without links an empty file holds the
// name for a moment, between two calls.
func nameCopy(from, to string) error {
	err := linkFile(from, to)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// A file system without links: take the name and put the file there at once.
	taken, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err = taken.Close(); err == nil {
		err = renameFile(from, to)
	}
	if err != nil {
		return errors.Join(err, os.Remove(to))
	}
	return nil
}

// removeCopy removes the hidden name, which is gone already after a rename.
func removeCopy(hidden string) {
	if err := os.Remove(hidden); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.WarnCF("browser", "The hidden copy of a download could not be removed",
			map[string]any{"error": err.Error()})
	}
}

// ---------------------------------------------------------------------------
// Names and messages
// ---------------------------------------------------------------------------

const (
	maxDownloadNameRunes = 120
	// maxDownloadNameBytes keeps a name with room for " (123)" below what file
	// systems take, 255 bytes.
	maxDownloadNameBytes = 240
)

// downloadName makes a safe file name of the name that a site suggests.
func downloadName(suggested string) string {
	name := strings.ToValidUTF8(suggested, "_")
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r <= 0x9f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimLeft(name, ".")
	if strings.TrimSpace(name) == "" {
		return "download"
	}
	return shortened(name, "")
}

// shortened puts mark between the name and its ending and cuts the name so that
// the whole fits.
func shortened(name, mark string) string {
	ending := filepath.Ext(name)
	if ending == name || len([]rune(ending)) > 20 {
		ending = ""
	}
	stem := []rune(strings.TrimSuffix(name, ending))
	tail := mark + ending
	for len(stem) > 1 && (len(stem)+len([]rune(tail)) > maxDownloadNameRunes ||
		len(string(stem))+len(tail) > maxDownloadNameBytes) {
		stem = stem[:len(stem)-1]
	}
	return string(stem) + tail
}

func brokeOff(it *download) string {
	return fmt.Sprintf("the download of %s broke off after %d MB. Nothing was saved.", quoted(it.name), it.received>>20)
}

// noRoom explains why the disk account did not admit a download.
func noRoom(it *download, err error) string {
	var refusal *omnpkg.PackageError
	if errors.As(err, &refusal) && refusal.Code == omnpkg.CodeInsufficientDisk {
		return fmt.Sprintf("less than 1 GB is free on the disk. The download of %s was cancelled.", quoted(it.name))
	}
	return fmt.Sprintf("the download of %s was cancelled, the free space on the disk could not be read: %s. Nothing was saved.",
		quoted(it.name), err)
}

func quoted(name string) string { return `"` + name + `"` }

// fileSize writes a size for the agent.
func fileSize(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// downloadSite returns the host that a file came from.
func downloadSite(address string) string {
	u, err := url.Parse(strings.TrimPrefix(address, "blob:"))
	if err != nil {
		return ""
	}
	return u.Hostname()
}
