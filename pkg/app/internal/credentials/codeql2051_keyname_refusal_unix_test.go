//go:build linux || darwin

package credentials

// CA be99652, decisions/2026-12-04-ca-2051-credential-names.md, Addendum
// 16:42Z: pin the CLI when it can carry raw bytes. Linux/macOS argv and
// Cobra's []string arguments do not cross JSON; strings.TrimSpace also
// leaves the interior invalid byte intact. This is not a Windows claim.

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
	vault "github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCodeQL2051_CredentialCLIRefusesInvalidUTF8NameWithoutWriting(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(vault.EnvMasterKey, "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20")
	store := vault.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, vault.Unlock(store))
	t.Cleanup(store.Close)
	existing := map[string]string{
		"existing-key-2051": "existing-value-2051",
		"k�x":               "replacement-name-value-2051",
	}
	for key, value := range existing {
		require.NoError(t, store.Set(key, value), "instrument: seed a valid encrypted entry")
		got, err := store.Get(key)
		require.NoError(t, err)
		require.Equal(t, value, got, "instrument: exact seeded plaintext is readable")
	}
	before, err := os.ReadFile(store.Path())
	require.NoError(t, err)
	require.NotEmpty(t, before)
	writes := 0
	restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		if filepath.Clean(path) == filepath.Clean(store.Path()) {
			writes++
		}
		return nil // Observe, never prevent, the command's real store write.
	})
	t.Cleanup(restore)

	const rawName = "k\xffx"
	require.False(t, utf8.ValidString(rawName), "instrument: exact raw argv carrier, not JSON")
	var stderr bytes.Buffer
	var stdout bytes.Buffer
	command := NewCredentialsCommand()
	command.SetArgs([]string{"set", rawName, "refused-value-2051"})
	command.SetErr(&stderr)
	command.SetOut(&stdout)
	command.SilenceUsage = true // Omit usage noise, never errors or exit status.
	setErr := command.Execute()
	after, readErr := os.ReadFile(store.Path())
	require.NoError(t, readErr)
	assert.Zero(t, writes, "CA addendum: CLI refusal precedes every store-file write")
	assert.Equal(t, before, after, "CA condition 1: the complete store file is byte-identical after CLI refusal")
	if assert.Error(t, setErr, "CA addendum: the actual credentials set command must refuse the raw invalid name") {
		assert.Contains(t, stderr.String(), setErr.Error(), "CA addendum: the CLI prints the returned refusal, not only a silent nonzero result")
	}
	for key, value := range existing {
		got, getErr := store.Get(key)
		assert.NoError(t, getErr, "existing entry %q still decrypts under its original name", key)
		assert.Equal(t, value, got, "existing entry %q keeps its exact value", key)
	}
	t.Run("typed_error_contract", func(t *testing.T) {
		t.Fatal("BLOCKED: credentials.ErrInvalidName not implemented — required by decisions/2026-12-04-ca-2051-credential-names.md at be99652, Addendum 16:42Z; replace this check with errors.Is when the developer supplies the sentinel")
	})
}
