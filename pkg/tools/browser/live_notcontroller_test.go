package browser

import "testing"

// TestRateLimitInputError_RemainsBenign verifies that the rate-limit error
// is still quiet even though the viewer-ownership refusal is gone.
func TestRateLimitInputError_RemainsBenign(t *testing.T) {
	rateLimited := benignInputError("browser live: input rate limit exceeded (%d/s)", 60)
	if !IsBenignLiveInputError(rateLimited) {
		t.Error("rate limit must still be benign")
	}
}
