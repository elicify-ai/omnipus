//go:build !windows

package session

import "os"

func openArchivePin(path string) (*os.File, error) {
	return os.Open(path)
}
