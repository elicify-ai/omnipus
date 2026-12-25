package protocoltypes

import "encoding/json"

type ToolCall struct {
	ID               string         `json:"id"`
	Type             string         `json:"type,omitempty"`
	Function         *FunctionCall  `json:"function,omitempty"`
	Name             string         `json:"-"`
	Arguments        map[string]any `json:"-"`
	ThoughtSignature string         `json:"-"` // Internal use only
	ExtraContent     *ExtraContent  `json:"extra_content,omitempty"`
}

type ExtraContent struct {
	Google *GoogleExtra `json:"google,omitempty"`
}

type GoogleExtra struct {
	ThoughtSignature string `json:"thought_signature,omitempty"`
}

type FunctionCall struct {
	Name             string `json:"name"`
	Arguments        string `json:"arguments"`
	ThoughtSignature string `json:"thought_signature,omitempty"`
}

type LLMResponse struct {
	Content          string     `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	FinishReason     string     `json:"finish_reason"`
	Usage            *UsageInfo `json:"usage,omitempty"`
	Reasoning        string     `json:"reasoning"`
	// ReasoningDetails is OpenRouter's structured reasoning carrier, kept
	// losslessly (every item byte-for-byte, opaque payloads and identity
	// fields included) for replay to OpenRouter only (effort-levels spec
	// FR-013). Private: never serialised on any public projection.
	ReasoningDetails []ReasoningDetail `json:"-"`
	// ThinkingBlocks carries opaque signed provider blocks for model replay,
	// separate from display reasoning and every public wire projection.
	ThinkingBlocks []string `json:"-"`
	// ReplyBlocks is the whole reply in received order, for the agent to store
	// on the message (Message.ReplyBlocks). In-process only: never serialized.
	// nil when the provider does not record the order.
	ReplyBlocks []ReplyBlock `json:"-"`
	// Diagnostics is a content-free summary of what the provider's stream
	// delivered, for the agent loop's empty-answer warning (provider hotfix
	// H5). In-process only: never serialised, never shown to a user. nil
	// when the provider does not record one.
	Diagnostics *ResponseDiagnostics `json:"-"`
}

// ResponseDiagnostics describes the SHAPE of one provider answer — never
// its content and never a credential — so an empty answer can be told
// apart from a parsing defect after the fact.
type ResponseDiagnostics struct { // not-wire-format: in-process log summary only

	// EventCounts counts each stream event type the provider received.
	EventCounts map[string]int
	// OutputItemTypes lists the output item types the answer was built
	// from, in order.
	OutputItemTypes []string
	// OutputSource names where those items came from: "completed" (the
	// terminal event), "output_item.done", or "none".
	OutputSource string
	// Status and IncompleteReason are the terminal response's own fields.
	Status           string
	IncompleteReason string
}

// ReasoningDetail is one OpenRouter reasoning_details item as the provider
// sent it. It is kept as raw JSON so unknown vendor fields, opaque payloads
// (data), identity fields (id, format, index) and signatures survive
// unchanged (effort-levels spec FR-013, S-30).
type ReasoningDetail = json.RawMessage

// UsageInfo records token counts for one LLM call.
//
// Token accounting convention:
//   - PromptTokens    = UNCACHED input tokens only (new tokens sent to the model).
//   - CacheReadTokens = input tokens served from the provider's KV cache
//     (Anthropic: cache_read_input_tokens; OpenAI: prompt_tokens_details.cached_tokens).
//   - CacheWriteTokens = input tokens written into a new cache entry
//     (Anthropic: cache_creation_input_tokens; OpenAI: not reported, stays 0).
//   - CompletionTokens = output tokens.
//   - TotalTokens = PromptTokens + CacheReadTokens + CacheWriteTokens + CompletionTokens.
//
// Providers that previously collapsed cache tokens into PromptTokens now keep them
// separate. Callers must use TotalTokens for the full usage count; summing
// PromptTokens + CompletionTokens will UNDER-count when caching is active.
type UsageInfo struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// CacheReadTokens holds tokens served from the provider's prompt cache
	// (not re-computed). Populated when the provider reports them; 0 otherwise.
	CacheReadTokens int `json:"cache_read_tokens,omitempty"`
	// CacheWriteTokens holds tokens written into a new cache entry this call.
	// Populated when the provider reports them (Anthropic only); 0 otherwise.
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
	// CacheWrite5mTokens is the 5-minute write count when the provider
	// reported the split. 0 when it did not. When the split is reported,
	// CacheWriteTokens is the sum of this and CacheWrite1hTokens.
	CacheWrite5mTokens int `json:"cache_write_5m_tokens,omitempty"`
	// CacheWrite1hTokens is the 1-hour write count when the provider
	// reported the split. 0 when it did not.
	CacheWrite1hTokens int `json:"cache_write_1h_tokens,omitempty"`
	// ReasoningTokens is the reported reasoning-token count of this call
	// (effort-levels spec FR-024): a subset of CompletionTokens, never added
	// to any total. nil when the provider reported no count; a reported zero
	// is 0.
	ReasoningTokens *int `json:"reasoning_tokens,omitempty"`
}

// CacheControl marks a content block for LLM-side prefix caching.
// Type "ephemeral" is the Anthropic mark. TTL is "5m" or "1h" where that
// host documents a lifetime, and empty when the host has no lifetime mark.
type CacheControl struct {
	Type string `json:"type"`          // "ephemeral"
	TTL  string `json:"ttl,omitempty"` // "5m" or "1h"
}

// ContentBlock represents a structured segment of a system message.
// Adapters that understand SystemParts can use these blocks to set
// per-block cache control (e.g. Anthropic's cache_control: ephemeral).
type ContentBlock struct {
	Type         string        `json:"type"` // "text"
	Text         string        `json:"text"`
	CacheControl *CacheControl `json:"cache_control,omitempty"`
	// Kind says which part of the system prompt this block is. In-process
	// only: never serialized, never archived.
	Kind SystemBlockKind `json:"-"`
}

// SystemBlockKind names what a system block holds. The code that renders the
// block sets it; no reader infers it from the text. The empty kind means "not
// labeled" and must be compared as strictly as SystemBlockInstructions, so a
// forgotten label can never excuse a change.
type SystemBlockKind string

const (
	// SystemBlockInstructions is content rendered once per request series.
	SystemBlockInstructions SystemBlockKind = "instructions"
	// SystemBlockBreadcrumb is the relief breadcrumb, a history projection.
	SystemBlockBreadcrumb SystemBlockKind = "breadcrumb"
	// SystemBlockReliefNotice is the relief notice, a history projection.
	SystemBlockReliefNotice SystemBlockKind = "relief_notice"
)

// ReplayStamp ties a message to the request series that produced it: all
// provider attempts of one turn in one process. The zero value means "not
// stamped"; a message from an earlier turn or rebuilt from the archive has it,
// and its reasoning is never sent again. A stamp is set once, when the message
// joins the series, and never rewritten.
type ReplayStamp struct { // not-wire-format: in-process replay state only
	// Series identifies the request series; "" only on an unstamped message.
	// A turn note carries its series too, and leaves the other fields zero.
	Series string
	// Generation counts the series' boundaries, from 1. Reasoning may be sent
	// only while its generation is the current one.
	Generation int
	// NotReplayable marks a reply whose content was changed when it was
	// stored (redacted or shortened arguments): none of its reasoning may be
	// sent, in any generation.
	NotReplayable bool
}

// ReplyBlockKind names what a ReplyBlock holds.
type ReplyBlockKind string

const (
	ReplyBlockText ReplyBlockKind = "text"
	// ReplyBlockReasoning covers readable and redacted reasoning alike; the
	// payload itself says which one it is.
	ReplyBlockReasoning ReplyBlockKind = "reasoning"
	ReplyBlockToolCall  ReplyBlockKind = "tool_call"
)

// ReplyBlock is one content block of an assistant reply, at its position in
// the order the provider sent it. It holds only strings, so copying a slice of
// blocks copies them completely.
type ReplyBlock struct { // not-wire-format: in-process replay state only
	Kind ReplyBlockKind
	// Text is the text of a ReplyBlockText block.
	Text string
	// Reasoning is the opaque signed payload of a ReplyBlockReasoning block,
	// in the same encoding as an element of Message.ThinkingBlocks.
	Reasoning string
	// ToolCallID, ToolName and ToolArguments (JSON text) describe a
	// ReplyBlockToolCall block. Redacted or shortened arguments replace the
	// original here as well; the original is not kept.
	ToolCallID    string
	ToolName      string
	ToolArguments string
}

// TurnNoteKind names a note the agent adds to a turn's messages as a
// user-role message. "" means the message is not a turn note. A note is never
// treated as the user's own message.
type TurnNoteKind string

const (
	TurnNoteClock      TurnNoteKind = "clock"
	TurnNoteScratchpad TurnNoteKind = "scratchpad"
	TurnNoteGoalRubric TurnNoteKind = "goal_rubric"
	TurnNoteManifest   TurnNoteKind = "manifest"
)

// ReasoningBindingError reports that a provider refused a request because a
// replayed reasoning block is bound to a different conversation. It wraps the
// provider's own error, so status, failover reason and message stay those of
// Err. Find it with errors.As.
type ReasoningBindingError struct {
	Err error
}

func (e *ReasoningBindingError) Error() string {
	if e == nil || e.Err == nil {
		return "replayed reasoning refused by the provider"
	}
	return e.Err.Error()
}

func (e *ReasoningBindingError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type Message struct {
	// Volatile marks the single request-only note after history. Adapters never
	// serialize this flag and put cache boundaries before it.
	Volatile         bool     `json:"-"`
	Role             string   `json:"role"`
	Content          string   `json:"content"`
	Media            []string `json:"media,omitempty"`
	ReasoningContent string   `json:"reasoning_content,omitempty"`
	ThinkingBlocks   []string `json:"-"` // opaque signed blocks; private model history only
	// ReasoningDetails is the private OpenRouter reasoning carrier of an
	// assistant message (FR-013): replayed only to the OpenRouter route,
	// never to another provider and never on a default marshal.
	ReasoningDetails []ReasoningDetail `json:"-"`
	SystemParts      []ContentBlock    `json:"system_parts,omitempty"` // structured system blocks for cache-aware adapters
	ToolCalls        []ToolCall        `json:"tool_calls,omitempty"`
	ToolCallID       string            `json:"tool_call_id,omitempty"`
	// Replay, ReplyBlocks and TurnNote are in-process state of the running
	// turn: never serialized, never archived, never part of a request as such.
	Replay ReplayStamp `json:"-"`
	// ReplyBlocks is an assistant reply as stored, in received order: the one
	// source for sending that reply back. Content, ToolCalls and
	// ThinkingBlocks are views of it. nil = no ordered reply is known, and the
	// message is sent as text and tool calls without reasoning. Never edit the
	// blocks of a stored message; replace the slice on a copy.
	ReplyBlocks []ReplyBlock `json:"-"`
	TurnNote    TurnNoteKind `json:"-"`
}

type ToolDefinition struct {
	Type     string                 `json:"type"`
	Function ToolFunctionDefinition `json:"function"`
}

type ToolFunctionDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}
