//go:build !windows

package mcp

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// groupEndWait bounds how long endGroup waits after the kill signal.
const groupEndWait = 2 * time.Second

// startInOwnGroup makes the child the leader of a new process group.
func startInOwnGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killGroup kills the child and everything still in its process group. It
// reports whether there was anything to kill.
func killGroup(leader *os.Process) bool {
	return !errors.Is(syscall.Kill(-leader.Pid, syscall.SIGKILL), syscall.ESRCH)
}

// endGroup kills the rest of the group and waits until nothing in it runs.
func endGroup(leader *os.Process) {
	for end := time.Now().Add(groupEndWait); killGroup(leader) && !groupEnded(leader.Pid) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
}

// groupEnded reports whether every process of the group has ended. An ended one
// stays in the group until its parent collects it, which can take long. Without
// a readable /proc, as on macOS, the answer is false.
func groupEnded(group int) bool {
	files, _ := filepath.Glob("/proc/[0-9]*/stat") // no error with this pattern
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
		fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
		if len(fields) < 18 {
			return false
		}
		if fields[2] != strconv.Itoa(group) {
			continue
		}
		// "Z" is also shown when only the main thread has ended. So the number of
		// threads counts too.
		state, threads := fields[0], fields[17]
		if (state != "Z" && state != "X") || (threads != "0" && threads != "1") {
			return false
		}
		found = true
	}
	return found
}
