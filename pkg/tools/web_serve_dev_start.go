// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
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

// devLogRoot names the allowed root the served folder was resolved in (the
// working folder or an attached folder, as ResolvePath matched it) as the
// handle holds it open: the name is that open folder's own entry under
// /proc/self/fd. The walk to the log so starts at the folder the handle has,
// and no path to it is looked up a second time. release closes the entry
// after the start. The name is empty when the handle carries no root or the
// root can't be opened: there is then no log.
func devLogRoot(h *PathHandle) (root string, release func()) {
	if h == nil || h.root == nil {
		return "", func() {}
	}
	dir, err := h.root.Open(".")
	if err != nil {
		slog.Warn("web_serve: the served folder's root could not be opened for the dev-server log", "error", err)
		return "", func() {}
	}
	return "/proc/self/fd/" + strconv.Itoa(int(dir.Fd())), func() {
		_ = dir.Close() // a folder handle used for looking up only
	}
}

// devLogSince returns the end of what the program wrote to its log since its
// start, as the middle part of an error text: it starts with a space and ends
// ready for the closing sentence. It reads through log only, never through the
// log's path.
func devLogSince(log *sandbox.BackgroundLog) string {
	tail, ok := log.Tail(webServeDevLogTail)
	if !ok {
		return " Its output could not be read back from " + webServeDevLogName + " in the served folder. " +
			"If that is not an ordinary file, remove it. "
	}
	out := strings.TrimSpace(strings.ToValidUTF8(string(tail), ""))
	if out == "" {
		return " It wrote no output. "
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

// devStartUntrackedText: the reservation ended while the program was starting.
const devStartUntrackedText = "web_serve: the dev server was stopped right after its start, " +
	"because its agent was removed or Omnipus is shutting down. " +
	"Start the dev server again if it is still needed."

const devStartClosingText = "web_serve: Omnipus is shutting down, so no dev server was started."

const devStartStoppedText = "web_serve: the turn was stopped while the dev server was starting, so the server was stopped too. " +
	"Start the dev server again when it is needed."
