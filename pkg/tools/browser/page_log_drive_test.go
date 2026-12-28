package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// driveTest is a page whose requests the server counts.
type driveTest struct {
	*parityWheel
	url string

	mu   sync.Mutex
	seen map[string]int
	// slow lets the answer to /slow go.
	slow chan struct{}
}

func newDriveTest(t *testing.T, body string) *driveTest {
	t.Helper()
	d := &driveTest{parityWheel: newParityWheel(t), seen: map[string]int{}, slow: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.seen[r.URL.Path]++
		d.mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/page"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><link rel="icon" href="data:,">`+strings.ReplaceAll(body, "OTHER", "http://localhost:"+r.Host[strings.LastIndex(r.Host, ":")+1:]))
		case r.URL.Path == "/frame":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><script>
console.error('frame before');
setTimeout(() => { console.error('frame of the person'); fetch('/framedone'); }, 2500);
</script>`)
		case r.URL.Path == "/slow":
			<-d.slow
			http.Redirect(w, r, "/slowtarget", http.StatusFound)
		case r.URL.Path == "/quick":
			http.Redirect(w, r, "/quicktarget", http.StatusFound)
		default:
			fmt.Fprintf(w, "answer to %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	d.url = server.URL
	return d
}

func (d *driveTest) agent(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	res := d.exec(t, d.regAgent, parityTurnAgent, name, args)
	require.NotNil(t, res)
	require.False(t, res.IsError, "%s: %s", name, res.ForLLM)
	return res.ForLLM
}

func (d *driveTest) waitFor(t *testing.T, path string) {
	t.Helper()
	require.Eventually(t, func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.seen[path] > 0
	}, 15*time.Second, 20*time.Millisecond, path)
	time.Sleep(300 * time.Millisecond) // Chrome tells us about it
}

// drives is a person who holds the wheel until the page has asked for path.
func (d *driveTest) drives(t *testing.T, path string) {
	t.Helper()
	live := d.mgr.Live()
	_, err := live.Attach(testSessionID, "person", func(string) {}, func(bool) {}, func([]Tab, int) {})
	require.NoError(t, err)
	require.True(t, live.TakeControl(testSessionID, "person"))
	d.mu.Lock()
	early := d.seen[path]
	d.mu.Unlock()
	require.Zero(t, early, "the page is late enough for the person")
	d.waitFor(t, path)
	live.ReleaseControl(testSessionID, "person")
	live.ReleaseAllStoodDown()
}

func (d *driveTest) read(t *testing.T, source string) (text, note string) {
	t.Helper()
	got := decodeJSON(t, d.agent(t, "browser_get_text", map[string]any{"source": source, "level": "all"}))
	text, _ = got["text"].(string)
	note, _ = got["note"].(string)
	return text, note
}

// log is the log of the only tab.
func (d *driveTest) log(t *testing.T) *pageLog {
	t.Helper()
	sets, _ := d.mgr.tabSetsByTarget()
	require.Len(t, sets, 1)
	for tab := range sets {
		return pageLogOf(tab)
	}
	return nil
}

func requestNumber(t *testing.T, list, path string) int {
	t.Helper()
	m := regexp.MustCompile(`(?m)^(\d+) GET ` + regexp.QuoteMeta(path) + ` `).FindStringSubmatch(list)
	require.NotNil(t, m, "%s in: %s", path, list)
	n, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	return n
}

const drivePage = `<script>
function say(name) { console.error('message ' + name); return fetch('/' + name).then(r => r.text()); }
say('before');
</script>`

// The list starts anew after a person has driven.
func TestPageLog_WhileAPersonDrives(t *testing.T) {
	d := newDriveTest(t, drivePage)
	d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/page"})
	d.waitFor(t, "/before")
	d.agent(t, "browser_evaluate", map[string]any{"js": "setTimeout(() => say('person'), 2000); 'x'"})
	d.drives(t, "/person")
	d.agent(t, "browser_evaluate", map[string]any{"js": "say('after'); 'x'"})
	d.waitFor(t, "/after")

	list, note := d.read(t, "network")
	require.NotContains(t, list, "/person")
	require.Contains(t, note, personDroveNote)
	before, after := requestNumber(t, list, "/before"), requestNumber(t, list, "/after")
	require.Equal(t, before+2, after, "the number of the request in between is not used again")
	require.Contains(t, d.agent(t, "browser_get_text", map[string]any{"source": "network", "request": before}), "answer to /before")
	require.Contains(t, d.agent(t, "browser_get_text", map[string]any{"source": "network", "request": after}), "answer to /after")
	res := d.exec(t, d.regAgent, parityTurnAgent, "browser_get_text", map[string]any{"source": "network", "request": before + 1})
	require.True(t, res.IsError, res.ForLLM)
	require.Contains(t, res.ForLLM, fmt.Sprintf("request %d was sent while a person was driving the browser, so it is not shown.", before+1))

	messages, note := d.read(t, "messages")
	require.Contains(t, messages, "message before")
	require.Contains(t, messages, "message after")
	require.NotContains(t, messages, "message person")
	require.Contains(t, note, personDroveNote)

	// The next page has nothing to do with it.
	d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/page2"})
	list, note = d.read(t, "network")
	require.Contains(t, list, "/page2")
	require.NotContains(t, note, personDroveNote)
}

func TestPageLog_NobodyDrove(t *testing.T) {
	d := newDriveTest(t, drivePage)
	d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/page"})
	d.waitFor(t, "/before")
	list, note := d.read(t, "network")
	require.Contains(t, list, "/before")
	require.NotContains(t, note, personDroveNote)
	messages, note := d.read(t, "messages")
	require.Contains(t, messages, "message before")
	require.NotContains(t, note, personDroveNote)
}

// The person opens another page and gives the browser back there.
func TestPageLog_APersonOpensAPage(t *testing.T) {
	d := newDriveTest(t, `<script>
if (location.pathname === '/page') { setTimeout(() => { location.href = '/pagenext?q=typed'; }, 2500); }
else { console.error('message next'); fetch('/next'); }
</script>`)
	d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/page"})
	d.drives(t, "/next")
	list, note := d.read(t, "network")
	require.Empty(t, list)
	require.Contains(t, note, personDroveNote)
	messages, note := d.read(t, "messages")
	require.Empty(t, messages)
	require.Contains(t, note, personDroveNote)
}

// An embedded page of another website is only connected when somebody asks for its
// messages, and then sends all of them.
func TestPageLog_EmbeddedPageConnectedAfterTheDrive(t *testing.T) {
	d := newDriveTest(t, `<iframe src="OTHER/frame"></iframe>`)
	d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/page"})
	d.waitFor(t, "/frame")
	d.drives(t, "/framedone")
	messages, _ := d.read(t, "messages")
	require.Contains(t, messages, "frame before")
	require.NotContains(t, messages, "frame of the person")
}

// A page that asks its server all the time while a person drives.
func TestPageLog_ManyRequestsOfAPerson(t *testing.T) {
	d := newDriveTest(t, `<script>
async function poll(n) {
  for (let i = 0; i < n; i += 50) {
    await Promise.all(Array.from({length: 50}, (_, k) => fetch('/poll' + (i + k)).then(r => r.text())));
  }
  await fetch('/polled' + location.pathname.slice(1));
}
setTimeout(() => poll(`+strconv.Itoa(2*maxPageRequests)+`), 2500);
</script>`)
	for _, page := range []string{"page1", "page2"} {
		d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/" + page})
		d.drives(t, "/polled"+page)

		list, _ := d.read(t, "network")
		require.NotContains(t, list, "/poll")
		l := d.log(t)
		l.mu.Lock()
		kept, numbers, last := len(l.byID), len(l.personal), l.lastNumber
		l.mu.Unlock()
		require.Greater(t, last, 2*maxPageRequests, "the browser told us about the requests")
		require.LessOrEqual(t, kept, 1, "only the page itself is kept after %s", page)
		require.LessOrEqual(t, numbers, maxPageRequests, "after %s", page)
	}
}

// A request of the person is answered after they gave the browser back, and the
// answer sends it on to another address.
func TestPageLog_RequestOfAPersonIsSentOnLater(t *testing.T) {
	d := newDriveTest(t, drivePage)
	answer := sync.OnceFunc(func() { close(d.slow) })
	t.Cleanup(answer)
	d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/page"})
	d.agent(t, "browser_evaluate", map[string]any{"js": "setTimeout(() => say('slow'), 2000); 'x'"})
	d.drives(t, "/slow")
	answer()
	d.waitFor(t, "/slowtarget")
	d.agent(t, "browser_evaluate", map[string]any{"js": "say('quick'); 'x'"})
	d.waitFor(t, "/quicktarget")

	list, note := d.read(t, "network")
	require.NotContains(t, list, "/slow")
	require.Contains(t, list, "/quick ", "the agent's own requests are listed")
	require.Contains(t, list, "/quicktarget ")
	require.Contains(t, note, personDroveNote)
}
