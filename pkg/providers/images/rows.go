package images

import (
	"cmp"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// Model is one image model of a connection with a fixed list.
type Model struct {
	ID        string
	Name      string
	CanChange *bool // nil = not known, never "no"
}

// Offer is what the list, the setting and the tool may know about a connection
// that can be chosen. A provider without an Offer cannot make pictures (FR-08).
type Offer struct {
	Provider string  // the provider id
	Name     string  // the fixed {provider} of the spec's "Error lines"
	ListName string  // the name where people choose; tells two connections with one Name apart
	Models   []Model // nil = the list is live: OpenRouterModels

	// The provider's own limits for starting pictures, in bytes of the files;
	// 0 = none is documented.
	MaxInputBytes     int64 // each
	MaxAllInputsBytes int64 // all together
}

// Offers returns every connection that can be chosen, in the order of the list.
func Offers() []Offer {
	out := make([]Offer, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].offer())
	}
	return out
}

// OfferFor returns the Offer of one provider id, or false if that provider
// cannot make pictures.
func OfferFor(provider string) (Offer, bool) {
	if r := rowFor(provider); r != nil {
		return r.offer(), true
	}
	return Offer{}, false
}

// row describes one connection. It holds only what a real answer or the
// provider's own documentation shows (FR-08).
type row struct {
	provider string
	name     string
	listName string // "" = name
	models   []Model

	createURL string
	changeURL string
	signIn    bool // a sign-in instead of a key

	// A connection that doesn't speak the Images interface has these three; nil
	// = the Images interface with "Authorization: Bearer".
	headers func(h http.Header, key string)
	body    func(w *row, r Request) map[string]any
	read    func(answer []byte) (pictureAnswer, error)

	fixed      map[string]any    // sent with every request
	shapeField string            // the field that carries the shape
	shapes     map[string]string // shape -> value of shapeField

	// quality translates the common quality for a model; an empty field means
	// that nothing is sent (FR-13). nil = the connection has no such setting.
	quality func(model, quality string) (field, value string)

	// count asks for one picture; an empty field means that nothing is sent.
	// nil = the connection is not asked.
	count func(model string) (field string, value int)

	imagesField string                   // the field that carries the starting pictures
	image       func(dataURL string) any // one entry of imagesField

	// As in Offer. A provider counts the base64 text, which is a third longer
	// than the file, and partly the whole request; so these are smaller than its
	// own number, rounded down to whole MB.
	maxInputBytes     int64
	maxAllInputsBytes int64

	inputTokens  string // names of the fields in the answer's "usage"
	outputTokens string

	// failure names the case of an error answer. It maps only what a real or a
	// documented answer shows; everything else is CaseProviderError.
	failure func(status int, e errorAnswer) FailureCase
}

func (r *row) offer() Offer {
	return Offer{
		Provider: r.provider, Name: r.name, ListName: cmp.Or(r.listName, r.name), Models: slices.Clone(r.models),
		MaxInputBytes: r.maxInputBytes, MaxAllInputsBytes: r.maxAllInputsBytes,
	}
}

func rowFor(provider string) *row {
	for i := range rows {
		if rows[i].provider == provider {
			return &rows[i]
		}
	}
	return nil
}

var pixelShapes = map[string]string{
	"square":    "1024x1024",
	"landscape": "1536x1024",
	"portrait":  "1024x1536",
}

var ratioShapes = map[string]string{
	"square":    "1:1",
	"landscape": "3:2",
	"portrait":  "2:3",
}

