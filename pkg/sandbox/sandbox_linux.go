//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

// processLandlockApplied is a process-wide latching flag set to true the
// first time ApplyWithMode successfully completes on ANY LinuxBackend
// instance in this process. It exists because Landlock's restrict_self is a
// process-global ratchet: once any instance has called it, any subsequent
// call (even on a fresh LinuxBackend with policyApplied=false) would fail
// with EINVAL from create_ruleset on the already-restricted task.
//
// Tests (gateway_harness_test, rest_*_test) spawn multiple in-process
// gateway instances in sequence; each constructs its own LinuxBackend via
// sandbox.SelectBackend(). Without this process-wide guard, the second boot
// would call Apply on a kernel that has already been locked down and fail
// the whole test run. Production gateways only ever boot once, so this is
// strictly a test-affordance — but the guard is safe in production too
// (Apply's one-shot semantics mean a second boot was always wrong).
var processLandlockApplied atomic.Bool

// Landlock syscall numbers.
const (
	sysLandlockCreateRuleset = 444
	sysLandlockAddRule       = 445
	sysLandlockRestrictSelf  = 446
)

const (
	landlockRulePathBeneath      = 1
	landlockRuleNetPort          = 2 // ABI v4+: bind/connect rules use this rule type
	landlockCreateRulesetVersion = 1 << 0
)

// Landlock ABI v4 network access rights (kernel 6.8+) — declared in
// landlock_abi_rights.go so the per-ABI gating tests can read them on
// every OS without a Linux kernel.

type landlockRulesetAttr struct {
	handledAccessFS  uint64
	handledAccessNet uint64 // ABI v4 only; zero-initialized on older ABIs
}

type landlockPathBeneathAttr struct {
	allowedAccess uint64
	parentFd      int32
	_             [4]byte
}

// landlockNetPortAttr matches the kernel's struct landlock_net_port_attr
// (include/uapi/linux/landlock.h). Both fields are u64 in the ABI: the kernel
// reserved width for `port` even though TCP port numbers fit in 16 bits, so
// the Go side must use uint64 here regardless of NetPortRule.Port being uint16.
type landlockNetPortAttr struct {
	allowedAccess uint64
	port          uint64
}

// LinuxBackend enforces Landlock + seccomp on Linux.
type LinuxBackend struct {
	abiVersion int
	allRights  uint64
	// handledAccessNet is the bitmask of Landlock NET_* access rights that
	// the backend declares to the kernel when creating the ruleset. Set to
	// landlockAccessNetBindTcp|landlockAccessNetConnectTcp on ABI ≥ 4 (where
	// the kernel honors net rules) and zero on older ABIs. Computed once in
	// computeRights and read back in ApplyWithMode.
	handledAccessNet uint64
	// policyApplied is set to true once Apply() succeeds on this backend.
	// It distinguishes "capability available" from "capability enforcing"
	// for the sandbox status endpoint. Landlock Apply is one-shot per
	// process so this flag is latching — it never resets to false.
	policyApplied bool
	// savedPolicy is the SandboxPolicy that ApplyWithMode installed. We
	// retain it so RestrictCurrentThread can rebuild an equivalent ruleset
	// and re-run landlock_restrict_self on whichever OS thread is about to
	// fork a child. Without per-thread re-apply, Go's M:N scheduler can
	// fork from an unrestricted worker thread and the child silently
	// escapes the kernel sandbox.
	savedPolicy SandboxPolicy
	// savedMode is the mode passed to ApplyWithMode; RestrictCurrentThread
	// is a no-op when the saved mode is not ModeEnforce.
	savedMode Mode
}

// Compile-time assertion that LinuxBackend satisfies the capability
// interfaces used by sandbox.DescribeBackend. These checks catch the case
// where a refactor renames or removes ABIVersion()/PolicyApplied() and the
// status endpoint silently misclassifies the backend as non-kernel.
var (
	_ interface{ ABIVersion() int }     = (*LinuxBackend)(nil)
	_ interface{ PolicyApplied() bool } = (*LinuxBackend)(nil)
)

// NewLinuxBackend creates a Linux sandbox backend if Landlock is available.
// Returns (backend, true) if available, (nil, false) if not.
func NewLinuxBackend() (*LinuxBackend, bool) {
	abi := probeLandlockABIPlatform()
	if abi <= 0 {
		return nil, false
	}
	lb := &LinuxBackend{abiVersion: abi}
	lb.computeRights()
	return lb, true
}

// computeRights resolves the FS and net access-rights masks this backend
// declares to the kernel when it builds a ruleset. Every bit is gated by
// the ABI version that introduced it (see landlockRightsForABI for the
// single source of truth), so no bit requested here is one the reported
// ABI lacks.
func (lb *LinuxBackend) computeRights() {
	lb.allRights = landlockRightsForABI(lb.abiVersion)

	// Landlock ABI v4+ adds NET_BIND_TCP and NET_CONNECT_TCP. We declare
	// BOTH as handled (#155 item 4):
	//
	//   - NET_BIND_TCP closes the rogue-port hole — an agent shell can no
	//     longer bind 0.0.0.0:5173 outside the dev-server allow-list.
	//   - NET_CONNECT_TCP closes the raw-TCP-egress hole — a hardened-exec
	//     child can no longer issue socket()+connect() to e.g. 127.0.0.1:1
	//     or any other port outside the gateway's connect allow-list.
	//
	// The earlier rationale for excluding NET_CONNECT_TCP ("gateway needs
	// outbound 443/53/80") is satisfied by populating ConnectPortRules with
	// {53, 80, 443} plus the dev-server port range — the gateway's own
	// outbound LLM/DNS calls remain permitted, but unauthorized ports
	// (databases, SSH, custom backdoors, the redteam test target 127.0.0.1:1)
	// are denied at the kernel layer.
	//
	// On kernels < ABI v4, handledAccessNet stays 0 entirely, preserving
	// legacy unrestricted-network behavior. ConnectPortRules in the policy
	// are computed but unused — a boot-time WARN documents the degradation.
	if lb.abiVersion >= 4 {
		lb.handledAccessNet = landlockAccessNetBindTcp | landlockAccessNetConnectTcp
	}
}

