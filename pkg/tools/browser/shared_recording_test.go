package browser

import (
	"context"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestSharedRecording_KeepsVideoAndMarksLiveInputThroughStop(t *testing.T) {
	skipBrowserInCI(t)
	ffmpeg, err := exec.LookPath("ffmpeg")
	require.NoError(t, err, "ffmpeg is required to inspect the recorded WebM frames")
	ownDataFolder(t)
	reg, mgr, home := parityS026VideoRegistry(t)
	mgr.cfg.TakeControlEnabled = true
	site := sharedBrowserHTML(t, `<!doctype html><meta charset="utf-8"><style>
body{margin:0;background:#f00} button{position:absolute;top:0;width:80px;height:60px}
#green{left:0} #blue{left:90px} #yellow{left:180px} #red{left:270px}
</style>
<button id="red" onclick="document.body.style.background='#f00'">Red</button>
<button id="green" onpointerdown="document.body.style.background='#0f0'">Green</button>
<button id="blue" onclick="document.body.style.background='#00f'">Blue</button>
<button id="yellow" onclick="document.body.style.background='#ff0'">Yellow</button>`)
	sharedBrowserCall(t, reg, "browser_navigate", map[string]any{"url": site})
	viewer := attachSharedBrowserViewer(t, mgr, "recording-viewer")

	start := sharedBrowserCall(t, reg, "browser_screenshot", map[string]any{"record": "start", "video": true})
	const approvedNote = "The recording can also show what a person does and types in these tabs. Say so when you tell them about it."
	require.Equal(t, approvedNote, decodeJSON(t, start.ForLLM)["note"],
		"the start result must use the approved positive disclosure about actions and typing")
	folder := parityS026RecordingsDir(t, home)
	video := filepath.Join(folder, "video.webm")

	// The agent's first picture is red; the live input paints the same page green.
	sharedBrowserCall(t, reg, "browser_click", map[string]any{"selector": "#red"})
	waitSharedRecordingColors(t, ffmpeg, video, []string{"red"})
	baselinePictures := parityS026Pictures(t, folder)
	require.Len(t, baselinePictures, 1, "one agent picture exists before the person presses")
	baselinePath := filepath.Join(folder, baselinePictures[0])
	baselineJPEG, readErr := os.ReadFile(baselinePath)
	require.NoError(t, readErr, "read the original agent picture")
	press := LiveInput{TabID: sharedViewerInputTabID(t, mgr, testSessionID), HasXY: true, X: 30, Y: 15, Kind: "mouse_down", Button: "left"}
	viewer.send(t, press)
	// Green must actually be encoded before the viewer lets go of the button.
	waitSharedRecordingColors(t, ffmpeg, video, []string{"red", "green"})
	require.Equal(t, baselinePictures, parityS026Pictures(t, folder), "no extra picture is saved while the person holds the button")
	heldJPEG, readErr := os.ReadFile(baselinePath)
	require.NoError(t, readErr, "the agent picture remains readable during the hold")
	require.Equal(t, baselineJPEG, heldJPEG, "the live press does not overwrite the agent picture")
	press.Kind = "mouse_up"
	viewer.send(t, press)

	sharedBrowserCall(t, reg, "browser_click", map[string]any{"selector": "#blue"})
	waitSharedRecordingColors(t, ffmpeg, video, []string{"red", "green", "blue"})
	const personRow = "a person used the tab too"
	beforeStop, _ := sharedRecordingRows(parityS026StepsMD(t, folder))
	require.Equal(t, []string{"browser_click:ok", personRow, "browser_click:ok"}, beforeStop,
		"steps.md must record live input between the two recorded actions")

	viewer.click(t, LiveInput{TabID: press.TabID, HasXY: true, X: 210, Y: 15, Button: "left"})
	waitSharedRecordingColors(t, ffmpeg, video, []string{"red", "green", "blue", "yellow"})
	// No more agent actions: stopping must write the final live-input row itself.
	stop := sharedBrowserCall(t, reg, "browser_screenshot", map[string]any{"record": "stop"})
	stopped := decodeJSON(t, stop.ForLLM)
	require.NotContains(t, stopped, "problem", "the stop result must not report a damaged recording")
	reported, ok := stopped["video"].(string)
	require.True(t, ok, "the stop result reports a path to the completed video")
	if !filepath.IsAbs(reported) {
		reported = filepath.Join(home, filepath.FromSlash(reported))
	}
	recordedFile, err := os.Stat(video)
	require.NoError(t, err, "read the video in the recording folder")
	reportedFile, err := os.Stat(reported)
	require.NoError(t, err, "open the video at the path reported by stop")
	require.True(t, os.SameFile(recordedFile, reportedFile), "the stop result must point to the exact recording")

	afterStop, actionPictures := sharedRecordingRows(parityS026StepsMD(t, folder))
	require.Equal(t, []string{"browser_click:ok", personRow, "browser_click:ok", personRow, "end of the recording: stopped"}, afterStop,
		"steps.md must record the last live input before the end row")

	pictures := parityS026Pictures(t, folder)
	require.Len(t, pictures, 2, "one saved picture per recorded step")
	require.ElementsMatch(t, pictures, actionPictures, "steps.md links each action to its saved picture")
	for i, want := range []string{"red", "blue"} {
		f, openErr := os.Open(filepath.Join(folder, actionPictures[i]))
		require.NoError(t, openErr)
		im, decodeErr := jpeg.Decode(f)
		require.NoError(t, f.Close())
		require.NoError(t, decodeErr)
		b := im.Bounds()
		r, g, blue, _ := im.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2).RGBA()
		require.Equal(t, want, sharedBrowserPrimary(byte(r>>8), byte(g>>8), byte(blue>>8)), "recorded action picture %s", actionPictures[i])
	}
	colors, err := sharedRecordingColors(context.Background(), ffmpeg, video)
	require.NoError(t, err, "decode the final WebM")
	require.Equal(t, []string{"red", "green", "blue", "yellow"}, colors, "finished video must show both live actions in sequence")
}

