//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// devServerOnlyEnded reports that target (a process id, or a process group as
// a negative id) has members and every one of them has ended: state Z or X in
// /proc. An ended process stays listed until its parent collects it, and when
// the gateway is the first process of a container nobody may do that for a
// process whose parent is gone. Any doubt (unreadable /proc, a line that can't
// be read) answers false, so the caller keeps waiting and signalling.
func devServerOnlyEnded(target int) bool {
	files, _ := filepath.Glob("/proc/[0-9]*/stat") // no error with this pattern
	if target > 0 {
		files = []string{"/proc/" + strconv.Itoa(target) + "/stat"}
	}
	found := false
	for _, file := range files {
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue // collected in the meantime
		}
		if err != nil {
			return false
		}
		// "pid (name) state parent group ...", and the name can contain anything.
		close := bytes.LastIndexByte(data, ')')
		if close < 0 {
			return false
		}
		fields := strings.Fields(string(data[close+1:]))
		if len(fields) < 3 {
			return false
		}
		if target < 0 && fields[2] != strconv.Itoa(-target) {
			continue
		}
		if fields[0] != "Z" && fields[0] != "X" {
			return false
		}
		found = true
	}
	return found
}
