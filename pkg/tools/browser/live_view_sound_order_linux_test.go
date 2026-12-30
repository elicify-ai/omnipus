package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestLiveViewSilentTabStartsSoundOnOriginalChromeViewer(t *testing.T) {
	skipBrowserInCI(t)
	f := newLiveViewToneFixture(t, requireBrowserOrFail(t), "silent-then-tone")
	panel := f.manager.OperatorSessionID()
	source := f.openTonePage(t, panel, "a")
	viewer := f.startViewer(t, panel, "late-sound-viewer")
	viewer.awaitPicture(t, 440)

	answer := pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: viewer.answer}
	sdp, err := answer.Unmarshal()
	require.NoError(t, err, "T7: parse the actual first answer")
	senders := 0
	for _, media := range sdp.MediaDescriptions {
		if media.MediaName.Media != "audio" || media.MediaName.Port.Value == 0 {
			continue
		}
		_, sendOnly := media.Attribute("sendonly")
		_, sendRecv := media.Attribute("sendrecv")
		msid, _ := media.Attribute("msid")
		if (sendOnly || sendRecv) && len(strings.Fields(msid)) == 2 {
			senders++
		}
	}
	viewer.beginSoundTrace(t, 880, 440)
	time.Sleep(5 * time.Second) // S8: five seconds after the real viewer has shown its first picture.
	quiet := viewer.soundTrace(t, "summary")
	require.Positive(t, quiet.QuietWindows, "T7: the observed silent interval must contain audio windows")
	require.Zero(t, quiet.NewWindows, "T7: the source did not start playing before the trusted action")
	startLiveViewTone(t, source, "silent A")
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) && viewer.soundTrace(t, "summary").NewWindows == 0 {
		time.Sleep(100 * time.Millisecond)
	}
	after := viewer.soundTrace(t, "finish")
	t.Logf("T7: first SDP audio senders=%d; quiet windows before start=%d; 440 Hz windows after start=%d; viewers=%d",
		senders, quiet.QuietWindows, after.NewWindows, viewer.capture.Stats().Viewers)
	// Both observations matter: do not short-circuit the late-tone assertion if the SDP is wrong.
	if senders != 1 {
		t.Errorf("T7: silent page's first answer carried %d audio tracks, want 1", senders)
	}
	if after.NewWindows == 0 {
		t.Error("T7: late 440 Hz never reached the original Chrome viewer without a new offer or click")
	}
	require.Equal(t, 1, viewer.capture.Stats().Viewers, "T7: original viewer remains attached")
}

func TestLiveViewChromeSoundChangesWithPicture(t *testing.T) {
	skipBrowserInCI(t)
	f := newLiveViewToneFixture(t, requireBrowserOrFail(t), "picture-sound-boundary")
	panel := f.manager.OperatorSessionID()
	a := f.startTone(t, panel, "a")
	bTab, err := f.manager.OpenTabContext(context.Background(), panel)
	require.NoError(t, err, "T9 fixture: open B before the observer connects")
	b := f.startTone(t, panel, "b")
	f.switchTab(t, panel, 0, a)
	viewer := f.startViewer(t, panel, "sound-boundary-viewer")
	viewer.requireTone(t, "initial old tone", 440, 880)

	t.Run("switch", func(t *testing.T) {
		viewer.armSoundTrace(t)
		f.switchTab(t, panel, bTab.Index, b)
		viewer.requireTone(t, "T9 switch: new tab settles", 880, 440)
		viewer.assertSoundBoundary(t, false)
	})

	t.Run("new tab", func(t *testing.T) {
		f.switchTab(t, panel, 0, a)
		// Only the newly opened tab can now produce the 880 Hz marker.
		runLiveViewToneCDP(t, b, evaluateScript("window.stopTone()", nil, chromedp.EvalAwaitPromise))
		viewer.requireTone(t, "T9 open: old A restored", 440, 880)
		viewer.armSoundTrace(t)
		opened, err := f.manager.OpenTabContext(context.Background(), panel)
		require.NoError(t, err, "T9 open: real product opens a new selected tab")
		require.True(t, opened.Active, "T9 open: new tab is selected")
		// Do not wait on the receiver before starting B sound. That would mask
		// a cutover where sound reaches Chrome while it still presents A.
		newTab := f.startTone(t, panel, "b-loading")
		for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if viewer.soundTrace(t, "summary").NewOnBlank > 0 {
				break
			}
		}
		runLiveViewToneCDP(t, newTab, evaluateScript(`document.body.style.background = "#2020d0"`, nil))
		viewer.requireTone(t, "T9 open: new tab's tone settles on its painted page", 880, 440)
		viewer.assertSoundBoundary(t, true)
	})
}

