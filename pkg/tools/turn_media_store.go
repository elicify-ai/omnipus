package tools

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/media"
)

type turnMediaStoreKey struct{}

// WithTurnMediaStore carries the media store a turn took at its start onto the
// context of its tool calls. A tool that registers a file for the chat uses
// this store, so the turn that then reads the name and type of the file asks
// the store the file was registered in, also when the settings are applied
// again while the call runs. A nil store leaves ctx unchanged.
func WithTurnMediaStore(ctx context.Context, store media.MediaStore) context.Context {
	if store == nil {
		return ctx
	}
	return context.WithValue(ctx, turnMediaStoreKey{}, store)
}

// TurnMediaStore returns the store WithTurnMediaStore put on ctx, or nil.
func TurnMediaStore(ctx context.Context) media.MediaStore {
	store, _ := ctx.Value(turnMediaStoreKey{}).(media.MediaStore)
	return store
}
