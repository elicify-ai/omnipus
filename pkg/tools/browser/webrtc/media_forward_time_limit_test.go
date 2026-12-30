package webrtc

import (
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

// Expected values in this file come from the media forwarder contract: when a
// new recording starts after a pause, the outgoing packet time advances by the
// real pause (one tick of rounding allowed per pause), capped at one hour for
// both audio (48,000 Hz) and video (90,000 Hz). The cap keeps a very long pause
// from wrapping or jumping by half of the 32-bit time range.

const (
	mediaForwardAudioClockRate = 48000
	mediaForwardVideoClockRate = 90000
	mediaForwardTimeLimit      = time.Hour
	serialHalfRange            = uint32(0x80000000)
)

func writeCaptured(t *testing.T, f *mediaForwarder, feed int64, seq uint16, ts uint32, at time.Time) rtp.Packet {
	t.Helper()
	var got rtp.Packet
	accepted, err := f.write(feed, &rtp.Packet{Header: rtp.Header{SequenceNumber: seq, Timestamp: ts}}, at, func(p *rtp.Packet) error {
		got = *p
		return nil
	})
	if !accepted || err != nil {
		t.Fatalf("feed %d write seq=%d ts=%d: accepted=%v err=%v", feed, seq, ts, accepted, err)
	}
	return got
}

// forwardOverPause sends the tail of an old recording, starts a new recording,
// and writes its first packet after the real pause.
func forwardOverPause(t *testing.T, clockRate uint32, pause time.Duration) (oldLast, newFirst rtp.Packet) {
	t.Helper()
	var f mediaForwarder
	base := time.Unix(1700000000, 0)
	f.begin(1, clockRate)
	writeCaptured(t, &f, 1, 99, 1000, base.Add(-20*time.Millisecond))
	oldLast = writeCaptured(t, &f, 1, 100, 1960, base)
	f.begin(2, clockRate)
	newFirst = writeCaptured(t, &f, 2, 5000, 4000, base.Add(pause))
	return oldLast, newFirst
}

func exactPauseTicks(pause time.Duration, clockRate uint32) uint32 {
	return uint32(pause.Nanoseconds() * int64(clockRate) / int64(time.Second))
}

func TestMediaForwardPauseAdvancesPacketTimeByRealPause(t *testing.T) {
	pauses := []struct {
		name  string
		pause time.Duration
	}{
		{"half_second", 500 * time.Millisecond},
		{"one_second", time.Second},
		{"one_point_nine_seconds", 1900 * time.Millisecond},
		{"three_seconds", 3 * time.Second},
		{"ten_seconds", 10 * time.Second},
		{"ten_minutes", 10 * time.Minute},
	}
	rates := []struct {
		name string
		rate uint32
	}{
		{"audio_48000", mediaForwardAudioClockRate},
		{"video_90000", mediaForwardVideoClockRate},
	}
	for _, r := range rates {
		for _, tc := range pauses {
			t.Run(r.name+"/"+tc.name, func(t *testing.T) {
				oldLast, newFirst := forwardOverPause(t, r.rate, tc.pause)
				step := newFirst.Timestamp - oldLast.Timestamp
				want := exactPauseTicks(tc.pause, r.rate)
				diff := int64(step) - int64(want)
				if diff < -1 || diff > 1 {
					t.Fatalf("clockRate=%d pause=%s: packet time advanced %d ticks, want %d ticks (one rounding step allowed)",
						r.rate, tc.pause, step, want)
				}
			})
		}
	}
}

func TestMediaForwardRepeatedLongPausesDoNotDrift(t *testing.T) {
	const pauses = 8
	const pauseLen = 1900 * time.Millisecond
	const soundBetween = 100 * time.Millisecond
	for _, rate := range []struct {
		name string
		rate uint32
	}{
		{"audio_48000", mediaForwardAudioClockRate},
		{"video_90000", mediaForwardVideoClockRate},
	} {
		t.Run(rate.name, func(t *testing.T) {
			var f mediaForwarder
			at := time.Unix(1700000000, 0)
			f.begin(1, rate.rate)
			first := writeCaptured(t, &f, 1, 1, 1000, at)
			prev := first
			totalReal := time.Duration(0)
			feed := int64(1)
			for i := 0; i < pauses; i++ {
				feed++
				f.begin(feed, rate.rate)
				at = at.Add(pauseLen)
				totalReal += pauseLen
				firstNew := writeCaptured(t, &f, feed, uint16(100+i), uint32(4000+i*1000), at)
				if step := firstNew.Timestamp - prev.Timestamp; step == 0 || step >= serialHalfRange {
					t.Fatalf("pause %d: new packet time step=%d is not forward from %d to %d", i, step, prev.Timestamp, firstNew.Timestamp)
				}
				prev = firstNew
				at = at.Add(soundBetween)
				totalReal += soundBetween
				soundIn := uint32(4000+i*1000) + exactPauseTicks(soundBetween, rate.rate)
				sound := writeCaptured(t, &f, feed, uint16(200+i), soundIn, at)
				if step := sound.Timestamp - prev.Timestamp; step != exactPauseTicks(soundBetween, rate.rate) {
					t.Fatalf("pause %d: sound inside recording advanced %d ticks, want %d", i, step, exactPauseTicks(soundBetween, rate.rate))
				}
				prev = sound
			}
			observed := prev.Timestamp - first.Timestamp
			want := exactPauseTicks(totalReal, rate.rate)
			diff := int64(observed) - int64(want)
			if diff < -pauses || diff > pauses {
				t.Fatalf("after %d long pauses packet time moved %d ticks (%s), want %d ticks (%s), drift %d ticks exceeds %d rounding steps",
					pauses, observed, time.Duration(int64(observed))*time.Second/time.Duration(rate.rate), want, totalReal, diff, pauses)
			}
		})
	}
}

func TestMediaForwardPauseTimeLimitIsOneHour(t *testing.T) {
	pauses := []struct {
		name  string
		pause time.Duration
	}{
		{"exactly_one_hour", time.Hour},
		{"one_hour_plus_a_little", time.Hour + time.Second},
		{"thirteen_hours", 13 * time.Hour},
		{"thirty_hours", 30 * time.Hour},
	}
	for _, rate := range []struct {
		name string
		rate uint32
	}{
		{"audio_48000", mediaForwardAudioClockRate},
		{"video_90000", mediaForwardVideoClockRate},
	} {
		for _, tc := range pauses {
			t.Run(rate.name+"/"+tc.name, func(t *testing.T) {
				oldLast, newFirst := forwardOverPause(t, rate.rate, tc.pause)
				step := newFirst.Timestamp - oldLast.Timestamp
				limitTicks := exactPauseTicks(mediaForwardTimeLimit, rate.rate)
				if step == 0 || step >= serialHalfRange {
					t.Fatalf("clockRate=%d pause=%s: first new packet not newer than last old one: old=%d new=%d step=%d",
						rate.rate, tc.pause, oldLast.Timestamp, newFirst.Timestamp, step)
				}
				if step > limitTicks {
					t.Fatalf("clockRate=%d pause=%s: step %d ticks exceeds one-hour limit %d ticks",
						rate.rate, tc.pause, step, limitTicks)
				}
				if diff := int64(step) - int64(limitTicks); diff < -1 {
					t.Fatalf("clockRate=%d pause=%s: step %d ticks is below one-hour limit %d ticks (missing %d ticks)",
						rate.rate, tc.pause, step, limitTicks, -diff)
				}
			})
		}
	}
}

func TestMediaForwardSenderReportUsesPauseOffset(t *testing.T) {
	pauses := []struct {
		name  string
		pause time.Duration
	}{
		{"one_point_nine_seconds", 1900 * time.Millisecond},
		{"ten_minutes", 10 * time.Minute},
		{"thirty_hours", 30 * time.Hour},
	}
	for _, rate := range []struct {
		name string
		rate uint32
	}{
		{"audio_48000", mediaForwardAudioClockRate},
		{"video_90000", mediaForwardVideoClockRate},
	} {
		for _, tc := range pauses {
			t.Run(rate.name+"/"+tc.name, func(t *testing.T) {
				var f mediaForwarder
				base := time.Unix(1700000000, 0)
				f.begin(1, rate.rate)
				writeCaptured(t, &f, 1, 1, 1000, base.Add(-20*time.Millisecond))
				oldLast := writeCaptured(t, &f, 1, 2, 1960, base)
				f.begin(2, rate.rate)
				newFirst := writeCaptured(t, &f, 2, 5000, 4000, base.Add(tc.pause))
				if step := newFirst.Timestamp - oldLast.Timestamp; step == 0 || step >= serialHalfRange {
					t.Fatalf("packet across pause not forward: old=%d new=%d", oldLast.Timestamp, newFirst.Timestamp)
				}
				const reportLead = uint32(3000) // a later source timestamp in the same new recording
				srIn := &rtcp.SenderReport{RTPTime: 4000 + reportLead, NTPTime: 99, SSRC: 7}
				var got *rtcp.SenderReport
				if !f.senderReport(2, srIn, func(r *rtcp.SenderReport) { got = r }) || got == nil {
					t.Fatal("sender report of current recording rejected")
				}
				packetShift := newFirst.Timestamp - 4000
				reportShift := got.RTPTime - srIn.RTPTime
				if reportShift != packetShift {
					t.Fatalf("clockRate=%d pause=%s: sender report time moved %d ticks but packets moved %d ticks",
						rate.rate, tc.pause, reportShift, packetShift)
				}
				if want := newFirst.Timestamp + reportLead; got.RTPTime != want {
					t.Fatalf("clockRate=%d pause=%s: sender report time=%d want %d", rate.rate, tc.pause, got.RTPTime, want)
				}
				if srIn.RTPTime != 4000+reportLead {
					t.Fatal("source sender report was mutated")
				}
			})
		}
	}
}

func TestMediaForwardSequenceNumbersContinuousOverPause(t *testing.T) {
	for _, rate := range []struct {
		name string
		rate uint32
	}{
		{"audio_48000", mediaForwardAudioClockRate},
		{"video_90000", mediaForwardVideoClockRate},
	} {
		t.Run(rate.name, func(t *testing.T) {
			var f mediaForwarder
			base := time.Unix(1700000000, 0)
			f.begin(1, rate.rate)
			a := writeCaptured(t, &f, 1, 100, 1000, base)
			b := writeCaptured(t, &f, 1, 101, 1960, base.Add(20*time.Millisecond))
			f.begin(2, rate.rate)
			pauseEnd := base.Add(20*time.Millisecond + 1900*time.Millisecond)
			c := writeCaptured(t, &f, 2, 5000, 4000, pauseEnd)
			d := writeCaptured(t, &f, 2, 5001, 4960, pauseEnd.Add(20*time.Millisecond))
			for _, step := range []struct {
				name     string
				from, to uint16
			}{
				{"inside old recording", a.SequenceNumber, b.SequenceNumber},
				{"over the pause", b.SequenceNumber, c.SequenceNumber},
				{"inside new recording", c.SequenceNumber, d.SequenceNumber},
			} {
				if gap := step.to - step.from; gap != 1 {
					t.Fatalf("%s: sequence %d -> %d leaves a gap of %d (want consecutive)", step.name, step.from, step.to, gap)
				}
			}
		})
	}
}

func TestMediaForwardBackwardOrStoppedClockKeepsMinimalStep(t *testing.T) {
	pauses := []struct {
		name  string
		pause time.Duration
	}{
		{"clock_goes_backwards", -time.Second},
		{"clock_stands_still", 0},
		{"clock_backwards_an_hour", -time.Hour},
	}
	for _, rate := range []struct {
		name string
		rate uint32
	}{
		{"audio_48000", mediaForwardAudioClockRate},
		{"video_90000", mediaForwardVideoClockRate},
	} {
		for _, tc := range pauses {
			t.Run(rate.name+"/"+tc.name, func(t *testing.T) {
				oldLast, newFirst := forwardOverPause(t, rate.rate, tc.pause)
				step := newFirst.Timestamp - oldLast.Timestamp
				if step == 0 || step >= serialHalfRange {
					t.Fatalf("clockRate=%d pause=%s: step=%d must be at least 1 and never negative (old=%d new=%d)",
						rate.rate, tc.pause, step, oldLast.Timestamp, newFirst.Timestamp)
				}
			})
		}
	}
}
