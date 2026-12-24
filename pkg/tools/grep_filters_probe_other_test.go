// Birth-time probe default for platforms outside the supported set (Linux,
// macOS, Windows — and nothing else, per the supported-platforms decision):
// report unsupported here; the created rows of BS-33 are specified for
// probed-supported disks only.

//go:build !darwin && !linux && !windows

package tools

import "time"

func birthTimeOfGrep(string) (time.Time, bool) { return time.Time{}, false }

func probeBirthTimeGrep(string) bool { return false }
