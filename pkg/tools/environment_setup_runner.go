// environment_setup_runner.go — the real-subprocess session machinery for the
// generic environment_setup tool (founder decision GENERIC INSTALL OPTION A,
// 2026-09-18). See environment_setup.go's header for the authority model and
// the ES-FR-01..04 references.
//
// REUSE CONTRACT: no second jobs engine. The install is a real child process
// tracked as a ProcessSession in the shared global SessionManager, so every
// existing termination path (explicit kill, timeout guard, RequestCancel
// cascade, shutdown reaper) reaches it with no new machinery, exactly like a
// bash background session.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// SetDocumentWriters installs the source of every agent write authority the
// per-start writer exclusion of the packaged document runtime checks against,
// before buildSetupLimits and setupEnv (P8 design §7.1 d; SEC-P8-5). It is
// read at every start. A nil source refuses the packaged runtime.
func (t *EnvironmentSetupTool) SetDocumentWriters(w func() []component.WriteRoot) {
	t.documentWriters = w
}

// SetDocumentRuntime makes the packaged document Python (when selected)
// reachable from the setup child — first on PATH and read+execute in its
// kernel policy — mirroring ExecTool.SetDocumentRuntime (P8 design §7.1
// addendum f). The layout is copied.
func (t *EnvironmentSetupTool) SetDocumentRuntime(layout documentruntime.Layout) {
	layoutCopy := layout
	t.documentRuntime = &layoutCopy
}

// setupDocumentView is one start's packaged-runtime decision: the identity
// the child may use (zero when none is wired or the writer check refused it)
// and the refusal notice the results carry.
type setupDocumentView struct {
	packaged documentruntime.PackagedRuntime
	notice   string
}

// setupDocumentView runs the per-start writer exclusion (P8 §3.3): the wired
// write-authority source plus this start's own write roots (its prefix and
// writable roots). On any overlap the start runs without the packaged runtime
// and says why; the wired identity is never changed.
func (t *EnvironmentSetupTool) setupDocumentView(area EnvironmentSetupTarget) setupDocumentView {
	if t.documentRuntime == nil {
		return setupDocumentView{}
	}
	if t.documentRuntime.Packaged.IsZero() {
		// Rejected at start (P8 §3.2): the reason, or nothing when missing.
		return setupDocumentView{notice: documentRefusalNotice(t.documentRuntime.PackagedRefusal)}
	}
	roots := packagedWriterSource(t.documentWriters)
	roots = append(roots, component.WriteRoot{Path: area.Prefix(), Grant: "this installation's own folder " + area.Prefix()})
	for _, root := range area.WritableRoots() {
		if root != "" {
			roots = append(roots, component.WriteRoot{Path: root, Grant: "this installation's writable folder " + root})
		}
	}
	if problem := preview.DocumentRuntimeUsable(t.documentRuntime.Packaged, roots); problem != nil {
		return setupDocumentView{notice: documentRefusalNotice(preview.DocumentRuntimeRefusalText(problem))}
	}
	return setupDocumentView{packaged: t.documentRuntime.Packaged}
}

// startPlan is everything the session machinery needs to start one install.
// area ownership transfers to the completion goroutine on a successful start:
// it terminates the target exactly once (Commit on exit 0 for shared scope,
// Abort otherwise; workspace-scope Abort is a storage-side no-op).
type startPlan struct {
	command        string
	purpose        string
	scope          string
	target         environmentSetupTarget
	area           EnvironmentSetupTarget
	cwd            string
	timeoutSeconds int32
	lim            sandbox.Limits
	env            []string
	// programs is the connected-programs set Attach adds (FR-011).
	programs       programs.ResolvedPrograms
	ownerSessionID string
	agentID        string
	cb             AsyncCallback
	// documentNotice is the packaged document runtime's refusal for this
	// start (empty when usable or not wired); the completion carries it.
	documentNotice string
}

// buildSetupLimits authors the setup child's sandbox posture with the same
// machinery bash uses: sandbox.ResolveLimits (timeout/memory/egress), then a
// per-turn kernel policy derived from an FSPolicy whose WorkDir is the
// authorized target work root. This makes that root's source files part of
// the own-tree read view; write is stripped again below except for the exact
// selected installation roots.
//
// #1284 amendment §2 D3 (fix round 1): the child's allowances — the
// already-published shared runtime generations (read+execute) and its own
// selected installation prefix/cache/tmp (write) — ride INTO the denial as
// TurnPolicyInput.AllowRoots, in God Mode (the floor) exactly as in normal
// mode, never appended to a policy whose denial had already shipped. They are
// marked as internal runtime input, so one pointing at protected inventory is
// dropped by the enumeration rather than honoured.
func (t *EnvironmentSetupTool) buildSetupLimits(ctx context.Context, area EnvironmentSetupTarget, targetRoot string, runtimeEnv environmentsetup.RuntimeEnv, timeoutSeconds int32) (sandbox.Limits, error) {
	return t.buildSetupLimitsWith(ctx, area, targetRoot, runtimeEnv, timeoutSeconds, t.setupDocumentView(area))
}

