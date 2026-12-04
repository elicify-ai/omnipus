//go:build linux

package gateway

// Settings #1519 lane B — test-author closures for the CHECK round S rows
// RS-S14-THREAD and RS-S14-ERR (the S-14 restart exec path).
//
// These close test GAPS: the production code is already correct on the
// release, so a red run against the release is NOT the expected result; each
// test is reported with the run it got.
//
// Oracles (documents, never the behaviour of the code under test):
//   - restart_exec_thread.go's own header and the fix list's S-14: a Landlock
//     domain belongs to the OS thread that applied it and is inherited by an
//     exec, so a restart must be exec'd from the thread parked BEFORE the
//     sandbox was applied — a restart asked for from a confined thread must
//     still start the new image OUTSIDE the old domain.
//   - fix list S-14: "at minimum an exec failure must be logged at Error and
//     must not leave the gateway silently dead" — a real exec failure in the
//     parked worker ends the process non-zero with exactly one Error record
//     naming the real cause.
//   - the handler's own design comment in HandleGatewayRestart: a restart
//     that cannot run must be refused before the client is told it is
//     restarting (500 before any 202).
//
// How the deterministic calling-thread case works: the test re-executes its
// own binary. Phase 1 parks the restart thread first (the boot order), pins
// its goroutine to one OS thread, confines THAT thread with a Landlock
// ruleset that denies creating regular files anywhere, proves the
// confinement, and asks for the restart from that thread. Phase 2 is the
// re-exec'd image: it creates the marker file, which is possible only when
// the exec came from the unconfined parked thread. The Go scheduler, which
// let the calling-thread fault survive five runs of the real-process test,
// is taken out of the question by fixing the calling thread.
import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

const (
	s14taPhaseKey   = "OMNIPUS_S14TA_PHASE"
	s14taMarkerKey  = "OMNIPUS_S14TA_MARKER"
	s14taChildKey   = "OMNIPUS_S14TA_CHILD"
	s14taBigKey     = "OMNIPUS_S14TA_BIG"
	s14taContent    = "the restarted image started outside the old Landlock domain"
	s14taThreadName = "TestSettingsS14RestartFromConfinedThreadLeavesTheDomain"
	s14taExecName   = "TestSettingsS14WorkerExecFailureIsErrorAndNonzero"
	syLandlockCreate = 444 // landlock_create_ruleset
	syLandlockSelf   = 446 // landlock_restrict_self
	// Landlock ABI v1 filesystem rights: WRITE_FILE (1<<1) and MAKE_REG (1<<8).
	// Handled with no allow rule, they deny writing and creating regular files
	// anywhere for the confined thread and its descendants.
	s14taHandledFS = (1 << 1) | (1 << 8)
)

type s14taRulesetAttr struct {
	handledAccessFS uint64
}

// TestSettingsS14RestartFromConfinedThreadLeavesTheDomain — RS-S14-THREAD:
// the restart execs from the parked thread, never from whichever thread
// happens to serve the request.
func TestSettingsS14RestartFromConfinedThreadLeavesTheDomain(t *testing.T) {
	marker := os.Getenv(s14taMarkerKey)
	switch os.Getenv(s14taPhaseKey) {
	case "1":
		s14taPhaseOne(t, marker)
		return
	case "2":
		s14taPhaseTwo(t, marker)
		return
	}

	dir := t.TempDir()
	marker = filepath.Join(dir, "successor-marker")
	tmp := filepath.Join(dir, "tmp")
	require.NoError(t, os.Mkdir(tmp, 0o700))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+s14taThreadName+"$", "-test.count=1", "-test.v", "-test.timeout=150s")
	cmd.Env = append(os.Environ(), s14taPhaseKey+"=1", s14taMarkerKey+"="+marker, "TMPDIR="+tmp)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "S-14: a restart asked for from a confined thread must still start the new image outside the old domain; child output:\n%s", out)
	got, readErr := os.ReadFile(marker)
	require.NoError(t, readErr, "S-14: the restarted image must have created the marker file; child output:\n%s", out)
	assert.Equal(t, s14taContent, string(got))
	assert.Equal(t, 2, strings.Count(string(out), "=== RUN   "+s14taThreadName),
		"instrument: the child ran twice (before and after the restart), so the restart really replaced the process; child output:\n%s", out)
}

