// Package sandbox — hardened-exec child wrapper for Tier 2 (build_static)
// and Tier 3 (web_serve dev mode) tools, plus "bash" (ADR-036 unified the
// retired "exec"/"workspace_shell"/"workspace_shell_bg" tools into it).
// bash's background-session mode shares the same ApplyChildHardening /
// StartLocked spawn path as Tier 2/3, but it is NOT itself "Tier 3" — it has
// no dev-server port-exposure or preview-URL capability (that capability was
// dropped, not ported, when workspace_shell_bg was merged; ADR-036 §3.1).
//
// Cross-platform contract — what each platform's applyPlatformHardening /
// applyPostStartHardening actually does:
//
//   - Linux: Setpgid (so the whole subtree can be signaled) + Pdeathsig=
//     SIGTERM (so an orphaned child dies if the gateway exits). Post-start,
//     prlimit sets RLIMIT_NPROC unconditionally (fork-bomb cap) and RLIMIT_AS
//     when Limits.MemoryLimitBytes is non-zero. NOTE: RLIMIT_CPU is
//     deliberately NOT used — cpu-time != wall-clock, so the timeout is
//     enforced via context cancellation instead (see Limits.TimeoutSeconds).
//   - macOS: Setpgid only. There is NO Pdeathsig (XNU has no equivalent) and
//     NO memory limit (RLIMIT_AS is unimplemented on XNU; RLIMIT_DATA does not
//     cover the mmap regions where Node/V8 live and prlimit does not exist, so
//     MemoryLimitBytes is ignored — applyPostStartHardening only logs a WARN
//     and Run reports Result.MemoryLimitUnsupported=true). No isolation
//     primitive beyond normal OS user permissions.
//   - Windows: Job Object with JOBOBJECT_EXTENDED_LIMIT_INFORMATION
//     (process-memory limit + KILL_ON_JOB_CLOSE so the child dies if the
//     gateway exits). No DACL / Restricted Token / AppContainer.
//
// Landlock + seccomp are NOT applied by this package's per-child hardening.
// The gateway sets both up once at boot (Linux >= 5.13, enforce/permissive
// mode only). The seccomp filter covers every thread of the process, so every
// child inherits it. Landlock rules belong to one thread and the gateway's own
// threads carry none, so the Run and StartLocked entry points lock a fresh OS
// thread and call restrictCurrentThreadIfNeeded BEFORE forking; the child
// inherits the rules from that thread. Callers that build their own *exec.Cmd
// and use ApplyChildHardening directly (instead of Run/StartLocked) do NOT get
// that per-thread re-apply and must perform the spawn on an already-restricted
// thread themselves (bash's background-session path routes through StartLocked
// for exactly this reason; "bash" is ADR-036's unification of the retired
// "exec"/"workspace_shell"/"workspace_shell_bg" tools). On older kernels,
// non-Linux platforms, and sandbox mode "off", there is no Landlock/seccomp
// domain to inherit at all.
//
// All platforms inject HTTP_PROXY/HTTPS_PROXY (lower- and upper-case) when
// Limits.EgressProxyAddr is non-empty, and npm_config_cache when
// Limits.WorkspaceDir is non-empty (per-agent npm cache so concurrent builds
// don't fight over a shared cache). See mergeEnv. Egress-proxy coverage is
// HTTP/HTTPS only — raw TCP connect() is not routed through the proxy.
//
// Threat note: Tier 2 and Tier 3 are documented as trusted-prompt features.
// On the sandbox-off path the child has the gateway user's full filesystem
// reach and raw TCP egress is unblocked; on the sandbox-on path the gateway's
// Landlock FS rules and bind/connect port allow-list constrain it. Operator
// awareness remains a primary control.

package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/childenv"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

// restrictAuditHook is the package-level audit emitter for B1.2(d)
// per-thread restrict failures. Set by SetRestrictAuditHook at gateway
// boot; nil until then. Stored atomically so the read path on the
// hardened-exec hot loop is lock-free.
//
// Threat note: a per-thread restrict failure means the OS thread we
// locked could not have its Landlock domain re-applied, so the spawn
// MUST abort (the caller surfaces an error). Audit emission is a loud
// signal that the gateway's kernel sandbox is in a degraded state — an
// operator who sees this entry should investigate kernel ABI / namespace
// drift immediately.
var restrictAuditHook atomic.Pointer[func(*audit.Entry)]

// SetRestrictAuditHook installs the audit emitter for per-thread restrict
// failures. Pass nil to clear (used in tests). Safe to call from any
// goroutine. The function is invoked from within Run / StartLocked
// goroutines that have runtime.LockOSThread'd, so implementations MUST
// be cheap and non-blocking.
//
// B1.2(d): the gateway wires this at boot to agent.AgentLoop.AuditLogger().Log
// so a Landlock / seccomp re-apply failure on a worker thread surfaces in the
// audit JSONL rather than only in slog.
func SetRestrictAuditHook(fn func(*audit.Entry)) {
	if fn == nil {
		restrictAuditHook.Store(nil)
		return
	}
	restrictAuditHook.Store(&fn)
}

// gitDenyAuditHook is the package-level audit emitter for git-evidence sandbox
// denials (ADR-053 D17). Set by SetGitDenyAuditHook at gateway boot; nil until
// then. Stored atomically so the hardened-exec vet path stays lock-free.
var gitDenyAuditHook atomic.Pointer[func(*audit.Entry)]

// SetGitDenyAuditHook installs the audit emitter for git-evidence sandbox
// denials. Pass nil to clear (tests). Safe to call from any goroutine.
//
// The gateway wires this at boot to the same audit sink as SetRestrictAuditHook
// so a blocked `git commit --amend` / `.git` tamper attempt surfaces in the
// audit JSONL, not only in slog.
func SetGitDenyAuditHook(fn func(*audit.Entry)) {
	if fn == nil {
		gitDenyAuditHook.Store(nil)
		return
	}
	gitDenyAuditHook.Store(&fn)
}

