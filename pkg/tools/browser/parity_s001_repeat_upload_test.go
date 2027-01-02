package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	cdpsecurity "github.com/chromedp/cdproto/security"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

const repeatUploadTool = "browser_upload_file"
const repeatUploadFresh = "less than a minute ago"

var repeatCatReceipt = browserpages.UploadReceipt{Field: "photo", Files: []string{"cat.png 3"}}

type repeatUploadBrowser struct {
	mgr     *BrowserManager
	coord   *BrowserCoordinator
	home    string
	elapsed atomic.Int64
}

type repeatUploadChat struct {
	registry *tools.ToolRegistry
	owner    TabOwner
	id       string
	turn     string
	caller   string
}

func newRepeatUploadBrowser(t *testing.T, coordinated bool) *repeatUploadBrowser {
	t.Helper()
	skipBrowserInCI(t)
	cfg := BrowserConfig{
		Enabled: true, Headless: true, PageTimeout: 15 * time.Second,
		ProfileDir: t.TempDir(), ExecPath: requireBrowserOrFail(t), TrustPathChrome: true,
		IdleTTL: DefaultIdleTTL,
	}
	mgr, err := NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}))
	require.NoError(t, err)
	b := &repeatUploadBrowser{mgr: mgr, home: t.TempDir()}
	if coordinated {
		b.coord = NewBrowserCoordinator(t.TempDir(), cfg)
		mgr.AttachSharedChrome(b.coord, testKey)
		t.Cleanup(b.coord.Shutdown)
	} else {
		mgr.key = testKey
	}
	start := time.Now()
	mgr.nowFn = func() time.Time { return start.Add(time.Duration(b.elapsed.Load())) }
	t.Cleanup(mgr.Shutdown)
	return b
}

func (b *repeatUploadBrowser) chat(t *testing.T, id, caller string) *repeatUploadChat {
	t.Helper()
	owner, err := TabOwnerSession(id)
	require.NoError(t, err)
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, &fixedResolver{mgr: b.mgr, key: testKey, owner: owner}, true, b.home, true))
	needTool(t, registry, repeatUploadTool, "FR-001")
	return &repeatUploadChat{registry: registry, owner: owner, id: id, turn: id + "-first", caller: caller}
}

func (c *repeatUploadChat) call(t *testing.T, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	ctx := parityAgentCtx(tools.WithAgentID(t.Context(), c.caller), "webchat:"+c.id, "", c.turn)
	res := c.registry.ExecuteWithContext(ctx, name, parityArgs(t, args), "", "", nil)
	require.NotNil(t, res, "%s returned no result", name)
	return res
}

func (c *repeatUploadChat) open(t *testing.T, site string) {
	t.Helper()
	res := c.call(t, "browser_navigate", map[string]any{"url": site})
	require.False(t, res.IsError, "open upload page: %s", res.ForLLM)
}

func (c *repeatUploadChat) field(t *testing.T, paths any) *tools.ToolResult {
	t.Helper()
	return c.call(t, repeatUploadTool, map[string]any{"selector": "#photo", "path": paths})
}

func (c *repeatUploadChat) eval(t *testing.T, js string) any {
	t.Helper()
	res := c.call(t, "browser_evaluate", map[string]any{"js": js})
	require.False(t, res.IsError, "read the page: %s", res.ForLLM)
	return decodeJSON(t, res.ForLLM)["result"]
}

func repeatUploadFile(t *testing.T, dir, name, data string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600))
}

func repeatUploadSetup(t *testing.T, mode string) (*repeatUploadBrowser, *repeatUploadChat, *browserpages.RepeatUploadSite, string) {
	t.Helper()
	b := newRepeatUploadBrowser(t, false)
	c := b.chat(t, "chat-one", "caller-one")
	site := browserpages.StartRepeatUploadSite(t, mode)
	c.open(t, site.URL)
	repeatUploadFile(t, b.home, "cat.png", "cat")
	return b, c, site, "cat.png"
}

func requireUploadHandOver(t *testing.T, res *tools.ToolResult) {
	t.Helper()
	require.False(t, res.IsError, "upload should attach now; got: %s", res.ForLLM)
}

func repeatUploadRefusal(file, site, age string) string {
	return fmt.Sprintf(`browser_upload_file: %q was already handed to %s %s, and the site may have received it. No file was attached now. Call again only if the person asked for it again or the page shows that it rejected the file. Otherwise tell the person that the site did not confirm it.`, file, site, age)
}

func assertRepeatUploadRefused(t *testing.T, res *tools.ToolResult, file, site, age string) {
	t.Helper()
	want := repeatUploadRefusal(file, site, age)
	assert.True(t, res.IsError, "repeat upload must refuse with M-150; got: %s", res.ForLLM)
	assert.Equal(t, want, res.ForLLM, "the complete refusal is M-150")
}

