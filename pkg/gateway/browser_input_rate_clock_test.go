package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func freezeGatewayInputRateWindow(t *testing.T, c *gatewayInputClient) {
	t.Helper()
	type inputRateClock interface {
		SetInputRateClockForTest(sessionID string, now func() time.Time) (func(), bool)
	}
	clock, ok := any(c.fixture.manager.Live()).(inputRateClock)
	if !ok {
		t.Fatal("BLOCKED: SetInputRateClockForTest not implemented — required by live-browser-view-recovery-spec.md (ordered rate refusal in one window)")
	}
	fixed := time.Now()
	stop, ok := clock.SetInputRateClockForTest("panel", func() time.Time { return fixed })
	require.True(t, ok, "rate clock must be scoped to the attached live view")
	require.NotNil(t, stop, "rate clock must provide a restoration callback")
	t.Cleanup(stop)
}
