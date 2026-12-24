package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/gorilla/websocket"
	pion "github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

// The protocol peer is scripted; the encoder, socket and SDP negotiation stay real.
func e2eFakeOrderServer(t *testing.T, exchange func(*websocket.Conn) error) (string, <-chan error) {
	t.Helper()
	done := make(chan error, 1)
	var mu sync.Mutex
	var serverConn *websocket.Conn
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			done <- fmt.Errorf("upgrade proof socket: %w", err)
			return
		}
		mu.Lock()
		serverConn = conn
		mu.Unlock()
		defer conn.Close()
		if err := conn.SetReadDeadline(time.Now().Add(e2eWait)); err != nil {
			done <- err
			return
		}
		if err := conn.SetWriteDeadline(time.Now().Add(e2eWait)); err != nil {
			done <- err
			return
		}
		var hello generated.BrowserCaptureHelloFrame
		if err := conn.ReadJSON(&hello); err != nil {
			done <- fmt.Errorf("read proof hello: %w", err)
			return
		}
		if hello.Type != "browser_capture_hello" || hello.Token != "proof-token" || hello.ExtVersion != "1.0.0-e2e-test" {
			done <- fmt.Errorf("unexpected proof hello: %+v", hello)
			return
		}
		done <- exchange(conn)
	}))
	t.Cleanup(func() {
		mu.Lock()
		if serverConn != nil {
			_ = serverConn.Close()
		}
		mu.Unlock()
		srv.Close()
	})
	return "ws" + strings.TrimPrefix(srv.URL, "http"), done
}

func e2eFakeOrderDone(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		require.NoError(t, err, "scripted protocol peer must complete its exact exchange")
	case <-time.After(e2eWait):
		t.Fatal("scripted protocol peer did not finish")
	}
}

func e2eFakeOrderCommand(generation int, target string) generated.BrowserCaptureControlFrame {
	width, height, scale := 800, 600, 1.0
	return generated.BrowserCaptureControlFrame{
		Type: "browser_capture_control", Action: "recapture",
		CaptureGeneration: &generation, TargetId: &target,
		ExpectedWidth: &width, ExpectedHeight: &height, CaptureScale: &scale,
	}
}

func e2eFakeOrderOffer(conn *websocket.Conn, command generated.BrowserCaptureControlFrame) (generated.BrowserCaptureOfferFrame, error) {
	var offer generated.BrowserCaptureOfferFrame
	if err := conn.WriteJSON(command); err != nil {
		return offer, err
	}
	if err := conn.ReadJSON(&offer); err != nil {
		return offer, fmt.Errorf("read qualified proof offer: %w", err)
	}
	if offer.Type != "browser_capture_offer" || offer.Sdp == "" || offer.OfferId == nil || *offer.OfferId <= 0 ||
		offer.CaptureGeneration == nil || *offer.CaptureGeneration != *command.CaptureGeneration ||
		offer.TargetId == nil || *offer.TargetId != *command.TargetId {
		return offer, fmt.Errorf("proof offer does not name its command: %+v", offer)
	}
	return offer, nil
}

func e2eFakeOrderAnswer(offer generated.BrowserCaptureOfferFrame) (generated.BrowserCaptureAnswerFrame, error) {
	answer := generated.BrowserCaptureAnswerFrame{
		Type: "browser_capture_answer", OfferId: offer.OfferId,
		CaptureGeneration: offer.CaptureGeneration, TargetId: offer.TargetId,
	}
	pc, err := pion.NewPeerConnection(pion.Configuration{})
	if err != nil {
		return answer, err
	}
	defer pc.Close()
	if setErr := pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeOffer, SDP: offer.Sdp}); setErr != nil {
		return answer, setErr
	}
	sdp, err := pc.CreateAnswer(nil)
	if err != nil {
		return answer, err
	}
	gathered := pion.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(sdp); err != nil {
		return answer, err
	}
	select {
	case <-gathered:
	case <-time.After(e2eWait):
		return answer, fmt.Errorf("proof answer ICE gathering timed out")
	}
	if pc.LocalDescription() == nil {
		return answer, fmt.Errorf("proof answer has no local description")
	}
	answer.Sdp = pc.LocalDescription().SDP
	return answer, nil
}

