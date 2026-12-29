package openai_compat

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/providers/effortdialect"
	"github.com/elicify-ai/omnipus/pkg/providers/promptcache"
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
	ExtraContent           = protocoltypes.ExtraContent
	GoogleExtra            = protocoltypes.GoogleExtra
	ReasoningDetail        = protocoltypes.ReasoningDetail
)

type Provider struct {
	apiKey             string
	apiBase            string
	providerID         string // catalog id, including when api_base is overridden
	maxTokensField     string // Field name for max tokens (e.g., "max_completion_tokens" for o1/glm models)
	httpClient         *http.Client
	extraBody          map[string]any // Additional fields to inject into request body
	streamStallTimeout time.Duration  // streaming silence limit; 0 = common.DefaultStreamStallTimeout
	// explicitRequestTimeout is the operator's request_timeout (issue #1485);
	// zero when the shipped default applies. Only an explicit value is a
	// hard ceiling on a non-streaming call that carries a longer deadline.
	explicitRequestTimeout time.Duration

	// streamTransportOnce/streamTransport hold the streaming client's
	// transport: the request client's transport plus a response-header
	// connection guard (see streamingTransport). Built once so streaming
	// calls keep sharing a connection pool.
	streamTransportOnce sync.Once
	streamTransport     http.RoundTripper
}

type Option func(*Provider)

func WithProviderID(id string) Option {
	return func(p *Provider) { p.providerID = id }
}

const defaultRequestTimeout = common.DefaultRequestTimeout

func WithMaxTokensField(maxTokensField string) Option {
	return func(p *Provider) {
		p.maxTokensField = maxTokensField
	}
}

func WithRequestTimeout(timeout time.Duration) Option {
	return func(p *Provider) {
		if timeout > 0 {
			p.httpClient.Timeout = timeout
			p.explicitRequestTimeout = timeout
		}
	}
}

func WithExtraBody(extraBody map[string]any) Option {
	return func(p *Provider) {
		p.extraBody = extraBody
	}
}

// WithStreamStallTimeout sets the streaming silence limit (founder decision
// 2026-09-14): a ChatStream call receiving no bytes of any kind for this long
// is aborted with common.ErrStreamStalled. Non-positive falls back to
// common.DefaultStreamStallTimeout. NOT a wall-clock limit — a stream that
// keeps delivering, however slowly, is never cut.
func WithStreamStallTimeout(d time.Duration) Option {
	return func(p *Provider) {
		if d > 0 {
			p.streamStallTimeout = d
		}
	}
}

// effectiveStreamStallTimeout resolves the silence limit for this provider.
func (p *Provider) effectiveStreamStallTimeout() time.Duration {
	if p.streamStallTimeout > 0 {
		return p.streamStallTimeout
	}
	return common.DefaultStreamStallTimeout
}

func NewProvider(apiKey, apiBase, proxy string, opts ...Option) (*Provider, error) {
	httpClient, err := common.NewHTTPClient(proxy)
	if err != nil {
		return nil, fmt.Errorf("openai_compat: %w", err)
	}
	p := &Provider{
		apiKey:     apiKey,
		apiBase:    strings.TrimRight(apiBase, "/"),
		httpClient: httpClient,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}

	return p, nil
}

func NewProviderWithMaxTokensFieldAndTimeout(
	apiKey, apiBase, proxy, maxTokensField string,
	requestTimeoutSeconds int,
) (*Provider, error) {
	return NewProvider(
		apiKey,
		apiBase,
		proxy,
		WithMaxTokensField(maxTokensField),
		WithRequestTimeout(time.Duration(requestTimeoutSeconds)*time.Second),
	)
}

