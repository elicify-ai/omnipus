package providers

import "testing"

// §14.1/FR-063 requires an observational classifier separate from retry
// decisions. The DS-NET tests are not executable without this implementation.
func TestFailureClassifierImplementationRequired(t *testing.T) {
	t.Fatal("BLOCKED: ClassifyFailure and FailureClass not implemented — required by §14.1, FR-063 and T-10/T-11")
}
