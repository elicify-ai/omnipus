package browser

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	openedTabPassword = "opened-tab-pw-4Tq8"
	notTheRealWebsite = "comes from your own network rule, not from the real website."
)

// newTabsTest is a website with a sign-in page, a login for it, and a page that
// opens new tabs.
type newTabsTest struct {
	pages       *a16Pages
	registry    *tools.ToolRegistry
	audit       *auditHarness
	start, form string // addresses
}

const openedTabForm = `<!doctype html><input id="user"><input id="pw" type="password">`

func startNewTabsTest(t *testing.T) *newTabsTest {
	t.Helper()
	pages, store := a16PageServer(t), j6UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginUsable, true)
	site, err := credentials.WebsiteOf(pages.url)
	require.NoError(t, err)
	j6CommitSiteLogin(t, store, "opened-tabs", "agent-a", site, "Main account", openedTabPassword)
	return &newTabsTest{
		pages: pages, registry: registry, audit: auditCap,
		start: pages.serveAt(t, "/opener", openerPage(pages.url+"/signinform")), form: pages.serveAt(t, "/signinform", openedTabForm),
	}
}

// openerPage opens a tab with a form it writes itself, or the form at address.
func openerPage(address string) string {
	return fmt.Sprintf(`<!doctype html><button id="written">Write</button><button id="loaded">Open</button><script>
var opened;
function write() { opened = window.open('about:blank'); opened.document.open(); opened.document.write(%[1]q); opened.document.close(); }
function load() { opened = window.open(%[2]q); }
function writeAndLeave() { write(); location.replace('about:blank'); }
function chainAndLeave() {
  var between = window.open('about:blank');
  setTimeout(() => {
    var last = between.open('about:blank');
    last.document.open(); last.document.write(%[1]q); last.document.close();
    between.close();
    location.replace('about:blank');
  }, 1500);
}
document.getElementById('written').onclick = write;
document.getElementById('loaded').onclick = load;
</script>`, openedTabForm, address)
}

func (o *newTabsTest) do(t *testing.T, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	res := j5ExecAsAgent(t, o.registry, "agent-a", name, parityArgs(t, args))
	require.NotNil(t, res)
	return res
}

func (o *newTabsTest) must(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	res := o.do(t, name, args)
	require.False(t, res.IsError, "%s: %s", name, res.ForLLM)
	return res.ForLLM
}

func (o *newTabsTest) listedID(t *testing.T, index int) string {
	t.Helper()
	return testListedTabIDAt(t, decodeJSON(t, o.must(t, "browser_list_tabs", nil)), "tabs", index)
}

func (o *newTabsTest) js(t *testing.T, js string) string {
	t.Helper()
	text, _ := decodeJSON(t, o.must(t, "browser_evaluate", map[string]any{"js": js}))["result"].(string)
	return text
}

// openMadeUp shows the opener page as the answer of a network rule.
func (o *newTabsTest) openMadeUp(t *testing.T) {
	t.Helper()
	o.must(t, "browser_navigate", map[string]any{"url": o.start, "answers": []any{
		map[string]any{"address": o.start, "type": "text/html", "body": openerPage(o.form)},
	}})
}

// waitForTab waits until the tab that the page opened is one of the agent's.
func (o *newTabsTest) waitForTab(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		all, _ := decodeJSON(t, o.must(t, "browser_list_tabs", nil))["tabs"].([]any)
		return len(all) == 2
	}, 15*time.Second, 100*time.Millisecond, "the new tab is adopted")
	o.must(t, "browser_wait", map[string]any{"selector": "#pw"})
}

// typesPassword types the saved login into the open tab and says whether the
// field got it.
func (o *newTabsTest) typesPassword(t *testing.T) (typed bool, text string) {
	t.Helper()
	before := j5CountEvents(t, o.audit, audit.EventBrowserPasswordFilled)
	res := o.do(t, "browser_type", map[string]any{"selector": "#pw", "saved_login": "password"})
	filled := o.js(t, "document.querySelector('#pw').value === '' ? 'empty' : 'filled'") == "filled"
	require.Equal(t, filled, j5CountEvents(t, o.audit, audit.EventBrowserPasswordFilled) == before+1)
	require.Equal(t, filled, !res.IsError, res.ForLLM)
	return filled, res.ForLLM
}

