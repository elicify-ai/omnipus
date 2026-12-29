package webrtc

// In-package unit tests for viewer track readiness. The viewer leg has no
// renegotiation; its first answer must reserve sound even when the source
// has not sent any. These tests drive the wait loop; real offers and delayed
// RTP are covered in viewer_first_answer_audio_test.go.

import (
	"testing"
	"time"

	pion "github.com/pion/webrtc/v4"
)

func newTestTrack(t *testing.T, kind string) *pion.TrackLocalStaticRTP {
	t.Helper()
	caps := pion.RTPCodecCapability{MimeType: pion.MimeTypeVP8, ClockRate: 90000}
	if kind == "audio" {
		caps = pion.RTPCodecCapability{MimeType: pion.MimeTypeOpus, ClockRate: 48000, Channels: 2}
	}
	tr, err := pion.NewTrackLocalStaticRTP(caps, kind, "omnipus-browser")
	if err != nil {
		t.Fatalf("NewTrackLocalStaticRTP(%s): %v", kind, err)
	}
	return tr
}

// setLiveTrack installs a shared local track for kind AND marks it as fed by a
// live ingest attachment. Issue #674 made waitForTracks treat a track with no
// live feed as ABSENT (see videoFeedID's doc comment in session.go), so a test
// that only assigned the pointer would be asserting against a state production
// can no longer reach — attachIngestTrack always sets both together. Caller
// must NOT hold s.mu.
func setLiveTrack(t *testing.T, s *Session, kind string) {
	t.Helper()
	tr := newTestTrack(t, kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	feedID := s.feedSeq.Add(1)
	if kind == "audio" {
		s.audioTrack, s.audioFeedID = tr, feedID
		return
	}
	s.videoTrack, s.videoFeedID = tr, feedID
}

func TestWaitForTracksBothPresentReturnsImmediately(t *testing.T) {
	s := NewSession(Config{}, nil, nil)
	t.Cleanup(func() { _ = s.Close() })
	setLiveTrack(t, s, "video")
	setLiveTrack(t, s, "audio")

	start := time.Now()
	v, a, ok := s.waitForTracks(time.Second)
	if !ok || v == nil || a == nil {
		t.Fatalf("waitForTracks = (v=%v a=%v ok=%v), want both tracks", v != nil, a != nil, ok)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("waitForTracks took %s with both tracks already present, want immediate", elapsed)
	}
}

func TestWaitForTracksReturnsTheOriginalReservedAudioTrack(t *testing.T) {
	// This is track identity, not delayed source delivery. The real peers in
	// TestViewerFirstAnswerReservesAudioBeforeIngestSendsIt verify that audio
	// arriving after the first answer is forwarded on the original connection.
	s := NewSession(Config{}, nil, nil)
	t.Cleanup(func() { _ = s.Close() })
	s.mu.Lock()
	reserved := s.audioTrack
	s.mu.Unlock()
	if reserved == nil {
		t.Fatal("new session has no outgoing audio track before ingest")
	}
	setLiveTrack(t, s, "video")

	v, a, ok := s.waitForTracks(time.Second)
	if !ok || v == nil {
		t.Fatalf("waitForTracks = (v=%v ok=%v), want video present", v != nil, ok)
	}
	if a != reserved {
		t.Fatalf("waitForTracks audio = %p, want original reserved track %p", a, reserved)
	}
}

func TestWaitForTracksReservesAudioWithoutWaitingForIngest(t *testing.T) {
	s := NewSession(Config{}, nil, nil)
	t.Cleanup(func() { _ = s.Close() })
	setLiveTrack(t, s, "video") // No audio ingest runs at all in this case.

	start := time.Now()
	v, a, ok := s.waitForTracks(time.Second)
	if !ok || v == nil || a == nil {
		t.Fatalf("waitForTracks = (v=%v a=%v ok=%v), want both tracks ready with only live video ingest", v != nil, a != nil, ok)
	}
	if got := a.Codec().MimeType; got != pion.MimeTypeOpus {
		t.Errorf("reserved track codec = %s, want %s", got, pion.MimeTypeOpus)
	}
	// Same scheduler margin as the both-ready case. It does not permit the
	// retired two-second grace or a wait for this call's one-second timeout.
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("waitForTracks took %s with live video and no source audio, want immediate readiness", elapsed)
	}
}

