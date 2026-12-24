// Unit tests for rest_library_files_search_ignore.go::fileSearchSafeOpen's
// no-capability fallback (SEC-6; chief architect, 2026-12-23 16:25Z, item 2):
// when a Library root's guard supplies no RegularOpener capability
// (tools.RegularOpenerFor returns nil for it), the fallback must refuse every
// file that EXISTS — an error that is NOT fs.ErrNotExist, which the ignore
// layer counts as unreadable (the counting rule in
// pkg/filegrep/ignore.go::readIgnoreFiles: ErrNotExist is skipped uncounted,
// every other error is counted) — while a MISSING file stays missing
// (fs.ErrNotExist, never counted). A root without the capability therefore
// over-reports unreadables but never reports a real ignore file as absent.
// Expected values come from that contract, never from running the code.

package gateway

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noStatFS2205 is an fs.FS whose Open reports not-exist but which has no
// Stat method: only fs.StatFS lets the fallback ask a guard whether a name
// exists, so with this guard every open must be refused (fail-safe: counted
// unreadable, never silently absent).
type noStatFS2205 struct{}

func (noStatFS2205) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func TestFileSearchSafeOpen_NoCapabilityRefusesExistingNotMissing(t *testing.T) {
	tmp := t.TempDir()
	bound, err := os.OpenRoot(tmp)
	require.NoError(t, err)
	t.Cleanup(func() { _ = bound.Close() })
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "present.txt"), []byte("readable\n"), 0o600))

	// The no-capability shape: a plain directory FS over the bound root —
	// not a GuardCarveOuts wrapper — so tools.RegularOpenerFor returns nil
	// and fileSearchSafeOpen hands back its fallback.
	open := fileSearchSafeOpen(os.DirFS(tmp), bound)
	require.NotNil(t, open, "fileSearchSafeOpen never returns nil (documented)")

	t.Run("existing file is refused as unreadable", func(t *testing.T) {
		f, err := open("present.txt")
		require.Error(t, err, "a file that exists must be refused, never opened")
		require.Nil(t, f)
		assert.True(t, errors.Is(err, errFileSearchNoSafeOpen),
			"the refusal must be the documented no-safe-open error, got %v", err)
		assert.False(t, errors.Is(err, fs.ErrNotExist),
			"an existing file's refusal must never look like not-exist — the ignore layer would stop counting it")
	})

	t.Run("missing file stays missing", func(t *testing.T) {
		f, err := open("absent.txt")
		require.Error(t, err, "the fallback must report the name, not pretend it opened")
		require.Nil(t, f)
		assert.True(t, errors.Is(err, fs.ErrNotExist),
			"a missing file must stay missing so an absent ignore file is not counted, got %v", err)
		assert.False(t, errors.Is(err, errFileSearchNoSafeOpen),
			"a missing file must not be reported as a refusal")
	})

	t.Run("guard without stat cannot report missing", func(t *testing.T) {
		openNoStat := fileSearchSafeOpen(noStatFS2205{}, bound)
		f, err := openNoStat("whatever.txt")
		require.Error(t, err, "without Stat the fallback cannot know the name is absent, so it refuses")
		require.Nil(t, f)
		assert.True(t, errors.Is(err, errFileSearchNoSafeOpen),
			"the no-Stat guard's every open is refused (fail-safe: counted unreadable), got %v", err)
		assert.False(t, errors.Is(err, fs.ErrNotExist),
			"the stub's own not-exist answer must not leak through as the refusal")
	})
}
