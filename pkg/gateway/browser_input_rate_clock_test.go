package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func freezeGatewayInputRateWindow(t *testing.T, c *gatewayInputClient) {
	t.Helper()
	type inputRateClock interface {
		SetInputRateClockForTest(sessionID string, now func() time.Time) func()
	}
	clock, ok := any(c.fixture.manager.Live()).(inputRateClock)
	if !ok {
		t.Fatal("BLOCKED: SetInputRateClockForTest not implemented — required by live-browser-view-recovery-spec.md (ordered rate refusal in one window)")
	}
	fixed := time.Now()
	stop := clock.SetInputRateClockForTest("panel", func() time.Time { return fixed })
	require.NotNil(t, stop, "rate clock must be scoped to the attached live view and provide a restoration callback")
	t.Cleanup(stop)
}
