// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// webServeDevServerStartupWait is how long a started dev server that is still
// running gets until its port answers. A cold `npm run dev` needs far more
// than a few seconds.
var webServeDevServerStartupWait = 60 * time.Second

const (
	webServeDevProbeEvery   = 250 * time.Millisecond
	webServeDevProbeTimeout = 200 * time.Millisecond
	webServeDevLogName      = ".dev-server.log" // sandbox.SpawnBackgroundChild writes it
	webServeDevLogTail      = 2000
)

// devStart is how the wait for a started dev server ended.
type devStart int

const (
	devStartUp      devStart = iota // the port answers
	devStartEnded                   // the program ended first
	devStartStopped                 // the turn was stopped
	devStartTimeout                 // still running, port silent
)

// awaitDevServer waits until the dev server's port answers. It ends at once
// when the program ends (exited is closed) or the turn is stopped.
func awaitDevServer(ctx context.Context, port int32, exited <-chan struct{}) devStart {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.NewTimer(webServeDevServerStartupWait)
	defer deadline.Stop()
	tick := time.NewTicker(webServeDevProbeEvery)
	defer tick.Stop()
	for {
		select {
		case <-exited:
			// An answer on the port now would not be this program's.
			return devStartEnded
		default:
		}
		if conn, err := net.DialTimeout("tcp", addr, webServeDevProbeTimeout); err == nil {
			_ = conn.Close()
			return devStartUp
		}
		select {
		case <-exited:
			return devStartEnded
		case <-ctx.Done():
			return devStartStopped
		case <-deadline.C:
			return devStartTimeout
		case <-tick.C:
		}
	}
}

// devLogSize is the size of the dev-server log in dir before a start, so that
// only this start's output is shown afterwards. 0 when there is none yet.
func devLogSize(dir string) int64 {
	info, err := os.Stat(filepath.Join(dir, webServeDevLogName))
	if err != nil {
		return 0
	}
	return info.Size()
}

// devLogSince returns the end of what the program wrote to its log since from,
// as the middle part of an error text: it starts with a space and ends ready
// for the closing sentence.
func devLogSince(dir string, from int64) string {
	const none = " It wrote no output. "
	f, err := os.Open(filepath.Join(dir, webServeDevLogName))
	if err != nil {
		return none
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= from {
		return none
	}
	start := from
	if info.Size()-start > webServeDevLogTail {
		start = info.Size() - webServeDevLogTail
	}
	buf := make([]byte, info.Size()-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && err != io.EOF {
		return none
	}
	out := strings.TrimSpace(strings.ToValidUTF8(string(buf[:n]), ""))
	if out == "" {
		return none
	}
	return " Its last output:\n" + out + "\n"
}

// The texts an agent gets when a dev server did not come up, and often passes
// on to a person: what happened, what the program itself said, one next step.

func devStartEndedText(port int32, exitCode int, output string) string {
	return fmt.Sprintf("web_serve: the dev server command ended before port %d answered (exit code %d).%s"+
		"Correct what the output names, then start the dev server again.", port, exitCode, output)
}

func devStartTimeoutText(port int32, output string) string {
	return fmt.Sprintf("web_serve: the dev server was still running, but port %d did not answer within %d s, so it was stopped.%s"+
		"Check that the command listens on the PORT and HOST it is given, then start the dev server again.",
		port, int(webServeDevServerStartupWait.Seconds()), output)
}

const devStartStoppedText = "web_serve: the turn was stopped while the dev server was starting, so the server was stopped too. " +
	"Start the dev server again when it is needed."
