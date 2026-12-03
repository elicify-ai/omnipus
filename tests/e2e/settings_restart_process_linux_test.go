//go:build linux

package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

// Linux only: the pathname-identity and inherited-Landlock regression needs
// /proc/PID/exe and a real enforcing kernel. This is NOT Windows/macOS coverage.
// Oracles: S-14 in the Settings fix-round sweep; docs/security.md's restart
// paragraph; part 51d (a)-(d), prompted by security finding 5. No mocked restarter.
func TestSettingsSweepS14RealProcessRestartsSameImageUnderEnforce(t *testing.T) {
	abi := sandbox.ProbeLandlockABI() // Read-only capability probe; never confine the test runner.
	if abi <= 0 {
		t.Skipf("S-14 real restart UNVERIFIED: Linux Landlock ABI probe=%d; enforcing-kernel prerequisite unavailable", abi)
	}
	t.Logf("Linux Landlock ABI=%d", abi)

	ownedDirs := make([]string, 0, 2) // The private home/binary root and the external log directory.
	// Registered first, so every process cleanup and TempDir removal runs before
	// this check. A fixture left on disk is a failure, not a successful cleanup.
	t.Cleanup(func() {
		for _, dir := range ownedDirs {
			_, err := os.Stat(dir)
			require.ErrorIs(t, err, os.ErrNotExist, "test-owned directory must be removed: %s", dir)
			t.Logf("cleanup: removed test-owned directory %s", dir)
		}
	})
	root := t.TempDir()
	ownedDirs = append(ownedDirs, root)
	// /tmp is explicitly writable in the boot sandbox. A log there would mask
	// S-14's inherited-domain failure. /var/tmp is outside both OMNIPUS_HOME and
	// the child TMPDIR=/tmp, and is deliberately not an allowed path in the fixture.
	logDir, err := os.MkdirTemp("/var/tmp", "omnipus-r51d-log-")
	require.NoError(t, err, "create private external log directory")
	ownedDirs = append(ownedDirs, logDir)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(logDir), "remove only the test-owned log directory") })
	logPath := filepath.Join(logDir, "gateway-events.jsonl")

	listener, port := r51dReserveLoopback(t)
	t.Cleanup(func() { _ = listener.Close() }) // Also closes the reservation on a build failure.
	binary, buildSHA := r51dBuildGateway(t, root)
	marker := filepath.Join(root, "replacement-executed")
	env := r51dGatewayEnv(root, logPath, marker)
	replacement := r51dMarkerControl(t, root, env, marker)
	p := r51dStartGateway(t, root, binary, port, listener, env, logPath)

	var before gen.AboutResponse
	r51dAwait(t, p, "initial /health and measurable process uptime", func() (bool, error) {
		if healthErr := p.health(); healthErr != nil {
			return false, healthErr
		}
		if aboutErr := p.get("/api/v1/about", &before); aboutErr != nil {
			return false, aboutErr
		}
		// Three seconds distinguishes reset from integer-rounded uptime. This
		// is an instrument prerequisite, NOT a bound on restart duration.
		return before.UptimeSeconds >= 3, nil
	})
	beforeObserved := time.Now() // After the old process's uptime snapshot: a conservative lower bound.
	require.Equal(t, p.cmd.Process.Pid, before.Pid, "instrument: API is served by our owned gateway")
	require.Equal(t, "linux", before.Os)
	p.assertEnforcing(t)
	argvPath := fmt.Sprintf("/proc/%d/cmdline", p.cmd.Process.Pid)
	beforeArgv, err := os.ReadFile(argvPath)
	require.NoError(t, err)
	wantArgv := []byte(binary + "\x00gateway\x00--sandbox=enforce\x00")
	require.Equal(t, wantArgv, beforeArgv, "instrument: exact launched argv, including CLI Enforce over saved Off")
	originalImage := p.imageIdentity(t)
	builtFile, err := os.Stat(binary)
	require.NoError(t, err)
	require.Equal(t, r51dFileIdentity(t, builtFile), originalImage, "instrument: owned process runs the binary just built")
	var beforeVersion gen.VersionResponse
	require.NoError(t, p.get("/api/v1/version", &beforeVersion))
	require.Equal(t, gen.VersionResponse{Version: r51dVersion, BuildSha: buildSHA}, beforeVersion)

	// Contract /gateway/restart: an invalid bearer is 401. Supply the header so
	// this exercises real bearer auth, not the earlier browser-CSRF-cookie gate.
	status, _, err := p.request(http.MethodPost, "/api/v1/gateway/restart", "invalid-r51d-bearer", nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, status, "real restart route must not use dev-mode bypass")
	records, err := r51dLogRecords(logPath)
	require.NoError(t, err)
	require.Positive(t, records, "instrument: the original gateway actually wrote JSON log records")
	oldLog, err := os.Stat(logPath)
	require.NoError(t, err)
	require.NoError(t, os.Rename(logPath, logPath+".before-restart"))
	require.NoError(t, p.health(), "old process can still answer /health; that alone must never count as a restart")
	_, err = os.Stat(logPath)
	require.ErrorIs(t, err, os.ErrNotExist, "instrument: test did not create the post-restart log")

	requestStarted := time.Now()
	var accepted gen.GatewayRestartResponse
	status, _, err = p.request(http.MethodPost, "/api/v1/gateway/restart", p.token, &accepted)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, status, "S-14: real API must accept the restart")
	require.Equal(t, gen.GatewayRestartResponseStatusRestarting, accepted.Status)
	require.NotEmpty(t, accepted.RestartId)
	require.Equal(t, 2, accepted.DrainSeconds, "part 51d: use the documented two-second pathname-swap window")
	require.NoError(t, os.Rename(replacement, binary), "atomically replace only our test's pathname, never the running inode")
	require.Less(t, time.Since(requestStarted), 2*time.Second, "fixture: replacement must finish before the two-second drain can end")
	swappedFile, err := os.Stat(binary)
	require.NoError(t, err)
	require.False(t, os.SameFile(builtFile, swappedFile), "instrument: the executable pathname really was replaced")
	script, err := os.ReadFile(binary)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(script, []byte("#!/bin/sh\n")), "instrument: the replacement is the controlled marker script")

	var after gen.AboutResponse
	r51dAwait(t, p, "fresh gateway boot, new log inode, reset uptime, then /health", func() (bool, error) {
		count, logErr := r51dLogRecords(logPath)
		if logErr != nil || count == 0 {
			return false, logErr
		}
		currentLog, statErr := os.Stat(logPath)
		if statErr != nil || os.SameFile(oldLog, currentLog) {
			return false, statErr
		}
		if healthErr := p.health(); healthErr != nil {
			return false, healthErr
		}
		observed := time.Now()
		if aboutErr := p.get("/api/v1/about", &after); aboutErr != nil {
			return false, aboutErr
		}
		// An old instance's rounded uptime must keep advancing. Allow one
		// second for the two rounding endpoints, not an arbitrary restart delay.
		oldLowerBound := before.UptimeSeconds + int(observed.Sub(beforeObserved)/time.Second) - 1
		if after.UptimeSeconds >= oldLowerBound {
			return false, fmt.Errorf("still old uptime: got %d, continuing-old lower bound %d", after.UptimeSeconds, oldLowerBound)
		}
		return true, nil
	})
	require.Equal(t, before.Pid, after.Pid, "S-14: exec replaces the owned process in place, without a supervisor")
	p.assertEnforcing(t)
	afterArgv, err := os.ReadFile(argvPath)
	require.NoError(t, err)
	require.Equal(t, beforeArgv, afterArgv, "S-14: restart preserves exact argv, not only an apparent running mode")
	var afterVersion gen.VersionResponse
	require.NoError(t, p.get("/api/v1/version", &afterVersion))
	require.Equal(t, beforeVersion, afterVersion, "S-14: replacement pathname must not change version or build identity")
	require.Equal(t, originalImage, p.imageIdentity(t), "S-14: kernel still runs the exact original device/inode, not the new pathname")
	_, err = os.Stat(marker)
	require.True(t, errors.Is(err, os.ErrNotExist), "S-14: positively controlled replacement script must never execute; marker stat=%v", err)
	records, err = r51dLogRecords(logPath)
	require.NoError(t, err)
	require.Positive(t, records, "S-14: restarted gateway opened and wrote its own external gateway-events.jsonl")
	t.Logf("S-14: same PID=%d; uptime reset %d -> %d; new external log records=%d; argv exact; enforce/kernel_active=true; version=%s build=%s; swapped-path marker absent", after.Pid, before.UptimeSeconds, after.UptimeSeconds, records, afterVersion.Version, afterVersion.BuildSha)
}
