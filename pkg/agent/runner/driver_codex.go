// driver_codex.go — Codex CLI streaming driver (FR-5.2, FR-5.6, US-4)
//
// Drives `codex exec --json` without the
// `--dangerously-bypass-approvals-and-sandbox` flag (FR-5.3 / US-5 requirement).
//
// Codex stream-json event shapes (the vendor CLI's own stream-json output):
//
//	{"type":"item.completed","item":{"id":"...","type":"agent_message","text":"...",...},...}
//	{"type":"turn.completed","usage":{"input_tokens":N,"output_tokens":N},...}
//	{"type":"error","message":"..."}
//	{"type":"turn.failed","error":{"message":"..."}}
//
// NOTE: These shapes are defined HERE and only here. The former subprocess
// model provider that once mirrored them was deleted outright with the
// CLI-backed model providers (WU-24, founder 2026-10-14); the external CLI
// workers are a different mechanism and stay.

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// knownCodexVersionPrefixes lists version-string prefixes validated against
// this driver (FR-5.6).
var knownCodexVersionPrefixes = []string{"0.", "1.", "2."}

// codexBinName is the executable name invoked by the Codex driver. It is a
// package var only so in-package tests can point at a stub process; production
// never overrides it.
var codexBinName = "codex"

// codexStreamEvent is this driver's local model of one NDJSON event line from
// `codex exec --json` (see the file header for the shapes).
type codexStreamEvent struct {
	Type     string               `json:"type"`
	ThreadID string               `json:"thread_id,omitempty"`
	Message  string               `json:"message,omitempty"`
	Item     *codexStreamItem     `json:"item,omitempty"`
	Usage    *codexStreamUsage    `json:"usage,omitempty"`
	Error    *codexStreamEventErr `json:"error,omitempty"`
}

type codexStreamItem struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Command  string `json:"command,omitempty"`
	Status   string `json:"status,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty"`
	// AggregatedOutput is a command_execution item's combined output.
	AggregatedOutput string `json:"aggregated_output,omitempty"`
}

// codexSandboxStartFailurePrefix begins the output of a command that never
// ran because Codex's own sandbox (bubblewrap) could not start. It means that
// only while Codex runs with its own sandbox on (see recordCommand).
const codexSandboxStartFailurePrefix = "bwrap:"

// ErrorTypeCodexOwnSandboxStart is the ErrorEvent.Type of a run in which every
// command ended with that start failure. The driver reports the cause; the
// sentence a person sees comes from the error catalogue.
const ErrorTypeCodexOwnSandboxStart = "codex.own-sandbox-start"

// codexNoCommandRanMessage is the log text of that fatal error.
const codexNoCommandRanMessage = "codex: no command ran: every command failed because Codex's own sandbox could not start"

// codexCommandTally counts the completed commands of one run and how many of
// them never ran because Codex's own sandbox could not start.
type codexCommandTally struct {
	completed    int
	startFailure int
	firstLine    string // first "bwrap:" output line, for the log only
}

// noCommandRan reports whether at least one command completed and every one
// ended with the sandbox start failure. A plain nonzero exit (grep finding
// nothing, test answering "no") is an ordinary result, not a start failure.
func (t codexCommandTally) noCommandRan() bool {
	return t.completed > 0 && t.startFailure == t.completed
}

// codexCompletionEvent is the terminal event of a run whose stream drained
// cleanly: the normal End, or a fatal error when no command could run.
func codexCompletionEvent(runID string, tally codexCommandTally) RunEvent {
	if tally.noCommandRan() {
		line := []rune(tally.firstLine)
		slog.Warn("runner/codex: Codex's own sandbox could not start", "run_id", runID, "output", fmt.Sprintf("%q", string(line[:min(len(line), 200)])))
		return RunEvent{
			Kind:      EventKindError,
			RunID:     runID,
			Timestamp: time.Now().UTC(),
			Err:       &ErrorEvent{Message: codexNoCommandRanMessage, Fatal: true, Type: ErrorTypeCodexOwnSandboxStart},
		}
	}
	return RunEvent{Kind: EventKindEnd, RunID: runID, Timestamp: time.Now().UTC()}
}

