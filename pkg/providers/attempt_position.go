package providers

import "context"

// AttemptPosition is where one call of the fallback chain stands: the index
// of its candidate in the chain and its in-place retry round on that
// candidate (0 for the first call). The attempt's log line names both
// (notifications spec §14.2).
type AttemptPosition struct {
	Candidate  int
	RetryRound int
}

type attemptPositionKey struct{}

func withAttemptPosition(ctx context.Context, pos AttemptPosition) context.Context {
	return context.WithValue(ctx, attemptPositionKey{}, pos)
}

// AttemptPositionFrom returns the position the fallback chain gave this
// call's context; ok is false outside the chain.
func AttemptPositionFrom(ctx context.Context) (AttemptPosition, bool) {
	if ctx == nil {
		return AttemptPosition{}, false
	}
	pos, ok := ctx.Value(attemptPositionKey{}).(AttemptPosition)
	return pos, ok
}
