package tools

import "context"

type stopAcceptedKey struct{}

// WithStopAccepted puts on the context of a tool call how the call learns
// that the person's Stop was accepted for its turn. The turn runs on for a
// few seconds after that, until the hard cut ends ctx, so a canceled ctx
// alone tells a tool too late that it must not begin something new
// (#2310 FR-16: no picture request after Stop).
func WithStopAccepted(ctx context.Context, accepted func() bool) context.Context {
	return context.WithValue(ctx, stopAcceptedKey{}, accepted)
}

// StopAcceptedFunc returns the function of WithStopAccepted, nil if the
// context has none: then only the end of ctx tells of a Stop, as before.
func StopAcceptedFunc(ctx context.Context) func() bool {
	if ctx == nil {
		return nil
	}
	accepted, _ := ctx.Value(stopAcceptedKey{}).(func() bool)
	return accepted
}