// buildRequestBody constructs the common request body for Chat and ChatStream.
func (p *Provider) buildRequestBody(
	messages []Message, tools []ToolDefinition, model string, options map[string]any,
) map[string]any {
	// Only the OpenRouter route replays the private reasoning_details
	// carrier (effort-levels spec FR-013, S-33).
	openRouter := strings.EqualFold(p.providerID, "openrouter")
	serialize, serializeCached := common.SerializeMessages, common.SerializeCacheMessages
	if openRouter {
		serialize, serializeCached = common.SerializeOpenRouterMessages, common.SerializeOpenRouterCacheMessages
	}
	requestBody := map[string]any{
		"model":    model,
		"messages": serialize(messages),
	}

	// When fallback uses a different provider (e.g. DeepSeek), that provider must not inject web_search_preview.
	nativeSearch, _ := options["native_search"].(bool)
	nativeSearch = nativeSearch && isNativeSearchHost(p.apiBase)
	if len(tools) > 0 || nativeSearch {
		requestBody["tools"] = buildToolsList(tools, nativeSearch)
		requestBody["tool_choice"] = "auto"
	}

	if maxTokens, ok := common.AsInt(options["max_tokens"]); ok {
		fieldName := p.maxTokensField
		if fieldName == "" {
			lowerModel := strings.ToLower(model)
			if strings.Contains(lowerModel, "glm") || strings.Contains(lowerModel, "o1") ||
				strings.Contains(lowerModel, "gpt-5") {
				fieldName = "max_completion_tokens"
			} else {
				fieldName = "max_tokens"
			}
		}
		requestBody[fieldName] = maxTokens
	}

	if temperature, ok := common.AsFloat(options["temperature"]); ok {
		lowerModel := strings.ToLower(model)
		if strings.Contains(lowerModel, "kimi") && strings.Contains(lowerModel, "k2") {
			requestBody["temperature"] = 1.0
		} else {
			requestBody["temperature"] = temperature
		}
	}

	if seed, ok := common.AsInt(options["seed"]); ok {
		requestBody["seed"] = seed
	}

	transport := p.cacheTransport(model)
	if transport.SendEphemeralCacheControl {
		requestBody["messages"] = serializeCached(messages)
	}
	if sessionID, _ := options["prompt_cache_key"].(string); sessionID != "" {
		if transport.SendPromptCacheKey {
			requestBody["prompt_cache_key"] = sessionID
		}
		if transport.SendBodySessionID {
			requestBody["session_id"] = sessionID
		}
	}

	// Effort (effort-levels spec FR-037, FR-037a): the resolved value in its
	// route's own form; Provider default sends no effort key.
	fields, sent := effortdialect.EncodeOpenAIChat(p.providerID, model, effortdialect.Requested(options))
	for k, v := range fields {
		requestBody[k] = v
	}

	// Merge extra body fields configured per-provider/model.
	// These are injected last so they take precedence over defaults; an
	// extra_body effort key overrides the chosen effort and is reported (S-20).
	sent = effortdialect.ApplyExtraBody(requestBody, p.extraBody, sent)
	effortdialect.Report(options, sent)

	return requestBody
}

func (p *Provider) Chat(
	ctx context.Context,
	messages []Message,
	tools []ToolDefinition,
	model string,
	options map[string]any,
) (*LLMResponse, error) {
	if p.apiBase == "" {
		return nil, fmt.Errorf("API base not configured")
	}

	requestBody := p.buildRequestBody(messages, tools, model, options)

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", p.apiBase+"/chat/completions", bytes.NewReader(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if header := p.cacheTransport(model).SessionHeader; header != "" {
		if sessionID, _ := options["prompt_cache_key"].(string); sessionID != "" {
			req.Header.Set(header, sessionID)
		}
	}
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := p.nonStreamingClient(ctx).Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, common.HandleErrorResponse(resp, p.apiBase)
	}

	return common.ReadAndParseResponse(resp, p.apiBase, p.providerID)
}