// buildSetupLimitsWith is buildSetupLimits for an already-made per-start
// document decision (startRun makes it once for the policy and the PATH).
//
// P8 Decision 2: outside God Mode the child's connect rules also carry the
// egress proxy's listener port (parity with bash, #1044); a proxy whose
// address cannot be parsed fails the start closed. P8 §3.3: a usable
// packaged document runtime is read+execute, never write.
func (t *EnvironmentSetupTool) buildSetupLimitsWith(ctx context.Context, area EnvironmentSetupTarget, targetRoot string, runtimeEnv environmentsetup.RuntimeEnv, timeoutSeconds int32, doc setupDocumentView) (sandbox.Limits, error) {
	prefix := area.Prefix()
	setupAllowRoots := setupAllowRoots(area, runtimeEnv)
	if !doc.packaged.IsZero() {
		setupAllowRoots = append(setupAllowRoots, fspolicy.AllowRoot{Path: filepath.Clean(doc.packaged.Root), Writable: false})
	}
	// God Mode keeps the whole target work folder open to the installer
	// (`pip install -r <work>/requirements.txt`). The prefix lies beside the
	// work folder, so the floor is rooted at the work folder and the prefix
	// arrives as a writable allowance. A shared install has no target work
	// folder and stays rooted at its prefix.
	limitsRoot := prefix
	if t.godMode && area.Scope() == environmentSetupScopeWorkspace {
		limitsRoot = targetRoot
	}
	lim, err := sandbox.ResolveLimits(t.godMode, limitsRoot, t.proxy, timeoutSeconds, setupAllowRoots...)
	if err != nil {
		return sandbox.Limits{}, err
	}
	lim.WorkspaceDir = prefix

	if t.godMode {
		addNoLinkRoots(ctx, lim.KernelPolicy, targetRoot, programsNoLinkRoot(prefix))
		return lim, nil
	}
	proxyPort, err := egressProxyListenerPort(t.proxy)
	if err != nil {
		return sandbox.Limits{}, fmt.Errorf("setup egress proxy: %w", err)
	}

	authored, err := fspolicy.EffectiveFSPolicyWithReadConfined(
		ctx, "", targetRoot, true, t.home, ToolAgentID(ctx), ToolWorkspaceID(ctx), false)
	if err != nil {
		return sandbox.Limits{}, fmt.Errorf("resolve setup filesystem policy: %w", err)
	}
	authored.AllowedRoots = writableRootsOutsidePrefix(area)

	// The setup child derives from a MODIFIED boot input: the operator's
	// ordinary allowed_paths are not part of a setup child's posture, and its
	// runtime/prefix allowances must be in the input BEFORE the denial, so
	// this site derives via DeriveKernelPolicy itself rather than through
	// KernelPolicyForTurn's as-registered base.
	policy := func() *sandbox.SandboxPolicy {
		base, ok := sandbox.RegisteredTurnPolicyBase()
		if !ok {
			return nil // documented no-per-turn fallback: the boot profile governs
		}
		in := base
		in.AllowedPaths = nil // setup keeps only its selected writes (stripped again below)
		in.AllowRoots = setupAllowRoots
		in.EgressProxyPort = proxyPort
		derived := sandbox.DeriveKernelPolicy(authored, in)
		return &derived
	}()
	// nil is legal: no boot-registered base means the boot profile governs,
	// the same documented fallback bash has.
	if policy != nil {
		// A setup child must not inherit ANY ordinary write grant from the
		// agent turn, including operator allowed_paths or mounted roots. Setup
		// re-adds only its selected prefix/cache/tmp below. /dev/null remains a
		// writable device so normal shell redirection continues to work.
		for i := range policy.FilesystemRules {
			if filepath.Clean(policy.FilesystemRules[i].Path) != "/dev/null" {
				policy.FilesystemRules[i].Access &^= sandbox.AccessWrite
			}
		}
		// The selected target may itself be a new shared generation below the
		// store. Re-add only its exact installation roots after the defensive
		// ancestor strip; no sibling generation regains write access.
		policy.FilesystemRules = append(policy.FilesystemRules,
			sandbox.PathRule{Path: filepath.Clean(area.Prefix()), Access: sandbox.AccessRead | sandbox.AccessWrite},
		)
		for _, root := range writableRootsOutsidePrefix(area) {
			policy.FilesystemRules = append(policy.FilesystemRules,
				sandbox.PathRule{Path: filepath.Clean(root), Access: sandbox.AccessRead | sandbox.AccessWrite})
		}
		policy.FilesystemRules = append(policy.FilesystemRules,
			sandbox.PathRule{Path: filepath.Clean(targetRoot), Access: sandbox.AccessRead | sandbox.AccessExecute},
		)
		for _, root := range runtimeEnv.ReadExec {
			policy.FilesystemRules = append(policy.FilesystemRules,
				sandbox.PathRule{Path: filepath.Clean(root), Access: sandbox.AccessRead | sandbox.AccessExecute})
		}
		// The SAME access classes as branch grants, so the Linux home-rule
		// explosion grants the target root read+execute and the selected
		// roots read+write instead of the parent rule's broad access — the
		// rule strip above cannot reach grants the explosion derives from
		// the home branch itself.
		branchRules := []sandbox.PathRule{
			{Path: filepath.Clean(targetRoot), Access: sandbox.AccessRead | sandbox.AccessExecute},
			{Path: filepath.Clean(area.Prefix()), Access: sandbox.AccessRead | sandbox.AccessWrite},
		}
		for _, root := range writableRootsOutsidePrefix(area) {
			branchRules = append(branchRules, sandbox.PathRule{Path: filepath.Clean(root), Access: sandbox.AccessRead | sandbox.AccessWrite})
		}
		for _, root := range runtimeEnv.ReadExec {
			branchRules = append(branchRules, sandbox.PathRule{Path: filepath.Clean(root), Access: sandbox.AccessRead | sandbox.AccessExecute})
		}
		policy.AllowedBranches = append(policy.AllowedBranches, branchRules...)
		if !doc.packaged.IsZero() {
			*policy = withReadOnlyPackagedRoot(*policy, doc.packaged.Root)
		}
	}
	addNoLinkRoots(ctx, policy, targetRoot, programsNoLinkRoot(prefix))
	lim.KernelPolicy = policy
	return lim, nil
}

