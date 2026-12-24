//go:build windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"fmt"
	"io"
	"os"
)

// readPlainFile reads p only when it is a plain file, within limit bytes
// (#1979 F7). A link or another special file is errNotPlainFile; a missing
// file is os.ErrNotExist; a larger file is an error.
func readPlainFile(p string, limit int64) ([]byte, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", errNotPlainFile, p)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("gitevidence: %s is larger than %d bytes", p, limit)
	}
	return data, nil
}
