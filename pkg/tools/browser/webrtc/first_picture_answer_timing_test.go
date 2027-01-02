package webrtc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/pion/stun/v3"
	pion "github.com/pion/webrtc/v4"
)

const (
	// Use a documentation address distinct from any host candidate. The
	// test reads it from SDP; neither peer sends traffic to that address.
	firstPictureMappedIP   = "203.0.113.42"
	firstPictureMappedPort = 45678
	firstPictureLateReply  = 800 * time.Millisecond
	// The 1 s grace window is distinguished from 0 s, 0.5 s, and 5 s.
	firstPictureMinGrace = 750 * time.Millisecond
	firstPictureMaxGrace = 3 * time.Second
)

func TestFirstPictureAnswerIncludesAvailableAddressesWithoutExtraWait(t *testing.T) {
	for _, leg := range []string{"viewer", "input"} {
		t.Run(leg, func(t *testing.T) {
			for i, tc := range []struct {
				name   string
				delay  time.Duration
				silent bool
			}{
				{name: "fast_lookup_returns_mapped_address_promptly"},
				{name: "dead_server_returns_host_answer_after_grace", silent: true},
				{name: "reply_at_800ms_is_in_answer", delay: firstPictureLateReply},
			} {
				t.Run(tc.name, func(t *testing.T) {
					testFirstPictureAnswer(t, leg, 53000+i, tc.silent, tc.delay)
				})
			}
			t.Run("stalled_lookup_returns_host_answer_after_grace", func(t *testing.T) {
				testFirstPictureStalledLookup(t, leg)
			})
		})
	}
}

type firstPictureSTUNExchange struct {
	request, reply time.Time
	err            error
}

func startFirstPictureSTUN(t *testing.T, silent bool, delay time.Duration) (string, <-chan firstPictureSTUNExchange) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("SETUP: bind loopback address server: %v", err)
	}
	result := make(chan firstPictureSTUNExchange, 1)
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		if err := conn.Close(); err != nil {
			t.Errorf("SETUP: close loopback address server: %v", err)
		}
		<-done
	})
	go func() {
		defer close(done)
		var buf [1500]byte
		n, from, err := conn.ReadFromUDP(buf[:])
		x := firstPictureSTUNExchange{request: time.Now(), err: err}
		defer func() { result <- x }()
		if err != nil {
			return
		}
		var request stun.Message
		if err := stun.Decode(buf[:n], &request); err != nil {
			x.err = fmt.Errorf("decode binding request: %w", err)
			return
		}
		if request.Type != stun.BindingRequest {
			x.err = fmt.Errorf("message type = %v, want binding request", request.Type)
			return
		}
		if silent {
			return // Leave the socket open without sending any response.
		}
		if delay != 0 {
			timer := time.NewTimer(time.Until(x.request.Add(delay)))
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-stop:
				x.err = errors.New("address server stopped before scheduled reply")
				return
			}
		}
		reply, err := stun.Build(stun.BindingSuccess, stun.NewTransactionIDSetter(request.TransactionID),
			stun.XORMappedAddress{IP: net.ParseIP(firstPictureMappedIP), Port: firstPictureMappedPort})
		if err != nil {
			x.err = fmt.Errorf("make binding reply: %w", err)
			return
		}
		// Record before the write so a fast answer cannot precede this marker.
		x.reply = time.Now()
		_, x.err = conn.WriteToUDP(reply.Raw, from)
	}()
	return "stun:" + conn.LocalAddr().String(), result
}

// The candidate diagnostics are only a clock marker. The returned answer,
// including the candidate type, IP and port, is checked independently.
type firstPictureHostClock struct {
	prefix string
	seen   chan time.Time
}

func (c firstPictureHostClock) Write(p []byte) (int, error) {
	c.note(string(p))
	return len(p), nil
}

func (c firstPictureHostClock) note(line string) {
	if strings.Contains(line, c.prefix) && strings.Contains(line, " typ host") {
		select {
		case c.seen <- time.Now():
		default:
		}
	}
}

func firstPictureAnswerCall(t *testing.T, leg string, peerID int, cfg Config, clock *firstPictureHostClock) func(context.Context) (string, error) {
	t.Helper()
	s := NewSession(cfg, nil, func(format string, args ...any) { clock.note(fmt.Sprintf(format, args...)) })
	t.Cleanup(func() { _ = s.Close() })
	if leg == "viewer" {
		clock.prefix = "ice-diag viewer local candidate"
		setLiveTrack(t, s, "video")
		setLiveTrack(t, s, "audio")
		offer := makeFirstPictureOffer(t, s, leg)
		parent, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		return func(ctx context.Context) (string, error) {
			answer, _, err := s.HandleViewerOfferHandleRequest(ctx, parent, 1, "viewer", offer)
			return answer, err
		}
	}

	// Input diagnostics are written to slog. These subtests intentionally
	// are not parallel; restore the logger after closing the dedicated peer.
	clock.prefix = fmt.Sprintf("[input-%d] ice-diag input local candidate", peerID)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, clock), nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	peer := NewDedicatedInputPeer(context.Background(), cfg, peerID, 0, func(context.Context, generated.BrowserInputFrame) {}, nil, nil)
	t.Cleanup(peer.Close)
	offer := makeFirstPictureOffer(t, s, leg)
	return func(ctx context.Context) (string, error) { return peer.Answer(ctx, offer) }
}

