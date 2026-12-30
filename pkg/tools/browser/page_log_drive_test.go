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

func (d *driveTest) read(t *testing.T, source string) (text, note string) {
	t.Helper()
	got := decodeJSON(t, d.agent(t, "browser_get_text", map[string]any{"source": source, "level": "all"}))
	text, _ = got["text"].(string)
	note, _ = got[personActedNote].(string)
	return text, note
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

func TestPageLog_NobodyDrove(t *testing.T) {
	d := newDriveTest(t, drivePage)
	d.agent(t, "browser_navigate", map[string]any{"url": d.url + "/page"})
	d.waitFor(t, "/before")
	list, note := d.read(t, "network")
	require.Contains(t, list, "/before")
	require.Empty(t, note, "there is no person activity to report")
	messages, note := d.read(t, "messages")
	require.Contains(t, messages, "message before")
	require.Empty(t, note, "there is no person activity to report")
}

// What a person sent can be in the address of a tab that opens right after their act.
func TestPageLog_NewTabRightAfterAPersonActed(t *testing.T) {
	d := newDriveTest(t, "")
	open := func(path string) (list, note string) {
		t.Helper()
		d.agent(t, "browser_open_tab", map[string]any{"url": d.url + path + "?code=4711"})
		d.waitFor(t, path)
		got := decodeJSON(t, d.agent(t, "browser_get_text", map[string]any{"source": "network", "level": "all"}))
		list, _ = got["text"].(string)
		note, _ = got["note"].(string)
		return list, note
	}
	list, note := open("/page1")
	require.Contains(t, list, "/page1?code=4711", "nobody but the agent has done anything yet")
	require.NotContains(t, note, personNote)

	d.mgr.PersonActedInTabs(d.mgr.OperatorSessionID())
	list, note = open("/page2")
	require.Contains(t, list, "/page2")
	require.NotContains(t, list, "4711")
	require.Contains(t, note, personNote)
}