// effectiveHandledAccessNet resolves the net-handling mask for one policy:
// the backend's ABI-derived mask, or zero when the policy declares network
// unhandled (the God Mode floor — amendment §2 D7). Zero means the ruleset
// handles no net access at all, so connect(2)/bind(2) are unrestricted
// instead of deny-all-under-an-empty-allow-list.
func effectiveHandledAccessNet(lb *LinuxBackend, policy SandboxPolicy) uint64 {
	if policy.NetworkUnhandled {
		return 0
	}
	return lb.handledAccessNet
}

func (lb *LinuxBackend) Name() string {
	return fmt.Sprintf("landlock-v%d", lb.abiVersion)
}

func (lb *LinuxBackend) Available() bool { return true }

// ABIVersion returns the detected Landlock ABI version (1-4).
// Returns 0 if Landlock is not available.
func (lb *LinuxBackend) ABIVersion() int {
	return lb.abiVersion
}

// PolicyApplied reports whether Apply() has successfully run on this
// backend. Used by sandbox.DescribeBackend to distinguish capability from
// runtime enforcement in the status endpoint.
func (lb *LinuxBackend) PolicyApplied() bool {
	return lb.policyApplied
}

// Apply applies Landlock restrictions to the current process in enforce mode.
// Idempotent: once PolicyApplied() returns true, further calls are no-ops.
// See ApplyWithMode for the mode-aware variant that supports permissive mode.
func (lb *LinuxBackend) Apply(policy SandboxPolicy) error {
	return lb.ApplyWithMode(policy, ModeEnforce)
}

// rulesetAttrWellFormed probes landlock_create_ruleset(2) with a minimal,
// guaranteed-known mask (EXECUTE, valid since ABI v1) and no net rights. A
// clean fd proves the attr struct's shape is accepted by this kernel; any
// errno means the attr itself is malformed, not that a specific bit is
// unknown. Used to disambiguate an EINVAL from create_ruleset.
func rulesetAttrWellFormed() bool {
	attr := landlockRulesetAttr{handledAccessFS: landlockAccessFSExecute}
	fd, _, errno := unix.Syscall(
		sysLandlockCreateRuleset,
		uintptr(unsafe.Pointer(&attr)), // #nosec G103 -- attr is a stack-allocated struct passed by pointer for this synchronous probe; the kernel copies and does not retain it.
		unsafe.Sizeof(attr),
		0,
	)
	if errno != 0 {
		return false
	}
	// #nosec G115 -- landlock_create_ruleset(2) returned this fd on the success path (errno is checked directly above). A Linux file descriptor is a small non-negative int the kernel allocates below RLIMIT_NOFILE, so the uintptr the syscall ABI hands back never exceeds what int holds. Hoisted to one conversion so the suppression covers exactly this narrowing and nothing else.
	probeFdInt := int(fd)
	// The close error is LOGGED, never acted on, and never swallowed. It
	// cannot change this probe's answer — that was already decided by the
	// create_ruleset errno above — and there is no retry to make: Linux
	// releases the descriptor even when close(2) reports EINTR. But a close
	// failure on an fd the kernel handed us microseconds earlier means the
	// descriptor table is not what this security-critical path assumes, so it
	// stays visible. Same treatment as the two other ruleset-fd close sites
	// in this file (ApplyWithMode, ApplyToCmd's re-add path).
	if closeErr := unix.Close(probeFdInt); closeErr != nil {
		slog.Debug("Landlock: failed to close probe ruleset fd", "error", closeErr)
	}
	return true
}

// createRulesetErrnoIsDegradable reports whether a landlock_create_ruleset(2)
// errno means "the kernel cannot deliver the requested rights mask" (degrade to
// FallbackBackend) rather than "this backend's attr struct is malformed"
// (hard-fail to SandboxBootError). EOPNOTSUPP is unambiguous. EINVAL is not —
// the kernel returns it for both an unknown access-right bit and a rejected
// attr struct — so it degrades only when attrWellFormed confirms the struct is
// accepted. Every other errno (EFAULT, E2BIG, EPERM, ENOSYS, ...) hard-fails.
func createRulesetErrnoIsDegradable(errno unix.Errno, attrWellFormed bool) bool {
	switch errno {
	case unix.EOPNOTSUPP:
		return true
	case unix.EINVAL:
		return attrWellFormed
	default:
		return false
	}
}