// repeatUploadRefusalMany is the plural M-150 for two or more repeated files
// of one call: every repeated file, and only those, in the order of the
// call's list, and the age of the most recent of their hand-overs (FR-001,
// M-150's second form, S-001.34).
func repeatUploadRefusalMany(files []string, site, age string) string {
	quoted := make([]string, len(files))
	for i, file := range files {
		quoted[i] = fmt.Sprintf("%q", file)
	}
	names := strings.Join(quoted[:len(quoted)-1], ", ") + " and " + quoted[len(quoted)-1]
	return fmt.Sprintf(`browser_upload_file: %s were already handed to %s, most recently %s, and the site may have received them. No file was attached now. Call again only if the person asked for them again or the page shows that it rejected the files. Otherwise tell the person that the site did not confirm them.`, names, site, age)
}

func assertRepeatUploadRefusedMany(t *testing.T, res *tools.ToolResult, files []string, site, age string) {
	t.Helper()
	want := repeatUploadRefusalMany(files, site, age)
	assert.True(t, res.IsError, "repeat upload must refuse with M-150; got: %s", res.ForLLM)
	assert.Equal(t, want, res.ForLLM, "the complete refusal is M-150 for every repeated file")
}

// uploadAttempt runs the tool's lookup and hand-over for this chat with a
// test-controlled act hook, so a row can stop the first attempt at a known
// point before or after the input goes out. It uses the same manager history
// key, file check, onElement, putFiles and dropFiles the tool uses.
func (c *repeatUploadChat) uploadAttempt(
	t *testing.T, b *repeatUploadBrowser, loc Locator, paths []string, drop bool,
	act func(el *foundElement, cancel context.CancelFunc),
) (sent bool, field, unsure string, err error) {
	t.Helper()
	files, refusal := readableFiles(t.Context(), repeatUploadTool, fileAccess{agentHome: b.home, restrict: true}, paths)
	require.Nil(t, refusal, "premise: the test's files are readable: %v", refusal)
	sid := sessionKey(testKey, c.owner)
	tab, tabErr := b.mgr.SessionContext(t.Context(), sid)
	require.NoError(t, tabErr)
	call, cancel := context.WithCancel(tab)
	defer cancel()
	tc := tabCall{mgr: b.mgr, turn: t.Context(), tab: tab, call: call, change: watchPageChange(call)}
	taken := b.mgr.personActsAfter(sid)
	handed := handOvers{mgr: b.mgr, chat: c.owner, tool: repeatUploadTool}
	want := lookForField
	if drop {
		want = lookToAct
	}
	err = onElement(tc, repeatUploadTool, loc, want, drop, func(el *foundElement) error {
		hook := func() {
			if act != nil {
				act(el, cancel)
			}
		}
		if drop {
			err = dropFiles(el, files, handed, taken, hook)
			unsure = "Whether the page took all of the dropped files can't be checked."
		} else {
			field, unsure, err = putFiles(el, repeatUploadTool, files, handed, taken, hook)
		}
		sent = el.sent
		return err
	})
	return sent, field, unsure, err
}

func TestParity_S001_14_StopsSecondHandOver(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	requireUploadHandOver(t, c.field(t, a))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts())
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "the website received the file only once")
}

func TestParity_S001_15_ThirdAttachesFourthIsStopped(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	requireUploadHandOver(t, c.field(t, a))
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	requireUploadHandOver(t, c.field(t, a))
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "one receipt per allowed call; the fourth did not attach")
}

func TestParity_S001_16_ThirdCallAttachesAfterPageRejects(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "reject")
	requireUploadHandOver(t, c.field(t, a))
	require.Equal(t, "File rejected", c.eval(t, "document.querySelector('#status').textContent"))
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	requireUploadHandOver(t, c.field(t, a))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "page rejection permits retry after one refusal")
}

func TestParity_S001_17_RemembersAcrossTurns(t *testing.T) {
	b, c, site, a := repeatUploadSetup(t, "")
	requireUploadHandOver(t, c.field(t, a))
	b.mgr.EndTurn(c.turn)
	c.turn = "next-turn"
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	requireUploadHandOver(t, c.field(t, a))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "new turn: one refusal followed by one hand-over")
}