// GitDenyAuditHookWired reports whether a git-evidence denial emitter is
// installed. It exists so a boot-level test can prove the gateway actually
// wires the hook: on 2026-09-12 the setter had existed for months with no
// caller, and 182 evidence-repo denials in one CI run reached slog only,
// never the audit trail.
func GitDenyAuditHookWired() bool { return gitDenyAuditHook.Load() != nil }

// RestrictAuditHookWired is GitDenyAuditHookWired's twin for the per-thread
// restrict-failure emitter.
func RestrictAuditHookWired() bool { return restrictAuditHook.Load() != nil }

// emitGitDeny records a git-evidence sandbox denial (Decision == "deny") with
// the full explainable PolicyRule, argv, and cwd. Falls back to slog.Warn when
// no hook is wired so the denial is never silent.
func emitGitDeny(dec ExecDecision, argv []string, cwd string) {
	hookPtr := gitDenyAuditHook.Load()
	if hookPtr == nil {
		slog.Warn("hardened_exec: git-evidence sandbox block (no audit hook wired)",
			"policy_rule", dec.PolicyRule, "reason", dec.Reason,
			"git_dir", dec.GitDir, "verb", dec.Verb, "cwd", cwd)
		return
	}
	// argv[0] is the command; keep the full argv in details but never the env.
	(*hookPtr)(&audit.Entry{
		Event:      "git_evidence_sandbox_block",
		Decision:   audit.DecisionDeny,
		Tool:       "bash",
		Command:    strings.Join(argv, " "),
		PolicyRule: dec.PolicyRule,
		Details: map[string]any{
			"reason":  dec.Reason,
			"git_dir": dec.GitDir,
			"verb":    dec.Verb,
			"cwd":     cwd,
		},
	})
}

// ErrGitEvidenceProtected is returned by Run when a child would tamper with a
// protected git-evidence repository (ADR-053 D17 sandbox block).
var ErrGitEvidenceProtected = errors.New("hardened_exec: blocked — command would modify protected git-evidence repository (.git)")

// emitRestrictFailure dispatches to the registered hook, falling back to
// slog.Error when no hook is wired. Called from Run and StartLocked when
// restrictCurrentThreadIfNeeded returns a non-nil error so the operator
// sees the failure in audit even though the spawn itself aborts.
func emitRestrictFailure(callsite string, err error) {
	if err == nil {
		return
	}
	hookPtr := restrictAuditHook.Load()
	if hookPtr == nil {
		slog.Error("hardened_exec: per-thread restrict failed (no audit hook wired)",
			"callsite", callsite, "error", err)
		return
	}
	(*hookPtr)(&audit.Entry{
		Event:    "sandbox_restrict_failed",
		Decision: audit.DecisionError,
		Details: map[string]any{
			"callsite": callsite,
			"error":    err.Error(),
			"phase":    "per_thread_restrict",
		},
	})
}

// isAllowedChildEnvKey reports whether name passes the allowlist for the
// hardened-exec child environment. The allowlist itself lives in
// pkg/childenv (a leaf package) so pkg/security's exec proxy can apply the
// same closed set without an import cycle — pkg/sandbox's egress proxy
// imports pkg/security for its SSRF checker, so the reverse edge cannot
// exist. See the childenv package comment.
func isAllowedChildEnvKey(name string) bool {
	return childenv.AllowedKey(name)
}

// ScrubGatewayEnv returns a copy of os.Environ() filtered through the child
// process allowlist (see pkg/childenv). It is exported so callers outside
// this package (e.g. pkg/tools's bash, in shell.go) can apply the same filter
// regardless of whether the kernel sandbox is active, and it is the function
// every FR-239 spawn site must start its child environment from.
//
// Naming: the public function name is preserved across the #155 item-3
// rework (denylist → allowlist) so callers do not need to change. Internally
// the implementation is childenv.Filter — that name better reflects the
// semantics.
//
// Closes pentest item 3 (#155); FR-239 extends its reach to every spawn site.
func ScrubGatewayEnv() []string {
	return childenv.Filter()
}

// RunnerCredentialEnvKeys returns a sorted snapshot of the external-CLI runner
// credential-env allowlist (see childenv.RunnerCredentialKeys). Exported for
// the runner package's tests and for audit tooling that needs to enumerate the
// exact secret-bearing keys that may reach a runner child. The returned slice
// is a copy; mutating it does not affect the allowlist.
func RunnerCredentialEnvKeys() []string {
	return childenv.RunnerCredentialKeys()
}

// ScrubGatewayEnvForRunner returns os.Environ() filtered through the UNION of
// the generic child allowlist AND the external-CLI runner credential
// allowlist (both defined in pkg/childenv).
//
// This is the ONLY function that lets credential-bearing env vars through. It
// is reserved for the Spec-4 external-agent CLI runner spawn path (FR-5.3 —
// "the CLI's credentials are passed via the env-allowlist"). Generic children
// (bash, web_serve, build_static) MUST keep using ScrubGatewayEnv,
// which excludes these keys.
//
// The runner still spawns inside a git-worktree FS boundary and under the
// external CLI's own kernel sandbox; the credential env is what lets the CLI
// authenticate to its model provider from inside that confinement.
func ScrubGatewayEnvForRunner() []string {
	return childenv.FilterForRunner()
}

// ChildAttachment adds a connected-programs set to a child before Run starts
// it: the program variables to cmd.Env and the masking writers in front of
// cmd.Stdout and cmd.Stderr. *programs.ResolvedPrograms implements it. An
// error means the child must not start.
type ChildAttachment interface {
	AttachTo(cmd *exec.Cmd) error
}

