package browser

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/captureext"
	"github.com/stretchr/testify/require"
)

const disableHostAudio = "--disable-audio-output"
const muteAllChromeAudio = "--mute-audio"

func TestLiveViewManagedAudioFlags(t *testing.T) {
	for _, headless := range []bool{false, true} {
		args := managedExecAllocatorOpts(BrowserConfig{Headless: headless, ProfileDir: t.TempDir(), ExtensionID: captureext.ExtensionID}, "160").Args
		count := 0
		for _, arg := range args {
			if arg == disableHostAudio {
				count++
			}
			if arg == muteAllChromeAudio || strings.HasPrefix(arg, muteAllChromeAudio+"=") {
				t.Errorf("T5: managed Chrome (headless=%t) must never be given --mute-audio; it silences capture", headless)
			}
		}
		if count != 1 {
			t.Errorf("T5: managed Chrome (headless=%t) got %d --disable-audio-output launch arguments, want exactly 1", headless, count)
		}
	}
}

func TestLiveViewChromeHostSound(t *testing.T) {
	skipBrowserInCI(t)
	chrome := requireBrowserOrFail(t)
	t.Run("external Chrome keeps its own launch arguments and host output", func(t *testing.T) {
		checkExternalChromeHostSound(t, chrome)
	})
	t.Run("no speaker PCM with switch while viewer still hears tone", func(t *testing.T) {
		plain := probeChromeHostSound(t, chrome, false)
		require.Greater(t, plain, 0.02, "T5 positive control: plain Chrome produced a 440 Hz signal at the ALSA stand-in")
		// Run only after the control validates the stand-in on this machine.
		disabled := probeChromeHostSound(t, chrome, true)
		require.Zero(t, disabled, "T5: Chrome with --disable-audio-output wrote no speaker audio; viewer still received 440 Hz")
	})
}

