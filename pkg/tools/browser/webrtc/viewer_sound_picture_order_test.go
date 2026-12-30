package webrtc

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

type seenRTP struct {
	kind pion.RTPCodecType
	body string
	seq  uint16
}

// attachRecordingViewer answers the viewer offer and records every RTP packet
// the real viewer receives, in arrival sequence.
func attachRecordingViewer(t *testing.T, session *Session, viewer *pion.PeerConnection, offer, viewerID string) (<-chan seenRTP, <-chan error, any) {
	t.Helper()
	seen := make(chan seenRTP, 1024)
	readFailures := make(chan error, 2)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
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
			case seen <- seenRTP{kind: track.Kind(), body: string(pkt.Payload), seq: pkt.SequenceNumber}:
			case <-done:
				return
			}
		}
	})
	answer, handle, err := session.HandleViewerOfferHandleContext(t.Context(), viewerID, offer)
	require.NoError(t, err, "answer the only viewer offer")
	require.NoError(t, viewer.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer}))
	return seen, readFailures, handle
}

func numberedSoundPayload(prefix string, n int) []byte {
	return []byte(fmt.Sprintf("%s-%d", prefix, n))
}

func numberedSoundNumber(prefix, body string) (int, bool) {
	rest, ok := strings.CutPrefix(body, prefix+"-")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return 0, false
	}
	return n, true
}

func contiguousNumbers(from, to int) []int {
	out := make([]int, 0, to-from+1)
	for n := from; n <= to; n++ {
		out = append(out, n)
	}
	return out
}

