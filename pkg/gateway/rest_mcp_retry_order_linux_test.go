//go:build linux

package gateway

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/mcp"
	"github.com/stretchr/testify/require"
)

func retryConcurrentPair(t *testing.T, mode string, sameName bool) {
	t.Helper()
	api, work := retryFixture(t, mode)
	nameA, nameB := "one-server", "one-server"
	if !sameName {
		nameB = "another-server"
	}
	cache := retrySeed(t, api.homePath, nameA, true)
	rootA := filepath.Join(work, "a")
	rootB := filepath.Join(work, "b")
	cfgA := retryCfg(t, rootA, "gate-tools", 0, false)
	cfgB := retryCfg(t, rootB, "gate-tools", 0, false)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ready := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-ready
		_, err := retryInvoke(ctx, nameA, cfgA, func() bool { return true }, func() bool { return false })
		results <- err
	}()
	go func() {
		<-ready
		_, err := retryInvoke(ctx, nameB, cfgB, func() bool { return true }, func() bool { return false })
		results <- err
	}()
	close(ready)
	if mode == "enforce" && sameName {
		retryWait(t, func() bool {
			return len(retryEvents(t, rootA, "tools-wait"))+len(retryEvents(t, rootB, "tools-wait")) == 1
		}, 5*time.Second, "one serialized start reaches the gate")
		require.Equal(t, 1, retryLiveCount(rootA, "start")+retryLiveCount(rootB, "start"), "one live program while its installation lock is held")
		firstRoot, secondRoot := rootA, rootB
		if len(retryEvents(t, rootB, "tools-wait")) == 1 {
			firstRoot, secondRoot = rootB, rootA
		}
		retryReleaseTools(t, firstRoot)
		retryWait(t, func() bool { return len(retryEvents(t, secondRoot, "tools-wait")) == 1 }, 5*time.Second, "second serialized start reaches the gate")
		retryReleaseTools(t, secondRoot)
	} else {
		retryWait(t, func() bool {
			return len(retryEvents(t, rootA, "tools-wait")) == 1 && len(retryEvents(t, rootB, "tools-wait")) == 1
		}, 5*time.Second, "both independent programs reach the gate")
		require.Equal(t, 1, retryLiveCount(rootA, "start"))
		require.Equal(t, 1, retryLiveCount(rootB, "start"))
		retryReleaseTools(t, rootA)
		retryReleaseTools(t, rootB)
	}
	require.NoError(t, <-results)
	require.NoError(t, <-results)
	aStarts, bStarts := retryEvents(t, rootA, "start"), retryEvents(t, rootB, "start")
	aEnds, bEnds := retryEvents(t, rootA, "end"), retryEvents(t, rootB, "end")
	require.Len(t, aStarts, 1)
	require.Len(t, bStarts, 1)
	require.Len(t, aEnds, 1)
	require.Len(t, bEnds, 1)
	if mode == "enforce" && sameName {
		aFirst := aStarts[0].At < bStarts[0].At
		if aFirst {
			require.LessOrEqual(t, aEnds[0].At, bStarts[0].At)
		} else {
			require.LessOrEqual(t, bEnds[0].At, aStarts[0].At)
		}
	} else {
		require.Less(t, aStarts[0].At, bEnds[0].At, "independent starts must actually overlap")
		require.Less(t, bStarts[0].At, aEnds[0].At, "no process-global serialization for unrelated/unconfined starts")
	}
	retryMarker(t, filepath.Join(cache.NPM, "_npx", "marker"), "install-kept")
	t.Logf("actual intervals %s a=%+v/%+v b=%+v/%+v", mode, aStarts, aEnds, bStarts, bEnds)
}

func TestMCPRetryEnforceSerializesOneServer(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	retryConcurrentPair(t, "enforce", true)
}

func TestMCPRetryDifferentServersActuallyOverlap(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	retryConcurrentPair(t, "enforce", false)
}

func TestMCPRetryPermissiveSameServerActuallyOverlaps(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	retryConcurrentPair(t, "permissive", true)
}

