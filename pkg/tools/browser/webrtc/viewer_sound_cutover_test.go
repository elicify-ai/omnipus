package webrtc

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

const (
	cutoverControlAudio = "old-tab-control"
	cutoverHeldAudio    = "old-tab-write-in-flight"
	cutoverQueuedAudio  = "old-tab-waits-for-writer-lock"
	cutoverFreshAudio   = "old-tab-arrived-after-selection"
	cutoverBudget       = 4 * time.Second // Fixture deadline, not a cutover latency target.
)

type cutoverWrite struct {
	marker          string
	startedAfterTab bool
	endedAfterTab   bool
	n               int
	err             error
}

type cutoverProbe struct {
	entered chan struct{}
	release chan struct{}
	newTab  chan struct{}
	mu      sync.Mutex
	writes  []cutoverWrite
	viewer  *ViewerHandle
}

func (p *cutoverProbe) NewInterceptor(string) (interceptor.Interceptor, error) {
	return &cutoverAudioInterceptor{probe: p}, nil
}

func (p *cutoverProbe) selected() bool {
	select {
	case <-p.newTab:
		return true
	default:
		return false
	}
}

func (p *cutoverProbe) finished() []cutoverWrite {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]cutoverWrite(nil), p.writes...)
}

type cutoverAudioInterceptor struct {
	interceptor.NoOp
	probe *cutoverProbe
	held  sync.Once
}

func (i *cutoverAudioInterceptor) BindLocalStream(info *interceptor.StreamInfo, down interceptor.RTPWriter) interceptor.RTPWriter {
	if !strings.EqualFold(info.MimeType, pion.MimeTypeOpus) {
		return down
	}
	return interceptor.RTPWriterFunc(func(header *rtp.Header, payload []byte, attrs interceptor.Attributes) (int, error) {
		marker := string(payload)
		startedAfter := i.probe.selected()
		if marker == cutoverHeldAudio {
			// The external write has started. S9a permits this one packet to
			// finish after selection and forbids waiting for its completion.
			i.held.Do(func() { close(i.probe.entered); <-i.probe.release })
		}
		n, err := down.Write(header, payload, attrs)
		if marker != cutoverControlAudio {
			i.probe.mu.Lock()
			i.probe.writes = append(i.probe.writes, cutoverWrite{marker, startedAfter, i.probe.selected(), n, err})
			i.probe.mu.Unlock()
		}
		return n, err
	})
}

func TestViewerCutsOldSoundWithoutWaitingForWriter(t *testing.T) {
	t.Run("one in-flight write may finish but selection never waits", func(t *testing.T) {
		session, probe, send := setupSoundCutover(t)
		var once sync.Once
		unblock := func() { once.Do(func() { close(probe.release) }) }
		defer unblock()
		send(cutoverHeldAudio)
		select {
		case <-probe.entered:
		case <-time.After(cutoverBudget):
			t.Fatal("fixture: A's distinguished packet never entered the transport write")
		}
		selectCutoverTab(t, session, probe)
		before := session.Stats().AudioReceivedPackets
		for range 3 {
			send(cutoverFreshAudio)
		}
		unblock()
		waitForOldAudioToDrain(t, session, before+3)

		writes := probe.finished()
		require.LessOrEqual(t, len(writes), 1, "S9a (b): at most the one A write already in flight may finish; observed %+v", writes)
		if len(writes) == 1 {
			old := writes[0]
			require.Equal(t, cutoverHeldAudio, old.marker, "S9a (b): following packets of A must be dropped")
			require.False(t, old.startedAfterTab, "S9a (b): no new write of old sound may start once B is known")
			require.True(t, old.endedAfterTab, "fixture: completion of the held write occurred after selection")
			require.NoError(t, old.err, "the already-started write retained a working transport")
			require.Positive(t, old.n, "fixture: a successful write sends bytes")
		}
		require.True(t, session.IsViewerCurrent(probe.viewer), "the original viewer remained attached")
	})

	t.Run("old packet already waiting for writer lock is dropped", func(t *testing.T) {
		session, probe, send := setupSoundCutover(t)
		before := session.Stats().AudioReceivedPackets
		baseline := waitingCutoverWriters()
		session.audioForward.mu.Lock()
		var once sync.Once
		unlock := func() { once.Do(session.audioForward.mu.Unlock) }
		defer unlock()

		send(cutoverQueuedAudio)
		require.Eventually(t, func() bool { return waitingCutoverWriters() == baseline+1 },
			cutoverBudget, 10*time.Millisecond, "fixture: old RTP really reached and blocked at the writer lock before B was selected")
		t.Log("old audio reached its writer lock and is held outside the write")
		selectCutoverTab(t, session, probe)
		send(cutoverFreshAudio)
		unlock()
		waitForOldAudioToDrain(t, session, before+2)

		require.Empty(t, probe.finished(), "S9a (c): no old write may begin for the queued or fresh packet after B was selected")
		require.True(t, session.IsViewerCurrent(probe.viewer), "the original viewer remained attached")
	})
}

