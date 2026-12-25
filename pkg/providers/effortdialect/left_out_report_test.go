package effortdialect

import "testing"

// The left-out count reaches the caller's report slot, survives the provider
// id being added afterwards, and does not carry over from an earlier request.
func TestReport_ReasoningLeftOut(t *testing.T) {
	var slot Sent
	options := map[string]any{ReportOptionKey: &slot}

	Report(options, Sent{Reason: ReasonContinuation, ReasoningLeftOut: 3})
	ReportProvider(options, "anthropic")
	if want := (Sent{Reason: ReasonContinuation, Provider: "anthropic", ReasoningLeftOut: 3}); slot != want {
		t.Errorf("report = %+v, want %+v", slot, want)
	}

	Report(options, Sent{Value: "high"})
	if slot.ReasoningLeftOut != 0 {
		t.Errorf("next report counts %d left-out blocks, want 0", slot.ReasoningLeftOut)
	}
}
