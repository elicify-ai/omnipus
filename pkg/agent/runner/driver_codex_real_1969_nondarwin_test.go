//go:build !darwin

package runner

import "testing"

// Spec section 6, T8 is a macOS-only integration check.
func TestRealCodexKeepsWorkspaceBoundaryOnDarwin1969(t *testing.T) {
	t.Skip("requires macOS")
}