var rows = []row{
	{
		provider:     "openrouter",
		name:         "OpenRouter",
		createURL:    "https://openrouter.ai/api/v1/images",
		changeURL:    "https://openrouter.ai/api/v1/images",
		shapeField:   "aspect_ratio",
		shapes:       ratioShapes,
		quality:      openRouterQuality,
		count:        openRouterCount,
		imagesField:  "input_references",
		image:        openRouterImage,
		inputTokens:  "prompt_tokens",
		outputTokens: "completion_tokens",
		failure:      openRouterFailure,
	},
	{
		provider:     "openai-chatgpt",
		name:         "ChatGPT",
		models:       []Model{{ID: "gpt-image-2", Name: "ChatGPT images", CanChange: new(true)}},
		createURL:    "https://chatgpt.com/backend-api/codex/images/generations",
		changeURL:    "https://chatgpt.com/backend-api/codex/images/edits",
		signIn:       true,
		shapeField:   "size",
		shapes:       pixelShapes,
		quality:      sameQuality,
		imagesField:  "images",
		image:        plainImage,
		inputTokens:  "input_tokens",
		outputTokens: "output_tokens",
		failure:      chatGPTFailure,
	},
	miniMaxRow("minimax-coding-plan", "MiniMax Token Plan (minimax.io)"),
	{
		provider: "openai",
		name:     "OpenAI",
		models: []Model{
			{ID: "gpt-image-2.6-flare", Name: "gpt-image-2.6-flare", CanChange: new(true)},
			{ID: "gpt-image-2.6-sunburst", Name: "gpt-image-2.6-sunburst", CanChange: new(true)},
			{ID: "gpt-image-2.5-flare", Name: "gpt-image-2.5-flare", CanChange: new(true)},
			{ID: "gpt-image-2.5-sunburst", Name: "gpt-image-2.5-sunburst", CanChange: new(true)},
		},
		// These models always answer with picture data; OpenAI does not support
		// response_format for them.
		createURL:   "https://api.openai.com/v1/images/generations",
		changeURL:   "https://api.openai.com/v1/images/edits",
		shapeField:  "size",
		shapes:      pixelShapes,
		quality:     sameQuality,
		imagesField: "images",
		image:       plainImage,
		// 20,971,520 characters for each picture's image_url.
		maxInputBytes: 14 << 20,
		inputTokens:   "input_tokens",
		outputTokens:  "output_tokens",
		failure:       openAIFailure,
	},
	{
		provider: "google",
		name:     "Google",
		models: []Model{
			{ID: "gemini-nano-banana-3", Name: "Nano Banana 3", CanChange: new(true)},
			{ID: "gemini-nano-banana-2.1", Name: "Nano Banana 2.1", CanChange: new(true)},
			{ID: "gemini-3.1-flash-lite-image", Name: "Nano Banana 2 Lite", CanChange: new(true)},
			{ID: "gemini-3-pro-image", Name: "Nano Banana Pro", CanChange: new(true)},
		},
		createURL:  "https://generativelanguage.googleapis.com/v1beta/interactions",
		changeURL:  "https://generativelanguage.googleapis.com/v1beta/interactions",
		headers:    googleHeaders,
		body:       googleBody,
		read:       readGoogle,
		shapeField: "aspect_ratio",
		shapes:     ratioShapes,
		quality:    googleSize,
		// 20 MB for the whole request, the description included.
		maxInputBytes:     14 << 20,
		maxAllInputsBytes: 14 << 20,
		inputTokens:       "total_input_tokens",
		outputTokens:      "total_output_tokens",
		failure:           googleFailure,
	},
	miniMaxRow("minimax", "MiniMax (minimax.io)"),
}

// miniMaxRow is one of MiniMax's two connections. A key with and one without a
// plan call the same addresses in the same way. The list names are those
// of the provider list.
func miniMaxRow(provider, listName string) row {
	return row{
		provider:  provider,
		name:      "MiniMax",
		listName:  listName,
		models:    []Model{{ID: "MiniMax-H3-Image", Name: "MiniMax-H3-Image", CanChange: new(true)}},
		createURL: "https://api.minimax.io/v1/images/generations",
		changeURL: "https://api.minimax.io/v1/images/edits",
		// Without response_format MiniMax answers with an address, which is
		// never opened (FR-17).
		fixed:       map[string]any{"response_format": "b64_json", "output_format": "png"},
		shapeField:  "size",
		shapes:      pixelShapes,
		imagesField: "images",
		image:       plainImage,
		// 64 MiB for the whole request.
		maxAllInputsBytes: 47 << 20,
		inputTokens:       "input_tokens",
		outputTokens:      "output_tokens",
		failure:           miniMaxFailure,
	}
}