func TestParity_S001_19_ChangesToFileSiteOrFieldAttach(t *testing.T) {
	for _, change := range []string{"other-path", "new-content", "new-size", "other-port", "other-host", "other-scheme", "other-field"} {
		t.Run(change, func(t *testing.T) {
			b, c, site, a := repeatUploadSetup(t, "")
			stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			require.NoError(t, os.Chtimes(filepath.Join(b.home, a), stamp, stamp))
			requireUploadHandOver(t, c.field(t, a))
			require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts())
			selector := "#photo"
			check := site
			want := []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}
			switch change {
			case "other-path":
				dir := filepath.Join(b.home, "other")
				require.NoError(t, os.Mkdir(dir, 0o700))
				repeatUploadFile(t, dir, "cat.png", "cat")
				a = filepath.Join("other", "cat.png")
				require.NoError(t, os.Chtimes(filepath.Join(b.home, a), stamp, stamp))
			case "new-content":
				repeatUploadFile(t, b.home, "cat.png", "dog")
				changed := stamp.Add(time.Minute)
				require.NoError(t, os.Chtimes(filepath.Join(b.home, a), changed, changed))
			case "new-size":
				repeatUploadFile(t, b.home, "cat.png", "cats")
				require.NoError(t, os.Chtimes(filepath.Join(b.home, a), stamp, stamp))
				want[1].Files = []string{"cat.png 4"}
			case "other-port":
				check = browserpages.StartRepeatUploadSite(t, "")
				require.NotEqual(t, site.URL, check.URL)
				c.open(t, check.URL)
				want = want[:1]
			case "other-host":
				// The same server and port under another host name.
				other := strings.Replace(site.URL, "//127.0.0.1:", "//localhost:", 1)
				require.NotEqual(t, site.URL, other)
				c.open(t, other)
				require.Equal(t, other, c.eval(t, "location.origin"), "premise: the page is under the other host")
			case "other-scheme":
				plain := site.URL
				site.ServeTLS(t)
				require.Equal(t, strings.Replace(plain, "http://", "https://", 1), site.URL, "premise: same host and port")
				tab, err := b.mgr.SessionContext(t.Context(), sessionKey(testKey, c.owner))
				require.NoError(t, err)
				require.NoError(t, runTab(tab, newTabCommand(cdpsecurity.SetIgnoreCertificateErrors,
					cdpsecurity.SetIgnoreCertificateErrorsParams{Ignore: true})))
				c.open(t, site.URL)
				require.Equal(t, site.URL, c.eval(t, "location.origin"), "premise: the page is served over https")
			case "other-field":
				selector = "#other"
				want[1].Field = "other"
			}
			requireUploadHandOver(t, c.call(t, repeatUploadTool, map[string]any{"selector": selector, "path": a}))
			require.Equal(t, want, check.Receipts(), "this was a new hand-over, not a repeat")
		})
	}
}

func TestParity_S001_20_OneRepeatedFileRefusesTheBatch(t *testing.T) {
	b, c, site, a := repeatUploadSetup(t, "")
	repeatUploadFile(t, b.home, "dog.png", "dogs")
	batch := []string{a, "dog.png"}
	requireUploadHandOver(t, c.field(t, a))
	assertRepeatUploadRefused(t, c.field(t, batch), "cat.png", site.URL, repeatUploadFresh)
	assert.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "neither file reached the website on the refused batch")
	requireUploadHandOver(t, c.field(t, batch))
	both := browserpages.UploadReceipt{Field: "photo", Files: []string{"cat.png 3", "dog.png 4"}}
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, both}, site.Receipts(), "the next call hands both files over together")
}

func TestParity_S001_21_FieldThenPickerStopsOnce(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	requireUploadHandOver(t, c.field(t, a))
	args := map[string]any{"role": "button", "name": "Pick photos", "path": a}
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, args), "cat.png", site.URL, repeatUploadFresh)
	assert.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "the first picker attached no file")
	require.Equal(t, "1", c.eval(t, "document.querySelector('#pickerCount').textContent"), "the button was clicked to discover the field")
	requireUploadHandOver(t, c.call(t, repeatUploadTool, args))
	require.Equal(t, "2", c.eval(t, "document.querySelector('#pickerCount').textContent"), "a fresh picker can be opened and answered")
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts())
}

func TestParity_S001_22_ReloadKeepsTheRecord(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	requireUploadHandOver(t, c.field(t, a))
	c.eval(t, "document.body.dataset.beforeReload = 'present'")
	c.open(t, site.URL)
	require.Equal(t, false, c.eval(t, "document.body.hasAttribute('data-before-reload')"), "premise: a new document was loaded")
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "reloading does not allow another receipt")
}

func TestParity_S001_23_StopsSecondDrop(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	args := map[string]any{"text": "Drop here", "path": a, "drop": true}
	requireUploadHandOver(t, c.call(t, repeatUploadTool, args))
	hovered := c.eval(t, "document.querySelector('#hoverCount').textContent")
	require.NotEqual(t, "0", hovered, "premise: the first drop hovered over the drop area")
	drop := browserpages.UploadReceipt{Field: "drop", Files: []string{"cat.png 3"}}
	require.Equal(t, []browserpages.UploadReceipt{drop}, site.Receipts(), "the first drop reached the website")
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, args), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, hovered, c.eval(t, "document.querySelector('#hoverCount').textContent"), "the refused drop sent no drag input to the page")
	require.Equal(t, []browserpages.UploadReceipt{drop}, site.Receipts(), "there was no second drop")
}

func TestParity_S001_24_ButtonWithoutPickerIsRetried(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	args := map[string]any{"role": "button", "name": "Info", "path": a}
	for _, count := range []string{"1", "2"} {
		res := c.call(t, repeatUploadTool, args)
		wantRefusal(t, res, repeatUploadTool, "was clicked, but no file picker opened within 5 seconds. No file was attached. Look at what the click did, then name the file field itself, or use drop: true for a drop area.")
		require.Equal(t, count, c.eval(t, "document.querySelector('#infoCount').textContent"), "each call clicks the button")
	}
	require.Empty(t, site.Receipts(), "no click handed a file over")
}

