package gateway

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// The browser engine's viewport tests drive actual input decisions. Here the
// resulting errors enter the real panel reporter at its dispatch boundary.
func TestBrowserViewportLossBurstReportsOnceBeforeEscalation(t *testing.T) {
	f := newHandlerContextFixture(t, false)
	source, route := admittedInputRoute(t, f, "viewer-viewport-loss")
	const loss = "browser live: the size of the page was not known at that moment, so your last click or scroll was not sent; do it again if it is still needed"
	const escalated = "browser live: cannot read the tab's CSS viewport after 2 consecutive attempts — the browser tab may have crashed or the CDP transport is wedged"

	// Four lost clicks in one burst must not occupy the escalation's slot.
	for range 4 {
		route.report(source, "mouse_down", errors.New(loss))
	}
	route.report(source, "mouse_down", errors.New(escalated))
	for _, want := range []string{loss, escalated} {
		var status generated.BrowserStatusFrame
		require.NoError(t, json.Unmarshal(drainOneFrame(t, f.conn), &status))
		require.Equal(t, string(generated.WsFrameTypeBrowserStatus), status.Type)
		require.Equal(t, "error", status.State)
		require.NotNil(t, status.OperationOnly)
		require.True(t, *status.OperationOnly)
		require.NotNil(t, status.Message)
		require.Equal(t, "browser input failed: "+want, *status.Message)
	}
	select {
	case unexpected := <-f.conn.sendCh:
		t.Fatalf("redundant report for a single lost-click burst: %s", unexpected.data)
	default:
	}
}