// CodexSandboxMode is the value the driver gives Codex's own sandbox, on the
// first start and on a resumed run alike. Under an installed Enforce
// system-call filter, mount is refused, so Codex's sandbox cannot start and
// every command would fail: Codex then runs with danger-full-access. In every
// other state Codex keeps workspace-write.
func CodexSandboxMode() string {
	if sandbox.SeccompEnforceInstalled() {
		return "danger-full-access"
	}
	return "workspace-write"
}

type codexStreamUsage struct {
	InputTokens       int `json:"input_tokens"`
	CachedInputTokens int `json:"cached_input_tokens"`
	OutputTokens      int `json:"output_tokens"`
}

type codexStreamEventErr struct {
	Message string `json:"message"`
}

// CodexDriver implements ExternalAgentRunner for the `codex` CLI.
// It drives `codex exec --json` and routes permission requests to the
// wired ConsentHandler (deny-by-default when nil, per FR-5.1).
type CodexDriver struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	eventCh chan RunEvent
	consent ConsentHandler
	runID   string
	// runMaxTurns is the turn cap of the most recent Run; Resume reuses it
	// so a resumed run keeps its original cap (#904 D4). Zero until the
	// first Run, so a Resume with no prior Run is refused (FR-004).
	runMaxTurns int
	// nativeID is the codex thread id announced on the most recent Run's
	// stream (thread.started thread_id). Resume passes it to
	// `codex exec resume <id>` so the prior native conversation is actually
	// continued; an empty id makes Resume refuse visibly instead of starting
	// fresh (FR-043).
	nativeID string
	// lastOpts is the RunOptions of the most recent Run, reused by Resume so a
	// resumed conversation preserves its runtime/workspace/model/caps (FR-043).
	// Zero value until the first Run.
	lastOpts RunOptions
	// commands tallies the completed commands of the active run; reset at
	// every Run and read once its stream has drained.
	commands codexCommandTally
}

// NewCodexDriver creates a driver for the codex CLI.
// consent may be nil; when nil all permission requests are denied by default.
func NewCodexDriver(consent ConsentHandler) *CodexDriver {
	return &CodexDriver{consent: consent}
}