// Limits describes resource caps and environment hints for a hardened child.
//
// Zero values are interpreted as "no limit" for TimeoutSeconds and
// MemoryLimitBytes; callers SHOULD pass concrete defaults from config (e.g.
// cfg.Tools.BuildStatic.TimeoutSeconds = 300, MemoryLimitBytes = 512 MiB)
// rather than relying on unbounded execution.
type Limits struct {
	// TimeoutSeconds is the wall-clock hard-kill deadline. 0 disables the
	// timeout (the parent context governs cancellation instead). On Linux
	// this is enforced via context cancellation; we do NOT use RLIMIT_CPU
	// because cpu-time != wall-clock and a build that sleeps for I/O could
	// run forever.
	TimeoutSeconds int32

	// MemoryLimitBytes caps the child's address space (Linux RLIMIT_AS,
	// Windows JOB_OBJECT_LIMIT_PROCESS_MEMORY). 0 disables the cap. Values
	// below 64 MiB are not validated here — the BuildStatic boot validator
	// rejects them earlier in the call chain.
	MemoryLimitBytes uint64

	// WorkspaceDir is the agent's workspace root. When non-empty,
	// npm_config_cache is set to <WorkspaceDir>/.npm-cache.
	// This is also the cwd of the child process.
	WorkspaceDir string

	// EgressProxyAddr is the loopback address (e.g. "127.0.0.1:54321") of
	// the egress proxy started by the caller. When non-empty, HTTP_PROXY
	// and HTTPS_PROXY are injected into the child's environment so HTTP/
	// HTTPS traffic flows through the allow-listed proxy.
	//
	// acknowledgement: this is HTTP/HTTPS only. Raw TCP connect
	// is NOT covered. Documented as a trusted-prompt-feature limitation.
	EgressProxyAddr string

	// EgressProxyToken (D-13 fix, 2026-09-24 security review) is an opaque
	// per-run or per-session credential, embedded as the proxy URL's
	// userinfo (`http://<token>@host:port`), that a D8 network-preflight
	// approval mints so the child's traffic is recognised as the SPECIFIC
	// approved run/session by EgressProxy.hostAllowed's Proxy-Authorization
	// check (pkg/sandbox/egress_proxy.go) — the fix for an approved D8
	// escalation only widening the KERNEL port rule while the egress
	// proxy's own, separate host allow-list still 403'd every request.
	// Empty for every non-bash caller of BuildLimits/ResolveLimits (web_
	// serve, environment_setup, …) and for a bash call with no approved
	// hosts — those continue to rely solely on the proxy's static,
	// operator-configured cfg.Sandbox.EgressAllowList, exactly as before
	// this fix.
	EgressProxyToken string

	// Programs is the connected-programs set for the child Run builds
	// (connected programs I-1; in production a *programs.ResolvedPrograms):
	// Run calls its AttachTo after its own environment merge and output
	// capture are set, before the launch, so program variables reach the
	// child and the masking writers sit in front of the capture cap. Nil = no
	// programs. It is an interface so this package does not import
	// pkg/programs (and through it the model providers: FR-045's no-model
	// knowledge graph path).
	Programs ChildAttachment

	// KernelPolicy is the PER-TURN kernel-enforcement policy for this child,
	// typically produced by sandbox.DeriveKernelPolicy from the turn's
	// authored fspolicy.FSPolicy (spec unified-file-access-and-mounts FR-4.0).
	//
	// nil is the explicit "no per-turn policy supplied" value, and it is NOT
	// the same as "run unconfined": every platform falls back to its existing
	// boot-global behaviour when this is nil, so a spawn path with no turn
	// (MCP server startup, anything before a policy is applied) sees no
	// change. A non-nil pointer is what narrows the child from "everything the
	// gateway may touch" to "everything THIS TURN may touch".
	//
	// Both platforms consume it, by different mechanisms:
	//
	//   - macOS: applyPlatformHardening renders it into the child's Seatbelt
	//     profile (SeatbeltBackend.ApplyToCmd).
	//   - Linux: the spawning thread's Landlock domain is rebuilt from it
	//     before the fork, and the child inherits that domain — see
	//     RestrictCurrentThreadWithPolicy. Run passes it there directly;
	//     background spawns go via StartLockedWithPolicy.
	//
	// The pointer (not a value) is deliberate: SandboxPolicy is not small
	// (FilesystemRules/BindPortRules/ConnectPortRules can each run into the
	// thousands for a production dev-server port range), and a nil pointer is
	// the only way to distinguish "no policy" from "the zero-value policy"
	// without adding a second bool field that could drift from it.
	KernelPolicy *SandboxPolicy
}

// Result captures the outcome of a hardened child execution.
type Result struct {
	// Stdout and Stderr are the captured byte streams. Both are bounded
	// to 4 MiB each; longer output is truncated with a notice appended.
	Stdout []byte
	Stderr []byte

	// ExitCode is the child's exit code. -1 indicates the process was
	// killed by a signal (e.g. SIGTERM on timeout); inspect TimedOut.
	ExitCode int

	// TimedOut is true when the wall-clock deadline elapsed before the
	// child exited on its own. On timeout the child's entire process GROUP
	// is signaled (Unix: SIGTERM, then SIGKILL after a 1-second grace —
	// see installProcessGroupCancel; Windows: TerminateProcess on the child
	// via the os/exec default cancel). A cross-platform cmd.WaitDelay (5s)
	// backstops the kill so a grandchild that escaped the group-kill and
	// still holds an inherited stdout/stderr pipe cannot block Wait beyond
	// that window. Either way Run returns promptly after the deadline rather
	// than waiting for a pipe-holding grandchild to exit on its own.
	TimedOut bool

	// Duration is the elapsed wall-clock time of the child run.
	Duration time.Duration

	// MemoryLimitUnsupported is true when the caller requested a non-zero
	// MemoryLimitBytes but the platform-specific post-start hardener could
	// not enforce it (currently darwin only — RLIMIT_AS unsupported on XNU).
	// Linux and Windows always set this to false because both backends
	// enforce the cap or fail the spawn outright.
	//
	// Tooling SHOULD surface this to the agent via the result preamble so
	// operators of cross-platform builds know the cap is best-effort. See
	// HIGH-1 (silent-failure-hunter).
	MemoryLimitUnsupported bool
}