// oldStrictReadForProof preserves the former single-read answer check, only for
// the comparison that forces a valid recapture ahead of the expected answer.
func oldStrictReadForProof(conn *websocket.Conn, command generated.BrowserCaptureControlFrame, offerID int) error {
	conn.SetReadDeadline(time.Now().Add(e2eWait))
	_, answerData, readErr := conn.ReadMessage()
	if readErr != nil {
		return fmt.Errorf("read browser_capture_answer: %w", readErr)
	}
	var answerFrame generated.BrowserCaptureAnswerFrame
	if jsonErr := json.Unmarshal(answerData, &answerFrame); jsonErr != nil {
		return fmt.Errorf("unmarshal browser_capture_answer: %w", jsonErr)
	}
	if answerFrame.Type != string(generated.WsFrameTypeBrowserCaptureAnswer) || answerFrame.Sdp == "" {
		return fmt.Errorf("unexpected capture-ingest reply: %+v", answerFrame)
	}
	if answerFrame.CaptureGeneration == nil || *answerFrame.CaptureGeneration != *command.CaptureGeneration ||
		answerFrame.TargetId == nil || *answerFrame.TargetId != *command.TargetId ||
		answerFrame.OfferId == nil || *answerFrame.OfferId != offerID {
		return fmt.Errorf("capture answer does not match the offered identity: %+v", answerFrame)
	}
	return nil
}

// This captures the existing logger only during serial startup, before cleanup.
func e2eFakeOrderStartLogged(t *testing.T, url string) (*e2eFakeEncoder, string, error) {
	t.Helper()
	reader, writer, pipeErr := os.Pipe()
	require.NoError(t, pipeErr)
	defer reader.Close()
	original := os.Stderr
	os.Stderr = writer
	defer func() { os.Stderr = original }()
	enc, err := startE2EFakeEncoder(url, "proof-token")
	os.Stderr = original
	require.NoError(t, writer.Close())
	logged, readErr := io.ReadAll(reader)
	require.NoError(t, readErr)
	return enc, string(logged), err
}

func TestE2EFakeSameGenerationRepeatBeforeAnswer(t *testing.T) {
	var offers int
	var accepted generated.BrowserCaptureAnswerFrame
	exchange := func(conn *websocket.Conn) error {
		offer, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(1, "page-a"))
		if err != nil {
			return err
		}
		offers++
		accepted, err = e2eFakeOrderAnswer(offer)
		if err != nil {
			return err
		}
		if err := conn.WriteJSON(e2eFakeOrderCommand(1, "page-a")); err != nil {
			return err
		}
		if err := conn.WriteJSON(accepted); err != nil {
			return err
		}
		for {
			var extra generated.BrowserCaptureOfferFrame
			if err := conn.ReadJSON(&extra); err != nil {
				if websocket.IsCloseError(err, websocket.CloseAbnormalClosure, websocket.CloseNormalClosure) {
					return nil
				}
				return fmt.Errorf("waiting for repeat proof cleanup: %w", err)
			}
			if extra.Type != "browser_capture_offer" {
				return fmt.Errorf("repeat incorrectly emitted a frame: %+v", extra)
			}
			offers++
		}
	}

	url, done := e2eFakeOrderServer(t, exchange)
	conn, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if resp != nil {
		resp.Body.Close()
	}
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.WriteJSON(generated.BrowserCaptureHelloFrame{
		Type: "browser_capture_hello", Token: "proof-token", ExtVersion: "1.0.0-e2e-test",
	}))
	var command generated.BrowserCaptureControlFrame
	require.NoError(t, conn.ReadJSON(&command))
	require.Equal(t, e2eFakeOrderCommand(1, "page-a"), command)
	viewer := newE2EFakeViewer(t)
	defer viewer.pc.Close()
	id := 1
	require.NoError(t, conn.WriteJSON(generated.BrowserCaptureOfferFrame{
		Type: "browser_capture_offer", Sdp: e2eNonTrickleOffer(t, viewer.pc),
		OfferId: &id, CaptureGeneration: command.CaptureGeneration, TargetId: command.TargetId,
	}))
	err = oldStrictReadForProof(conn, command, id)
	require.ErrorContains(t, err, "unexpected capture-ingest reply:")
	require.ErrorContains(t, err, "Type:browser_capture_control")
	t.Logf("old strict reader rejected the same-generation repeat: %v", err)
	var queuedAnswer generated.BrowserCaptureAnswerFrame
	require.NoError(t, conn.ReadJSON(&queuedAnswer), "drain the queued answer before closing the comparison socket")
	require.NoError(t, conn.Close())
	e2eFakeOrderDone(t, done)
	require.Equal(t, accepted, queuedAnswer)
	require.Equal(t, 1, offers)

	offers = 0
	url, done = e2eFakeOrderServer(t, exchange)
	enc, logged, startErr := e2eFakeOrderStartLogged(t, url)
	if enc != nil {
		t.Cleanup(enc.close)
	}
	require.NoError(t, startErr, "the same-generation repeat must retain the outstanding offer")
	remoteSDP := enc.pc.RemoteDescription().SDP
	require.Equal(t, pion.SignalingStateStable, enc.pc.SignalingState())
	enc.close()
	e2eFakeOrderDone(t, done)
	require.Equal(t, 1, offers, "the scripted peer must receive exactly one offer, including after the repeat")
	require.Equal(t, 1, *accepted.OfferId)
	require.Equal(t, 1, *accepted.CaptureGeneration)
	require.Equal(t, "page-a", *accepted.TargetId)
	require.Equal(t, accepted.Sdp, remoteSDP)
	require.Equal(t, "[capture-ingest] accepted capture answer; commands=[action=recapture generation=1 target=\"page-a\"; action=recapture generation=1 target=\"page-a\"]\n", logged)
	t.Logf("%s", logged)
}