// Run starts `codex exec --json` with the given options.
// FR-5.2: does NOT pass --dangerously-bypass-approvals-and-sandbox.
// FR-5.3: codex's own sandbox handles confinement.
func (d *CodexDriver) Run(ctx context.Context, opts RunOptions) (<-chan RunEvent, error) {
	if err := validateMaxTurns("codex", opts.MaxTurns); err != nil {
		return nil, err
	}
	if err := codexRefuseUnsafeCopy(opts); err != nil { // FR-011/FR-029: first run and resume
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.eventCh != nil {
		return nil, fmt.Errorf("codex driver: Run called while a run is already active")
	}
	d.runMaxTurns = opts.MaxTurns
	d.lastOpts = opts
	d.commands = codexCommandTally{}
	if opts.resumeNativeID == "" {
		// A fresh run begins a new native conversation; drop any id captured
		// from a previous run until this run's stream announces its own.
		d.nativeID = ""
	}

	// Resolve the CLI binary: opts.CLIPath (ExecutorConfig.cli_path) wins; else
	// the default name resolved via $PATH (MAJ-5).
	binary := resolveCLIBinary(opts.CLIPath, codexBinName)

	// Detect and pin CLI version (FR-5.6 / N3).
	ver, verKnown := detectAndPinVersion(ctx, binary, "runner/codex", knownCodexVersionPrefixes)

	runID := opts.RunID
	if runID == "" {
		runID = fmt.Sprintf("codex-%d", time.Now().UnixNano())
	}
	d.runID = runID

	args := d.buildArgs(opts)
	runCtx, cancelFn := context.WithCancel(ctx)
	if opts.TimeoutSeconds > 0 {
		runCtx, cancelFn = context.WithTimeout(runCtx, time.Duration(opts.TimeoutSeconds)*time.Second)
	}

	cmd := exec.CommandContext(runCtx, binary, args...)
	if opts.WorkDir != "" {
		cmd.Dir = opts.WorkDir
	}
	cmd.Env = d.buildEnv(opts)

	prompt := opts.Input
	if prompt == "" {
		prompt = " " // codex requires non-empty stdin
	}
	cmd.Stdin = bytes.NewReader([]byte(prompt))

	pr, pw := io.Pipe()
	cmd.Stdout = pw

	stderrR, stderrW := io.Pipe()
	cmd.Stderr = stderrW

	// FR-029 (ADR-057 U22, W9c): put the child in its own process group and
	// make cancellation (runCtx via cancelFn/Cancel below) signal the whole
	// group — see procgroup_unix.go / procgroup_windows.go. Without this a
	// subprocess tree the CLI spawns survives as a silent orphan after
	// Cancel().
	u22SetupProcessGroup(cmd)
	u22InstallGroupCancel(cmd)

	if err := cmd.Start(); err != nil {
		cancelFn()
		return nil, fmt.Errorf("codex driver: failed to start: %w", err)
	}

	ch := make(chan RunEvent, 64)
	d.eventCh = ch
	d.cancel = cancelFn
	d.cmd = cmd

	// Emit the Start event first so the run log / SPA can pin the CLI version
	// (FR-5.6 / N3). Buffered channel; this cannot block here.
	ch <- RunEvent{
		Kind:      EventKindStart,
		RunID:     runID,
		Timestamp: time.Now().UTC(),
		Start: &StartEvent{
			CLI:          codexBinName,
			Version:      ver,
			VersionKnown: verKnown,
		},
	}

	// Pipe stderr to slog (Debug) AND retain a bounded tail so a non-zero exit
	// can surface the real diagnostic at Warn/Error (see below).
	stderrBuf := newStderrTail()
	go func() {
		defer func() { _ = stderrR.Close() }()
		sc := newLineScanner(stderrR)
		for sc.Scan() {
			line := sc.Text()
			stderrBuf.add(line)
			slog.Debug("runner/codex: stderr", "run_id", runID, "line", line)
		}
	}()

	// Waiter goroutine: wait for the process to exit, then close the pipe write
	// ends so the reader goroutines see EOF (the write end is held here, not by exec).
	waitErr := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		_ = pw.Close()
		_ = stderrW.Close()
		waitErr <- err
	}()

	// Parse stdout NDJSON → emit RunEvents.
	go func() {
		defer func() {
			_ = pr.Close()
			// Reset run state so a subsequent Run/Resume is accepted (resumability).
			d.mu.Lock()
			d.eventCh = nil
			d.cmd = nil
			d.cancel = nil
			d.mu.Unlock()
			close(ch)
			cancelFn()
		}()

		// Turn cap (FR-5.4): the caller's resolved limit, validated > 0 at the
		// top of Run — no hidden default (#904 FR-004).
		maxTurns := opts.MaxTurns
		turnCount := 0

		emittedFatal := streamParser(runCtx, pr, runID, func(raw []byte) (RunEvent, bool) {
			return d.parseLine(raw, runID, &turnCount, maxTurns)
		}, ch)

		err := <-waitErr
		if err != nil && runCtx.Err() == nil {
			// Surface the captured stderr tail at Warn so operators can diagnose
			// the real cause instead of a bare "exited: status 1".
			if tail := stderrBuf.String(); tail != "" {
				slog.Warn("runner/codex: process exited with error",
					"run_id", runID, "err", err, "stderr_tail", tail)
			} else {
				slog.Warn("runner/codex: process exited with error", "run_id", runID, "err", err)
			}
			if !emittedFatal {
				msg := fmt.Sprintf("codex exited: %v", err)
				if tail := stderrBuf.String(); tail != "" {
					msg = fmt.Sprintf("codex exited: %v\nstderr:\n%s", err, tail)
				}
				ch <- RunEvent{
					Kind:      EventKindError,
					RunID:     runID,
					Timestamp: time.Now().UTC(),
					Err:       &ErrorEvent{Message: msg, Fatal: true},
				}
			}
		} else if runCtx.Err() == context.DeadlineExceeded && !emittedFatal {
			ch <- RunEvent{
				Kind:      EventKindError,
				RunID:     runID,
				Timestamp: time.Now().UTC(),
				Err:       &ErrorEvent{Message: "run exceeded timeout (FR-5.4)", Fatal: true},
			}
		} else if !emittedFatal && runCtx.Err() == nil {
			// M4: emit the single terminal End once, at true completion — the
			// codex stream drained cleanly with no fatal error. turn.completed no
			// longer emits End (it fires once per turn), so this is the only place
			// a successful End is produced — unless no command could run at all.
			ch <- codexCompletionEvent(runID, d.commandTally())
		}
	}()

	return ch, nil
}

