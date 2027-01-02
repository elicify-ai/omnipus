// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/preview/launcher"
	"github.com/elicify-ai/omnipus/pkg/preview/protocol"
)

// Program budgets (AD-6).
const (
	// Two CPU values, because the kernel stops a program by one clock and
	// reports the time it used by another: on Linux the reported time was
	// measured up to 4.9 s below a 60 s limit (coordination repo,
	// issue-1125/cpu-limit-measured-20270102.md). programCPUSeconds is our
	// limit, which cpuLimitKilled checks; programCPUKillSeconds is when the
	// kernel stops the program. In the app programWall usually ends a
	// program first, with its own message.
	programCPUSeconds     = 60
	programCPUKillSeconds = 70
	programWall           = 60 * time.Second
	// programFileSize is the renderer/extract file-size limit: they write no
	// file at all (MV-6); 1 MiB is a guard, not an allowance (the sandbox
	// denies the writes).
	programFileSize = 1 << 20
	programOpenFile = 64
)

// programCPULimit is the CPU limit a program is started with. Windows keeps
// programCPUSeconds: cpuLimitKilled does not apply there.
func programCPULimit() uint64 {
	if runtime.GOOS == "windows" {
		return programCPUSeconds
	}
	return programCPUKillSeconds
}

// failure is an MV-1 outcome: Message is the text after "preview_document: ".
type failure struct {
	Message string
	// Kind classifies failures that change routing (renderer failed vs. the
	// document itself being unusable).
	Kind failureKind
}

type failureKind int

const (
	failDocument failureKind = iota // the document is the problem
	failProgram                     // the program failed (protocol, crash, limit)
	failStopped                     // Stop or deadline
	failText                        // one page's text could not be extracted
)

func (f *failure) Error() string { return f.Message }

func docFailure(msg string) *failure     { return &failure{Message: msg, Kind: failDocument} }
func programFailure(msg string) *failure { return &failure{Message: msg, Kind: failProgram} }

// stopFailure maps a finished context to "stopped" or the 120 s timeout.
func stopFailure(ctx context.Context) *failure {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &failure{Message: "timed out after 120 s", Kind: failStopped}
	}
	return &failure{Message: "stopped", Kind: failStopped}
}

// protocolProgram is one start of omnipus-pdfium or extract-text.
type protocolProgram struct {
	self      string
	target    string
	args      []string
	confine   confinement
	call      *call
	maxInput  int64
	extraExes []string
	// observe, when set, is called once per confined start (the renderer's
	// testHookRendererStart; nil for extract-text).
	observe func(converterStart)
}

// run sends req with input and returns the validated response. Pages go to
// sink as they arrive (at most one frame held per program, AD-6).
func (p protocolProgram) run(ctx context.Context, req protocol.Request, input []byte, sink protocol.PageSink) (*protocol.Response, string, error) {
	req.MaxInput = p.maxInput
	hooks := hooksFor(p.confine).observedBy(p.observe)
	p.call.noteUnconfined(hooks.unconfined)
	proc, err := launcher.Start(launcher.Spec{
		Self:    p.self,
		Target:  p.target,
		Args:    p.args,
		Env:     []string{},
		Dir:     p.call.dir,
		Limits:  launcher.Limits{MemoryBytes: programMemory, CPUSeconds: programCPULimit(), FileSizeBytes: programFileSize, OpenFiles: programOpenFile, Processes: 2},
		Prepare: hooks.prepare,
		Start:   hooks.start,
	})
	if err != nil {
		return nil, hooks.unconfined, programFailure("PDF renderer failed (start: " + err.Error() + ")")
	}
	defer func() { _ = p.call.idle() }()
	if err := p.publishAndGo(proc); err != nil {
		proc.Kill("record")
		_ = proc.Wait()
		return nil, hooks.unconfined, programFailure("PDF renderer failed (" + err.Error() + ")")
	}
	wall := time.NewTimer(programWall)
	defer wall.Stop()
	go func() {
		select {
		case <-ctx.Done():
			proc.Kill("stop")
		case <-wall.C:
			proc.Kill("wall")
		case <-proc.Done():
		}
	}()
	writeErr := make(chan error, 1)
	go func() {
		writeErr <- protocol.WriteRequest(proc.Stdin, req, bytes.NewReader(input), int64(len(input)))
		// stdin stays open: closing it tells the program its parent is gone.
	}()
	resp, readErr := protocol.ReadResponse(proc.Stdout, req, sink)
	if readErr != nil {
		proc.Kill("protocol")
	}
	_ = proc.Stdin.Close()
	_, _ = io.Copy(io.Discard, proc.Stdout)
	_ = proc.Wait()
	<-writeErr
	if ctx.Err() != nil {
		return nil, hooks.unconfined, stopFailure(ctx)
	}
	if readErr != nil {
		return nil, hooks.unconfined, classifyProgramError(readErr, proc)
	}
	return resp, hooks.unconfined, nil
}

