// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

// #2051 CodeQL clean-up (Skills & Tools #1963), spec rows spec and spec.
// Expected values come from the spec and the CA ruling
// ("CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051)"
// is cited in the gateway rows; this file pins the pkg/session rows), never
// from running the code.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// TestCodeQL2051_PersistNewSessionLockedRefusesTraversalSessionID is spec row
// spec: persistNewSessionLocked refuses, before creating any directory or
// file, a session id that is "", ".", ".context", or contains "/", "\\" or
// "..", with the same error text as validateSessionID, and creates nothing.
func TestCodeQL2051_PersistNewSessionLockedRefusesTraversalSessionID(t *testing.T) {
	for name, id := range map[string]string{
		"parent traversal": "../x",
		"current dir":      ".",
		"context dir":      ".context",
		"slash":            "a/b",
		"backslash":        `a\b`,
		"dot dot":          "a..b",
		"empty":            "",
	} {
		t.Run(name, func(t *testing.T) {
			baseDir := t.TempDir()
			us, err := NewUnifiedStore(baseDir)
			require.NoError(t, err, "fixture: build the store")
			closeStoreAtCleanup(t, us)

			meta := newSessionMeta(id, SessionTypeChat, "", "agent-2051")
			created, err := us.persistNewSessionLocked(id, meta)

			require.Error(t, err,
				"spec: the store must refuse session id %q before creating anything", id)
			require.Nil(t, created, "spec: a refused id must not return a meta record")
			require.EqualError(t, err, fmt.Sprintf("unified_store: invalid session ID %q", id),
				"spec: the refusal must reuse validateSessionID's exact error text")
			// The identity write is the first artefact of a session: for every
			// refused id, wherever the id resolves under the base dir ("" and
			// "." resolve to the store root itself), no meta.json may appear.
			_, statErr := os.Stat(filepath.Join(baseDir, id, "meta.json"))
			require.True(t, errors.Is(statErr, os.ErrNotExist),
				"spec: the refused id must not create a directory or file under the base dir")
		})
	}
}

// slog2051Capture is a raw slog.Handler capture: it keeps attribute values
// byte-for-byte so an escaping regression is observable at the record level
// (a formatted sink would conceal raw line breaks behind its own escaping).
type slog2051Capture struct {
	mu      sync.Mutex
	records []slog2051Record
}

type slog2051Record struct {
	message string
	attrs   map[string]string
}

func (c *slog2051Capture) Enabled(context.Context, slog.Level) bool { return true }

func (c *slog2051Capture) Handle(_ context.Context, r slog.Record) error {
	rec := slog2051Record{message: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, rec)
	return nil
}

func (c *slog2051Capture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *slog2051Capture) WithGroup(string) slog.Handler      { return c }

func capture2051Slog(t *testing.T) *slog2051Capture {
	t.Helper()
	logs := &slog2051Capture{}
	previous := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return logs
}

func (c *slog2051Capture) single(t *testing.T, message string) slog2051Record {
	t.Helper()
	var matches []slog2051Record
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rec := range c.records {
		if rec.message == message {
			matches = append(matches, rec)
		}
	}
	require.Len(t, matches, 1,
		"must reach the named log site exactly once; an empty capture is not evidence of escaping: %s", message)
	return matches[0]
}

// TestCodeQL2051_TranscriptCreateWarningEscapesLineBreaks is spec row spec:
// persistNewSessionLocked's "could not create empty transcript" warning logs
// the path and the error with "\n"/"\r" escaped — same message, same keys, no
// raw line break in any value. The fault is a real fileutil write fault at the
// existing test seam; no production code is involved.
func TestCodeQL2051_TranscriptCreateWarningEscapesLineBreaks(t *testing.T) {
	fault := errors.New("unified_store 3364 fault: disk full\ninjected\rsecond line")
	restore := fileutil.SetWriteFaultForTest(func(path string, data []byte) error {
		if strings.HasSuffix(filepath.ToSlash(path), "/transcript.jsonl") {
			return fault
		}
		return nil
	})
	t.Cleanup(restore)

	logs := capture2051Slog(t)
	us, err := NewUnifiedStore(t.TempDir())
	require.NoError(t, err, "fixture: build the store")
	closeStoreAtCleanup(t, us)

	// The history baseline creates the empty transcript before identity
	// publication. Remove only that empty file at the existing process-edge
	// hook so the later compatibility create genuinely reaches its write fault.
	previousPublication := chatHistoryPublicationHook
	removedTranscript := false
	chatHistoryPublicationHook = func(event chatHistoryPublicationEvent) error {
		if event.SessionID == "session-3364" && event.Point == "identity_published" {
			path := filepath.Join(us.baseDir, event.SessionID, "transcript.jsonl")
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			require.Empty(t, raw, "fixture: remove only the empty initial transcript")
			if removeErr := os.Remove(path); removeErr != nil {
				return removeErr
			}
			removedTranscript = true
		}
		return nil
	}
	t.Cleanup(func() { chatHistoryPublicationHook = previousPublication })
	meta := newSessionMeta("session-3364", SessionTypeChat, "", "agent-2051")
	_, err = us.persistNewSessionLocked("session-3364", meta)
	require.True(t, removedTranscript, "fixture: identity publication reached the real transcript removal")
	require.NoError(t, err,
		"spec: the transcript warning is non-fatal — the session itself must still be created")

	record := logs.single(t, "unified_store: could not create empty transcript")
	require.Equal(t, []string{"error", "path"}, sorted2051Keys(record.attrs),
		"spec: the warning keeps today's message and keys")
	require.Contains(t, record.attrs["error"], "unified_store 3364 fault",
		"spec: the escaped diagnostic content must survive")
	require.NotContains(t, record.attrs["error"], "\n", "spec: no raw line break may reach the record")
	require.NotContains(t, record.attrs["error"], "\r", "spec: no raw carriage return may reach the record")
	require.NotContains(t, record.attrs["path"], "\n", "spec: no raw line break may reach the record")
}

func sorted2051Keys(attrs map[string]string) []string {
	keys := make([]string, 0, len(attrs))
	for key := range attrs {
		keys = append(keys, key)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
