package anthropicprovider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/effortdialect"
	"github.com/elicify-ai/omnipus/pkg/providers/protocoltypes"
)

type (
	ToolCall               = protocoltypes.ToolCall
	FunctionCall           = protocoltypes.FunctionCall
	LLMResponse            = protocoltypes.LLMResponse
	UsageInfo              = protocoltypes.UsageInfo
	Message                = protocoltypes.Message
	ToolDefinition         = protocoltypes.ToolDefinition
	ToolFunctionDefinition = protocoltypes.ToolFunctionDefinition
)

const (
	defaultBaseURL      = "https://api.anthropic.com"
	anthropicBetaHeader = "oauth-2025-04-20"
)

type Provider struct {
	client             *anthropic.Client
	tokenSource        func() (string, error)
	baseURL            string
	providerID         string        // catalog identity, preserved when api_base points at a proxy
	streamStallTimeout time.Duration // streaming silence limit; 0 = common.DefaultStreamStallTimeout
	// requestTimeout is the client-level request timeout; explicitRequestTimeout
	// is the operator's request_timeout (issue #1485), zero when the shipped
	// default applies. Only an explicit value is a hard ceiling on a
	// non-streaming call that carries a longer deadline.
	requestTimeout         time.Duration
	explicitRequestTimeout time.Duration

	// streamHTTPClient is the streaming request's HTTP client: the default
	// transport plus a response-header CONNECTION guard (issue #1306 — with
	// no turn timeout, a provider that accepts the request but never sends
	// headers must still fail, retryably). It bounds only the wait for
	// headers; the stream body is governed by the stall watcher alone. Nil
	// for a provider built around a caller-supplied client
	// (NewProviderWithClient), which owns its own transport.
	streamHTTPClient *http.Client
}

// newStreamHTTPClient builds the guarded streaming client.
func newStreamHTTPClient(headerTimeout time.Duration) *http.Client {
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	transport.ResponseHeaderTimeout = headerTimeout
	common.GuardTransport(transport)
	return &http.Client{Transport: transport}
}

// WithConnectionGuardTimeout overrides the streaming response-header guard
// (default common.DefaultRequestTimeout). A non-positive value is ignored.
func (p *Provider) WithConnectionGuardTimeout(d time.Duration) *Provider {
	if d > 0 && p.streamHTTPClient != nil {
		p.streamHTTPClient = newStreamHTTPClient(d)
	}
	return p
}

// defaultRequestTimeout is the shipped request timeout (a var so tests can
// shorten it).
var defaultRequestTimeout = common.DefaultRequestTimeout //nolint:gochecknoglobals // test seam

func NewProvider(token string) *Provider {
	return NewProviderWithBaseURL(token, "")
}

func NewProviderWithBaseURL(token, apiBase string, timeoutSeconds ...int) *Provider {
	baseURL := normalizeBaseURL(apiBase)
	timeout := defaultRequestTimeout
	var explicit time.Duration
	if len(timeoutSeconds) > 0 && timeoutSeconds[0] > 0 {
		timeout = time.Duration(timeoutSeconds[0]) * time.Second
		explicit = timeout
	}
	opts := []option.RequestOption{
		option.WithAuthToken(""),
		option.WithAPIKey(token),
		option.WithRequestTimeout(timeout),
		option.WithBaseURL(baseURL),
		// D13: the chain owns every retry decision (§7.4's in-chain
		// rate-limit loop reads the provider's own retry-after fact). An
		// SDK-internal retry would double-attack a rate-limited candidate
		// and hide the boundary error whose headers carry the retry-after
		// fact — so the SDK's default 2 retries are disabled here and the
		// boundary error reaches the chain verbatim.
		option.WithMaxRetries(0),
	}
	// Hosted edition: the non-streaming client dials through the provider
	// endpoint guard too (common/endpoint_guard.go); nil elsewhere.
	if guarded := common.GuardedHTTPClient(); guarded != nil {
		opts = append(opts, option.WithHTTPClient(guarded))
	}
	client := anthropic.NewClient(opts...)
	return &Provider{
		client:                 &client,
		baseURL:                baseURL,
		streamHTTPClient:       newStreamHTTPClient(timeout),
		requestTimeout:         timeout,
		explicitRequestTimeout: explicit,
	}
}