func TestE2EFakeThreeRecapturesWithSixBenignControlsStarts(t *testing.T) {
	var offers []generated.BrowserCaptureOfferFrame
	var accepted generated.BrowserCaptureAnswerFrame
	url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
		for generation := 1; generation <= 3; generation++ {
			offer, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(generation, "page-a"))
			if err != nil {
				return err
			}
			offers = append(offers, offer)
			if generation < 3 {
				for _, action := range []string{"set_bitrate", "adapt_reset", "set_bitrate"} {
					if err := conn.WriteJSON(generated.BrowserCaptureControlFrame{Type: "browser_capture_control", Action: action}); err != nil {
						return err
					}
				}
			}
		}
		var err error
		accepted, err = e2eFakeOrderAnswer(offers[2])
		if err != nil {
			return err
		}
		if err := conn.WriteJSON(accepted); err != nil {
			return err
		}
		if _, data, err := conn.ReadMessage(); err == nil {
			return fmt.Errorf("benign controls incorrectly emitted an extra frame: %s", data)
		} else if !websocket.IsCloseError(err, websocket.CloseAbnormalClosure, websocket.CloseNormalClosure) {
			return fmt.Errorf("waiting for benign proof cleanup: %w", err)
		}
		return nil
	})
	enc, logged, err := e2eFakeOrderStartLogged(t, url)
	if enc != nil {
		t.Cleanup(enc.close)
	}
	require.NoError(t, err, "six benign controls must not consume the three-recapture budget")
	remoteSDP := enc.pc.RemoteDescription().SDP
	require.Equal(t, pion.SignalingStateStable, enc.pc.SignalingState())
	enc.close()
	e2eFakeOrderDone(t, done)
	require.Len(t, offers, 3)
	for i, offer := range offers {
		require.Equal(t, i+1, *offer.OfferId)
		require.Equal(t, i+1, *offer.CaptureGeneration)
		require.Equal(t, "page-a", *offer.TargetId)
		if i > 0 {
			require.NotEqual(t, offers[i-1].Sdp, offer.Sdp, "a new generation needs a fresh peer offer")
		}
	}
	require.Equal(t, accepted.Sdp, remoteSDP)
	require.Equal(t, "[capture-ingest] accepted capture answer; commands=[action=recapture generation=1 target=\"page-a\"; action=set_bitrate generation=<missing> target=\"<missing>\"; action=adapt_reset generation=<missing> target=\"<missing>\"; action=set_bitrate generation=<missing> target=\"<missing>\"; action=recapture generation=2 target=\"page-a\"; action=set_bitrate generation=<missing> target=\"<missing>\"; action=adapt_reset generation=<missing> target=\"<missing>\"; action=set_bitrate generation=<missing> target=\"<missing>\"; action=recapture generation=3 target=\"page-a\"]\n", logged)
	t.Logf("%s", logged)
}

