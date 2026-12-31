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

func togetherCreateImageStartingPictureAfterWrite(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: create_image starting pictures need the s1seams image fixture — required by spec B3 / Files and notes")
}

func togetherChangeSearchMatrixBothDirections(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: the change x search/list matrix needs the s1seams image fixture — required by spec B3 / spec 217")
}

func togetherReadDifferentFileMeetsChange(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: a read of a different file meeting a change needs the s1seams read seam — required by spec B3")
}

func togetherReadDifferentNoteMeetsChange(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: a read of a different note meeting a change needs the s1seams read seam — required by spec B3")
}
