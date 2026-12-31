//go:build !s1seams

package tools

import (
	"context"
	"sync"
)

const fileChangeLockSeams = false

func tryObservedFileChangeLock(context.Context, string, *sync.Mutex) bool { return false }
func observeFileChangeLockAcquired(context.Context, string, *sync.Mutex)  {}
func fileChangeLockAcquired(string)                                       {}
func fileReadPause(*PathHandle)                                           {}
