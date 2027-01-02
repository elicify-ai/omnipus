// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

const (
	activityDescriptionArg = "activity_description"
	bashDescriptionArg     = "description"
)

// advertiseActivityDescriptions returns request-local definitions and the exact
// model-facing names for which we added an argument (not just made one required).
func advertiseActivityDescriptions(defs []providers.ToolDefinition) ([]providers.ToolDefinition, map[string]bool) {
	var copied []providers.ToolDefinition
	var added map[string]bool
	counts := make(map[string]int, len(defs))
	for _, def := range defs {
		counts[def.Function.Name]++
	}
	for i, def := range defs {
		if def.Type != "function" || counts[def.Function.Name] != 1 {
			continue
		}
		params, addedArg := activityDescriptionSchema(def.Function)
		if params == nil {
			continue
		}
		if copied == nil {
			copied = slices.Clone(defs)
		}
		copied[i].Function.Parameters = params
		if addedArg {
			if added == nil {
				added = make(map[string]bool)
			}
			added[def.Function.Name] = true
		}
	}
	if copied == nil {
		return defs, nil
	}
	return copied, added
}

func activityDescriptionSchema(fn providers.ToolFunctionDefinition) (map[string]any, bool) {
	params := fn.Parameters
	if params["type"] != "object" {
		return nil, false
	}
	// Do not alter schemas with cross-property or whole-object assertions:
	// the extra property could change their meaning or make them unsatisfiable.
	for _, key := range []string{
		"$ref", "$dynamicRef", "$recursiveRef", "allOf", "anyOf", "oneOf", "not", "if", "then", "else",
		"enum", "const", "patternProperties", "propertyNames", "minProperties", "maxProperties",
		"dependencies", "dependentRequired", "dependentSchemas", "unevaluatedProperties",
	} {
		if _, exists := params[key]; exists {
			return nil, false
		}
	}
	if extra, exists := params["additionalProperties"]; exists {
		if _, boolean := extra.(bool); !boolean {
			return nil, false // A schema here defines tool-owned dynamic inputs.
		}
	}
	props, object := params["properties"].(map[string]any)
	if _, exists := params["properties"]; exists && !object {
		return nil, false
	}
	field := activityDescriptionArg
	if fn.Name == "bash" {
		field = bashDescriptionArg
	}
	_, defined := props[field]
	if defined != (fn.Name == "bash") {
		return nil, false
	}

	var required []string
	switch names := params["required"].(type) {
	case nil:
	case []string:
		required = slices.Clone(names)
	case []any:
		for _, item := range names {
			name, ok := item.(string)
			if !ok {
				return nil, false
			}
			required = append(required, name)
		}
	default:
		return nil, false
	}
	if slices.Contains(required, field) {
		return nil, false
	}
	out := maps.Clone(params)
	out["required"] = append(required, field)
	if !defined {
		newProps := make(map[string]any, len(props)+1)
		maps.Copy(newProps, props)
		newProps[field] = map[string]any{"type": "string", "description": "Describe this action briefly."}
		out["properties"] = newProps
	}
	return out, !defined
}

// toolActivityDescriptions belongs to a single response. Its text is keyed by
// occurrence, not tool-call ID (which a provider can reuse).
type toolActivityDescriptions struct {
	response *providers.LLMResponse
	text     map[int]string
}

func (d toolActivityDescriptions) forCall(resp *providers.LLMResponse, index int) string {
	if d.response != resp {
		return ""
	}
	return d.text[index]
}

// afterHook carries labels only across uniquely identifiable, unchanged calls.
// Hooks clone tool calls, so neither pointer identity nor position proves that
// a call survived an insertion, deletion, or reorder.
func (d toolActivityDescriptions) afterHook(before, after *providers.LLMResponse) toolActivityDescriptions {
	var retained toolActivityDescriptions
	if len(d.text) == 0 || d.response != before || before == nil || after == nil {
		return retained
	}
	oldPositions := uniqueToolCallPositions(before.ToolCalls)
	for id, i := range uniqueToolCallPositions(after.ToolCalls) {
		j, ok := oldPositions[id]
		if !ok || j < 0 || i < 0 || d.text[j] == "" || !sameActivityToolCall(before.ToolCalls[j], after.ToolCalls[i]) {
			continue
		}
		if retained.text == nil {
			retained = toolActivityDescriptions{response: after, text: make(map[int]string)}
		}
		retained.text[i] = d.text[j]
	}
	return retained
}

func uniqueToolCallPositions(calls []providers.ToolCall) map[string]int {
	positions := make(map[string]int, len(calls))
	for i, call := range calls {
		if call.ID == "" {
			continue
		}
		if _, exists := positions[call.ID]; exists {
			positions[call.ID] = -1
		} else {
			positions[call.ID] = i
		}
	}
	return positions
}

func sameActivityToolCall(before, after providers.ToolCall) bool {
	if !sameActivityArguments(before.Arguments, after.Arguments) {
		return false
	}
	before.Arguments, after.Arguments = nil, nil
	return reflect.DeepEqual(before, after)
}