// ApplyWithMode applies Landlock restrictions to the current process.
//
// ModeEnforce:
//   - Build ruleset, add path rules, prctl(PR_SET_NO_NEW_PRIVS), landlock_restrict_self.
//   - After this returns, filesystem access outside the ruleset returns EACCES.
//
// ModePermissive:
//   - Build ruleset and add path rules (so errors in rule add are still caught).
//   - prctl(PR_SET_NO_NEW_PRIVS) so seccomp install still works.
//   - SKIP landlock_restrict_self entirely (kernels ≤ 6.11 have no permissive
//     Landlock semantic; restrict_self would enforce the policy in that case).
//   - Emit an INFO log identifying this as the permissive-degraded path.
//   - PolicyApplied() still returns true so the status endpoint correctly
//     reports "policy was computed and logged" — this is the audit-only
//     degradation documented in FR-J-012.
//
// ModeOff is rejected; callers should never invoke Apply when the sandbox is
// disabled. An error is returned instead of silently succeeding to prevent
// drift between caller intent and kernel state.
//
// Idempotent: if PolicyApplied() already returns true, further calls are
// no-ops that return nil. Landlock is a one-way ratchet — re-applying would
// stack rulesets and could only tighten, never widen. We treat that as a
// bug in the caller (e.g. a misconfigured reload handler) and skip.
func (lb *LinuxBackend) ApplyWithMode(policy SandboxPolicy, mode Mode) error {
	if lb.policyApplied {
		slog.Info("sandbox.apply.skipped", "reason", "already_applied",
			"abi_version", lb.abiVersion, "mode", string(mode))
		return nil
	}
	// Process-wide guard: if any other LinuxBackend instance already
	// called Apply in this process, the kernel has Landlock restrictions
	// installed globally. Creating another ruleset here would fail with
	// EINVAL and fool callers into thinking the kernel is broken. Flag
	// this instance as applied and return nil — the effective policy on
	// the process is whatever was installed the first time.
	if processLandlockApplied.Load() {
		lb.policyApplied = true
		slog.Info("sandbox.apply.skipped",
			"reason", "already_applied_in_process",
			"abi_version", lb.abiVersion, "mode", string(mode))
		return nil
	}

	switch mode {
	case ModeEnforce, ModePermissive:
		// Fine — proceed below.
	case ModeOff, "":
		// Defensive: callers should gate on mode before invoking Apply.
		// Returning an error here turns a caller bug into a loud boot
		// failure instead of a silent "sandbox disabled" state.
		return fmt.Errorf("landlock: Apply called with mode=%q; caller must gate on mode", mode)
	default:
		return fmt.Errorf("landlock: unknown mode %q", mode)
	}

	// Create ruleset. handledAccessNet is set on ABI ≥ 4 to enable
	// kernel-level enforcement of NET_BIND_TCP / NET_CONNECT_TCP — see
	// computeRights for the rationale. On older ABIs it stays 0 and the
	// kernel ignores the field. A policy with NetworkUnhandled set (the God
	// Mode floor, amendment §2 D7) declares NO net handling at all: the
	// child's connect(2)/bind(2) stay unrestricted instead of landing in the
	// deny-all-on-empty-allow-list that handledAccessNet with no rules would
	// otherwise be.
	attr := landlockRulesetAttr{
		handledAccessFS:  lb.allRights,
		handledAccessNet: effectiveHandledAccessNet(lb, policy),
	}
	rulesetFd, _, errno := unix.Syscall(
		sysLandlockCreateRuleset,
		uintptr(unsafe.Pointer(&attr)), // #nosec G103 -- landlock_create_ruleset(2): attr is a stack-allocated landlockRulesetAttr passed by pointer only for this synchronous syscall; the kernel copies the fields it needs and does not retain the pointer past the call.
		unsafe.Sizeof(attr),
		0,
	)
	if errno != 0 {
		// Only EINVAL is ambiguous and needs the well-formedness probe.
		attrWellFormed := errno == unix.EINVAL && rulesetAttrWellFormed()
		if createRulesetErrnoIsDegradable(errno, attrWellFormed) {
			// Wraps ErrLandlockRulesetRejected so the boot path identifies this
			// failure class with errors.Is, distinct from a rule-add rejection
			// or a restrict_self failure below.
			return fmt.Errorf("%w: %w", ErrLandlockRulesetRejected, errno)
		}
		// A malformed attr (EINVAL with a failed probe) or any other errno is
		// a bug in this backend's own syscall plumbing on a kernel that would
		// otherwise work. Hard-fail so it surfaces via SandboxBootError rather
		// than degrading silently to app-level enforcement.
		return fmt.Errorf("landlock: create_ruleset failed: %w", errno)
	}
	// #nosec G115 -- landlock_create_ruleset(2) returned this fd on the success path (errno is checked directly above). A Linux file descriptor is a small non-negative int the kernel allocates below RLIMIT_NOFILE, so the uintptr the syscall ABI hands back never exceeds what int holds. Hoisted to one conversion so the suppression covers exactly this narrowing and nothing else.
	rulesetFdInt := int(rulesetFd)
	defer func() {
		if closeErr := unix.Close(rulesetFdInt); closeErr != nil {
			slog.Debug("Landlock: failed to close ruleset fd", "error", closeErr)
		}
	}()

	// forChild=false: this restricts the GATEWAY, which must retain access to
	// its own vault and config. Children get the excluded set in
	// RestrictCurrentThread.
	gatewayRules, err := lb.linuxFilesystemRules(policy, false)
	if err != nil {
		return fmt.Errorf("landlock: building filesystem rules: %w", err)
	}

	var ruleErrors []error
	for _, rule := range gatewayRules {
		rights := lb.accessToLandlockRights(rule.Access)
		if err := addLandlockPathRule(rulesetFdInt, rule.Path, rights, lb.allRights); err != nil {
			// ENOENT for system paths (e.g. /lib64 on ARM64) is expected —
			// the directory simply doesn't exist on that architecture. Log
			// as a warning and skip rather than aborting sandbox setup.
			if errors.Is(err, unix.ENOENT) {
				slog.Warn("Landlock: path does not exist, skipping rule", "path", rule.Path)
				continue
			}
			slog.Warn("Landlock: failed to add path rule", "path", rule.Path, "error", err)
			ruleErrors = append(ruleErrors, fmt.Errorf("path %q: %w", rule.Path, err))
		}
	}
	if len(ruleErrors) > 0 {
		return fmt.Errorf("landlock: failed to add %d path rule(s): %w", len(ruleErrors), errors.Join(ruleErrors...))
	}

	// Network port allow-rules (Landlock ABI v4+). On older kernels the
	// rule-add syscall returns EINVAL because handledAccessNet is zero and
	// LANDLOCK_RULE_NET_PORT is unknown — we treat that as a soft skip so
	// the FS rules still take effect. On capable kernels, every entry in
	// BindPortRules is registered as an allow-rule; any bind to a port not
	// listed will be denied with EACCES.
	if effectiveHandledAccessNet(lb, policy) != 0 {
		for _, rule := range policy.BindPortRules {
			if err := addLandlockNetPortRule(rulesetFdInt, rule.Port, landlockAccessNetBindTcp); err != nil {
				// B1.4-c: On ABI >=4 the kernel explicitly claims NET_BIND_TCP
				// support. EINVAL or ENOENT at this point means our syscall
				// arguments are malformed or the kernel is in an inconsistent
				// state — NOT that the feature is unavailable (that would have
				// been caught during probeLandlockABIPlatform). Soft-skipping
				// here would silently boot with a partial allow-list that does
				// not cover all configured ports, making the bind-port
				// enforcement incomplete in a way operators cannot detect.
				// Promote to a hard error so the boot path surfaces this via
				// the existing SandboxBootError path.
				if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOENT) {
					return fmt.Errorf("landlock: kernel (ABI v%d) rejected net bind rule for port %d: %w"+
						" — kernel claims net rule support but rejected the syscall; this indicates"+
						" a kernel bug or unsupported feature flag on this build",
						lb.abiVersion, rule.Port, err)
				}
				return fmt.Errorf("landlock: add bind rule for port %d: %w", rule.Port, err)
			}
		}
		// #155 (item 4): connect-port enforcement. Each entry becomes
		// an allow-rule for NET_CONNECT_TCP; any connect(2) to a destination
		// port not listed is denied with EACCES. We treat kernel rejection
		// the same as bind rules — hard error so operators see partial
		// allow-list silently shipping is impossible.
		for _, rule := range policy.ConnectPortRules {
			if err := addLandlockNetPortRule(rulesetFdInt, rule.Port, landlockAccessNetConnectTcp); err != nil {
				if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOENT) {
					return fmt.Errorf("landlock: kernel (ABI v%d) rejected net connect rule for port %d: %w"+
						" — kernel claims net rule support but rejected the syscall; this indicates"+
						" a kernel bug or unsupported feature flag on this build",
						lb.abiVersion, rule.Port, err)
				}
				return fmt.Errorf("landlock: add connect rule for port %d: %w", rule.Port, err)
			}
		}
	} else if len(policy.BindPortRules) > 0 || len(policy.ConnectPortRules) > 0 {
		// Defensive: caller passed net rules but the kernel ABI is too
		// low to honor them. Log once and proceed — refusing to apply
		// here would force the operator into a no-sandbox-at-all state
		// just because they configured net rules on an older kernel.
		// #155 (item 4) re-introduced ConnectPortRules; on pre-ABI-v4
		// kernels they are computed but not enforced (documented gap).
		slog.Warn("Landlock: net port rules ignored on this kernel",
			"abi_version", lb.abiVersion,
			"required_abi", 4,
			"bind_rules", len(policy.BindPortRules),
			"connect_rules", len(policy.ConnectPortRules))
	}

	// #1909: PR_SET_NO_NEW_PRIVS and landlock_restrict_self both act on the
	// calling OS thread only, and restrict_self fails with EPERM on a thread
	// without no_new_privs. Pin the goroutine for the whole enforce sequence
	// so both calls hit the same thread no matter how the scheduler moves
	// goroutines. The lock is counted, so a caller that already holds one
	// keeps the restricted thread to itself. A caller that holds none gets
	// that thread back into Go's pool, where it restricts unrelated work, so
	// a long-lived process must call this on a thread it gives up afterwards
	// (the gateway's onDiscardedThread, #2357). Permissive mode is not
	// pinned: it never calls restrict_self.
	if mode == ModeEnforce {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}

	// #1909: once the bind-port list is in force, a listen on 127.0.0.1:0
	// is denied (port 0 is never on the list), so in enforce mode the egress
	// proxy's listener is taken now, while bind is still unrestricted, and
	// parked for NewEgressProxy. No port-0 rule is added: sandboxed code and
	// children keep being denied port 0 and every unlisted port. A failure
	// here is not fatal to the sandbox: NewEgressProxy then makes its own
	// listen and returns that error, which buildEgressProxyOrAbort turns into
	// a boot abort when an egress allow-list is configured.
	if mode == ModeEnforce && effectiveHandledAccessNet(lb, policy)&landlockAccessNetBindTcp != 0 {
		if err := reserveEgressListener(); err != nil {
			slog.Warn("egress_proxy: pre-restriction listener reservation failed; the proxy will listen on its own",
				"error", err)
		}
	}

	// Set no_new_privs unconditionally — seccomp install (which runs after
	// this) requires NNP, and NNP is also a prerequisite for Landlock's
	// restrict_self. This is safe in permissive mode because NNP by itself
	// enforces nothing; it only disables setuid/setgid and seccomp-bypass.
	if _, _, prctlErrno := unix.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0); prctlErrno != 0 {
		releaseReservedEgressListener()
		return fmt.Errorf("landlock: prctl(PR_SET_NO_NEW_PRIVS) failed: %w", prctlErrno)
	}

	if mode == ModePermissive {
		// FR-J-012: current kernels (≤ 6.11) have no native permissive
		// Landlock semantic. Calling restrict_self here would enforce
		// the policy — the opposite of what the operator asked for.
		// We skip it and leave the policy computed-but-unenforced. The
		// seccomp program is separately installed with RET_LOG by the
		// caller, which gives us partial audit-only coverage.
		lb.policyApplied = true
		processLandlockApplied.Store(true)
		slog.Info("sandbox.permissive.downgraded",
			"reason", "kernel_lacks_permissive_landlock",
			"abi_version", lb.abiVersion,
			"rules", len(policy.FilesystemRules),
			"bind_rules", len(policy.BindPortRules),
			"connect_rules", len(policy.ConnectPortRules))
		return nil
	}

	// Enforce mode: restrict_self is the one-way ratchet that actually
	// activates policy enforcement on this thread and all future children.
	_, _, errno = unix.Syscall(sysLandlockRestrictSelf, rulesetFd, 0, 0)
	if errno != 0 {
		releaseReservedEgressListener()
		return fmt.Errorf("landlock: restrict_self failed: %w", errno)
	}

	// Latching flag: once Landlock has been applied to the process it cannot
	// be removed, so this stays true for the rest of the process lifetime.
	// DescribeBackend reads this to distinguish capability from enforcement.
	lb.policyApplied = true
	lb.savedPolicy = policy
	lb.savedMode = mode
	processLandlockApplied.Store(true)
	registerCurrentLinuxBackend(lb)

	slog.Info("Landlock sandbox applied",
		"abi_version", lb.abiVersion,
		"rules", len(policy.FilesystemRules),
		"bind_rules", len(policy.BindPortRules),
		"connect_rules", len(policy.ConnectPortRules),
		"mode", string(mode))
	return nil
}