func TestWaitForTracksNoVideoTimesOut(t *testing.T) {
	s := NewSession(Config{}, nil, nil)
	t.Cleanup(func() { _ = s.Close() })

	_, _, ok := s.waitForTracks(200 * time.Millisecond)
	if ok {
		t.Fatal("waitForTracks = ok with no ingest video track, want timeout (ok=false)")
	}
}

// TestWaitForTracksSurvivesObservedProductionColdStartLatency pins the exact
// real-world timing captured live on uat-omnipus, 2026-07-28 (DEBUG-level
// relay logs, two independent capture-session cycles): with a warm
// encoder/Chrome, ICE connected and the audio track's first RTP packet
// arrived in under 1s, but the VIDEO track's first RTP packet consistently
// arrived ~5.0-5.2s later (VP8 software-encoder warm-up/first-keyframe
// latency) — landing almost exactly on the boundary of the THEN-5s
// waitForTracksTimeout and losing the race on both observed cycles.
//
// This test proves the mechanism, not just restates the incident: it drives
// the REAL waitForTracks against a simulated video-arrival delay matched to
// the observed latency (using a conservative 5.2s, slightly past the
// observed ~5.0-5.1s, so this test does not itself sit on a knife's edge)
// and asserts:
//  1. the OLD 5s timeout would have lost this exact race (ok=false) —
//     reproducing the production symptom under test, so a future reader can
//     see the failure this fix closes without needing the live logs; and
//  2. the CURRENT waitForTracksTimeout constant wins it comfortably
//     (ok=true, video track returned) — so a future regression that shrinks
//     waitForTracksTimeout back toward the observed latency (or below it)
//     fails this test loudly instead of silently reintroducing the outage.
func TestWaitForTracksSurvivesObservedProductionColdStartLatency(t *testing.T) {
	const observedVideoArrivalDelay = 5200 * time.Millisecond
	const oldProductionTimeout = 5 * time.Second

	newSessionWithDelayedVideo := func(t *testing.T) *Session {
		t.Helper()
		s := NewSession(Config{}, nil, nil)
		t.Cleanup(func() { _ = s.Close() })
		go func() {
			time.Sleep(observedVideoArrivalDelay)
			setLiveTrack(t, s, "video")
		}()
		return s
	}

	t.Run("old 5s production timeout lost this exact race", func(t *testing.T) {
		s := newSessionWithDelayedVideo(t)
		_, _, ok := s.waitForTracks(oldProductionTimeout)
		if ok {
			t.Fatal("waitForTracks = ok against the OLD 5s timeout with a 5.2s video-arrival delay, " +
				"want timeout (ok=false) — this is supposed to reproduce the pre-fix production failure")
		}
	})

	t.Run("current waitForTracksTimeout wins the same race with margin", func(t *testing.T) {
		if waitForTracksTimeout <= observedVideoArrivalDelay {
			t.Fatalf(
				"waitForTracksTimeout (%s) has regressed to at or below the observed production "+
					"video-arrival latency (%s) — this WILL reproduce the 2026-07-28 outage, "+
					"see this const's doc comment in ingest.go before shrinking it",
				waitForTracksTimeout, observedVideoArrivalDelay,
			)
		}
		s := newSessionWithDelayedVideo(t)
		v, _, ok := s.waitForTracks(waitForTracksTimeout)
		if !ok || v == nil {
			t.Fatalf("waitForTracks = (v=%v ok=%v) against the current %s timeout with a %s video-arrival "+
				"delay, want ok=true with a video track", v != nil, ok, waitForTracksTimeout, observedVideoArrivalDelay)
		}
	})
}
