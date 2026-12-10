package gateway

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// CA158 / W-05: recovery removes only this import's membership. The team
// writer may stamp updated_at; every OTHER decoded property must be equal.
// Unknown properties stay in the comparison instead of a partial struct.
func b8AssertRecoveredWorkspace(t *testing.T, before, after map[string]any, agentID string) {
	t.Helper()
	beforeStamp, ok := before["updated_at"].(string)
	require.True(t, ok, "before updated_at is a real timestamp")
	afterStamp, ok := after["updated_at"].(string)
	require.True(t, ok, "after updated_at is a real timestamp")
	beforeTime, err := time.Parse(time.RFC3339, beforeStamp)
	require.NoError(t, err)
	afterTime, err := time.Parse(time.RFC3339, afterStamp)
	require.NoError(t, err)
	require.False(t, afterTime.Before(beforeTime), "CA158: updated_at must not go backwards")
	withoutStamp := func(record map[string]any) map[string]any {
		out := make(map[string]any, len(record))
		for key, value := range record {
			if key != "updated_at" {
				out[key] = value
			}
		}
		return out
	}
	require.Equal(t, withoutStamp(before), withoutStamp(after), "CA158: exact decoded record except updated_at")
	require.NotContains(t, teamFrom(after), agentID, "CA158: recovery must actually leave the failed import's agent")
}
