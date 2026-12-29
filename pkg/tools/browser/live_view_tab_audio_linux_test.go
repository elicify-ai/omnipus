package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// The two source tabs and the viewer are all real Chrome, and both legs
// negotiate WebRTC through the real CaptureSession and relay. Only the
// loopback signaling endpoint is a test ingest, as in the live history tests.
func TestLiveViewTabAudio(t *testing.T) {
	skipBrowserInCI(t)
	execPath := requireBrowserOrFail(t)
	t.Run("sound follows the displayed tab A B A", func(t *testing.T) {
		f := newLiveViewToneFixture(t, execPath, "switch-tone")
		panel := f.manager.OperatorSessionID()
		a := f.startTone(t, panel, "a")
		next, err := f.manager.OpenTabContext(context.Background(), panel)
		require.NoError(t, err)
		require.Equal(t, 1, next.Index, "the second tone has a separate tab")
		b := f.startTone(t, panel, "b")
		f.switchTab(t, panel, 0, a)
		viewer := f.startViewer(t, panel, "switch-viewer")
		viewer.requireTone(t, "initial A", 440, 880)
		f.switchTab(t, panel, 1, b)
		viewer.requireTone(t, "after switching to B", 880, 440)
		f.switchTab(t, panel, 0, a)
		viewer.requireTone(t, "after switching back to A", 440, 880)
	})

	t.Run("S6b two chats hear only their own separate tab sets", func(t *testing.T) {
		f := newLiveViewToneFixture(t, execPath, "isolated-tones")
		ownerA, err := TabOwnerSession("tone-chat-a")
		require.NoError(t, err)
		ownerB, err := TabOwnerSession("tone-chat-b")
		require.NoError(t, err)
		_, workspaceTabs, _, err := f.manager.ListTabsState(f.manager.OperatorSessionID())
		require.NoError(t, err)
		require.Empty(t, workspaceTabs, "S6b: neither chat should inherit workspace-owned tabs")
		// Open each chat's page in the set its agent would use, before either
		// panel attaches. With an occupied workspace set this could be S6a.
		panelA := sessionKey(f.manager.BrowsingKey(), f.manager.focusedTabSet(ownerA))
		panelB := sessionKey(f.manager.BrowsingKey(), f.manager.focusedTabSet(ownerB))
		require.NotEqual(t, panelA, panelB, "S6b: each chat must own a distinct set before opening its page")
		a := f.startTone(t, panelA, "a")
		b := f.startTone(t, panelB, "b")
		require.NotEqual(t, chromedp.FromContext(a).Target.TargetID, chromedp.FromContext(b).Target.TargetID)
		require.Equal(t, panelA, f.manager.PanelTabSetID("tone-chat-a"))
		require.Equal(t, panelB, f.manager.PanelTabSetID("tone-chat-b"))

		viewerA := f.startViewer(t, panelA, "viewer-a")
		viewerA.requireTone(t, "A alone", 440, 880)
		viewerB := f.startViewer(t, panelB, "viewer-b")
		require.NotSame(t, f.manager.CaptureSessionForPanel(panelA), f.manager.CaptureSessionForPanel(panelB))
		viewerB.requireTone(t, "B with A still attached", 880, 440)
		viewerA.requireTone(t, "A with B still attached", 440, 880)
	})
}

func TestLiveViewTwoViewersFollowSharedTabs(t *testing.T) {
	skipBrowserInCI(t)
	execPath := requireBrowserOrFail(t)
	f := newLiveViewToneFixture(t, execPath, "shared-tones")
	const chat, firstViewer, secondViewer = "shared-tone-chat", "shared-viewer-a", "shared-viewer-b"
	owner, err := TabOwnerSession(chat)
	require.NoError(t, err)
	panel := sessionKey(f.manager.BrowsingKey(), owner)
	a := f.startTone(t, panel, "a")
	next, err := f.manager.OpenTabContext(t.Context(), panel)
	require.NoError(t, err)
	require.Equal(t, 1, next.Index)
	b := f.startTone(t, panel, "b")
	f.switchTab(t, panel, 0, a)
	require.Equal(t, panel, f.manager.PanelTabSetID(chat), "S6a: both views resolve the same chat-owned tabs")

	first := f.startViewer(t, panel, firstViewer)
	second := f.startViewer(t, panel, secondViewer)
	require.NotEqual(t, chromedp.FromContext(first.tab).Target.TargetID, chromedp.FromContext(second.tab).Target.TargetID,
		"S6a: use two independent Chrome receivers")
	require.Same(t, first.capture, second.capture, "S6a: both browsers watch the same capture")
	require.Equal(t, 2, first.capture.Stats().Viewers, "S6a: both viewers are attached at once")
	first.requireTone(t, "S6a first viewer before switch", 440, 880)
	second.requireTone(t, "S6a second viewer before switch", 440, 880)

	// Exercise the manager operation the gateway uses once authorized. The
	// absent shared-control commits own permission for the second viewer, not
	// the resulting media fanout that these two receivers exercise.
	f.switchTab(t, panel, 1, b)
	first.requireTone(t, "S6a first viewer after switch", 880, 440)
	second.requireTone(t, "S6a second viewer after switch", 880, 440)
	require.Equal(t, 2, first.capture.Stats().Viewers, "S6a: both original receivers followed the switch")
}