// buildArgs constructs the codex CLI argument list (FR-5.2, ADR-032 fix C/D).
// NOTE: --dangerously-bypass-approvals-and-sandbox is deliberately omitted
// (FR-5.3); --ask-for-approval never plus the sandbox value from
// CodexSandboxMode is used instead (ADR-032 fix D — workspace-write, or
// danger-full-access under an installed Enforce system-call filter).
//
// IMPORTANT flag ordering: -a/--ask-for-approval is a GLOBAL codex flag and
// errors ("unexpected argument '--ask-for-approval' found") when placed AFTER
// the `exec` subcommand — it MUST precede `exec` (`codex --ask-for-approval
// never exec ...`). --sandbox, by contrast, IS accepted as an exec-subcommand
// flag and is placed after `exec` alongside the other exec flags.
func (d *CodexDriver) buildArgs(opts RunOptions) []string {
	model := strings.TrimSpace(opts.Model)
	mode := CodexSandboxMode()
	// Append operator-supplied extra args (ExecutorConfig.cli_args, MAJ-5) before
	// the trailing "-" so the stdin sentinel stays last. ADR-032 fix M-1: a
	// flag that could re-enable a full sandbox bypass (--sandbox
	// danger-full-access) or reintroduce an unanswerable approval gate
	// (--ask-for-approval) is stripped first — see argsafety.go. This filter
	// applies to opts.CLIArgs ONLY; the driver's own --sandbox value and
	// --ask-for-approval never are never touched.
	kept, dropped := filterDangerousCLIArgs("codex", opts.CLIArgs)
	logDroppedCLIArgs("runner/codex", "codex", opts.RunID, dropped)
	// r17 §3.7: the person's preset follows the agent args; only a model
	// option is dropped, when the driver passes its own model (#1880).
	preset := presetArgsForBuild("runner/codex", "codex", opts)

	// Native-conversation resume (FR-043): `codex exec resume <id>` continues
	// the thread the CLI announced on the prior stream (opts.resumeNativeID).
	// NOTE: the resume subcommand accepts a DIFFERENT flag set than a fresh
	// `codex exec` — verified against the installed CLI, it REJECTS --sandbox,
	// --color and -C with "unexpected argument" (usage error). Only --json,
	// --skip-git-repo-check and -m apply; the working directory reaches the
	// child via cmd.Dir in Run(). The global --ask-for-approval still precedes
	// the `exec` subcommand.
	if id := strings.TrimSpace(opts.resumeNativeID); id != "" {
		args := []string{
			"--ask-for-approval", "never", "exec", "resume", id,
			"--json", "--skip-git-repo-check",
			"-c", `sandbox_mode="` + mode + `"`, // the resumed run gets the same sandbox setting as its first run
		}
		if model != "" {
			args = append(args, "-m", model)
		}
		args = append(args, kept...)
		args = append(args, preset...)
		// FR-011: --add-dir is an exec option; resume rejects it after "resume".
		args = slices.Insert(args, slices.Index(args, "exec")+1, codexWritableDirArgs(opts)...)
		args = append(args, "-") // read prompt from stdin
		return args
	}

	// --ask-for-approval must come before the "exec" subcommand (see doc above).
	args := []string{
		"--ask-for-approval", "never", "exec", "--json", "--sandbox", mode,
		"--skip-git-repo-check", "--color", "never",
	}
	if model != "" {
		args = append(args, "-m", model)
	}
	if opts.WorkDir != "" {
		args = append(args, "-C", opts.WorkDir)
	}
	args = append(args, codexWritableDirArgs(opts)...) // FR-011
	args = append(args, kept...)
	args = append(args, preset...)
	args = append(args, "-") // read prompt from stdin
	return args
}