// accessToLandlockRights maps generic Access flags to Landlock-specific rights.
//
// Read and Execute rights exist from ABI v1 and are constant. Write-class
// rights are derived from lb.allRights (the kernel's known set, gated by ABI)
// so a bit that the running kernel does not know can never reach the
// ruleset attr, and the access mask cannot drift from what computeRights
// declared on create_ruleset. The explicit writeMask filter drops the
// non-write bits (READ_FILE, READ_DIR, EXECUTE) that allRights also
// contains; the same source means REFER is ORed only on ABI v2+ and
// TRUNCATE only on ABI v3+.
//
// AccessMakeSocketRemoveFile maps to exactly MAKE_SOCK | REMOVE_FILE and
// nothing else (office-preview spec §3.6 D3). Both rights exist from ABI v1,
// so, like read and execute, the pair is constant and needs no ABI gate; it
// composes with the other flags by plain OR.
func (lb *LinuxBackend) accessToLandlockRights(access uint64) uint64 {
	const writeMask = landlockFSWriteClassV1 | landlockAccessFSRefer | landlockAccessFSTruncate
	var rights uint64
	if access&AccessRead != 0 {
		rights |= landlockAccessFSReadFile | landlockAccessFSReadDir
	}
	if access&AccessWrite != 0 {
		rights |= lb.allRights & writeMask
	}
	if access&AccessExecute != 0 {
		rights |= landlockAccessFSExecute
	}
	if access&AccessMakeSocketRemoveFile != 0 {
		rights |= landlockAccessFSMakeSock | landlockAccessFSRemoveFile
	}
	return rights
}

