// Package sandbox — SpawnBackgroundChild: shared helper for long-running
// background processes (dev servers) that must run under sandbox hardening.
//
// Used by web_serve (dev mode) to spawn its dev-server child process through
// the sandbox's hardened-exec path. bash's background-session mode ("bash"
// — ADR-036 unified the retired "exec"/"workspace_shell"/"workspace_shell_bg"
// tools into it) does NOT call this helper: its runBackground path
// (pkg/tools/shell.go) builds its own *exec.Cmd and calls
// ApplyChildHardening / StartLocked directly rather than going through
// SpawnBackgroundChild. Both paths apply the same underlying hardening
// primitives, so kernel restrictions (Landlock, seccomp, no-new-privs) apply
// consistently regardless of which tool started the child — but
// SpawnBackgroundChild itself is web_serve-only.
//
// Callers are responsible for:
//   - Waiting on the returned *exec.Cmd (via a goroutine) so the zombie
//     clears when the child exits naturally.
//   - Killing / sending SIGTERM via the OS-level Process handle when the
//     child must be stopped (e.g., on token expiry, agent deletion).
//
// Security contract:
//   - When limits is the zero value (the god-mode bypass path), sandbox
//     hardening is skipped and the child runs without Setpgid / Pdeathsig /
//     prlimit. Callers must check for zero-value Limits before calling
//     SpawnBackgroundChild if they wish to audit the bypass path — this
//     function does not emit audit entries; that is the caller's
//     responsibility.
//   - When limits is non-zero, ApplyChildHardening + ApplyChildPostStartHardening
//     are applied in order. If post-start hardening fails, the child and its
//     process group are ended, the child is collected, and an error is returned.
//   - env merging follows the same rules as sandbox.Run: proxy vars and
//     npm_config_cache are appended last and win over caller-supplied entries.
//   - An explicit PORT=<port> var is appended after mergeEnv so it always
//     takes precedence over any PORT in the supplied env slice.

package sandbox

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// isProcessDoneError reports whether err indicates the process has already
// exited. Both os.ErrProcessDone and syscall.ESRCH are "already gone" signals
// that must not be treated as a security event; every other error is novel and
// requires operator attention.
func isProcessDoneError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH)
}

// SpawnBackgroundChild starts a long-running process under the agent's
// sandbox Limits. Returns the started *exec.Cmd. The caller is responsible
// for waiting/killing.
//
// Performs:
//   - exec.Command(parts[0], parts[1:]...)
//   - cmd.Dir = workspaceDir (when non-empty)
//   - cmd.Env = mergeEnv(env, limits) then appends PORT=<port> when port > 0
//   - ApplyChildHardening pre-start  (skipped when limits is zero-value)
//   - cmd.Start()
//   - ApplyChildPostStartHardening; on failure, ends the child's group,
//     collects the child and returns err
//
// The context is NOT passed to exec.CommandContext — exec.Command is used
// intentionally so that cancellation of the launch context does not SIGKILL
// the long-lived dev server. The server is managed by the DevServerRegistry
// and stopped via SIGTERM on token expiry.
//
// Note: `parts` must be pre-split (by strings.Fields or equivalent). An
// empty slice returns an error immediately without starting any process.
func SpawnBackgroundChild(
	parts []string,
	workspaceDir string,
	env []string,
	port int32,
	limits Limits,
) (*exec.Cmd, error) {
	// No wider root is known here: the log's folder is its own root. Nobody
	// reads the output back, so it goes straight to the folder's log.
	cmd, _, _, err := spawnBackgroundChild(parts, workspaceDir, workspaceDir, env, port, limits, false, nil)
	return cmd, err
}

// SpawnBackgroundChildWithLog is SpawnBackgroundChild for a caller that shows
// the child's output: it also returns the child's open output (BackgroundLog),
// which reads back what this child wrote and nothing else. The caller closes
// it when the child has ended. When output is discarded the reader is nil.
//
// logRoot is the allowed folder that contains workspaceDir (it can be
// workspaceDir itself). It is opened by its path; from there down to the log
// in workspaceDir no link is followed. When logRoot is empty or does not
// contain workspaceDir there is no log.
func SpawnBackgroundChildWithLog(
	parts []string,
	workspaceDir string,
	logRoot string,
	env []string,
	port int32,
	limits Limits,
) (*exec.Cmd, *BackgroundLog, error) {
	cmd, log, _, err := spawnBackgroundChild(parts, workspaceDir, logRoot, env, port, limits, true, nil)
	return cmd, log, err
}

// StartDevServerChild is SpawnBackgroundChildWithLog for a caller that hands
// the program to the DevServerRegistry: instead of the command it returns the
// program's owner (DevServerChild), which nobody else waits for or signals.
// A known reason output was discarded is available on the owner, not the reader.
func StartDevServerChild(
	parts []string,
	workspaceDir string,
	logRoot string,
	env []string,
	port int32,
	limits Limits,
) (*DevServerChild, *BackgroundLog, error) {
	return startDevServerChild(parts, workspaceDir, logRoot, env, port, limits, nil)
}