// outputCap bounds captured stdout/stderr per stream. 4 MiB is enough for
// build logs while preventing a runaway child from exhausting gateway memory.
const outputCap = 4 << 20

// waitDelay is the cross-platform backstop on cmd.Wait. Per os/exec semantics
// its timer starts at whichever happens first — the command's context is done,
// or Wait observes that the child process has exited — and when it elapses,
// os/exec terminates a still-running child, closes the I/O pipes and forcibly
// returns from Wait. It therefore bounds two waits: after cancellation
// (timeout fired or the caller's ctx was canceled), where a grandchild that
// escaped the process-group kill (e.g. one that called setsid and so holds an
// inherited stdout pipe) cannot block Wait indefinitely; and after a normal
// end (#2509), where a command that exited by itself returns once the delay
// elapses even though a program it started keeps the pipes open — without the
// limit, Wait would block until that program exits on its own. The
// process-group cancel (installProcessGroupCancel) kills the group well inside
// this window on Unix (1s grace); WaitDelay is the safety net, not the primary
// mechanism. Unconditional and cross-platform — set even when no explicit
// TimeoutSeconds is configured so a caller-context cancellation is also
// bounded. A caller reading a Wait error that wraps ErrWaitDelay while the
// run context is still live is looking at a command that ended by itself (see
// PrepareCommandForTermination and runOnCurrentThread's exit mapping).
const waitDelay = 5 * time.Second

// PrepareCommandForTermination arms a caller-built command with the sandboxed
// path's end-of-run contract (#2509): Stop (the command's context is
// canceled) and the wall-clock timeout end the whole command — the direct
// child AND everything it started — not just the direct child, and cmd.Wait
// can never block on a stuck output pipe. The God Mode exec path
// (pkg/tools/shell.go::runUnconstrained) calls it right after building its
// command, because it has no applyPlatformHardening of its own; Run's
// foreground path calls it after applyPlatformHardening (the Setpgid step is
// an idempotent re-assert there).
//
// It must be called right after the command is built, before anything else
// sets SysProcAttr: the later God Mode steps (ApplyChildKernelPolicy on
// macOS, StartLockedWithPolicy's clearPdeathsigForBackground on Linux) mutate
// the existing struct in place and never replace it, so the process group set
// here survives them.
//
// Three things, in order:
//   - Unix: the child becomes its own process group (Setpgid), so the group
//     cancel below reaches everything the command started. Windows has no
//     process groups in Go's os/exec: no-op there.
//   - installProcessGroupCancel: on cancellation, SIGTERM the whole group and
//     SIGKILL after a short grace (Unix); on Windows the os/exec default
//     (TerminateProcess on the child) stays.
//   - cmd.WaitDelay: the backstop so neither a group escapee nor a program
//     the command left running can hold the output pipe open and block Wait
//     forever. It also bounds the normal end: a command that exits by itself
//     while a program it started keeps the output open returns after the
//     delay (see waitDelay), and exec reports exec.ErrWaitDelay for it —
//     callers map that to success with exit code 0 while the run context is
//     still live.
//
// Accepted limits (#2509, decided behaviour 5): a program that leaves its
// process group (e.g. via setsid) lives on after the run ends — the run
// still ends, via WaitDelay; on Windows, programs a command started can live
// on — only the direct child is terminated.
func PrepareCommandForTermination(cmd *exec.Cmd) {
	setChildProcessGroup(cmd)
	installProcessGroupCancel(cmd)
	cmd.WaitDelay = waitDelay
}

// ErrEmptyArgv is returned by Run when called with no command to execute.
var ErrEmptyArgv = errors.New("hardened_exec: argv is empty")