// s14taPhaseOne runs in the child before the restart.
func s14taPhaseOne(t *testing.T, marker string) {
	t.Helper()
	require.NotEmpty(t, marker, "instrument: the marker path comes from the parent")
	// The boot order: the restart thread is parked BEFORE the sandbox is applied.
	startRestartExecThread()
	require.True(t, restartThreadReady(), "instrument: the restart thread is parked")
	// Positive instrument: before confinement this process can create a file.
	require.NoError(t, os.WriteFile(marker+".before", []byte("x"), 0o600), "instrument: creating a file works before confinement")

	// Pin this goroutine to its thread for the life of the child, as the boot
	// apply does while it restricts.
	runtime.LockOSThread()
	attr := s14taRulesetAttr{handledAccessFS: s14taHandledFS}
	fd, _, errno := unix.Syscall(syLandlockCreate, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	require.Equal(t, unix.Errno(0), errno, "instrument: landlock_create_ruleset")
	_, _, errno = unix.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0)
	require.Equal(t, unix.Errno(0), errno, "instrument: prctl(PR_SET_NO_NEW_PRIVS)")
	_, _, errno = unix.Syscall(syLandlockSelf, fd, 0, 0)
	require.Equal(t, unix.Errno(0), errno, "instrument: landlock_restrict_self")
	require.NoError(t, unix.Close(int(fd)))

	// Negative instrument: this thread is confined now, so creating a file here must fail.
	confinedFile, err := os.OpenFile(marker+".after", os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_ = confinedFile.Close()
	}
	require.Error(t, err, "instrument: creating a file must be denied on the confined thread")

	// The successor learns its phase from the environment the restart carries over.
	require.NoError(t, os.Setenv(s14taPhaseKey, "2"))
	err = restartThisImage()
	t.Fatalf("S-14: the restart returned instead of replacing the process: %v", err)
}

// s14taPhaseTwo runs in the re-exec'd image.
func s14taPhaseTwo(t *testing.T, marker string) {
	t.Helper()
	require.NotEmpty(t, marker, "instrument: the marker path survives the restart in the environment")
	require.NoError(t, os.WriteFile(marker, []byte(s14taContent), 0o600),
		"S-14: the restarted image must start outside the old Landlock domain; creating a regular file is denied inside it")
}

// TestSettingsS14WorkerExecFailureIsErrorAndNonzero — RS-S14-ERR (a): a real
// exec failure inside the parked worker (the child environment is too large
// for execve, E2BIG, set after the child itself has started) is logged at
// Error naming the real cause and does not return as success.
func TestSettingsS14WorkerExecFailureIsErrorAndNonzero(t *testing.T) {
	if os.Getenv(s14taChildKey) == "1" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
		startRestartExecThread()
		require.True(t, restartThreadReady(), "instrument: the child parked its restart thread")
		require.NoError(t, os.Setenv(s14taBigKey, strings.Repeat("x", 200000)))
		reExecProcess("s14ta-diagnostic")
		t.Fatal("S-14: a failed exec returned without terminating nonzero")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+s14taExecName+"$")
	cmd.Env = append(os.Environ(), s14taChildKey+"=1")
	raw, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "S-14: a failed restart must not silently return success: %s", raw)
	assert.NotZero(t, exit.ExitCode(), "S-14: the process dies non-zero, never silently alive")
	var errs []map[string]any
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal(line, &record), "structured child log: %s", line)
		if record["level"] == "ERROR" {
			errs = append(errs, record)
		}
	}
	require.Len(t, errs, 1, "S-14: exactly one Error record names the failure; logs=%s", raw)
	assert.Contains(t, errs[0]["error"], "argument list too long", "S-14: the real cause (E2BIG) is in the record")
}

// TestSettingsS14RestartRefusedBeforeAckWithoutThread — RS-S14-ERR (b): with
// no restart thread parked and no stub restarter, POST /gateway/restart
// answers 500 and never acknowledges with 202.
func TestSettingsS14RestartRefusedBeforeAckWithoutThread(t *testing.T) {
	require.False(t, restartThreadReady(), "instrument: this narrow run never parks the restart thread")
	api := newTestRestAPIWithHome(t)
	require.Nil(t, api.restarter, "instrument: no stub restarter, so the production branch runs")
	w := httptest.NewRecorder()
	api.HandleGatewayRestart(w, withAdminCtx(httptest.NewRequest(http.MethodPost, "/api/v1/gateway/restart", nil)))
	assert.Equal(t, http.StatusInternalServerError, w.Code,
		"S-14: nothing can run the restart, so the handler must refuse before the ack (body: %s)", w.Body.String())
	assert.NotContains(t, w.Body.String(), "restarting", "S-14: a refused restart must not tell the client it is restarting")
}