type liveViewToneFixture struct {
	manager     *BrowserManager
	viewer      *BrowserManager
	fixtureSite string
}

func newLiveViewToneFixture(t *testing.T, execPath, label string) *liveViewToneFixture {
	t.Helper()
	return newLiveViewToneFixtureWithSource(t, execPath, label, func(extDir string) *BrowserCoordinator {
		source, _ := spikeLaunchChrome(t, label+"-source", execPath, extDir)
		return source
	})
}

func newLiveViewToneFixtureWithSource(t *testing.T, execPath, label string, launchSource func(string) *BrowserCoordinator) *liveViewToneFixture {
	t.Helper()
	extDir, err := captureext.Seed(t.TempDir())
	require.NoError(t, err)
	sourceChrome := launchSource(extDir)
	viewerChrome, _ := spikeLaunchChrome(t, label+"-receiver", execPath, "")
	cfg := BrowserConfig{Enabled: true, Headless: true, PageTimeout: 30 * time.Second,
		ExecPath: execPath, ExtensionDir: extDir, ExtensionID: captureext.ExtensionID, TrustPathChrome: true}
	mgr, err := NewBrowserManager(cfg, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	mgr.AttachSharedChrome(sourceChrome, browserTestKey(label))
	t.Cleanup(mgr.Shutdown)
	receiver, err := NewBrowserManager(BrowserConfig{Enabled: true, Headless: true, PageTimeout: 30 * time.Second,
		ExecPath: execPath, TrustPathChrome: true}, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	receiver.AttachSharedChrome(viewerChrome, browserTestKey(label+"-receiver"))
	t.Cleanup(receiver.Shutdown)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var body string
		switch r.URL.Path {
		case "/a":
			body = fmt.Sprintf(liveViewToneSource, "#d02020", 440)
		case "/b":
			body = fmt.Sprintf(liveViewToneSource, "#2020d0", 880)
		case "/b-loading":
			// Only S9c uses this white B document and paints it later.
			body = fmt.Sprintf(liveViewToneSource, "#fff", 880)
		case "/viewer":
			body = liveViewToneReceiver
		default:
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("serve tone test page %s: %v", r.URL.Path, err)
		}
	}))
	t.Cleanup(site.Close)
	return &liveViewToneFixture{manager: mgr, viewer: receiver, fixtureSite: site.URL}
}

func (f *liveViewToneFixture) startTone(t *testing.T, panel, source string) context.Context {
	t.Helper()
	tab := f.openTonePage(t, panel, source)
	startLiveViewTone(t, tab, source)
	return tab
}

func (f *liveViewToneFixture) openTonePage(t *testing.T, panel, source string) context.Context {
	t.Helper()
	tab, err := f.manager.Session(panel)
	require.NoError(t, err)
	runLiveViewToneCDP(t, tab, tabStep(chromedp.Navigate(f.fixtureSite+"/"+source)))
	return tab
}

func startLiveViewTone(t *testing.T, tab context.Context, source string) {
	t.Helper()
	runLiveViewToneCDP(t, tab, tabStep(chromedp.Click(chromedp.CSS("#tone"))))
	var playing bool
	runLiveViewToneCDP(t, tab, evaluateScript("window.toneReady", &playing, chromedp.EvalAwaitPromise))
	require.True(t, playing, "source %s must start its running oscillator after the requested gesture", source)
}

func (f *liveViewToneFixture) switchTab(t *testing.T, panel string, index int, wantTab context.Context) {
	t.Helper()
	tabs, _, err := f.manager.ListTabs(panel)
	require.NoError(t, err)
	require.Less(t, index, len(tabs), "requested tab index must exist in the live tab list")
	// The actual browser_tab_action route calls this same contextual switch.
	tab, err := f.manager.SwitchTabContext(context.Background(), panel, tabs[index].ID)
	require.NoError(t, err)
	require.True(t, tab.Active, "product accepted tab switch to index %d", index)
	active, err := f.manager.Session(panel)
	require.NoError(t, err)
	require.Equal(t, chromedp.FromContext(wantTab).Target.TargetID, chromedp.FromContext(active).Target.TargetID)
}

