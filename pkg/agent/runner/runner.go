// Package runner defines the ExternalAgentRunner interface — the bidirectional,
// consent-routed, resumable contract for driving external CLI agent processes
// (Claude Code, Codex, opencode) from inside Omnipus.
//
// Architecture (Spec-4, FR-5.1, M-1, M-2):
//
//   - Events flow OUT from the external process to Omnipus via the Events() channel.
//   - Control flows IN from Omnipus to the process via Decide, Cancel, and Input.
//   - Permission requests (PermissionRequestEvent) route to the consent/policy layer;
//     deny-by-default when no handler is registered (FR-5.1, US-2 edge).
//   - Runs are resumable via a stable RunID (FR-5.1, US-3).
//   - The interface is the INVERSE direction of hook_process (child emits unsolicited
//     events; Omnipus answers) — correlation reusable, direction new (M-1).
//
// U2 wires the real CLI drivers. This package ships the interface shape + a fake
// driver for tests.
package runner

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// EventKind is a typed string discriminator for RunEvent.
type EventKind string

const (
	// EventKindStart signals that a run has begun. It is the first event
	// emitted on the Run channel and carries the detected CLI version
	// (FR-5.6 / N3) so the run log and SPA can pin the stream schema.
	EventKindStart EventKind = "start"
	// EventKindOutput is a text output chunk from the external agent.
	EventKindOutput EventKind = "output"
	// EventKindToolCall is a tool invocation emitted by the external agent.
	EventKindToolCall EventKind = "tool-call"
	// EventKindDiff is a file-diff chunk emitted by the external agent.
	EventKindDiff EventKind = "diff"
	// EventKindPermissionRequest is a permission prompt the external agent raised.
	// It MUST be routed to the consent layer; deny-by-default when no handler wired.
	EventKindPermissionRequest EventKind = "permission-request"
	// EventKindEnd signals that the run completed successfully.
	EventKindEnd EventKind = "end"
	// EventKindError signals that the run failed. The run is terminated after this event.
	EventKindError EventKind = "error"
	// EventKindToolResult signals that an external tool call produced a result.
	EventKindToolResult EventKind = "tool-result"
)

// RunEvent is a single structured event emitted by an external agent run.
// Exactly one of Output, ToolCall, Diff, PermissionRequest, or Err will be non-zero,
// determined by Kind.
type RunEvent struct {
	// Kind discriminates the event type.
	Kind EventKind
	// RunID is the stable identifier of the run that emitted this event.
	RunID string
	// Timestamp is when the event was produced (UTC).
	Timestamp time.Time

	// Start holds run-start metadata (CLI + pinned version). Set when Kind=EventKindStart.
	Start *StartEvent
	// Output holds text output content. Set when Kind=EventKindOutput.
	Output *OutputEvent
	// ToolCall holds a tool invocation. Set when Kind=EventKindToolCall.
	ToolCall *ToolCallEvent
	// Diff holds a file diff. Set when Kind=EventKindDiff.
	Diff *DiffEvent
	// PermissionRequest holds a consent prompt. Set when Kind=EventKindPermissionRequest.
	PermissionRequest *PermissionRequestEvent
	// Err holds an error description. Set when Kind=EventKindError.
	Err *ErrorEvent
	// ToolResult holds a completed external tool result. Set when Kind=EventKindToolResult.
	ToolResult *ToolResultEvent
}

// ToolResultEvent carries the completion of a tool call emitted by an external agent.
type ToolResultEvent struct {
	// CallID is the correlation ID matching the pending ToolCallEvent.CallID.
	CallID string
	// ToolName is the name of the tool that produced the result.
	ToolName string
	// Output is the raw JSON-encoded result output.
	Output []byte
	// IsError is true when the tool itself reported an error.
	IsError bool
}

// StartEvent carries run-start metadata emitted as the first event of every
// external-CLI run (FR-5.6 / N3). It pins the detected CLI version so the run
// log and SPA can record which stream schema the run used, and whether that
// version is recognized by the driver (graceful-degradation signal).
type StartEvent struct {
	// CLI is the external CLI binary name (e.g. "claude", "codex", "opencode").
	CLI string
	// Version is the detected CLI version string (parsed from `--version`).
	// Empty when the version could not be detected — the driver still proceeds
	// with graceful degradation (FR-5.6).
	Version string
	// VersionKnown is true when the detected version matches a prefix the
	// driver has been validated against. False means the driver will proceed
	// but the JSON stream schema may drift; the SPA SHOULD surface a warning.
	VersionKnown bool
}

// OutputEvent carries a text output chunk from the external agent.
type OutputEvent struct {
	Text string
}