// Old sound must stop at a finished tab change; 70 ms is only room for measuring.
const oldSoundTailAllowanceMs = 70

// The receiver can read short: a 150 ms relay lead measured about 95–124 ms.
const newSoundLeadFailureMs = 80

type liveSoundTrace struct {
	OldLastWindowEndMs, OldUntilMs, NewFirstWindowStartMs, NewFromMs                     float64
	NewLeadOverOldPictureMs                                                              float64
	OldControl, OldAfterNew, NewBeforePicture, NewAfterPicture, NewWindows, QuietWindows int
	NewOnOld, NewOnBlank, NewOnPainted, NewOnUnknown, NewAcrossPictureChange             int
	OldPicture, NewPicture, BlankPicture, NewBeforeMarker                                bool
}

func (v liveViewToneViewer) beginSoundTrace(t *testing.T, old, next int) {
	t.Helper()
	js, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "e2e", "fixtures", "live-sound-trace.js"))
	require.NoError(t, err, "read shared continuous audio/picture test instrument")
	script := fmt.Sprintf("(async()=>{ window.soundTrace=await (%s)(video,'solid',%d,%d,ac); })()", js, old, next)
	runLiveViewToneCDP(t, v.tab, evaluateScript(script, nil, chromedp.EvalAwaitPromise))
}

func (v liveViewToneViewer) soundTrace(t *testing.T, method string) liveSoundTrace {
	t.Helper()
	var trace liveSoundTrace
	runLiveViewToneCDP(t, v.tab, evaluateScript("window.soundTrace."+method+"()", &trace, chromedp.EvalAwaitPromise))
	return trace
}

func (v liveViewToneViewer) awaitPicture(t *testing.T, want int) {
	t.Helper()
	var got int
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		runLiveViewToneCDP(t, v.tab, evaluateScript("window.pictureTone()", &got))
		if got == want {
			return
		}
	}
	require.Equal(t, want, got, "Chrome decoded the expected fixture picture (−1 is the new blank tab)")
}

func (v liveViewToneViewer) armSoundTrace(t *testing.T) {
	t.Helper()
	v.beginSoundTrace(t, 440, 880)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if trace := v.soundTrace(t, "summary"); trace.OldControl >= 3 && trace.OldPicture {
			runLiveViewToneCDP(t, v.tab, evaluateScript("window.soundTrace.mark()", nil))
			return
		}
	}
	t.Fatal("T9 instrument control: old fixture picture and at least three old-tone windows must be observed before the action")
}

func (v liveViewToneViewer) assertSoundBoundary(t *testing.T, wantBlank bool) {
	t.Helper()
	trace := v.soundTrace(t, "finish")
	t.Logf("T9 audio / picture trace: %+v", trace)
	require.True(t, trace.NewPicture, "T9: instrument saw the first new fixture picture")
	for _, problem := range trace.soundBoundaryViolations(wantBlank) {
		t.Error(problem)
	}
	if wantBlank {
		require.True(t, trace.BlankPicture, "S9c instrument: saw the newly opened tab's own blank picture")
		require.Positive(t, trace.NewOnBlank, "S9c instrument: heard B while B's own blank picture was shown")
		require.Positive(t, trace.NewOnPainted, "S9c instrument: heard B while B's painted picture was shown")
		return
	}
	require.Positive(t, trace.NewAfterPicture, "T9: instrument saw the new tone with its new picture")
}

