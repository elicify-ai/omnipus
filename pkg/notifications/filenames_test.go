// filenames_test.go — notifications spec T-08 / §15.2 (DS-NAME): per-user
// files are named from a SHA-256 of the username — `u_<64 lowercase hex>.json`
// for entries and `u_<same hex>.prefs.json` for preferences — in one flat
// directory. Case-differing and non-ASCII usernames therefore map to
// different files, storage metacharacters never reach a filename, and a file
// whose rows name a different user is unreadable for this one (entries not
// shown, file quarantined, one ERROR — the §15.2 rule, handled like a corrupt
// file per store.go's quarantine path). Every expected filename below is
// derived from §15.2 itself, never from the current sanitize() output.

package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// specEntryFileName is the §15.2 naming rule itself, applied to entries.
func specEntryFileName(username string) string {
	sum := sha256.Sum256([]byte(username))
	return "u_" + hex.EncodeToString(sum[:]) + ".json"
}

var hashNamePattern = regexp.MustCompile(`^u_[0-9a-f]{64}\.json$`)

func TestRecipientFileNames(t *testing.T) {
	t.Run("exact_hash_name", func(t *testing.T) {
		s := newTestStore(t)
		assert.Equal(t, filepath.Join(s.dir, specEntryFileName("dana")), s.userFile("dana"),
			"§15.2: the entries file is u_<sha256(username)>.json")
	})

	t.Run("case_differing_usernames_get_different_files", func(t *testing.T) {
		s := newTestStore(t)
		assert.NotEqual(t, s.userFile("dana"), s.userFile("Dana"),
			"§15.2: usernames differing only in case hash to different files")
	})

	t.Run("unicode_username_is_hashed", func(t *testing.T) {
		s := newTestStore(t)
		name := filepath.Base(s.userFile("知"))
		assert.True(t, hashNamePattern.MatchString(name),
			"§15.2: a non-ASCII username hashes to u_<64 hex>.json, got %q", name)
	})

	t.Run("reserved_device_name_is_hashed", func(t *testing.T) {
		s := newTestStore(t)
		name := filepath.Base(s.userFile("CON"))
		assert.True(t, hashNamePattern.MatchString(name),
			"§15.2 (DS-NAME reserved names): CON.json is never a filename, got %q", name)
	})

	t.Run("three_hundred_char_username_is_hashed", func(t *testing.T) {
		s := newTestStore(t)
		name := filepath.Base(s.userFile(strings.Repeat("a", 300)))
		assert.Len(t, name, len("u_")+64+len(".json"),
			"§15.2: the filename carries the digest, never the username, got %d chars", len(name))
	})

	t.Run("path_characters_are_hashed", func(t *testing.T) {
		s := newTestStore(t)
		name := filepath.Base(s.userFile("../etc/passwd"))
		assert.True(t, hashNamePattern.MatchString(name),
			"§15.2: path metacharacters never reach a filename, got %q", name)
		assert.NotContains(t, name, "..")
	})

	t.Run("empty_username_is_rejected_with_no_file", func(t *testing.T) {
		s := newTestStore(t)
		// DS-NAME row 7 (S-07): an empty username is rejected before any file
		// is touched — the write path refuses the notification and the mutate
		// path (mark read, delete, clear all) refuses the change, and no file
		// for the empty digest may appear in the store folder.
		_, err := s.Create(Notification{Type: TypeTaskFailed, Title: "x"})
		require.Error(t, err, "§15.2 DS-NAME row 7: a notification with no recipient is rejected")
		require.Error(t, s.MarkRead("", "n-empty"),
			"§15.2 DS-NAME row 7: a mutation for an empty username is rejected, not a silent no-op")
		_, clearErr := s.Clear("")
		require.Error(t, clearErr,
			"§15.2 DS-NAME row 7: clear-all for an empty username is rejected too")

		entries, readErr := os.ReadDir(s.dir)
		require.NoError(t, readErr)
		emptyDigestFile := specEntryFileName("")
		for _, e := range entries {
			assert.NotEqual(t, emptyDigestFile, e.Name(),
				"§15.2 DS-NAME row 7: an empty username stores nothing — no file for the empty digest")
		}
	})

	t.Run("foreign_rows_are_unreadable_for_the_user", func(t *testing.T) {
		dir := t.TempDir()
		s := NewStore(dir)
		// A valid JSON file at dana's path whose single row belongs to lee:
		// §15.2 — for dana this file is unreadable, its rows are not shown and
		// it is quarantined like a corrupt file.
		foreign := []Notification{{
			Recipient: "lee", ID: "n-lee-1", Type: "task_failed",
			Title: "lee's entry", Severity: "error", CreatedAtMs: 1,
		}}
		raw, err := json.Marshal(foreign)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(s.userFile("dana"), raw, 0o600))

		list, err := s.ListForUser("dana")
		require.NoError(t, err)
		assert.Empty(t, list, "§15.2: rows naming another user are not shown to this user")

		quarantined, globErr := filepath.Glob(filepath.Join(dir, specEntryFileName("dana")+".corrupt-*"))
		require.NoError(t, globErr)
		assert.Len(t, quarantined, 1,
			"§15.2: the foreign-row file is quarantined as <file>.corrupt-<unixnano>")
	})
}