// ExplicitRequestTimeout implements providers.RequestTimeoutReporter: the
// operator's request_timeout, or zero when the shipped default applies.
func (p *Provider) ExplicitRequestTimeout() time.Duration { return p.explicitRequestTimeout }

// deadlineGovernsRequest reports whether a non-streaming call should be
// bounded by ctx alone (issue #1485): no explicit request_timeout, and the
// caller granted a deadline longer than the client-level default. The
// fallback chain's size-scaled per-attempt limit must not be undercut by the
// shipped 120 s default.
func (p *Provider) deadlineGovernsRequest(ctx context.Context) bool {
	if p.explicitRequestTimeout > 0 || p.requestTimeout <= 0 {
		return false
	}
	deadline, ok := ctx.Deadline()
	return ok && time.Until(deadline) > p.requestTimeout
}

// NewProviderWithTimeout preserves the factory's canonical Messages endpoint
// while the SDK uses its root (it adds v1/messages itself).
func NewProviderWithTimeout(token, apiBase string, timeoutSeconds int) *Provider {
	p := NewProviderWithBaseURL(token, apiBase, timeoutSeconds)
	p.baseURL = strings.TrimRight(p.baseURL, "/") + "/v1"
	return p
}

// effortProviderID is the provider this client answers for in the effort
// record: the configured catalog row, else the native Anthropic API.
func (p *Provider) effortProviderID() string {
	if p.providerID != "" {
		return p.providerID
	}
	return "anthropic"
}

// WithProviderID pins documented dialect selection to the configured catalog
// row, even when an operator routes it through a private base URL.
func (p *Provider) WithProviderID(id string) *Provider { p.providerID = id; return p }

// WithStreamStallTimeout sets the streaming silence limit on this provider
// (founder decision 2026-09-14): a ChatStream call receiving no events of any
// kind for this long is aborted with common.ErrStreamStalled. Non-positive
// falls back to common.DefaultStreamStallTimeout. NOT a wall-clock limit — a
// stream that keeps delivering, however slowly, is never cut.
func (p *Provider) WithStreamStallTimeout(d time.Duration) *Provider {
	if d > 0 {
		p.streamStallTimeout = d
	}
	return p
}

// effectiveStreamStallTimeout resolves the silence limit for this provider.
func (p *Provider) effectiveStreamStallTimeout() time.Duration {
	if p.streamStallTimeout > 0 {
		return p.streamStallTimeout
	}
	return common.DefaultStreamStallTimeout
}

func NewProviderWithClient(client *anthropic.Client) *Provider {
	return &Provider{
		client:  client,
		baseURL: defaultBaseURL,
	}
}

func NewProviderWithTokenSource(token string, tokenSource func() (string, error)) *Provider {
	return NewProviderWithTokenSourceAndBaseURL(token, tokenSource, "")
}

func NewProviderWithTokenSourceAndBaseURL(token string, tokenSource func() (string, error), apiBase string) *Provider {
	p := NewProviderWithBaseURL(token, apiBase)
	p.tokenSource = tokenSource
	return p
}

func (p *Provider) Chat(
	ctx context.Context,
	messages []Message,
	tools []ToolDefinition,
	model string,
	options map[string]any,
) (*LLMResponse, error) {
	params, opts, err := p.prepareRequest(messages, tools, model, options)
	if err != nil {
		return nil, err
	}

	// OAuth/setup-tokens require streaming; API keys use non-streaming.
	if p.tokenSource != nil {
		return p.chatStreaming(ctx, params, opts)
	}

	boundary := sdkErrorBoundary{baseURL: p.baseURL}
	opts = append(opts, option.WithMiddleware(boundary.middleware))
	if p.deadlineGovernsRequest(ctx) {
		// Issue #1485: zero disables the client-level default for this one
		// call; the longer ctx deadline bounds it instead.
		opts = append(opts, option.WithRequestTimeout(0))
	}
	resp, err := p.client.Messages.New(ctx, params, opts...)
	if err = boundary.wrap(err); err != nil {
		return nil, fmt.Errorf("claude API call: %w", err)
	}

	return parseCompletedResponse(resp)
}