func probeChromeHostSound(t *testing.T, chrome string, disable bool) float64 {
	t.Helper()
	alsa, pcm := newHostAudioStandIn(t)
	label := fmt.Sprintf("speaker-route-disable-%t", disable)
	f := newLiveViewToneFixtureWithSource(t, chrome, label, func(extDir string) *BrowserCoordinator {
		home := t.TempDir()
		cfg := BrowserConfig{Enabled: true, Headless: true, PageTimeout: 30 * time.Second,
			ProfileDir: filepath.Join(home, "profile"), ExecPath: chrome, TrustPathChrome: true,
			ExtensionDir: extDir, ExtensionID: captureext.ExtensionID}
		coord := NewBrowserCoordinator(home, cfg)
		t.Cleanup(coord.Shutdown)
		coord.pipeLauncher = func(ctx context.Context, exe string, cfg pipeLaunchConfig) (*pipeLaunchResult, error) {
			// Two independent experimental arms, even after the product starts
			// adding this switch. The launch-policy test above does not edit argv.
			cfg.args = slices.DeleteFunc(slices.Clone(cfg.args), func(arg string) bool { return arg == disableHostAudio })
			cfg.args = append(cfg.args, "--alsa-output-device=default")
			cfg.env = append(cfg.env, "ALSA_CONFIG_PATH="+alsa)
			if disable {
				cfg.args = append(cfg.args, disableHostAudio)
			}
			return launchManagedPipe(ctx, exe, cfg)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		require.NoError(t, coord.ensureLaunched(ctx), "T5 stand-in: Chrome starts")
		return coord
	})
	panel := f.manager.OperatorSessionID()
	if !disable {
		source := f.startTone(t, panel, "a")
		time.Sleep(800 * time.Millisecond)
		runLiveViewToneCDP(t, source, evaluateScript("window.stopTone()", nil, chromedp.EvalAwaitPromise))
	} else {
		// Start capture while the source plays, then prove the receiver decodes
		// the waveform despite the same source producing no ALSA bytes.
		source := f.startTone(t, panel, "a")
		const viewerID = "quiet-host-viewer"
		viewer := f.startViewer(t, panel, viewerID)
		viewer.requireTone(t, "T5 disabled host: capture remains audible", 440, 880)
		// Close the live view while A keeps playing, then open a fresh tab in
		// the same managed browser. A is now the non-shown tab and B never
		// participated in capture. Neither may write to the stand-in.
		f.manager.Live().Detach(panel, viewerID)
		viewer.capture.Stop()
		opened, err := f.manager.OpenTab(panel)
		require.NoError(t, err, "T5: open a new tab after the live view closes")
		require.Equal(t, 1, opened.Index, "T5: later tab is separate from the previously captured tab")
		later := f.startTone(t, panel, "b")
		time.Sleep(800 * time.Millisecond)
		runLiveViewToneCDP(t, later, evaluateScript("window.stopTone()", nil, chromedp.EvalAwaitPromise))
		runLiveViewToneCDP(t, source, evaluateScript("window.stopTone()", nil, chromedp.EvalAwaitPromise))
		t.Log("T5 disabled stand-in: the original tab and the later 880 Hz tab played after the view closed")
	}
	coord := f.manager.coordinator
	f.manager.Shutdown()
	coord.Shutdown()
	if disable {
		got, err := os.Stat(pcm)
		if errors.Is(err, os.ErrNotExist) {
			t.Log("T5 disabled stand-in: no PCM file")
			return 0
		}
		require.NoError(t, err, "T5 inspect disabled stand-in output")
		t.Logf("T5 disabled stand-in: %d PCM bytes", got.Size())
		return float64(got.Size())
	}
	return standInTonePeak(t, pcm)
}

// The forced default device and file→null arrangement are taken from the
// positive-control measurement. They are a digital stand-in, not speakers.
func newHostAudioStandIn(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	cfg, pcm := filepath.Join(dir, "alsa.conf"), filepath.Join(dir, "speaker.raw")
	require.NoError(t, os.WriteFile(cfg, []byte(fmt.Sprintf(`pcm.probe_null { type null }
pcm.probe_file {
 type file
 slave.pcm "probe_null"
 file %q
 format "raw"
 truncate false
}
pcm.!default {
 type plug
 slave { pcm "probe_file" format S16_LE rate 48000 channels 1 }
 route_policy "average"
 hint { show on description "Test output" }
}
`, pcm)), 0600))
	return cfg, pcm
}

func standInTonePeak(t *testing.T, pcm string) float64 {
	t.Helper()
	f, err := os.Open(pcm)
	require.NoError(t, err, "T5 speaker stand-in positive control wrote PCM")
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	// Use a short window near the middle, not startup or teardown padding.
	info, err := f.Stat()
	require.NoError(t, err)
	require.Greater(t, info.Size(), int64(19200), "T5 stand-in contains more than a tenth second of 48kHz mono PCM")
	var frame [9600]byte
	_, err = f.ReadAt(frame[:], info.Size()/4*2)
	require.NoError(t, err)
	var sine, cosine float64
	for i := 0; i < len(frame)/2; i++ {
		x := float64(int16(binary.LittleEndian.Uint16(frame[i*2:]))) / 32768
		phase := 2 * math.Pi * 440 * float64(i) / 48000
		sine += x * math.Sin(phase)
		cosine += x * math.Cos(phase)
	}
	peak := math.Hypot(sine, cosine) / float64(len(frame)/4)
	t.Logf("T5 stand-in positive control: PCM bytes=%d, 440 Hz peak=%.6f", info.Size(), peak)
	return peak
}

func checkExternalChromeHostSound(t *testing.T, chrome string) {
	t.Helper()
	alsa, pcm := newHostAudioStandIn(t)
	profile := t.TempDir()
	// The fixture is the browser's owner. Its argv is deliberately independent
	// of product managed flags; the product receives only the browser CDP URL.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--no-sandbox", "--no-first-run",
		"--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1", "--user-data-dir="+profile,
		"--alsa-output-device=default", "about:blank")
	cmd.Env = append(os.Environ(), "ALSA_CONFIG_PATH="+alsa)
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = io.Discard, io.Discard, 2*time.Second
	require.NoError(t, cmd.Start(), "T5 fixture: start independent external Chrome")
	defer func() {
		// Check non-teardown failures instead of treating every process error
		// as expected once the test cancels its context.
		killErr := cmd.Process.Kill()
		cancel()
		if killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
			t.Errorf("T5 fixture: stop external Chrome: %v", killErr)
		}
		waitErr := cmd.Wait()
		if waitErr == nil {
			return
		}
		var exit *exec.ExitError
		if killErr == nil && errors.As(waitErr, &exit) {
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGKILL {
				return // the fixture's own stop above
			}
		}
		t.Errorf("T5 fixture: unexpected external Chrome exit: %v", waitErr)
	}()
	var endpoint string
	for end := time.Now().Add(20 * time.Second); endpoint == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		data, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		require.NoError(t, err)
		port, suffix, ok := strings.Cut(strings.TrimSpace(string(data)), "\n")
		if ok && strings.HasPrefix(suffix, "/devtools/browser/") {
			endpoint = "ws://127.0.0.1:" + port + suffix
		}
	}
	require.NotEmpty(t, endpoint, "T5 fixture: external browser published its own CDP endpoint")
	procArgs := fmt.Sprintf("/proc/%d/cmdline", cmd.Process.Pid)
	before, err := os.ReadFile(procArgs)
	require.NoError(t, err)
	mgr, err := NewBrowserManager(BrowserConfig{Enabled: true, CDPURL: endpoint, PageTimeout: 30 * time.Second}, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	defer mgr.Shutdown()
	mgr.pipeLauncherFn = func(context.Context, string, pipeLaunchConfig) (*pipeLaunchResult, error) {
		t.Error("T5: attaching to a browser owned by a person must not launch Chrome")
		return nil, errors.New("unexpected Chrome launch instead of external attachment")
	}
	tab, err := mgr.Session("external-sound")
	require.NoError(t, err, "T5: product attaches to existing Chrome")
	// Serve locally to avoid any dependency on network audio or the gateway.
	runLiveViewToneCDP(t, tab, evaluateScript(fmt.Sprintf("document.open(); document.write(%q); document.close()", fmt.Sprintf(liveViewToneSource, "#d02020", 440)), nil))
	startLiveViewTone(t, tab, "external A")
	time.Sleep(800 * time.Millisecond)
	runLiveViewToneCDP(t, tab, evaluateScript("window.stopTone()", nil, chromedp.EvalAwaitPromise))
	mgr.Shutdown()
	after, err := os.ReadFile(procArgs)
	require.NoError(t, err, "T5: product detach did not kill a user's browser")
	require.Equal(t, before, after, "T5: remote attachment leaves personal Chrome argv unchanged")
	require.NotContains(t, strings.Split(string(after), "\x00"), disableHostAudio)
	require.NotContains(t, strings.Split(string(after), "\x00"), muteAllChromeAudio)
	require.Greater(t, standInTonePeak(t, pcm), 0.02, "T5: external Chrome still outputs 440 Hz after product attachment")
}
