// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build s1seams

package testseam

import (
	"io"
	"strings"
	"sync/atomic"
)

// ---- H43: egress-token mint entry -----------------------------------------

type mintObserver struct{ fn func(kind string) }

var mintHook atomic.Pointer[mintObserver]

// ObserveEgressTokenMints registers fn to be called, synchronously, at the
// entry of every egress-token mint (kind is EgressTokenOnce or
// EgressTokenSession). It is called before the random bytes are drawn, so a
// mint that later fails or whose token is discarded is still counted. fn never
// receives token bytes. restore puts back the previous registration; call it
// in t.Cleanup.
func ObserveEgressTokenMints(fn func(kind string)) (restore func()) {
	prev := mintHook.Swap(&mintObserver{fn: fn})
	return func() { mintHook.Store(prev) }
}

// EgressTokenMinted marks the entry of an egress-token mint.
func EgressTokenMinted(kind string) {
	if o := mintHook.Load(); o != nil && o.fn != nil {
		o.fn(kind)
	}
}

// ---- H44: foreground capture cap and input observer -----------------------

type captureConfig struct {
	capBytes int
	observe  func(stream string, p []byte)
}

var captureHook atomic.Pointer[captureConfig]

// SetForegroundCapture changes the foreground command's output capture
// (sandbox.runOnCurrentThread, the real cappedBuffer for "stdout" and
// "stderr"). capBytes > 0 replaces the 4 MiB cap; capBytes <= 0 keeps it.
// observe, when non-nil, is called synchronously with a copy of every byte
// slice written into the capture buffer, before the cap truncates it: these
// are the bytes after programs.Attach's masking writer. The setting is read
// when a command starts. restore puts back the previous setting.
func SetForegroundCapture(capBytes int, observe func(stream string, p []byte)) (restore func()) {
	prev := captureHook.Swap(&captureConfig{capBytes: capBytes, observe: observe})
	return func() { captureHook.Store(prev) }
}

// CaptureCap returns the cap for one foreground stream.
func CaptureCap(_ string, capBytes int) int {
	if c := captureHook.Load(); c != nil && c.capBytes > 0 {
		return c.capBytes
	}
	return capBytes
}

// CaptureWriter wraps one foreground stream's capture buffer with the
// registered observer, if any.
func CaptureWriter(stream string, w io.Writer) io.Writer {
	c := captureHook.Load()
	if c == nil || c.observe == nil {
		return w
	}
	return &observedWriter{stream: stream, w: w, observe: c.observe}
}

type observedWriter struct {
	stream  string
	w       io.Writer
	observe func(stream string, p []byte)
}

func (o *observedWriter) Write(p []byte) (int, error) {
	o.observe(o.stream, append([]byte(nil), p...))
	return o.w.Write(p)
}

// ---- H45: background pipe read fault --------------------------------------

type pipeFault struct {
	fn func(sessionID, stream string, readSoFar int64) error
}

var pipeFaultHook atomic.Pointer[pipeFault]

// SetBackgroundPipeReadFault registers fn on the read end of every background
// command's output pipe (tools.ExecTool.runBackground), for pipes created
// while it is registered. A background child's stdout and stderr share ONE
// merged pipe (so the child's write order is kept), which carries the stream
// label "stdout". After every read that returned bytes, fn is called with the
// session id, that stream label and the total bytes read so far on the pipe.
// A non-nil error is a read fault: the
// bytes of that read are still delivered, the read returns the error (so the
// product's read loop sees a non-EOF error), and the pipe's read end is closed
// with that error, so the child's further writes fail instead of blocking.
// restore puts back the previous registration.
func SetBackgroundPipeReadFault(fn func(sessionID, stream string, readSoFar int64) error) (restore func()) {
	prev := pipeFaultHook.Swap(&pipeFault{fn: fn})
	return func() { pipeFaultHook.Store(prev) }
}

// BackgroundPipeReader wraps one background pipe's read end with the
// registered fault hook, if any.
func BackgroundPipeReader(sessionID, stream string, r *io.PipeReader) io.Reader {
	f := pipeFaultHook.Load()
	if f == nil || f.fn == nil {
		return r
	}
	return &faultingReader{sessionID: sessionID, stream: stream, r: r, fn: f.fn}
}

type faultingReader struct {
	sessionID string
	stream    string
	r         *io.PipeReader
	fn        func(sessionID, stream string, readSoFar int64) error
	read      int64
}

func (f *faultingReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if n > 0 {
		f.read += int64(n)
		if ferr := f.fn(f.sessionID, f.stream, f.read); ferr != nil {
			_ = f.r.CloseWithError(ferr) // io.PipeReader.CloseWithError always returns nil
			return n, ferr
		}
	}
	return n, err
}