func TestParity_S001_25_RemembersFilesNotHeldByThePage(t *testing.T) {
	b, c, site, _ := repeatUploadSetup(t, "keep-first")
	repeatUploadFile(t, b.home, "dog.png", "dogs")
	batch := []string{"cat.png", "dog.png"}
	res := c.field(t, batch)
	require.True(t, res.IsError, "premise: first upload returns M-146")
	require.Equal(t, `browser_upload_file: "dog.png" is not in the file field of the page. The field holds "cat.png". The site may already have received what was handed to it.`, res.ForLLM)
	both := browserpages.UploadReceipt{Field: "photo", Files: []string{"cat.png 3", "dog.png 4"}}
	require.Equal(t, []browserpages.UploadReceipt{both}, site.Receipts(), "the website received both before keeping just one")
	res = c.field(t, batch)
	assertRepeatUploadRefusedMany(t, res, []string{"cat.png", "dog.png"}, site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{both}, site.Receipts(), "the field check error must not cause a second hand-over")
	res = c.field(t, batch)
	require.True(t, res.IsError, "the page keeps only the first file again: M-146")
	require.Equal(t, `browser_upload_file: "dog.png" is not in the file field of the page. The field holds "cat.png". The site may already have received what was handed to it.`, res.ForLLM, "the next equal call is handed over, not refused as a repeat")
	require.Equal(t, []browserpages.UploadReceipt{both, both}, site.Receipts(), "the next equal call hands both files over again")
}

func TestParity_S001_26_DifferentChatsDoNotShareUploadHistory(t *testing.T) {
	b, first, site, a := repeatUploadSetup(t, "")
	second := b.chat(t, "chat-two", first.caller)
	third := b.chat(t, "chat-three", "caller-two")
	requireUploadHandOver(t, first.field(t, a))
	for _, chat := range []*repeatUploadChat{second, third} {
		chat.open(t, site.URL)
		requireUploadHandOver(t, chat.field(t, a))
	}
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "all three chats handed the same file to the same field")
}

func TestParity_S001_27_AuditsAllowedThenRefused(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	dir := t.TempDir()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: dir, RetentionDays: 90})
	require.NoError(t, err)
	c.registry.SetAuditLogger(logger)
	requireUploadHandOver(t, c.field(t, a))
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.NoError(t, logger.Close())
	var entries []map[string]any
	for _, row := range parityS045ReadRows(t, dir) {
		if row["event"] == audit.EventBrowserUploadFile {
			entries = append(entries, row)
		}
	}
	require.Len(t, entries, 2, "one upload decision per call")
	require.Equal(t, audit.DecisionAllow, entries[0]["decision"], "audit records the first hand-over as allowed")
	assert.Equal(t, audit.DecisionDeny, entries[1]["decision"], "audit records the repeat as refused")
	details, ok := entries[1]["details"].(map[string]any)
	require.True(t, ok, "refusal audit details: %v", entries[1])
	reason, ok := details["reason"].(string)
	require.True(t, ok, "refusal audit details carry a reason: %v", entries[1])
	require.Equal(t, "handed_over_before", reason, "a repeat refusal records its own exact reason code")
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts())
}

func TestParity_S001_28_IdleChatTabsDoNotForget(t *testing.T) {
	b := newRepeatUploadBrowser(t, true)
	c := b.chat(t, "chat-one", "caller-one")
	site := browserpages.StartRepeatUploadSite(t, "")
	repeatUploadFile(t, b.home, "cat.png", "cat")
	const a = "cat.png"
	c.open(t, site.URL)
	requireUploadHandOver(t, c.field(t, a))
	pid := b.coord.PID()
	require.Positive(t, pid, "premise: Chrome is running")
	b.mgr.EndTurn(c.turn)
	idleFor := DefaultIdleTTL + time.Minute
	b.elapsed.Store(int64(idleFor))
	b.mgr.ReapIdleSessions()
	tabs := c.call(t, "browser_list_tabs", map[string]any{})
	require.False(t, tabs.IsError, tabs.ForLLM)
	require.Empty(t, decodeJSON(t, tabs.ForLLM)["tabs"], "premise: the chat's idle tabs closed")
	c.turn = "next-turn"
	c.open(t, site.URL)
	require.Equal(t, pid, b.coord.PID(), "premise: the same Chrome is still running")
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, fmt.Sprintf("%d minutes ago", int(idleFor/time.Minute)))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts())
}

func TestParity_S001_29_NewChromeForgetsAfterCloseOrCrash(t *testing.T) {
	for _, crash := range []bool{false, true} {
		label := "close"
		if crash {
			label = "crash"
		}
		t.Run(label, func(t *testing.T) {
			b := newRepeatUploadBrowser(t, crash)
			c := b.chat(t, "chat-one", "caller-one")
			site := browserpages.StartRepeatUploadSite(t, "")
			repeatUploadFile(t, b.home, "cat.png", "cat")
			const a = "cat.png"
			c.open(t, site.URL)
			requireUploadHandOver(t, c.field(t, a))
			tab, err := b.mgr.SessionContext(t.Context(), sessionKey(testKey, c.owner))
			require.NoError(t, err)
			chrome := chromedp.FromContext(tab).Browser
			require.NotNil(t, chrome)
			b.mgr.EndTurn(c.turn)
			if crash {
				pid := b.coord.PID()
				require.Positive(t, pid, "kill only the Chrome started by this fixture")
				proc, findErr := os.FindProcess(pid)
				require.NoError(t, findErr)
				require.NoError(t, proc.Kill())
				require.Eventually(t, func() bool {
					_, ready := b.coord.RootContext()
					return ready && b.coord.PID() > 0 && b.coord.PID() != pid
				}, 30*time.Second, 50*time.Millisecond, "the coordinator recovered with a new Chrome")
			} else {
				b.mgr.Shutdown()
			}
			select {
			case <-chrome.LostConnection:
			case <-time.After(10 * time.Second):
				t.Fatal("premise: the original Chrome did not close")
			}
			c.turn = "next-turn"
			c.open(t, site.URL)
			requireUploadHandOver(t, c.field(t, a))
			require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "the same manager and chat must allow upload in a new Chrome")
		})
	}
}

