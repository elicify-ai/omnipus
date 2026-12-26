// driver_codex.go — Codex CLI streaming driver (FR-5.2, FR-5.6, US-4)
//
// Drives `codex exec --json` without the
// `--dangerously-bypass-approvals-and-sandbox` flag (FR-5.3 / US-5 requirement).
//
// Codex stream-json event shapes (the vendor CLI's own stream-json output):
//
//	{"type":"item.completed","item":{"id":"...","type":"agent_message","text":"...",...},...}
//	{"type":"item.started","item":{"id":"...","type":"command_execution","command":"...","status":"in_progress"}}
//	{"type":"item.completed","item":{"id":"...","type":"command_execution","command":"...",
//	  "aggregated_output":"...","exit_code":N,"status":"completed|failed|declined"}}
//	{"type":"item.completed","item":{"id":"...","type":"file_change","changes":[{"path":"...","kind":"..."}],"status":"..."}}
//	{"type":"item.completed","item":{"id":"...","type":"mcp_tool_call","server":"...","tool":"...",
//	  "arguments":{...},"result":{...},"error":{"message":"..."},"status":"..."}}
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
	"strings"
	"sync"
	"time"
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
	ID     string `json:"id"`
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	Status string `json:"status,omitempty"`

	// command_execution
	Command          string `json:"command,omitempty"`
	AggregatedOutput string `json:"aggregated_output,omitempty"`
	ExitCode         *int   `json:"exit_code,omitempty"`

	// file_change
	Changes json.RawMessage `json:"changes,omitempty"`

	// mcp_tool_call (tool_call also carries Tool)
	Server    string               `json:"server,omitempty"`
	Tool      string               `json:"tool,omitempty"`
	Arguments json.RawMessage      `json:"arguments,omitempty"`
	Result    json.RawMessage      `json:"result,omitempty"`
	Error     *codexStreamEventErr `json:"error,omitempty"`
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
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.eventCh != nil {
		return nil, fmt.Errorf("codex driver: Run called while a run is already active")
	}
	d.runMaxTurns = opts.MaxTurns
	d.lastOpts = opts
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
		emittedFatal := d.parseStream(runCtx, pr, runID, opts.MaxTurns, ch)

		// Scanning can stop before the stream ends (the turn limit, an oversized
		// line). Close the read end now: exec's stdout copier may be blocked
		// writing unread data into this pipe, and Cmd.Wait waits for that copy.
		_ = pr.Close()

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
			// a successful End is produced.
			ch <- RunEvent{Kind: EventKindEnd, RunID: runID, Timestamp: time.Now().UTC()}
		}
	}()

	return ch, nil
}

// buildArgs constructs the codex CLI argument list (FR-5.2, ADR-032 fix C/D).
// NOTE: --dangerously-bypass-approvals-and-sandbox is deliberately omitted
// (FR-5.3); --sandbox workspace-write + --ask-for-approval never is used
// instead (ADR-032 fix D — workspace-write, non-interactive posture without a
// full bypass).
//
// IMPORTANT flag ordering: -a/--ask-for-approval is a GLOBAL codex flag and
// errors ("unexpected argument '--ask-for-approval' found") when placed AFTER
// the `exec` subcommand — it MUST precede `exec` (`codex --ask-for-approval
// never exec ...`). --sandbox, by contrast, IS accepted as an exec-subcommand
// flag and is placed after `exec` alongside the other exec flags.
func (d *CodexDriver) buildArgs(opts RunOptions) []string {
	model := strings.TrimSpace(opts.Model)
	// Append operator-supplied extra args (ExecutorConfig.cli_args, MAJ-5) before
	// the trailing "-" so the stdin sentinel stays last. ADR-032 fix M-1: a
	// flag that could re-enable a full sandbox bypass (--sandbox
	// danger-full-access) or reintroduce an unanswerable approval gate
	// (--ask-for-approval) is stripped first — see argsafety.go. This filter
	// applies to opts.CLIArgs ONLY; the driver's own --sandbox workspace-write
	// / --ask-for-approval never flags are never touched.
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
			"-c", `sandbox_mode="workspace-write"`, // the resumed run gets the same work-folder setting as its first run
		}
		if model != "" {
			args = append(args, "-m", model)
		}
		args = append(args, kept...)
		args = append(args, preset...)
		args = append(args, "-") // read prompt from stdin
		return args
	}

	// --ask-for-approval must come before the "exec" subcommand (see doc above).
	args := []string{
		"--ask-for-approval", "never", "exec", "--json", "--sandbox", "workspace-write",
		"--skip-git-repo-check", "--color", "never",
	}
	if model != "" {
		args = append(args, "-m", model)
	}
	if opts.WorkDir != "" {
		args = append(args, "-C", opts.WorkDir)
	}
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

