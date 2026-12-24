package agent

import "testing"

// §13.3/D81 requires whole-response masking before extraction. The full
// DS-EXTRACT dataset cannot execute before its extraction entry point exists.
func TestProviderSaysExtractorImplementationRequired(t *testing.T) {
	t.Fatal("BLOCKED: extractProviderSays not implemented — required by §13.3, D81 and T-12")
}