func (f *liveViewToneFixture) startViewer(t *testing.T, panel, viewerID string) liveViewToneViewer {
	t.Helper()
	cs, err := f.manager.EnsureCaptureSessionForPanel(panel, func() (*CaptureSession, error) {
		return NewCaptureSession(f.manager, "audio-source", panel, webrtc.Config{}, func(string, []byte) {}, t.Logf)
	})
	require.NoError(t, err)
	ingest := httptest.NewServer(historyIngestHandler(cs, t.Logf, func(CaptureFrameState) {}))
	t.Cleanup(ingest.Close)
	t.Cleanup(cs.Stop)
	start, cancelStart := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancelStart()
	err = f.manager.live.AttachContext(start, panel, viewerID, nil, nil)
	require.NoError(t, err)
	_, err = cs.Start(start, "ws"+strings.TrimPrefix(ingest.URL, "http")+"/api/v1/browser/capture-ingest")
	require.NoError(t, err, "real Chrome capture starts")
	require.Eventually(t, func() bool { return cs.Stats().VideoPackets > 0 }, 25*time.Second, 100*time.Millisecond,
		"real Chrome picture reaches relay")

	owner, err := TabOwnerSession(viewerID)
	require.NoError(t, err)
	tab, err := f.viewer.Session(sessionKey(f.viewer.BrowsingKey(), owner))
	require.NoError(t, err, "create a viewer-specific target in the other Chrome process")
	runLiveViewToneCDP(t, tab, tabStep(chromedp.Navigate(f.fixtureSite+"/viewer")))
	runLiveViewToneCDP(t, tab, tabStep(chromedp.Click(chromedp.CSS("#listen"))))
	var offer string
	runLiveViewToneCDP(t, tab, evaluateScript("window.viewerOffer", &offer, chromedp.EvalAwaitPromise))
	answer, handle, err := cs.HandleViewerOfferContext(tab, viewerID, offer, cs.AddViewer(viewerID))
	if handle != nil {
		t.Cleanup(func() { cs.CleanupViewerOffer(handle) })
	}
	require.NoError(t, err, "viewer connects through the actual capture relay")
	sdp, err := json.Marshal(answer)
	require.NoError(t, err)
	runLiveViewToneCDP(t, tab, evaluateScript("window.acceptViewerAnswer("+string(sdp)+")", nil, chromedp.EvalAwaitPromise))
	return liveViewToneViewer{tab: tab, answer: answer, capture: cs}
}

func runLiveViewToneCDP(t *testing.T, tab context.Context, actions ...tabAction) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 25*time.Second)
	defer cancel()
	require.NoError(t, runTab(ctx, actions...))
}

type liveViewToneViewer struct {
	tab     context.Context
	answer  string
	capture *CaptureSession
}