// setupAllowRoots lists the setup child's §2 A5/A6 allowances: the published
// shared runtime generations (read+execute) and its own selected
// installation prefix/cache/tmp (write), for the input side of the denial.
func setupAllowRoots(area EnvironmentSetupTarget, runtimeEnv environmentsetup.RuntimeEnv) []fspolicy.AllowRoot {
	roots := make([]fspolicy.AllowRoot, 0, len(runtimeEnv.ReadExec)+3)
	for _, root := range runtimeEnv.ReadExec {
		if strings.TrimSpace(root) == "" {
			continue
		}
		roots = append(roots, fspolicy.AllowRoot{Path: filepath.Clean(root), Writable: false})
	}
	prefix := filepath.Clean(area.Prefix())
	roots = append(roots, fspolicy.AllowRoot{Path: prefix, Writable: true})
	for _, root := range []string{area.Cache(), area.Tmp()} {
		// The writable prefix already covers its cache/tmp subtrees. Adding
		// them as separate branches makes the prefix a denied ancestor node
		// on Landlock, preventing the installer from creating direct files.
		// Keep only external selections: the union of authorized paths does
		// not widen, and inventory/ancestor protections remain unchanged.
		if root != "" && !pathWithin(prefix, root) {
			roots = append(roots, fspolicy.AllowRoot{Path: filepath.Clean(root), Writable: true})
		}
	}
	return roots
}

// writableRootsOutsidePrefix returns the target's writable roots that are not
// lexically inside the prefix. Those become FSPolicy.AllowedRoots (additional
// write grants); in-prefix ones are already covered by WorkDir.
func writableRootsOutsidePrefix(area EnvironmentSetupTarget) []string {
	prefix := area.Prefix()
	var out []string
	for _, root := range area.WritableRoots() {
		if root == "" || pathWithin(prefix, root) {
			continue
		}
		out = append(out, root)
	}
	return out
}

// pathWithin reports whether path is dir itself or inside dir (lexically).
func pathWithin(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// setupEnv builds the setup child's environment. Non-god-mode base is the
// same scrubbed gateway env bash background children get, plus the egress
// proxy injection when the limits carry one; god mode uses the scrubbed host
// environ. On top of either, the documented generic variables and write-
// bounding redirections point INSIDE the granted area:
//
//	OMNIPUS_ENV_PREFIX / _CACHE / _TMP — the documented generic variables
//	  (storage package owns the canonical constants; literals kept in
//	  lockstep until the direct import replaces them);
//	TMPDIR, npm_config_cache, PIP_CACHE_DIR — conventional cache/temp
//	  redirections. These are boundary configuration, NOT dependency
//	  knowledge: no package name, version or recipe is encoded, and a script
//	  that ignores them fails visibly if it writes outside the grant
//	  (ES-FR-03: do not disable the sandbox to make an install succeed).
func (t *EnvironmentSetupTool) setupEnv(lim sandbox.Limits, area EnvironmentSetupTarget, runtimeEnv environmentsetup.RuntimeEnv) []string {
	return t.setupEnvWith(lim, area, runtimeEnv, t.setupDocumentView(area))
}

// setupEnvWith is setupEnv for an already-made per-start document decision:
// a usable packaged document runtime's bin folder leads PATH (P8 §3.4).
func (t *EnvironmentSetupTool) setupEnvWith(lim sandbox.Limits, area EnvironmentSetupTarget, runtimeEnv environmentsetup.RuntimeEnv, doc setupDocumentView) []string {
	var env []string
	if t.godMode {
		env = scrubbedEnv(os.Environ())
	} else {
		env = sandbox.ScrubGatewayEnv()
	}
	if !t.godMode && lim.EgressProxyAddr != "" {
		proxyURL := "http://" + lim.EgressProxyAddr
		env = append(env,
			"HTTP_PROXY="+proxyURL,
			"HTTPS_PROXY="+proxyURL,
			"http_proxy="+proxyURL,
			"https_proxy="+proxyURL,
			"NO_PROXY=127.0.0.1,localhost,::1",
			"no_proxy=127.0.0.1,localhost,::1",
		)
	}
	prefix, cache, tmp := area.Prefix(), area.Cache(), area.Tmp()
	env = append(env,
		environmentSetupEnvVarPrefix+"="+prefix,
		environmentSetupEnvVarCache+"="+cache,
		environmentSetupEnvVarTmp+"="+tmp,
		"TMPDIR="+tmp,
		"npm_config_cache="+cache,
		"PIP_CACHE_DIR="+cache,
	)
	// Reuse contract: a later approved script must discover a helper an
	// earlier one installed — the prefix's conventional executable dirs join
	// PATH ahead of the scrubbed base. Same per-OS bin-dir names storage uses
	// ("bin" always; "Scripts" also on Windows) and the PATH separator rule,
	// kept in lockstep like the env-var literals above.
	binDirs := make([]string, 0, 3+len(runtimeEnv.BinDirs))
	if !doc.packaged.IsZero() {
		binDirs = append(binDirs, doc.packaged.Bin)
	}
	if runtime.GOOS == "windows" {
		binDirs = append(binDirs, filepath.Join(prefix, "Scripts"))
	}
	binDirs = append(binDirs, filepath.Join(prefix, "bin"))
	// Existing runtime directories follow the selected destination. This lets
	// a new shared generation use helpers from prior published generations,
	// and lets a workspace install use its earlier environment, without any
	// package-specific knowledge.
	binDirs = append(binDirs, runtimeEnv.BinDirs...)
	existingPath := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			existingPath = strings.TrimPrefix(kv, "PATH=")
		}
	}
	// Replace, never append: a second PATH entry leaves every reader of env
	// (envValue, the program attachment, a person reading the audit) with the
	// stale first value while exec silently takes the last one.
	return setEnvValue(env, "PATH", strings.Join(binDirs, string(os.PathListSeparator))+
		string(os.PathListSeparator)+existingPath)
}

