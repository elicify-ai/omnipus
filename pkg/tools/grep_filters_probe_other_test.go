// Birth-time probe default: other platforms report unsupported here; the
// created rows of BS-33 are specified for probed-supported disks only.

//go:build !darwin && !linux

package tools

func probeBirthTimeGrep(string) bool { return false }
