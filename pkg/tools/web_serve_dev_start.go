// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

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
	webServeDevLogUnread    = " Its output could not be read back from " + webServeDevLogName + " in the served folder. "
	webServeDevLogTail      = 2000
	// webServeDevCollectWait is how long a result waits for a program that
	// has ended to be collected, when its stop did not end everything.
	webServeDevCollectWait = 2 * time.Second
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

const devOutputTooLong = "The command’s output was too long to show."

type devOutputExcerpt struct {
	text    string
	omitted bool
}

func (e devOutputExcerpt) result(agentText, sentence string) *ToolResult {
	if e.omitted {
		sentence += " " + devOutputTooLong
	}
	return devErrorResult(agentText, sentence, e.text)
}

// devLogSince reads only this start's output, through its open log. It returns
// the middle of the agent's diagnostic and the excerpt shown on the card.
func devLogSince(log *sandbox.BackgroundLog) (string, devOutputExcerpt) {
	// The extra byte tells us the output was cut and lets a delimiter just
	// before the visible byte limit count as the start of a complete excerpt.
	tail, ok := log.Tail(webServeDevLogTail + 1)
	if !ok {
		return webServeDevLogUnread, devOutputExcerpt{}
	}
	cut := len(tail) > webServeDevLogTail
	if cut {
		// A trailing line break does not leave any output to show.
		boundary := bytes.IndexByte(bytes.TrimRightFunc(tail, unicode.IsSpace), '\n')
		if boundary < 0 {
			boundary = bytes.IndexByte(tail, ' ')
		}
		if boundary < 0 {
			tail = nil
		} else {
			tail = tail[boundary+1:]
		}
	}
	out := strings.TrimSpace(strings.ToValidUTF8(string(tail), ""))
	if out == "" {
		if cut {
			return " " + devOutputTooLong + " ", devOutputExcerpt{omitted: true}
		}
		return " It wrote no output. ", devOutputExcerpt{}
	}
	return " Its last output:\n" + out + "\n", devOutputExcerpt{text: out}
}

// devOutput is one start's output for its error texts. The output is read
// while the program runs; when the program has been collected, finish keeps
// its end and closes the log, which stays open until then because the program
// writes to it.
type devOutput struct {
	mu         sync.Mutex
	log        *sandbox.BackgroundLog
	logIssue   sandbox.BackgroundLogIssue
	last       string
	lastOutput devOutputExcerpt
	closed     bool
	finished   chan struct{} // closed by finish
}

func newDevOutput(log *sandbox.BackgroundLog, issue sandbox.BackgroundLogIssue) *devOutput {
	return &devOutput{log: log, logIssue: issue, finished: make(chan struct{})}
}

// readLog explains a known loss of output, or reads only this start's log.
// The caller holds o.mu.
func (o *devOutput) readLog() (string, devOutputExcerpt) {
	switch o.logIssue {
	case sandbox.BackgroundLogFolderInUse:
		return " Another dev server was running in the same folder, so this start's output was not kept. " +
			"To see it, start again when the other one has ended. ", devOutputExcerpt{}
	case sandbox.BackgroundLogNotOrdinary:
		return webServeDevLogUnread + "Remove " + webServeDevLogName + " before trying again; it is not an ordinary file. ", devOutputExcerpt{}
	default:
		return devLogSince(o.log)
	}
}

// text returns the output so far, or all of it after finish.
func (o *devOutput) text() (string, devOutputExcerpt) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return o.last, o.lastOutput
	}
	return o.readLog()
}

// finish keeps the output's end and closes the log. Call it once, when the
// program has been collected.
func (o *devOutput) finish() {
	o.mu.Lock()
	o.last, o.lastOutput = o.readLog()
	o.log.Close()
	o.closed = true
	o.mu.Unlock()
	close(o.finished)
}

// devStarted is one started dev server on its way to a link.
type devStarted struct {
	token string
	port  int32
	child *sandbox.DevServerChild
	out   *devOutput
}

// The two reasons of awaitDevStart's last look that are the tool's own.
var (
	errDevProgramEnded = errors.New("the program has ended")
	errDevTurnStopped  = errors.New("the turn was stopped")
)

// awaitDevStart waits until the started dev server's port answers, as long as
// the program is still running, and then takes the last look before the link
// is handed out. nil means the link may be handed out. Every other end stops
// the server and is the error result to return: it says what happened, shows
// the program's own last output where that helps, and says whether something
// of the server still runs.
func (t *WebServeTool) awaitDevStart(ctx context.Context, s devStarted) *ToolResult {
	switch awaitDevServer(ctx, s.port, s.child.Ended()) {
	case devStartUp:
	case devStartEnded:
		return t.devEndedResult(s, "before")
	case devStartStopped:
		return t.devTurnStoppedResult(s)
	default:
		stopErr := t.devReg.StopStartedPreview(s.token, s.child)
		s.awaitCollected(stopErr)
		output, tail := s.out.text()
		if stopErr != nil {
			return tail.result(devStartTimeoutNotStoppedText(s.port, output, stopErr),
				devStopFailureMessage("The development server didn’t answer in time", stopErr))
		}
		return tail.result(devStartTimeoutText(s.port, output),
			"I stopped the development server because it didn’t answer in time.")
	}

	// The port answers. One more look, in one step against the registry: the
	// reservation still exists (agent not removed, Omnipus not closing), the
	// program still runs, and the turn was not stopped. A stop that comes
	// after this step ends the link like any other stop.
	if t.devBeforePublish != nil {
		t.devBeforePublish()
	}
	err := t.devReg.FinishStart(s.token, func() error {
		select {
		case <-s.child.Ended():
			return errDevProgramEnded
		default:
		}
		if ctx.Err() != nil {
			return errDevTurnStopped
		}
		return nil
	})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errDevTurnStopped):
		return t.devTurnStoppedResult(s)
	case errors.Is(err, errDevProgramEnded), s.child.EndedByItself():
		return t.devEndedResult(s, "right after")
	}
	// The reservation was taken away: whoever did that stops the server.
	return s.revokedResult(t.devReg.StopStartedPreview(s.token, s.child))
}