// startSession starts the real install subprocess as a background session,
// mirroring runBackground (shell_bg.go) step for step with the setup boundary
// in place of bash's workspace boundary and a publication step in the
// completion goroutine. plan.area ownership transfers to the completion
// goroutine.
func (t *EnvironmentSetupTool) startSession(ctx context.Context, plan startPlan) *ToolResult {
	command := plan.command
	started := time.Now()
	session := &ProcessSession{
		ID:             generateSessionID(),
		Command:        command,
		Background:     true,
		StartTime:      started.Unix(),
		Status:         StatusRunning,
		OwnerSessionID: plan.ownerSessionID,
	}

	argv := buildShellArgv(command)
	cmd := exec.Command(argv[0], argv[1:]...) // gosec rationale (out of gosec scope): the command is agent-supplied by design, approved via the environment_setup Ask policy, and confined by the setup kernel policy.
	if plan.cwd != "" {
		cmd.Dir = plan.cwd
	}

	// Setpgid baseline so the process-group kill reaches grandchildren —
	// cancellation terminates the child process group (ES-FR-03).
	prepareCommandForTermination(cmd)

	// The environment is fully composed in setupEnv for both modes (god mode
	// uses the scrubbed host environ and skips hardening, mirroring bash).
	cmd.Env = plan.env
	if !t.godMode {
		if err := sandbox.ApplyChildHardening(cmd, plan.lim); err != nil {
			return setupStartAbortResult(plan.area, fmt.Sprintf("sandbox hardening failed: %v", err))
		}
	}

	// ONE in-process pipe feeds appendOutput for both streams: the session
	// output is a single merged buffer, and giving os/exec the same writer for
	// Stdout and Stderr makes the child share one descriptor, so its bytes
	// arrive in exactly the order it wrote them. programs.Attach (I-1) then
	// wraps that one writer in one masking writer (its same-stream rule), so
	// program tokens are masked before any byte reaches the session buffer.
	// Two pipes with a masking writer each could interleave the other stream
	// into a line the masking writer was still holding (≤ 7 bytes), garbling
	// the output a person reads. Closed once cmd.Wait has drained.
	outputReader, outputWriter := io.Pipe()
	cmd.Stdout, cmd.Stderr = outputWriter, outputWriter
	closePipes := func() {
		_ = outputWriter.Close() // io.PipeWriter.Close always returns nil
	}
	if err := programs.Attach(cmd, plan.programs); err != nil {
		closePipes()
		return setupStartAbortResult(plan.area, fmt.Sprintf("failed to start command: %v", err))
	}

	var startErr error
	if t.godMode {
		// God Mode FLOOR (amendment §2 D7): the setup child applies the same
		// floor bash's foreground and background paths do — ResolveLimits
		// returned it in plan.lim.KernelPolicy; macOS renders it into the
		// child's Seatbelt profile, Linux applies it to the spawning thread
		// before the fork. A nil policy (sandbox off, degraded backend,
		// nogodmode build) reproduces the pre-floor god path exactly.
		if plan.lim.KernelPolicy != nil {
			if err := sandbox.ApplyChildKernelPolicy(cmd, plan.lim.KernelPolicy); err != nil {
				closePipes()
				return setupStartAbortResult(plan.area, fmt.Sprintf("sandbox floor failed: %v", err))
			}
		}
		startErr = sandbox.StartLockedWithPolicy(cmd, plan.lim.KernelPolicy)
	} else {
		// CRIT-1: the per-turn kernel policy must reach the Linux child —
		// StartLocked applies only the boot-global domain on the spawning
		// thread, silently dropping the turn's confinement (darwin already
		// reached the child through ApplyChildHardening/ApplyToCmd above).
		startErr = sandbox.StartLockedWithPolicy(cmd, plan.lim.KernelPolicy)
	}
	if startErr != nil {
		closePipes()
		return setupStartAbortResult(plan.area, fmt.Sprintf("failed to start command: %v", startErr))
	}
	if !t.godMode {
		if err := sandbox.ApplyChildPostStartHardening(cmd, plan.lim); err != nil {
			// The documented pre/post hardening contract is fail-closed. Use the
			// same process-group termination primitive as normal cancellation;
			// a direct kill is a last resort if grouping itself failed.
			if killErr := killProcessGroupFn(cmd.Process.Pid); killErr != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
			closePipes()
			return setupPostStartAbortResult(plan.area, fmt.Sprintf("sandbox post-start hardening failed: %v", err))
		}
	}

	session.PID = cmd.Process.Pid
	// FR-011: report the child to the scheduled-run process tracker (if the
	// caller installed one) so it can be force-terminated on run completion.
	TrackProcess(ctx, session.PID)
	t.sessionManager.Add(session)

	// Bounded output capture — the same 1MB buffer + truncation marker as
	// bash (maxOutputBufferSize/outputTruncateMarker in session.go).
	session.outputBuffer = &bytes.Buffer{}

	var pipeWG sync.WaitGroup
	pipeWG.Add(1)
	go func() { defer pipeWG.Done(); readSetupSessionPipe(session, outputReader) }()

	// naturalCompletionCh guards the timeout timer against the stale-timer
	// false positive (see runBackground's doc comment in shell_bg.go: a
	// session that finished minutes ago must not be relabeled "timeout" when
	// the timer finally fires).
	naturalCompletionCh := make(chan struct{})

	if plan.timeoutSeconds > 0 {
		go func() {
			timer := time.NewTimer(time.Duration(plan.timeoutSeconds) * time.Second)
			defer timer.Stop()
			select {
			case <-naturalCompletionCh:
				return
			case <-timer.C:
			}
			if killErr := session.KillAndRelabel(StatusTimeout); killErr != nil && !errors.Is(killErr, ErrSessionDone) {
				slog.Warn("environment_setup: background timeout kill failed",
					"session_id", session.ID, "pid", session.PID, "error", killErr)
				if t.killAuditFn != nil {
					t.killAuditFn(session.PID, killErr, "environment_setup_background_timeout")
				}
			}
		}()
	}

	// Completion goroutine: the single place that knows the process has
	// exited and pipes are drained. Claims "done" only if no other path
	// (explicit kill, timeout, RequestCancel cascade) already claimed a
	// terminal status — same race-free relabel discipline as runBackground.
	go func() {
		waitErr := cmd.Wait() // returns once the child's output is copied through
		closePipes()
		pipeWG.Wait()

		// Capture the natural exit WITHOUT claiming the terminal status: the
		// session stays "running" (truthfully) until publication completes —
		// "done" is written only in the persistence section below (MAJ-1).
		naturalExit := false
		session.mu.Lock()
		if session.Status == StatusRunning {
			naturalExit = true
			if cmd.ProcessState != nil {
				session.ExitCode = cmd.ProcessState.ExitCode()
			} else {
				if waitErr != nil {
					slog.Warn("environment_setup: cmd.Wait returned error with nil ProcessState",
						"session_id", session.ID, "error", waitErr.Error())
				}
				session.ExitCode = -1
			}
		}
		finalStatus := session.Status
		finalExitCode := session.ExitCode
		outputSoFar := session.outputBuffer.String()
		session.mu.Unlock()
		// The completion TEXT must describe a natural exit as "done" even
		// though the session field is still "running" until publication
		// settles (MAJ-1 ordering): effectiveStatus translates for the
		// completion result only — the session field itself is written in
		// the persistence section below.
		effectiveStatus := finalStatus
		if naturalExit && finalStatus == StatusRunning {
			effectiveStatus = StatusDone
		}

		close(naturalCompletionCh)

		// Terminate the target exactly once (storage lifecycle contract):
		// shared scope publishes on a clean natural exit, is unpublished
		// otherwise. publishTarget owns cleanup-attempt/reporting after a
		// failed one. The workspace-scope Abort is a documented storage-side
		// no-op, so the uniform Abort call on every non-published outcome is
		// safe.
		pub := t.publishTarget(plan, plan.area, naturalExit, finalExitCode)

		completion := backgroundCompletionResult(session.ID, effectiveStatus, finalExitCode, outputSoFar)
		// One terminal verdict and error classification (setupTerminalVerdict),
		// shared with every later poll/read/kill of this session: exit 0 is
		// command success only, and a failed publication or cleanup is an
		// error even after exit 0.
		o, isError, done := setupTerminalVerdict(string(effectiveStatus), finalExitCode, pub.outcome)
		if isError {
			completion.IsError = true
		}
		notice := t.setupCompletionNotice(plan, pub)
		completion.ForLLM += notice
		if done {
			completion.ForLLM += "\n\nOutcome: " + marshalResult(o.Into(map[string]any{}))
		}
		if completion.ForUser != "" {
			completion.ForUser += notice
		}

		// MAJ-1: persist the publication outcome on the EXISTING session —
		// ordering and the publication-window terminal discipline live in
		// persistCompletionOutcome.
		t.persistCompletionOutcome(session, pub, notice, naturalExit, finalExitCode)

		// Publication audit trail: a shared install that exited 0 but failed
		// to publish must be VISIBLE as an error, not folded into exit 0.
		t.auditPublication(plan, pub)

		if cb := plan.cb; cb != nil {
			cb(context.Background(), completion)
		}
	}()

	resp := ExecResponse{SessionID: session.ID, Status: string(StatusRunning)}
	data, marshalErr := json.Marshal(resp)
	if marshalErr != nil {
		slog.Warn("environment_setup: failed to marshal start response", "error", marshalErr.Error())
		data = marshalErrorFallback(marshalErr)
	}
	targetLine := ""
	if plan.target.ID != "" {
		targetLine = fmt.Sprintf("\ntarget workspace: %s", plan.target.ID)
	}
	notice := fmt.Sprintf(
		"\n\n[environment_setup] prefix: %s\nscope: %s%s\nThe script sees this path as OMNIPUS_ENV_PREFIX (cache: OMNIPUS_ENV_CACHE, temp: OMNIPUS_ENV_TMP). "+
			"Session running; use action=poll/read/kill with session_id %s. Exit 0 will mean the command succeeded only — "+
			"verify the installed capability in your own runtime before resuming.",
		plan.area.Prefix(), plan.scope, targetLine, session.ID)
	return &ToolResult{
		ForLLM:              string(data) + notice,
		ForUser:             fmt.Sprintf("Installation session %s started", session.ID),
		IsError:             marshalErr != nil,
		AcknowledgementOnly: true,
	}
}