func (p protocolProgram) publishAndGo(proc *launcher.Process) error {
	id, err := identify(proc.PID, p.self)
	if err != nil {
		return fmt.Errorf("identify: %w", err)
	}
	if err := p.call.running(id, append([]string{p.self, p.target}, p.extraExes...)); err != nil {
		return fmt.Errorf("owner record: %w", err)
	}
	return proc.Go()
}

// classifyProgramError maps an exchange failure to an MV-1 outcome.
func classifyProgramError(err error, proc *launcher.Process) *failure {
	var ef *protocol.PeerError
	if errors.As(err, &ef) {
		switch ef.Code {
		case "encrypted":
			return docFailure("password-protected documents cannot be previewed")
		case "open_failed", "page_failed":
			return docFailure("the PDF could not be opened (damaged or unsupported)")
		case "pixel_cap":
			return programFailure("rendering stopped: pixel limit exceeded")
		case "frame_too_large":
			return programFailure("rendering stopped: page image size exceeded")
		case "oom":
			return programFailure("rendering stopped: memory exceeded")
		case protocol.CodeTextFailed:
			return &failure{Message: ef.Message, Kind: failText}
		default:
			return programFailure("PDF renderer failed (" + ef.Code + ")")
		}
	}
	switch proc.KillCause() {
	case launcher.MemoryKillCause:
		return programFailure("rendering stopped: memory exceeded")
	case "wall":
		return programFailure("rendering stopped: time limit exceeded")
	}
	// Output the renderer positively got wrong is its fault even after
	// programCPUSeconds of CPU: the parent killed it for that, and
	// cpuLimitKilled must not relabel it (SFH-02). Only a stream that
	// merely ended early is left to the CPU check, which is what a kill at
	// the limit produces mid-write.
	if protocol.IsMalformedOutput(err) {
		return protocolFailure(proc)
	}
	if cpuLimitKilled(proc.Wait()) {
		return programFailure("rendering stopped: CPU time exceeded")
	}
	if protocol.IsProtocolError(err) {
		return protocolFailure(proc)
	}
	if tail := filteredTail(proc.Stderr()); tail != "" {
		return programFailure("PDF renderer failed (" + tail + ")")
	}
	return programFailure("PDF renderer failed (" + err.Error() + ")")
}

// protocolFailure is the protocol outcome. A program that crashed mid-answer
// ends its stream early, and its stderr is the only trace of why, so the
// filtered tail is kept in the text when there is one (#2176).
func protocolFailure(proc *launcher.Process) *failure {
	if tail := filteredTail(proc.Stderr()); tail != "" {
		return programFailure("PDF renderer failed (protocol: " + tail + ")")
	}
	return programFailure("PDF renderer failed (protocol)")
}

// cpuLimitKilled reports a program ended by its CPU-time limit: killed by a
// signal after using at least programCPUSeconds (the kernel does that at
// programCPUKillSeconds, RLIMIT_CPU with soft = hard). The signal differs by
// system: Linux sends SIGKILL at the hard limit (kernel posix-cpu-timers), macOS
// SIGXCPU; so the signal's name or the error text cannot tell it apart, the
// CPU time used can. On Windows a process never ends by a signal, so this is
// always false there.
func cpuLimitKilled(waitErr error) bool {
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) || exitErr.ProcessState == nil || exitErr.Exited() {
		return false
	}
	used := exitErr.UserTime() + exitErr.SystemTime()
	return used >= programCPUSeconds*time.Second
}

// filteredTail keeps the last lines of a program's stderr, passed through
// the sensitive-data filters (AD-2), for the person-facing failure text.
func filteredTail(stderr string) string {
	s := strings.TrimSpace(audit.RedactCredentials(logger.ScrubSensitiveValues(stderr)))
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	return strings.Join(strings.Fields(s), " ")
}
