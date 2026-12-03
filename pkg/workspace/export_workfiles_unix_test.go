//go:build !windows

package workspace

import "syscall"

func b6Mkfifo(path string) error { return syscall.Mkfifo(path, 0o600) }