// ApplyToCmd is intentionally a no-op for the Linux backend.
//
// # Landlock child-process contract — MUST READ
//
// Landlock is a per-thread security domain. landlock_restrict_self applies only
// to the OS thread that calls it plus threads forked from it. Go's M:N scheduler
// may route any goroutine onto any OS worker thread at any time, so a plain
// cmd.Start() can fork the child from an unrestricted OS thread — the child
// then runs without any Landlock rules. The gateway's own threads carry none.
//
// The correct spawn sequence for sandboxed children on Linux is:
//
//  1. Call backend.ApplyToCmd(cmd, policy) — safe, cooperative env injection on
//     other platforms (FallbackBackend). A no-op here.
//  2. Call sandbox.StartLocked(cmd) — NOT cmd.Start(). StartLocked locks the
//     launching goroutine to a dedicated OS thread, re-applies the saved Landlock
//     policy to that thread (so the child inherits the full domain on fork), and
//     permanently retires the restricted thread when done.
//
// VIOLATION pattern — child escapes sandbox:
//
//	backend.ApplyToCmd(cmd, policy) // no-op on Linux
//	cmd.Start()                     // may use an unrestricted thread -> child escapes
//
// CORRECT pattern — child inherits Landlock domain:
//
//	backend.ApplyToCmd(cmd, policy) // no-op on Linux; FallbackBackend does real work here
//	sandbox.StartLocked(cmd)        // re-applies policy to launching thread before fork
//
// ApplyToCmd exists in the SandboxBackend interface so callers (shell.go,
// hardened_exec.go) share a uniform pre-start hook. The Linux enforcement
// is delivered entirely through StartLocked; this stub preserves interface
// compatibility without introducing a misleading no-op that callers might
// mistake for sufficient sandbox setup.
func (lb *LinuxBackend) ApplyToCmd(_ *exec.Cmd, _ SandboxPolicy) error {
	return nil
}

// MarkStartLockedCalled is a no-op on Linux.
//
// The per-cmd ordering guard (startLockedCalledOnce + the companion atomic
// field) was written-but-never-read dead code: the doc comment promised a
// "debug-build assertion below" that was never implemented. Removed under the
// #155 quick-wins charter; a proper per-cmd assertion via sync.Map is deferred
// — tracked #885 (structural sandbox follow-ups); see
// docs/internal/design/sandbox-redesign-2026-05.md.
//
// The function signature is preserved so callers (hardened_exec.go) do not
// need a conditional: the call is a no-op and the compiler will inline+elide it.
func MarkStartLockedCalled() {}

// isDirMode reports whether a stat mode describes a directory. It masks with
// S_IFMT because the file-type field is 4 bits: testing `mode & S_IFDIR`
// directly also matches S_IFSOCK and S_IFBLK, which share that bit.
func isDirMode(mode uint32) bool {
	return mode&unix.S_IFMT == unix.S_IFDIR
}

func addLandlockPathRule(rulesetFd int, path string, rights, allRights uint64) error {
	return addLandlockPathRuleFrom(&rulePathOpener{}, rulesetFd, path, rights, allRights)
}