// Run launches argv as a hardened child process.
//
// The child:
// - Runs in WorkspaceDir as cwd (when set).
// - Has the merged env: caller-supplied env, then proxy + npm cache vars
// appended last so callers cannot accidentally override them.
// - Is bounded by Limits — wall-clock timeout, address-space cap.
// - Has captured stdout/stderr (each capped at 4 MiB).
//
// Returns ErrEmptyArgv if argv has zero length. Other returned errors
// indicate the child could not be started; once started, normal exit codes
// are reported via Result.ExitCode regardless of zero/non-zero.
func Run(ctx context.Context, argv []string, env []string, lim Limits) (Result, error) {
	if len(argv) == 0 {
		return Result{}, ErrEmptyArgv
	}

	// ADR-053 D17 sandbox block (spike caveat 3): before spawning, refuse any
	// command that would tamper with a protected git-evidence repository
	// (work/.git). Commits into that repo happen in-process via go-git; an
	// agent using bash to `git commit --amend` / `rm -rf .git` / `git rebase`
	// would forge the Judge's rung-1 evidence. The guard is a no-op until a
	// repo is registered via sandbox.ProtectRepoWorkdir, so it costs one map
	// length check per spawn when the git layer is inactive. This runs on every
	// platform (the authoritative layer where Landlock is unavailable or cannot
	// express writable-parent/read-only-child — see gitguard.go).
	if dec := DefaultGitGuard.InspectExec(argv, lim.WorkspaceDir); !dec.Allowed {
		emitGitDeny(dec, argv, lim.WorkspaceDir)
		return Result{}, fmt.Errorf("%w: %s", ErrGitEvidenceProtected, dec.Reason)
	}

	// Linux Landlock enforces per-OS-thread, but Go's M:N scheduler routes
	// goroutines onto arbitrary worker threads. If we forked the child from
	// whichever worker thread happened to run this goroutine, it would
	// almost certainly be a thread that never had restrict_self called on
	// it, and the child would silently escape the gateway's kernel sandbox.
	// To close that gap we run the entire spawn-and-wait sequence inside a
	// dedicated goroutine that locks itself to a fresh OS thread, re-applies
	// the Landlock domain to that thread, and exits without unlocking — so
	// Go's runtime disposes of the (now-restricted) thread instead of
	// recycling it for unrelated work. On non-enforce modes and non-Linux
	// platforms restrictCurrentThreadIfNeeded is a no-op and the wrapper
	// only adds the overhead of one extra goroutine per spawn.
	type runResult struct {
		res Result
		err error
	}
	ch := make(chan runResult, 1)
	go func() {
		runtime.LockOSThread()
		// Intentionally NO UnlockOSThread — see comment above. The
		// goroutine returns at the end of this function, which causes the
		// runtime to terminate the locked thread.
		// lim.KernelPolicy is the per-turn policy: on Linux this is what the
		// spawning thread's Landlock domain is built from, so the forked child
		// inherits the TURN's confinement rather than the boot-global one.
		// A nil policy falls back to the boot policy (see
		// RestrictCurrentThreadWithPolicy).
		if err := restrictCurrentThreadIfNeeded(lim.KernelPolicy); err != nil {
			// B1.2(d): emit a sandbox_restrict_failed audit entry BEFORE
			// returning the error so operators see the kernel-level
			// degradation in the audit trail, not just in slog. The spawn
			// is aborted unconditionally — we never run an unrestricted
			// child even if audit emission itself failed.
			emitRestrictFailure("hardened_exec.Run", err)
			ch <- runResult{Result{}, fmt.Errorf("hardened_exec: per-thread restrict: %w", err)}
			return
		}
		res, err := runOnCurrentThread(ctx, argv, env, lim)
		ch <- runResult{res, err}
	}()
	r := <-ch
	return r.res, r.err
}

// StartLocked invokes cmd.Start on an OS thread that has the gateway's
// Landlock domain re-applied to it, so the forked child inherits the kernel
// sandbox even when Go's M:N scheduler would otherwise have routed the
// spawning goroutine onto an unrestricted worker thread. The launching
// goroutine then exits without UnlockOSThread, which causes Go's runtime to
// terminate the (permanently restricted) OS thread instead of recycling it
// for unrelated work.
//
// After this returns, the caller can safely cmd.Wait, cmd.Process.Kill,
// cmd.Process.Signal, etc. from any goroutine — those operations do not
// require the launching thread.
//
// IMPORTANT: PR_SET_PDEATHSIG is cleared on cmd before Start, because the
// launching OS thread dies as soon as the goroutine returns. If a caller
// (e.g. ApplyChildHardening) has set Pdeathsig=SIGTERM, the kernel would
// fire that signal at the child the moment Go retires the locked thread.
// StartLocked therefore unconditionally clears Pdeathsig — children launched
// through this helper survive the launching thread's death and are managed
// by their own lifecycle owner (DevServerRegistry, session manager, etc.).
//
// On non-Linux platforms or when the sandbox is disabled,
// restrictCurrentThreadIfNeeded is a no-op and this wrapper costs only one
// goroutine + channel hop per spawn.
func StartLocked(cmd *exec.Cmd) error {
	return StartLockedWithPolicy(cmd, nil)
}

// StartLockedWithPolicy is StartLocked with an explicit per-turn kernel policy.
//
// It is the background-spawn counterpart of Run's lim.KernelPolicy: on Linux
// the launching thread's Landlock domain is built from kernelPolicy so the
// forked child inherits the TURN's confinement instead of the boot-global one.
// A nil policy reproduces StartLocked's original behaviour exactly.
//
// Two entry points rather than one changed signature because StartLocked has
// callers with genuinely no turn to speak of (MCP server startup), and giving
// them a nil to pass would say nothing about why.
func StartLockedWithPolicy(cmd *exec.Cmd, kernelPolicy *SandboxPolicy) error {
	// Record that the correct spawn path (StartLocked) has been used in this
	// process. ApplyToCmd contract enforcement (B1.4-b) uses this marker in
	// debug assertions to confirm callers are not bypassing StartLocked.
	MarkStartLockedCalled()
	clearPdeathsigForBackground(cmd)
	ch := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		// Intentionally NO UnlockOSThread.
		if err := restrictCurrentThreadIfNeeded(kernelPolicy); err != nil {
			// B1.2(d): same audit emission as Run() — every per-thread
			// restrict failure is a loud signal of sandbox degradation,
			// regardless of which spawn entry point fired it.
			emitRestrictFailure("hardened_exec.StartLocked", err)
			ch <- fmt.Errorf("hardened_exec: per-thread restrict: %w", err)
			return
		}
		ch <- cmd.Start()
	}()
	return <-ch
}