// buildEnv builds the environment for the child process. See buildChildEnv:
// a non-nil opts.Env is the COMPLETE, already-scrubbed allowlist (the gateway
// secrets, incl. OMNIPUS_MASTER_KEY, are NOT inherited); nil falls back to
// os.Environ() for direct/test callers. opts.EnvOverrides (ExecutorConfig
// .env_overrides, MAJ-5) are merged in afterwards; protected OMNIPUS_* keys are
// dropped.
func (d *CodexDriver) buildEnv(opts RunOptions) []string {
	return mergeEnvOverrides(buildChildEnv(opts.Env), opts.EnvOverrides, opts.RunID)
}

// parseLine maps a single NDJSON line from `codex exec --json` to a RunEvent.
func (d *CodexDriver) parseLine(
	raw []byte,
	runID string,
	turnCount *int,
	maxTurns int,
) (RunEvent, bool) {
	var ev codexStreamEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		slog.Debug("runner/codex: malformed JSON line", "run_id", runID, "raw", string(raw))
		return RunEvent{
			Kind:  EventKindError,
			RunID: runID,
			Err:   &ErrorEvent{Message: fmt.Sprintf("malformed JSON: %s", raw), Fatal: false},
		}, true
	}
	// Capture codex's own thread id (announced on thread.started) so Resume can
	// continue THIS native thread via `codex exec resume <id>` (FR-043).
	storeNativeID(&d.mu, &d.nativeID, ev.ThreadID)

	switch ev.Type {
	case "thread.started":
		// Session bootstrap event — carries thread_id (captured above); no
		// RunEvent is emitted for it.
		return RunEvent{}, false

	case "item.completed":
		if ev.Item == nil {
			return RunEvent{}, false
		}
		switch ev.Item.Type {
		case "agent_message":
			if ev.Item.Text != "" {
				return RunEvent{
					Kind:   EventKindOutput,
					RunID:  runID,
					Output: &OutputEvent{Text: ev.Item.Text},
				}, true
			}
		case "command_execution":
			d.recordCommand(ev.Item)
		case "tool_call":
			// Codex tool_call item — emit as PermissionRequestEvent (FR-5.1).
			reqID := ev.Item.ID
			if reqID == "" {
				reqID = fmt.Sprintf("codex-tool-%d", time.Now().UnixNano())
			}
			// Build RawInput with json.Marshal so commands containing control
			// characters or quotes produce valid JSON (a %q-built string can be
			// invalid JSON for control chars).
			rawInput := safeMarshal(map[string]string{"command": ev.Item.Command})
			// ToolName MUST be a stable, short identifier so audit logs stay
			// compact and policy-by-tool-name matching is meaningful. Codex only
			// surfaces a raw shell command for tool_call items, so we derive the
			// invoked binary (first token) as the tool name and keep the FULL
			// command in RawInput + Description.
			return RunEvent{
				Kind:  EventKindPermissionRequest,
				RunID: runID,
				PermissionRequest: &PermissionRequestEvent{
					RequestID:   reqID,
					ToolName:    codexCommandToolName(ev.Item.Command),
					Description: fmt.Sprintf("Codex wants to run command %q", ev.Item.Command),
					RawInput:    rawInput,
				},
			}, true
		}
		return RunEvent{}, false

	case "turn.completed":
		// M4: `codex exec --json` emits one turn.completed PER TURN — it is NOT the
		// terminal signal for the run. Emitting EventKindEnd here fired a spurious
		// "end" after every turn and corrupted the streamed transcript. The single
		// terminal End is now emitted once when the stdout stream is exhausted (see
		// Run() and ParseCodexStreamJSON). Here we only count the turn and enforce
		// the cap; the event itself is consumed (ok=false).
		*turnCount++
		if maxTurns > 0 && *turnCount > maxTurns {
			slog.Warn("runner/codex: turn cap exceeded — terminating", "run_id", runID,
				"turn_count", *turnCount, "max_turns", maxTurns)
			d.Cancel()
			return RunEvent{
				Kind:  EventKindError,
				RunID: runID,
				Err: &ErrorEvent{
					Message: fmt.Sprintf("turn cap exceeded: %d turns (max %d)", *turnCount, maxTurns),
					Fatal:   true,
				},
			}, true
		}
		return RunEvent{}, false

	case "error":
		msg := ev.Message
		if msg == "" {
			msg = "unknown codex error"
		}
		return RunEvent{
			Kind:  EventKindError,
			RunID: runID,
			Err:   &ErrorEvent{Message: msg, Fatal: true},
		}, true

	case "turn.failed":
		msg := "codex turn failed"
		if ev.Error != nil && ev.Error.Message != "" {
			msg = ev.Error.Message
		}
		return RunEvent{
			Kind:  EventKindError,
			RunID: runID,
			Err:   &ErrorEvent{Message: msg, Fatal: true},
		}, true

	default:
		slog.Debug("runner/codex: unknown event type", "run_id", runID, "type", ev.Type)
		return RunEvent{}, false
	}
}

