//go:build ignore

// Kept as the original RED stub record: the store now declares these symbols,
// so this file is excluded from builds.

package session

import (
	"context"
	"os"
)

// turnWaitsLaterOptionKey is the private key that marks a context as the
// per-call option letting an own-turn write return before the disk confirms
// it. It is never exported; callers use the TurnWaitsLater value itself.
type turnWaitsLaterOptionKey struct{}

// TurnWaitsLater is the explicit per-call write option: passing it as the
// context of an own-turn write lets that write return before the disk has
// confirmed it. Any other context keeps the default, which waits.
var TurnWaitsLater = context.WithValue(context.Background(), turnWaitsLaterOptionKey{}, true)

// WaitSaved waits until everything written to sessionID before this call is
// confirmed on disk. Empty or already-covered cuts succeed at once; a missing
// or deleted chat, a canceled request, or a refused cut returns an error.
func (us *UnifiedStore) WaitSaved(ctx context.Context, sessionID string) error { return nil }

// SetSyncChatFileForTest replaces this store's file and directory confirmation
// for tests with fn. fn may record, hold or fail one confirmation call; when
// it returns nil the real sync runs. It is per store instance and nil restores
// the normal confirmation.
func (us *UnifiedStore) SetSyncChatFileForTest(fn func(*os.File) error) {}
