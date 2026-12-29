package webrtc

import (
	"testing"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

// The relay sees the same replacement boundary for switch and open. The
// browser test covers the distinct commands and their decoded pictures.
func TestViewerDoesNotGetNewTabSoundBeforeNewTabPicture(t *testing.T) {
	session, _ := newTestSession(t)
	viewer, offer := viewerRequestOffer(t, session)
	oldVideo, oldAudio := startFirstAnswerAudioIngest(t, session, true, 1, "old-tab")
	// Use distinct RTP payloads, not decoder output: media ordering is observed
	// by one actual receiver, and never inferred from packet counts at ingest.
	pictureA, pictureB := []byte{0x10, 0x00, 0x00, 'A'}, []byte{0x10, 0x00, 0x00, 'B'}
	audioA, audioB := []byte("old-tab-audio"), []byte("new-tab-audio")
	var frame, sound uint16
	pumpOld := func() {
		frame++
		sound++
		writeFirstAnswerTestRTP(t, oldVideo, frame, 3000, pictureA)
		writeFirstAnswerTestRTP(t, oldAudio, sound, 960, audioA)
	}
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		pumpOld()
		if stats := session.Stats(); stats.VideoPackets > 0 && stats.AudioPackets > 0 {
			break
		}
	}
	require.Positive(t, session.Stats().VideoPackets, "T9 fixture: old picture linked")
	require.Positive(t, session.Stats().AudioPackets, "T9 fixture: old audio linked")

	type packet struct {
		kind pion.RTPCodecType
		body string
	}
	seen := make(chan packet, 256)
	readFailures := make(chan error, 2)
	done := make(chan struct{})
	defer close(done)
	viewer.OnTrack(func(track *pion.TrackRemote, _ *pion.RTPReceiver) {
		for {
			pkt, _, err := track.ReadRTP()
			if err != nil {
				select {
				case readFailures <- err:
				case <-done:
				}
				return
			}
			select {
			case seen <- packet{track.Kind(), string(pkt.Payload)}:
			case <-done:
				return
			}
		}
	})
	answer, handle, err := session.HandleViewerOfferHandleContext(t.Context(), "ordered-viewer", offer)
	require.NoError(t, err, "T9: answer the only viewer offer")
	require.NoError(t, viewer.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer}))

	var heardA, sawA bool
	for end := time.Now().Add(4 * time.Second); (!heardA || !sawA) && time.Now().Before(end); {
		pumpOld()
		select {
		case p := <-seen:
			heardA = heardA || (p.kind == pion.RTPCodecTypeAudio && p.body == string(audioA))
			sawA = sawA || (p.kind == pion.RTPCodecTypeVideo && p.body == string(pictureA))
		case err := <-readFailures:
			t.Fatalf("T9 old-tab positive control: viewer RTP read: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	require.True(t, heardA && sawA, "T9 instrument control: receiver got old tab's picture and audio")

	newVideo, newAudio := startFirstAnswerAudioIngest(t, session, true, 2, "new-tab")
	before := session.Stats().AudioReceivedPackets
	var newSound, newFrame uint16
	pumpNewAudio := func() {
		newSound++
		writeFirstAnswerTestRTP(t, newAudio, newSound, 960, audioB)
	}
	// A deliberately withheld picture is an ordering probe, not a race
	// between goroutines recording audio/video arrival at the same instant.
	var premature int
	for end := time.Now().Add(750 * time.Millisecond); time.Now().Before(end); {
		pumpNewAudio()
		tick := time.NewTimer(20 * time.Millisecond)
	drain:
		for {
			select {
			case p := <-seen:
				if p.kind == pion.RTPCodecTypeAudio && p.body == string(audioB) {
					premature++
				}
			case err := <-readFailures:
				tick.Stop()
				t.Fatalf("T9 during tab replacement: viewer RTP read: %v", err)
			case <-tick.C:
				break drain
			}
		}
	}
	t.Logf("T9 withheld-picture phase: new audio ingress delta=%d, receiver premature new audio=%d", session.Stats().AudioReceivedPackets-before, premature)
	if premature != 0 {
		t.Errorf("T9: receiver got %d new-tab audio packets while its picture was deliberately withheld, want 0", premature)
	}

	var sawB, heardB bool
	var stale int
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		newFrame++
		writeFirstAnswerTestRTP(t, newVideo, newFrame, 3000, pictureB)
		pumpNewAudio()
		tick := time.NewTimer(20 * time.Millisecond)
	drainAfterPicture:
		for {
			select {
			case p := <-seen:
				if p.kind == pion.RTPCodecTypeVideo && p.body == string(pictureB) {
					sawB = true
				}
				if sawB && p.kind == pion.RTPCodecTypeAudio {
					heardB = heardB || p.body == string(audioB)
					if p.body == string(audioA) {
						stale++
					}
				}
			case err := <-readFailures:
				tick.Stop()
				t.Fatalf("T9 during tab replacement: viewer RTP read: %v", err)
			case <-tick.C:
				break drainAfterPicture
			}
		}
	}
	require.True(t, sawB && heardB, "T9 instrument control: original viewer got the new picture and its own audio")
	require.Zero(t, stale, "T9: no old-tab audio after the first new picture")
	require.True(t, session.IsViewerCurrent(handle), "T9: no viewer replacement hid stale audio")
}