// A new tab keeps the mark of an imitated page, however the tab became ours.
func TestSavedLogin_NewTabOfAnImitatedPage(t *testing.T) {
	for name, open := range map[string]func(*testing.T, *newTabsTest){
		"written, by a click":          func(t *testing.T, o *newTabsTest) { o.must(t, "browser_click", map[string]any{"selector": "#written"}) },
		"real page, by a click":        func(t *testing.T, o *newTabsTest) { o.must(t, "browser_click", map[string]any{"selector": "#loaded"}) },
		"written, by the page alone":   func(t *testing.T, o *newTabsTest) { o.js(t, "setTimeout(write, 700); 'x'") },
		"real page, by the page alone": func(t *testing.T, o *newTabsTest) { o.js(t, "setTimeout(load, 700); 'x'") },
	} {
		t.Run(name, func(t *testing.T) {
			o := startNewTabsTest(t)
			o.openMadeUp(t)
			open(t, o)
			o.waitForTab(t)

			// Both pages are still connected.
			o.must(t, "browser_type", map[string]any{"selector": "#user", "text": "seen"})
			o.must(t, "browser_switch_tab", map[string]any{"tab_id": o.listedID(t, 0)})
			require.Equal(t, "seen", o.js(t, "opened.document.querySelector('#user').value"))
			o.must(t, "browser_switch_tab", map[string]any{"tab_id": o.listedID(t, 1)})

			typed, text := o.typesPassword(t)
			require.False(t, typed, text)
			require.Contains(t, text, notTheRealWebsite)

			// Another page in the new tab, with the first page still there.
			o.must(t, "browser_navigate", map[string]any{"url": o.form})
			typed, text = o.typesPassword(t)
			require.False(t, typed, text)
			require.Contains(t, text, notTheRealWebsite)

			// Now both are real.
			o.must(t, "browser_switch_tab", map[string]any{"tab_id": o.listedID(t, 0)})
			o.must(t, "browser_navigate", map[string]any{"url": o.start, "answers": []any{}})
			o.must(t, "browser_switch_tab", map[string]any{"tab_id": o.listedID(t, 1)})
			typed, _ = o.typesPassword(t)
			require.False(t, typed, "this page was open while the first one was made up")
			o.must(t, "browser_navigate", map[string]any{"url": o.form})
			typed, text = o.typesPassword(t)
			require.True(t, typed, text)
		})
	}
}

// The page that opened the tab doesn't wait until the tab is ours.
func TestSavedLogin_NewTabOfAnImitatedPageThatIsGone(t *testing.T) {
	for _, does := range []string{"writeAndLeave()", "chainAndLeave()"} {
		t.Run(does, func(t *testing.T) {
			o := startNewTabsTest(t)
			o.openMadeUp(t)
			o.js(t, "setTimeout(() => "+does+", 700); 'x'")
			o.switchToForm(t)
			typed, text := o.typesPassword(t)
			require.False(t, typed, text)
			require.Contains(t, text, notTheRealWebsite)

			o.must(t, "browser_navigate", map[string]any{"url": o.form})
			typed, text = o.typesPassword(t)
			require.True(t, typed, text)
		})
	}
}

// switchToForm waits until one of the tabs shows the form, and goes there.
func (o *newTabsTest) switchToForm(t *testing.T) {
	t.Helper()
	var list string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		list = o.must(t, "browser_list_tabs", nil)
		listed := decodeJSON(t, list)
		all, _ := listed["tabs"].([]any)
		for i := range all {
			o.do(t, "browser_switch_tab", map[string]any{"tab_id": testListedTabIDAt(t, listed, "tabs", i)}) // it can be gone by now
			res := o.do(t, "browser_evaluate", map[string]any{"js": "document.querySelector('#pw') ? 'the form' : ''"})
			if !res.IsError && strings.Contains(res.ForLLM, "the form") {
				return
			}
		}
	}
	t.Fatalf("no tab shows the form: %s", list)
}

