package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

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
	mgr, err := NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1"}))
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
	for _, change := range []string{"other-path", "new-content", "new-size", "other-port", "other-field"} {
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
	args := map[string]any{"role": "button", "name": "Choose files", "path": a}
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
	drop := browserpages.UploadReceipt{Field: "drop", Files: []string{"cat.png 3"}}
	require.Equal(t, []browserpages.UploadReceipt{drop}, site.Receipts(), "the first drop reached the website")
	assertRepeatUploadRefused(t, c.call(t, repeatUploadTool, args), "cat.png", site.URL, repeatUploadFresh)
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
	assert.True(t, res.IsError, "repeat must refuse before sending")
	assert.Contains(t, []string{repeatUploadRefusal("cat.png", site.URL, repeatUploadFresh), repeatUploadRefusal("dog.png", site.URL, repeatUploadFresh)}, res.ForLLM, "M-150 must name one repeated file; the ordering is unspecified")
	require.Equal(t, []browserpages.UploadReceipt{both}, site.Receipts(), "the field check error must not cause a second hand-over")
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
	require.True(t, ok && reason != "", "refusal has a reason of its own")
	require.NotEqual(t, "attach_failed", reason, "a repeat refusal is not a failed attachment")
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
	b.elapsed.Store(int64(6 * time.Minute))
	b.mgr.ReapIdleSessions()
	tabs := c.call(t, "browser_list_tabs", map[string]any{})
	require.False(t, tabs.IsError, tabs.ForLLM)
	require.Empty(t, decodeJSON(t, tabs.ForLLM)["tabs"], "premise: the chat's idle tabs closed")
	c.turn = "next-turn"
	c.open(t, site.URL)
	require.Equal(t, pid, b.coord.PID(), "premise: the same Chrome is still running")
	assertRepeatUploadRefused(t, c.field(t, a), "cat.png", site.URL, "6 minutes ago")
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