// readSetupSessionPipe captures the bounded output from the session pipe.
func readSetupSessionPipe(session *ProcessSession, r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			session.appendOutput(buf[:n])
		}
		if readErr != nil {
			return
		}
	}
}

// persistCompletionOutcome writes the terminal record once publication has
// settled, atomically under one mutex section: the note feeds poll and read,
// the cap-aware buffer append feeds read, and the terminal status is the
// LAST thing written, so a poll landing mid-publication truthfully reports
// "running".
//
// When the natural exit was captured before publishTarget ran and the shared
// publication committed, the install genuinely finished and is published — a
// kill, timeout, cancel cascade, or shutdown reaper landing in the
// publication window stopped nothing, and every such relabel writes
// ExitCode=-1. The truthful terminal record is therefore done with the
// captured exit code, and both fields are written back, refusing the
// mid-flight downgrade. Any other terminal label means the natural exit was
// never captured (a real cancellation or failure): it stands.
func (t *EnvironmentSetupTool) persistCompletionOutcome(session *ProcessSession, pub setupPublication, notice string, naturalExit bool, finalExitCode int) {
	session.mu.Lock()
	defer session.mu.Unlock()
	session.recordActivityLocked()
	session.resultNote = t.setupPollNote(pub)
	session.publication = pub.outcome
	if !session.outputTruncated {
		session.outputBuffer.WriteString(notice)
	}
	if naturalExit && pub.outcome == "committed" {
		session.Status = StatusDone
		session.ExitCode = finalExitCode
	} else if naturalExit && session.Status == StatusRunning {
		session.Status = StatusDone
	}
}

