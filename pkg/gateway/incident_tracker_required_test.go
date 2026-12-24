package gateway

import "testing"

// §14.3/T-46 requires the tracker behind the real incident state tests.
// Keep the absent implementation loud in the default test selection too.
func TestIncidentTrackerImplementationRequired(t *testing.T) {
	t.Fatal("BLOCKED: startIncidentTracker not implemented — required by §14.3, FR-L2-7 and T-46")
}