func selectCutoverTab(t *testing.T, session *Session, probe *cutoverProbe) {
	t.Helper()
	go func() {
		session.ShowSoundOf("tab-B")
		close(probe.newTab)
	}()
	select {
	case <-probe.newTab:
		t.Log("B became known before releasing the old writer")
	case <-time.After(cutoverBudget):
		t.Fatal("S9a (a): selecting B must return while the old writer is still held")
	}
}

func waitForOldAudioToDrain(t *testing.T, session *Session, want int64) {
	t.Helper()
	require.Eventually(t, func() bool { return session.Stats().AudioReceivedPackets == want },
		cutoverBudget, 10*time.Millisecond, "fixture: all controlled old-source packets were processed")
	// The ingress count is marked under the writer lock, before any egress.
	// Acquire that same lock to prove even the last packet finished processing.
	ctx, cancel := context.WithTimeout(t.Context(), cutoverBudget)
	defer cancel()
	require.NoError(t, session.audioForward.mu.LockContext(ctx), "fixture: old writer drains after release")
	session.audioForward.mu.Unlock()
}

func waitingCutoverWriters() int {
	// Media writer contention has no callback. Use the existing runtime-stack
	// test technique to prove the ingest goroutine reached the lock without
	// guessing at sleep duration or adding a hook to the product. Only audio
	// RTP is fed during the hold; the baseline accounts for other goroutines.
	for size := 1 << 20; ; size *= 2 {
		buf := make([]byte, size)
		n := runtime.Stack(buf, true)
		if n == size {
			continue
		}
		waiting := 0
		for _, stack := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(stack, "(*Session).attachIngestTrack(") &&
				strings.Contains(stack, "(*mediaForwarder).write(") &&
				strings.Contains(stack, "(*mediaWriterLock).LockContext(") {
				waiting++
			}
		}
		return waiting
	}
}

func setupSoundCutover(t *testing.T) (*Session, *cutoverProbe, func(string)) {
	t.Helper()
	session, _ := newTestSession(t)
	probe := &cutoverProbe{entered: make(chan struct{}), release: make(chan struct{}), newTab: make(chan struct{})}
	t.Cleanup(func() {
		select {
		case <-probe.release:
		default:
			close(probe.release)
		}
	})
	engine := &pion.MediaEngine{}
	require.NoError(t, engine.RegisterDefaultCodecs())
	registry := &interceptor.Registry{}
	require.NoError(t, registerViewerInterceptors(engine, registry))
	registry.Add(probe)
	var settings pion.SettingEngine
	settings.SetIncludeLoopbackCandidate(true)
	session.apiViewer = pion.NewAPI(pion.WithMediaEngine(engine), pion.WithInterceptorRegistry(registry), pion.WithSettingEngine(settings))

	session.ShowSoundOf("tab-A")
	video, audio := startFirstAnswerAudioIngest(t, session, true, 1, "tab-A")
	picture := []byte{0x10, 0x00, 0x9d, 0x01, 0x2a, 0x20, 0x00, 0x20, 0x00}
	for seq, end := uint16(1), time.Now().Add(cutoverBudget); session.Stats().VideoPackets == 0 && time.Now().Before(end); seq++ {
		writeFirstAnswerTestRTP(t, video, seq, 3000, picture)
		time.Sleep(20 * time.Millisecond)
	}
	require.Positive(t, session.Stats().VideoPackets, "fixture: A's picture reached the relay")
	viewer, offer := viewerRequestOffer(t, session)
	type packet struct {
		body string
		err  error
	}
	heard := make(chan packet, 1)
	viewer.OnTrack(func(track *pion.TrackRemote, _ *pion.RTPReceiver) {
		if track.Kind() != pion.RTPCodecTypeAudio {
			return
		}
		pkt, _, err := track.ReadRTP()
		if err != nil {
			heard <- packet{err: err}
			return
		}
		heard <- packet{body: string(pkt.Payload)}
	})
	answer, handle, err := session.HandleViewerOfferHandleContext(t.Context(), "cutover-viewer", offer)
	require.NoError(t, err)
	require.NoError(t, viewer.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer}))
	attached, ok := handle.(*ViewerHandle)
	require.True(t, ok && attached != nil, "fixture: this viewer owns a relay attachment")
	probe.viewer = attached
	relayPeer := attached.pc
	require.Eventually(t, func() bool {
		return viewer.ConnectionState() == pion.PeerConnectionStateConnected && relayPeer.ConnectionState() == pion.PeerConnectionStateConnected
	}, cutoverBudget, 10*time.Millisecond, "fixture: both sides of the viewer transport are connected")
	var seq uint16
	send := func(marker string) {
		seq++
		writeFirstAnswerTestRTP(t, audio, seq, 960, []byte(marker))
	}
	send(cutoverControlAudio)
	select {
	case packet := <-heard:
		require.NoError(t, packet.err, "fixture: real viewer read the control packet")
		require.Equal(t, cutoverControlAudio, packet.body, "fixture: real viewer received A's sound")
	case <-time.After(cutoverBudget):
		t.Fatal("fixture: real viewer never received A's control packet")
	}
	return session, probe, send
}