// parseStream maps a whole `codex exec --json` stream to RunEvents on out. The
// live Run and the offline ParseCodexStreamJSON share it, so both show the same
// tool activity and apply the same turn limit. It reports whether a fatal error
// event was emitted.
//
// maxTurns limits the number of unique completed tool items (#1969 FR-C2): the
// item that reaches it still shows its result, then the fatal limit notice ends
// the run and every later line is ignored.
//
// An "error" line is not a failure by itself: codex prints one for each
// reconnect attempt and then carries on. The newest is remembered and becomes
// the fatal error only when the output ends without "turn.completed" (the run
// recovered) or "turn.failed" (which carries its own message). At most one
// fatal error is emitted per run.
func (d *CodexDriver) parseStream(
	ctx context.Context,
	r io.Reader,
	runID string,
	maxTurns int,
	out chan<- RunEvent,
) bool {
	items := codexToolItems{called: map[string]bool{}, completed: map[string]bool{}}
	turnCount := 0
	limitReached := false
	fatalSeen := false
	var rememberedError *RunEvent
	fatalOnce := func(ev RunEvent) ([]RunEvent, bool) {
		if fatalSeen {
			slog.Warn("runner/codex: later fatal error of the same run not shown", "run_id", runID,
				"message", ev.Err.Message)
			return nil, false
		}
		fatalSeen = true
		return []RunEvent{ev}, true
	}

	emittedFatal := streamParserMulti(ctx, r, runID, func(raw []byte) ([]RunEvent, bool) {
		if limitReached {
			return nil, false
		}
		var ev codexStreamEvent
		// A line that does not decode is reported by parseLine below.
		if err := json.Unmarshal(raw, &ev); err != nil || !ev.isToolItem() {
			line, ok := d.parseLine(raw, runID, &turnCount, maxTurns)
			if err != nil {
				return []RunEvent{line}, ok
			}
			switch ev.Type {
			case "error":
				slog.Warn("runner/codex: error line remembered", "run_id", runID, "message", line.Err.Message)
				rememberedError = &line
				return nil, false
			case "turn.completed":
				rememberedError = nil
			case "turn.failed":
				return fatalOnce(line)
			}
			return []RunEvent{line}, ok
		}
		storeNativeID(&d.mu, &d.nativeID, ev.ThreadID)

		events := items.events(ev, runID)
		if len(items.completed) < maxTurns {
			return events, len(events) > 0
		}

		// Send the last result before stopping the process: once the run
		// context is canceled only a fatal event is still delivered.
		for _, toolEvent := range events {
			var fatal bool
			if emitStreamEvent(ctx, runID, toolEvent, out, &fatal) {
				return nil, false // the run was stopped from outside
			}
		}
		limitReached = true
		slog.Warn("runner/codex: turn cap reached — terminating", "run_id", runID,
			"tool_items", len(items.completed), "max_turns", maxTurns)
		d.Cancel()
		return fatalOnce(RunEvent{
			Kind:  EventKindError,
			RunID: runID,
			Err: &ErrorEvent{
				Message: fmt.Sprintf("turn cap exceeded: %d turns (max %d)", len(items.completed), maxTurns),
				Fatal:   true,
			},
		})
	}, out)

	// A stopped or timed-out run (ctx done) is reported by its own cause.
	if rememberedError != nil && !emittedFatal && ctx.Err() == nil {
		emitStreamEvent(ctx, runID, *rememberedError, out, &emittedFatal)
	}
	return emittedFatal
}

