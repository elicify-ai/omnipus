package browser

import (
	"context"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

func TestRecordingSwitch_PictureShowsTheDestinationTab(t *testing.T) {
	r := newRecordingTabs(t) // The chat tab is blue.
	workspaceTab, err := r.mgr.Session(testOperatorSessionID)
	require.NoError(t, err)
	load, cancel := context.WithTimeout(workspaceTab, r.mgr.PageTimeout())
	defer cancel()
	require.NoError(t, chromedp.Do(load, chromedp.Navigate(r.url+"/red")), "load red in the destination without recording an action")
	video := countVideo(t)
	r.record(t, map[string]any{"record": "start", "video": true})

	id := testTabIDAt(r.mgr, testOperatorSessionID, 0)
	result := r.do(t, "browser_switch_tab", map[string]any{"tab_id": id})
	require.Equal(t, "workspace_operator", decodeJSON(t, result)["tab_set"])
	require.Equal(t, r.url+"/red", decodeJSON(t, result)["url"])

	folder := parityS026RecordingsDir(t, r.home)
	require.Equal(t, []string{"001.jpg"}, parityS026Pictures(t, folder), "the switch itself must save one picture")
	f, err := os.Open(filepath.Join(folder, "001.jpg"))
	require.NoError(t, err)
	pic, err := jpeg.Decode(f)
	require.NoError(t, f.Close())
	require.NoError(t, err)
	b := pic.Bounds()
	red, green, blue, _ := pic.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2).RGBA()
	require.Equal(t, "red", sharedBrowserPrimary(byte(red>>8), byte(green>>8), byte(blue>>8)),
		"the recording must show the red tab switched to, not the blue tab left behind")

	stop := r.record(t, map[string]any{"record": "stop"})
	require.True(t, video.isClosed(), "leaving the filmed tabs must stop video")
	require.Contains(t, stop, "the agent went on in other tabs")
}