// ChatStream implements streaming via OpenAI-compatible SSE (stream: true).
// onChunk receives the accumulated text so far on each text delta.
func (p *Provider) ChatStream(
	ctx context.Context,
	messages []Message,
	tools []ToolDefinition,
	model string,
	options map[string]any,
	onChunk func(accumulated string),
	onProgress protocoltypes.OnToolCallProgress,
) (*LLMResponse, error) {
	if p.apiBase == "" {
		return nil, fmt.Errorf("API base not configured")
	}

	requestBody := p.buildRequestBody(messages, tools, model, options)
	requestBody["stream"] = true
	requestBody["stream_options"] = map[string]any{"include_usage": true}

	jsonData, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", p.apiBase+"/chat/completions", bytes.NewReader(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if header := p.cacheTransport(model).SessionHeader; header != "" {
		if sessionID, _ := options["prompt_cache_key"].(string); sessionID != "" {
			req.Header.Set(header, sessionID)
		}
	}
	req.Header.Set("Accept", "text/event-stream")
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	// Use a client without http.Client.Timeout for streaming — that timeout covers
	// the entire request lifecycle including body reads, which would kill long
	// streams. There is no turn timeout to fall back on (issue #1306), so the
	// transport carries a CONNECTION guard instead: the response headers must
	// arrive within the request timeout (streamingTransport). Once they have
	// arrived, only the stream-stall watcher below applies — a stream that keeps
	// delivering is never cut.
	streamClient := &http.Client{Transport: p.streamingTransport()}
	resp, err := streamClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, common.HandleErrorResponse(resp, p.apiBase)
	}

	// Intentional concurrent close: net/http response bodies are safe to Close()
	// concurrently with reads, unblocking any blocked scanner.Scan(). body is the
	// real response body, captured before the JSON path wraps resp.Body. Both this
	// goroutine and the stall monitor close it. The goroutine also exits when this
	// call returns: a context that is never cancelled (context.Background, which
	// the provider interface allows) has a nil Done channel, so waiting only on
	// ctx.Done would park one goroutine for every completed or stall-aborted call.
	// A cancel that races the return may Close the body twice; that close is
	// idempotent.
	body := resp.Body
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			body.Close()
		case <-done:
		}
	}()

	// Silence check (founder decision 2026-09-14): abort this call when
	// NOTHING has arrived for the configured limit. The monitor's clock is
	// re-armed by the parser on every consumed SSE event (parseStreamResponse
	// holds the arm fn), and by the JSON path on every non-empty body read,
	// so any byte of any kind — content, tool-call delta, reasoning,
	// keep-alive, or a plain JSON body that keeps arriving — keeps a slow
	// reply alive. This is not a wall-clock limit.
	stall := p.effectiveStreamStallTimeout()
	watch := common.WatchStreamStall(ctx, func() { _ = body.Close() }, stall)
	defer watch.Stop()

	// Issue #1901: a provider that ignores stream:true and answers with one
	// JSON chat.completion (Content-Type application/json) is not an SSE
	// stream. Reading it as "data: " lines yields an empty stream and a
	// failed chat. Accept that body on the non-streamed parse path. The
	// watch above already covers it: a silent or half-delivered body is
	// cut with the same stall error as an SSE stream. Reads re-arm the
	// watch so a body that keeps arriving is not cut.
	if contentTypeIsJSON(resp.Header.Get("Content-Type")) {
		resp.Body = &stallArmingBody{ReadCloser: body, watch: watch}
		reply, replyErr := acceptNonStreamedJSONReply(ctx, resp, onChunk, watch, p.apiBase, p.providerID)
		return reply, common.WithEndpointHost(replyErr, p.apiBase)
	}

	out, err := parseStreamResponse(ctx, resp.Body, onChunk, onProgress, watch, p.providerID, model)
	return out, common.WithEndpointHost(err, p.apiBase)
}

// contentTypeIsJSON reports whether Content-Type is a JSON body
// (application/json, parameters such as charset allowed). The media type
// is compared exactly so text/event-stream stays on the SSE parser.
func contentTypeIsJSON(contentType string) bool {
	media := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.IndexByte(media, ';'); i >= 0 {
		media = strings.TrimSpace(media[:i])
	}
	return media == "application/json"
}

// stallArmingBody re-arms the stream-stall watch on every non-empty read.
// A plain JSON body that keeps arriving resets the silence clock; a body
// that goes quiet does not, so the watch ChatStream already armed still
// cuts it. Close is the embedded body's Close — ChatStream closes that
// body directly from the context goroutine and the stall monitor.
type stallArmingBody struct {
	io.ReadCloser
	watch *common.StreamStallWatch
}

func (b *stallArmingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.watch.Arm()
	}
	return n, err
}

// acceptNonStreamedJSONReply parses a plain chat.completion body returned
// for a streaming request (issue #1901). Non-empty content is handed to
// onChunk once, as the accumulated text, before the parsed response is
// returned. A body with no content and no tool calls is still a failed
// attempt (issue #1664): the error matches common.ErrEmptyStream, and no
// successful empty reply is synthesized. A read aborted by the stall
// monitor is the same typed stall error the SSE path returns; a cancelled
// caller context is returned as that context error, not as a parse failure.
func acceptNonStreamedJSONReply(
	ctx context.Context,
	resp *http.Response,
	onChunk func(accumulated string),
	watch *common.StreamStallWatch,
	apiBase, providerID string,
) (*LLMResponse, error) {
	parsed, err := common.ReadAndParseResponse(resp, apiBase, providerID)
	if err != nil {
		return nil, jsonBodyReadError(ctx, err, watch)
	}
	if parsed.Content == "" && len(parsed.ToolCalls) == 0 {
		logger.WarnCF("openai_compat", "provider answered a streaming request with an empty JSON body; treated as a failed attempt",
			map[string]any{"completion_tokens": completionTokens(parsed.Usage)})
		return nil, common.NewEmptyStreamError(parsed.Usage)
	}
	if parsed.Content != "" && onChunk != nil {
		onChunk(parsed.Content)
	}
	return parsed, nil
}

