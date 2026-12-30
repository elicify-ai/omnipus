package browser

import (
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRecordingSwitch_ListsPersonFromTheGroupItLeft(t *testing.T) {
	r, blue, red := recordingPersonTabs(t)
	r.record(t, map[string]any{"record": "start"})
	recordingPersonClicks(t, r, testSessionID, blue)
	r.do(t, "browser_switch_tab", map[string]any{"tab_id": red})
	r.record(t, map[string]any{"record": "stop"})

	require.Equal(t, []string{"person", "switch"}, recordingSwitchRows(r.list(t)),
		"the person's click in the blue tab belongs before the switch to red")
}

func TestRecordingSwitch_ListsBothGroupsWithoutRepeatingPersonRows(t *testing.T) {
	r, blue, red := recordingPersonTabs(t)
	r.record(t, map[string]any{"record": "start"})
	switchTo := func(id string) { r.do(t, "browser_switch_tab", map[string]any{"tab_id": id}) }
	switchTo(red) // Establish the recording's first look at both groups before either click.
	switchTo(blue)
	recordingPersonClicks(t, r, testSessionID, blue)
	recordingPersonClicks(t, r, testOperatorSessionID, red)
	switchTo(red)
	switchTo(blue) // No more live input: neither previous click should be listed again.
	r.record(t, map[string]any{"record": "stop"})

	require.Equal(t, []string{"switch", "switch", "person", "person", "switch", "switch"}, recordingSwitchRows(r.list(t)),
		"both groups must be checked before the switch, without repeating either person's click")
}

func TestRecordingClick_PictureShowsTheNewTab(t *testing.T) {
	r := newRecordingTabs(t)
	opener := sharedBrowserHTML(t, `<!doctype html><body style="background:#00f"><a id="open" href="`+r.url+`/red" target="_blank" rel="opener">Open red</a>`)
	r.do(t, "browser_navigate", map[string]any{"url": opener})
	r.record(t, map[string]any{"record": "start"})
	clicked := decodeJSON(t, r.do(t, "browser_click", map[string]any{"selector": "#open"}))
	require.Equal(t, true, clicked["opened_new_tab"])
	require.Equal(t, r.url+"/red", clicked["new_tab_url"])
	r.record(t, map[string]any{"record": "stop"})

	folder := parityS026RecordingsDir(t, r.home)
	require.Equal(t, []string{"001.jpg"}, parityS026Pictures(t, folder), "the click itself must save one picture")
	f, err := os.Open(filepath.Join(folder, "001.jpg"))
	require.NoError(t, err)
	pic, err := jpeg.Decode(f)
	require.NoError(t, f.Close())
	require.NoError(t, err)
	b := pic.Bounds()
	red, green, blue, _ := pic.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2).RGBA()
	require.Equal(t, "red", sharedBrowserPrimary(byte(red>>8), byte(green>>8), byte(blue>>8)),
		"the click step must show the red destination rather than the blue opener")
}

func recordingPersonTabs(t *testing.T) (r *recordingTabs, blue, red string) {
	t.Helper()
	r = newRecordingTabs(t)
	r.mgr.cfg.TakeControlEnabled = true
	page := sharedBrowserHTML(t, `<!doctype html><body>
<button style="width:80px;height:60px" onclick="this.dataset.clicked='yes'">Click</button>
<script>document.body.style.background=location.search==='?red'?'#f00':'#00f'</script>`)
	blue = testTabIDAt(r.mgr, testSessionID, 0)
	red = testTabIDAt(r.mgr, testOperatorSessionID, 0)
	r.do(t, "browser_switch_tab", map[string]any{"tab_id": red})
	r.do(t, "browser_navigate", map[string]any{"url": page + "?red"})
	r.do(t, "browser_switch_tab", map[string]any{"tab_id": blue})
	r.do(t, "browser_navigate", map[string]any{"url": page + "?blue"})
	return r, blue, red
}

func recordingPersonClicks(t *testing.T, r *recordingTabs, sid, tabID string) {
	t.Helper()
	live := r.mgr.Live()
	const viewer = "recording-person-click"
	require.NoError(t, live.Attach(sid, viewer, func(string) {}, func([]Tab, int) {}))
	t.Cleanup(func() { live.Detach(sid, viewer) })
	press := LiveInput{TabID: tabID, HasXY: true, X: 30, Y: 15, Button: "left", Kind: "mouse_down"}
	require.NoError(t, live.Input(sid, viewer, press))
	press.Kind = "mouse_up"
	require.NoError(t, live.Input(sid, viewer, press))
	tab, err := r.mgr.Session(sid)
	require.NoError(t, err)
	var clicked string
	sharedBrowserRead(t, tab, `document.querySelector('button').dataset.clicked || ''`, &clicked)
	require.Equal(t, "yes", clicked, "Chrome must receive the person's click in this tab group")
}

func recordingSwitchRows(steps string) []string {
	var rows []string
	for _, line := range strings.Split(steps, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 7 {
			continue
		}
		switch {
		case strings.TrimSpace(cells[4]) == "a person used the tab too":
			rows = append(rows, "person")
		case strings.TrimSpace(cells[2]) == "browser_switch_tab" && strings.TrimSpace(cells[4]) == "ok":
			rows = append(rows, "switch")
		}
	}
	return rows
}