// Returning to the first tab starts a new capture of it. Its sound must pass
// from that feed's first packet, even though the last whole picture sent was
// the other tab's.
func TestViewerGetsReturnedTabSoundFromItsFirstPacket(t *testing.T) {
	session, _ := newTestSession(t)

	const (
		firstTab         = "tab-A"
		secondTab        = "tab-B"
		returnedPrefix   = "tab-a-returned-audio"
		phaseBudget      = 4 * time.Second
		withheldDuration = 750 * time.Millisecond
	)
	pictureA, pictureB := []byte{0x10, 0x00, 0x00, 'A'}, []byte{0x10, 0x00, 0x00, 'B'}
	audioA, audioB := []byte("tab-a-first-audio"), []byte("tab-b-audio")

	// First tab shown: its picture and sound reach the viewer.
	session.ShowSoundOf(firstTab)
	firstVideo, firstAudio := startFirstAnswerAudioIngest(t, session, true, 1, firstTab)
	var firstFrame, firstSound uint16
	pumpFirst := func() {
		firstFrame++
		firstSound++
		writeFirstAnswerTestRTP(t, firstVideo, firstFrame, 3000, pictureA)
		writeFirstAnswerTestRTP(t, firstAudio, firstSound, 960, audioA)
	}
	for end := time.Now().Add(phaseBudget); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		pumpFirst()
		if stats := session.Stats(); stats.VideoPackets > 0 && stats.AudioPackets > 0 {
			break
		}
	}
	require.Positive(t, session.Stats().VideoPackets, "fixture: first tab's picture reached the relay")
	require.Positive(t, session.Stats().AudioPackets, "fixture: first tab's audio reached the relay")

	viewer, offer := viewerRequestOffer(t, session)
	seen, readFailures, handle := attachRecordingViewer(t, session, viewer, offer, "returned-tab-viewer")
	var heardA, sawA bool
	for end := time.Now().Add(phaseBudget); (!heardA || !sawA) && time.Now().Before(end); {
		pumpFirst()
		select {
		case p := <-seen:
			heardA = heardA || (p.kind == pion.RTPCodecTypeAudio && p.body == string(audioA))
			sawA = sawA || (p.kind == pion.RTPCodecTypeVideo && p.body == string(pictureA))
		case err := <-readFailures:
			t.Fatalf("first-tab control: viewer RTP read: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	require.True(t, heardA && sawA, "instrument control: viewer got the first tab's picture and sound")

	// Switch to the second tab and send its picture, so the last whole picture
	// sent belongs to the second tab.
	session.ShowSoundOf(secondTab)
	secondVideo, secondAudio := startFirstAnswerAudioIngest(t, session, true, 2, secondTab)
	var secondFrame, secondSound uint16
	pumpSecond := func() {
		secondFrame++
		secondSound++
		writeFirstAnswerTestRTP(t, secondVideo, secondFrame, 3000, pictureB)
		writeFirstAnswerTestRTP(t, secondAudio, secondSound, 960, audioB)
	}
	var sawB, heardB bool
	for end := time.Now().Add(phaseBudget); (!sawB || !heardB) && time.Now().Before(end); {
		pumpSecond()
		select {
		case p := <-seen:
			sawB = sawB || (p.kind == pion.RTPCodecTypeVideo && p.body == string(pictureB))
			heardB = heardB || (p.kind == pion.RTPCodecTypeAudio && p.body == string(audioB))
		case err := <-readFailures:
			t.Fatalf("second-tab control: viewer RTP read: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	require.True(t, sawB && heardB, "instrument control: viewer got the second tab's picture and sound")

	// Drain packets already in flight before the next switch, so only packets
	// sent after ShowSoundOf are judged below.
	settle := time.NewTimer(100 * time.Millisecond)
	for draining := true; draining; {
		select {
		case <-seen:
		case err := <-readFailures:
			t.Fatalf("before returning to first tab: viewer RTP read: %v", err)
		case <-settle.C:
			draining = false
		}
	}

	// Return to the first tab. The tab just left must not pass sound now, even
	// though no picture of the returned tab has come yet.
	session.ShowSoundOf(firstTab)
	var secondStale int
	for range 3 {
		secondSound++
		writeFirstAnswerTestRTP(t, secondAudio, secondSound, 960, audioB)
		select {
		case p := <-seen:
			if p.kind == pion.RTPCodecTypeAudio && p.body == string(audioB) {
				secondStale++
			}
		case err := <-readFailures:
			t.Fatalf("old tab after returning: viewer RTP read: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	require.Zero(t, secondStale, "the previous tab's sound must stop with ShowSoundOf before the returned tab's picture arrives")

	// A new feed of the first tab starts; its picture is withheld while its
	// sound begins.
	returnedVideo, returnedAudio := startFirstAnswerAudioIngest(t, session, true, 3, firstTab)
	var returnedSound uint16
	var heardReturned []int
	var returnedSeqs []uint16
	recordReturned := func(p seenRTP) {
		if p.kind != pion.RTPCodecTypeAudio {
			return
		}
		if n, ok := numberedSoundNumber(returnedPrefix, p.body); ok {
			heardReturned = append(heardReturned, n)
			returnedSeqs = append(returnedSeqs, p.seq)
			return
		}
		if p.body == string(audioB) {
			secondStale++
		}
	}
	pumpReturnedSound := func() {
		returnedSound++
		writeFirstAnswerTestRTP(t, returnedAudio, returnedSound, 960, numberedSoundPayload(returnedPrefix, int(returnedSound)))
	}
	for end := time.Now().Add(withheldDuration); time.Now().Before(end); {
		pumpReturnedSound()
		tick := time.NewTimer(20 * time.Millisecond)
	withheld:
		for {
			select {
			case p := <-seen:
				recordReturned(p)
			case err := <-readFailures:
				tick.Stop()
				t.Fatalf("returned-tab withheld picture: viewer RTP read: %v", err)
			case <-tick.C:
				break withheld
			}
		}
	}
	drainDeadline := time.Now().Add(time.Second)
	for len(heardReturned) < int(returnedSound) && time.Now().Before(drainDeadline) {
		select {
		case p := <-seen:
			recordReturned(p)
		case err := <-readFailures:
			t.Fatalf("returned-tab withheld picture: viewer RTP read: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	require.Equal(t, contiguousNumbers(1, int(returnedSound)), heardReturned,
		"returning to the first tab must pass its new feed's sound from packet 1 while its picture is withheld")
	require.Zero(t, secondStale, "no sound of the other tab may pass after returning to the first tab")

	// The returned tab's picture arrives and its sound continues without a gap.
	var returnedFrame uint16
	var sawReturnedPicture bool
	recordReturnedWithPicture := func(p seenRTP) {
		if p.kind == pion.RTPCodecTypeVideo && p.body == string(pictureA) {
			sawReturnedPicture = true
		}
		recordReturned(p)
	}
	for end := time.Now().Add(2 * time.Second); (!sawReturnedPicture || len(heardReturned) < int(returnedSound)) && time.Now().Before(end); {
		returnedFrame++
		writeFirstAnswerTestRTP(t, returnedVideo, returnedFrame, 3000, pictureA)
		pumpReturnedSound()
		tick := time.NewTimer(20 * time.Millisecond)
	withReturnedPicture:
		for {
			select {
			case p := <-seen:
				recordReturnedWithPicture(p)
			case err := <-readFailures:
				tick.Stop()
				t.Fatalf("returned-tab picture: viewer RTP read: %v", err)
			case <-tick.C:
				break withReturnedPicture
			}
		}
	}
	drainDeadline = time.Now().Add(time.Second)
	for len(heardReturned) < int(returnedSound) && time.Now().Before(drainDeadline) {
		select {
		case p := <-seen:
			recordReturnedWithPicture(p)
		case err := <-readFailures:
			t.Fatalf("returned-tab picture: viewer RTP read: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	require.True(t, sawReturnedPicture, "the returned tab's new picture reached the viewer")
	require.Equal(t, contiguousNumbers(1, int(returnedSound)), heardReturned,
		"returning to the first tab must pass every sound packet of its new feed from number 1 without a gap")
	for i := 1; i < len(returnedSeqs); i++ {
		require.Equal(t, returnedSeqs[i-1]+1, returnedSeqs[i], "returned-tab sound RTP sequence numbers have no gap at packet %d", i+1)
	}
	require.Zero(t, secondStale, "no sound of the other tab may pass after returning to the first tab")
	require.True(t, session.IsViewerCurrent(handle), "no viewer replacement hid stale audio")
}