// recordCommand counts one completed command_execution item. It is a start
// failure when Codex runs with its own sandbox on (workspace-write), the
// command ended with a nonzero exit code and its output begins with the
// sandbox start error. With Codex's own sandbox off (danger-full-access),
// such output comes from the command itself and is an ordinary result. No
// RunEvent is emitted for it.
func (d *CodexDriver) recordCommand(item *codexStreamItem) {
	startFailure := CodexSandboxMode() == "workspace-write" &&
		item.ExitCode != nil && *item.ExitCode != 0 &&
		strings.HasPrefix(item.AggregatedOutput, codexSandboxStartFailurePrefix)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.commands.completed++
	if startFailure {
		d.commands.startFailure++
		if d.commands.firstLine == "" {
			d.commands.firstLine, _, _ = strings.Cut(item.AggregatedOutput, "\n")
		}
	}
}

// commandTally returns the command counts of the current run.
func (d *CodexDriver) commandTally() codexCommandTally {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.commands
}

// codexCommandToolName derives a stable, short tool identifier from a codex
// shell command string. It returns the invoked binary (the first whitespace-
// separated token, basename only) so audit logs stay compact and policy
// matching by tool name is meaningful. Falls back to "shell" when the command
// is empty or unparseable. The full command is preserved by the caller in the
// permission event's RawInput and Description.
func codexCommandToolName(command string) string {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return "shell"
	}
	tok := fields[0]
	// Strip any leading env-assignments like FOO=bar that precede the binary.
	for strings.Contains(tok, "=") && len(fields) > 1 {
		fields = fields[1:]
		tok = fields[0]
	}
	// Basename only — drop any directory component (e.g. /usr/bin/python → python).
	if idx := strings.LastIndexAny(tok, "/\\"); idx >= 0 && idx < len(tok)-1 {
		tok = tok[idx+1:]
	}
	if tok == "" {
		return "shell"
	}
	return tok
}

// Decide routes a permission decision (FR-5.1).
// Codex in streaming mode does not have a bidirectional stdin channel for
// permission responses; a deny cancels the run, an allow is a no-op (the
// run continues unless canceled). Best-effort post-hoc cancellation — see
// the consent.go package doc. The run ID is read under d.mu for the log only.
func (d *CodexDriver) Decide(decision PermissionDecision) {
	if !decision.Allow {
		d.mu.Lock()
		runID := d.runID
		d.mu.Unlock()
		slog.Info("runner/codex: permission denied — canceling run",
			"run_id", runID, "request_id", decision.RequestID, "reason", decision.Reason)
		d.Cancel()
	}
}

