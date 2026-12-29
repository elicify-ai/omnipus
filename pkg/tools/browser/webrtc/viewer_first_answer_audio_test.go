package webrtc

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pion/rtp"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

func TestViewerFirstAnswerReservesAudioBeforeIngestSendsIt(t *testing.T) {
	// The source still releases sound three seconds after video, independent
	// of when the viewer gets its first answer. The relay has no audio grace.
	t.Run("audio arrives three seconds after video", func(t *testing.T) { checkViewerFirstAnswerAudio(t, true, false) })
	t.Run("audio never arrives", func(t *testing.T) { checkViewerFirstAnswerAudio(t, false, false) })
	t.Run("new capture picture arrives before new capture audio", func(t *testing.T) { checkViewerFirstAnswerAudio(t, true, true) })
}

func checkViewerFirstAnswerAudio(t *testing.T, late, restart bool) {
	t.Helper()
	session, _ := newTestSession(t)
	viewer, offer := viewerRequestOffer(t, session)
	const probeBudget = 8 * time.Second
	const target = "live-tab"
	generation := uint64(1)
	vp8Picture := []byte{0x10, 0x00, 0x9d, 0x01, 0x2a, 0x20, 0x00, 0x20, 0x00}
	if restart {
		oldPicture, oldSound := startFirstAnswerAudioIngest(t, session, true, generation, target)
		var seq uint16
		deadline := time.Now().Add(probeBudget)
		for time.Now().Before(deadline) {
			seq++
			writeFirstAnswerTestRTP(t, oldPicture, seq, 3000, vp8Picture)
			writeFirstAnswerTestRTP(t, oldSound, seq, 960, []byte("previous-capture-audio"))
			if stats := session.Stats(); stats.VideoPackets > 0 && stats.AudioPackets > 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		stats := session.Stats()
		require.Positive(t, stats.VideoPackets, "the previous capture really carried a picture")
		require.Positive(t, stats.AudioPackets, "the previous capture really carried audio")
		generation++
	}
	picture, sound := startFirstAnswerAudioIngest(t, session, late, generation, target)
	var frame, sample uint16
	// Deliberately distinctive transport payload; the real Chrome tests cover
	// codec decoding and audible signal. Never accept old or placeholder audio.
	audioMarker := []byte("late-ingest-audio-payload")
	sendPicture := func() {
		frame++
		writeFirstAnswerTestRTP(t, picture, frame, 3000, vp8Picture)
	}
	deadline := time.Now().Add(probeBudget)
	var currentPicture bool
	for time.Now().Before(deadline) {
		sendPicture()
		time.Sleep(20 * time.Millisecond)
		gotGeneration, gotTarget, _, ok := session.CurrentVideoBoundary()
		if ok && gotGeneration == generation && gotTarget == target {
			currentPicture = true
			break
		}
	}
	require.True(t, currentPicture, "the current capture's own picture reached the relay before the viewer offers")
	lateAt := time.Now().Add(3 * time.Second)
	audioBefore := session.Stats().AudioPackets
	if !restart {
		require.Zero(t, audioBefore, "no source audio has been sent yet")
	}

	seenVideo, seenAudio := make(chan struct{}, 1), make(chan struct{}, 1)
	readErr := make(chan error, 2)
	viewer.OnTrack(func(track *pion.TrackRemote, _ *pion.RTPReceiver) {
		for {
			pkt, _, err := track.ReadRTP()
			if err != nil {
				readErr <- err
				return
			}
			if track.Kind() == pion.RTPCodecTypeVideo {
				seenVideo <- struct{}{}
				return
			}
			if track.Kind() == pion.RTPCodecTypeAudio && bytes.Equal(pkt.Payload, audioMarker) {
				seenAudio <- struct{}{}
				return
			}
		}
	})

	type result struct {
		description string
		handle      any
		at          time.Time
		err         error
	}
	answers := make(chan result, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	go func() {
		defer close(done)
		description, handle, err := session.HandleViewerOfferHandleContext(ctx, "audio-viewer", offer)
		answers <- result{description: description, handle: handle, at: time.Now(), err: err}
	}()

	ticks := time.NewTicker(20 * time.Millisecond)
	defer ticks.Stop()
	timeout := time.NewTimer(probeBudget)
	defer timeout.Stop()
	var first *result
	var receivedPicture, receivedLatePayload bool
	for first == nil || !receivedPicture || (late && !receivedLatePayload) {
		select {
		case answer := <-answers:
			require.NoError(t, answer.err, "the relay must answer the first viewer offer")
			first = &answer
			if late && !answer.at.Before(lateAt) {
				t.Error("S3: the first answer waited for ingest audio instead of already carrying an audio sender")
			}
			sdp := pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer.description}
			assertFirstAnswerAudioSender(t, &sdp)
			require.NoError(t, viewer.SetRemoteDescription(sdp), "first answer must establish this viewer")
		case <-ticks.C:
			sendPicture()
			if late && !time.Now().Before(lateAt) {
				sample++
				writeFirstAnswerTestRTP(t, sound, sample, 960, audioMarker)
			}
		case <-seenVideo:
			receivedPicture = true
		case <-seenAudio:
			receivedLatePayload = true
		case err := <-readErr:
			t.Fatalf("viewer RTP read before proof completed: %v", err)
		case <-timeout.C:
			require.NotNil(t, first, "S3: no answer to the first offer")
			require.True(t, receivedPicture, "fixture: no picture on the first viewer connection")
			require.Greater(t, session.Stats().AudioPackets, audioBefore, "fixture: current capture's delayed audio did not reach the relay")
			t.Fatal("S3: late ingest audio never reached the connection established by the first answer")
		}
	}
	require.True(t, session.IsViewerCurrent(first.handle), "the original viewer remains registered without another offer")
	if !late {
		require.Zero(t, session.Stats().AudioPackets, "never-audio arm must not accidentally send audio")
	}
}

func assertFirstAnswerAudioSender(t *testing.T, answer *pion.SessionDescription) {
	t.Helper()
	description, err := answer.Unmarshal()
	require.NoError(t, err, "parse the relay's actual first SDP answer")
	senders := 0
	for _, media := range description.MediaDescriptions {
		if media.MediaName.Media != "audio" || media.MediaName.Port.Value == 0 {
			continue
		}
		_, sendOnly := media.Attribute("sendonly")
		_, sendRecv := media.Attribute("sendrecv")
		// A send direction by itself can be advertised with no bound track.
		// The receiving peer needs an actual MediaStream/track identity.
		msid, _ := media.Attribute("msid")
		if (sendOnly || sendRecv) && len(strings.Fields(msid)) == 2 {
			senders++
		}
	}
	if senders != 1 {
		t.Errorf("S3: first answer has %d sending audio sections, want exactly 1 even before ingest audio", senders)
	}
}

func writeFirstAnswerTestRTP(t *testing.T, track *pion.TrackLocalStaticRTP, seq uint16, stride uint32, payload []byte) {
	t.Helper()
	require.NoError(t, track.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, Marker: true,
		SequenceNumber: seq, Timestamp: uint32(seq) * stride}, Payload: payload}))
}