func TestParity_S001_30_ExtraTabUsesTheSameChatHistory(t *testing.T) {
	b := newRepeatUploadBrowser(t, false)
	site := browserpages.StartRepeatUploadSite(t, "")
	const a = "cat.png"
	repeatUploadFile(t, b.home, a, "cat")
	sid := b.mgr.OperatorSessionID()
	_, err := b.mgr.SessionContext(t.Context(), sid)
	require.NoError(t, err, "start the person's shared tabs")
	c := b.chat(t, "chat-one", "caller-one")
	c.open(t, site.URL)
	requireUploadHandOver(t, c.field(t, a))
	c.eval(t, "document.body.dataset.original = 'yes'")
	tabs, _, err := b.mgr.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, tabs, 1, "the chat uploaded in the person's shared tab")
	_, err = b.mgr.SwitchTabContext(t.Context(), sid, tabs[0].ID)
	require.NoError(t, err, "the person selected the original tab")
	open := c.call(t, "browser_open_tab", map[string]any{"url": site.URL})
	require.False(t, open.IsError, "premise: extra tab opened: %s", open.ForLLM)
	opened, ok := decodeJSON(t, open.ForLLM)["tab_id"].(string)
	require.True(t, ok, "opening the tab returns its ID")
	require.NotEmpty(t, opened)
	require.NotEqual(t, tabs[0].ID, opened, "the new tab has a different ID")
	require.Equal(t, false, c.eval(t, "document.body.hasAttribute('data-original')"), "premise: the call now addresses a different tab")
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "changing tabs does not change the chat history")
}

// S-001.30 and FR-001 ("across turns and tabs"): a chat that uploaded in its
// own tab and later works in the person's shared tab is still the same chat.
// Not named TestParity_: it adds no scenario to the count of the spec.
func TestRepeatUpload_OwnTabThenSharedTabIsOneHistory(t *testing.T) {
	b := newRepeatUploadBrowser(t, true)
	c := b.chat(t, "chat-one", "caller-one")
	site := browserpages.StartRepeatUploadSite(t, "")
	const a = "cat.png"
	repeatUploadFile(t, b.home, a, "cat")
	own, shared := sessionKey(testKey, c.owner), b.mgr.OperatorSessionID()
	tabsOf := func(sid string) int {
		t.Helper()
		_, tabs, _, err := b.mgr.ListTabsState(sid)
		require.NoError(t, err)
		return len(tabs)
	}
	c.open(t, site.URL)
	require.Equal(t, 1, tabsOf(own), "premise: the chat works in a tab of its own")
	require.Zero(t, tabsOf(shared), "premise: there is no shared tab yet")
	requireUploadHandOver(t, c.field(t, a))
	b.mgr.EndTurn(c.turn)
	idleFor := DefaultIdleTTL + time.Minute
	b.elapsed.Store(int64(idleFor))
	b.mgr.ReapIdleSessions()
	require.Zero(t, tabsOf(own), "premise: the chat's own tab closed")
	_, err := b.mgr.SessionContext(t.Context(), shared)
	require.NoError(t, err, "the person opens a shared tab")
	c.turn = "next-turn"
	c.open(t, site.URL)
	require.Zero(t, tabsOf(own), "premise: the chat has no tab of its own")
	require.Equal(t, 1, tabsOf(shared), "premise: the chat works in the shared tab")
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, fmt.Sprintf("%d minutes ago", int(idleFor/time.Minute)))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "the website received the file only once")
}

func TestParity_S001_31_FormatsElapsedMinutes(t *testing.T) {
	cases := []struct {
		age  time.Duration
		text string
	}{
		{30 * time.Second, "less than a minute ago"},
		{time.Minute, "1 minute ago"},
		{12 * time.Minute, "12 minutes ago"},
		{61 * time.Minute, "61 minutes ago"},
	}
	for _, tc := range cases {
		t.Run(tc.age.String(), func(t *testing.T) {
			b, c, site, a := repeatUploadSetup(t, "")
			requireUploadHandOver(t, c.field(t, a))
			b.elapsed.Store(int64(tc.age))
			assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, tc.text)
			require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts())
		})
	}
}