// ---- H42: program account-check launch barrier ----------------------------

type checkLaunchHook struct {
	fn func(entryID string, generation int64)
}

var checkLaunchBarrier atomic.Pointer[checkLaunchHook]

// SetBeforeCheckLaunch registers fn at the start of every program
// account-check launch goroutine (programs.Service.launchLocked): after the
// reservation is recorded and the service lock is released, before any store
// read and before the check process can start. fn runs on the launch
// goroutine, so blocking in it pauses only that launch; another paste can
// commit, reserve and launch meanwhile. entryID is the program entry id and
// generation the connection generation that launch was reserved for. restore
// puts back the previous registration.
func SetBeforeCheckLaunch(fn func(entryID string, generation int64)) (restore func()) {
	prev := checkLaunchBarrier.Swap(&checkLaunchHook{fn: fn})
	return func() { checkLaunchBarrier.Store(prev) }
}

// BeforeCheckLaunch calls the registered launch barrier, if any.
func BeforeCheckLaunch(entryID string, generation int64) {
	if h := checkLaunchBarrier.Load(); h != nil && h.fn != nil {
		h.fn(entryID, generation)
	}
}

// ---- #2310: created-picture save barrier ----------------------------------

type pictureSaveHook struct {
	fn func(callID string)
}

var pictureSaveBarrier atomic.Pointer[pictureSaveHook]

// SetBeforePictureSave registers fn directly before create_image writes the
// picture file (tools.CreateImageTool.finish): after the provider's picture
// was checked and the call was counted, before the file exists. fn runs on
// the tool call's goroutine, so blocking in it holds only that call, and the
// wait counts against the call's finish time limit. fn gets only the tool
// call id: no picture, prompt, key or path. restore puts back the previous
// registration.
func SetBeforePictureSave(fn func(callID string)) (restore func()) {
	prev := pictureSaveBarrier.Swap(&pictureSaveHook{fn: fn})
	return func() { pictureSaveBarrier.Store(prev) }
}

// BeforePictureSave calls the registered save barrier, if any.
func BeforePictureSave(callID string) {
	if h := pictureSaveBarrier.Load(); h != nil && h.fn != nil {
		h.fn(callID)
	}
}

// ---- #2310: new-file write and cleanup failure -----------------------------

type newFileFailureHook struct {
	fn func(operation string) error
}

var newFileFailure atomic.Pointer[newFileFailureHook]

// New-file operations reported to NewFileFailure.
const (
	// NewFileWrite is asked after the new file is open, before its content is
	// written.
	NewFileWrite = "write"
	// NewFileCleanup is asked before an unfinished new file is removed.
	NewFileCleanup = "cleanup"
)

// SetNewFileFailure registers fn for the writing of a new file
// (tools.PathHandle.WriteNew). fn is asked with NewFileWrite after the new
// file is open, and with NewFileCleanup when that file is to be removed after
// a failure. An error from fn takes the place of the operation: the content is
// not written, or the file is not removed, and the operation fails with that
// error. nil lets the operation run. fn runs on the writer's goroutine and
// gets only the operation: no name, path or content. restore puts back the
// previous registration.
func SetNewFileFailure(fn func(operation string) error) (restore func()) {
	prev := newFileFailure.Swap(&newFileFailureHook{fn: fn})
	return func() { newFileFailure.Store(prev) }
}

// NewFileFailure returns the failure the registered function gives for
// operation, nil if none is registered.
func NewFileFailure(operation string) error {
	if h := newFileFailure.Load(); h != nil && h.fn != nil {
		return h.fn(operation)
	}
	return nil
}

// ---- #2310: tool start barrier ---------------------------------------------

type toolStartHook struct {
	fn func(toolCallID string)
}

var toolStartBarrier atomic.Pointer[toolStartHook]

// SetBeforeToolStart registers fn directly before a tool call is made the
// started call of its turn (agent startCall): after the loop's last check for
// an accepted Stop, before the reservation that is decided against Stop. fn
// runs on the turn's goroutine, so blocking in it holds only that turn, and no
// lock is held. A step of browser_steps does not pass here. fn gets only the
// tool call id. restore puts back the previous registration.
func SetBeforeToolStart(fn func(toolCallID string)) (restore func()) {
	prev := toolStartBarrier.Swap(&toolStartHook{fn: fn})
	return func() { toolStartBarrier.Store(prev) }
}