func startDevServerChild(
	parts []string,
	workspaceDir string,
	logRoot string,
	env []string,
	port int32,
	limits Limits,
	postStartFault func() error,
) (*DevServerChild, *BackgroundLog, error) {
	cmd, childLog, logIssue, err := spawnBackgroundChild(parts, workspaceDir, logRoot, env, port, limits, true, postStartFault)
	if err != nil {
		return nil, nil, err
	}
	child := ownDevServerChild(cmd)
	child.logIssue = logIssue
	return child, childLog, nil
}

// spawnBackgroundChild is the one start of a background child. readBack says
// whether the caller wants a reader. If output is discarded, the reader stays
// nil and the issue describes why, when known.
// postStartFault, when set, runs at the step that sets the limits after the
// start, and its error stands in for that step's; it is nil outside test
// builds.
func spawnBackgroundChild(
	parts []string,
	workspaceDir string,
	logRoot string,
	env []string,
	port int32,
	limits Limits,
	readBack bool,
	postStartFault func() error,
) (*exec.Cmd, *BackgroundLog, BackgroundLogIssue, error) {
	if len(parts) == 0 {
		return nil, nil, backgroundLogIssueUnspecified, fmt.Errorf("SpawnBackgroundChild: empty command parts")
	}

	// #nosec G204 -- parts is the sandboxed dev-server tool's command-line
	// (pkg/tools/web_serve.go's spawnDevChild), authorized upstream by the
	// agent's explicit tool policy (Hard Constraint #6), not shell-interpolated
	// (exec.Command takes argv directly, no shell involved). The security
	// boundary is ApplyChildHardening/ApplyChildPostStartHardening below plus
	// Limits confinement, not argv validation.
	cmd := exec.Command(parts[0], parts[1:]...)
	if workspaceDir != "" {
		cmd.Dir = workspaceDir
	}

	// Merge proxy + npm-cache vars via the shared mergeEnv helper (whose base
	// is the scrubbed child allowlist), then the port/host pins. FR-239: the
	// child environment is exactly that — the allowlist base, the caller's env,
	// the injected proxy/cache vars, and these two pins, in one unconditional
	// assignment. The last git setting in it: the run's proxy login is not
	// given to a credential helper to keep.
	cmd.Env = withProxyLoginNotStored(append(mergeEnv(env, limits), bgPortHostAdditions(port)...), limits)

	// Stdio: bind stdin to an empty reader, and route stdout/stderr to a
	// log file inside the workspace so operators can debug a silently-dying
	// dev server. Without a log (no workspaceDir, or the log can't be opened)
	// the output goes to the null device, opened here as a file: the child
	// then writes to a file either way, and its end does not depend on who
	// else holds its output. os/exec would open the null device itself for nil
	// streams, on the thread that starts the child, which already carries the
	// child's Landlock rules; opening it here does not depend on those rules.
	//
	// The log is appended to (no truncation), so successive spawns accumulate
	// their output. It is opened once, here, as an ordinary file with a single
	// name and without following a link below logRoot (openChildLog), and never
	// again by its path. For a caller that reads the output back, childLog says
	// which file the child writes to (startChildLog): the folder's log while no
	// other running child of such a caller writes to it, otherwise a file of
	// this start's own. The caller closes childLog; the child keeps its own
	// copy of its output handle from the start on.
	if cmd.Stdin == nil {
		cmd.Stdin = bytes.NewReader(nil)
	}
	var childLog *BackgroundLog
	var logIssue BackgroundLogIssue
	// Output handles nobody reads back: closed here after the start, the
	// child keeps its copies.
	var afterStart []*os.File
	closeAfterStart := func() {
		for _, f := range afterStart {
			// Nothing was written through this copy of the handle.
			if closeErr := f.Close(); closeErr != nil {
				_ = closeErr
			}
		}
		afterStart = nil
	}
	if cmd.Stdout == nil || cmd.Stderr == nil {
		var logSink io.Writer
		if workspaceDir != "" {
			f, err := openChildLog(logRoot, workspaceDir, backgroundLogName)
			switch {
			case err != nil:
				if readBack && errors.Is(err, errChildLogNotOrdinary) {
					logIssue = BackgroundLogNotOrdinary
				}
				slog.Warn("spawn_bg: dev-server log file could not be opened — output will be discarded",
					"path", filepath.Join(workspaceDir, backgroundLogName), "error", err)
			case readBack:
				childLog, logIssue = startChildLog(f, logRoot, workspaceDir)
				if childLog != nil {
					logSink = childLog.f
				}
			default:
				afterStart = append(afterStart, f)
				logSink = f
			}
		}
		if logSink == nil {
			null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
			if err != nil {
				// Without the null device the output is read and dropped here.
				slog.Warn("spawn_bg: the null device could not be opened for discarded output", "error", err)
				logSink = io.Discard
			} else {
				afterStart = append(afterStart, null)
				logSink = null
			}
		}
		if cmd.Stdout == nil {
			cmd.Stdout = logSink
		}
		if cmd.Stderr == nil {
			cmd.Stderr = logSink
		}
	}

	// Zero-value Limits (the god-mode bypass path): skip ApplyChildHardening entirely.
	isZero := (limits == Limits{})
	if !isZero {
		if err := ApplyChildHardening(cmd, limits); err != nil {
			childLog.Close()
			closeAfterStart()
			return nil, nil, backgroundLogIssueUnspecified, fmt.Errorf("SpawnBackgroundChild: apply hardening: %w", err)
		}
		// Background dev servers must outlive the goroutine that forked
		// them. PR_SET_PDEATHSIG fires when the parent OS *thread* exits
		// (not the process), and Go's runtime can retire OS threads at any
		// time — that would kill the dev server seconds after spawn. The
		// DevServerRegistry handles lifecycle via token expiry + explicit
		// SIGTERM, so we clear Pdeathsig here. Setpgid stays so the registry
		// can SIGTERM the whole process group on shutdown.
		clearPdeathsigForBackground(cmd)
	}

	// Thread-locked spawn: re-applies Landlock to the launching OS thread
	// so the child inherits the kernel sandbox. See StartLocked for the
	// full rationale. clearPdeathsigForBackground above ensures the dev
	// server survives the launching thread's death.
	// limits.KernelPolicy carries the TURN's policy (nil when the caller has
	// no turn), so on Linux the launching thread's Landlock domain is the
	// turn's, not the boot-global one — matching what ApplyChildHardening
	// above already did for the macOS Seatbelt profile.
	if err := StartLockedWithPolicy(cmd, limits.KernelPolicy); err != nil {
		childLog.Close()
		closeAfterStart()
		return nil, nil, backgroundLogIssueUnspecified, fmt.Errorf("SpawnBackgroundChild: start %s: %w", strings.Join(parts, " "), err)
	}
	closeAfterStart()

	// Post-start hardening (Windows Job Object assignment, prlimit on Linux).
	if !isZero {
		var hardeningErr error
		if postStartFault != nil {
			hardeningErr = postStartFault()
		}
		if hardeningErr == nil {
			hardeningErr = ApplyChildPostStartHardening(cmd, limits)
		}
		if hardeningErr != nil {
			return nil, nil, backgroundLogIssueUnspecified, endPartlyLimitedChild(cmd, childLog, hardeningErr)
		}
	}

	return cmd, childLog, logIssue, nil
}

