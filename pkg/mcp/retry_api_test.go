package mcp

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func retryRemovalCall(ctx context.Context, home, name string, exists func() bool) error {
	return RemoveServerCache(ctx, home, name, exists)
}
func retryAdmissionCall(ctx context.Context, name string, cfg config.MCPServerConfig, exists func() bool) ([]string, error) {
	return RetryServer(ctx, name, cfg, exists, func() bool { return false })
}
func retryCancellationCall(home, name string) error { return CancelRetries(home, name) }
