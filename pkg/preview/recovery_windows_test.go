//go:build windows

package preview

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// T-99 / §3.4 D4, D7 (FR-051, B-64): Windows recovery. The converter has no
// file boundary there (founder Q22 = A), so the record is not trusted against
// a compromised converter — but recovery keeps its stop (killPID; killGroup
// is a no-op on Windows), because the Windows launcher may outlive the
// gateway (§3.3). This row belongs to the Windows inventory (T-41) and runs
// in Windows CI; a Unix-tagged test does not count. killGroup must not be
// relied on: the stopped process is the verified launcher's PID, whose job
// closes the target with it.
func TestPreviewRecoveryWindows_StopsVerifiedLauncherJobAndReaps(t *testing.T) {
	// A live launcher-like process: cmd.exe holding a ping child, so the job
	// closure is observable through the child.
	launcherProc := exec.Command("cmd", "/c", "ping", "-n", "60", "127.0.0.1")
	require.NoError(t, launcherProc.Start())
	launcherPID := launcherProc.Process.Pid
	launcherStart := mustWindowsProcessStart(t, launcherPID)
	launcherDone := make(chan struct{})
	go func() { _ = launcherProc.Wait(); close(launcherDone) }()
	t.Cleanup(func() {
		killPID(launcherPID)
		select {
		case <-launcherDone:
		case <-time.After(5 * time.Second):
		}
	})

	home := t.TempDir()
	dir := filepath.Join(scratchRoot(home), "windows-verified")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	record, err := json.Marshal(ownerRecord{
		State:        stateRunning,
		GatewayPID:   os.Getpid(),
		GatewayStart: "not-current-start",
		Launcher:     &procIdentity{PID: launcherPID, Start: launcherStart, Executable: launcherProc.Path},
		Executables:  []string{launcherProc.Path},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ownerFile), record, 0o600))

	var report RecoveryReport
	recoverOne(dir, os.Getpid(), mustWindowsProcessStart(t, os.Getpid()), &report)

	recordedExe := launcherProc.Path
	queriedExe, queryExeErr := processExecutable(launcherPID)
	queriedStart, queryStartErr := processStart(launcherPID)
	t.Logf("DIAG-B report=%+v warnings=%q killed=%d removed=%d", report, report.Warnings, report.Killed, report.Removed)
	t.Logf("DIAG-B recorded launcher pid=%d start=%q executable=%q", launcherPID, launcherStart, recordedExe)
	t.Logf("DIAG-B queried now: alive=%t executable=%q exeErr=%v start=%q startErr=%v", processAlive(launcherPID), queriedExe, queryExeErr, queriedStart, queryStartErr)
	t.Logf("DIAG-B executableMatches(recorded, queried)=%t equalFold=%t", executableMatches(recordedExe, queriedExe), strings.EqualFold(recordedExe, queriedExe))
	if h, openErr := openProcess(launcherPID); openErr != nil {
		t.Logf("DIAG-B openProcess(%d) error: %v", launcherPID, openErr)
	} else {
		_ = windows.CloseHandle(h)
		t.Logf("DIAG-B openProcess(%d) ok (PROCESS_QUERY_LIMITED_INFORMATION|PROCESS_TERMINATE|SYNCHRONIZE)", launcherPID)
	}
	t.Logf("DIAG-B not reachable from the test: killPID returns no error (TerminateProcess result is discarded inside product code)")
	require.Eventually(t, func() bool { return !processAlive(launcherPID) },
		10*time.Second, 20*time.Millisecond,
		"T-99: the verified launcher (its job, target included) is stopped by recovery")
	_, err = os.Stat(dir)
	require.ErrorIs(t, err, os.ErrNotExist, "T-99: the crashed call's folder is removed")
	require.Equal(t, 1, report.Killed, "T-99: exactly the verified launcher is stopped")
	require.Empty(t, report.Warnings)
}

// mustWindowsProcessStart reads the live process's start identity the way the
// recovery code does; a failure fails the test, never a fabricated value.
func mustWindowsProcessStart(t *testing.T, pid int) string {
	t.Helper()
	start, err := processStart(pid)
	require.NoError(t, err, "instrument: the process's start identity must be readable")
	return start
}