func sameQuality(_, quality string) (field, value string) { return "quality", quality }

func plainImage(dataURL string) any { return map[string]any{"image_url": dataURL} }

func openRouterImage(dataURL string) any {
	return map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL}}
}

// openRouterQuality sends only what OpenRouter's model list names for the model,
// because another value can be refused. Of makers that are not named here
// nothing is sent, so the provider's own default applies.
func openRouterQuality(model, quality string) (field, value string) {
	switch model {
	case "google/gemini-2.5-flash-image": // no resolution
		return "", ""
	case "google/gemini-3.1-flash-lite-image": // no other resolution
		return "resolution", "1K"
	}
	maker, _, _ := strings.Cut(model, "/")
	switch maker {
	case "openai":
		return "quality", quality
	case "google", "minimax":
		if quality == "high" {
			return "resolution", "2K"
		}
		return "resolution", "1K"
	default:
		return "", ""
	}
}

// openRouterCount leaves out "n" for krea: OpenRouter's model list does not name
// it for any krea model, so it can be refused. All other makers get it, because
// OpenRouter documents no default.
func openRouterCount(model string) (field string, value int) {
	if maker, _, _ := strings.Cut(model, "/"); maker == "krea" {
		return "", 0
	}
	return "n", 1
}

// openRouterFailure follows https://openrouter.ai/docs/api/reference/errors-and-debugging.
func openRouterFailure(status int, e errorAnswer) FailureCase {
	switch {
	case status == 401:
		return CaseKeyRejected
	case status == 402 && e.limitSource == "openrouter_in_flight_budget":
		return CaseTooManyRequests // clears by itself after a moment
	case status == 402:
		return CaseOutOfCredit
	case status == 403 && e.flagged:
		return CaseContentRules
	case status == 429:
		return CaseTooManyRequests
	default:
		return CaseProviderError
	}
}

// openAIFailure follows https://developers.openai.com/api/docs/guides/error-codes.md.
func openAIFailure(status int, e errorAnswer) FailureCase {
	switch e.code {
	case "credit_balance_exhausted":
		return CaseOutOfCredit
	case "organization_spend_limit_exceeded", "project_spend_limit_exceeded",
		"api_key_spend_limit_exceeded", "organization_usage_limit_exceeded":
		return CaseProviderError // a limit of the account: neither credit nor waiting a moment helps
	}
	switch {
	case status == 401:
		return CaseKeyRejected
	case status == 429 && e.kind == "insufficient_quota": // a billing error without a known cause
		return CaseProviderError
	case status == 429:
		return CaseTooManyRequests
	default:
		return CaseProviderError
	}
}

// miniMaxCode is the code at the end of MiniMax's error message: "... (1008)".
// In an answer with status 200 the code is a field of its own.
var miniMaxCode = regexp.MustCompile(`\((\d{4})\)\s*$`)

// miniMaxFailure follows
// https://platform.minimax.io/docs/api-reference/image-generation-h3-generations.md,
// https://platform.minimax.io/docs/api-reference/image-generation-h3-edits.md and
// https://platform.minimax.io/docs/api-reference/errorcode.md. "Usage limit"
// means the plan's own quota: https://platform.minimax.io/docs/token-plan/faq.md.
func miniMaxFailure(status int, e errorAnswer) FailureCase {
	code := e.code
	if m := miniMaxCode.FindStringSubmatch(e.message); m != nil {
		code = m[1]
	}
	switch code {
	case "2056", "2067": // usage limit reached; 2067: and credits are not used automatically
		return CasePlanUsedUp
	case "1008", "2053":
		return CaseOutOfCredit
	case "1026", "1027":
		return CaseContentRules
	case "2068": // the plan does not include this model
		return CaseProviderError
	}
	switch status {
	case 401:
		return CaseKeyRejected
	case 402:
		return CaseOutOfCredit
	case 429:
		return CaseTooManyRequests
	default:
		return CaseProviderError
	}
}
