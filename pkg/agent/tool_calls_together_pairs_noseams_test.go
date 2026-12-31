//go:build !s1seams

package agent

import "testing"

// The create_image pair case needs the image provider fixture that is built
// only with the s1seams tag. Without it the test is loudly blocked rather
// than skipped, so the gap stays visible.
func togetherBuiltinPairsCreateImage(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: create_image pair overlap and returned picture content need the s1seams image fixture — required by spec B11")
}