func TestParity_S001_33_TwoChatsOnOneSharedTabKeepSeparateHistory(t *testing.T) {
	b := newRepeatUploadBrowser(t, false)
	site := browserpages.StartRepeatUploadSite(t, "")
	const a = "cat.png"
	repeatUploadFile(t, b.home, a, "cat")
	sid := b.mgr.OperatorSessionID()
	_, err := b.mgr.SessionContext(t.Context(), sid)
	require.NoError(t, err, "start the person's shared tab")
	first := b.chat(t, "chat-one", "caller-one")
	second := b.chat(t, "chat-two", "caller-one")
	first.open(t, site.URL)
	first.eval(t, "document.body.dataset.shared = 'yes'")
	require.Equal(t, "yes", second.eval(t, "document.body.dataset.shared"), "premise: both chats act on the same shared tab")
	tabs, _, err := b.mgr.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, tabs, 1, "premise: the person has one shared tab")
	for _, chat := range []*repeatUploadChat{first, second} {
		_, own, _, listErr := b.mgr.ListTabsState(sessionKey(testKey, chat.owner))
		require.NoError(t, listErr)
		require.Empty(t, own, "premise: %s has no tab of its own", chat.id)
	}
	requireUploadHandOver(t, first.field(t, a))
	requireUploadHandOver(t, second.field(t, a))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "both first uploads reached the website")
	assertRepeatUploadRefused(t, first.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "the first chat's repeat was stopped")
	assertRepeatUploadRefused(t, second.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt, repeatCatReceipt}, site.Receipts(), "the second chat's repeat was stopped on its own; the site has exactly two receipts")
}

// S-001.34: two files handed to the same field at different times. The
// refusal names both repeats in the order of the call and says the age of
// the most recent of their hand-overs, whichever side of the list the older
// file stands in.
func TestParity_S001_34_NamesEveryRepeatWithTheMostRecentAge(t *testing.T) {
	t.Run("older file first", func(t *testing.T) {
		b, c, site, _ := repeatUploadSetup(t, "")
		repeatUploadFile(t, b.home, "dog.png", "dogs")
		requireUploadHandOver(t, c.field(t, "cat.png"))
		b.elapsed.Store(int64(9 * time.Minute))
		requireUploadHandOver(t, c.field(t, "dog.png"))
		b.elapsed.Store(int64(12 * time.Minute))
		res := c.field(t, []string{"cat.png", "dog.png"})
		assertRepeatUploadRefusedMany(t, res, []string{"cat.png", "dog.png"}, site.URL, "3 minutes ago")
		require.Len(t, site.Receipts(), 2, "the refused batch attached nothing")
	})
	t.Run("older file last", func(t *testing.T) {
		b, c, site, _ := repeatUploadSetup(t, "")
		repeatUploadFile(t, b.home, "dog.png", "dogs")
		requireUploadHandOver(t, c.field(t, "cat.png"))
		b.elapsed.Store(int64(9 * time.Minute))
		requireUploadHandOver(t, c.field(t, "dog.png"))
		b.elapsed.Store(int64(12 * time.Minute))
		res := c.field(t, []string{"dog.png", "cat.png"})
		assertRepeatUploadRefusedMany(t, res, []string{"dog.png", "cat.png"}, site.URL, "3 minutes ago")
		require.Len(t, site.Receipts(), 2, "the refused batch attached nothing")
	})
	// Of three files only the first and the last are repeats: they are named,
	// in the order of the call, and the new file is not. The refusal forgets
	// the two repeats, so the next equal call attaches all three files.
	t.Run("only the first and last of three are repeats", func(t *testing.T) {
		b, c, site, _ := repeatUploadSetup(t, "")
		repeatUploadFile(t, b.home, "dog.png", "dogs")
		repeatUploadFile(t, b.home, "bird.png", "birds")
		requireUploadHandOver(t, c.field(t, "dog.png"))
		b.elapsed.Store(int64(3 * time.Minute))
		requireUploadHandOver(t, c.field(t, "cat.png"))
		b.elapsed.Store(int64(5 * time.Minute))
		batch := []string{"dog.png", "bird.png", "cat.png"}
		res := c.field(t, batch)
		assertRepeatUploadRefusedMany(t, res, []string{"dog.png", "cat.png"}, site.URL, "2 minutes ago")
		require.Len(t, site.Receipts(), 2, "the refused batch attached nothing")
		requireUploadHandOver(t, c.field(t, batch))
		want := []browserpages.UploadReceipt{
			{Field: "photo", Files: []string{"dog.png 4"}},
			{Field: "photo", Files: []string{"cat.png 3"}},
			{Field: "photo", Files: []string{"dog.png 4", "bird.png 5", "cat.png 3"}},
		}
		require.Equal(t, want, site.Receipts(), "the next equal call attaches all three files")
	})
	// All three files are repeats, handed at three different times, and the
	// call's list order matches neither their time order nor the alphabet:
	// the names follow the list, in M-150's three-or-more form, and the age
	// is the most recent of the three hand-overs.
	t.Run("all three of three are repeats", func(t *testing.T) {
		b, c, site, _ := repeatUploadSetup(t, "")
		repeatUploadFile(t, b.home, "dog.png", "dogs")
		repeatUploadFile(t, b.home, "bird.png", "birds")
		requireUploadHandOver(t, c.field(t, "dog.png"))
		b.elapsed.Store(int64(2 * time.Minute))
		requireUploadHandOver(t, c.field(t, "bird.png"))
		b.elapsed.Store(int64(8 * time.Minute))
		requireUploadHandOver(t, c.field(t, "cat.png"))
		b.elapsed.Store(int64(13 * time.Minute))
		res := c.field(t, []string{"bird.png", "dog.png", "cat.png"})
		assertRepeatUploadRefusedMany(t, res, []string{"bird.png", "dog.png", "cat.png"}, site.URL, "5 minutes ago")
		require.Len(t, site.Receipts(), 3, "the refused batch attached nothing")
	})
}