func (v liveViewToneViewer) requireTone(t *testing.T, checkpoint string, want, other int) {
	t.Helper()
	var picture int
	due := time.Now().Add(20 * time.Second)
	for time.Now().Before(due) {
		runLiveViewToneCDP(t, v.tab, evaluateScript("window.pictureTone()", &picture))
		if picture == want {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	require.Equal(t, want, picture, "%s: real decoded picture identifies the expected tab", checkpoint)
	var received struct {
		Samples       []struct{ RMS, PeakHz, SeparationDB float64 }
		PeakHz, BinHz float64
	}
	runLiveViewToneCDP(t, v.tab, evaluateScript(fmt.Sprintf("window.analyseTone(%d,%d)", want, other), &received, chromedp.EvalAwaitPromise))
	require.Len(t, received.Samples, 8, "%s: consecutive samples from the same viewer", checkpoint)
	for i, sample := range received.Samples {
		t.Logf("%s sample %d: RMS %.5f, peak %.2f Hz, unwanted tone %.1f dB below", checkpoint, i, sample.RMS, sample.PeakHz, sample.SeparationDB)
		require.Greater(t, sample.RMS, 0.01, "%s sample %d: actual received audio, not silence", checkpoint, i)
		require.Less(t, math.Abs(sample.PeakHz-float64(want)), math.Abs(sample.PeakHz-float64(other)),
			"%s sample %d: strongest frequency must identify the displayed tab, not the other tab", checkpoint, i)
		require.GreaterOrEqual(t, sample.SeparationDB, 20.0, "%s sample %d: other tab's tone must be at least 20 dB weaker", checkpoint, i)
	}
	t.Logf("%s pooled spectrum peak %.2f Hz (bin %.2f Hz)", checkpoint, received.PeakHz, received.BinHz)
	require.InDelta(t, want, received.PeakHz, received.BinHz, "%s: displayed tab has the strongest frequency across the checkpoint", checkpoint)
}

const liveViewToneSource = `<!doctype html><meta charset="utf-8"><style>body{background:%s}</style>
<button id="tone">Start tone</button><script>
const hz = %d;
document.querySelector('#tone').onclick = () => window.toneReady = (async () => {
 const ac = new AudioContext(), oscillator = ac.createOscillator(), gain = ac.createGain();
 oscillator.frequency.value = hz; gain.gain.value = 0.25;
 oscillator.connect(gain).connect(ac.destination);
 window.stopTone = async () => { oscillator.stop(); await ac.close(); };
 oscillator.start(); await ac.resume(); return ac.state === 'running';
})();
</script>`

const liveViewToneReceiver = `<!doctype html><meta charset="utf-8"><button id="listen">Listen</button>
<video autoplay muted playsinline></video><script>
const peer = new RTCPeerConnection(), remote = new MediaStream();
const video = document.querySelector('video');
peer.addTransceiver('video',{direction:'recvonly'}); peer.addTransceiver('audio',{direction:'recvonly'});
peer.ontrack = ev => {
 remote.addTrack(ev.track);
 if (video.srcObject !== remote) video.srcObject = remote;
};
window.acceptViewerAnswer = async sdp => { await peer.setRemoteDescription({type:'answer',sdp}); return true; };
let ac;
document.querySelector('#listen').onclick = () => window.viewerOffer = (async () => {
 ac = new AudioContext(); await ac.resume();
 await peer.setLocalDescription(await peer.createOffer());
 if (peer.iceGatheringState !== 'complete') await new Promise(resolve => {
  const complete = () => { if(peer.iceGatheringState === 'complete') {
   peer.removeEventListener('icegatheringstatechange',complete); resolve();
  }};
  peer.addEventListener('icegatheringstatechange',complete); complete();
 });
 return peer.localDescription.sdp;
})();
const pixel = document.createElement('canvas').getContext('2d',{willReadFrequently:true});
window.pictureTone = () => {
 if (video.readyState < 2) return 0;
 pixel.drawImage(video,video.videoWidth/2,video.videoHeight/2,1,1,0,0,1,1);
 const [r,g,b] = pixel.getImageData(0,0,1,1).data;
 return r-b > 80 ? 440 : b-r > 80 ? 880 : Math.min(r,g,b)>220 ? -1 : 0;
};
window.analyseTone = async (wanted, other) => {
 const [track] = remote.getAudioTracks();
 if (!track || track.readyState !== 'live') throw Error('viewer has no live audio track');
 const input = ac.createMediaStreamSource(new MediaStream([track]));
 const fft = ac.createAnalyser(), quiet = ac.createGain();
 fft.fftSize=16384; fft.smoothingTimeConstant=0; quiet.gain.value=0;
 input.connect(fft).connect(quiet).connect(ac.destination);
 const td=new Float32Array(fft.fftSize), fd=new Float32Array(fft.frequencyBinCount);
 const BinHz=ac.sampleRate/fft.fftSize, samples=[], power=new Float64Array(fd.length);
 const db = hz => {
  const bin=Math.round(hz/BinHz);
  return Math.max(-200,fd[bin-1],fd[bin],fd[bin+1]);
 };
 const strongest = values => {
  let peak=1;
  for(let j=2;j<values.length;j++) if(values[j]>values[peak]) peak=j;
  return peak*BinHz;
 };
 const delay = ms => new Promise(resolve => setTimeout(resolve,ms));
 try {
  // Allow the analyser's first window to fill from the newly presented tab.
  await delay(500);
  for(let i=0;i<8;i++) {
   await delay(100); fft.getFloatTimeDomainData(td); fft.getFloatFrequencyData(fd);
   // Pool linear power to estimate one spectrum per checkpoint, independent
   // of short-window playout jitter. Also return each window's peak and
   // separation: averaging alone could hide a brief return of the wrong tab.
   for(let j=1;j<fd.length;j++) power[j]+=10**(fd[j]/10);
   const RMS=Math.sqrt(td.reduce((sum,x)=>sum+x*x,0)/td.length);
   samples.push({RMS,PeakHz:strongest(fd),SeparationDB:db(wanted)-db(other)});
  }
  return {Samples:samples,PeakHz:strongest(power),BinHz};
 } finally { input.disconnect(); fft.disconnect(); quiet.disconnect(); }
};
</script>`
