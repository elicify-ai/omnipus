//go:build !s1seams

package images

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestA2CreateImageAddressWithoutSeamsKeepsOriginalWithoutSending(t *testing.T) {
	checks := 0
	fence := errors.New("fixture: do not send a network request")
	c, err := NewCaller(Connection{Provider: "openrouter", APIKey: "synthetic-only", MaxPictureBytes: 4096,
		Recheck: func() error { checks++; return fence }})
	require.NoError(t, err)
	real, ok := c.(*caller)
	require.True(t, ok, "this is the actual constructed HTTP caller")
	// Q6: inspect the configured destination. In the control the pre-send
	// recheck refuses, so the untagged test never sends to the provider.
	require.Equal(t, "https://openrouter.ai/api/v1/images", real.createURL)
	require.Equal(t, "https://openrouter.ai/api/v1/images", real.changeURL)
	require.Zero(t, checks, "construction does not enter the pre-send check")
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // An independent network fence even if Recheck were ignored.
	_, err = c.Create(ctx, Request{Prompt: "offline control", Shape: "square", Quality: "medium", Model: "openai/gpt-image-2.6-flare"})
	require.ErrorIs(t, err, fence, "control reaches the pre-send check without sending")
	require.Equal(t, 1, checks)
}