// runOnCurrentThread is the original Run body, kept private so Run can wrap
// it in a thread-locked goroutine without duplicating the spawn logic.
func runOnCurrentThread(ctx context.Context, argv []string, env []string, lim Limits) (Result, error) {
	// Set up the wall-clock timeout. We always derive a child context so
	// the caller's ctx can still cancel earlier than TimeoutSeconds.
	runCtx := ctx
	var cancel context.CancelFunc
	if lim.TimeoutSeconds > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(lim.TimeoutSeconds)*time.Second)
		defer cancel()
	}

	// #nosec G204 -- argv is the sandboxed exec/dev-server tool's command-line,
	// authorized upstream by the agent's explicit tool policy (Hard Constraint
	// #6). This function is the hardened enforcement point itself: argv reaches
	// exec.CommandContext directly (no shell, no interpolation) and is confined
	// by kernel Landlock/seccomp (restrictCurrentThreadIfNeeded below) plus the
	// Limits (workspace/timeout/memory) applied in this same function — the
	// security boundary is process confinement, not argv validation/escaping.
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	if lim.WorkspaceDir != "" {
		cmd.Dir = lim.WorkspaceDir
	}
	cmd.Env = mergeEnv(env, lim)

	// Bounded stdout/stderr capture. We use bytes.Buffer with manual length
	// checks rather than io.LimitWriter because we want a clear truncation
	// notice in the captured output rather than a silent cut.
	// testseam.CaptureCap/CaptureWriter return their input unchanged outside
	// the s1seams test build (#1960 S1, seam H44).
	var stdoutBuf, stderrBuf cappedBuffer
	stdoutBuf.cap = testseam.CaptureCap("stdout", outputCap)
	stderrBuf.cap = testseam.CaptureCap("stderr", outputCap)
	cmd.Stdout = testseam.CaptureWriter("stdout", &stdoutBuf)
	cmd.Stderr = testseam.CaptureWriter("stderr", &stderrBuf)
	// Stdin: bind to an empty in-memory reader so os/exec does not open
	// /dev/null on our behalf. Landlock at the gateway level does not grant
	// access to /dev, and an empty reader yields the same EOF semantics as
	// /dev/null without traversing the device tree.
	cmd.Stdin = bytes.NewReader(nil)
	if lim.Programs != nil {
		if err := lim.Programs.AttachTo(cmd); err != nil {
			return Result{}, fmt.Errorf("hardened_exec: attach program variables: %w", err)
		}
	}
	// After the program variables, which add their own git settings: the
	// run's proxy login is not given to a credential helper to keep.
	AddProxyLoginNotStored(cmd, lim)

	// Apply platform-specific hardening (Setpgid+Pdeathsig+prlimit on
	// Linux, rlimit on darwin, Job Object on windows). Failure to apply
	// hardening returns an error before Start so the caller can decide
	// whether to fall back or abort. We do NOT silently spawn an
	// unhardened child.
	if err := applyPlatformHardening(cmd, lim); err != nil {
		return Result{}, fmt.Errorf("hardened_exec: apply hardening: %w", err)
	}

	// HIGH-fix (timeout bypass): exec.CommandContext's default cmd.Cancel
	// kills only the DIRECT child PID, so a `sh -c 'cmd && sleep N'` grandchild
	// that inherited the stdout pipe keeps the pipe's write end open, EOF never
	// arrives, and cmd.Wait blocks until the grandchild exits on its own — the
	// command outlives its timeout by the full grandchild duration. Setpgid was
	// applied above on Unix (applyPlatformHardening); the shared terminator
	// overrides cmd.Cancel to kill the whole process GROUP and sets
	// cmd.WaitDelay as a cross-platform backstop so a stuck pipe can never
	// block Wait indefinitely even if a process escapes its group (e.g. via
	// setsid). The cancel has no effect unless the context is canceled
	// (timeout fired or the caller's ctx was canceled); WaitDelay also bounds
	// a NORMAL end — a command that exits while a program it started keeps
	// the pipes open returns after the delay — which is why the exit mapping
	// below treats a WaitDelay-only error as a normal exit (see waitDelay).
	PrepareCommandForTermination(cmd)

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("hardened_exec: start %s: %w", argv[0], err)
	}

	// Apply post-start hardening (Windows Job Object assignment must run
	// after Start because we need the child's process Handle).
	if hardeningErr := applyPostStartHardening(cmd, lim); hardeningErr != nil {
		// H1-BK: surface kill errors — a loose partially-sandboxed child is a
		// security event that operators must see, not a silently discarded error.
		killErr := cmd.Process.Kill()
		if killErr != nil && !isProcessDoneError(killErr) {
			slog.Error(
				"hardened_exec: post-start hardening failed AND child kill failed; child PID may still be running",
				"pid",
				cmd.Process.Pid,
				"kill_err",
				killErr,
				"hardening_err",
				hardeningErr,
			)
			if _, err := cmd.Process.Wait(); err != nil {
				_ = err
			}
			return Result{}, fmt.Errorf(
				"hardened_exec: post-start hardening: %w; kill also failed: %w",
				hardeningErr,
				killErr,
			)
		}
		if _, err := cmd.Process.Wait(); err != nil {
			_ = err
		}
		return Result{}, fmt.Errorf("hardened_exec: post-start hardening: %w", hardeningErr)
	}

	waitErr := cmd.Wait()
	duration := time.Since(start)

	// Determine timeout vs natural exit. exec.CommandContext kills the
	// child when the context expires; we detect that by inspecting the
	// derived context's error, NOT the original ctx (which may still be
	// live if only the timeout fired).
	timedOut := runCtx.Err() == context.DeadlineExceeded

	// Exit-code mapping (#2509): a command's own end carries its exit code —
	// the ExitError branch below also covers the killed-by-signal result of a
	// stop/timeout — and it wins over exec.ErrWaitDelay, which the WaitDelay
	// backstop can add to the very same Wait when a program the command
	// started keeps the pipes open. ErrWaitDelay WITHOUT an ExitError means
	// the command ended by itself with a successful status while that program
	// still holds the pipes: that is a normal exit (code 0) and the program
	// keeps running — accepted limit, named on PrepareCommandForTermination.
	// It is only mapped to success while the run context is still live; a
	// canceled or expired context keeps today's stopped/timed-out reporting
	// and is never turned into a success.
	exitCode := -1
	if waitErr == nil {
		exitCode = 0
	} else {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exitCode = ee.ExitCode()
		} else if errors.Is(waitErr, exec.ErrWaitDelay) && runCtx.Err() == nil {
			exitCode = 0
		}
	}

	// HIGH-1: surface platform limitations to the caller. Set
	// MemoryLimitUnsupported when the caller asked for a non-zero cap but
	// this platform cannot enforce it (currently darwin only). Tooling
	// that wraps Run uses this flag to include a warning in the result
	// preamble shown to the agent.
	memUnsupported := lim.MemoryLimitBytes > 0 && !memoryLimitSupported

	return Result{
		Stdout:                 stdoutBuf.Bytes(),
		Stderr:                 stderrBuf.Bytes(),
		ExitCode:               exitCode,
		TimedOut:               timedOut,
		Duration:               duration,
		MemoryLimitUnsupported: memUnsupported,
	}, nil
}