// setupStartAbortResult reports a failed staging cleanup instead of hiding it
// behind the original startup error. No session exists on these paths, so this
// is the only result the caller can use to inspect the partial effect.
func setupStartAbortResult(area EnvironmentSetupTarget, cause string) *ToolResult {
	if err := area.Abort(); err != nil {
		// FR-030: the allocated area could not be cleaned up — a side effect
		// is proven, so this is never "failed: nothing saved".
		msg := cause + "; staging cleanup FAILED: " + err.Error()
		return ChangeErrorResult(map[string]any{"error": msg, "changed_fields": []string{"installation area"}},
			ChangePartlySaved(msg, "", []string{"installation area cleanup"}))
	}
	return ErrorResult(cause)
}

// setupPostStartAbortResult is setupStartAbortResult for a failure AFTER the
// installer process started: it ran, however briefly, so side effects are not
// proven absent (FR-030).
func setupPostStartAbortResult(area EnvironmentSetupTarget, cause string) *ToolResult {
	res := setupStartAbortResult(area, cause)
	var m map[string]any
	if json.Unmarshal([]byte(res.ForLLM), &m) == nil && m["outcome"] != nil {
		return res
	}
	msg := cause + "; the installer process had started, so side effects are not proven absent"
	return ChangeErrorResult(map[string]any{"error": msg, "changed_fields": []string{}},
		ChangePartlySaved(msg, "", []string{"a successful installation"}))
}

// setupPublication is the outcome record publishTarget returns: the outcome
// string feeds the completion notice, the poll note, and the audit entry.
type setupPublication struct {
	outcome    string // committed | commit_failed | aborted | abort_failed | none
	detail     string // cause for failure outcomes; the scan note on committed
	generation string
	dir        string
}

// publishTarget terminates the target exactly once: shared scope publishes
// (Commit) on a clean natural exit — and aborts on every other terminal
// outcome (nonzero exit, killed, timeout, canceled). Workspace scope always
// takes the Abort path (a documented storage-side no-op). Publish eligibility
// rides the naturalExit flag rather than the session status: the session is
// deliberately left "running" until after this function returns so a
// mid-publication poll cannot report a completion that has not happened yet
// (MAJ-1).
func (t *EnvironmentSetupTool) publishTarget(plan startPlan, area EnvironmentSetupTarget, naturalExit bool, exitCode int) setupPublication {
	if plan.scope == environmentSetupScopeShared && naturalExit && exitCode == 0 {
		gen, dir, err := area.Commit()
		if err != nil {
			// MAJ-2: the command exited 0 but the area could not be published
			// — the installation is NOT available; the cause must reach the
			// agent, and cleanup is ATTEMPTED and REPORTED (never silently
			// swallowed).
			commitDetail := err.Error()
			if abortErr := area.Abort(); abortErr != nil {
				commitDetail += "; staging cleanup FAILED: " + abortErr.Error()
			}
			return setupPublication{outcome: "commit_failed", detail: commitDetail}
		}
		return setupPublication{outcome: "committed", generation: gen, dir: dir}
	}
	// Every non-published terminal outcome aborts. A cleanup FAILURE is a
	// distinct outcome (MAJ-2): the notice must not claim "staging removed"
	// when it is not true.
	abortErr := area.Abort()
	if plan.scope == environmentSetupScopeShared && abortErr != nil {
		return setupPublication{outcome: "abort_failed", detail: abortErr.Error()}
	}
	if plan.scope == environmentSetupScopeShared {
		return setupPublication{outcome: "aborted"}
	}
	return setupPublication{outcome: "none"}
}

