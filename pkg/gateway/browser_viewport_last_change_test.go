package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSharedViewportLastChangeWinsAndDetachForgetsSize(t *testing.T) {
	second := openViewport2334Client(t, nil)
	first := attachViewport2334First(t, second.fixture)

	assertSize := func(want [2]int) {
		t.Helper()
		w, h, measured := second.fixture.manager.Live().CSSViewport(viewport2334Panel)
		require.True(t, measured, "the shared browser size was not measured")
		require.Equal(t, want, [2]int{w, h}, "size reported by the shared browser")
		frame := second.fixture.capture.FrameState()
		require.Equal(t, want, [2]int{frame.Width, frame.Height}, "size of the shared picture")
	}
	resize := func(c *gatewayInputClient, viewer string, epoch int, size [2]int) {
		t.Helper()
		peer := viewport2334Peer(c)
		require.NotNil(t, peer, "resize requires an active input peer")
		r := resizeViewport2334(t, c, viewer, epoch, size[0], size[1])
		require.Empty(t, r.statuses, "a shared resize must not emit a refusal")
		requireViewport2334Open(t, c, peer, r, epoch)
	}
	firstSize, secondSize := [2]int{1000, 700}, [2]int{900, 600}
	resize(first, viewport2334Driver, 1, firstSize)
	assertSize(firstSize)
	resize(second, viewport2334Other, 1, secondSize)
	assertSize(secondSize)

	resize(first, viewport2334Driver, 2, firstSize)
	assertSize(secondSize)

	f := first.fixture
	f.handler.handleDetach(f.conn, f.state, viewport2334Driver)
	detached := readWCFrame(t, f.conn, 2*time.Second)
	require.Equal(t, "browser_status", detached.Type)
	require.Equal(t, "detached", detached.State)
	assertSize(secondSize)

	// The same viewer identity returns on a fresh connection. Only forgetting
	// its old size makes this exact request count as a real change again.
	first = attachViewport2334First(t, second.fixture)
	resize(first, viewport2334Driver, 1, firstSize)
	assertSize(firstSize)
}

func attachViewport2334First(t *testing.T, f handlerContextFixture) *gatewayInputClient {
	t.Helper()
	addViewport2334Driver(t, f)
	return openViewport2334DriverInput(t, f)
}