// jsonBodyReadError classifies a failed plain-JSON body read the way
// streamScanError classifies a failed SSE read, without relabelling a
// genuine parse failure as a transient streaming read error. Caller
// cancellation wins, then the stall monitor's own body close.
func jsonBodyReadError(ctx context.Context, err error, watch *common.StreamStallWatch) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if watch.Fired() && common.IsBodyClosedStreamError(err) {
		return common.NewStallError(watch.SilentFor())
	}
	return err
}

// ExplicitRequestTimeout implements providers.RequestTimeoutReporter: the
// operator's request_timeout, or zero when the shipped default applies.
func (p *Provider) ExplicitRequestTimeout() time.Duration { return p.explicitRequestTimeout }

// nonStreamingClient returns the client for one non-streaming call (issue
// #1485). The shipped default request timeout must never undercut a longer
// deadline the caller granted — the fallback chain's size-scaled
// per-attempt limit — so when no explicit request_timeout is set and ctx
// carries a deadline beyond the client timeout, the call is bounded by ctx
// alone (same transport, same pool). An explicit request_timeout, or a call
// without a longer deadline, keeps the client timeout unchanged.
func (p *Provider) nonStreamingClient(ctx context.Context) *http.Client {
	if p.explicitRequestTimeout > 0 || p.httpClient.Timeout <= 0 {
		return p.httpClient
	}
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) <= p.httpClient.Timeout {
		return p.httpClient
	}
	c := *p.httpClient
	c.Timeout = 0
	return &c
}

// streamingTransport returns the request client's transport with
// ResponseHeaderTimeout set to the request timeout (issue #1306 connection
// guard): a provider that accepts a streaming request but never sends response
// headers fails with a retryable timeout instead of hanging the turn. It bounds
// only the wait for headers, never the body. A transport that is not an
// *http.Transport (a test double) is returned unchanged.
func (p *Provider) streamingTransport() http.RoundTripper {
	p.streamTransportOnce.Do(func() {
		base := p.httpClient.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		t, ok := base.(*http.Transport)
		if !ok {
			p.streamTransport = base
			return
		}
		guarded := t.Clone()
		guarded.ResponseHeaderTimeout = p.connectionGuardTimeout()
		p.streamTransport = guarded
	})
	return p.streamTransport
}

// connectionGuardTimeout is the request timeout (request_timeout, default
// 120 s) reused as the streaming response-header guard.
func (p *Provider) connectionGuardTimeout() time.Duration {
	if p.httpClient != nil && p.httpClient.Timeout > 0 {
		return p.httpClient.Timeout
	}
	return defaultRequestTimeout
}