// setupCompletionNotice appends the honest outcome lines to the completion
// result (ES-FR-04): what was published (or not), where the area is, the
// survivor-scan result and its standing limitation, and the
// verify-in-runtime caveat.
func (t *EnvironmentSetupTool) setupCompletionNotice(plan startPlan, pub setupPublication) string {
	var lines string
	switch pub.outcome {
	case "committed":
		lines = fmt.Sprintf(
			"\n\n[environment_setup] shared installation published: generation %s at %s (read/execute-only for agents from now on).\n"+
				"limitation: Bash process cleanup covers ordinary inherited children; deliberately detached children can outlive the installer. Installation commands must wait for their work to finish.",
			pub.generation, pub.dir)
	case "commit_failed":
		lines = fmt.Sprintf(
			"\n\n[environment_setup] the command exited 0 but PUBLICATION FAILED — the shared installation is NOT published; treat it as not available. Cause: %s.",
			pub.detail)
	case "abort_failed":
		lines = fmt.Sprintf(
			"\n\n[environment_setup] the command failed and staging cleanup FAILED: %s — staging may remain on disk; previously published installations unchanged.",
			pub.detail)
	case "aborted":
		lines = "\n\n[environment_setup] shared installation NOT published (command failed, was killed, timed out, or was canceled); staging removed, previously published installations unchanged."
	default:
		// "none" — workspace scope has no publication semantics; the agent
		// owns partial effects in its own reserved subtree.
		lines = fmt.Sprintf(
			"\n\n[environment_setup] installation area: %s (workspace scope; partial effects are yours to inspect and fix).",
			plan.area.Prefix())
	}
	if plan.documentNotice != "" {
		lines += "\n\n[environment_setup] " + plan.documentNotice + "."
	}
	return lines + " Exit 0 reports command success only — verify the installed capability in your own runtime before resuming."
}

// setupPollNote is the compact terminal note persisted on the session
// (MAJ-1): poll reports it alongside the status JSON so a late poller gets
// the same publication story the completion callback carried.
func (t *EnvironmentSetupTool) setupPollNote(pub setupPublication) string {
	switch pub.outcome {
	case "committed":
		return "publication: committed (generation " + pub.generation + ")"
	case "commit_failed":
		return "publication: FAILED (" + pub.detail + ")"
	case "abort_failed":
		return "staging cleanup FAILED (" + pub.detail + ")"
	case "aborted":
		return "publication: not published (command failed, was killed, timed out, or was canceled); staging removed"
	default:
		return "" // workspace scope: no publication semantics
	}
}

// auditPublication writes the audit record for the shared-scope publication
// outcome. A commit failure is recorded as an audit ERROR so an operator sees
// a zero-exit install that never became available; a blocked publication
// and a failed cleanup are errors too.
func (t *EnvironmentSetupTool) auditPublication(plan startPlan, pub setupPublication) {
	if t.auditLogger == nil {
		return
	}
	details := map[string]any{
		"session_id": plan.ownerSessionID,
		"purpose":    plan.purpose,
		"scope":      plan.scope,
		"prefix":     plan.area.Prefix(),
	}
	decision := audit.DecisionAllow
	switch pub.outcome {
	case "committed":
		details["publication"] = "committed"
		details["generation"] = pub.generation
		details["published_dir"] = pub.dir
	case "commit_failed":
		decision = audit.DecisionError
		details["publication"] = "commit_failed"
		details["cause"] = pub.detail
	case "abort_failed":
		decision = audit.DecisionError
		details["publication"] = pub.outcome
		details["cause"] = pub.detail
	case "aborted":
		details["publication"] = "aborted"
	default:
		return // workspace scope: the run-path allow entry already covers it
	}
	if err := t.auditLogger.Log(&audit.Entry{
		Event:    audit.EventToolCall,
		Decision: decision,
		AgentID:  plan.agentID,
		Tool:     t.Name(),
		Details:  details,
	}); err != nil {
		slog.Warn("environment_setup: audit write failed", "error", err)
	}
}

// --- session actions (poll / read / kill) ------------------------------------
//
// Thin mirrors of the bash dispatchers (shell_bg.go) over the SAME shared
// SessionManager and GetOwned ownership gate — duplicated only because those
// are ExecTool methods and shell_bg.go is another lane's file; keep them in
// lockstep with bash behavior (status shape, ownership refusal, benign kill
// races) when it changes.

func (t *EnvironmentSetupTool) getSessionArg(ctx context.Context, args map[string]any) (*ProcessSession, string, *ToolResult) {
	sessionID, ok := args["session_id"].(string)
	if !ok || sessionID == "" {
		return nil, "", ErrorResult("session_id is required")
	}
	session, err := t.sessionManager.GetOwned(sessionID, ToolTranscriptSessionID(ctx))
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			// Same indistinguishable "not found" a foreign session gets — no
			// existence oracle for other sessions' jobs (GetOwned contract).
			return nil, "", ErrorResult(fmt.Sprintf("session not found: %s", sessionID))
		}
		return nil, "", ErrorResult(err.Error())
	}
	return session, sessionID, nil
}

func (t *EnvironmentSetupTool) executePoll(ctx context.Context, args map[string]any) *ToolResult {
	session, sessionID, errResult := t.getSessionArg(ctx, args)
	if errResult != nil {
		return errResult
	}
	resp := ExecResponse{
		SessionID: sessionID,
		Status:    session.GetStatus(),
		ExitCode:  session.GetExitCode(),
	}
	data, marshalErr := marshalSetupStatus(resp, session.Publication())
	if marshalErr != nil {
		slog.Warn("environment_setup: failed to marshal poll response", "error", marshalErr.Error())
		data = marshalErrorFallback(marshalErr)
	}
	result := &ToolResult{ForLLM: string(data), IsError: marshalErr != nil}
	// MAJ-1: a poll that arrives after completion carries the persisted
	// publication note — the same story the completion callback told.
	if note := session.ResultNote(); note != "" {
		result.ForLLM += "\n\n" + note
	}
	return result
}

