package tools

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/media"
)

// PreparedToolExecution owns one invocation's context, arguments and registry
// dependencies. The caller prepares it and settles its body result in order.
type PreparedToolExecution struct {
	ctx                   context.Context
	tool                  Tool
	args                  map[string]any
	logArgs               map[string]any
	name, channel, chatID string
	auditLog              *audit.Logger
	mediaStore            media.MediaStore
	picture               *preparedPicture
}

// ToolBodyResult is the private outcome of invoking a prepared body.
type ToolBodyResult struct {
	result   *ToolResult
	picture  *preparedPicture
	duration time.Duration
}

func (b ToolBodyResult) Duration() time.Duration { return b.duration }

// Tool returns the concrete implementation selected at preparation.
func (p *PreparedToolExecution) Tool() Tool { return p.tool }

// PrepareExecution resolves and validates a call without running its body.
func (r *ToolRegistry) PrepareExecution(ctx context.Context, name string, args map[string]any, channel, chatID string) (*PreparedToolExecution, *ToolResult) {
	return r.prepareExecution(ctx, name, args, channel, chatID, false)
}

func (r *ToolRegistry) prepareExecution(ctx context.Context, name string, args map[string]any, channel, chatID string, logImmediately bool) (*PreparedToolExecution, *ToolResult) {
	tool, ok := r.Get(name)
	logArgs := args
	if ok {
		// Rejected secret-shaped inputs never enter the args log below.
		if refusal := ToolArgumentRefusal(tool, args); refusal != nil {
			return nil, refusal
		}
		// r17 SR-3: the log carries the record copy; execution keeps args.
		recorded, err := RecordArguments(tool, args)
		if err != nil {
			return nil, RedactionRefusal(tool, err)
		}
		logArgs = recorded
	}
	logArgs, _ = LogArguments(tool, logArgs)
	if logImmediately {
		logToolStarted(name, logArgs)
	}

	// Capture the registry's injected dependencies once, under a single read
	// lock, so this execution sees a consistent snapshot and neither field
	// races with its setter (SetAuditLogger / SetMediaStore, which both take
	// the write lock). Deliberately one RLock for both, not one each.
	r.mu.RLock()
	auditLog := r.auditLogger
	mediaStore := r.mediaStore
	r.mu.RUnlock()

	if !ok {
		return nil, unknownTool(name)
	}

	args, refusal := prepareArguments(tool, name, args)
	if refusal != nil {
		return nil, refusal
	}

	// Inject channel/chatID into ctx so tools read them via ToolChannel(ctx)/ToolChatID(ctx).
	// Always inject — tools validate what they require.
	ctx = WithToolContext(ctx, channel, chatID)

	return &PreparedToolExecution{ctx: ctx, tool: tool, args: args, name: name,
		channel: channel, chatID: chatID, auditLog: auditLog, mediaStore: mediaStore, logArgs: logArgs}, nil
}

// LogStarted records a prepared call only after the turn reserves its start.
func (p *PreparedToolExecution) LogStarted() { logToolStarted(p.name, p.logArgs) }

func logToolStarted(name string, args any) {
	logger.InfoCF("tool", "Tool execution started", map[string]any{"tool": name, "args": args})
}

// Invoke runs the body and catches a panic in the same goroutine. Parallel
// callers do not pass an asynchronous callback.
func (p *PreparedToolExecution) Invoke(asyncCallback AsyncCallback) ToolBodyResult {
	ctx, name, tool, args := p.ctx, p.name, p.tool, p.args
	// If tool implements AsyncExecutor and callback is provided, use ExecuteAsync.
	// The callback is a call parameter, not mutable state on the tool instance.
	var result *ToolResult
	var picture *preparedPicture
	invoked := false
	start := time.Now()

	func() {
		defer recoverToolExecution(name, &result)
		if p.picture != nil {
			invoked = true
			answer, refusal := p.picture.tool.requestPicture(ctx, args)
			result = refusal
			if answer != nil {
				p.picture.offer(answer)
				picture = p.picture
			}
			return
		}

		if asyncExec, ok := tool.(AsyncExecutor); ok && asyncCallback != nil {
			logger.DebugCF("tool", "Executing async tool via ExecuteAsync",
				map[string]any{
					"tool": name,
				})
			invoked = true
			result = asyncExec.ExecuteAsync(ctx, args, asyncCallback)
		} else if family, ok := tool.(toolExecutor); ok {
			invoked = true
			result = family.ExecuteTool(ctx, tool, args)
		} else {
			invoked = true
			result = tool.Execute(ctx, args)
		}
	}()

	if picture != nil {
		return ToolBodyResult{picture: picture, duration: time.Since(start)}
	}
	// Handle nil result (should not happen, but defensive)
	if result == nil {
		result = &ToolResult{
			ForLLM:  fmt.Sprintf("Tool '%s' returned nil result unexpectedly", name),
			ForUser: fmt.Sprintf("Tool '%s' returned nil result unexpectedly", name),
			IsError: true,
			Err:     fmt.Errorf("nil result from tool"),
		}
	}

	// Own the per-call live fact rather than mutating a tool's reusable result.
	owned := ownExecutionResult(result)
	owned.invoked = invoked
	return ToolBodyResult{result: owned, duration: time.Since(start)}
}