func sameActivityArguments(before, after map[string]any) bool {
	// Hook cloning maps an empty argument object to nil.
	return (len(before) == 0 && len(after) == 0) || reflect.DeepEqual(before, after)
}

// retainActivityDescriptionAfterToolHook compares execution inputs, not the
// record copy (whose redaction can hide a change).
func (ex *agentLoopRunTurnToolsExecute) retainActivityDescriptionAfterToolHook(req *ToolCallHookRequest) {
	if ex.activityDescription != "" && (ex.toolName != req.Tool || !sameActivityArguments(ex.toolArgs, req.Arguments)) {
		ex.activityDescription = ""
	}
}

// stripActivityDescriptions removes only the synthetic inputs advertised on
// this request, before hooks and provider history see the response.
func stripActivityDescriptions(resp *providers.LLMResponse, added map[string]bool, cfg *config.Config) toolActivityDescriptions {
	var descriptions toolActivityDescriptions
	if resp == nil || len(added) == 0 {
		return descriptions
	}
	for i, call := range resp.ToolCalls {
		name := call.Name
		if name == "" && call.Function != nil {
			name = call.Function.Name
		}
		if !added[name] {
			continue
		}
		clean, value := stripActivityDescriptionInput(call, name)
		resp.ToolCalls[i] = clean
		if text := sanitizeActivityDescription(value, cfg); text != "" {
			if descriptions.text == nil {
				descriptions.response = resp
				descriptions.text = make(map[int]string)
			}
			descriptions.text[i] = text
		}
	}
	return descriptions
}

func stripActivityDescriptionInput(call providers.ToolCall, name string) (providers.ToolCall, any) {
	// Inspect the raw representation even when a populated argument map would
	// cause NormalizeToolCall to skip decoding it.
	var rawArgs map[string]any
	var rawErr error
	if call.Function != nil && call.Function.Arguments != "" {
		rawArgs, rawErr = common.DecodeToolCallArguments(json.RawMessage(call.Function.Arguments), name)
		if rawErr != nil {
			// The same condition NormalizeToolCall reports: an undecodable
			// payload is about to be replaced by an empty map here, and that
			// must not be silent. The arguments themselves are never logged.
			logger.ErrorCF(
				"agent",
				"tool call arguments reached the activity-description strip undecodable; "+
					"dispatching with no arguments (a provider decode site is bypassing the canonical decoder)",
				map[string]any{"tool": name, "error": rawErr.Error()},
			)
		}
	}
	_, rawHasDescription := rawArgs[activityDescriptionArg]
	_, mapHasDescription := call.Arguments[activityDescriptionArg]
	if !rawHasDescription && !mapHasDescription && rawErr == nil {
		return call, nil
	}

	// Preserve dispatch precedence: a nonempty map wins; only an empty map
	// falls back to raw. Rebuild the raw payload from the cleaned map so it
	// cannot reintroduce metadata or different inputs when the map empties.
	// An undecodable raw payload cannot be proven free of synthetic input.
	args := call.Arguments
	if len(args) == 0 {
		args = rawArgs
	}
	args = maps.Clone(args)
	if args == nil {
		args = make(map[string]any)
	}
	value := args[activityDescriptionArg]
	delete(args, activityDescriptionArg)
	raw, err := json.Marshal(args)
	if err != nil {
		raw = []byte("{}")
	}
	fn := providers.FunctionCall{Name: name}
	if call.Function != nil {
		fn = *call.Function
		if fn.Name == "" {
			fn.Name = name
		}
	}
	fn.Arguments = string(raw)
	call.Name, call.Arguments, call.Function = name, args, &fn
	return call, value
}

func sanitizeActivityDescription(value any, cfg *config.Config) string {
	text, ok := value.(string)
	if !ok || text == "" {
		return ""
	}
	mask := func(s string) string {
		if cfg != nil {
			s = cfg.SensitiveDataReplacer().Replace(s)
		}
		return logger.ScrubSensitiveValues(s)
	}
	text = mask(text)
	text = mask(strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " "))
	const maxRunes = 80
	n := 0
	for i := range text {
		if n == maxRunes {
			return strings.TrimSpace(text[:i])
		}
		n++
	}
	return text
}

func bashDisplayArguments(name string, args map[string]any, cfg *config.Config) map[string]any {
	if name != "bash" {
		return args
	}
	value, present := args[bashDescriptionArg]
	if !present {
		return args
	}
	out := maps.Clone(args)
	delete(out, bashDescriptionArg)
	if text, ok := value.(string); ok {
		if cfg != nil && cfg.Tools.IsFilterSensitiveDataEnabled() {
			text = cfg.SensitiveDataReplacer().Replace(text)
		}
		text = logger.ScrubSensitiveValues(text)
		text = logger.ScrubSensitiveValues(strings.Join(strings.Fields(text), " "))
		if text != "" {
			const maxChars = 80
			runes := []rune(text)
			out[bashDescriptionArg] = string(runes[:min(len(runes), maxChars)])
		}
	}
	return out
}
