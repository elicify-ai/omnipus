package tools

import (
	"context"
	"errors"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// ResolveReadablePath gives another tool the file that read_file would open for
// the same path, or the reason why read_file refuses it. It holds no rule of its
// own: every check is the one that ReadFileTool.Execute makes.
func ResolveReadablePath(ctx context.Context, agentHome string, restrict bool, toolName, path string) (*PathHandle, error) {
	policy, err := ResolveTurnFSPolicy(ctx, agentHome, restrict)
	if err != nil {
		return nil, err
	}
	if policy.WorkDir != "" {
		if refused := guardMetadataPath(policy.WorkDir, path, "read"); refused != nil {
			return nil, errors.New(refused.ForLLM)
		}
	}
	return resolveAutoCheckedPath(ctx, policy, toolName, FSOpRead, path, nil, fspolicy.PathGrantAccessRead)
}