// awaitCollected waits until the program has been collected and its output
// is complete. After a stop that ended everything that follows at once. After
// any other stop the program may still run, so the wait is short.
func (s devStarted) awaitCollected(stopErr error) {
	if stopErr == nil {
		<-s.out.finished
		return
	}
	select {
	case <-s.out.finished:
	case <-time.After(webServeDevCollectWait):
	}
}

// devEndedResult is the result when the program has ended. The registry ends
// what the program left in its group and collects it; this waits for that.
// when is "before" or "right after": the end relative to the port's answer.
func (t *WebServeTool) devEndedResult(s devStarted, when string) *ToolResult {
	<-s.out.finished
	// The stop is over; this only reads its outcome.
	stopErr := t.devReg.StopStartedPreview(s.token, s.child)
	if !s.child.EndedByItself() {
		// It ended because its reservation was taken away first.
		return s.revokedResult(stopErr)
	}
	output, tail := s.out.text()
	how := devEndedHow(s.child)
	if stopErr != nil {
		return tail.result(devStartEndedNotStoppedText(when, s.port, how, output, stopErr),
			devStopFailureMessage("The development command ended", stopErr))
	}
	return tail.result(devStartEndedText(when, s.port, how, output),
		"The development command ended before I could open the preview.")
}

func (t *WebServeTool) devTurnStoppedResult(s devStarted) *ToolResult {
	stopErr := t.devReg.StopStartedPreview(s.token, s.child)
	_, tail := s.out.text()
	if stopErr != nil {
		return tail.result(devStartStoppedNotStoppedText(s.port, stopErr),
			devStopFailureMessage("I stopped the preview start", stopErr))
	}
	return tail.result(devStartStoppedText, "I stopped the preview before it was ready.")
}

func (s devStarted) revokedResult(stopErr error) *ToolResult {
	_, tail := s.out.text()
	if stopErr != nil {
		return tail.result(devStartUntrackedNotStoppedText(s.port, stopErr),
			devStopFailureMessage("I stopped the preview start", stopErr))
	}
	return tail.result(devStartUntrackedText, "The preview was stopped before it was ready.")
}

func devStopFailureMessage(outcome string, stopErr error) string {
	if errors.Is(stopErr, sandbox.ErrDevServerStopPending) {
		return outcome + ", but the server may still be running."
	}
	return outcome + ", but part of the server is still running."
}

func devErrorResult(agentText, sentence, output string) *ToolResult {
	if output != "" {
		sentence += "\n\nLast output:\n" + output
	}
	// Use ForUser on the card, not as a second message in chat.
	return &ToolResult{IsError: true, ForLLM: agentText, ForUser: sentence, Silent: true}
}

// devEndedHow says how a collected program ended, for devStartEndedText: its
// exit code, or the signal that ended it.
func devEndedHow(child *sandbox.DevServerChild) string {
	state, err := child.State()
	switch {
	case err != nil:
		return fmt.Sprintf("its exit status could not be read: %v", err)
	case state == nil:
		return "its exit status could not be read"
	}
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return "it was ended by signal: " + status.Signal().String()
	}
	return "exit code " + strconv.Itoa(state.ExitCode())
}

// The texts an agent gets when a dev server did not come up, and often passes
// on to a person: what happened, what the program itself said, one next step.

func devStartEndedText(when string, port int32, how, output string) string {
	return fmt.Sprintf("web_serve: the dev server command ended %s port %d answered (%s).%s"+
		"Correct what the output names, then start the dev server again.", when, port, how, output)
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

// The same four ends when the stop did not end the server: the text never
// says "stopped" for something that still runs.

// devNotStoppedText is the closing part of such a text. stopErr is the stop's
// outcome: something still runs after the forced stop, or the stop had not
// ended yet.
func devNotStoppedText(port int32, stopErr error) string {
	state := "Something of the dev server did not end when it was stopped and is still running"
	if errors.Is(stopErr, sandbox.ErrDevServerStopPending) {
		state = "The stop of the dev server had not ended yet, so something of it may still be running"
	}
	return fmt.Sprintf("%s; it can keep port %d busy. No preview link was created. "+
		"Tell the person that it has to be ended by hand.", state, port)
}

func devStartEndedNotStoppedText(when string, port int32, how, output string, stopErr error) string {
	return fmt.Sprintf("web_serve: the dev server command ended %s port %d answered (%s).%s%s",
		when, port, how, output, devNotStoppedText(port, stopErr))
}

func devStartTimeoutNotStoppedText(port int32, output string, stopErr error) string {
	return fmt.Sprintf("web_serve: port %d did not answer within %d s.%s%s",
		port, int(webServeDevServerStartupWait.Seconds()), output, devNotStoppedText(port, stopErr))
}

func devStartUntrackedNotStoppedText(port int32, stopErr error) string {
	return "web_serve: the dev server's start was given up, because its agent was removed or Omnipus is shutting down. " +
		devNotStoppedText(port, stopErr)
}

func devStartStoppedNotStoppedText(port int32, stopErr error) string {
	return "web_serve: the turn was stopped while the dev server was starting. " + devNotStoppedText(port, stopErr)
}