// Two unlabelled fields share the name "attachment". A file sent to one is
// not a repeat for the other, and each field refuses its own repeat.
func TestRepeatUpload_SameNameFieldsKeepSeparateHistory(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	front := map[string]any{"selector": "#front", "path": a}
	back := map[string]any{"selector": "#back", "path": a}
	requireUploadHandOver(t, c.call(t, repeatUploadTool, front))
	requireUploadHandOver(t, c.call(t, repeatUploadTool, back))
	frontReceipt := browserpages.UploadReceipt{Field: "front", Files: []string{"cat.png 3"}}
	backReceipt := browserpages.UploadReceipt{Field: "back", Files: []string{"cat.png 3"}}
	require.Equal(t, []browserpages.UploadReceipt{frontReceipt, backReceipt}, site.Receipts(), "the first upload to each field arrived")
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, front), "cat.png", site.URL, repeatUploadFresh)
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, back), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{frontReceipt, backReceipt}, site.Receipts(), "neither repeat attached")
}

// A button opens the picker of one of the same-name fields: the repeat is
// refused as that field's repeat, and nothing attaches.
func TestRepeatUpload_PickerForSameNameFieldMatchesItsField(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	requireUploadHandOver(t, c.call(t, repeatUploadTool, map[string]any{"selector": "#front", "path": a}))
	frontReceipt := browserpages.UploadReceipt{Field: "front", Files: []string{"cat.png 3"}}
	require.Equal(t, []browserpages.UploadReceipt{frontReceipt}, site.Receipts())
	picker := map[string]any{"selector": "#pickFront", "path": a}
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, picker), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, "1", c.eval(t, "document.querySelector('#frontPickerCount').textContent"), "the button was clicked to discover the field")
	require.Equal(t, []browserpages.UploadReceipt{frontReceipt}, site.Receipts(), "the picker attached no file")
}

// A uniquely named field whose ID changes across a reload is still the same
// field: the repeat is refused.
func TestRepeatUpload_ChangedFieldIDStillMatches(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	field := map[string]any{"selector": `input[name="resume"]`, "path": a}
	require.Equal(t, "resume-1", c.eval(t, `document.querySelector('input[name="resume"]').id`), "premise: the first page load names the field resume-1")
	requireUploadHandOver(t, c.call(t, repeatUploadTool, field))
	first := browserpages.UploadReceipt{Field: "resume-1", Files: []string{"cat.png 3"}}
	require.Equal(t, []browserpages.UploadReceipt{first}, site.Receipts())
	c.open(t, site.URL)
	require.Equal(t, "resume-2", c.eval(t, `document.querySelector('input[name="resume"]').id`), "premise: a reload gives the field a new id")
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, field), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{first}, site.Receipts(), "the reload did not allow another receipt")
}

// A field removed before Chrome attaches the files is a definite refusal:
// the next try attaches, with no repeat refusal.
func TestRepeatUpload_MissingInputIsNotAHandOver(t *testing.T) {
	b, c, site, a := repeatUploadSetup(t, "")
	sent, _, _, err := c.uploadAttempt(t, b, Locator{Selector: "#photo"}, []string{a}, false, func(el *foundElement, _ context.CancelFunc) {
		require.NoError(t, el.call("function() { this.remove(); }", nil))
		_, releaseErr := ask(el.ctx, runtime.ReleaseObject, runtime.ReleaseObjectParams{ObjectID: el.id})
		require.NoError(t, releaseErr)
	})
	require.True(t, sent, "the files went out to the browser")
	require.Error(t, err, "the browser refused the request for the removed field")
	require.Empty(t, site.Receipts(), "the removed field attached nothing")
	c.open(t, site.URL)
	requireUploadHandOver(t, c.field(t, a))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "the next try attached with no repeat refusal")
}

// A call cancelled before the files are sent is a definite refusal: the next
// try attaches. The same holds when the drop is cancelled before the drop
// event goes out.
func TestRepeatUpload_CancelledBeforeSendIsNotAHandOver(t *testing.T) {
	t.Run("field", func(t *testing.T) {
		b, c, site, a := repeatUploadSetup(t, "")
		calls := 0
		sent, _, _, err := c.uploadAttempt(t, b, Locator{Selector: "#photo"}, []string{a}, false, func(_ *foundElement, cancel context.CancelFunc) {
			calls++
			cancel()
		})
		require.Equal(t, 1, calls, "the call reached the step right before the field receives the files")
		require.False(t, sent, "no file was sent")
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, site.Receipts())
		requireUploadHandOver(t, c.field(t, a))
		require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "the next try attached with no repeat refusal")
	})
	t.Run("drop-before-the-drop", func(t *testing.T) {
		b, c, site, a := repeatUploadSetup(t, "")
		calls := 0
		sent, _, _, err := c.uploadAttempt(t, b, Locator{Text: "Drop here"}, []string{a}, true, func(_ *foundElement, cancel context.CancelFunc) {
			calls++
			if calls == 3 {
				cancel()
			}
		})
		require.Equal(t, 3, calls, "the call reached dragenter, dragover and the step right before drop")
		require.False(t, sent, "no drop event was sent")
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, site.Receipts(), "nothing was dropped")
		require.Equal(t, "2", c.eval(t, "document.querySelector('#hoverCount').textContent"), "premise: only dragenter and dragover reached the page")
		args := map[string]any{"text": "Drop here", "path": a, "drop": true}
		requireUploadHandOver(t, c.call(t, repeatUploadTool, args))
		require.Equal(t, []browserpages.UploadReceipt{{Field: "drop", Files: []string{"cat.png 3"}}}, site.Receipts(), "the next try dropped once with no repeat refusal")
	})
}

