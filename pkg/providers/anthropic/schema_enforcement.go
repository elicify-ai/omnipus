package anthropicprovider

import (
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

// schemaEnforcementError is the failed attempt for that stop reason. It names no
// tool: the API leaves out the call that did not match, so a call still in the
// reply is not the one at fault. readErr, when set, is why the rest of the
// reply could not be read; it is kept because it can have another cause. Text
// that was already streamed is not taken back: the chat can keep it.
func schemaEnforcementError(usage *UsageInfo, readErr error) error {
	message := "the reply did not match the required format; none of its tool calls ran and it is not added to the agent's conversation history, but text already shown can stay in the chat"
	if readErr != nil {
		message += "; reading the reply also failed: " + readErr.Error()
	}
	return &common.StreamProviderError{
		Code: common.StreamCodeSchemaEnforcementFailed, Message: message, Usage: usage,
	}
}
