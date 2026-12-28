//go:build windows

package mcp

import (
	"os"
	"os/exec"
)

// startInOwnGroup does nothing: Windows has no process groups of this kind.
func startInOwnGroup(*exec.Cmd) {}

// killGroup kills the child only and reports whether it was still running.
func killGroup(leader *os.Process) bool { return leader.Kill() == nil }

// endGroup does nothing: the child itself has ended already.
func endGroup(*os.Process) {}
