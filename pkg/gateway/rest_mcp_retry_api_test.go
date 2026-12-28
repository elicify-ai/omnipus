package gateway

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/mcp"
)

// Keep API binding separate from the behavioural oracles.
func retryInvoke(ctx context.Context, name string, cfg config.MCPServerConfig, exists, inUse func() bool) ([]string, error) {
	return mcp.RetryServer(ctx, name, cfg, exists, inUse)
}
func retryCancel(home, name string) error { return mcp.CancelRetries(home, name) }
func retryRemove(ctx context.Context, home, name string, exists func() bool) error {
	return mcp.RemoveServerCache(ctx, home, name, exists)
}
