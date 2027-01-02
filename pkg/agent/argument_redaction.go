// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/utils"
)

// admittedToolCall is valueFreeRefusedToolCall plus the r17 SR-3 redaction
// step, run once per call in recordToolCalls. It returns the execution call
// (real arguments, kept only for execution), the record copy every record,
// log, event and frame carries, and a refusal. A redaction failure refuses
// the call before anything is written (fail closed): the arguments are
// dropped from the call exactly like a value-free refusal.
func admittedToolCall(registry *tools.ToolRegistry, call providers.ToolCall, cfg *config.Config) (providers.ToolCall, map[string]any, *tools.ToolResult) {
	call, refusal := valueFreeRefusedToolCall(registry, call)
	if refusal != nil {
		return call, call.Arguments, refusal
	}
	name := registry.UnsanitizeToolName(call.Name)
	tool, exists := registry.Get(name)
	if !exists {
		return call, call.Arguments, nil
	}
	recorded, err := tools.RecordArguments(tool, call.Arguments)
	if err != nil {
		return withoutArguments(call), map[string]any{}, tools.RedactionRefusal(tool, err)
	}
	return call, bashDisplayArguments(name, recorded, cfg), nil
}

// withoutArguments keeps call identity and removes every argument value.
func withoutArguments(call providers.ToolCall) providers.ToolCall {
	call.Arguments = map[string]any{}
	if call.Function != nil {
		function := *call.Function
		function.Arguments = "{}"
		call.Function = &function
	}
	return call
}

// recordArgsAfterHook re-derives the record copy when a BeforeTool hook
// replaced the execution arguments, with the same tool step and the same
// fail-closed refusal. Tools without the step record the arguments as given.
func (ex *agentLoopRunTurnToolsExecute) recordArgsAfterHook() *tools.ToolResult {
	ex.recordArgs = ex.toolArgs
	tool, exists := ex.rx.rr.rq.ri.rf.rt.ts.agent.Tools.Get(ex.toolName)
	if !exists {
		return nil
	}
	recorded, err := tools.RecordArguments(tool, ex.toolArgs)
	if err != nil {
		ex.recordArgs = map[string]any{}
		return tools.RedactionRefusal(tool, err)
	}
	ex.recordArgs = bashDisplayArguments(ex.toolName, recorded, ex.rx.rr.rq.ri.cfg)
	return nil
}

// toolCallLogPreview is the start of the arguments for the "Tool call" log
// line. recordJSON is the record copy as JSON. A tool that names arguments
// the log may not carry gets them replaced first (tools.LogArguments); when
// that copy can't be written as JSON the line carries no arguments.
func (ex *agentLoopRunTurnToolsExecute) toolCallLogPreview(recordJSON []byte) string {
	const previewLength = 200
	tool, exists := ex.rx.rr.rq.ri.rf.rt.ts.agent.Tools.Get(ex.toolName)
	if !exists {
		return utils.Truncate(string(recordJSON), previewLength)
	}
	shown, changed := tools.LogArguments(tool, ex.recordArgs)
	if !changed {
		return utils.Truncate(string(recordJSON), previewLength)
	}
	shownJSON, err := json.Marshal(shown)
	if err != nil {
		logger.WarnCF("agent", "failed to marshal tool args for preview",
			map[string]any{"tool": ex.toolName, "error": err.Error()})
		return "{}"
	}
	return utils.Truncate(string(shownJSON), previewLength)
}