// ChatStream implements providers.StreamingProvider.
//
// Before this existed the Provider did not satisfy StreamingProvider at all,
// so the agent loop's type assertion failed and EVERY Anthropic-backed call
// — including delegated sub-turns — went down the non-streaming path. That
// made the whole response a black box: no partial text, no tool-argument
// progress, nothing to distinguish a model still working from one that had
// hung. Delegated workers were killed on that ambiguity.
func (p *Provider) ChatStream(
	ctx context.Context,
	messages []Message,
	tools []ToolDefinition,
	model string,
	options map[string]any,
	onChunk func(accumulated string),
	onProgress protocoltypes.OnToolCallProgress,
) (*LLMResponse, error) {
	params, opts, err := p.prepareRequest(messages, tools, model, options)
	if err != nil {
		return nil, err
	}

	return p.streamWithCallbacks(ctx, params, opts, onChunk, onProgress)
}

// prepareRequest builds the request body and its options: OAuth auth when a
// token source is set, the native thinking-replay rule (thinking_binding.go)
// and one anthropic-beta header carrying every beta the request needs.
func (p *Provider) prepareRequest(
	messages []Message,
	tools []ToolDefinition,
	model string,
	options map[string]any,
) (anthropic.MessageNewParams, []option.RequestOption, error) {
	var opts []option.RequestOption
	var betas []string
	if p.tokenSource != nil {
		tok, err := p.tokenSource()
		if err != nil {
			return anthropic.MessageNewParams{}, nil, fmt.Errorf("refreshing token: %w", err)
		}
		opts = append(opts, option.WithAuthToken(tok), option.WithAPIKey(""))
		betas = append(betas, anthropicBetaHeader)
	}

	bind := p.bindsThinking(model)
	source, earlier := messages, 0
	if bind {
		source, earlier = withoutEarlierTurnThinking(messages)
	}
	params, err := buildParams(source, tools, model, options)
	if err != nil {
		return anthropic.MessageNewParams{}, nil, err
	}
	if bind {
		beta, withheld, reason := bindReplayedThinking(&params, options)
		betas = append(betas, beta)
		logLeftOutThinking(model, earlier, withheld, reason)
	}
	effortdialect.ReportProvider(options, p.effortProviderID())
	p.markCache(&params, source, model)
	// Added, never set: a client built with its own anthropic-beta values
	// (NewProviderWithClient) keeps them; the API accepts repeated headers.
	for _, b := range betas {
		if b != "" {
			opts = append(opts, option.WithHeaderAdd("anthropic-beta", b))
		}
	}
	return params, opts, nil
}

func (p *Provider) chatStreaming(
	ctx context.Context,
	params anthropic.MessageNewParams,
	opts []option.RequestOption,
) (*LLMResponse, error) {
	return p.streamWithCallbacks(ctx, params, opts, nil, nil)
}