func TestE2EFakeThirteenthBenignControlFailsWithOrderedList(t *testing.T) {
	url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
		if _, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(1, "page-a")); err != nil {
			return err
		}
		for i := 0; i < 13; i++ {
			action := "set_bitrate"
			if i%2 == 1 {
				action = "adapt_reset"
			}
			if err := conn.WriteJSON(generated.BrowserCaptureControlFrame{Type: "browser_capture_control", Action: action}); err != nil {
				return err
			}
		}
		if _, data, err := conn.ReadMessage(); err == nil {
			return fmt.Errorf("benign controls incorrectly emitted a frame: %s", data)
		} else if !websocket.IsCloseError(err, websocket.CloseAbnormalClosure, websocket.CloseNormalClosure) {
			return fmt.Errorf("benign control limit did not close the socket: %w", err)
		}
		return nil
	})
	enc, err := startE2EFakeEncoder(url, "proof-token")
	if enc != nil {
		t.Cleanup(enc.close)
	}
	require.Nil(t, enc)
	const pair = "; action=set_bitrate generation=<missing> target=\"<missing>\"; action=adapt_reset generation=<missing> target=\"<missing>\""
	require.EqualError(t, err, "benign control limit exceeded (13 > 12); commands=[action=recapture generation=1 target=\"page-a\""+strings.Repeat(pair, 6)+"; action=set_bitrate generation=<missing> target=\"<missing>\"]")
	e2eFakeOrderDone(t, done)
}

func TestE2EFakeRejectsMismatchedAnswer(t *testing.T) {
	cases := []struct {
		name       string
		generation int
		offerID    int
		target     string
	}{
		{name: "old_generation", generation: 1, offerID: 2, target: "page-a"},
		{name: "wrong_offer_id", generation: 2, offerID: 1, target: "page-a"},
		{name: "wrong_target", generation: 2, offerID: 2, target: "page-b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
				if _, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(1, "page-a")); err != nil {
					return err
				}
				offer, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(2, "page-a"))
				if err != nil {
					return err
				}
				answer, err := e2eFakeOrderAnswer(offer)
				if err != nil {
					return err
				}
				// The SDP is valid for this peer; only the identity is planted wrong.
				answer.CaptureGeneration, answer.OfferId, answer.TargetId = &tc.generation, &tc.offerID, &tc.target
				return conn.WriteJSON(answer)
			})
			enc, err := startE2EFakeEncoder(url, "proof-token")
			if enc != nil {
				defer enc.close()
			}
			require.Nil(t, enc, "an unqualified answer must not produce a ready encoder")
			require.ErrorContains(t, err, "no accepted capture answer")
			require.ErrorContains(t, err, "ignored mismatched capture answer")
			require.ErrorContains(t, err, fmt.Sprintf("offer_id=%d generation=%d target=%q", tc.offerID, tc.generation, tc.target))
			require.ErrorContains(t, err, "commands=[action=recapture generation=1 target=\"page-a\"; action=recapture generation=2 target=\"page-a\"]")
			e2eFakeOrderDone(t, done)
		})
	}
}