// ToolCallEvent carries a tool invocation emitted by the external agent.
type ToolCallEvent struct {
	// ToolName is the name of the tool being invoked.
	ToolName string
	// ToolInput is the raw JSON-encoded input arguments.
	ToolInput []byte
	// CallID is a per-call correlation identifier (may be empty for agents that
	// do not emit stable call IDs).
	CallID string
}

// DiffEvent carries a file diff produced by the external agent.
type DiffEvent struct {
	// Path is the file path that was modified.
	Path string
	// Diff is the unified-diff representation of the change.
	Diff string
}

// PermissionRequestEvent carries a permission prompt emitted by the external agent.
// It must be routed to the consent layer via Decide; deny-by-default when no
// consent handler is registered.
type PermissionRequestEvent struct {
	// RequestID is a stable identifier for this permission prompt. Used in Decide.
	RequestID string
	// ToolName is the tool whose invocation is being gated.
	ToolName string
	// Description is a human-readable explanation of what the agent wants to do.
	Description string
	// RawInput is the raw JSON-encoded tool input that triggered the prompt.
	RawInput []byte
}

// ErrorEvent carries an error description from the external agent or the driver.
type ErrorEvent struct {
	// Message is the error description.
	Message string
	// Fatal is true when the run cannot continue after this error.
	Fatal bool
	// Type is the structured error kind the CLI reported in its own error
	// envelope (e.g. OpenCode's error.type "provider.no-route"), or "" when
	// the CLI reported none. #1857 (§13.8.2 C2): the CLI-only classifier
	// reads this field instead of matching message wording.
	Type string
}

// PermissionDecision is the verdict returned to the external agent for a
// PermissionRequestEvent.
type PermissionDecision struct {
	// RequestID must match the PermissionRequestEvent.RequestID being decided.
	RequestID string
	// Allow is true to permit the tool call; false to deny it.
	Allow bool
	// Reason is an optional human-readable explanation of the decision.
	Reason string
}

// RunOptions configures an external agent run.
type RunOptions struct {
	// RunID is the stable identifier for this run. When non-empty, the driver
	// SHOULD resume the run if a prior session with this ID exists (e.g. via
	// `claude --resume <session-id>`). When empty, a new run is started.
	RunID string
	// WorkDir is the working directory for the external agent process. Per
	// ADR-032 this is the delegate agent's own workspace directory (not an
	// isolated git-worktree/temp-dir copy) — see
	// docs/internal/architecture/ADR-032-external-agent-workspace-execution.md.
	WorkDir string
	// IsolatedCopyDir is the helper's own isolated copy folder when the run
	// works in one (FR-011, #1979); empty otherwise. The Codex driver opens
	// exactly that copy's ".git" for writing; other drivers ignore it.
	IsolatedCopyDir string
	// IsolatedCopySourceRepo is the project IsolatedCopyDir was made from
	// (session.IsolationCopy.SourceRepo); the copy is checked against it
	// (FR-029). Empty when IsolatedCopyDir is.
	IsolatedCopySourceRepo string
	// Input is the initial prompt/task text delivered to the external agent.
	Input string
	// Env is the environment variable set for the external process. The driver
	// merges this with its own required variables and the platform env allowlist.
	Env []string
	// TimeoutSeconds is an optional wall-clock bound for this run; zero means
	// no bound at all. Agent work (delegation, steered sessions, task runs)
	// always leaves it zero — work has no time limit and ends only when it
	// finishes or ctx is cancelled by an explicit Stop (issue #1306). The one
	// caller that sets it is the bounded executor smoke-test probe
	// (pkg/gateway/rest_executor_smoketest.go), a short config check, not work.
	TimeoutSeconds int
	// MaxTurns is the maximum number of agentic turns the external agent may
	// take — the agent's resolved tool-iteration limit (1-1000), passed by the
	// dispatch site (#904 D4). It is REQUIRED: there is no built-in default
	// (FR-004, no hidden default), so Run refuses a value <= 0 with
	// ErrMaxTurnsRequired instead of silently substituting a cap.
	MaxTurns int

	// CLIPath is the filesystem path to the CLI binary to exec (MAJ-5 /
	// ExecutorConfig.cli_path). When empty, the driver's default binary name is
	// used and resolved via $PATH. An absolute path pins a specific install.
	CLIPath string
	// CLIArgs are pre-parsed extra arguments appended to the driver's own argv
	// (MAJ-5 / ExecutorConfig.cli_args). These are passed to execve literally —
	// the dispatch site tokenises the free-form cli_args string (no shell).
	CLIArgs []string
	// PresetArgs are the person's Settings preset parameters for this CLI,
	// tokenised (r17 §3.7). Each driver appends them after the filtered
	// CLIArgs: the last occurrence of a repeated flag wins, so a person's
	// value beats an agent flag of the same name. The one exception is a
	// model option, dropped when the driver passes the worker's own model
	// (#1880, preset_model.go::filterPresetArgs); nothing else is filtered.
	PresetArgs []string
	// EnvOverrides are additional environment variables merged into Env for the
	// spawned process (MAJ-5 / ExecutorConfig.env_overrides). Omnipus-internal
	// keys (OMNIPUS_*) are never overridable — the driver's env builder rejects
	// override attempts on OMNIPUS_* keys (the base values are preserved) and
	// logs one WARN per offending key.
	EnvOverrides map[string]string

	// Model is the delegate agent's own configured model (ADR-032 fix C). Each
	// driver's buildArgs auto-sets the CLI's model flag from this value when
	// non-empty; an empty value (or, for opencode, a value not shaped like
	// "provider/model") is simply omitted so the CLI falls back to its own
	// configured default rather than being passed a garbage flag value.
	Model string

	// resumeNativeID carries the CLI's own captured native-conversation id into
	// a resumed invocation (FR-043). It is deliberately UNEXPORTED: only a
	// driver's own Resume sets it, from the id it captured during a prior Run's
	// stream — never a caller, and never the fresh-dispatch RunID (which is an
	// Omnipus identifier the CLI has never seen). Empty means a fresh run.
	// This is an in-process field only; no wire type is involved.
	resumeNativeID string
}