// isToolItem reports whether the event is the started or completed phase of a
// tool item: the items shown as tool activity and counted against the turn cap.
func (ev *codexStreamEvent) isToolItem() bool {
	if ev.Item == nil || (ev.Type != "item.started" && ev.Type != "item.completed") {
		return false
	}
	switch ev.Item.Type {
	case "command_execution", "file_change", "mcp_tool_call":
		return true
	}
	return false
}

// codexToolItems holds the tool item ids one run has already shown, so each
// item yields one call and one result however often its phases repeat.
type codexToolItems struct {
	called    map[string]bool
	completed map[string]bool
}

// events returns the events one phase of a tool item adds: the ToolCall when
// the item is first seen, and the ToolResult when it first completes. An item
// first seen at completion yields both, so a result never lacks its call.
func (t *codexToolItems) events(ev codexStreamEvent, runID string) []RunEvent {
	item := ev.Item
	id := item.ID
	if id == "" {
		if ev.Type == "item.started" {
			// Nothing could link this call to its result; the completed phase
			// carries the same details and shows both.
			slog.Debug("runner/codex: tool item started without an id", "run_id", runID, "type", item.Type)
			return nil
		}
		id = fmt.Sprintf("codex-tool-%d", time.Now().UnixNano())
	}

	var events []RunEvent
	name, input := item.toolCall()
	if !t.called[id] {
		t.called[id] = true
		events = append(events, RunEvent{
			Kind:     EventKindToolCall,
			RunID:    runID,
			ToolCall: &ToolCallEvent{CallID: id, ToolName: name, ToolInput: input},
		})
	}
	if ev.Type == "item.completed" && !t.completed[id] {
		t.completed[id] = true
		output, isError := item.toolResult()
		events = append(events, RunEvent{
			Kind:       EventKindToolResult,
			RunID:      runID,
			ToolResult: &ToolResultEvent{CallID: id, ToolName: name, Output: output, IsError: isError},
		})
	}
	return events
}

// toolCall returns a tool item's display name and its JSON input. An MCP tool
// is named like Omnipus's own MCP tools: mcp_<server>_<tool>.
func (item *codexStreamItem) toolCall() (name string, input []byte) {
	switch item.Type {
	case "file_change":
		return item.Type, safeMarshal(map[string]json.RawMessage{"changes": item.Changes})
	case "mcp_tool_call":
		return fmt.Sprintf("mcp_%s_%s", item.Server, item.Tool), item.Arguments
	default: // command_execution
		return codexCommandToolName(item.Command), safeMarshal(map[string]string{"command": item.Command})
	}
}

// toolResult returns a completed tool item's JSON output and whether the tool
// failed. A failed tool does not end the run; codex may recover from it.
func (item *codexStreamItem) toolResult() (output []byte, isError bool) {
	isError = item.Status == "failed" || item.Status == "declined" ||
		item.Error != nil || (item.ExitCode != nil && *item.ExitCode != 0)

	result := map[string]any{"status": item.Status}
	switch item.Type {
	case "command_execution":
		result["output"] = item.AggregatedOutput
		if item.ExitCode != nil {
			result["exit_code"] = *item.ExitCode
		}
	case "mcp_tool_call":
		if item.Error != nil {
			result["error"] = item.Error.Message
		}
		if len(item.Result) > 0 {
			result["result"] = item.Result
		}
	}
	return safeMarshal(result), isError
}

// parseLine maps a single NDJSON line from `codex exec --json` to a RunEvent.
// Tool items and the turn cap are handled by parseStream, not here.
func (d *CodexDriver) parseLine(
	raw []byte,
	runID string,
	turnCount *int,
	_ int,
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
		case "tool_call":
			if ev.Item.Tool == "exec" && strings.TrimSpace(ev.Item.Command) == "" {
				// A bare wrapper around commands that codex reports as their own
				// command_execution items: it has nothing of its own to show.
				slog.Debug("runner/codex: bare tool_call wrapper skipped", "run_id", runID, "item_id", ev.Item.ID)
				return RunEvent{}, false
			}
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
		// Run() and ParseCodexStreamJSON). Here we only count the turn; the event
		// itself is consumed (ok=false). The turn cap counts tool items instead
		// (parseStream).
		*turnCount++
		slog.Debug("runner/codex: turn completed", "run_id", runID, "turn_count", *turnCount)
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
