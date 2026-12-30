// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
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

// stripActivityDescriptions consumes only arguments added to this provider
// request. Until live/history transport is contracted, retain no display text
// for these calls, and don't pass it to hooks, validators or tool invocations.
func stripActivityDescriptions(resp *providers.LLMResponse, added map[string]bool) {
	if resp == nil || len(added) == 0 {
		return
	}
	for i, call := range resp.ToolCalls {
		name := call.Name
		if name == "" && call.Function != nil {
			name = call.Function.Name
		}
		if !added[name] {
			continue
		}
		if call.Function != nil {
			fn := *call.Function
			call.Function = &fn
		}
		call = providers.NormalizeToolCall(call)
		if _, present := call.Arguments[activityDescriptionArg]; !present {
			continue
		}
		call.Arguments = maps.Clone(call.Arguments)
		delete(call.Arguments, activityDescriptionArg)
		raw, err := json.Marshal(call.Arguments)
		if err != nil {
			// Never leave the unsanitized raw payload as a second argument source.
			raw = []byte("{}")
		}
		call.Function.Arguments = string(raw)
		resp.ToolCalls[i] = call
	}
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