func TestSavedLogin_NewTabOfARealPage(t *testing.T) {
	o := startNewTabsTest(t)
	o.must(t, "browser_navigate", map[string]any{"url": o.start})
	o.must(t, "browser_click", map[string]any{"selector": "#loaded"})
	o.waitForTab(t)
	typed, text := o.typesPassword(t)
	require.True(t, typed, text)

	// The page that opened it gets made-up content later.
	o.must(t, "browser_navigate", map[string]any{"url": o.form})
	o.must(t, "browser_switch_tab", map[string]any{"tab_id": o.listedID(t, 0)})
	o.openMadeUp(t)
	o.must(t, "browser_switch_tab", map[string]any{"tab_id": o.listedID(t, 1)})
	typed, text = o.typesPassword(t)
	require.False(t, typed, text)
}

// blobOpener is a page that makes another page itself and shows it: here, in a new
// tab, or in its own place at the same address. No request goes out for that page.
func blobOpener() string {
	toBlob := fmt.Sprintf(`location.replace(URL.createObjectURL(new Blob([%q], {type: 'text/html'})))`, openedTabForm)
	newTab := fmt.Sprintf(`<!doctype html><script>setTimeout(() => %s, 3000)</script>`, toBlob)
	return fmt.Sprintf(`<!doctype html><script>
function here() { %s; }
function inNewTab() {
  var tab = window.open('about:blank');
  tab.document.open(); tab.document.write(%s); tab.document.close();
  location.replace('about:blank');
}
function rewritten() { location.href = 'javascript:' + encodeURIComponent(JSON.stringify(%q)); }
</script>`, toBlob, strings.ReplaceAll(strconv.Quote(newTab), "</", `<\/`), openedTabForm)
}

// A page that an imitated page makes itself keeps the mark.
func TestSavedLogin_PageMadeByAnImitatedPage(t *testing.T) {
	for does, scheme := range map[string]string{"here()": "blob:", "inNewTab()": "blob:", "rewritten()": "http:"} {
		t.Run(does, func(t *testing.T) {
			o := startNewTabsTest(t)
			o.must(t, "browser_navigate", map[string]any{"url": o.start, "answers": []any{
				map[string]any{"address": o.start, "type": "text/html", "body": blobOpener()},
			}})
			o.js(t, "setTimeout(() => "+does+", 700); 'x'")
			o.switchToForm(t)
			require.Equal(t, scheme+" true", o.js(t, fmt.Sprintf("location.protocol + ' ' + %q.startsWith(location.origin + '/')", o.start)),
				"the page has the address of the website")
			typed, text := o.typesPassword(t)
			require.False(t, typed, text)
			require.Contains(t, text, notTheRealWebsite)

			o.must(t, "browser_navigate", map[string]any{"url": o.form})
			typed, text = o.typesPassword(t)
			require.True(t, typed, text)
		})
	}
}

// A real page may use such addresses for its pictures and downloads.
func TestSavedLogin_RealPageWithABlobPictureAndDownload(t *testing.T) {
	o := startNewTabsTest(t)
	address := o.pages.serveAt(t, "/withblobs", openedTabForm+`<img id="pic"><script>
document.getElementById('pic').src = URL.createObjectURL(new Blob(
  ['<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"></svg>'], {type: 'image/svg+xml'}));
var a = document.createElement('a');
a.href = URL.createObjectURL(new Blob(['a list'])); a.download = 'list.txt';
document.body.append(a); a.click();
</script>`)
	o.must(t, "browser_navigate", map[string]any{"url": address})
	require.Eventually(t, func() bool {
		return o.js(t, "String(document.getElementById('pic').naturalWidth)") == "9"
	}, 10*time.Second, 100*time.Millisecond, "the picture is shown")
	typed, text := o.typesPassword(t)
	require.True(t, typed, text)
}