func makeFirstPictureOffer(t *testing.T, s *Session, leg string) string {
	t.Helper()
	client, err := s.buildPeerConnection(s.api, false) // Host-only offer; only the answering leg talks to STUN.
	if err != nil {
		t.Fatalf("SETUP: create %s offer peer: %v", leg, err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if leg == "viewer" {
		for _, kind := range []pion.RTPCodecType{pion.RTPCodecTypeVideo, pion.RTPCodecTypeAudio} {
			if _, err := client.AddTransceiverFromKind(kind, pion.RTPTransceiverInit{Direction: pion.RTPTransceiverDirectionRecvonly}); err != nil {
				t.Fatalf("SETUP: add receive-only %s: %v", kind, err)
			}
		}
	} else {
		protocol := InputBinaryProtocol
		if _, err := client.CreateDataChannel("input-reliable", &pion.DataChannelInit{Protocol: &protocol}); err != nil {
			t.Fatalf("SETUP: create reliable channel: %v", err)
		}
		ordered, retries := false, uint16(0)
		if _, err := client.CreateDataChannel("input-hover", &pion.DataChannelInit{Ordered: &ordered, MaxRetransmits: &retries, Protocol: &protocol}); err != nil {
			t.Fatalf("SETUP: create hover channel: %v", err)
		}
	}
	offer, err := client.CreateOffer(nil)
	if err != nil {
		t.Fatalf("SETUP: create %s offer: %v", leg, err)
	}
	gathered := pion.GatheringCompletePromise(client)
	if err := client.SetLocalDescription(offer); err != nil {
		t.Fatalf("SETUP: apply %s offer: %v", leg, err)
	}
	select {
	case <-gathered:
	case <-time.After(5 * time.Second):
		t.Fatalf("SETUP: %s offer did not finish local gathering", leg)
	}
	local := client.LocalDescription()
	if local == nil || local.SDP == "" {
		t.Fatalf("SETUP: %s offer has no local SDP", leg)
	}
	return local.SDP
}

func testFirstPictureAnswer(t *testing.T, leg string, peerID int, silent bool, delay time.Duration) {
	t.Helper()
	url, exchanges := startFirstPictureSTUN(t, silent, delay)
	clock := firstPictureHostClock{seen: make(chan time.Time, 1)}
	answer := firstPictureAnswerCall(t, leg, peerID, Config{StunServer: url}, &clock)
	// This deadline only cleans up a broken negotiation; it is not the
	// expected latency. In particular it leaves the old five-second path live.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sdp, err := answer(ctx)
	answered := time.Now()
	var x firstPictureSTUNExchange
	select {
	case x = <-exchanges:
	case <-time.After(2 * time.Second):
		t.Fatal("SETUP: no binding request reached the loopback address server")
	}
	if x.err != nil {
		t.Fatalf("SETUP: loopback address exchange: %v", x.err)
	}
	if err != nil {
		t.Fatalf("%s answer failed after reaching the address server: %v", leg, err)
	}
	host, mapped := firstPictureAnswerCandidates(sdp)
	if !host {
		t.Error("answer did not contain a host candidate")
	}
	if mapped != !silent {
		t.Errorf("answer has server-reflexive candidate %s:%d = %t, want %t", firstPictureMappedIP, firstPictureMappedPort, mapped, !silent)
	}
	if silent || delay != 0 {
		firstHost := awaitFirstPictureHost(t, clock)
		if silent {
			requireFirstPictureGrace(t, "dead address server", firstHost, answered)
		} else if elapsed := x.reply.Sub(firstHost); elapsed < 650*time.Millisecond || elapsed >= time.Second || x.reply.Sub(x.request) < delay {
			// Reject the fixture if scheduling moved the reply outside the
			// interval that distinguishes a 0.5 s grace from 1 s.
			t.Fatalf("SETUP: scheduled 800ms reply missed the grace window: %s after first host, %s after request", elapsed, x.reply.Sub(x.request))
		}
	}
	if !silent && delay == 0 {
		// The fast reply should end the wait, not start a fixed 1 s hold.
		if elapsed := answered.Sub(x.reply); elapsed < 0 || elapsed >= 800*time.Millisecond {
			t.Errorf("fast address server: answer arrived %s after binding reply, want less than 800ms", elapsed)
		}
	}
}

// Keep the resolution blocked until the fixture releases it, regardless of
// the test machine's system DNS retry/deadline settings.
type firstPictureStalledDNSConn struct{ net.Conn }

func (firstPictureStalledDNSConn) SetDeadline(time.Time) error { return nil }

func testFirstPictureStalledLookup(t *testing.T, leg string) {
	t.Helper()
	const isolatedDNS = "OMNIPUS_TEST_FIRST_PICTURE_ISOLATE_DNS"
	const ranLookup = "observed controlled STUN name lookup while preparing answer"
	if os.Getenv(isolatedDNS) == "" {
		// Run only this row in a child test binary. The parent waits and does
		// no negotiation. The resolver override never enters the suite process.
		binary, err := os.Executable()
		if err != nil {
			t.Fatalf("SETUP: locate test binary: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		pattern := "^TestFirstPictureAnswerIncludesAvailableAddressesWithoutExtraWait$/^" + leg + "$/^stalled_lookup_returns_host_answer_after_grace$"
		cmd := exec.CommandContext(ctx, binary, "-test.run="+pattern, "-test.v")
		cmd.Env = append(cmd.Environ(), isolatedDNS+"="+leg)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("isolated lookup case: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), ranLookup) {
			t.Fatalf("SETUP: child exited without exercising the stalled lookup\n%s", out)
		}
		t.Log(ranLookup)
		return
	}
	if os.Getenv(isolatedDNS) != leg {
		t.Fatal("SETUP: isolated resolver case dispatched the wrong connection")
	}

	// A rooted test name avoids search-domain queries. Each DNS connection
	// stays unanswered until the answer is collected. net.Pipe prevents any
	// DNS traffic outside the process (including native or retry traffic).
	const name = "first-picture.invalid."
	const wireName = "\x0dfirst-picture\x07invalid\x00"
	queries := make(chan time.Time, 1)
	release := make(chan struct{})
	defer close(release)
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		select {
		case <-release:
			return nil, errors.New("test DNS released")
		default:
		}
		client, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			// net.Pipe is a stream, so the resolver prefixes its query with a
			// two-byte length. Read the whole message before signaling arrival.
			var size [2]byte
			if _, err := io.ReadFull(server, size[:]); err != nil {
				return
			}
			n := int(size[0])<<8 | int(size[1])
			var query [512]byte
			if n > len(query) {
				return
			}
			if _, err := io.ReadFull(server, query[:n]); err != nil || !strings.Contains(string(query[:n]), wireName) {
				return
			}
			select {
			case queries <- time.Now():
			default:
			}
			<-release
		}()
		return firstPictureStalledDNSConn{client}, nil
	}}
	clock := firstPictureHostClock{seen: make(chan time.Time, 1)}
	call := firstPictureAnswerCall(t, leg, 53003, Config{StunServer: "stun:" + name + ":3478"}, &clock)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sdp, err := call(ctx)
	answered := time.Now()
	select {
	case queried := <-queries:
		if !queried.Before(answered) {
			t.Fatal("SETUP: DNS was not queried before the answer")
		}
		t.Log(ranLookup)
	default:
		t.Fatal("SETUP: no controlled query for the configured address server")
	}
	if err != nil {
		t.Fatalf("answer failed with an outstanding address lookup: %v", err)
	}
	host, _ := firstPictureAnswerCandidates(sdp)
	if !host {
		t.Error("answer did not contain a host candidate while lookup was outstanding")
	}
	requireFirstPictureGrace(t, "stalled lookup", awaitFirstPictureHost(t, clock), answered)
}

func requireFirstPictureGrace(t *testing.T, scenario string, hostAt, answered time.Time) {
	t.Helper()
	if elapsed := answered.Sub(hostAt); elapsed < firstPictureMinGrace || elapsed >= firstPictureMaxGrace {
		t.Errorf("%s: answer arrived %s after first host candidate, want about 1s (%s–%s)", scenario, elapsed, firstPictureMinGrace, firstPictureMaxGrace)
	}
}

func awaitFirstPictureHost(t *testing.T, clock firstPictureHostClock) time.Time {
	t.Helper()
	select {
	case first := <-clock.seen:
		return first
	case <-time.After(2 * time.Second):
		t.Fatal("SETUP: no first-host candidate timestamp")
		return time.Time{}
	}
}

func firstPictureAnswerCandidates(sdp string) (host, mapped bool) {
	for _, line := range strings.Split(sdp, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 || !strings.HasPrefix(fields[0], "a=candidate:") || fields[6] != "typ" {
			continue
		}
		host = host || fields[7] == "host"
		mapped = mapped || fields[7] == "srflx" && fields[4] == firstPictureMappedIP && fields[5] == strconv.Itoa(firstPictureMappedPort)
	}
	return host, mapped
}