// addLandlockPathRuleFrom is addLandlockPathRule with the path opened by
// opener, which decides whether links may be followed on the way. The rule is
// added on the opened handle itself, so what was opened is what is granted.
func addLandlockPathRuleFrom(opener *rulePathOpener, rulesetFd int, path string, rights, allRights uint64) error {
	fd, err := opener.open(path)
	if err != nil {
		return fmt.Errorf("open %q: %w", path, err)
	}
	defer closeRuleFd(fd, path)

	// Many access rights are directory-only. The kernel validates that
	// allowed_access only contains rights valid for the FD type (file vs
	// directory). Strip directory-only rights for regular/character files to
	// avoid EINVAL when whitelisting paths like /dev/null or /etc/hosts.
	//
	// The file-type test MUST mask with S_IFMT. `mode & S_IFDIR` is not a
	// type check: S_IFDIR is 0040000 and the type field is 4 bits wide, so a
	// socket (S_IFSOCK, 0140000) and a block device (S_IFBLK, 0060000) both
	// have that bit set and were misdetected as directories. They then kept
	// the directory-only rights and the kernel rejected the rule with EINVAL,
	// which aborts the whole spawn — one stray unix socket in a granted
	// directory made every command fail under mode=enforce. Measured on a
	// Landlock v7 runner (2026-08-19): a leftover
	// /tmp/dotnet-diagnostic-*-socket broke `echo`.
	//
	// The strip mask is AND-ed with allRights (the kernel-known FS rights
	// computed by landlockRightsForABI from the running ABI) so we never
	// strip a right the running kernel does not know — REFER (ABI v2+) only
	// enters the mask when allRights contains it, keeping the v1 kernel
	// safe (an unsupported bit in the strip is harmless today, but a future
	// ABI drift that put a file-applicable bit in landlockFSDirOnlyV1 would
	// silently strip it on every non-directory FD without this guard).
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err == nil && !isDirMode(stat.Mode) {
		dirOnly := allRights & (landlockFSDirOnlyV1 | landlockAccessFSRefer)
		rights &^= dirOnly
	}

	pathAttr := landlockPathBeneathAttr{
		allowedAccess: rights,
		parentFd:      int32(fd), // #nosec G115 -- fd is a process file descriptor from unix.Open above; fd numbers are bounded by RLIMIT_NOFILE (a few thousand in practice, at most a few million even on a very permissive host), far below int32's ~2.1 billion range.
	}

	_, _, errno := unix.Syscall6(
		sysLandlockAddRule,
		uintptr(rulesetFd), // #nosec G115 -- rulesetFd is a Linux file descriptor: non-negative and bounded by RLIMIT_NOFILE, so the widening the syscall ABI requires can neither overflow nor sign-extend into a bogus address.
		landlockRulePathBeneath,
		uintptr(unsafe.Pointer(&pathAttr)), // #nosec G103 -- landlock_add_rule(2), LANDLOCK_RULE_PATH_BENEATH: pathAttr is a stack-allocated landlockPathBeneathAttr passed by pointer only for this synchronous syscall; not retained by the kernel past the call.
		0, 0, 0,
	)
	if errno != 0 {
		return fmt.Errorf("add_rule for %q: %w", path, errno)
	}
	return nil
}

// addLandlockNetPortRule registers an allow-rule for a single TCP port via
// landlock_add_rule(LANDLOCK_RULE_NET_PORT). rights is the bitmask of net
// access rights (NET_BIND_TCP and/or NET_CONNECT_TCP) that the rule grants.
// The kernel rejects rights not declared in handledAccessNet on the parent
// ruleset, so callers must either pass a superset of handledAccessNet or
// enable handledAccessNet to cover the rights here. Mirrors addLandlockPathRule.
func addLandlockNetPortRule(rulesetFd int, port uint16, rights uint64) error {
	attr := landlockNetPortAttr{
		allowedAccess: rights,
		port:          uint64(port),
	}
	_, _, errno := unix.Syscall6(
		sysLandlockAddRule,
		uintptr(rulesetFd), // #nosec G115 -- rulesetFd is a Linux file descriptor: non-negative and bounded by RLIMIT_NOFILE, so the widening the syscall ABI requires can neither overflow nor sign-extend into a bogus address.
		landlockRuleNetPort,
		uintptr(unsafe.Pointer(&attr)), // #nosec G103 -- landlock_add_rule(2), LANDLOCK_RULE_NET_PORT: attr is a stack-allocated landlockNetPortAttr passed by pointer only for this synchronous syscall; not retained by the kernel past the call.
		0, 0, 0,
	)
	if errno != 0 {
		return fmt.Errorf("add_rule net_port=%d: %w", port, errno)
	}
	return nil
}

func probeLandlockABIPlatform() int {
	version, _, errno := unix.Syscall(
		sysLandlockCreateRuleset,
		0,
		0,
		landlockCreateRulesetVersion,
	)
	if errno != 0 {
		return 0
	}
	return int(version) // #nosec G115 -- version is the ABI number landlock_create_ruleset(2) returns for LANDLOCK_CREATE_RULESET_VERSION (errno checked above): a small positive counter — 6 as of Linux 6.10 — never a pointer or a size.
}

// currentLinuxBackend holds the LinuxBackend that most recently completed
// ApplyWithMode in enforce mode. We need this because Landlock enforces per
// OS thread (`landlock_restrict_self` only restricts the calling thread plus
// its future descendants). Go's M:N scheduler routes goroutines onto
// arbitrary OS worker threads, so any goroutine that forks a child via
// `exec.Cmd.Start` may run on an unrestricted thread and the child silently
// escapes the kernel sandbox. Spawn-time helpers (RestrictCurrentThread,
// RunOnRestrictedThread) read this singleton to rebuild an equivalent ruleset
// on whichever thread is about to fork.
var (
	currentLinuxBackendMu sync.RWMutex
	currentLinuxBackend   *LinuxBackend
)

func registerCurrentLinuxBackend(lb *LinuxBackend) {
	currentLinuxBackendMu.Lock()
	currentLinuxBackend = lb
	currentLinuxBackendMu.Unlock()
}

// CurrentLinuxBackend returns the LinuxBackend that completed Apply in the
// current process, or nil if none did. Callers MUST treat the returned value
// as read-only.
func CurrentLinuxBackend() *LinuxBackend {
	currentLinuxBackendMu.RLock()
	defer currentLinuxBackendMu.RUnlock()
	return currentLinuxBackend
}

