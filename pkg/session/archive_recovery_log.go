package session

import (
	"errors"
	"io"
	"log/slog"
	"syscall"
)

// Only first open passes a report. Later ordinal maintenance neither collects
// a second report nor logs a first-open repair.
type chatRepairReport struct {
	step     string
	bytesCut int64
	linesCut int
	changed  bool
}

func (r *chatRepairReport) markFixed() {
	if r != nil {
		r.changed = true
	}
}

func (r *chatRepairReport) recordCut(n int64, lines int) {
	if r != nil {
		r.changed = true
		r.bytesCut += n
		r.linesCut += lines
	}
}

func (r chatRepairReport) log(id string, err error) {
	if err != nil {
		slog.Error("chat archive repair failed", "session_id", id, "bytes_cut", r.bytesCut, "lines_cut", r.linesCut,
			"step", r.step, "error", repairLogCause(err))
	} else if r.changed {
		slog.Info("chat archive repaired", "session_id", id, "bytes_cut", r.bytesCut, "lines_cut", r.linesCut)
	}
}

// The caller gets the original error. The log carries the system cause when
// present, but never formatting or validation errors that quote record fields.
func repairLogCause(err error) string {
	var errno syscall.Errno
	switch {
	case errors.As(err, &errno):
		return errno.Error()
	case errors.Is(err, io.ErrUnexpectedEOF):
		return io.ErrUnexpectedEOF.Error()
	case errors.Is(err, errOrdinalCorrupt):
		return errOrdinalCorrupt.Error()
	default:
		return "could not verify saved data"
	}
}
