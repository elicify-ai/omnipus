//go:build !race || !linux

package preview

import "testing"

// TestProgramMemoryNoracePin pins the 512 MiB data-size limit of the preview
// program helpers (AD-6) for every build except the Linux race build — the
// same scope as programs_limit_norace.go. The Linux race build raises the
// limit for the detector's own reservations (programs_limit_race.go); this
// test keeps the value from drifting by accident. There is no race-value pin:
// the CA ruling for #2176 (2026-12-21) dropped it — 768 equals 768 guards
// nothing.
func TestProgramMemoryNoracePin(t *testing.T) {
	if programMemory != 512<<20 {
		t.Fatalf("programMemory = %d, want %d (release value, AD-6)", programMemory, 512<<20)
	}
}