func (trace liveSoundTrace) soundBoundaryViolations(open bool) []string {
	var problems []string
	if tail := trace.OldUntilMs; tail > oldSoundTailAllowanceMs {
		problems = append(problems, fmt.Sprintf("T9: old tab tone lasted %.6f ms after the tab picture changed, limit %d ms", tail, oldSoundTailAllowanceMs))
	}
	if open && trace.NewOnUnknown != 0 {
		problems = append(problems, fmt.Sprintf("S9c instrument: %d complete B-tone windows have an unclassified picture; ordering not verified", trace.NewOnUnknown))
	}
	if trace.NewBeforeMarker {
		return append(problems, "T9: new tab tone was already audible at or before the action mark; lead not measurable")
	}
	if open {
		// The new tab may already be audible over its own blank/loading picture.
		if lead := trace.NewLeadOverOldPictureMs; lead >= newSoundLeadFailureMs {
			problems = append(problems, fmt.Sprintf("S9c: new tab tone started %.6f ms before the old picture left, fails at %d ms", lead, newSoundLeadFailureMs))
		} else if trace.NewOnOld > 0 && lead == 0 {
			problems = append(problems, "S9c instrument: heard the new tone on the old picture without a usable departure frame")
		}
	} else if lead := trace.NewFromMs; lead >= newSoundLeadFailureMs {
		problems = append(problems, fmt.Sprintf("T9: new tab tone started %.6f ms before its picture, fails at %d ms", lead, newSoundLeadFailureMs))
	}
	return problems
}

func TestSoundBoundaryTimingVerdicts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		open  bool
		trace liveSoundTrace
		want  []string
	}{
		{name: "switch accepts 79 ms", trace: liveSoundTrace{NewFromMs: 79}},
		{name: "switch rejects 80 ms", trace: liveSoundTrace{NewFromMs: 80}, want: []string{
			"T9: new tab tone started 80.000000 ms before its picture, fails at 80 ms"}},
		{name: "switch rejects 81 ms", trace: liveSoundTrace{NewFromMs: 81}, want: []string{
			"T9: new tab tone started 81.000000 ms before its picture, fails at 80 ms"}},
		{name: "open accepts 79 ms even when B leads its own paint by more", open: true,
			trace: liveSoundTrace{NewOnOld: 1, NewLeadOverOldPictureMs: 79, NewFromMs: 199}},
		{name: "open rejects 80 ms", open: true, trace: liveSoundTrace{NewOnOld: 1, NewLeadOverOldPictureMs: 80}, want: []string{
			"S9c: new tab tone started 80.000000 ms before the old picture left, fails at 80 ms"}},
		{name: "open rejects 81 ms", open: true, trace: liveSoundTrace{NewOnOld: 1, NewLeadOverOldPictureMs: 81}, want: []string{
			"S9c: new tab tone started 81.000000 ms before the old picture left, fails at 80 ms"}},
		{name: "open accepts sound on its own blank picture", open: true, trace: liveSoundTrace{NewOnBlank: 4, NewFromMs: 140}},
		{name: "open rejects observed overlap without a usable departure even with no unknown tone windows", open: true,
			trace: liveSoundTrace{NewOnOld: 1}, want: []string{
				"S9c instrument: heard the new tone on the old picture without a usable departure frame"}},
		{name: "open rejects unknown picture independently", open: true, trace: liveSoundTrace{NewOnUnknown: 1}, want: []string{
			"S9c instrument: 1 complete B-tone windows have an unclassified picture; ordering not verified"}},
		{name: "switch rejects pre-action tone even with a short fallback", trace: liveSoundTrace{NewBeforeMarker: true, NewFromMs: 45}, want: []string{
			"T9: new tab tone was already audible at or before the action mark; lead not measurable"}},
		{name: "open rejects pre-action tone without using its cut-off value", open: true,
			trace: liveSoundTrace{NewBeforeMarker: true, NewOnOld: 1, NewLeadOverOldPictureMs: -1}, want: []string{
				"T9: new tab tone was already audible at or before the action mark; lead not measurable"}},
		{name: "old tail rejects 150 ms over unknown picture", trace: liveSoundTrace{OldUntilMs: 150}, want: []string{
			"T9: old tab tone lasted 150.000000 ms after the tab picture changed, limit 70 ms"}},
		{name: "old tail accepts 69 ms", trace: liveSoundTrace{OldUntilMs: 69}},
		{name: "old tail accepts 70 ms", trace: liveSoundTrace{OldUntilMs: 70}},
		{name: "old tail rejects 71 ms", trace: liveSoundTrace{OldUntilMs: 71}, want: []string{
			"T9: old tab tone lasted 71.000000 ms after the tab picture changed, limit 70 ms"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.trace.soundBoundaryViolations(tc.open))
		})
	}
}
