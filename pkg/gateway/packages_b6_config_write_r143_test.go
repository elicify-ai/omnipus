package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CA ruling 143a: a real candidate refusal after the callback reaches the
// post-callback byte comparison. Readable, unchanged bytes prove none.
func TestB6HostUpdateConfigR143RefusalPreservesBytes(t *testing.T) {
	f := newB6LiveHostFixture(t)
	path := f.api.configPath()
	before := b6HostRead(t, path)
	// Office preview spec §3.2 Configuration rejects new unbounded allowances.
	const unbounded = ".*"
	require.NotContains(t, f.api.agentLoop.GetConfig().Tools.AllowWritePaths, unbounded, "R143 fixture: the rejected allowance must be new")

	calls := 0
	wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
		calls++
		cfg.Tools.AllowWritePaths = append(cfg.Tools.AllowWritePaths, unbounded)
		return nil
	})

	require.Equal(t, 1, calls, "CA ruling 113.2 / 143a: mutation is reached once; the refusal must not prevent or retry the callback")
	var refusal *requestRefusalError
	require.ErrorAs(t, err, &refusal, "R143 witness: the real candidate guard must refuse the successful callback's patch")
	// Exact sentence prescribed by office preview spec §3.2 Configuration.
	const refusalText = `config error: tools.allow_write_paths entry ".*": Omnipus cannot tell which folders it covers, so it may include a document preview program folder; write it as ^/<folder>(?:/\|$).`
	assert.EqualError(t, err, refusalText, "R143 witness: rejection is for this new unbounded allowance")
	assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence, "CA ruling 143a / Host.Persistence: readable byte-equal original proves none after refusal")
	assert.Equal(t, before, b6HostRead(t, path), "R143 witness: the complete config remains readable and byte-equal after candidate refusal")
	t.Logf("R143 witnesses: callbacks=%d; candidate refusal=%T; original config readable and byte-equal", calls, refusal)
}

// CA ruling 143: a failed write is unknown when config.json cannot be
// re-read. CA 113.2: a call reaching mutation invokes its callback once.
// Install the obstruction inside that callback, never before the first read.
func TestB6HostUpdateConfigR143UnreadableAfterRenameFailure(t *testing.T) {
	f := newB6LiveHostFixture(t)
	path := f.api.configPath()
	before := b6HostRead(t, path)
	preserved := filepath.Join(f.api.homePath, "r143-preserved-config.json")
	marker := filepath.Join(path, "r143-write-obstruction")
	markerBytes := []byte("synthetic-r143-nonempty-directory")
	_, statErr := os.Stat(preserved)
	require.ErrorIs(t, statErr, os.ErrNotExist, "R143 fixture: preserve to an absent path, never overwrite")

	calls := 0
	armed := false
	wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
		calls++
		cfg.Gateway.LogLevel = "debug"
		// The real writer has already read and parsed the original config.
		// Preserve it, then make replacement fail without a permission/root assumption.
		require.NoError(t, os.Rename(path, preserved), "R143 fixture: retain the original config")
		require.NoError(t, os.Mkdir(path, 0o700), "R143 fixture: obstruct the destination after the initial reads")
		require.NoError(t, os.WriteFile(marker, markerBytes, 0o600), "R143 fixture: the directory must be nonempty")
		armed = true
		return nil
	})

	require.Equal(t, 1, calls, "CA ruling 113.2 / 143: initial reads reached exactly one callback, not zero or a retry")
	require.True(t, armed, "R143 fixture: the callback completed successfully with the obstruction installed")
	var writeLink *os.LinkError
	require.ErrorAs(t, err, &writeLink, "R143 witness: the real atomic writer must reach rename, not fail at the first read")
	require.Equal(t, "rename", writeLink.Op, "R143 witness: replacement is the failing write step")
	require.Equal(t, path, writeLink.New, "R143 witness: rename targets this config.json")
	require.Equal(t, f.api.homePath, filepath.Dir(writeLink.Old), "R143 witness: the real writer's temp source is in the same home")
	require.NotEqual(t, path, writeLink.Old, "R143 witness: a distinct temp file was being renamed")

	_, rereadErr := os.ReadFile(path)
	var readPath *os.PathError
	require.ErrorAs(t, rereadErr, &readPath, "R143 witness: config.json cannot be re-read after the failed replacement")
	require.Equal(t, path, readPath.Path, "R143 witness: the failed re-read is of the actual config destination")
	assert.Equal(t, omnpkg.PersistenceUnknown, wr.Persistence, "CA ruling 143 / Host.Persistence: an impossible post-write re-read cannot prove none; it must answer unknown")
	assert.Equal(t, before, b6HostRead(t, preserved), "R143 witness: the original bytes were retained, not deleted or overwritten")
	assert.Equal(t, markerBytes, b6HostRead(t, marker), "R143 witness: failed rename left the nonempty obstruction unchanged")
	t.Logf("R143 witnesses: callbacks=%d; writer operation=%s; post-failure config read rejected", calls, writeLink.Op)
}