// streamWithCallbacks consumes the SSE stream, accumulating into a Message
// exactly as before, and additionally reports forward progress.
//
// Progress is derived from the ACCUMULATED message after each event rather
// than by decoding delta union types. That keeps this robust across SDK
// revisions: whatever shape the deltas take, the accumulated content blocks
// are the same ones parseResponse already reads.
//
// Silence check (founder decision 2026-09-14): a stream that delivers no
// BYTE for p's silence limit is aborted with common.ErrStreamStalled. The
// clock re-arms on every byte read off the response body (middleware below),
// not on parsed events — the SDK swallows Anthropic's keep-alive pings
// internally (Stream.Next's "ping" case), so event-level arming would
// misread a ping-only stream as silent.
func (p *Provider) streamWithCallbacks(
	ctx context.Context,
	params anthropic.MessageNewParams,
	opts []option.RequestOption,
	onChunk func(accumulated string),
	onProgress protocoltypes.OnToolCallProgress,
) (response *LLMResponse, err error) {
	stall := p.effectiveStreamStallTimeout()

	// stallArmer hands the monitor's arm fn to the body-wrapping middleware
	// without an ordering dependency: the middleware runs inside
	// NewStreaming, before the monitor exists, so the cell is filled
	// immediately after the stream is created and every subsequent Read
	// re-arms the clock. Reads that race the fill simply skip one arm.
	var armer stallBodyArmer
	boundary := sdkErrorBoundary{baseURL: p.baseURL}
	streamOpts := append(append([]option.RequestOption{}, opts...), option.WithRequestTimeout(0), option.WithMiddleware(boundary.middleware))
	if p.streamHTTPClient != nil {
		streamOpts = append(append([]option.RequestOption{}, streamOpts...), option.WithHTTPClient(p.streamHTTPClient))
	}
	if stall > 0 {
		streamOpts = append(append([]option.RequestOption{}, streamOpts...),
			option.WithMiddleware(func(req *http.Request, next func(*http.Request) (*http.Response, error)) (*http.Response, error) {
				resp, nextErr := next(req)
				if nextErr != nil || resp == nil || resp.Body == nil {
					return resp, nextErr
				}
				// Method value, bound to &armer: reads made before the monitor
				// exists find armer.arm nil and skip; every later read re-arms.
				resp.Body = &armReader{ReadCloser: resp.Body, onByte: armer.onByte}
				return resp, nil
			}))
	}

	stream := p.client.Messages.NewStreaming(ctx, params, streamOpts...)
	defer stream.Close()

	var watch *common.StreamStallWatch
	if stall > 0 {
		watch = common.WatchStreamStall(ctx, func() { _ = stream.Close() }, stall)
		defer watch.Stop()
		armer.set(watch.Arm)
	}

	var msg anthropic.Message
	var openingUsage *anthropic.Usage
	defer func() { err = failedStreamUsage(err, &msg, openingUsage) }()
	var lastTextLen int
	var lastReasoningLen int
	lastArgsLen := map[int]int{}

	sawStop := false
	for stream.Next() {
		event := stream.Current()
		// message_stop ends a streamed message; a bare "message" event is a
		// complete non-streamed message delivered through the same decoder.
		if event.Type == "message_stop" || event.Type == "message" {
			sawStop = true
		}
		if err := msg.Accumulate(event); err != nil {
			// message_stop re-encodes the whole message, which fails on a tool
			// call this stop reason left half-written. Usage is added on exit.
			if msg.StopReason == stopReasonSchemaEnforcementFailed {
				return nil, schemaEnforcementError(nil, err)
			}
			return nil, common.WithEndpointHost(fmt.Errorf("claude streaming accumulate: %w", err), p.baseURL)
		}
		if event.Type == "message_start" {
			u := msg.Usage
			openingUsage = &u
		}
		if onChunk == nil && onProgress == nil {
			continue
		}

		// One pass to measure, then emit — so TotalArgsBytes is the true
		// total across all blocks rather than a running partial.
		var text strings.Builder
		argsLen := make(map[int]int, len(msg.Content))
		names := make(map[int]string, len(msg.Content))
		totalArgs := 0
		reasoning := 0
		for i, block := range msg.Content {
			// Read the union's DIRECT fields, never the As*() accessors.
			//
			// AsText()/AsToolUse() re-unmarshal from ContentBlockUnion.JSON.raw,
			// and raw is only populated at content_block_start and re-marshalled
			// at content_block_stop — the deltas in between mutate the direct
			// fields and never touch raw. Using the accessors therefore reports
			// text="" and Input="{}" (2 bytes) for the entire lifetime of a
			// block, then everything at once when it closes.
			//
			// That is exactly the blackout this callback exists to eliminate: a
			// 45-second, 40 KB tool argument would emit one 2-byte event at the
			// start and nothing again until it was already finished. Verified
			// empirically against anthropic-sdk-go v1.48.0.
			switch block.Type {
			case "text":
				text.WriteString(block.Text)
			case "tool_use":
				n := len(block.Input)
				argsLen[i] = n
				names[i] = block.Name
				totalArgs += n
			case "thinking":
				// Extended thinking counts as progress (founder decision
				// 2026-09-14): minutes of thinking with no text or tool
				// bytes must not read as a hung call. Length only.
				reasoning += len(block.Thinking)
			case "redacted_thinking":
				reasoning += len(block.Data)
			}
		}

		// Emit ONLY on growth, never on shrink. The agent loop's streaming
		// consumer computes its delta as accumulated[len(lastChunk):]
		// (loop.go), which panics with slice-out-of-range if a later
		// accumulated value is shorter than an earlier one. Accumulate()
		// should only ever grow the text, but a block reorder, a
		// replacement, or a future SDK revision changing those semantics
		// would otherwise crash the turn rather than degrade.
		if onChunk != nil && text.Len() > lastTextLen {
			lastTextLen = text.Len()
			onChunk(text.String())
		}
		if onProgress != nil {
			// Same growth-only rule as text and arguments.
			if reasoning > lastReasoningLen {
				lastReasoningLen = reasoning
				protocoltypes.SafeInvoke(onProgress, protocoltypes.ToolCallProgress{
					Index:          protocoltypes.ReasoningProgressIndex,
					TotalArgsBytes: totalArgs,
					ReasoningBytes: reasoning,
				})
			}
			for i, n := range argsLen {
				if n <= lastArgsLen[i] {
					continue
				}
				lastArgsLen[i] = n
				// SafeInvoke: this runs synchronously in the stream loop, so a
				// panicking consumer would otherwise kill the turn (AC-06).
				protocoltypes.SafeInvoke(onProgress, protocoltypes.ToolCallProgress{
					Index:          i,
					Name:           names[i],
					ArgsBytes:      n,
					TotalArgsBytes: totalArgs,
					ReasoningBytes: reasoning,
				})
			}
		}
	}
	if err := stream.Err(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		// Fired() (set by our own monitor just before it closes the stream)
		// is what distinguishes our abort of a fully silent stream from a
		// genuine server-side drop, which surfaces as the same read error.
		if watch.Fired() {
			return nil, common.WithEndpointHost(common.NewStallError(stall), p.baseURL)
		}
		return nil, boundary.wrap(common.WithEndpointHost(fmt.Errorf("claude API call: %w", streamEventError(err)), p.baseURL))
	}
	if err := boundary.wrap(nil); err != nil {
		return nil, err
	}
	// A stream that ends without message_stop was cut off (the connection was
	// closed under it): what accumulated is not an answer and a tool call that
	// was coming never arrived (issue #1278 sweep). An `error` event is already
	// surfaced by stream.Err() above.
	// A compatible endpoint that omits message_stop but delivered the final
	// message_delta (which carries stop_reason) did finish; only a stream with
	// neither was cut off (R2-S1-05).
	if !sawStop && msg.StopReason == "" {
		return nil, &common.StreamProviderError{Code: "incomplete_stream", Message: "the stream ended before message_stop"}
	}

	restoreOpeningUsage(&msg, openingUsage)
	return parseCompletedResponse(&msg)
}