// mergeEnv merges the gateway's (scrubbed) environment, the caller's env,
// and platform-injected vars. Order: gateway env, caller env, injected
// proxy/cache vars. POSIX exec(3) gives later entries precedence on
// duplicate keys, so caller env can override gateway env, and injected
// proxy/cache vars override both — this is intentional.
//
// Gateway env is always inherited (with sensitive keys stripped) so children
// have working PATH/HOME/LANG without leaking secrets. Setting cmd.Env to a
// non-nil empty slice in os/exec means "no inheritance"; the previous
// implementation forced operators to plumb PATH through the tool's `env`
// arg, which silently broke commands like `npm run dev` that depend on
// node_modules/.bin being on PATH.
func mergeEnv(env []string, lim Limits) []string {
	gateway := childenv.Filter()
	// CodeQL go/allocation-size-overflow flags the implicit int sum
	// len(gateway)+len(env)+6 as potentially overflowing. Per-process env
	// count is bounded by the kernel (NCARGS = 128 KiB total on Linux), so
	// the sum is always small in practice — but bound it explicitly so the
	// allocation hint is safe even if childenv.Filter() ever misbehaves and
	// hands back something pathological.
	const maxMergedEnvHint = 1 << 16
	capHint := len(gateway) + len(env) + 6
	if capHint < 0 || capHint > maxMergedEnvHint {
		capHint = maxMergedEnvHint
	}
	merged := make([]string, 0, capHint)
	merged = append(merged, gateway...)
	merged = append(merged, env...)

	// Inject proxy variables. Both upper- and lower-case forms are widely
	// honored (npm/node use lowercase, curl uses uppercase, Go's
	// http.Transport uses both via httpproxy.FromEnvironment).
	if lim.EgressProxyAddr != "" {
		proxyURL := "http://" + lim.EgressProxyAddr
		if lim.EgressProxyToken != "" {
			// D-13 fix: userinfo on the proxy URL becomes a Basic
			// Proxy-Authorization header (RFC 7617) that curl, wget, npm,
			// and Go's own http.ProxyFromEnvironment all send automatically
			// — no child-side configuration needed beyond the env var it
			// was already reading. The empty password (":@") keeps git from
			// asking for one, and GIT_HTTP_PROXY_AUTHMETHOD=basic makes git
			// send the header with its first request instead of waiting for
			// a 407 challenge the proxy never sends (#1979).
			proxyURL = "http://" + lim.EgressProxyToken + ":@" + lim.EgressProxyAddr
			merged = append(merged, "GIT_HTTP_PROXY_AUTHMETHOD=basic")
		}
		merged = append(merged,
			"HTTP_PROXY="+proxyURL,
			"HTTPS_PROXY="+proxyURL,
			"http_proxy="+proxyURL,
			"https_proxy="+proxyURL,
			// NO_PROXY for loopback so node's own loopback connections
			// (e.g. dev-server bind probes) don't bounce off the proxy.
			"NO_PROXY=127.0.0.1,localhost,::1",
			"no_proxy=127.0.0.1,localhost,::1",
		)
	}

	// Per-agent npm cache. The boot validator ensures
	// WorkspaceDir is absolute, so the joined path is well-formed.
	if lim.WorkspaceDir != "" {
		// Use forward-slash join — npm normalises path separators on
		// Windows, and using filepath.Join here would import filepath
		// just for one call. Forward slashes work everywhere npm runs.
		merged = append(merged,
			"npm_config_cache="+lim.WorkspaceDir+"/.npm-cache",
		)
	}

	return merged
}

// withProxyLoginNotStored returns env with the proxyLoginNotStoredEnv
// entries appended when lim has a proxy and a token. Callers apply it to the
// finished environment, after every other git setting, so the entry is the
// last one.
func withProxyLoginNotStored(env []string, lim Limits) []string {
	if lim.EgressProxyAddr == "" || lim.EgressProxyToken == "" {
		return env
	}
	count, ok := gitSettingCount(env)
	if !ok {
		return env
	}
	return append(env, proxyLoginNotStoredEnv(count, lim.EgressProxyAddr)...)
}

// AddProxyLoginNotStored appends the proxyLoginNotStoredEnv entries to cmd's
// finished environment when lim has a proxy and a token. It only appends: the
// environment cmd already has stays as it is, and it never starts cmd. A cmd
// with no environment of its own (nil Env, which inherits the gateway's) is
// left alone: appending would replace the whole inherited environment, and
// such a child is not given the proxy login in the first place. Run calls it
// for foreground commands; pkg/tools' background start calls it too, after
// its own program variables.
func AddProxyLoginNotStored(cmd *exec.Cmd, lim Limits) {
	if lim.EgressProxyAddr == "" || lim.EgressProxyToken == "" || cmd.Env == nil {
		return
	}
	count, ok := gitSettingCount(cmd.Env)
	if !ok {
		return
	}
	cmd.Env = append(cmd.Env, proxyLoginNotStoredEnv(count, lim.EgressProxyAddr)...)
}