func TestSharedRecording_ContinuesInWorkspaceAndAcrossOpenTab(t *testing.T) {
	for _, name := range []string{"workspace", "open_tab"} {
		t.Run(name, func(t *testing.T) {
			skipBrowserInCI(t)
			ffmpeg, err := exec.LookPath("ffmpeg")
			require.NoError(t, err, "ffmpeg is required to inspect the recorded WebM frames")
			ownDataFolder(t)
			reg, mgr, home := parityS026VideoRegistry(t)
			mgr.cfg.TakeControlEnabled = true
			sid := testSessionID
			if name == "workspace" {
				sid = testOperatorSessionID
				reg = tools.NewToolRegistry()
				require.NoError(t, RegisterTools(reg, newOperatorResolver(mgr), true, home, true))
			}
			page := sharedBrowserHTML(t, `<!doctype html><style>
body{margin:0;background:#f00} button{width:80px;height:60px}
</style><button id="mark" onclick="document.body.dataset.clicked=this.id"
 onpointerdown="if(event.buttons===1) document.body.style.background='#0f0'">Mark</button>`)
			sharedBrowserCall(t, reg, "browser_navigate", map[string]any{"url": page})
			oldTab, err := mgr.Session(sid)
			require.NoError(t, err)
			const viewer = "recording-scope-viewer"
			live := mgr.Live()
			require.NoError(t, live.Attach(sid, viewer, func(string) {}, func([]Tab, int) {}))
			t.Cleanup(func() { live.Detach(sid, viewer) })
			sharedBrowserCall(t, reg, "browser_screenshot", map[string]any{"record": "start", "video": true})
			folder := parityS026RecordingsDir(t, home)
			video := filepath.Join(folder, "video.webm")
			waitSharedRecordingColors(t, ffmpeg, video, []string{"red"})

			press := LiveInput{TabID: sharedViewerInputTabID(t, mgr, sid), HasXY: true, X: 30, Y: 15, Kind: "mouse_down", Button: "left"}
			require.NoError(t, live.Input(sid, viewer, press), "the person presses in the recorded tab set")
			waitSharedRecordingColors(t, ffmpeg, video, []string{"red", "green"})
			want := []string{"red", "green"}
			if name == "open_tab" {
				next := sharedBrowserHTML(t, `<!doctype html><body style="background:#00f">Opened while held</body>`)
				opened := sharedBrowserCall(t, reg, "browser_open_tab", map[string]any{"url": next})
				require.Equal(t, next+"/", decodeJSON(t, opened.ForLLM)["url"], "the agent opens the requested page while the person holds the button")
				want = append(want, "blue")
				waitSharedRecordingColors(t, ffmpeg, video, want)
			}
			press.Kind = "mouse_up"
			require.NoError(t, live.Input(sid, viewer, press), "the person releases only after the video shows the change")
			if name == "workspace" {
				var clicked string
				sharedBrowserRead(t, oldTab, `document.body.dataset.clicked || ''`, &clicked)
				require.Equal(t, "mark", clicked, "the workspace page received the person's click")
			}
			stop := sharedBrowserCall(t, reg, "browser_screenshot", map[string]any{"record": "stop"})
			stopped := decodeJSON(t, stop.ForLLM)
			require.NotContains(t, stopped, "problem", "video must not stop early or be damaged")
			got, err := sharedRecordingColors(context.Background(), ffmpeg, video)
			require.NoError(t, err, "decode the finished recording")
			require.Equal(t, want, got, "the finished recording must include the observed frames in order")
			if name == "workspace" {
				rows, _ := sharedRecordingRows(parityS026StepsMD(t, folder))
				require.Equal(t, []string{"a person used the tab too", "end of the recording: stopped"}, rows,
					"steps.md must include the workspace person's action before the end")
			}
		})
	}
}