func (t *EnvironmentSetupTool) executeRead(ctx context.Context, args map[string]any) *ToolResult {
	session, sessionID, errResult := t.getSessionArg(ctx, args)
	if errResult != nil {
		return errResult
	}
	output := session.Read()
	resp := ExecResponse{
		SessionID: sessionID,
		Output:    output,
		Status:    session.GetStatus(),
		ExitCode:  session.GetExitCode(),
	}
	data, marshalErr := marshalSetupStatus(resp, session.Publication())
	if marshalErr != nil {
		slog.Warn("environment_setup: failed to marshal read response", "error", marshalErr.Error())
		data = marshalErrorFallback(marshalErr)
	}
	result := &ToolResult{ForLLM: string(data), IsError: marshalErr != nil}
	// The captured output has a bounded size and may already be truncated
	// before completion persists its publication note. Keep that terminal
	// outcome outside the buffer so read remains truthful after noisy jobs.
	if note := session.ResultNote(); note != "" {
		result.ForLLM += "\n\n" + note
	}
	return result
}

// executeKill terminates a running install session, mirroring bash's MIN-002
// discipline: if the process already exited naturally, report the REAL final
// status instead of a false "killed" — IsDone() pre-check plus KillAndRelabel's
// benign ErrSessionDone race handling.
func (t *EnvironmentSetupTool) executeKill(ctx context.Context, args map[string]any) *ToolResult {
	session, sessionID, errResult := t.getSessionArg(ctx, args)
	if errResult != nil {
		return errResult
	}
	if session.IsDone() {
		return t.sessionActionResult(sessionID, session)
	}
	if err := session.KillAndRelabel(StatusKilled); err != nil {
		if errors.Is(err, ErrSessionDone) {
			return t.sessionActionResult(sessionID, session)
		}
		if t.killAuditFn != nil {
			t.killAuditFn(session.PID, err, "environment_setup_kill_action")
		}
		return ErrorResult(fmt.Sprintf("failed to kill session: %v", err))
	}
	return t.sessionActionResult(sessionID, session)
}

func (t *EnvironmentSetupTool) sessionActionResult(sessionID string, session *ProcessSession) *ToolResult {
	status := session.GetStatus()
	resp := ExecResponse{
		SessionID: sessionID,
		Status:    status,
		ExitCode:  session.GetExitCode(),
	}
	data, marshalErr := marshalSetupStatus(resp, session.Publication())
	if marshalErr != nil {
		slog.Warn("environment_setup: failed to marshal session action response", "error", marshalErr.Error())
		data = marshalErrorFallback(marshalErr)
	}
	result := &ToolResult{
		ForLLM:  string(data),
		ForUser: fmt.Sprintf("Session %s %s", sessionID, status),
		IsError: marshalErr != nil,
	}
	// Poll/read/kill parity: a finished session's kill action carries the
	// same persisted publication story, so a publication failure is never
	// hidden behind a bare {"status":"done"}.
	if note := session.ResultNote(); note != "" {
		result.ForLLM += "\n\n" + note
	}
	return result
}

// environmentSetupOutcome is the FR-030 verdict of a FINISHED installation
// (chief ruling Q3, 2026-10-15; ADR-090: exit 0 is command success, not
// readiness). A session still running has no verdict (ok=false).
func environmentSetupOutcome(status string, exitCode int) (ChangeOutcome, bool) {
	const scope = "installer command exit status"
	switch SessionStatus(status) {
	case StatusDone:
		if exitCode == 0 {
			return ChangeWorking("installer command exited 0", "readiness inside the agent's sandbox"), true
		}
		return ChangePartlySaved(fmt.Sprintf("installer exited %d; side effects not proven absent", exitCode),
			scope, []string{"a successful installation"}, "readiness inside the agent's sandbox"), true
	case StatusKilled, StatusTimeout, StatusCanceled:
		return ChangePartlySaved(fmt.Sprintf("installer was %s before it finished (exit %d); side effects not proven absent",
			status, exitCode), scope, []string{"a successful installation"}, "readiness inside the agent's sandbox"), true
	}
	return ChangeOutcome{}, false
}

// setupTerminalVerdict is THE terminal verdict of an installation and its
// error classification, used by the completion and by every later
// poll/read/kill so they never disagree (WU-3 IM-02/SF-06): the
// exit-status verdict (environmentSetupOutcome), overridden to "partly saved"
// when the installation area could not be published or cleaned up. A run that
// has not finished has no verdict (done=false).
func setupTerminalVerdict(status string, exitCode int, publication string) (o ChangeOutcome, isError, done bool) {
	o, done = environmentSetupOutcome(status, exitCode)
	if !done {
		return ChangeOutcome{}, false, false
	}
	isError = SessionStatus(status) == StatusDone && exitCode != 0
	switch publication {
	case "commit_failed", "abort_failed":
		o = ChangePartlySaved("the installer finished but the installation area could not be "+
			"published or cleaned up; side effects not proven absent", o.CheckScope,
			[]string{"published installation area"}, o.NotTested...)
		isError = true
	}
	return o, isError, true
}

// marshalSetupStatus renders a poll/read/kill status; a finished session also
// carries the FR-030 outcome fields of setupTerminalVerdict — the same verdict
// the completion gave. The status action itself succeeded, so its result is
// not an error (IsError means the poll/read/kill failed); the installation's
// verdict is in the outcome fields.
func marshalSetupStatus(resp ExecResponse, publication string) ([]byte, error) {
	o, _, done := setupTerminalVerdict(resp.Status, resp.ExitCode, publication)
	if !done {
		return json.Marshal(resp)
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	// exitCode is omitempty on the shared response type; a finished
	// installation always states it, 0 included.
	m["exitCode"] = resp.ExitCode
	return json.Marshal(o.Into(m))
}