// ConnectionTestResult holds the outcome of an ExternalAgentRunner.Test call.
type ConnectionTestResult struct {
	// OK is true when the binary is present, authenticated, and the JSON handshake
	// succeeded without running real work.
	OK bool
	// Message is a human-readable description of the result (success or failure reason).
	Message string
	// CLIVersion is the detected CLI version string, if the handshake succeeded.
	CLIVersion string
	// Reason classifies a failure (missing-binary / handshake-failed /
	// unauthenticated / unknown-cli). Empty (ReasonOK) when OK is true. Lets callers
	// branch on the failure category without parsing Message. Set by TestConnection.
	Reason FailureReason
}

// ExternalAgentRunner is the bidirectional, consent-routed, resumable interface
// for driving an external CLI agent (Claude Code, Codex, opencode) as a sub-agent
// worker inside Omnipus.
//
// Contract (Spec-4 FR-5.1):
//
//  1. Events flow OUT via the channel returned by Run (or returned via Resume).
//     The channel is closed when the run ends (EventKindEnd or EventKindError).
//  2. Permission requests (EventKindPermissionRequest) MUST be routed to the
//     consent layer; the caller uses Decide to route the verdict back.
//     Deny-by-default when no consent handler is registered.
//  3. Runs are resumable via native-conversation resume: after a Run whose CLI
//     stream announced its own session/thread id, Resume continues THAT native
//     conversation. When no such id was captured, Resume refuses visibly rather
//     than silently starting a fresh conversation (FR-043, BDD-05.6).
//  4. Cancel terminates the external process and closes the Events channel.
//  5. Input delivers text to a running agent only where that is possible; a
//     driver that cannot deliver (no live conversation, or no mid-run injection
//     channel) returns a visible error, never a silent success (FR-043, DEL-20).
//  6. Test validates the runner configuration without running real work.
//
// Implementors: the U2 CLI drivers (claude-code, codex, opencode). The FakeRunner
// in this package is for tests only.
type ExternalAgentRunner interface {
	// Run starts the external agent with the given options and returns a read-only
	// channel of RunEvents. The channel is closed when the run ends (either
	// EventKindEnd or EventKindError has been sent). The context governs the run's
	// lifetime; canceling it is equivalent to calling Cancel.
	//
	// An EventKindPermissionRequest event MUST be answered via Decide before the
	// run can continue; the driver blocks the run until a decision arrives or a
	// deny-by-default timeout elapses.
	Run(ctx context.Context, opts RunOptions) (<-chan RunEvent, error)

	// Decide routes a PermissionDecision back to the external agent process in
	// response to a PermissionRequestEvent. It is a no-op if the RequestID does
	// not match any pending request.
	Decide(decision PermissionDecision)

	// Cancel terminates the external agent process immediately. It is idempotent.
	// After Cancel, the Events channel returned by Run is closed.
	Cancel()

	// Input attempts to deliver additional user input text to a running agent.
	// A driver that cannot deliver the text — because there is no live
	// conversation to steer, or because the CLI exposes no mid-run injection
	// channel (true of all three external CLIs: claude -p, codex exec and
	// opencode run) — MUST return a visible error. It MUST NOT silently discard
	// the text and return nil (FR-043, BDD-05.6, DEL-20).
	Input(text string) error

	// Resume continues the CLI's own native conversation captured from a prior
	// Run, identified by the session/thread id the CLI announced on that run's
	// stream. When no such id was captured the driver refuses with a visible error
	// — it MUST NOT start a fresh conversation and report success (FR-043,
	// BDD-05.6). runID is the Omnipus dispatch label for the resumed run, never the
	// CLI's native id.
	//
	// The optional instruction is the new text S to deliver to the resumed
	// native conversation (FR-043: "the new instruction S reaches that same
	// conversation"). It reaches the CLI the same way a fresh Run's prompt does
	// — over the child's stdin, which claude -p / codex exec / opencode run all
	// consume without a positional prompt — so a delivery resume does NOT
	// replay the original prompt. It is variadic (rather than a plain string)
	// so a BARE continuation (`Resume(ctx, runID)`) stays a one-argument call:
	// existing callers and tests did not have to change. A driver that cannot
	// deliver the instruction (no live native conversation to resume) refuses
	// visibly rather than silently dropping it (BDD-05.6, DEL-20).
	Resume(ctx context.Context, runID string, instruction ...string) (<-chan RunEvent, error)

	// Test validates the runner configuration without running real work.
	// It checks: (1) the CLI binary is present on PATH; (2) it is authenticated;
	// (3) a minimal JSON handshake succeeds.
	Test(ctx context.Context) ConnectionTestResult
}

