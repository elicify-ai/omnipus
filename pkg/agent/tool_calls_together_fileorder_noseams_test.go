//go:build !s1seams

package agent

import "testing"

// Without the s1seams image fixture the real image provider gate cannot be
// wired, so the distinct-stripes subtest reports that loudly.
func togetherDistinctStripesMeet(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: changes on distinct stripes meeting needs the s1seams image fixture — required by spec B3")
}

func togetherUsageAfterCreateImage(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: get_usage after create_image needs the s1seams image fixture — required by spec Files and notes")
}

func togetherCreateImageReadsEarlierWrite(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: create_image starting pictures need the s1seams image fixture — required by spec B3 / Files and notes")
}
