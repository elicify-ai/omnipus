//go:build linux

package gateway

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/stretchr/testify/require"
)

func retryCall(ctx context.Context, name string, cfgRoot string, cfgInUse bool, t *testing.T, mode string) ([]string, error) {
	t.Helper()
	cfg := retryCfg(t, cfgRoot, mode, 0, false)
	return retryInvoke(ctx, name, cfg, func() bool { return true }, func() bool { return cfgInUse })
}

func TestMCPRetryMissingCommandReturnsWithoutClearing(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	cache := retrySeed(t, api.homePath, "missing-command", true)
	root := filepath.Join(work, "missing-command")
	cfg := retryCfg(t, root, "serve", 0, false)
	cfg.Command = filepath.Join(work, "executable-does-not-exist")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	started := time.Now()
	tools, err := retryInvoke(ctx, "missing-command", cfg, func() bool { return true }, func() bool { return false })
	require.Error(t, err)
	require.ErrorContains(t, err, "no such file or directory")
	require.Nil(t, tools)
	require.Less(t, time.Since(started), 5*time.Second, "missing executable must fail immediately")
	require.Empty(t, retryEvents(t, root, "start"), "an absent executable cannot run a child")
	retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
}

func TestMCPRetrySelfExitClearsInstallOnceAndKeepsDownloads(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	for _, tc := range []struct {
		name, mode string
		success    bool
	}{
		{"second_start_answers", "first-exit", true},
		{"both_starts_exit_never_a_third", "exit", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := retrySeed(t, api.homePath, tc.name, true)
			root := filepath.Join(work, tc.name)
			cfg := retryCfg(t, root, tc.mode, 0, false)
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			started := time.Now()
			tools, err := retryInvoke(ctx, tc.name, cfg, func() bool { return true }, func() bool { return false })
			require.Less(t, time.Since(started), 5*time.Second)
			if tc.success {
				require.NoError(t, err)
				require.Equal(t, []string{"alpha", "zeta"}, tools)
			} else {
				require.ErrorContains(t, err, "failed to connect")
				require.Nil(t, tools)
			}
			starts := retryEvents(t, root, "start")
			require.Len(t, starts, 2, "with an interrupted install there are exactly two starts, never three")
			if starts[0].At > starts[1].At {
				starts[0], starts[1] = starts[1], starts[0]
			}
			require.True(t, starts[0].Install, "instrument must observe _npx before the first start")
			require.False(t, starts[1].Install, "_npx must be absent before the second start, not removed after it")
			_, err = os.Lstat(filepath.Join(cache.NPM, "_npx"))
			require.ErrorIs(t, err, os.ErrNotExist)
			retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
			require.Equal(t, 0, retryLiveCount(root, "start"), "Retry returns only after its program ended")
		})
	}
}

func TestMCPRetrySelfExitWithoutInstallStartsOnlyOnce(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	cache := retrySeed(t, api.homePath, "no-install", false)
	root := filepath.Join(work, "no-install")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	started := time.Now()
	tools, err := retryCall(ctx, "no-install", root, false, t, "exit")
	require.ErrorContains(t, err, "failed to connect")
	require.Nil(t, tools)
	require.Less(t, time.Since(started), 5*time.Second)
	require.Len(t, retryEvents(t, root, "start"), 1, "without _npx a second start cannot repair anything")
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
}

func TestMCPRetryTimeoutKeepsInstallAndDoesNotRestart(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	cache := retrySeed(t, api.homePath, "timed-out", true)
	root := filepath.Join(work, "timed-out")
	cfg := retryCfg(t, root, "serve", 10*time.Second, false)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tools, err := retryInvoke(ctx, "timed-out", cfg, func() bool { return true }, func() bool { return false })
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, tools)
	require.Len(t, retryEvents(t, root, "start"), 1, "timeout is not a self-exit eligible for clearing/restart")
	retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
}

func TestMCPRetryPreservesOperatorCacheAndConnectedInstall(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	for _, tc := range []struct {
		name, operatorKey string
		inUse             bool
	}{
		{"operator_lowercase", "npm_config_cache", false},
		{"operator_uppercase", "NPM_CONFIG_CACHE", false},
		{"already_connected", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := retrySeed(t, api.homePath, tc.name, true)
			root := filepath.Join(work, tc.name)
			cfg := retryCfg(t, root, "exit", 0, false)
			own := filepath.Join(work, tc.name+"-operator", "_npx")
			if tc.operatorKey != "" {
				require.NoError(t, os.MkdirAll(own, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(own, "marker"), []byte("operator-kept"), 0o600))
				cfg.Env = map[string]string{tc.operatorKey: filepath.Dir(own)}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			inUse := func() bool { return false }
			if tc.inUse {
				manager := mcp.NewManager()
				defer func() { require.NoError(t, manager.Close()) }()
				live := retryCfg(t, filepath.Join(work, tc.name+"-live"), "serve", 0, false)
				require.NoError(t, manager.ConnectServer(ctx, tc.name, live))
				inUse = func() bool { _, connected := manager.GetServer(tc.name); return connected }
				require.True(t, inUse(), "control must establish an actual live connection")
			}
			tools, err := retryInvoke(ctx, tc.name, cfg, func() bool { return true }, inUse)
			require.ErrorContains(t, err, "failed to connect")
			require.Nil(t, tools)
			require.Len(t, retryEvents(t, root, "start"), 1, "operator/live installation must never be cleared or retried")
			retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
			retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
			if tc.operatorKey != "" {
				retryMarker(t, filepath.Join(own, "marker"), "operator-kept")
			}
		})
	}
}

func TestMCPRetryUnlinksInstallWithoutFollowingTarget(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	cache := retrySeed(t, api.homePath, "linked-install", false)
	target := filepath.Join(work, "link-target")
	require.NoError(t, os.MkdirAll(target, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(target, "marker"), []byte("target-kept"), 0o600))
	link := filepath.Join(cache.NPM, "_npx")
	require.NoError(t, os.Symlink(target, link))
	root := filepath.Join(work, "linked-install")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_, err := retryCall(ctx, "linked-install", root, false, t, "exit")
	require.ErrorContains(t, err, "failed to connect")
	require.Len(t, retryEvents(t, root, "start"), 2)
	_, err = os.Lstat(link)
	require.ErrorIs(t, err, os.ErrNotExist, "remove the install link itself")
	retryMarker(t, filepath.Join(target, "marker"), "target-kept")
	entries, err := os.ReadDir(target)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "marker", entries[0].Name())
	retryMarker(t, filepath.Join(cache.NPM, "_cacache", "marker"), "download-kept")
}