// restrictCurrentThreadIfNeeded re-applies a policy to the calling OS thread.
// No-op when the gateway is not in enforce mode. The caller must hold
// runtime.LockOSThread before calling. See the linux implementation's
// RestrictCurrentThread for the contract.
//
// kernelPolicy is the PER-TURN policy for the child about to be forked
// (Limits.KernelPolicy). When nil, the boot policy saved by ApplyWithMode is
// used instead — the documented fallback for spawn paths that have no turn.
// This is Linux's half of the FR-3.5 wiring: macOS carries the per-turn policy
// by rendering it into the child's Seatbelt profile, Linux carries it by
// building the Landlock ruleset for THIS spawn thread out of it.
func restrictCurrentThreadIfNeeded(kernelPolicy *SandboxPolicy) error {
	lb := CurrentLinuxBackend()
	if lb == nil {
		return nil
	}
	return lb.RestrictCurrentThreadWithPolicy(kernelPolicy)
}

// StartLockedConfines reports whether a child started with StartLocked gets
// Landlock rules: true once the boot policy is applied in enforce mode, false
// in permissive mode, with the sandbox off and without Landlock.
func StartLockedConfines() bool {
	return CurrentLinuxBackend().EnforcingChildren()
}

// RestrictCurrentThread applies the SAVED BOOT policy to the calling OS thread.
// Equivalent to RestrictCurrentThreadWithPolicy(nil); retained as the name the
// rest of the codebase and its documentation already use for the boot case.
func (lb *LinuxBackend) RestrictCurrentThread() error {
	return lb.RestrictCurrentThreadWithPolicy(nil)
}

// RestrictCurrentThreadWithPolicy applies policy to the calling OS thread. The
// caller MUST runtime.LockOSThread() before invoking this and MUST NOT
// runtime.UnlockOSThread afterwards — the OS thread is permanently restricted
// and Go must dispose of it (by exiting the goroutine that owns the lock)
// rather than recycling it for unrelated work.
//
// policy is the per-turn kernel policy for the child about to be forked. A nil
// policy means "no per-turn policy supplied" and falls back to the boot policy
// saved by ApplyWithMode, which is what every caller did unconditionally before
// per-turn confinement was wired up.
//
// The fallback is deliberately not an error: not every spawn belongs to an
// agent turn. It is, however, the WIDER of the two policies — the boot policy
// grants $OMNIPUS_HOME as one tree, so a child under it can reach every agent's
// home and every workspace record. Supplying a per-turn policy is what narrows
// that to the turn's own tree, which is why the tool-layer spawn sites always
// do.
//
// Returns nil (no-op) if the saved mode was anything other than ModeEnforce.
// Returns an error if the kernel rejects the ruleset; callers must abort the
// spawn rather than fall through to an unrestricted exec.
func (lb *LinuxBackend) RestrictCurrentThreadWithPolicy(policy *SandboxPolicy) error {
	if lb == nil || lb.savedMode != ModeEnforce {
		return nil
	}

	// Resolve which policy this thread's ruleset is built from, ONCE, so every
	// step below reads the same value. Mixing per-turn filesystem rules with
	// boot port rules (or vice versa) would produce a domain that matches
	// neither policy and belongs to no reviewable decision.
	effective := lb.savedPolicy
	if policy != nil {
		effective = *policy
	}

	// 1. PR_SET_NO_NEW_PRIVS is per-thread on Linux; new Go worker threads
	//    inherit it from their creator's state at clone() time, but Go may
	//    have created OS threads BEFORE the boot Apply ran. Re-set it here
	//    so the ruleset attach in step 4 is accepted on the calling thread.
	if _, _, errno := unix.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0); errno != 0 {
		return fmt.Errorf("landlock: prctl(PR_SET_NO_NEW_PRIVS) failed: %w", errno)
	}

	// 2. Build a fresh ruleset matching the saved policy.
	attr := landlockRulesetAttr{
		handledAccessFS:  lb.allRights,
		handledAccessNet: effectiveHandledAccessNet(lb, effective),
	}
	rulesetFd, _, errno := unix.Syscall(
		sysLandlockCreateRuleset,
		uintptr(unsafe.Pointer(&attr)), // #nosec G103 -- landlock_create_ruleset(2): attr is a stack-allocated landlockRulesetAttr passed by pointer only for this synchronous syscall; the kernel copies the fields it needs and does not retain the pointer past the call.
		unsafe.Sizeof(attr),
		0,
	)
	if errno != 0 {
		return fmt.Errorf("landlock: create_ruleset failed: %w", errno)
	}
	// #nosec G115 -- landlock_create_ruleset(2) returned this fd on the success path (errno is checked directly above). A Linux file descriptor is a small non-negative int the kernel allocates below RLIMIT_NOFILE, so the uintptr the syscall ABI hands back never exceeds what int holds. Hoisted to one conversion so the suppression covers exactly this narrowing and nothing else.
	rulesetFdInt := int(rulesetFd)
	defer func() {
		if closeErr := unix.Close(rulesetFdInt); closeErr != nil {
			slog.Debug("Landlock: failed to close ruleset fd", "error", closeErr)
		}
	}()

	// 3. Re-add the saved filesystem and net port rules. We tolerate ENOENT
	//    (path missing on this arch) and EINVAL/ENOENT for net rules on
	//    older ABIs, matching ApplyWithMode's behavior.
	// ADR-062 §4.2 / spec FR-4.5: exclude the secret set from what the CHILD
	// can reach. Landlock has no deny primitive, so "exclude" means "grant the
	// siblings and never the secret" — ExpandRulesExcluding does that walk.
	//
	// It happens HERE, per spawn, rather than once at boot for two reasons.
	//
	// First, correctness of the gateway itself: this function restricts only the
	// thread that is about to fork, so a narrower rule set applied here confines
	// the child WITHOUT touching the gateway's own access. The gateway must keep
	// reading master.key and writing config.json; on macOS that separation is
	// free, because sandbox-exec confines only children, but on Linux the
	// gateway restricts itself and this thread seam is the only place the two
	// can legitimately diverge.
	//
	// Second, freshness: the ruleset is rebuilt on every spawn anyway (see the
	// step 2 comment above), so enumerating here costs a handful of directory
	// listings per process start and removes staleness entirely. A directory an
	// agent creates after boot is reachable by the next child it spawns.
	//
	// An enumeration failure aborts the spawn. RestrictCurrentThread's contract
	// already requires callers to abort rather than fall through to an
	// unrestricted exec, so the error is honoured; granting the parent instead
	// would leave the key readable with nothing in the logs to say so.
	childRules, err := lb.linuxFilesystemRules(effective, true)
	if err != nil {
		return fmt.Errorf("landlock: per-spawn secret-set exclusion failed: %w", err)
	}
	opener, err := newRulePathOpener(effective)
	if err != nil {
		return fmt.Errorf("landlock: %w", err)
	}
	defer opener.close()
	for _, rule := range childRules {
		rights := lb.accessToLandlockRights(rule.Access)
		if err := addLandlockPathRuleFrom(opener, rulesetFdInt, rule.Path, rights, lb.allRights); err != nil {
			if opener.skipped(rule.Path, err) {
				continue
			}
			return fmt.Errorf("landlock: re-add path %q: %w", rule.Path, err)
		}
	}
	if effectiveHandledAccessNet(lb, effective) != 0 {
		for _, rule := range effective.BindPortRules {
			if err := addLandlockNetPortRule(rulesetFdInt, rule.Port, landlockAccessNetBindTcp); err != nil {
				// B1.4-c: same hard-error contract as in ApplyWithMode. On ABI >=4
				// the kernel explicitly supports net rules; EINVAL/ENOENT here is a
				// real error that must not be silently swallowed during per-thread
				// re-application. A child spawned from this thread without the full
				// port allow-list would have wider network access than intended.
				if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOENT) {
					return fmt.Errorf("landlock: kernel (ABI v%d) rejected net bind rule for port %d"+
						" during per-thread re-apply: %w", lb.abiVersion, rule.Port, err)
				}
				return fmt.Errorf("landlock: re-add bind port %d: %w", rule.Port, err)
			}
		}
		// #155 (item 4): re-add connect-port rules so children forked
		// from this thread inherit the outbound allow-list. Skipping these
		// would silently drop connect enforcement on hardened-exec spawns
		// even though the gateway thread itself was correctly restricted —
		// the same drift the bind-rule re-add path guards against.
		for _, rule := range effective.ConnectPortRules {
			if err := addLandlockNetPortRule(rulesetFdInt, rule.Port, landlockAccessNetConnectTcp); err != nil {
				if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOENT) {
					return fmt.Errorf("landlock: kernel (ABI v%d) rejected net connect rule for port %d"+
						" during per-thread re-apply: %w", lb.abiVersion, rule.Port, err)
				}
				return fmt.Errorf("landlock: re-add connect port %d: %w", rule.Port, err)
			}
		}
	}

	// 4. restrict_self installs the Landlock domain on the calling thread.
	//    Children forked from this thread will inherit the domain; sibling
	//    threads in the same process are unaffected.
	if _, _, errno := unix.Syscall(sysLandlockRestrictSelf, rulesetFd, 0, 0); errno != 0 {
		return fmt.Errorf("landlock: restrict_self failed: %w", errno)
	}
	return nil
}

