# Steering — Implementation Specification

**Amended 2026-10-06 (founder):** Stop click 1 / Esc 1 / `/stop` stops **this chat's current turn only** and opens a **3 s window**. A second Stop / Esc / `/stop` within that window stops **this chat and its whole helper tree**; `/cancel` does that immediately. **No separate button or offer.** `/stop-redirect <instruction>` stops this chat's turn and continues **this chat** with the instruction, in **any root or helper chat**. Same semantics on web, CLI and channels. Plain Stop leaves background shells running; a second Stop / Esc within 3 s, or `/cancel`, kills them. Agent delegate `stop` / `stop_all` is unchanged (one helper's turn / its tree). Authority: founder decision, 2026-10-06. **[External-worker qualification, U5b 2026-10-09]:** the "any root or helper chat" redirect scope is native-engine behaviour; an external-CLI (subagent_3p) helper chat refuses `/stop-redirect` (`not_steerable`) and steers by interrupt + native-conversation resume, not tool-boundary injection (FR-043).

## Amended 2026-10-06 — founder decision

Steering text is input, **not a Stop**: a mid-turn message continues the current turn. Both people and agents use `AgentLoop.StopSession`, polite now / force at 3 s / detach 3 s after force; no agent `cancel_grace` or public `hard` option.

Delegated input becomes delivered only after exact text/identity is durably in the transcript; a failed write stays queued with a visible error. At the finishing boundary, input before the actual terminal/outbox commit continues the same generation; input after it starts the next round, even if old-final publication failed. Provider text alone is not completion. A helper final reaches its parent once, poll OR wake; stopped parent holds it unconsumed, the tree-scope stop supersedes queued wakes.

One message route/record for every sender (planned transcript-as-record direction), waiting-message reboot reconstruction, aggregate 256 KiB cap, ledger compaction and live failed-descendant-stop retry are **deferred to #1198 (founder 2026-10-06)**. These guides' old queue/drop/API descriptions are historical source sketches, not a claim of current release conformance. Unrelated implementation disagreements are for team-lead. Authority: [The sub-agent control plane: stop, redirect, receipts, owner-question relay, restart resume](../architecture/ADR-20260928-sub-agent-control-plane.md)::D2/D4/D5 and [Steering commands: no person question](../architecture/ADR-20261004-steering-commands-no-person-question.md)::C1; R1 commit-boundary ruling.

## Amended 2026-12-31 — tool calls in one model response (#2486)

[Tool calls sent together](../specs/2486-tool-calls-together.md) supersedes the requirement that every call run alone. Native chats and native helpers can overlap eligible, independent calls from one model response. Admission and result settlement remain in response order. The flow and checkpoint 2 below describe that boundary; the original queue and API sketches remain historical.

## Problem

When the agent is running (executing a chain of tool calls), the user has no way to redirect it. They must wait for the full cycle to complete before sending a new message. This creates a poor experience when the agent takes a wrong direction — the user watches it waste time on tools that are no longer relevant.

## Solution

Steering introduces a **message queue** that external callers can push into at any time. The agent loop polls this queue at well-defined checkpoints. When a steering message is found, the agent:

1. Stops admitting further calls at the steering checkpoint, lets calls already running finish, and closes unresolved calls that have not started as skipped.
2. Processes the running calls' results in response order, then injects the user's message into the conversation context.
3. Calls the model again with the updated context.

The new instruction can reach the model in the current turn. It does not have to wait for the full turn to end.

## Architecture Overview

```mermaid
graph TD
    subgraph External Callers
        TG[Telegram]
        DC[Discord]
        SL[Slack]
    end

    subgraph AgentLoop
        BUS[MessageBus]
        DRAIN[drainBusToSteering goroutine]
        SQ[steeringQueue]
        RLI[runLLMIteration]
        TE[Tool Execution Loop]
        LLM[LLM Call]
    end

    TG -->|PublishInbound| BUS
    DC -->|PublishInbound| BUS
    SL -->|PublishInbound| BUS

    BUS -->|ConsumeInbound while busy| DRAIN
    DRAIN -->|Steer| SQ

    RLI -->|1. initial poll| SQ
    TE -->|2. poll after each tool| SQ

    SQ -->|pendingMessages| RLI
    RLI -->|inject into context| LLM
```

### Bus drain mechanism

Channels (Telegram, Discord, etc.) publish messages to the `MessageBus` via `PublishInbound`. Without additional wiring, these messages would sit in the bus buffer until the current `processMessage` finishes — meaning steering would never work for real users.

The solution: when `Run()` starts processing a message, it spawns a **drain goroutine** (`drainBusToSteering`) that keeps consuming from the bus and calling `Steer()`. When `processMessage` returns, the drain is canceled and normal consumption resumes.

```mermaid
sequenceDiagram
    participant Bus
    participant Run
    participant Drain
    participant AgentLoop

    Run->>Bus: ConsumeInbound() → msg
    Run->>Drain: spawn drainBusToSteering(ctx)
    Run->>Run: processMessage(msg)

    Note over Drain: running concurrently

    Bus-->>Drain: ConsumeInbound() → newMsg
    Drain->>AgentLoop: al.transcribeAudioInMessage(ctx, newMsg)
    Drain->>AgentLoop: Steer(providers.Message{Content: newMsg.Content})

    Run->>Run: processMessage returns
    Run->>Drain: cancel context
    Note over Drain: exits
```

## Data Structures

### steeringQueue

A thread-safe FIFO queue, private to the `agent` package.

| Field | Type | Description |
|-------|------|-------------|
| `mu` | `sync.Mutex` | Protects all access to `queue` and `mode` |
| `queue` | `[]providers.Message` | Pending steering messages |
| `mode` | `SteeringMode` | Dequeue strategy |

**Methods:**

| Method | Description |
|--------|-------------|
| `push(msg) error` | Appends a message to the queue. Returns an error if the queue is full (`MaxQueueSize`) |
| `dequeue() []Message` | Removes and returns messages according to `mode`. Returns `nil` if empty |
| `len() int` | Returns the current queue length |
| `setMode(mode)` | Updates the dequeue strategy |
| `getMode() SteeringMode` | Returns the current mode |

### SteeringMode

| Value | Constant | Behavior |
|-------|----------|----------|
| `"one-at-a-time"` | `SteeringOneAtATime` | `dequeue()` returns only the **first** message. Remaining messages stay in the queue for subsequent polls. |
| `"all"` | `SteeringAll` | `dequeue()` drains the **entire** queue and returns all messages at once. |

Default: `"one-at-a-time"`.

### processOptions extension

A new field was added to `processOptions`:

| Field | Type | Description |
|-------|------|-------------|
| `SkipInitialSteeringPoll` | `bool` | When `true`, the initial steering poll at loop start is skipped. Used by `Continue()` to avoid double-dequeuing. |

## Public API on AgentLoop

| Method | Signature | Description |
|--------|-----------|-------------|
| `Steer` | `Steer(msg providers.Message) error` | Enqueues a steering message. Returns an error if the queue is full or not initialized. Thread-safe, can be called from any goroutine. |
| `SteeringMode` | `SteeringMode() SteeringMode` | Returns the current dequeue mode. |
| `SetSteeringMode` | `SetSteeringMode(mode SteeringMode)` | Changes the dequeue mode at runtime. |
| `Continue` | `Continue(ctx, sessionKey, channel, chatID) (string, error)` | Resumes an idle agent using pending steering messages. Returns `""` if queue is empty. |

## Integration into the Agent Loop

### Where steering is wired

The steering queue lives as a field on `AgentLoop`:

```
AgentLoop
  ├── bus
  ├── cfg
  ├── registry
  ├── steering  *steeringQueue   ← new
  ├── ...
```

It is initialized in `NewAgentLoop` from `cfg.Agents.Defaults.SteeringMode`.

### Detailed flow through runLLMIteration

```mermaid
sequenceDiagram
    participant User
    participant AgentLoop
    participant runLLMIteration
    participant ToolExecution
    participant LLM

    User->>AgentLoop: Steer(message)
    Note over AgentLoop: steeringQueue.push(message)

    Note over runLLMIteration: ── iteration starts ──

    runLLMIteration->>AgentLoop: dequeueSteeringMessages()<br/>[initial poll]
    AgentLoop-->>runLLMIteration: [] (empty, or messages)

    alt pendingMessages not empty
        runLLMIteration->>runLLMIteration: inject into messages[]<br/>save to session
    end

    runLLMIteration->>LLM: Chat(messages, tools)
    LLM-->>runLLMIteration: response with toolCalls[0..N]

    loop until response is settled or steering is applied
        ToolExecution->>AgentLoop: Check Stop and pending input before a start
        Note over ToolExecution: Stop fences new starts.<br/>Pending input alone does not skip the first call.
        alt Eligible independent call, no barrier
            ToolExecution->>ToolExecution: Admit and start; other bodies may be running
        else Ordered call, approval, pending input or end of response
            ToolExecution->>ToolExecution: Settle earlier running calls in response order
            ToolExecution->>AgentLoop: Check for steering at the settlement boundary
            alt Steering found
                ToolExecution->>ToolExecution: Skip only the calls that have not started
                ToolExecution-->>runLLMIteration: Continue with the new instruction
            else More work and no stop or park
                ToolExecution->>ToolExecution: Handle the next call under its normal rules
            end
        end
    end

    Note over runLLMIteration: ── loop back to iteration start ──
```

### Polling checkpoints

| # | Location | When | Purpose |
|---|----------|------|---------|
| 1 | Top of `runLLMIteration`, before first LLM call | Once, at loop entry | Catch messages enqueued while the agent was still setting up context |
| 2 | Before starts and after ordered settlement | Check Stop before each start. From the second call onward, check for pending steering before admitting another call, and process steering after settling the running calls in order. | Do not start more calls once steering is taken. Keep the results of calls already running and skip only calls that have not started. The first call is not skipped for pending steering alone; Stop can still prevent it. |

### What happens to skipped tools

Suppose two fetches are already running and a file write has not started. If a steering message arrives, both fetches settle in response order and the write is skipped. The model receives one skip result for the unstarted write:

```json
{
  "role": "tool",
  "content": "Skipped due to queued user message.",
  "tool_call_id": "<original_call_id>"
}
```

These results are recorded in response order with their original call IDs. The model can tell which actions did not run before responding to the new instruction.

### Loop condition change

The iteration loop condition was changed from:

```go
for iteration < agent.MaxIterations
```

to:

```go
for iteration < agent.MaxIterations || len(pendingMessages) > 0
```

This allows **one extra iteration** when steering arrives right at the max iteration boundary, ensuring the steering message is always processed.

### Tool execution: independent work, ordered results

The original design moved from unrestricted parallel execution to one call at a time so steering could stop the rest of the response. #2486 keeps that control at admission and settlement while allowing eligible call bodies to overlap. An ordered call waits for earlier results and runs alone. For example, when a new message arrives during a search and an email call has not started, the email can be skipped. Steering does not undo actions a call already performed.

The existing permissions, approval waits and turn limits still apply. Calls with missing or repeated IDs use the serial path for the whole response, and verifier turns stay serial. Calls that depend on the same authorized path stay in order within one response; file-change locks protect that path across chats. Hard-link aliases are not covered by this path-based ordering.

Stop is separate from steering. A hard cut does not wait for a tool body. If the turn already claimed an end write, the cut joins that write in order, waiting at most **3 s from the hard cut**. A time limit without Stop keeps results already finished and available for settlement, closes unfinished running calls as cancelled and skips calls that have not started. Stop can instead win the cut; a result not yet shown can be cancelled even if the body finished. See [Exits and terminal receipts](../specs/2486-tool-calls-together.md#exits-and-terminal-receipts) for ownership, saving errors and picture accounting.

## The Continue() method

`Continue` handles the case where the agent is **idle** (its last message was from the assistant) and the user has enqueued steering messages in the meantime.

```mermaid
flowchart TD
    A[Continue called] --> B{dequeueSteeringMessages}
    B -->|empty| C["return ('', nil)"]
    B -->|messages found| D[Combine message contents]
    D --> E["runAgentLoop with<br/>SkipInitialSteeringPoll: true"]
    E --> F[Return response]
```

**Why `SkipInitialSteeringPoll: true`?** Because `Continue` already dequeued the messages itself. Without this flag, `runLLMIteration` would poll again at the start and find nothing (the queue is already empty), or worse, double-process if new messages arrived in the meantime.

## Configuration

```json
{
  "agents": {
    "defaults": {
      "steering_mode": "one-at-a-time"
    }
  }
}
```

| Field | Type | Default | Env var |
|-------|------|---------|---------|
| `steering_mode` | `string` | `"one-at-a-time"` | `OMNIPUS_AGENTS_DEFAULTS_STEERING_MODE` |


## Design decisions and trade-offs

| Decision | Rationale |
|----------|-----------|
| Ordered admission and settlement; independent bodies may overlap | A steering message fences new work at a checkpoint. Started calls can settle in order before the next model request; ordered calls still run alone. |
| Polling-based (not channel/signal) | Keeps the implementation simple. No need for `select` or signal channels. The polling cost is negligible (mutex lock + slice length check). |
| `one-at-a-time` as default | Gives the model a chance to react to each steering message individually. More predictable behavior than dumping all messages at once. |
| Skipped tools get explicit error results | The LLM protocol requires a tool result for every tool call in the assistant message. Omitting them would cause API errors. The skip message also informs the model about what was not done. |
| `Continue()` uses `SkipInitialSteeringPoll` | Prevents race conditions and double-dequeuing when resuming an idle agent. |
| Queue stored on `AgentLoop`, not `AgentInstance` | Steering is a loop-level concern (it affects the iteration flow), not a per-agent concern. All agents share the same steering queue since `processMessage` is sequential. |
| Bus drain goroutine in `Run()` | Channels (Telegram, Discord, etc.) publish to the bus via `PublishInbound`. Without the drain, messages would queue in the bus channel buffer and only be consumed after `processMessage` returns — defeating the purpose of steering. The drain goroutine bridges the gap by consuming new bus messages and calling `Steer()` while the agent is busy. |
| Audio transcription before steering | The drain goroutine calls `al.transcribeAudioInMessage(ctx, msg)` before steering, so voice messages are converted to text before the agent sees them. If transcription fails, the error is silently discarded and the original message is steered as-is. |
| `MaxQueueSize = 10` | Prevents unbounded memory growth if a user sends many messages while the agent is busy. Excess messages are dropped with a warning. |
