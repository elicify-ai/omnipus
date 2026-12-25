package anthropicprovider

import (
	"strings"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// stopReasonSchemaEnforcementFailed ends a reply that did not match the schema
// of a strict tool or of a structured output, on models later than Claude 5.5.
// The SDK has no constant for it (v1.48.0). The request was valid and the reply
// is billed; Anthropic says to discard it, run none of its tool calls and retry
// a limited number of times:
// https://platform.claude.com/docs/en/build-with-claude/structured-outputs/troubleshooting#schema-enforcement-failed
// (fetched 2026-12-25).
const stopReasonSchemaEnforcementFailed anthropic.StopReason = common.StreamCodeSchemaEnforcementFailed

// schemaEnforcementError is the failed attempt for that stop reason. It names
// the tools the reply was calling, never their arguments; outside a stream the
// call that did not match is already left out by the API.
func schemaEnforcementError(resp *anthropic.Message, usage *UsageInfo) error {
	var tools []string
	for _, block := range resp.Content {
		if block.Type == "tool_use" {
			tools = append(tools, block.Name)
		}
	}
	message := "the reply did not match the required format, so it was discarded; none of its tool calls ran"
	if len(tools) > 0 {
		message += " (tools: " + strings.Join(tools, ", ") + ")"
	}
	return &common.StreamProviderError{
		Code: common.StreamCodeSchemaEnforcementFailed, Message: message, Usage: usage,
	}
}