// The relay sees the same replacement boundary for switch and open. The
// browser test covers the distinct commands and their decoded pictures.
func TestViewerGetsNewTabSoundFromItsFirstPacket(t *testing.T) {
	session, _ := newTestSession(t)
	session.ShowSoundOf("old-tab")
	viewer, offer := viewerRequestOffer(t, session)
	oldVideo, oldAudio := startFirstAnswerAudioIngest(t, session, true, 1, "old-tab")
	// Use distinct RTP payloads, not decoder output: media ordering is observed
	// by one actual receiver, and never inferred from packet counts at ingest.
	pictureA, pictureB := []byte{0x10, 0x00, 0x00, 'A'}, []byte{0x10, 0x00, 0x00, 'B'}
	audioA := []byte("old-tab-audio")
	const (
		newAudioPrefix = "new-tab-audio"
		lateMark       = 80
	)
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

	seen, readFailures, handle := attachRecordingViewer(t, session, viewer, offer, "ordered-viewer")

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

	// Let packets already in flight arrive before the switch, so only sound
	// sent after ShowSoundOf is judged below.
	settle := time.NewTimer(100 * time.Millisecond)
	for draining := true; draining; {
		select {
		case <-seen:
		case err := <-readFailures:
			t.Fatalf("T9 before tab switch: viewer RTP read: %v", err)
		case <-settle.C:
			draining = false
		}
	}
	// The product names the newly shown tab before its new capture attaches.
	session.ShowSoundOf("new-tab")
	var oldAfterSwitch int
	for range 3 {
		sound++
		writeFirstAnswerTestRTP(t, oldAudio, sound, 960, audioA)
		select {
		case p := <-seen:
			if p.kind == pion.RTPCodecTypeAudio && p.body == string(audioA) {
				oldAfterSwitch++
			}
		case err := <-readFailures:
			t.Fatalf("T9 after tab switch: viewer RTP read: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	require.Zero(t, oldAfterSwitch, "T9: old-tab sound stops with ShowSoundOf before the new tab's picture arrives")

	newVideo, newAudio := startFirstAnswerAudioIngest(t, session, true, 2, "new-tab")
	before := session.Stats().AudioReceivedPackets
	var newSound, newFrame uint16
	var heardNew []int
	var newSeqs []uint16
	recordNewSound := func(p seenRTP) {
		if p.kind != pion.RTPCodecTypeAudio {
			return
		}
		if n, ok := numberedSoundNumber(newAudioPrefix, p.body); ok {
			heardNew = append(heardNew, n)
			newSeqs = append(newSeqs, p.seq)
		}
	}
	pumpNewAudio := func() {
		newSound++
		writeFirstAnswerTestRTP(t, newAudio, newSound, 960, numberedSoundPayload(newAudioPrefix, int(newSound)))
	}
	// A deliberately withheld picture is an ordering probe, not a race
	// between goroutines recording audio/video arrival at the same instant.
	for end := time.Now().Add(750 * time.Millisecond); time.Now().Before(end); {
		pumpNewAudio()
		tick := time.NewTimer(20 * time.Millisecond)
	drain:
		for {
			select {
			case p := <-seen:
				recordNewSound(p)
			case err := <-readFailures:
				tick.Stop()
				t.Fatalf("T9 during tab replacement: viewer RTP read: %v", err)
			case <-tick.C:
				break drain
			}
		}
	}
	// Let the last pumped packets arrive before judging the sequence.
	drainDeadline := time.Now().Add(1 * time.Second)
	for len(heardNew) < int(newSound) && time.Now().Before(drainDeadline) {
		select {
		case p := <-seen:
			recordNewSound(p)
		case err := <-readFailures:
			t.Fatalf("T9 during tab replacement: viewer RTP read: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Logf("T9 withheld-picture phase: new audio ingress delta=%d, sent=%d, receiver heard=%d", session.Stats().AudioReceivedPackets-before, newSound, len(heardNew))
	require.Equal(t, contiguousNumbers(1, int(newSound)), heardNew,
		"T9: while the new picture is withheld the receiver must get every new-tab sound packet from number 1, in sequence and without a gap")

	var sawB, heardB bool
	var stale int
	recordAfterPicture := func(p seenRTP) {
		if p.kind == pion.RTPCodecTypeVideo && p.body == string(pictureB) {
			sawB = true
		}
		if p.kind == pion.RTPCodecTypeAudio {
			recordNewSound(p)
		}
		if sawB && p.kind == pion.RTPCodecTypeAudio {
			if _, ok := numberedSoundNumber(newAudioPrefix, p.body); ok {
				heardB = true
			}
			if p.body == string(audioA) {
				stale++
			}
		}
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		newFrame++
		writeFirstAnswerTestRTP(t, newVideo, newFrame, 3000, pictureB)
		pumpNewAudio()
		tick := time.NewTimer(20 * time.Millisecond)
	drainAfterPicture:
		for {
			select {
			case p := <-seen:
				recordAfterPicture(p)
			case err := <-readFailures:
				tick.Stop()
				t.Fatalf("T9 during tab replacement: viewer RTP read: %v", err)
			case <-tick.C:
				break drainAfterPicture
			}
		}
	}
	drainDeadline = time.Now().Add(1 * time.Second)
	for len(heardNew) < int(newSound) && time.Now().Before(drainDeadline) {
		select {
		case p := <-seen:
			recordAfterPicture(p)
		case err := <-readFailures:
			t.Fatalf("T9 during tab replacement: viewer RTP read: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	require.True(t, sawB && heardB, "T9 instrument control: original viewer got the new picture and its own audio")
	require.Zero(t, stale, "T9: no old-tab audio after the first new picture")
	require.GreaterOrEqual(t, int(newSound), lateMark, "T9 fixture: the post-picture phase sent past the late mark")
	require.Contains(t, heardNew, lateMark, "T9: the receiver heard late new-tab sound packet %d", lateMark)
	require.Equal(t, contiguousNumbers(1, int(newSound)), heardNew,
		"T9: every new-tab sound packet reached the receiver from number 1, before and after its picture")
	for i := 1; i < len(newSeqs); i++ {
		require.Equal(t, newSeqs[i-1]+1, newSeqs[i], "T9: new-tab sound RTP sequence numbers have no gap at packet %d", i+1)
	}
	require.True(t, session.IsViewerCurrent(handle), "T9: no viewer replacement hid stale audio")
}

func TestSoundGateUnknownShownTabAndUnnamedOffer(t *testing.T) {
	session, _ := newTestSession(t)
	t.Run("unknown shown tab admits every named tab", func(t *testing.T) {
		require.True(t, session.sound.open("A"), "unknown shown tab admits A")
		require.True(t, session.sound.open("B"), "unknown shown tab admits B")
	})
	session.ShowSoundOf("A")
	t.Run("unnamed offer passes with a known shown tab", func(t *testing.T) {
		require.True(t, session.sound.open(""), "an offer without a tab name passes")
	})
	t.Run("known shown tab admits only that tab", func(t *testing.T) {
		require.True(t, session.sound.open("A"), "the shown tab admits its own sound")
		require.False(t, session.sound.open("B"), "another named tab does not pass")
	})
}
