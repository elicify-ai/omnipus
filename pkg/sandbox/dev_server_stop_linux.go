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
// /proc, for the process and for each of its threads. A process whose first
// thread has ended while another thread runs shows Z itself, so the threads
// are read too. An ended process stays listed until its parent collects it,
// and when the gateway is the first process of a container nobody may do that
// for a process whose parent is gone. Any doubt (unreadable /proc, a line that
// can't be read) answers false, so the caller keeps waiting and signalling.
func devServerOnlyEnded(target int) bool {
	files, globErr := filepath.Glob("/proc/[0-9]*/stat")
	if globErr != nil {
		return false // only a malformed pattern fails; counted as doubt
	}
	if target > 0 {
		files = []string{"/proc/" + strconv.Itoa(target) + "/stat"}
	}
	found := false
	for _, file := range files {
		state, group, err := procStatState(file)
		if errors.Is(err, errProcGone) {
			continue // collected in the meantime
		}
		if err != nil {
			return false
		}
		if target < 0 && group != strconv.Itoa(-target) {
			continue
		}
		if !procStateEnded(state) || !procThreadsEnded(filepath.Dir(file)) {
			return false
		}
		found = true
	}
	return found
}

// procThreadsEnded reports that every thread listed under procDir/task has
// ended. A thread that is collected in the meantime counts as ended.
func procThreadsEnded(procDir string) bool {
	threads, globErr := filepath.Glob(procDir + "/task/[0-9]*/stat")
	if globErr != nil {
		return false // only a malformed pattern fails; counted as doubt
	}
	for _, file := range threads {
		state, _, err := procStatState(file)
		if errors.Is(err, errProcGone) {
			continue
		}
		if err != nil || !procStateEnded(state) {
			return false
		}
	}
	return true
}

func procStateEnded(state string) bool { return state == "Z" || state == "X" }

var (
	errProcGone     = errors.New("no such process")
	errProcStatLine = errors.New("unreadable stat line")
)

// procStatState reads the state and the process group from a stat file of
// /proc: "pid (name) state parent group ...", and the name can contain
// anything. errProcGone when the process or thread is no longer listed.
func procStatState(file string) (state, group string, err error) {
	// #nosec G304 -- file is a /proc stat path built from numbers the kernel lists.
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return "", "", errProcGone
	}
	if err != nil {
		return "", "", err
	}
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return "", "", errProcStatLine
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 3 {
		return "", "", errProcStatLine
	}
	return fields[0], fields[2], nil
}