// Chrome received the file, then the command reply was lost. The site may
// have the file, so the next equal try is refused and the page receives it
// only once.
func TestRepeatUpload_LostReplyAfterHandOverIsStillARefusal(t *testing.T) {
	b, c, site, a := repeatUploadSetup(t, "hold")
	sent, _, _, err := c.uploadAttempt(t, b, Locator{Selector: "#photo"}, []string{a}, false, func(_ *foundElement, cancel context.CancelFunc) {
		go func() {
			deadline := time.Now().Add(10 * time.Second)
			for len(site.Receipts()) == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
	})
	require.True(t, sent, "the file went out before the reply was lost")
	require.Error(t, err, "the command reply was lost")
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "Chrome handed the file to the page once")
	site.Release()
	require.Eventually(t, func() bool {
		res := c.call(t, "browser_evaluate", map[string]any{"js": "1 + 1"})
		return !res.IsError
	}, 10*time.Second, 100*time.Millisecond, "premise: the page answers again after the held send was released")
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "the retry was refused and the page received the file only once")
}

// The same site on another path is still the same site.
func TestRepeatUpload_SameSiteOtherPathStillRefuses(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	requireUploadHandOver(t, c.field(t, a))
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts())
	c.open(t, site.URL+"/elsewhere")
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{repeatCatReceipt}, site.Receipts(), "another path of the same site did not allow another receipt")
}

// A call without a chat has no history key: it is neither checked nor
// remembered.
func TestRepeatUpload_ZeroChatIsNotCheckedOrRemembered(t *testing.T) {
	mgr := &BrowserManager{}
	el := &foundElement{
		page: &pageFrame{address: "https://example.com/some/path"},
		loc:  Locator{Selector: "#photo"},
	}
	files := []uploadFile{{given: "cat.png", resolved: "/tmp/cat.png", size: 3, changed: time.Unix(1, 0)}}
	handed := handOvers{mgr: mgr, chat: TabOwner{}, tool: repeatUploadTool}
	keys, site := handed.keys(el, "photo", files)
	require.Nil(t, keys, "a call without a chat has no history key")
	require.Empty(t, site)
	require.Nil(t, handed.refusal(el, "photo", files), "a call without a chat is never refused as a repeat")
	handed.record(el, "photo", files)
	require.Empty(t, mgr.uploads.handed, "a call without a chat is not remembered")
	require.Nil(t, handed.refusal(el, "photo", files))
}

// Two unnamed fields are told apart by their locator, so each keeps its own
// history.
func TestRepeatUpload_UnnamedFieldsUseTheirLocator(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	one := map[string]any{"selector": `input[data-unnamed="one"]`, "path": a}
	two := map[string]any{"selector": `input[data-unnamed="two"]`, "path": a}
	requireUploadHandOver(t, c.call(t, repeatUploadTool, one))
	requireUploadHandOver(t, c.call(t, repeatUploadTool, two))
	want := []browserpages.UploadReceipt{
		{Field: "one", Files: []string{"cat.png 3"}},
		{Field: "two", Files: []string{"cat.png 3"}},
	}
	require.Equal(t, want, site.Receipts(), "each unnamed field took its own first upload")
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, one), "cat.png", site.URL, repeatUploadFresh)
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, two), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, want, site.Receipts(), "repeat uploads to either unnamed field attached nothing")
}

// A field inside an embedded page is on the site in the address bar, not on
// the frame's own address.
func TestRepeatUpload_EmbeddedFieldUsesTopSite(t *testing.T) {
	_, c, site, a := repeatUploadSetup(t, "")
	c.open(t, site.URL+"/embedded")
	requireUploadHandOver(t, c.call(t, repeatUploadTool, map[string]any{"selector": "#top-photo", "path": a}))
	top := browserpages.UploadReceipt{Field: "top-photo", Files: []string{"cat.png 3"}}
	require.Equal(t, []browserpages.UploadReceipt{top}, site.Receipts(), "the first upload to the top page arrived")
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, map[string]any{"selector": "#frame-photo", "path": a}), "cat.png", site.URL, repeatUploadFresh)
	require.Equal(t, []browserpages.UploadReceipt{top}, site.Receipts(), "the repeat into the embedded page attached nothing")
}
