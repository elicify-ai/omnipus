package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestConcurrentViewportChangesKeepTheLastAppliedSize(t *testing.T) {
	const resizeMethod = "Browser.setWindowBounds"
	var mu sync.Mutex
	var applied [][2]int
	endpoint, observe, discovered, queried, held := newViewportCDPEndpointWithHolds(t, false, []string{resizeMethod}, func(w, h int, _ float64) {
		mu.Lock()
		applied = append(applied, [2]int{w, h})
		mu.Unlock()
	})
	f := newHandlerContextAtCDP(t, false, endpoint, observe, discovered, queried)
	f.state.setDedicatedInput(true)
	t.Cleanup(func() { f.state.setDedicatedInput(false) })
	defer held.Release()
	clients := [2]*gatewayInputClient{attachViewport2334First(t, f), offerGatewayInputClient(t, f, 1, 1)}
	viewers := [2]string{viewport2334Driver, viewport2334Other}
	sizes := [2][2]int{{1000, 700}, {900, 650}}
	const controlEpoch = 1
	ready, submitted := make(chan struct{}, 2), make(chan struct{}, 2)
	start := make(chan struct{})
	for i, client := range clients {
		frame := generated.BrowserViewportFrame{Type: "browser_viewport", Width: sizes[i][0], Height: sizes[i][1],
			InputEpoch: payloadInt(client.inputEpoch), ControlEpoch: payloadInt(controlEpoch)}
		raw, err := json.Marshal(frame)
		require.NoError(t, err)
		go func() {
			ready <- struct{}{}
			<-start
			f.handler.dispatchDedicatedControl(client.fixture.conn, client.fixture.state, viewers[i], raw, frame.Type)
			submitted <- struct{}{}
		}()
	}
	<-ready
	<-ready
	close(start)
	for range clients {
		select {
		case <-submitted:
		case <-clients[1].ctx.Done():
			t.Fatal("the concurrent resize submissions did not return")
		}
	}
	// The browser parks whichever resize arrived first until both have submitted.
	// The test neither picks a winner nor uses the order that ACK goroutines wake.
	select {
	case <-held.Arrived(resizeMethod):
	case <-clients[1].ctx.Done():
		t.Fatal("neither request reached the browser")
	}
	held.Release()
	// Join each command queue, not the handler's shutdown wait: both input
	// peers stay open throughout the observations below.
	var finished [2]chan struct{}
	for i, client := range clients {
		finished[i] = make(chan struct{})
		require.True(t, client.fixture.state.commands.submit(&f.handler.activeConns, browserCommand{
			run: func(context.Context) { close(finished[i]) },
		}), "queue a completion barrier for viewer %d", i)
	}
	for i, client := range clients {
		select {
		case <-finished[i]:
		case <-client.ctx.Done():
			t.Fatalf("viewer %d's concurrent resize did not finish", i)
		}
	}

	mu.Lock()
	observed := append([][2]int(nil), applied...)
	mu.Unlock()
	require.ElementsMatch(t, sizes[:], observed, "both actual browser size decisions were observed")
	winner := observed[len(observed)-1]
	assertSharedGeometry := func() {
		t.Helper()
		for i, client := range clients {
			a := client.fixture.state.commandAttachment()
			w, h, measured := a.mgr.Live().CSSViewport(a.panelSessionID)
			require.True(t, measured, "viewer %d has measured browser geometry", i)
			require.Equal(t, winner, [2]int{w, h}, "viewer %d's shared browser size", i)
			capture := a.mgr.CaptureSessionForPanel(a.panelSessionID)
			require.NotNil(t, capture)
			state := capture.FrameState()
			require.Equal(t, winner, [2]int{state.Width, state.Height}, "viewer %d's shared picture size", i)
		}
	}
	finalPicture := f.capture.FrameState()
	var generations [2]int
	for i, client := range clients {
		peer := viewport2334Peer(client)
		require.NotNil(t, peer)
		select {
		case frame := <-client.fixture.conn.sendCh:
			require.True(t, client.fixture.conn.canSendFrame(frame))
			var ack generated.BrowserInputControlAckFrame
			require.NoError(t, json.Unmarshal(frame.data, &ack))
			require.Equal(t, "browser_input_control_ack", ack.Type)
			requireViewport2334Open(t, client, peer, viewport2334Result{acks: []generated.BrowserInputControlAckFrame{ack}}, controlEpoch)
			require.Equal(t, strPtr(finalPicture.CaptureID), ack.CaptureId, "both viewers are told the shared capture identity")
			require.NotNil(t, ack.CaptureGeneration, "viewer %d is told the picture revision", i)
			generations[i] = *ack.CaptureGeneration
			require.Empty(t, client.fixture.conn.sendCh, "successful concurrent resize has no additional frame")
		default:
			t.Fatal("a viewer was not told that its resize completed")
		}
	}
	assertSharedGeometry()
	loser := 0
	if sizes[0] == winner {
		loser = 1
	}
	finalGeneration := int(finalPicture.Generation)
	require.Equal(t, finalGeneration, generations[1-loser], "the last browser decision acknowledges the last picture revision")
	require.LessOrEqual(t, generations[loser], finalGeneration, "the earlier decision cannot acknowledge a later picture")
	client := clients[loser]
	r := resizeViewport2334(t, client, viewers[loser], 2, sizes[loser][0], sizes[loser][1])
	requireViewport2334Ack(t, client, r, 2)
	require.Empty(t, r.statuses)
	assertSharedGeometry()
	require.Equal(t, strPtr(finalPicture.CaptureID), r.acks[0].CaptureId)
	require.Equal(t, payloadInt(finalGeneration), r.acks[0].CaptureGeneration, "the repeat tells the other viewer the same final picture revision")
}