// parseStreamResponse parses an OpenAI-compatible SSE stream. watch, when
// non-nil, is re-armed after EVERY consumed event (data line, comment,
// [DONE], even a malformed one) so the caller's stall monitor restarts its
// silence clock — any byte of any kind counts as the provider still
// responding. providerAndModel optionally carries the provider ID for usage
// normalization followed by the requested model for diagnostics.
func parseStreamResponse(
	ctx context.Context,
	reader io.Reader,
	onChunk func(accumulated string),
	onProgress protocoltypes.OnToolCallProgress,
	watch *common.StreamStallWatch,
	providerAndModel ...string,
) (*LLMResponse, error) {
	var providerID, model string
	if len(providerAndModel) > 0 {
		providerID = providerAndModel[0]
	}
	if len(providerAndModel) > 1 {
		model = providerAndModel[1]
	}
	var textContent strings.Builder
	var finishReason string
	var usage *UsageInfo
	var totalArgsBytes int
	var totalReasoningBytes int

	// Track the latest call at each index, and retain every call for assembly.
	activeTools := map[int]*toolAccum{}
	var startedTools []*toolAccum
	var ambiguousToolCalls bool
	var loggedToolCallIDChange bool
	var details reasoningDetailsAccum

	var malformedChunks int
	var streamErr *common.StreamProviderError
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024) // 1MB initial, 10MB max
	for scanner.Scan() {
		// Check for context cancellation between chunks
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		// Every line the scanner delivers is a byte from the provider: even a
		// comment, a keep-alive, or a malformed chunk proves the connection is
		// alive. Re-arm the stall clock before looking at the content.
		watch.Arm()

		line := scanner.Text()

		// The space after the colon is optional in server-sent events, and at
		// most one belongs to the field syntax.
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data := strings.TrimPrefix(payload, " ")
		if data == "[DONE]" {
			break
		}

		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
					// Reasoning ("thinking") deltas — see
					// reasoningDeltaBytes for the three spellings. Only
					// their length is ever used.
					Reasoning        string            `json:"reasoning"`
					ReasoningContent string            `json:"reasoning_content"`
					ReasoningDetails []json.RawMessage `json:"reasoning_details"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function *struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *common.OpenAINonStreamUsage `json:"usage"`
			// Error is OpenRouter's mid-stream error (issue #1278): the 200 is
			// already committed, so a provider failure arrives as a top-level
			// error object on a chunk whose finish_reason is "error".
			// Metadata carries OpenRouter's typed classification
			// (metadata.error_type, https://openrouter.ai/docs/api-reference/errors);
			// a typed refusal must reach the classifier whatever the message
			// says. Kept raw so an unexpected metadata shape never turns the
			// error chunk itself into a malformed one.
			Error *struct {
				Code     json.RawMessage `json:"code"`
				Message  string          `json:"message"`
				Metadata json.RawMessage `json:"metadata"`
			} `json:"error"`
		}

		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			malformedChunks++
			continue
		}

		if chunk.Usage != nil {
			var err error
			usage, err = chunk.Usage.ToUsageInfo(providerID)
			if err != nil {
				return nil, fmt.Errorf("stream usage: %w", err)
			}
		}
		if chunk.Error != nil && streamErr == nil {
			streamErr = &common.StreamProviderError{
				Code:      streamErrorCode(chunk.Error.Code),
				Message:   chunk.Error.Message,
				ErrorType: streamErrorType(chunk.Error.Metadata),
			}
		}

		if len(chunk.Choices) == 0 {
			continue
		}

		choice := chunk.Choices[0]

		// Accumulate text content
		if choice.Delta.Content != "" {
			textContent.WriteString(choice.Delta.Content)
			if onChunk != nil {
				onChunk(textContent.String())
			}
		}

		// Reasoning deltas count as forward progress (founder decision
		// 2026-09-14, UAT E-15c): a model can reason for many minutes before
		// its first content or tool-call byte, and ignoring these deltas made
		// that indistinguishable from a hung call. The reasoning TEXT is not
		// kept or forwarded — only its byte count reaches the callback.
		streamDetails := make([]streamReasoningDetail, 0, len(choice.Delta.ReasoningDetails))
		for _, raw := range choice.Delta.ReasoningDetails {
			if err := details.add(raw); err != nil {
				return nil, fmt.Errorf("stream %w", err)
			}
			var d streamReasoningDetail
			if err := json.Unmarshal(raw, &d); err != nil {
				return nil, fmt.Errorf("stream reasoning_details item: %w", err)
			}
			streamDetails = append(streamDetails, d)
		}
		if n := reasoningDeltaBytes(
			choice.Delta.Reasoning, choice.Delta.ReasoningContent, streamDetails,
		); n > 0 {
			totalReasoningBytes += n
			protocoltypes.SafeInvoke(onProgress, protocoltypes.ToolCallProgress{
				Index:          protocoltypes.ReasoningProgressIndex,
				TotalArgsBytes: totalArgsBytes,
				ReasoningBytes: totalReasoningBytes,
			})
		}

		// Accumulate tool call deltas.
		//
		// Every argument delta also emits a progress signal. Without it a
		// model spending tens of seconds emitting a large tool argument
		// produces no observable output at all — indistinguishable from a
		// hung generation, which has caused healthy delegated workers to be
		// killed mid-write. See protocoltypes.ToolCallProgress.
		for _, tc := range choice.Delta.ToolCalls {
			var name string
			if tc.Function != nil {
				name = tc.Function.Name
			}
			acc := activeTools[tc.Index]
			start, ambiguous, joinedIDs := classifyToolCallDelta(acc, tc.ID, name)
			if joinedIDs && !loggedToolCallIDChange {
				logger.InfoCF("openai_compat", "provider changed the identifier during a streamed tool call",
					map[string]any{"model": model, "tool_name": name, "provider": providerID})
				loggedToolCallIDChange = true
			}
			ambiguousToolCalls = ambiguousToolCalls || ambiguous
			if start || ambiguous {
				acc = &toolAccum{index: tc.Index}
				activeTools[tc.Index] = acc
				startedTools = append(startedTools, acc)
			}
			if tc.ID != "" {
				acc.id = tc.ID
			}
			if name != "" {
				acc.name = name
			}
			if tc.Function != nil {
				if tc.Function.Arguments != "" {
					acc.argsJSON.WriteString(tc.Function.Arguments)
					totalArgsBytes += len(tc.Function.Arguments)
					// SafeInvoke: the handler runs synchronously in this SSE
					// read loop, so a panic in a consumer would unwind through
					// the parser and kill the turn (ADR-059 AC-06).
					protocoltypes.SafeInvoke(onProgress, protocoltypes.ToolCallProgress{
						Index:          tc.Index,
						Name:           acc.name,
						ArgsBytes:      acc.argsJSON.Len(),
						TotalArgsBytes: totalArgsBytes,
						ReasoningBytes: totalReasoningBytes,
					})
				}
			}
		}

		if choice.FinishReason != nil {
			finishReason = *choice.FinishReason
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, streamScanError(ctx, err, watch)
	}
	if malformedChunks > 0 {
		logger.WarnCF("openai_compat", "skipped malformed SSE chunks", map[string]any{"count": malformedChunks})
	}

	// A provider that ended the response with an error (an error chunk, or the
	// finish_reason "error" that always accompanies it) did not finish: what
	// streamed is not an answer and the tool call that was coming never
	// arrived. Report it - with the usage the failed attempt was billed for -
	// instead of returning the preamble as a final answer (issue #1278).
	if streamErr != nil || finishReason == "error" {
		if streamErr == nil {
			streamErr = &common.StreamProviderError{Code: "error", Message: "the stream ended with finish_reason \"error\""}
		}
		streamErr.Usage = usage
		logger.WarnCF("openai_compat", "provider ended the stream with an error; the partial response is discarded",
			map[string]any{
				"code": streamErr.Code, "message": streamErr.Message,
				"content_chars": textContent.Len(), "tool_calls_started": len(startedTools),
				"reasoning_bytes": totalReasoningBytes, "completion_tokens": completionTokens(usage),
			})
		return nil, streamErr
	}

	if ambiguousToolCalls {
		common.WarnIncompleteToolCalls("openai_compat", finishReason, len(startedTools), 0, usage)
		return nil, common.NewIncompleteToolCallsError(usage)
	}
	toolCalls, err := assembleStreamToolCalls(startedTools, finishReason, usage)
	if err != nil {
		return nil, err
	}

	if finishReason == "" {
		if textContent.Len() == 0 && len(startedTools) == 0 {
			// A Stop that closed the body is a cancel, not an empty answer.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			// Issue #1664 (founder decision 2026-11-07 Q3 A): the stream ended
			// (EOF or [DONE]) with no finish_reason, no content and no tool
			// call. Nothing that could be an answer arrived, so the attempt
			// failed — never a synthesized successful empty reply. The usage
			// the attempt was billed for rides on the error.
			logger.WarnCF("openai_compat", "provider ended the stream without sending anything; treated as a failed attempt",
				map[string]any{"reasoning_bytes": totalReasoningBytes, "completion_tokens": completionTokens(usage)})
			return nil, common.NewEmptyStreamError(usage)
		}
		logger.WarnCF("openai_compat", "stream ended without finish_reason; defaulting to \"unknown\"", nil)
		finishReason = "unknown"
	}

	reasoningDetails, err := details.items()
	if err != nil {
		return nil, fmt.Errorf("stream %w", err)
	}

	if finishReason == "stop" && len(toolCalls) == 0 {
		warnUnexplainedOutputTokens(finishReason, model, textContent.Len(), totalReasoningBytes, usage)
	}

	return &LLMResponse{
		Content:          textContent.String(),
		ToolCalls:        toolCalls,
		FinishReason:     finishReason,
		Usage:            usage,
		ReasoningDetails: reasoningDetails,
	}, nil
}

// toolAccum is one tool call being assembled from streamed deltas.
type toolAccum struct {
	index    int
	id       string
	name     string
	argsJSON strings.Builder
}

// classifyToolCallDelta decides whether a delta opens a call at its index.
// A delta without a name continues the open call. With a different non-empty
// ID, a different name starts a new call; a repeated name does so only after
// complete JSON arguments, allowing ID changes mid-call. With the same ID or
// no ID, a repeated or first name continues the call; conflicting names are
// ambiguous unless the same ID extends the previous name.
func classifyToolCallDelta(acc *toolAccum, id, name string) (start, ambiguous, joinedIDs bool) {
	if acc == nil {
		return true, false, false
	}
	if name == "" {
		return false, false, false
	}
	if id != "" && id != acc.id {
		start = name != acc.name || json.Valid([]byte(strings.TrimSpace(acc.argsJSON.String())))
		return start, false, !start && acc.id != ""
	}
	if acc.name == "" || name == acc.name || (id != "" && strings.HasPrefix(name, acc.name)) {
		return false, false, false
	}
	return false, true, false
}

// assembleStreamToolCalls decodes calls in index order, preserving arrival
// order within an index. A started tool call can no longer be lost without a trace:
// refuse the whole reply if a call lacks its name.
func assembleStreamToolCalls(startedTools []*toolAccum, finishReason string, usage *UsageInfo) ([]ToolCall, error) {
	slices.SortStableFunc(startedTools, func(a, b *toolAccum) int { return cmp.Compare(a.index, b.index) })
	var toolCalls []ToolCall
	var argsErr error
	var missingName bool
	for _, acc := range startedTools {
		missingName = missingName || acc.name == ""
		// Decode even if the name is missing, to preserve the existing typed
		// argument error and truncation evidence for an undecodable payload.
		args, err := common.DecodeToolCallArguments(json.RawMessage(acc.argsJSON.String()), acc.name)
		if err != nil {
			if argsErr == nil {
				argsErr = err
			}
			continue
		}
		if acc.name == "" {
			continue
		}
		toolCalls = append(toolCalls, ToolCall{
			ID:        acc.id,
			Name:      acc.name,
			Arguments: args,
		})
	}

	if missingName || (finishReason == "tool_calls" && len(startedTools) == 0) {
		common.WarnIncompleteToolCalls("openai_compat", finishReason, len(startedTools), len(toolCalls), usage)
		if argsErr == nil {
			return nil, common.NewIncompleteToolCallsError(usage)
		}
	}
	if argsErr != nil {
		return nil, common.AttachToolArgumentsEvidence(argsErr, finishReason, usage)
	}
	return toolCalls, nil
}

func warnUnexplainedOutputTokens(finishReason, model string, textBytes, reasoningBytes int, usage *UsageInfo) {
	if usage == nil {
		return
	}
	tokens := usage.CompletionTokens
	accountedBytes := textBytes + reasoningBytes
	if usage.ReasoningTokens != nil {
		tokens -= *usage.ReasoningTokens
		accountedBytes = textBytes
	}
	if tokens > accountedBytes/3+24 {
		logger.WarnCF("openai_compat", "answer has more output tokens than its text and reasoning explain; a tool call may have been lost before it reached us",
			map[string]any{
				"finish_reason": finishReason, "completion_tokens": usage.CompletionTokens,
				"text_bytes": textBytes, "reasoning_bytes": reasoningBytes, "model": model,
			})
	}
}

// streamScanError turns a failed SSE scan into the error the caller should see.
func streamScanError(ctx context.Context, err error, watch *common.StreamStallWatch) error {
	// If the caller's context was canceled or timed out, our own ctx.Done()
	// watchdog goroutine (ChatStream) closed resp.Body to unblock this scanner
	// — the resulting "http2: response body closed" is NOT a server-side
	// connection drop but a cancellation/timeout. Surface the context error so
	// callers classify it correctly (context.Canceled → clean cancel;
	// context.DeadlineExceeded → llm_timeout) instead of misreading it as a
	// transient stream reset and retrying a request the caller already abandoned.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	// A body-closed read error while the context is still alive is EITHER
	// our stall monitor aborting a fully silent stream (founder decision
	// 2026-09-14) or a genuine server-side reset — the same bytes carry
	// both. Fired() is the only honest discriminator: it is set by our own
	// monitor just before it closes the body. Only then report the typed
	// stall error so callers classify it as a retryable provider fault
	// rather than a transient reset; a server drop keeps its historical
	// streaming-read-error classification.
	if watch.Fired() && common.IsBodyClosedStreamError(err) {
		return common.NewStallError(watch.SilentFor())
	}
	return fmt.Errorf("streaming read error: %w", err)
}

// streamReasoningDetail is one element of OpenRouter's structured
// `reasoning_details` delta. Its type decides which field is populated:
// `reasoning.text` fills Text, `reasoning.summary` fills Summary, and
// `reasoning.encrypted` fills Data. Only the lengths are read.
type streamReasoningDetail struct {
	Text    string `json:"text"`
	Summary string `json:"summary"`
	Data    string `json:"data"`
}

// reasoningDeltaBytes returns how many reasoning bytes one streamed delta
// carries. OpenAI-compatible providers spell reasoning three ways:
//
//   - `reasoning` — OpenRouter's normalised string;
//   - `reasoning_content` — Z.AI (GLM) and DeepSeek;
//   - `reasoning_details` — OpenRouter's structured array.
//
// OpenRouter sends `reasoning` AND `reasoning_details` in the same delta with
// the same text, so the first non-empty spelling wins rather than summing all
// three — otherwise that provider would report every byte twice.
func reasoningDeltaBytes(reasoning, reasoningContent string, details []streamReasoningDetail) int {
	if reasoning != "" {
		return len(reasoning)
	}
	if reasoningContent != "" {
		return len(reasoningContent)
	}
	n := 0
	for _, d := range details {
		n += len(d.Text) + len(d.Summary) + len(d.Data)
	}
	return n
}

func buildToolsList(tools []ToolDefinition, nativeSearch bool) []any {
	result := make([]any, 0, len(tools)+1)
	for _, t := range tools {
		if nativeSearch && strings.EqualFold(t.Function.Name, "web_search") {
			continue
		}
		result = append(result, t)
	}
	if nativeSearch {
		result = append(result, map[string]any{"type": "web_search_preview"})
	}
	return result
}

func (p *Provider) SupportsNativeSearch() bool {
	return isNativeSearchHost(p.apiBase)
}

func isNativeSearchHost(apiBase string) bool {
	u, err := url.Parse(apiBase)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return host == "api.openai.com" || strings.HasSuffix(host, ".openai.azure.com")
}

// cacheTransport uses the catalog identity even for an overridden base URL.
// Legacy direct constructors recognize only the documented OpenAI/Mistral hosts.
func (p *Provider) cacheTransport(model string) promptcache.CacheTransport {
	if p.providerID != "" {
		return promptcache.CacheTransportFor(p.providerID, model)
	}
	return promptcache.CacheTransport{SendPromptCacheKey: supportsPromptCacheKey(p.apiBase)}
}

// supportsPromptCacheKey checks the hostname, never a vendor name in a URL path.
func supportsPromptCacheKey(apiBase string) bool {
	u, err := url.Parse(apiBase)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "api.openai.com" || host == "api.mistral.ai" || strings.HasSuffix(host, ".openai.azure.com")
}

// APIBase returns the resolved base URL this provider posts to (ADR-067
// DS-3 asserts the URL the catalog row produced).
func (p *Provider) APIBase() string {
	if p == nil {
		return ""
	}
	return p.apiBase
}

func completionTokens(u *UsageInfo) int {
	if u == nil {
		return 0
	}
	return u.CompletionTokens
}

// streamErrorCode is the provider's error code as text. A JSON null (OpenRouter
// sends one for an upstream failure with no code) is an ABSENT code, not the
// word "null": the latter classifies as an unknown code and loses the retry.
// streamErrorType reads metadata.error_type from a stream error's metadata;
// any other shape is "".
func streamErrorType(metadata json.RawMessage) string {
	var m struct {
		ErrorType string `json:"error_type"`
	}
	if json.Unmarshal(metadata, &m) != nil {
		return ""
	}
	return m.ErrorType
}

func streamErrorCode(raw json.RawMessage) string {
	if strings.TrimSpace(string(raw)) == "null" {
		return ""
	}
	return strings.Trim(string(raw), `"`)
}