// BeforeToolStart calls the registered start barrier, if any.
func BeforeToolStart(toolCallID string) {
	if h := toolStartBarrier.Load(); h != nil && h.fn != nil {
		h.fn(toolCallID)
	}
}

var toolStartSavedBarrier atomic.Pointer[toolStartHook]

// SetAfterToolStart registers fn after the start write attempt and before
// body entry. The callback runs on the turn goroutine without a lock held.
func SetAfterToolStart(fn func(toolCallID string)) (restore func()) {
	prev := toolStartSavedBarrier.Swap(&toolStartHook{fn: fn})
	return func() { toolStartSavedBarrier.Store(prev) }
}

// AfterToolStart calls the registered post-write barrier, if any.
func AfterToolStart(toolCallID string) {
	if h := toolStartSavedBarrier.Load(); h != nil && h.fn != nil {
		h.fn(toolCallID)
	}
}

// ---- #2310: picture count write barrier -------------------------------------

type imageCallWriteHook struct {
	begun func(sessionID string)
	ended func(sessionID string, late bool, err error)
}

var imageCallWriteBarrier atomic.Pointer[imageCallWriteHook]

// SetImageCallWrite registers two functions on the write of a picture count
// (session.UnifiedStore.AppendImageCall); either may be nil.
//
// begun is called when the write has begun: it was admitted under the lock of
// the session, and the entry is not written yet. It runs on the goroutine of
// the write and holds the lock of the session while it blocks, so the caller
// of AppendImageCall can stop waiting in that time.
//
// ended is called once for every write that began, after it returned and
// after its outcome was logged. late says that the caller had stopped waiting
// before the write returned, and err is the outcome of the write.
//
// Both get only the session id. restore puts back the previous registration.
func SetImageCallWrite(
	begun func(sessionID string), ended func(sessionID string, late bool, err error),
) (restore func()) {
	prev := imageCallWriteBarrier.Swap(&imageCallWriteHook{begun: begun, ended: ended})
	return func() { imageCallWriteBarrier.Store(prev) }
}

// ImageCallWriteBegun calls the registered begun function, if any.
func ImageCallWriteBegun(sessionID string) {
	if h := imageCallWriteBarrier.Load(); h != nil && h.begun != nil {
		h.begun(sessionID)
	}
}

// ImageCallWriteEnded calls the registered ended function, if any.
func ImageCallWriteEnded(sessionID string, late bool, err error) {
	if h := imageCallWriteBarrier.Load(); h != nil && h.ended != nil {
		h.ended(sessionID, late, err)
	}
}

// ---- #2310: image model write barrier ---------------------------------------

type imageModelWriteHook struct {
	fn func(provider, model string)
}

var imageModelWriteBarrier atomic.Pointer[imageModelWriteHook]

// SetBeforeImageModelWrite registers fn at the start of the gateway's write of
// the image model (writeImageModel, behind PUT and DELETE
// /api/v1/providers/image-model): before the write waits for the lock that
// orders the config writers, so before it reads the pair in use. fn runs on
// the goroutine of the request, so blocking in it holds only that request.
// provider and model are the asked pair, both "" when the pair is removed.
// restore puts back the previous registration.
func SetBeforeImageModelWrite(fn func(provider, model string)) (restore func()) {
	prev := imageModelWriteBarrier.Swap(&imageModelWriteHook{fn: fn})
	return func() { imageModelWriteBarrier.Store(prev) }
}

// BeforeImageModelWrite calls the registered write barrier, if any.
func BeforeImageModelWrite(provider, model string) {
	if h := imageModelWriteBarrier.Load(); h != nil && h.fn != nil {
		h.fn(provider, model)
	}
}

// maskFailureText is the fixed text of the panic that MaskFailure raises. It
// never holds the masked text or the marker.
const maskFailureText = "testseam: masking failure asked for by a test"

var maskFailureMarker atomic.Pointer[string]

// SetMaskFailureFor makes the log masker (logger.MaskSecretTextOrFailure) fail
// for every text that contains marker: the masker calls MaskFailure after the
// check for empty text and after its recovery from a panic is in place, before
// any masking rule runs, and MaskFailure panics there, so the masker reports a
// failure for that text. No registered function sees the text. An empty marker
// switches nothing on. restore puts back the previous registration.
func SetMaskFailureFor(marker string) (restore func()) {
	prev := maskFailureMarker.Swap(&marker)
	return func() { maskFailureMarker.Store(prev) }
}

// MaskFailure panics with a fixed text when text contains the registered
// marker.
func MaskFailure(text string) {
	if m := maskFailureMarker.Load(); m != nil && *m != "" && strings.Contains(text, *m) {
		panic(maskFailureText)
	}
}
