//go:build !s1seams

package tools

func fileChangeLockAcquired(string) {}
func fileReadPause(*PathHandle)     {}
