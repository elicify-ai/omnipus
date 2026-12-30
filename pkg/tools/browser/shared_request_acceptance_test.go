package browser

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedRequestListCases(t *testing.T) {
	d := newDriveTest(t, `<form id="send"><input name="sample" value="marker-person"><button id="run">Send</button></form>
<output id="ready"></output><script>
fetch('/case-0?sample=marker-agent');
send.onsubmit = async (event) => {
  event.preventDefault();
  const query = new URLSearchParams(new FormData(send));
  const address = '/case-1?' + query;
  const result = await fetch(address);
  await fetch('/case-2', {method: 'POST', body: query});
  console.error('observed', new URL(address, location.href).href);
  ready.value = await result.text();
};
</script>`)
	d.mgr.cfg.TakeControlEnabled = true
	d.regAgent = tools.NewToolRegistry()
	require.NoError(t, RegisterTools(d.regAgent, newOperatorResolver(d.mgr), true, t.TempDir(), true))
	opened := d.exec(t, d.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": d.url + "/page"})
	sharedSuccessfulResult(t, opened)
	d.personCaptureReady(t)
	tab := d.personTabCtx(t)
	waitText := func(source string, ready func(string) bool) string {
		t.Helper()
		var text string
		require.Eventually(t, func() bool {
			text, _ = d.read(t, source)
			return ready(text)
		}, 10*time.Second, 50*time.Millisecond, "the expected entries must be visible before checking the result")
		return text
	}
	before := waitText("network", func(s string) bool {
		for _, line := range strings.Split(s, "\n") {
			if strings.Contains(line, "GET /case-0?sample=marker-agent ") && !strings.Contains(line, ", not finished") {
				return true
			}
		}
		return false
	})
	const answer = "answer to /case-0"
	control := requestText(t, d.regAgent, requestNumber(t, before, "/case-0?sample=marker-agent"))
	require.Equal(t, answer, sharedSuccessfulResult(t, control)["text"], "the normal request details path works")
	p := spotOn(t, tab, "run").own
	d.personClickAt(t, p.X, p.Y)
	var pageAnswer string
	require.Eventually(t, func() bool {
		return runTab(tab, evaluateScript("document.querySelector('#ready').value", &pageAnswer)) == nil && pageAnswer == "answer to /case-1"
	}, 5*time.Second, 20*time.Millisecond, "the click and both loopback requests must complete")
	list := waitText("network", func(s string) bool { return strings.Contains(s, "/case-1") && strings.Contains(s, "/case-2") })

	t.Run("1", func(t *testing.T) {
		assert.False(t, strings.Contains(list, "marker-person"), "the request list included a fixture marker")
		assert.Contains(t, list, "/case-0?sample=marker-agent", "the control entry must remain visible")
	})
	t.Run("2", func(t *testing.T) {
		res := requestText(t, d.regAgent, sharedRequestNumber(t, list, "/case-1"))
		assert.False(t, strings.Contains(res.ForLLM, pageAnswer), "the request details included a fixture marker")
		if !res.IsError {
			_, hasText := sharedSuccessfulResult(t, res)["text"]
			assert.False(t, hasText, "the result must not hand out the text")
		}
	})
	t.Run("3", func(t *testing.T) {
		text := waitText("messages", func(s string) bool { return strings.Contains(s, "observed") })
		assert.False(t, strings.Contains(text, "marker-person"), "the page messages included a fixture marker")
	})
}

func sharedRequestNumber(t *testing.T, list, base string) int {
	t.Helper()
	for _, line := range strings.Split(list, "\n") {
		row := strings.Fields(line)
		if len(row) < 3 || row[1] != "GET" {
			continue
		}
		path, _, _ := strings.Cut(row[2], "?")
		path, _, _ = strings.Cut(path, "#")
		if path == base {
			n, err := strconv.Atoi(row[0])
			require.NoError(t, err)
			return n
		}
	}
	t.Fatal("the expected request did not appear in the list")
	return 0
}
