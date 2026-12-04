package session

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// historyHealCause is the sanitizer; its oracle is the H1 brief: errno and
// check text survive, every path and file name is replaced, bounded length.
func TestHistoryHealCause_Sanitizes(t *testing.T) {
	long := strings.Repeat("é", chatHistoryHealCauseMax)
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, "unknown"},
		{"unix_path", &fs.PathError{Op: "open", Path: "/home/u/.omnipus/sessions/s1/transcript.jsonl", Err: fs.ErrPermission}, "open <path>: permission denied"},
		{"windows_path", &fs.PathError{Op: "remove", Path: `C:\Users\u\.omnipus\sessions\s1\.chat-history\generations\g.chi`, Err: errors.New("Access is denied.")}, "remove <path>: Access is denied."},
		{"bare_file_name", errors.New("rename checkpoint.json failed"), "rename <file> failed"},
		{"build_wrapper_unwraps", historyBuildFailure("storage_error", errors.New("no space left on device")), "no space left on device"},
		{"unavailable_keeps_reason", historyUnavailable("index_inconsistent", errors.New("canonical archive truncated")), "index_inconsistent: canonical archive truncated"},
		{"joined_and_newlines", errors.Join(historyBuildFailure("storage_error", errors.New("a\nb")), errors.New("c")), "a b; c"},
		{"class_only_wrapper", &ChatHistoryIndexBuildError{Class: "corrupt_archive"}, "corrupt_archive"},
	} {
		t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, historyHealCause(tc.err)) })
	}
	got := historyHealCause(errors.New(long))
	require.True(t, strings.HasSuffix(got, "..."))
	require.LessOrEqual(t, len(got), chatHistoryHealCauseMax+3)
	require.True(t, strings.HasPrefix(long, strings.TrimSuffix(got, "...")), "the cut keeps whole UTF-8 characters")
}

// projectionCauseStubError mirrors the gateway's projection wrapper: its Error()
// is the fixed ErrHistoryProjection text and its cause rides Unwrap. The
// sanitizer must render the cause, not swallow it behind the sentinel words
// (issue #2094 — the log must name the real defect).
type projectionCauseStubError struct{ cause error }

func (e *projectionCauseStubError) Error() string { return ErrHistoryProjection.Error() }
func (e *projectionCauseStubError) Unwrap() error { return e.cause }
func (e *projectionCauseStubError) Is(target error) bool {
	return target == ErrHistoryProjection
}

// TestHistoryHealCause_ProjectionTypedWrapperRendersCause: a projection-typed
// wrapper whose Error() is only the sentinel text renders its cause through
// HistoryHealCause, including when it rides inside the projection_error
// reason wrapper — the chain the gateway's projection-failure log receives.
func TestHistoryHealCause_ProjectionTypedWrapperRendersCause(t *testing.T) {
	cause := errors.New("invalid prepared historical frame")
	require.Equal(t, cause.Error(), historyHealCause(&projectionCauseStubError{cause: cause}),
		"a projection wrapper with only sentinel words renders its cause")
	chain := &ChatHistoryUnavailableError{Reason: "projection_error", cause: &projectionCauseStubError{cause: cause}}
	require.Equal(t, "projection_error: invalid prepared historical frame",
		HistoryHealCause(chain), "the exported sanitizer keeps the reason and the cause")
	require.Equal(t, ErrHistoryProjection.Error(), historyHealCause(ErrHistoryProjection),
		"the bare sentinel still renders")
}
