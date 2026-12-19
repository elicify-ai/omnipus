package gateway

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"syscall"
)

// safeLogString removes line breaks that could forge new structured-log
// records while preserving their escaped diagnostic content.
func safeLogString(value string) string {
	value = strings.ReplaceAll(value, "\n", "\\n")
	return strings.ReplaceAll(value, "\r", "\\r")
}

// safeLogValue quotes value with Go %q so a slog attribute cannot contain a
// raw ASCII control (U+0000-U+001F or U+007F). Printable text stays readable
// inside the quotes. The result is for log records only: do not return it to
// a client, and do not wrap it into an error that is returned to a caller.
func safeLogValue(value string) string {
	return fmt.Sprintf("%q", value)
}

// safeLogArgs makes request-derived values safe for structured logs: strings,
// errors, []string slices, and fmt.Stringer values all end in safeLogString —
// no user-supplied value can forge a log record ending (fix11, CodeQL
// go/log-injection) — while numbers and booleans stay machine-readable.
func safeLogArgs(args ...any) []any {
	safe := make([]any, 0, len(args))
	for _, arg := range args {
		switch value := arg.(type) {
		case nil:
			safe = append(safe, value)
		case string:
			safe = append(safe, safeLogString(value))
		case error:
			safe = append(safe, safeLogString(value.Error()))
		case []string:
			safe = append(safe, safeLogString(strings.Join(value, ", ")))
		case fmt.Stringer:
			safe = append(safe, safeLogString(value.String()))
		default:
			safe = append(safe, value)
		}
	}
	return safe
}

// configWriteFailureKind names, in fixed words, why a Settings writer's config
// write failed, for its log line. The cause TEXT is never logged by those
// writers: it can carry a credential reference name from the in-memory
// refresh's credential resolution (CodeQL go/clear-text-logging; same rule as
// PUT /performance, PR #932), and refreshConfigAndRewireServices logs its own
// load, roster and credential causes. Only the class of failure leaves here.
func configWriteFailureKind(err error) string {
	var refusal *requestRefusalError
	var refreshErr *configRefreshError
	switch {
	case err == nil:
		return "none"
	case errors.As(err, &refusal):
		return "refused by a settings guard (the refusal is sent to the client)"
	case errors.As(err, &refreshErr):
		return "saved, in-memory refresh failed (cause logged by refreshConfigAndRewireServices)"
	case errors.Is(err, fs.ErrPermission):
		return "config.json could not be written: permission denied"
	case errors.Is(err, syscall.ENOSPC):
		return "config.json could not be written: no space left on device"
	case errors.Is(err, fs.ErrNotExist):
		return "config.json could not be written: a path does not exist"
	default:
		return "config write failed (cause text not logged: it can name a credential reference)"
	}
}

func logsafeDebug(msg string, args ...any) { slog.Debug(msg, safeLogArgs(args...)...) }
func logsafeInfo(msg string, args ...any)  { slog.Info(msg, safeLogArgs(args...)...) }
func logsafeWarn(msg string, args ...any)  { slog.Warn(msg, safeLogArgs(args...)...) }
func logsafeError(msg string, args ...any) { slog.Error(msg, safeLogArgs(args...)...) }