func TestE2EFakeFourthCommandFailsWithOrderedList(t *testing.T) {
	url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
		for generation := 1; generation <= 3; generation++ {
			offer, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(generation, "page-a"))
			if err != nil {
				return err
			}
			if *offer.OfferId != generation {
				return fmt.Errorf("offer_id=%d, want %d", *offer.OfferId, generation)
			}
		}
		if err := conn.WriteJSON(e2eFakeOrderCommand(4, "page-a")); err != nil {
			return err
		}
		if _, data, err := conn.ReadMessage(); err == nil {
			return fmt.Errorf("fourth command incorrectly produced another frame: %s", data)
		} else if !websocket.IsCloseError(err, websocket.CloseAbnormalClosure, websocket.CloseNormalClosure) {
			return fmt.Errorf("fourth command did not promptly close the socket: %w", err)
		}
		return nil
	})
	enc, err := startE2EFakeEncoder(url, "proof-token")
	require.Nil(t, enc)
	require.EqualError(t, err, "capture command limit exceeded (4 > 3); commands=[action=recapture generation=1 target=\"page-a\"; action=recapture generation=2 target=\"page-a\"; action=recapture generation=3 target=\"page-a\"; action=recapture generation=4 target=\"page-a\"]")
	e2eFakeOrderDone(t, done)
}

func TestE2EFakeStartupTerminalFramesFailWithCommands(t *testing.T) {
	cases := []struct {
		name  string
		frame any
		want  string
	}{
		{name: "error", frame: generated.ErrorFrame{Type: "error", Message: "planted refusal"}, want: "capture-ingest error: planted refusal"},
		{name: "shutdown", frame: generated.BrowserCaptureControlFrame{Type: "browser_capture_control", Action: "shutdown"}, want: "capture shutdown during startup"},
		{name: "unknown_type", frame: map[string]any{"type": "unrecognized_frame"}, want: "unexpected capture-ingest frame type \"unrecognized_frame\""},
		{name: "closed_socket", want: "no accepted capture answer: read capture-ingest frame:"},
		{name: "empty_sdp", frame: generated.BrowserCaptureAnswerFrame{Type: "browser_capture_answer", CaptureGeneration: new(1), OfferId: new(1), TargetId: new("page-a")}, want: "capture answer has empty SDP"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
				if _, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(1, "page-a")); err != nil {
					return err
				}
				if tc.frame != nil {
					return conn.WriteJSON(tc.frame)
				}
				return nil
			})
			enc, err := startE2EFakeEncoder(url, "proof-token")
			require.Nil(t, enc)
			require.ErrorContains(t, err, tc.want)
			commands := "commands=[action=recapture generation=1 target=\"page-a\""
			if tc.name == "shutdown" {
				commands += "; action=shutdown generation=<missing> target=\"<missing>\""
			}
			require.ErrorContains(t, err, commands+"]")
			e2eFakeOrderDone(t, done)
		})
	}
}

func TestE2EFakeReoffersForNewTargetAndAcceptsThirdCommand(t *testing.T) {
	cases := []struct {
		name        string
		generations []int
		targets     []string
	}{
		// The last command also proves the inclusive safe-generation boundary.
		{name: "new_target_same_generation", generations: []int{1, 1, 9007199254740991}, targets: []string{"page-a", "page-b", "page-b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ids, generations []int
			var targets []string
			var accepted generated.BrowserCaptureAnswerFrame
			url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
				var offer generated.BrowserCaptureOfferFrame
				for i, generation := range tc.generations {
					var err error
					offer, err = e2eFakeOrderOffer(conn, e2eFakeOrderCommand(generation, tc.targets[i]))
					if err != nil {
						return err
					}
					ids = append(ids, *offer.OfferId)
					generations = append(generations, *offer.CaptureGeneration)
					targets = append(targets, *offer.TargetId)
				}
				var err error
				accepted, err = e2eFakeOrderAnswer(offer)
				if err != nil {
					return err
				}
				return conn.WriteJSON(accepted)
			})
			enc, err := startE2EFakeEncoder(url, "proof-token")
			require.NoError(t, err)
			defer enc.close()
			e2eFakeOrderDone(t, done)
			wantIDs := []int{1, 2}
			if len(tc.generations) == 3 {
				wantIDs = []int{1, 2, 3}
			}
			require.Equal(t, wantIDs, ids)
			require.Equal(t, tc.generations, generations)
			require.Equal(t, tc.targets, targets)
			require.Equal(t, accepted.Sdp, enc.pc.RemoteDescription().SDP)
		})
	}
}