func selectBackendPlatform() (SandboxBackend, string) {
	lb, ok := NewLinuxBackend()
	if ok {
		name := lb.Name()
		slog.Info("Landlock sandbox available", "backend", name, "abi_version", lb.abiVersion)
		return lb, name
	}

	var kernelVersion string
	var uname unix.Utsname
	if err := unix.Uname(&uname); err == nil {
		kernelVersion = unix.ByteSliceToString(uname.Release[:])
	}
	slog.Warn("Landlock not available. Using application-level enforcement.",
		"backend", "fallback", "kernel_version", kernelVersion)
	fb := NewFallbackBackend()
	return fb, fb.Name()
}

// linuxFilesystemRules turns a SandboxPolicy into the path rules to install on
// Landlock, resolving the ADR-062 filesystem model into grants.
//
// # Why the open model needs a rule at all
//
// Seatbelt can say "(allow file-read*)" and be done. Landlock cannot: it is
// grant-only and has no unfiltered allow, so "reads are open" has to be
// expressed as a grant on "/" — the one tree that contains everything. The two
// backends are rendering the same intent, not disagreeing about it.
//
// # Why forChild exists, and why it is not symmetric
//
// The GATEWAY needs to read master.key to unlock the vault and write
// config.json when an operator changes a setting; a CHILD must be able to do
// neither. On macOS that separation is free, because sandbox-exec confines only
// children and the gateway is never in the profile at all. On Linux the gateway
// restricts ITSELF, so boot (forChild=false) installs the rules unexcluded and
// the per-spawn re-restriction (forChild=true) installs the narrowed set.
// Applying the exclusion at boot would lock the gateway out of its own vault —
// a failure that looks like a corrupt install rather than a policy mistake.
func (lb *LinuxBackend) linuxFilesystemRules(policy SandboxPolicy, forChild bool) ([]PathRule, error) {
	rules := policy.FilesystemRules
	if policy.ReadsOpen || policy.ExecOpen {
		var access uint64
		if policy.ReadsOpen {
			access |= AccessRead
		}
		if policy.ExecOpen {
			access |= AccessExecute
		}
		// Prepended, never appended: Landlock takes the union of rights per
		// path, so order carries no meaning here, but keeping the broad grant
		// first makes the rule list read the way the policy does.
		rules = append([]PathRule{{Path: "/", Access: access}}, rules...)
	}
	if !forChild {
		return rules, nil
	}
	return ExpandRulesExcluding(rules, policy.DeniedPaths, policy.DeniedNodes, policy.DeniedPathPrefixes, policy.AllowedBranches)
}
