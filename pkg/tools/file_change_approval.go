package tools

import (
	"context"
	"errors"
)

type fileChangeApprovalPin struct{ realPath string }

func (t *WriteFileTool) PrepareForApproval(ctx context.Context, args map[string]any) (map[string]any, any, *ToolResult) {
	path, _ := args["path"].(string)
	return t.changePath(path).prepareForApproval(ctx)
}

func (t *EditFileTool) PrepareForApproval(ctx context.Context, args map[string]any) (map[string]any, any, *ToolResult) {
	path, _ := args["path"].(string)
	return t.changePath(path).prepareForApproval(ctx)
}

func (t *AppendFileTool) PrepareForApproval(ctx context.Context, args map[string]any) (map[string]any, any, *ToolResult) {
	path, _ := args["path"].(string)
	return t.changePath(path).prepareForApproval(ctx)
}

func (p fileChangePath) prepareForApproval(ctx context.Context) (map[string]any, any, *ToolResult) {
	if p.path == "" {
		return nil, nil, nil
	}
	handle, policy, refusal := p.authorize(ctx)
	if refusal != nil {
		// Keep the existing question without disclosing a refused target.
		// If it becomes writable before dispatch, the empty pin refuses
		// the change rather than redirecting that approval.
		return nil, fileChangeApprovalPin{}, nil
	}
	realPath, err := handle.RealPath()
	if closeErr := errors.Join(err, handle.Close()); closeErr != nil {
		return nil, nil, ErrorResult(closeErr.Error()).WithError(closeErr)
	}
	askedPath, err := lexicalAbsPath(p.path, policy.WorkDir)
	if err != nil {
		return nil, nil, ErrorResult(err.Error()).WithError(err)
	}
	pin := fileChangeApprovalPin{realPath: realPath}
	if askedPath == realPath {
		return nil, pin, nil
	}
	return map[string]any{"path": realPath}, pin, nil
}
