//go:build linux

package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func retryAttemptMarker(cache string, pid int) string {
	return filepath.Join(cache, "_npx", fmt.Sprintf("attempt-%d", pid))
}

func TestMCPRetryKeepsInstallationCreatedBySecondStart(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	for _, tc := range []struct {
		name, mode string
		success    bool
	}{
		{"second_answers", "install-first-exit", true},
		{"second_exits", "install-exit", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := retrySeed(t, api.homePath, tc.name, true)
			root := filepath.Join(work, tc.name)
			cfg := retryCfg(t, root, tc.mode, 0, false)
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			tools, err := retryInvoke(ctx, tc.name, cfg, func() bool { return true }, func() bool { return false })
			if tc.success {
				require.NoError(t, err)
				require.Equal(t, []string{"alpha", "zeta"}, tools)
			} else {
				require.ErrorContains(t, err, "failed to connect")
				require.Nil(t, tools)
			}
			starts := retryEvents(t, root, "start")
			require.Len(t, starts, 2, "exactly two starts even when each creates its installation")
			sort.Slice(starts, func(i, j int) bool { return starts[i].At < starts[j].At })
			require.True(t, starts[0].Install)
			require.False(t, starts[1].Install, "first installation must be cleared before second start")
			installed := retryEvents(t, root, "installed")
			require.Len(t, installed, 2, "both programs must really create an installation")
			for _, event := range installed {
				require.True(t, event.Install)
			}
			_, firstErr := os.Lstat(retryAttemptMarker(cache.NPM, starts[0].PID))
			require.ErrorIs(t, firstErr, os.ErrNotExist, "first program's installation must have been cleared")
			retryMarker(t, retryAttemptMarker(cache.NPM, starts[1].PID), strconv.Itoa(starts[1].PID))
			_, seedErr := os.Lstat(filepath.Join(cache.NPM, "_npx", "marker"))
			require.ErrorIs(t, seedErr, os.ErrNotExist, "seeded interrupted installation must not survive the first clear")
			retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
			require.Equal(t, 0, retryLiveCount(root, "start"))
		})
	}
}

// The direct second_exits row checks the repair itself. Drive one real Retry
// request here to cover the failure answer and its separate operator diagnostic.
func TestMCPRetryPageRepeatsSelfExitOnlyOnce(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	const name = "page-repeat-once"
	root := filepath.Join(work, name)
	cfg := retryCfg(t, root, "install-exit", 0, false)
	missing := cfg
	missing.Command = filepath.Join(work, "absent-normal-command")
	retryConfigure(t, api, name, missing, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, api.agentLoop.ReconcileMCP(ctx))
	status, _, _ := api.agentLoop.MCPServerStatus(name)
	require.Equal(t, "error", status, "Retry may repair only after a normal start actually failed")
	retryConfigure(t, api, name, cfg, true)
	retrySeed(t, api.homePath, name, true)
	retryLimits(t, 4*time.Second, time.Second, time.Second)

	logs := &redactionLogCapture{}
	previous := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(previous) })
	answer := retryResponse(t, retryRoute(api, http.MethodPost, name, "/test"))
	require.False(t, answer.Success)
	require.Equal(t, "connection failed: the server did not start or did not answer. Check its command, arguments and environment; details are in the server log.", answer.Message)
	require.Len(t, retryEvents(t, root, "start"), 2, "one press may repeat once, even though the second peer leaves a fresh install")
	require.Len(t, retryEvents(t, root, "installed"), 2, "both peers must really recreate their installations")
	require.Len(t, retryEvents(t, root, "end"), 2, "both peers reached their own exit path")
	require.Equal(t, 0, retryLiveCount(root, "start"), "both peers must be gone when Retry answers")

	var causes []string
	for _, record := range logs.snapshot() {
		if record.message == "rest: mcp server test failed" && record.attrs["id"] == name {
			causes = append(causes, record.attrs["error"])
		}
	}
	require.Len(t, causes, 1, "one Retry failure must be logged against this server")
	// The child can exit before the initialize write or while the client is reading its answer.
	require.Regexp(t, `failed to connect: .*\b(EOF|broken pipe)\b`, causes[0], "log must contain the underlying loss of the peer")
	require.NotRegexp(t, `(?i)timed out|deadline exceeded`, causes[0], "self-exit must not be reported as a timeout")
}

func TestMCPRetryPageRepairsFailedInstallAndConnects(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	root := filepath.Join(work, "page-recovery")
	cfg := retryCfg(t, root, "install-first-exit", 0, false)
	missing := cfg
	missing.Command = filepath.Join(work, "absent-normal-command")
	retryConfigure(t, api, "page-recovery", missing, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, api.agentLoop.ReconcileMCP(ctx))
	status, _, _ := api.agentLoop.MCPServerStatus("page-recovery")
	require.Equal(t, "error", status, "normal start must actually fail before the page may clear")
	retryConfigure(t, api, "page-recovery", cfg, true)
	cache := retrySeed(t, api.homePath, "page-recovery", true)
	retryLimits(t, 4*time.Second, time.Second, time.Second)
	answer := retryResponse(t, retryRoute(api, http.MethodPost, "page-recovery", "/test"))
	require.True(t, answer.Success, answer.Message)
	require.NotNil(t, answer.Tools)
	require.Equal(t, []string{"alpha", "zeta"}, *answer.Tools)
	require.NotNil(t, answer.ToolCount)
	require.Equal(t, 2, *answer.ToolCount)
	status, count, reason := api.agentLoop.MCPServerStatus("page-recovery")
	require.Equal(t, "connected", status, reason)
	require.Equal(t, 2, count)
	starts := retryEvents(t, root, "start")
	require.Len(t, starts, 3, "failed Retry start, successful Retry start, then normal connection")
	sort.Slice(starts, func(i, j int) bool { return starts[i].At < starts[j].At })
	require.True(t, starts[0].Install)
	require.False(t, starts[1].Install)
	require.True(t, starts[2].Install, "normal connection must retain the successful Retry installation")
	require.Len(t, retryEvents(t, root, "installed"), 3)
	_, firstErr := os.Lstat(retryAttemptMarker(cache.NPM, starts[0].PID))
	require.ErrorIs(t, firstErr, os.ErrNotExist)
	retryMarker(t, retryAttemptMarker(cache.NPM, starts[1].PID), strconv.Itoa(starts[1].PID))
	retryMarker(t, retryAttemptMarker(cache.NPM, starts[2].PID), strconv.Itoa(starts[2].PID))
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
	require.False(t, retryRunning(starts[0].PID))
	require.False(t, retryRunning(starts[1].PID))
	require.True(t, retryRunning(starts[2].PID), "normal server must actually remain connected")
}