func sharedRecordingRows(markdown string) (rows, pictures []string) {
	for _, row := range strings.Split(markdown, "\n") {
		cells := strings.Split(row, "|")
		if len(cells) != 7 {
			continue
		}
		tool, outcome := strings.TrimSpace(cells[2]), strings.TrimSpace(cells[4])
		switch {
		case tool == "browser_click":
			rows = append(rows, tool+":"+outcome)
			pictures = append(pictures, strings.TrimSpace(cells[5]))
		case strings.HasPrefix(outcome, "a person "), strings.HasPrefix(outcome, "end of the recording:"):
			rows = append(rows, outcome)
		}
	}
	return rows, pictures
}

func waitSharedRecordingColors(t *testing.T, ffmpeg, file string, want []string) {
	t.Helper()
	// WebM data arrives in chunks. Poll the actual decoded frames, not a recorder counter.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		got, err := sharedRecordingColors(ctx, ffmpeg, file)
		if len(got) >= len(want) {
			require.Equal(t, want, got, "color sequence in the live WebM")
			return
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("live WebM did not show %v; decoded %v; last decoder error: %v", want, got, err)
		}
	}
}

func sharedRecordingColors(ctx context.Context, ffmpeg, file string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-threads", "1", "-filter_threads", "1", "-i", file,
		"-vf", "crop=2:2,scale=1:1", "-threads", "1", "-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1")
	pixels, err := cmd.Output()
	var colors []string
	for i := 0; i+2 < len(pixels); i += 3 {
		color := sharedBrowserPrimary(pixels[i], pixels[i+1], pixels[i+2])
		if color != "" && (len(colors) == 0 || colors[len(colors)-1] != color) {
			colors = append(colors, color)
		}
	}
	return colors, err
}

func sharedBrowserPrimary(r, g, b byte) string {
	// Chroma subsampling and compression are lossy. Classify saturated patches,
	// not exact RGB bytes; a channel must be close to full or close to zero.
	switch {
	case r > 200 && g < 60 && b < 60:
		return "red"
	case r < 60 && g > 200 && b < 60:
		return "green"
	case r < 60 && g < 60 && b > 200:
		return "blue"
	case r > 200 && g > 200 && b < 60:
		return "yellow"
	}
	return ""
}