// Cancel terminates the external process immediately. Idempotent.
func (d *CodexDriver) Cancel() {
	d.mu.Lock()
	cancelFn := d.cancel
	d.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
}

// Input attempts to deliver a live steering instruction to a running codex
// conversation. `codex exec --json` exposes no mid-run stdin injection channel,
// so a live instruction cannot be delivered in-process — delivery is by
// interrupt plus native-conversation resume (FR-043). Input therefore NEVER
// silently discards the text: with no live conversation it refuses visibly, and
// with a live run it returns a visible error directing the caller to interrupt
// and resume (BDD-05.6, DEL-20).
func (d *CodexDriver) Input(_ string) error {
	d.mu.Lock()
	live := d.eventCh != nil
	d.mu.Unlock()
	if !live {
		return fmt.Errorf("codex driver: no live conversation to steer — instruction not delivered (FR-043)")
	}
	return fmt.Errorf("codex driver: cannot inject a live instruction into a running `codex exec` process (no mid-run stdin channel); interrupt and resume the native conversation instead (FR-043)")
}

// Resume continues the codex native thread captured on the prior Run via
// `codex exec resume <id>` (FR-043). It reuses the prior Run's RunOptions
// (runtime/workspace/model/caps) and does NOT re-send the original prompt;
// ResumeWith is the same continuation under new options. When no native thread id was captured
// it refuses VISIBLY rather than starting a fresh conversation (BDD-05.6); with
// no prior Run at all it defers to Run's ErrMaxTurnsRequired (no hidden default,
// FR-004).
func (d *CodexDriver) Resume(ctx context.Context, runID string, instruction ...string) (<-chan RunEvent, error) {
	d.mu.Lock()
	opts := d.lastOpts
	d.mu.Unlock()

	opts.RunID = runID
	// A delivery resume carries the new instruction S (stdin); a bare resume
	// delivers nothing and never replays the original prompt.
	opts.Input = resumeInstruction(instruction)
	return d.ResumeWith(ctx, opts)
}

// HasNativeConversation reports whether the current or most recent run has
// announced its codex thread id, so an interrupt can be followed by a
// Resume of the same conversation (#1899; see NativeConversationReporter).
func (d *CodexDriver) HasNativeConversation() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.nativeID != ""
}

// ResumeWith continues the same native thread under opts, not the prior
// Run's options (T11 FR-9/10): see CurrentOptionsResumer.
func (d *CodexDriver) ResumeWith(ctx context.Context, opts RunOptions) (<-chan RunEvent, error) {
	d.mu.Lock()
	nativeID := d.nativeID
	d.mu.Unlock()

	if nativeID == "" && opts.MaxTurns > 0 {
		return nil, fmt.Errorf("codex driver: cannot resume — no native conversation id was captured from the prior run; refusing rather than starting a fresh conversation (FR-043)")
	}
	opts.resumeNativeID = nativeID
	return d.Run(ctx, opts)
}

// Test validates the codex CLI is present.
func (d *CodexDriver) Test(ctx context.Context) ConnectionTestResult {
	ver, err := detectCLIVersion(ctx, "codex")
	if err != nil {
		return ConnectionTestResult{
			OK:      false,
			Message: fmt.Sprintf("codex binary check failed: %v", err),
		}
	}
	d.logVersionCheck(ver)
	return ConnectionTestResult{
		OK:         true,
		Message:    "codex CLI found and responding",
		CLIVersion: ver,
	}
}

// logVersionCheck logs a warning for unknown version strings (FR-5.6). It
// returns true when the version matches a known prefix.
func (d *CodexDriver) logVersionCheck(ver string) bool {
	for _, prefix := range knownCodexVersionPrefixes {
		if strings.Contains(ver, prefix) {
			slog.Info("runner/codex: CLI version", "version", ver)
			return true
		}
	}
	slog.Warn("runner/codex: unknown CLI version — proceeding with graceful degradation", "version", ver)
	return false
}

// compile-time interface assertion
var (
	_ ExternalAgentRunner   = (*CodexDriver)(nil)
	_ CurrentOptionsResumer = (*CodexDriver)(nil)
)