func TestMCPRetryAutomaticStartExpiresBehindRetry(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	root := filepath.Join(work, "queued-normal")
	cfg := retryCfg(t, root, "gate-tools", 0, false)
	retryCtx, cancelRetry := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelRetry()
	done := make(chan error, 1)
	go func() {
		_, err := retryInvoke(retryCtx, "queued-normal", cfg, func() bool { return true }, func() bool { return false })
		done <- err
	}()
	retryWait(t, func() bool { return len(retryEvents(t, root, "tools-wait")) == 1 }, 5*time.Second, "Retry holding the installation")
	manager := mcp.NewManager()
	defer func() { require.NoError(t, manager.Close()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	err := manager.ConnectServer(ctx, "queued-normal", cfg)
	require.ErrorIs(t, err, mcp.ErrServerStarting)
	require.ErrorContains(t, err, "another start of this server")
	require.GreaterOrEqual(t, time.Since(started), 100*time.Millisecond)
	require.Less(t, time.Since(started), 500*time.Millisecond, "waiting uses the automatic start's own context")
	require.Len(t, retryEvents(t, root, "start"), 1, "queued automatic start must never spawn its own peer")
	_, connected := manager.GetServer("queued-normal")
	require.False(t, connected)
	retryReleaseTools(t, root)
	require.NoError(t, <-done)
	_ = api // keeps the genuine per-process data-folder setup explicit
}

func retryCancelAll(t *testing.T, mode string) {
	t.Helper()
	api, work := retryFixture(t, mode)
	root := filepath.Join(work, "cancel-all")
	cfg := retryCfg(t, root, "serve", 30*time.Second, true)
	cache := retrySeed(t, api.homePath, "cancel-all", true)
	before := retryLiveCount(root, "helper")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	results := make(chan error, 2)
	var admitted atomic.Int32
	exists := func() bool { admitted.Add(1); return true }
	go func() {
		_, err := retryInvoke(ctx, "cancel-all", cfg, exists, func() bool { return false })
		results <- err
	}()
	retryWait(t, func() bool { return len(retryEvents(t, root, "initialize")) == 1 }, 5*time.Second, "first Retry running")
	go func() {
		_, err := retryInvoke(ctx, "cancel-all", cfg, exists, func() bool { return false })
		results <- err
	}()
	retryWait(t, func() bool { return admitted.Load() == 2 }, 5*time.Second, "both Retry callers registered and checked existence")
	if mode == "permissive" {
		retryWait(t, func() bool { return len(retryEvents(t, root, "initialize")) == 2 }, 5*time.Second, "second unconfined Retry running")
	} else {
		// Confirm the second caller is alive while no second program was started.
		select {
		case err := <-results:
			t.Fatalf("Retry returned before removal: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		require.Len(t, retryEvents(t, root, "start"), 1)
	}
	started := time.Now()
	require.NoError(t, retryCancel(api.homePath, "cancel-all"))
	require.Equal(t, 0, retryLiveCount(root, "start"), "cancellation returns only after Retry programs have ended")
	require.Equal(t, before, retryLiveCount(root, "helper"), "cancellation joins helper cleanup")
	removeCtx, removeCancel := context.WithTimeout(context.Background(), time.Second)
	defer removeCancel()
	require.NoError(t, retryRemove(removeCtx, api.homePath, "cancel-all", func() bool { return false }))
	require.Less(t, time.Since(started), time.Second, "cancel running/waiting Retry before deleting the folder")
	for i := 0; i < 2; i++ {
		select {
		case err := <-results:
			require.ErrorIs(t, err, mcp.ErrServerRemoved)
		case <-time.After(5 * time.Second):
			t.Fatal("a running/waiting Retry survived cancellation")
		}
	}
	check := func() {
		_, err := os.Lstat(filepath.Dir(cache.NPM))
		require.ErrorIs(t, err, os.ErrNotExist)
		require.Equal(t, before, retryLiveCount(root, "helper"), "Retry may leave no additional helper")
		require.Equal(t, 0, retryLiveCount(root, "start"))
	}
	check()
	time.Sleep(150 * time.Millisecond)
	check()
}

func TestMCPRetryEnforceRemovalCancelsRunningAndWaiting(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	retryCancelAll(t, "enforce")
}

func TestMCPRetryPermissiveRemovalCancelsAllRunning(t *testing.T) {
	if retryIsolate(t, "permissive") {
		return
	}
	retryCancelAll(t, "permissive")
}

func TestMCPRetryEndsFirstProcessGroupBeforeSecondLaunch(t *testing.T) {
	if retryIsolate(t, "enforce") {
		return
	}
	api, work := retryFixture(t, "enforce")
	retrySeed(t, api.homePath, "group-ended", true)
	root := filepath.Join(work, "group-ended")
	cfg := retryCfg(t, root, "first-exit", 0, true)
	before := retryLiveCount(root, "helper")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tools, err := retryInvoke(ctx, "group-ended", cfg, func() bool { return true }, func() bool { return false })
	require.NoError(t, err)
	require.Equal(t, []string{"alpha", "zeta"}, tools)
	starts := retryEvents(t, root, "start")
	require.Len(t, starts, 2)
	sort.Slice(starts, func(i, j int) bool { return starts[i].At < starts[j].At })
	require.Equal(t, before, starts[1].PriorHelpers, "first half of Retry left a helper alive when second half started")
	require.Equal(t, before, retryLiveCount(root, "helper"), "Retry must restore the pre-Retry helper count")
	require.Len(t, retryEvents(t, root, "helper"), 2, "control proves both halves really spawned a helper")
}
