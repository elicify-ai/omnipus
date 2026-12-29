package tools

// cut_text.go: results whose tool cuts a long text itself. Such a tool knows
// where its text can go on ("from: 64000"), and a cut in the middle by someone
// else would leave a hole that nobody can name.

import "context"

// CutText says that ToolResult.ForLLM holds text that its tool has already cut
// to the limits of the call (see TextLimits). Nobody mistakes it for the data of
// a picture, and what stands around the text doesn't count against the limit.
type CutText struct {
	// Around is how many characters of ForLLM are not text: the names of the
	// fields, the signs that JSON puts before a quote or a line break.
	Around int
	// Cut is set when the tool left something out.
	Cut bool
}

// TextLimits is how much one result may hold, in characters. 0 means no limit.
type TextLimits struct {
	// Text is the limit for the text alone.
	Text int
	// Message is the limit for everything that the tool returns.
	Message int
}

// WithTextLimits gives a call the limits for its result.
func WithTextLimits(ctx context.Context, limits TextLimits) context.Context {
	return context.WithValue(ctx, ctxKeyTextLimits, limits)
}

// ToolTextLimits returns the limits for the result of the call.
func ToolTextLimits(ctx context.Context) TextLimits {
	limits, _ := ctx.Value(ctxKeyTextLimits).(TextLimits)
	return limits
}