// endPartlyLimitedChild is the end of a start whose limits could not be set
// after the program had started. The program already runs, and may have
// started others: its whole group is ended while its number is still held, at
// once, because it runs without its limits until then. Then it is collected,
// and the returned error names why the limits failed.
// When something of it still runs after the forced stop, the error says so
// too; that is a security event, logged as an error, and the program is then
// collected whenever it ends.
func endPartlyLimitedChild(cmd *exec.Cmd, childLog *BackgroundLog, hardeningErr error) error {
	child := ownDevServerChild(cmd)
	stopErr := killDevServerChild(child)
	if stopErr != nil {
		slog.Error("SpawnBackgroundChild: post-start hardening failed AND the child could not be ended; it may still be running",
			"pid", child.pid, "stop_err", stopErr, "hardening_err", hardeningErr)
		go func() {
			child.Collect()
			childLog.Close()
		}()
		return fmt.Errorf("SpawnBackgroundChild: post-start hardening: %w; ending the program also failed: %w",
			hardeningErr, stopErr)
	}
	child.Collect()
	childLog.Close()
	return fmt.Errorf("SpawnBackgroundChild: post-start hardening: %w", hardeningErr)
}

// bgPortHostAdditions names the two pins a background dev-server child gets on
// top of mergeEnv's output, in the order they are appended there:
//
//	PORT — only when port > 0, and last-wins, so it overrides any PORT the
//	       caller put in env (POSIX first-seen-wins lookup).
//	HOST — 127.0.0.1 unconditionally, so dev servers that default to 0.0.0.0
//	       bind loopback; the reverse proxy is the only external-access path.
//
// It is a function (not an inline append chain) so SpawnBackgroundChild's
// final child-environment assignment is a single unconditional expression.
func bgPortHostAdditions(port int32) []string {
	additions := []string{}
	if port > 0 {
		additions = append(additions, fmt.Sprintf("PORT=%d", port))
	}
	return append(additions, "HOST=127.0.0.1")
}