// stallBodyArmer is the late-bound cell connecting the stall monitor's re-arm
// function to the response-body middleware (see streamWithCallbacks).
type stallBodyArmer struct {
	mu  sync.Mutex
	arm func()
}

func (a *stallBodyArmer) set(arm func()) {
	a.mu.Lock()
	a.arm = arm
	a.mu.Unlock()
}

// onByte re-arms the silence clock. Called after every successful Read of the
// response body; safe concurrently with set.
func (a *stallBodyArmer) onByte() {
	a.mu.Lock()
	arm := a.arm
	a.mu.Unlock()
	if arm != nil {
		arm()
	}
}

// armReader wraps the response body so every byte delivered re-arms the stall
// monitor — pings, comments, and events alike.
type armReader struct {
	io.ReadCloser
	onByte func()
}

func (r *armReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 && r.onByte != nil {
		r.onByte()
	}
	return n, err
}

func (p *Provider) GetDefaultModel() string {
	return "claude-sonnet-4.6"
}

func (p *Provider) BaseURL() string {
	return p.baseURL
}

func buildParams(
	messages []Message,
	tools []ToolDefinition,
	model string,
	options map[string]any,
) (anthropic.MessageNewParams, error) {
	var system []anthropic.TextBlockParam
	var anthropicMessages []anthropic.MessageParam

	for _, msg := range messages {
		switch msg.Role {
		case "system":
			// Prefer structured SystemParts for per-block cache_control.
			// This enables LLM-side KV cache reuse: the static block's prefix
			// hash stays stable across requests while dynamic parts change freely.
			if len(msg.SystemParts) > 0 {
				for _, part := range msg.SystemParts {
					block := anthropic.TextBlockParam{Text: part.Text}
					system = append(system, block)
				}
			} else {
				system = append(system, anthropic.TextBlockParam{Text: msg.Content})
			}
		case "user":
			if msg.ToolCallID != "" {
				anthropicMessages = appendToolResult(anthropicMessages, anthropicToolResult(msg))
			} else {
				anthropicMessages = append(anthropicMessages,
					anthropic.NewUserMessage(anthropicUserContent(msg)...),
				)
			}
		case "assistant":
			if len(msg.ToolCalls) > 0 || len(msg.ThinkingBlocks) > 0 {
				blocks, replayErr := replayThinkingBlocks(msg.ThinkingBlocks)
				if replayErr != nil {
					return anthropic.MessageNewParams{}, replayErr
				}
				if msg.Content != "" {
					blocks = append(blocks, anthropic.NewTextBlock(msg.Content))
				}
				for _, tc := range msg.ToolCalls {
					name := tc.Name
					if name == "" && tc.Function != nil {
						name = tc.Function.Name
					}
					if name == "" {
						return anthropic.MessageNewParams{}, fmt.Errorf("stored tool call has no function name")
					}
					args := tc.Arguments
					if args == nil && tc.Function != nil && tc.Function.Arguments != "" {
						decoded, decodeErr := common.DecodeToolCallArguments(json.RawMessage(tc.Function.Arguments), name)
						if decodeErr != nil {
							return anthropic.MessageNewParams{}, decodeErr
						}
						args = decoded
					}
					if args == nil {
						args = map[string]any{}
					}
					blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, args, name))
				}
				anthropicMessages = append(anthropicMessages, anthropic.NewAssistantMessage(blocks...))
			} else {
				anthropicMessages = append(anthropicMessages,
					anthropic.NewAssistantMessage(anthropic.NewTextBlock(msg.Content)),
				)
			}
		case "tool":
			anthropicMessages = appendToolResult(anthropicMessages, anthropicToolResult(msg))
		}
	}

	maxTokens := int64(4096)
	if mt, ok := common.AsInt(options["max_tokens"]); ok {
		maxTokens = int64(mt)
	}

	params := anthropic.MessageNewParams{
		Model:     model,
		Messages:  anthropicMessages,
		MaxTokens: maxTokens,
	}

	if len(system) > 0 {
		params.System = system
	}

	if temp, ok := options["temperature"].(float64); ok {
		params.Temperature = anthropic.Float(temp)
	}

	if len(tools) > 0 {
		params.Tools = translateTools(tools)
	}

	effortdialect.Report(options, applyEffort(&params, messages, effortdialect.Requested(options)))

	return params, nil
}