func startFirstAnswerAudioIngest(t *testing.T, session *Session, withAudio bool, generation uint64, target string) (*pion.TrackLocalStaticRTP, *pion.TrackLocalStaticRTP) {
	t.Helper()
	encoder := newNegotiatingPC(t, session)
	picture := newTestTrack(t, "video")
	_, err := encoder.AddTrack(picture)
	require.NoError(t, err)
	var sound *pion.TrackLocalStaticRTP
	if withAudio {
		sound = newTestTrack(t, "audio")
		_, err = encoder.AddTrack(sound)
		require.NoError(t, err)
	}
	offer, err := encoder.CreateOffer(nil)
	require.NoError(t, err)
	gathered := pion.GatheringCompletePromise(encoder)
	require.NoError(t, encoder.SetLocalDescription(offer))
	select {
	case <-gathered:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture: ingest candidate gathering did not complete")
	}
	answer, err := session.HandleIngestOfferForGeneration(encoder.LocalDescription().SDP, generation, target)
	require.NoError(t, err)
	require.NoError(t, encoder.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeAnswer, SDP: answer}))
	require.Eventually(t, func() bool { return encoder.ConnectionState() == pion.PeerConnectionStateConnected },
		8*time.Second, 10*time.Millisecond, "fixture ingest peer connects")
	return picture, sound
}