// gitSettingCount reads the last GIT_CONFIG_COUNT in env, the one the child
// sees (the git settings from the person or Omnipus's own logins). No count
// is 0. Spaces around the value are allowed and an empty count is read as 0,
// as git does. Any other count git cannot read, or a negative one, returns ok
// false: git then refuses to run, so nothing is to be added.
func gitSettingCount(env []string) (count int, ok bool) {
	count, ok = 0, true
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if name != "GIT_CONFIG_COUNT" && (runtime.GOOS != "windows" || !strings.EqualFold(name, "GIT_CONFIG_COUNT")) {
			continue
		}
		value = strings.TrimSpace(value) // git reads the count with spaces around it
		if value == "" {
			count, ok = 0, true // git reads an empty count as no entries
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			count, ok = 0, false
			continue
		}
		count, ok = n, true
	}
	return count, ok
}

// proxyLoginNotStoredEnv returns the git environment settings that give the
// proxy's own address (protocol, host and port, as in the proxy variables)
// an empty credential helper list, so no helper is asked to store or give
// the run's proxy login. count is the number of git settings already in the
// environment (gitSettingCount); they stay as they are, and these entries
// come after them.
func proxyLoginNotStoredEnv(count int, proxyAddr string) []string {
	return []string{
		fmt.Sprintf("GIT_CONFIG_KEY_%d=credential.http://%s.helper", count, proxyAddr),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=", count),
		"GIT_CONFIG_COUNT=" + strconv.Itoa(count+1),
	}
}

// cappedBuffer is a bytes.Buffer wrapper that enforces a hard ceiling on
// bytes written. Once the cap is reached further writes are accepted (so
// the underlying child does not block on a full pipe) but discarded; a
// truncation notice is appended to the captured bytes on Bytes.
type cappedBuffer struct {
	buf       bytes.Buffer
	cap       int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	remaining := c.cap - c.buf.Len()
	if remaining <= 0 {
		c.truncated = true
		// Lie about the byte count — the kernel's pipe-fill semantics
		// require us to report success or the child will see EPIPE.
		return len(p), nil
	}
	if len(p) > remaining {
		c.truncated = true
		c.buf.Write(p[:remaining])
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

// Bytes returns the captured bytes, with a truncation notice appended when
// any data was discarded. The notice is human-readable so it shows up
// in error reports and stderr tails without further processing.
func (c *cappedBuffer) Bytes() []byte {
	if !c.truncated {
		return c.buf.Bytes()
	}
	// Append the notice without mutating the underlying buffer in case
	// the caller calls Bytes multiple times.
	notice := []byte("\n[hardened_exec: output truncated at " + formatBytes(c.cap) + "]\n")
	out := make([]byte, 0, c.buf.Len()+len(notice))
	out = append(out, c.buf.Bytes()...)
	out = append(out, notice...)
	return out
}

// formatBytes returns a short human-readable size string used only for the
// truncation notice. Avoids importing humanize for a single call.
func formatBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", n>>10)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// ApplyChildHardening exposes the platform-specific pre-start hardening
// (Setpgid, Pdeathsig on Linux; Setpgid on darwin; no-op on windows) so
// callers that need a non-blocking spawn (e.g. web_serve dev-mode and bash's
// background-session mode, ADR-036 merge of the former workspace.shell_bg)
// can apply the same primitives without going through Run.
//
// Caller responsibility:
// - Build the *exec.Cmd themselves (cmd.Dir, cmd.Env, etc.).
// - Call ApplyChildHardening BEFORE cmd.Start.
// - Call ApplyChildPostStartHardening AFTER cmd.Start.
//
// This is the same sequence Run performs internally; exposing it lets
// the dev-server tool reuse the platform logic without copy-pasting the
// SysProcAttr setup.
func ApplyChildHardening(cmd *exec.Cmd, lim Limits) error {
	return applyPlatformHardening(cmd, lim)
}

// ApplyChildPostStartHardening exposes the post-Start step (prlimit on
// Linux, Job Object assignment on Windows, no-op on darwin). See
// ApplyChildHardening for the contract.
func ApplyChildPostStartHardening(cmd *exec.Cmd, lim Limits) error {
	return applyPostStartHardening(cmd, lim)
}

// ApplyChildKernelPolicy applies ONLY the per-turn kernel policy to a child
// that is otherwise running unconfined — the God Mode floor's application
// hook (amendment §2 D7): macOS renders it into the child's Seatbelt profile;
// on Linux it is a no-op here, because the floor reaches the child through
// StartLockedWithPolicy's per-thread restriction before the fork; on Windows
// there is no backend and it is a no-op. A nil policy is a no-op.
//
// This deliberately does NOT apply the rest of ApplyChildHardening (process
// groups, Pdeathsig, resource limits): God Mode keeps its documented meaning
// of no hardening, and the floor is the one piece it must still carry.
func ApplyChildKernelPolicy(cmd *exec.Cmd, policy *SandboxPolicy) error {
	if cmd == nil || policy == nil {
		return nil
	}
	return applyKernelPolicyOnly(cmd, policy)
}

// StderrTail returns the last n bytes of stderr (or all of it when shorter).
// Useful for surfacing build failures to the agent without dumping the entire
// log into the LLM context.
func (r Result) StderrTail(n int) string {
	if len(r.Stderr) <= n {
		return string(r.Stderr)
	}
	tail := r.Stderr[len(r.Stderr)-n:]
	// Cut at the first newline so the tail starts at a line boundary —
	// avoids garbled mid-line breaks when surfaced in error messages.
	if idx := bytes.IndexByte(tail, '\n'); idx >= 0 && idx < len(tail)-1 {
		tail = tail[idx+1:]
	}
	return strings.TrimSpace(string(tail))
}
