package providers

import (
	"context"
	"errors"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/protocoltypes"
)

type (
	ToolCall               = protocoltypes.ToolCall
	FunctionCall           = protocoltypes.FunctionCall
	LLMResponse            = protocoltypes.LLMResponse
	ResponseDiagnostics    = protocoltypes.ResponseDiagnostics
	UsageInfo              = protocoltypes.UsageInfo
	Message                = protocoltypes.Message
	ToolDefinition         = protocoltypes.ToolDefinition
	ToolFunctionDefinition = protocoltypes.ToolFunctionDefinition
	ExtraContent           = protocoltypes.ExtraContent
	GoogleExtra            = protocoltypes.GoogleExtra
	ContentBlock           = protocoltypes.ContentBlock
	ToolCallProgress       = protocoltypes.ToolCallProgress
	OnToolCallProgress     = protocoltypes.OnToolCallProgress
	CacheControl           = protocoltypes.CacheControl
)

type LLMProvider interface {
	Chat(
		ctx context.Context,
		messages []Message,
		tools []ToolDefinition,
		model string,
		options map[string]any,
	) (*LLMResponse, error)
	GetDefaultModel() string
}

type StatefulProvider interface {
	LLMProvider
	Close()
}

// StreamingProvider is an optional interface for providers that support token streaming.
// onChunk receives the accumulated text so far (not individual deltas).
// The returned LLMResponse is the same complete response for compatibility with tool-call handling.
//
// onProgress is a PER-CALL parameter, deliberately not a setter on the
// provider (ADR-059 D1). AgentInstance.Provider is a single shared pointer
// used concurrently by every turn running on THAT agent — parallel
// delegations to the same target, and a self-delegating sub-turn alongside its
// parent, all reach the same value. (A cross-agent delegation does not: per
// ADR-032 the sub-turn runs as the target agent, whose provider is a different
// object.) A SetProgressHandler-style capability would therefore be
// last-writer-wins wherever the pointer IS shared: two concurrent delegations
// would silently report each other's progress, which is worse than reporting
// none. Passing it down the call stack keeps it bound to the one request that
// asked for it.
//
// Both callbacks may be nil; a nil onProgress means the caller does not want
// tool-argument progress and costs the provider nothing.
type StreamingProvider interface {
	ChatStream(
		ctx context.Context,
		messages []Message,
		tools []ToolDefinition,
		model string,
		options map[string]any,
		onChunk func(accumulated string),
		onProgress OnToolCallProgress,
	) (*LLMResponse, error)
}

// NativeSearchCapable is an optional interface for providers that support
// built-in web search during LLM inference (e.g. OpenAI web_search_preview,
// xAI Grok search). When the active provider implements this interface and
// returns true, the agent loop can hide the client-side web_search tool to
// avoid duplicate search surfaces and use the provider's native search instead.
type NativeSearchCapable interface {
	SupportsNativeSearch() bool
}

// FailoverReason classifies why an LLM request failed for fallback decisions.
type FailoverReason string

const (
	FailoverAuth            FailoverReason = "auth"
	FailoverRateLimit       FailoverReason = "rate_limit"
	FailoverBilling         FailoverReason = "billing"
	FailoverPlanUsedUp      FailoverReason = "plan_used_up" // common.IsPlanUsedUp: one call, then the next candidate
	FailoverTimeout         FailoverReason = "timeout"
	FailoverFormat          FailoverReason = "format"
	FailoverBadModel        FailoverReason = "bad_model"
	FailoverContextOverflow FailoverReason = "context_overflow"
	FailoverOverloaded      FailoverReason = "overloaded"
	FailoverUnknown         FailoverReason = "unknown"
)

// FailoverError wraps an LLM provider error with classification metadata.
type FailoverError struct {
	Reason   FailoverReason
	Provider string
	Model    string
	Status   int
	Wrapped  error
}

func (e *FailoverError) Error() string {
	return fmt.Sprintf("failover(%s): provider=%s model=%s status=%d: %v",
		e.Reason, e.Provider, e.Model, e.Status, e.Wrapped)
}

func (e *FailoverError) Unwrap() error {
	return e.Wrapped
}

// IsRetriable returns true if this error should trigger fallback to next candidate.
// Non-retriable: context overflow (compaction recovers it) and a
// content-policy refusal (a decision about the content, never routed around
// through another provider). A bad_model — the provider says the model was
// not found or not offered (founder decision 2026-10-24, Q70) — falls back to
// the next candidate like any other retriable failure: with a backup
// configured the backup answers, and with no backup, or when every candidate
// is rejected this way, the chain stays terminal bad_model. Any other
// provider rejection (format, HTTP 400) also moves to the next candidate
// (founder ruling 2026-12-04: a provider error must not block the configured
// fallback).
//
// A content-policy refusal stops the chain whatever reason it was filed
// under (review round 3): OpenRouter sends its guardrail block as HTTP 403,
// which a status-only reading would call an auth failure.
func (e *FailoverError) IsRetriable() bool {
	if e.Reason == FailoverContextOverflow {
		return false
	}
	return !IsContentPolicyRefusal(e.Wrapped)
}

// IsContentPolicyRefusal reports whether a rejection is a content-policy
// refusal: a stream error of that kind, or an HTTP error whose structured
// code/type or message names it (common.IsContentPolicyRejection — the
// rule the user's message shares). The agent asks it too, so no recovery
// path (the image-rejection guidance) turns a refusal into another outcome.
func IsContentPolicyRefusal(err error) bool {
	if err == nil {
		return false
	}
	var spe *common.StreamProviderError
	if errors.As(err, &spe) {
		return spe.Kind() == common.StreamErrorContentPolicy
	}
	var pe *common.ProviderError
	if !errors.As(err, &pe) {
		return false
	}
	return common.IsContentPolicyRejection(pe.Status, pe.Body)
}

// ModelConfig holds primary model and fallback list.
type ModelConfig struct {
	Primary   string
	Fallbacks []string
}