// applyEffort encodes the resolved effort value on the Anthropic Messages
// wire (effort-levels spec FR-012, FR-014, S-17, S-18, S-90):
//
//   - a level: thinking {type: adaptive} + output_config {effort: level};
//   - On: thinking {type: adaptive} with no output_config (the provider
//     picks the depth); Off: thinking {type: disabled};
//   - enabling effort clears a set temperature, including on a follow-up
//     where the continuation guard withholds thinking; no display is sent;
//   - Provider default ("") sends neither. A model that rejects temperature
//     (samplingRejectedModel) never receives it, whatever the effort setting.
//
// Continuation guard (FR-014): when the value would ENABLE reasoning and the
// current tool loop holds an assistant tool call without its own thinking
// blocks, nothing is sent (reason continuation). The temperature clear happens
// before that return, so a temperature cleared for the turn stays cleared.
// An explicit disable is kept on every request of the loop.
func applyEffort(params *anthropic.MessageNewParams, messages []Message, v string) effortdialect.Sent {
	if samplingRejectedModel(params.Model) {
		omitTemperature(params, "model_rejects_temperature")
	}
	if v == "" {
		return effortdialect.Sent{}
	}
	if v == effortdialect.ValueOff || v == effortdialect.ValueNone {
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfDisabled: &anthropic.ThinkingConfigDisabledParam{}}
		return effortdialect.Sent{Value: v}
	}
	omitTemperature(params, "thinking_enabled")
	if currentLoopLacksThinkingBlocks(messages) {
		return effortdialect.Sent{Reason: effortdialect.ReasonContinuation}
	}
	params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{}}
	if v != effortdialect.ValueOn {
		params.OutputConfig = anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(v)}
	}
	return effortdialect.Sent{Value: v}
}

// omitTemperature drops a configured temperature and logs that once, at debug,
// naming the model. A later call in the same request finds the field already
// clear and does not log again.
func omitTemperature(params *anthropic.MessageNewParams, reason string) {
	if !params.Temperature.Valid() {
		return
	}
	logger.DebugCF("anthropic", "configured temperature omitted from the request", map[string]any{
		"model":  params.Model,
		"reason": reason,
	})
	params.Temperature = anthropic.MessageNewParams{}.Temperature
}