// CurrentOptionsResumer is an ExternalAgentRunner that can continue its native
// conversation under options supplied by the caller. A continuation has to run
// the program and parameters that were just checked and audited (T11 FR-9/10),
// so it cannot reuse the prior Run's options the way Resume does. Every real
// driver implements it. opts carries the new instruction in Input; the driver
// adds the native conversation id and refuses visibly when it has none
// (FR-043).
type CurrentOptionsResumer interface {
	ResumeWith(ctx context.Context, opts RunOptions) (<-chan RunEvent, error)
}

// ErrNoNativeConversation is a driver's resume refusal when its CLI never
// announced a native conversation id (FR-043): the continuation cannot reach
// the conversation and no fresh one is started. Callers select it by
// identity (errors.Is), never by text.
var ErrNoNativeConversation = errors.New("no native conversation id was captured from the prior run")

// ResumeCurrent continues driver's native conversation under opts. Only a test
// double lacks ResumeWith; it gets the plain Resume call.
func ResumeCurrent(ctx context.Context, driver ExternalAgentRunner, opts RunOptions) (<-chan RunEvent, error) {
	if r, ok := driver.(CurrentOptionsResumer); ok {
		return r.ResumeWith(ctx, opts)
	}
	return driver.Resume(ctx, opts.RunID, opts.Input)
}

// NativeConversationReporter is an ExternalAgentRunner that can say whether
// its CLI has announced its own native conversation id yet (#1899). Until it
// has, an interrupt cannot be followed by a Resume of the same conversation, so
// a steering delivery queues the instruction without interrupting and the run
// continues to its natural end. Every real driver implements it.
type NativeConversationReporter interface {
	HasNativeConversation() bool
}

var (
	_ NativeConversationReporter = (*OpencodeDriver)(nil)
	_ NativeConversationReporter = (*ClaudeDriver)(nil)
	_ NativeConversationReporter = (*CodexDriver)(nil)
)

// CanResumeAfterInterrupt reports whether interrupting driver's current run
// can be followed by a Resume of the same native conversation. A driver that
// cannot report readiness keeps the earlier interrupt behaviour: true. Only a
// test double reaches that fallback: NewDriver refuses a production driver
// without NativeConversationReporter.
func CanResumeAfterInterrupt(driver ExternalAgentRunner) bool {
	if r, ok := driver.(NativeConversationReporter); ok {
		return r.HasNativeConversation()
	}
	return true
}

// ErrMaxTurnsRequired is returned by a driver's Run when RunOptions.MaxTurns is
// not a positive turn cap. The dispatch site always passes the agent's resolved
// tool-iteration limit (#904 D4), so a missing cap is a programming error; the
// run is refused rather than given a hidden default (#904 FR-004).
var ErrMaxTurnsRequired = errors.New(
	"RunOptions.MaxTurns must be a positive turn cap (the agent's resolved tool-iteration limit); there is no built-in default")

// validateMaxTurns rejects a non-positive turn cap for the named driver.
func validateMaxTurns(driver string, maxTurns int) error {
	if maxTurns <= 0 {
		return fmt.Errorf("%s driver: %w (got %d)", driver, ErrMaxTurnsRequired, maxTurns)
	}
	return nil
}

// resumeInstruction resolves the optional instruction carried by a variadic
// Resume call (see ExternalAgentRunner.Resume). Zero args, or an explicitly
// empty first arg, is a bare continuation — no new instruction is delivered.
func resumeInstruction(instruction []string) string {
	if len(instruction) == 0 {
		return ""
	}
	return instruction[0]
}
