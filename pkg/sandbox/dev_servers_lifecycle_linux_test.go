//go:build linux

package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

type previewLifecycleGroup struct {
	parent, child *previewprocess.Process
	entry         *DevServerRegistration
}

func startPreviewLifecycleGroup(t *testing.T, r *DevServerRegistry, agentID string, stubborn bool) previewLifecycleGroup {
	t.Helper()
	f := previewprocess.New(t, t.TempDir())
	mode := "tree-serve"
	if stubborn {
		mode = "tree-serve-ignore-child"
	}
	parent, _ := f.Start(mode, "0", "spawn", agentID)
	f.Ready("parent")
	f.Release("spawn")
	child := f.Ready("child")
	pgid, err := unix.Getpgid(child.PID)
	require.NoError(t, err, "read fixture child's process group")
	require.Equal(t, parent.PID, pgid, "the parent must have started its child in the preview group")
	port := f.Port()
	previewprocess.RequireListening(t, port, agentID)
	require.False(t, parent.Exited(), "leader must be live before the stop")
	require.False(t, child.Exited(), "listener child must be live before the stop")
	const command = "npm run dev"
	entry, err := r.Register(agentID, port, parent.PID, command, 3)
	require.NoError(t, err, "register the actual group leader and listening port")
	t.Cleanup(func() { r.ConfirmReservation(entry.Token, 0, command) })
	return previewLifecycleGroup{parent: parent, child: child, entry: entry}
}

func (g previewLifecycleGroup) assertStopped(t *testing.T) {
	t.Helper()
	assert.True(t, g.parent.Exited(), "leader PID %d still live when stop returned", g.parent.PID)
	assert.True(t, g.child.Exited(), "child PID %d still live when stop returned", g.child.PID)
	assert.NoError(t, previewprocess.BindError(g.entry.Port), "port %d must be immediately reusable", g.entry.Port)
}

func TestPreviewRegistry_StopEndsParentAndListenerChild(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	r := NewDevServerRegistry()
	t.Cleanup(r.Close)
	g := startPreviewLifecycleGroup(t, r, "graceful", false)
	require.True(t, r.Unregister(g.entry.Token), "registered preview was not stopped")
	g.assertStopped(t)
	require.Nil(t, r.Lookup(g.entry.Token), "stopped preview must no longer resolve")
}

func TestPreviewRegistry_StopEscalatesForChildIgnoringTERM(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	r := NewDevServerRegistry()
	t.Cleanup(r.Close)
	g := startPreviewLifecycleGroup(t, r, "stubborn", true)
	start := time.Now()
	require.True(t, r.Unregister(g.entry.Token), "registered preview was not stopped")
	elapsed := time.Since(start)
	g.assertStopped(t)
	assert.GreaterOrEqual(t, elapsed, 3*time.Second, "SIGTERM's full grace must precede forced stop")
	assert.Less(t, elapsed, 6*time.Second, "the 3 s grace plus 2 s forced stop must be bounded")
}

func TestPreviewRegistry_StopAlreadyExitedDoesNotLogSignalError(t *testing.T) {
	r := NewDevServerRegistry()
	t.Cleanup(r.Close)
	f := previewprocess.New(t, t.TempDir())
	parent, collected := f.Start("exit3", "0", "exit", "")
	f.Ready("parent")
	entry, err := r.Register("already-ended", previewprocess.FreePort(t), parent.PID, "npm run dev", 3)
	require.NoError(t, err)
	f.Release("exit")
	select {
	case <-collected:
	case <-time.After(previewprocess.SetupLimit):
		t.Fatal("fixture did not exit and get collected before stop")
	}

	var logs previewStopLog
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(original)
	require.True(t, r.Unregister(entry.Token), "stop must still remove the exited preview")
	require.Nil(t, r.Lookup(entry.Token), "already-ended preview must no longer resolve")
	for _, record := range strings.Split(strings.ToLower(logs.String()), "\n") {
		signalRecord := strings.Contains(record, "signal") || strings.Contains(record, "sigterm") || strings.Contains(record, "sigkill")
		if strings.Contains(record, `"level":"warn"`) || strings.Contains(record, `"level":"error"`) ||
			strings.Contains(record, "no such process") || (signalRecord && (strings.Contains(record, "failed") || strings.Contains(record, `"error":`))) {
			t.Errorf("stopping an already-ended preview produced a signal error above debug: %s", record)
		}
	}
}

type previewStopLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *previewStopLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *previewStopLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestPreviewRegistry_CloseStopsThreeStubbornGroupsTogether(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	r := NewDevServerRegistry()
	closed := false
	t.Cleanup(func() {
		if !closed {
			r.Close()
		}
	})
	agentIDs := [...]string{"first", "second", "third"}
	groups := make([]previewLifecycleGroup, 0, len(agentIDs))
	for _, agentID := range agentIDs {
		groups = append(groups, startPreviewLifecycleGroup(t, r, agentID, true))
	}
	start := time.Now()
	r.Close()
	elapsed := time.Since(start)
	closed = true
	for _, g := range groups {
		g.assertStopped(t)
	}
	assert.Zero(t, r.Count(), "shutdown must retire all registrations")
	// Three stubborn children stopped serially need at least 9 s. The
	// specified parallel 5 s cap has 1.5 s of scheduling headroom here.
	assert.Less(t, elapsed, 6500*time.Millisecond, "shutdown waited for its preview groups serially")
}

func TestPreviewRegistry_HardExpiryStopsWholeGroupAndFreesPort(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	r := NewDevServerRegistry()
	t.Cleanup(r.Close)
	g := startPreviewLifecycleGroup(t, r, "hard-expiry", false)
	require.NotNil(t, r.Lookup(g.entry.Token), "control: a newly published preview is live")
	// docs/previews.md grants 4 h in total even with recent visitors. Cross
	// only that deadline, with 2 s headroom on either side of the boundary.
	const hardLifetime = 4 * time.Hour
	setAge := func(age time.Duration) {
		r.mu.Lock()
		defer r.mu.Unlock()
		now := time.Now()
		r.entries[g.entry.Token].CreatedAt = now.Add(-age)
		r.entries[g.entry.Token].LastActivity = now
	}
	setAge(hardLifetime - 2*time.Second)
	r.sweepExpired()
	require.NotNil(t, r.Lookup(g.entry.Token), "preview must not expire before its hard deadline")
	require.False(t, g.child.Exited(), "preview must still serve before its hard deadline")
	setAge(hardLifetime + 2*time.Second)
	r.sweepExpired()
	g.assertStopped(t)
	assert.Zero(t, r.Count(), "hard-expired registration must be removed")
}

func TestPreviewRegistry_UnreapedMemberDoesNotUseStopGrace(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	r := NewDevServerRegistry()
	t.Cleanup(r.Close)
	g := startPreviewLifecycleGroup(t, r, "unreaped-member", false)
	// This process is a direct child of the test, in the preview's group.
	// Only the test can collect it, and deliberately does so after the stop.
	zombie := exec.Command("/bin/sh", "-c", "exit 0")
	zombie.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: g.parent.PID}
	require.NoError(t, zombie.Start(), "start the test-owned member in the preview group")
	pid := zombie.Process.Pid
	t.Cleanup(func() {
		// If setup failed before the process reached Z, still stop only our PID.
		if err := zombie.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("stop fixture PID %d: %v", pid, err)
		}
		if err := zombie.Wait(); err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Errorf("collect fixture PID %d: %v", pid, err)
			}
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, func() bool { return previewRegistryZombie(pid) }), "fixture must be dead and unreaped before stop")
	pgid, err := unix.Getpgid(pid)
	require.NoError(t, err)
	require.Equal(t, g.parent.PID, pgid, "the zombie must still be a member of the stopped group")
	start := time.Now()
	require.True(t, r.Unregister(g.entry.Token), "registered preview was not stopped")
	elapsed := time.Since(start)
	g.assertStopped(t)
	assert.True(t, previewRegistryZombie(pid), "the fixture must still be unreaped after stop")
	assert.Less(t, elapsed, 2*time.Second, "an already-ended member must not consume the 3 s stop grace")
}

func previewRegistryZombie(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	// The command name is parenthesized and can itself contain spaces or ')'.
	end := bytes.LastIndexByte(stat, ')')
	return end >= 0 && bytes.HasPrefix(stat[end+1:], []byte(" Z "))
}