// currentLoopLacksThinkingBlocks reports whether the current tool loop (the
// messages after the last real user message) holds an assistant tool call
// that carries no thinking blocks of this route. The request-only volatile
// note the loop appends after history is not a user turn and does not end
// the loop.
func currentLoopLacksThinkingBlocks(messages []Message) bool {
	start := 0
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role == "user" && m.ToolCallID == "" && !m.Volatile {
			start = i + 1
			break
		}
	}
	for _, m := range messages[start:] {
		if m.Role == "assistant" && len(m.ToolCalls) > 0 && len(m.ThinkingBlocks) == 0 {
			return true
		}
	}
	return false
}

func anthropicToolResult(msg Message) anthropic.ContentBlockParamUnion {
	if len(msg.Media) == 0 {
		return anthropic.NewToolResultBlock(msg.ToolCallID, msg.Content, false)
	}
	content := []anthropic.ToolResultBlockParamContentUnion{{OfText: &anthropic.TextBlockParam{Text: msg.Content}}}
	unsupported, unsupportedFormat, malformed := 0, 0, 0
	for _, dataURL := range msg.Media {
		if protocoltypes.IsPDFDataURL(dataURL) {
			// FR-18: a tool PDF travels as a document inside its tool_result,
			// in media order; malformed data is a visible note.
			if doc := anthropicPDFDocument(dataURL); doc != nil {
				content = append(content, anthropic.ToolResultBlockParamContentUnion{OfDocument: doc})
			} else {
				content = append(content, anthropic.ToolResultBlockParamContentUnion{OfText: &anthropic.TextBlockParam{Text: protocoltypes.PDFMalformedNote}})
			}
			continue
		}
		if !strings.HasPrefix(dataURL, "data:image/") {
			unsupported++
			continue
		}
		payload := strings.TrimPrefix(dataURL, "data:")
		meta, data, ok := strings.Cut(payload, ",")
		if !ok || !strings.HasSuffix(meta, ";base64") || data == "" {
			malformed++
			continue
		}
		mediaType, _, _ := strings.Cut(meta, ";")
		switch mediaType {
		case "image/jpeg", "image/png", "image/gif", "image/webp":
		default:
			unsupportedFormat++
			continue
		}
		if _, err := base64.StdEncoding.DecodeString(data); err != nil {
			malformed++
			continue
		}
		content = append(content, anthropic.ToolResultBlockParamContentUnion{OfImage: &anthropic.ImageBlockParam{Source: anthropic.ImageBlockParamSourceUnion{OfBase64: &anthropic.Base64ImageSourceParam{Data: data, MediaType: anthropic.Base64ImageSourceMediaType(mediaType)}}}})
	}
	if unsupported > 0 || unsupportedFormat > 0 || malformed > 0 {
		parts := make([]string, 0, 3)
		if unsupported > 0 {
			parts = append(parts, fmt.Sprintf("unsupported media type (%d)", unsupported))
		}
		if malformed > 0 {
			parts = append(parts, fmt.Sprintf("malformed image data (%d)", malformed))
		}
		if unsupportedFormat > 0 {
			parts = append(parts, fmt.Sprintf("unsupported image format (%d)", unsupportedFormat))
		}
		warning := "[Tool-result media omitted for Anthropic: " + strings.Join(parts, ", ") + ". Re-read the attachment in a supported image format.]"
		content = append(content, anthropic.ToolResultBlockParamContentUnion{OfText: &anthropic.TextBlockParam{Text: warning}})
		logger.WarnCF("anthropic", "tool-result media omitted", map[string]any{
			"unsupported_media_type_count":   unsupported,
			"unsupported_image_format_count": unsupportedFormat,
			"malformed_image_data_count":     malformed,
		})
	}
	return anthropic.ContentBlockParamUnion{OfToolResult: &anthropic.ToolResultBlockParam{ToolUseID: msg.ToolCallID, Content: content}}
}