func TestE2EFakeMismatchedAnswerCanPrecedeMatchingAnswer(t *testing.T) {
	for _, wrongField := range []string{"generation"} {
		t.Run(wrongField, func(t *testing.T) {
			var accepted generated.BrowserCaptureAnswerFrame
			url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
				if _, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(1, "page-a")); err != nil {
					return err
				}
				offer, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(2, "page-a"))
				if err != nil {
					return err
				}
				accepted, err = e2eFakeOrderAnswer(offer)
				if err != nil {
					return err
				}
				wrong := accepted
				wrong.CaptureGeneration = new(1)
				if err := conn.WriteJSON(wrong); err != nil {
					return err
				}
				return conn.WriteJSON(accepted)
			})
			enc, err := startE2EFakeEncoder(url, "proof-token")
			require.NoError(t, err, "a wrong answer must not poison the pending peer before its matching answer")
			defer enc.close()
			e2eFakeOrderDone(t, done)
			require.Equal(t, accepted.Sdp, enc.pc.RemoteDescription().SDP)
			require.Equal(t, pion.SignalingStateStable, enc.pc.SignalingState())
		})
	}
}

func TestE2EFakeInvalidRecaptureFailsEvenAfterAnOffer(t *testing.T) {
	cases := []struct {
		name   string
		change func(*generated.BrowserCaptureControlFrame)
		who    string
	}{
		{name: "unsafe_generation", change: func(c *generated.BrowserCaptureControlFrame) { c.CaptureGeneration = new(9007199254740992) }, who: "generation=9007199254740992 target=\"page-a\""},
		{name: "empty_target", change: func(c *generated.BrowserCaptureControlFrame) { c.TargetId = new("") }, who: "generation=1 target=\"\""},
		{name: "zero_width", change: func(c *generated.BrowserCaptureControlFrame) { c.ExpectedWidth = new(0) }},
		{name: "zero_height", change: func(c *generated.BrowserCaptureControlFrame) { c.ExpectedHeight = new(0) }},
		{name: "zero_scale", change: func(c *generated.BrowserCaptureControlFrame) { c.CaptureScale = new(0.0) }},
	}
	for _, afterOffer := range []bool{true} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s/after_offer_%t", tc.name, afterOffer), func(t *testing.T) {
				command := e2eFakeOrderCommand(1, "page-a")
				tc.change(&command)
				url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
					if afterOffer {
						if _, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(1, "page-a")); err != nil {
							return err
						}
					}
					return conn.WriteJSON(command)
				})
				enc, err := startE2EFakeEncoder(url, "proof-token")
				require.Nil(t, enc)
				who := tc.who
				if who == "" {
					who = "generation=1 target=\"page-a\""
				}
				commands := "commands=["
				if afterOffer {
					commands += "action=recapture generation=1 target=\"page-a\"; "
				}
				require.EqualError(t, err, "capture command lacks confirmed identity or geometry; "+commands+"action=recapture "+who+"]")
				e2eFakeOrderDone(t, done)
			})
		}
	}
}

func TestE2EFakeMissingAnswerTimesOutWithEveryCommand(t *testing.T) {
	release := make(chan struct{})
	url, done := e2eFakeOrderServer(t, func(conn *websocket.Conn) error {
		if _, err := e2eFakeOrderOffer(conn, e2eFakeOrderCommand(1, "page-a")); err != nil {
			return err
		}
		for _, action := range []string{"set_bitrate", "adapt_reset"} {
			if err := conn.WriteJSON(generated.BrowserCaptureControlFrame{Type: "browser_capture_control", Action: action}); err != nil {
				return err
			}
		}
		<-release
		return nil
	})
	enc, err := startE2EFakeEncoder(url, "proof-token")
	close(release)
	require.Nil(t, enc)
	require.ErrorContains(t, err, "no accepted capture answer: read capture-ingest frame:")
	var timeout net.Error
	require.ErrorAs(t, err, &timeout)
	require.True(t, timeout.Timeout(), "absence of an accepted answer must end at the socket deadline")
	require.ErrorContains(t, err, "commands=[action=recapture generation=1 target=\"page-a\"; action=set_bitrate generation=<missing> target=\"<missing>\"; action=adapt_reset generation=<missing> target=\"<missing>\"]")
	e2eFakeOrderDone(t, done)
}
