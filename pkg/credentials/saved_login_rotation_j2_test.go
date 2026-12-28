// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

// saved_login_rotation_j2_test.go — the two rotation tests (FR-023: the saved
// logins keep their own key sealed in
// the store, so a passphrase change never touches the login files
// themselves):
//
//  4. a saved browser login still loads after a passphrase change — the
//     sealed saved-login key is re-sealed under the new store key, the login
//     files' own key is unchanged;
//  5. a failure halfway through the passphrase change leaves the old
//     passphrase and the saved login usable — the store file is written in
//     one atomic call at the END of the rotation, so a failed write leaves
//     the old ciphertext (and the sealed saved-login key) intact.
//
// Expected values come from FR-023's storage design, never from the code.
// The halfway failure uses writeFileAtomicFn — the package's sanctioned
// write hook (store_lock_test.go, card_atomic_red_test.go) — armed so the
// rotation's final write fails after all key material is derived.

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	j2RotationOldPass = "old-correct-horse-battery"
	j2RotationNewPass = "new-correct-horse-battery-staple"
	j2RotationWs      = "ws-j2"
	j2RotationAgent   = "agent-j2"
	j2RotationName    = "Portal"
	j2RotationSite    = "https://portal.example"
	j2RotationContent = "j2-rotation-cookies-and-local-storage-Qu7m-would-leak"
)

// j2RotationSave seeds one saved login through the real storage API.
func j2RotationSave(t *testing.T, store *Store) {
	t.Helper()
	replaced, err := NewSavedLogins(store).Save(j2RotationWs, j2RotationAgent, SavedLogin{
		Name:    j2RotationName,
		Sites:   []string{j2RotationSite},
		SavedAt: time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC),
	}, []byte(j2RotationContent))
	require.NoError(t, err, "fixture: save the login")
	require.False(t, replaced, "fixture: the first save replaces nothing")
}

// j2RotationRequireLoads asserts the saved login reads back byte-identical —
// FR-023: name, sites, date and the kept signed-in state.
func j2RotationRequireLoads(t *testing.T, store *Store) {
	t.Helper()
	got, contents, err := NewSavedLogins(store).Read(j2RotationWs, j2RotationAgent, j2RotationName)
	require.NoError(t, err, "the saved login must load")
	require.Equal(t, j2RotationName, got.Name)
	require.Equal(t, []string{j2RotationSite}, got.Sites)
	require.Equal(t, j2RotationContent, string(contents), "the kept signed-in state is unchanged")
	require.False(t, got.SavedAt.IsZero(), "the login keeps its save date")
}

// TestSavedLogin_PassphraseChange_SavedLoginStillLoads — the store's
// passphrase changes; the saved login (and its contents) still load, both in
// the same store and from a fresh store unlocked with the new passphrase.
// A store unlocked with the OLD passphrase must fail to read it — the
// ciphertext was re-sealed.
func TestSavedLogin_PassphraseChange_SavedLoginStillLoads(t *testing.T) {
	path := t.TempDir() + "/credentials.json"
	store := NewStore(path)
	require.NoError(t, store.UnlockWithPassphrase(j2RotationOldPass))
	j2RotationSave(t, store)

	require.NoError(t, store.RotateWithPassphrase(j2RotationNewPass), "the passphrase change runs")

	// The same store still serves the login (the login files' own key never
	// changed; only its sealed copy was re-sealed).
	j2RotationRequireLoads(t, store)

	// A fresh store with the new passphrase reads it.
	newStore := NewStore(path)
	require.NoError(t, newStore.UnlockWithPassphrase(j2RotationNewPass))
	j2RotationRequireLoads(t, newStore)

	// A fresh store unlocked with the OLD passphrase must fail to read it:
	// unlock installs a key (unlock does not authenticate entries), but the
	// sealed saved-login key no longer opens under it.
	oldStore := NewStore(path)
	require.NoError(t, oldStore.UnlockWithPassphrase(j2RotationOldPass))
	_, _, err := NewSavedLogins(oldStore).Read(j2RotationWs, j2RotationAgent, j2RotationName)
	require.ErrorIs(t, err, ErrWrongKey,
		"the OLD passphrase must not read the login any more (its sealed key was re-sealed under the new store key)")
}

// TestSavedLogin_RotateFailureHalfway_OldPassphraseAndLoginUsable — the
// rotation's atomic write fails halfway (after the new key material and the
// re-sealed saved-login key exist, before anything durable changed): the old
// passphrase still unlocks the store, the saved login still loads, and the
// new passphrase must NOT have taken effect.
func TestSavedLogin_RotateFailureHalfway_OldPassphraseAndLoginUsable(t *testing.T) {
	path := t.TempDir() + "/credentials.json"
	store := NewStore(path)
	require.NoError(t, store.UnlockWithPassphrase(j2RotationOldPass))
	j2RotationSave(t, store)

	// Arm the sanctioned write hook so the rotation's final write fails.
	original := writeFileAtomicFn
	t.Cleanup(func() { writeFileAtomicFn = original })
	writeFileAtomicFn = func(path string, data []byte, mode os.FileMode) error {
		return os.ErrPermission
	}
	err := store.RotateWithPassphrase(j2RotationNewPass)
	writeFileAtomicFn = original // the hook is off before any further read
	require.Error(t, err, "the halfway failure must surface, never pass silently")

	// The SAME store still works with its old key in memory.
	j2RotationRequireLoads(t, store)

	// The OLD passphrase still unlocks the unchanged file and reads the login.
	oldStore := NewStore(path)
	require.NoError(t, oldStore.UnlockWithPassphrase(j2RotationOldPass),
		"the failed rotation must leave the old passphrase usable")
	j2RotationRequireLoads(t, oldStore)

	// The NEW passphrase must not have taken effect: unlock succeeds (unlock
	// does not authenticate entries) but the login no longer reads.
	newStore := NewStore(path)
	require.NoError(t, newStore.UnlockWithPassphrase(j2RotationNewPass))
	_, _, err = NewSavedLogins(newStore).Read(j2RotationWs, j2RotationAgent, j2RotationName)
	require.ErrorIs(t, err, ErrWrongKey,
		"a failed rotation must not take effect: the new passphrase must not read the login")
}