func translateTools(tools []ToolDefinition) []anthropic.ToolUnionParam {
	result := make([]anthropic.ToolUnionParam, 0, len(tools))
	for _, t := range tools {
		tool := anthropic.ToolParam{
			Name: t.Function.Name,
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: t.Function.Parameters["properties"],
			},
		}
		if desc := t.Function.Description; desc != "" {
			tool.Description = anthropic.String(desc)
		}
		tool.InputSchema.ExtraFields = make(map[string]any)
		for key, value := range t.Function.Parameters {
			if key != "type" && key != "properties" && key != "required" {
				tool.InputSchema.ExtraFields[key] = value
			}
		}
		if req, ok := t.Function.Parameters["required"].([]string); ok {
			tool.InputSchema.Required = append([]string(nil), req...)
		}
		if req, ok := t.Function.Parameters["required"].([]any); ok {
			required := make([]string, 0, len(req))
			for _, r := range req {
				if s, ok := r.(string); ok {
					required = append(required, s)
				}
			}
			tool.InputSchema.Required = required
		}
		result = append(result, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return result
}

func parseCompletedResponse(resp *anthropic.Message) (*LLMResponse, error) {
	parsed, err := parseResponse(resp)
	if err != nil {
		return nil, err
	}
	if validationErr := common.ValidateCompletedToolCalls("anthropic", string(resp.StopReason), resp.StopReason == anthropic.StopReasonToolUse, parsed.ToolCalls, parsed.Usage); validationErr != nil {
		return nil, validationErr
	}
	return parsed, nil
}

func parseResponse(resp *anthropic.Message) (*LLMResponse, error) {
	var content strings.Builder
	var reasoning strings.Builder
	var toolCalls []ToolCall
	var thinkingBlocks []string

	var usage *UsageInfo
	if hasMessageUsage(resp) {
		var usageErr error
		usage, usageErr = messageUsage(resp)
		if usageErr != nil {
			return nil, usageErr
		}
	}

	logDroppedThinking(resp)
	// Before the blocks are read: a call cut short here is this failure, not a
	// tool-arguments one.
	if resp.StopReason == stopReasonSchemaEnforcementFailed {
		return nil, schemaEnforcementError(usage, nil)
	}
	for _, block := range resp.Content {
		switch block.Type {
		case "thinking":
			reasoning.WriteString(block.Thinking)
			fallthrough
		case "redacted_thinking":
			replay, replayErr := signedThinkingBlock(block)
			if replayErr != nil {
				return nil, replayErr
			}
			thinkingBlocks = append(thinkingBlocks, replay)
		case "text":
			tb := block.AsText()
			content.WriteString(tb.Text)
		case "tool_use":
			tu := block.AsToolUse()
			args, err := common.DecodeToolCallArguments(tu.Input, tu.Name)
			if err != nil {
				// The refused attempt's stop reason and billed usage are
				// both already in hand at this scope — attach them so the
				// caller's classifier (and cost accounting) sees real
				// evidence instead of having to guess from the fragment
				// alone (ADR-087 D3.9 / D5 / D7). resp.StopReason's raw
				// string spelling ("max_tokens") already matches the
				// normalised spelling AttachToolArgumentsEvidence looks
				// for, so it is passed through unmapped.
				return nil, common.AttachToolArgumentsEvidence(err, string(resp.StopReason), usage)
			}
			toolCalls = append(toolCalls, ToolCall{
				ID:        tu.ID,
				Name:      tu.Name,
				Arguments: args,
			})
		}
	}

	finishReason := "stop"
	switch resp.StopReason {
	case anthropic.StopReasonToolUse:
		finishReason = "tool_calls"
	case anthropic.StopReasonMaxTokens:
		finishReason = "length"
	case anthropic.StopReasonEndTurn:
		finishReason = "stop"
	case anthropic.StopReasonStopSequence:
		finishReason = "stop"
	case anthropic.StopReasonPauseTurn:
		// Long-running turn (e.g. server-side tool use) paused mid-flight;
		// the caller is expected to continue with the same request. This is
		// NOT a completed turn, so it must not be coerced to "stop".
		finishReason = "pause_turn"
	case anthropic.StopReasonRefusal:
		// Model declined to generate content for safety reasons; treat like
		// the other providers' content-policy rejection (bedrock uses the
		// same "content_filter" value for its analogous case).
		finishReason = "content_filter"
	}

	return &LLMResponse{
		Content:        content.String(),
		Reasoning:      reasoning.String(),
		ThinkingBlocks: thinkingBlocks,
		ToolCalls:      toolCalls,
		FinishReason:   finishReason,
		Usage:          usage,
	}, nil
}

func normalizeBaseURL(apiBase string) string {
	base := strings.TrimSpace(apiBase)
	if base == "" {
		return defaultBaseURL
	}

	base = strings.TrimRight(base, "/")
	if before, ok := strings.CutSuffix(base, "/v1"); ok {
		base = before
	}
	if base == "" {
		return defaultBaseURL
	}

	return base
}
