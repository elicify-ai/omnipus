package browser

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The failure belongs to one browser and is forgotten when that one ends.
func TestDownloadSetup_FailureEndsWithTheBrowser(t *testing.T) {
	ownDataFolder(t)
	registry, mgr, _ := parityDownloadRegistry(t)
	srv := parityPages(t)
	inTheWay := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(inTheWay, nil, 0o600))
	d := downloadsOf(mgr)
	d.staging = filepath.Join(inTheWay, "staging")
	failures := func() int {
		d.mu.Lock()
		defer d.mu.Unlock()
		return len(d.broken)
	}

	parityNavigate(t, registry, srv.MainURL("/downloads"))
	require.Equal(t, 1, failures())
	mgr.Shutdown()
	require.Eventually(t, func() bool { return failures() == 0 }, 10*time.Second, 20*time.Millisecond)
}