func recoverToolExecution(name string, result **ToolResult) {
	if re := recover(); re != nil {
		text := fmt.Sprintf("Tool '%s' crashed with panic: %v", name, re)
		logger.ErrorCF("tool", "Tool execution panic recovered", map[string]any{
			"tool": name, "panic": fmt.Sprintf("%v", re),
		})
		*result = &ToolResult{ForLLM: text, ForUser: text, IsError: true, Err: fmt.Errorf("panic: %v", re)}
	}
}

// Finish normalizes the body result and records the final registry audit.
func (p *PreparedToolExecution) Finish(body ToolBodyResult) *ToolResult {
	ctx, name, args := p.ctx, p.name, p.args
	auditLog, duration := p.auditLog, body.duration
	finishAt := time.Now()
	if body.picture != nil {
		answer, _ := body.picture.take()
		if answer == nil {
			body.result = ErrorResult(context.Canceled.Error()).WithError(context.Canceled)
		} else {
			body.result = body.picture.finish(answer, true)
		}
		body.result.invoked = true
	}
	result := normalizeToolResult(ctx, body.result, name, p.mediaStore, p.channel, p.chatID)
	duration += time.Since(finishAt)

	// Log based on result type
	if result.IsError {
		logger.ErrorCF("tool", "Tool execution failed",
			map[string]any{
				"tool":     name,
				"duration": duration.Milliseconds(),
				"error":    result.ForLLM,
			})
	} else if result.Async {
		logger.InfoCF("tool", "Tool started (async)",
			map[string]any{
				"tool":     name,
				"duration": duration.Milliseconds(),
			})
	} else {
		logger.InfoCF("tool", "Tool execution completed",
			map[string]any{
				"tool":          name,
				"duration_ms":   duration.Milliseconds(),
				"result_length": len(result.ContentForLLM()),
			})
	}

	// SEC-15: Write structured audit entry for every tool execution.
	// Audit logging is best-effort — errors are logged via slog but never
	// propagate to the caller. The audit logger handles its own degraded-mode
	// recovery internally.
	if auditLog != nil {
		agentID := ToolAgentID(ctx)
		decision := audit.DecisionAllow
		if result.IsError {
			decision = audit.DecisionError
		}
		// UAT 2026-09-13 D-85: carry WHAT the call acted on (path, id,
		// operation, property — the identifying keys only, never content) and
		// which session it ran in, so an auditor can reconstruct which note
		// changed and how, not merely that a tool ran. audit.SalientToolArgs
		// owns the allowlist.
		details := map[string]any{
			"duration_ms": duration.Milliseconds(),
		}
		if salient := audit.SalientToolArgs(name, args); salient != nil {
			details["args"] = salient
		}
		if err := auditLog.Log(&audit.Entry{
			Event:     audit.EventToolCall,
			Decision:  decision,
			AgentID:   agentID,
			SessionID: ToolTranscriptSessionID(ctx),
			Tool:      name,
			Details:   details,
		}); err != nil {
			slog.Error("SEC-15: audit log write failed for tool execution",
				"tool", name, "agent", agentID, "error", err)
		}
	}

	return result
}

// ownExecutionResult separates slices and the values the turn may modify from
// the tool's return value before transferring it across the body boundary.
func ownExecutionResult(result *ToolResult) *ToolResult {
	owned := *result
	owned.Media = slices.Clone(result.Media)
	owned.ArtifactTags = slices.Clone(result.ArtifactTags)
	owned.InspectionImages = slices.Clone(result.InspectionImages)
	for i := range owned.InspectionImages {
		owned.InspectionImages[i].Bytes = slices.Clone(owned.InspectionImages[i].Bytes)
	}
	owned.InspectionPDFs = slices.Clone(result.InspectionPDFs)
	for i := range owned.InspectionPDFs {
		owned.InspectionPDFs[i].Bytes = slices.Clone(owned.InspectionPDFs[i].Bytes)
	}
	if result.CreatedPicture != nil {
		picture := *result.CreatedPicture
		owned.CreatedPicture = &picture
	}
	return &owned
}
