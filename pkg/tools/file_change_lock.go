package tools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/task"
	"golang.org/x/text/unicode/norm"
)

// FilePathKey returns the shared ordering key for an authorized absolute real
// path (PathHandle.RealPath). The key is not a path to use for I/O.
func FilePathKey(realPath string) string {
	// Canonicalize first: lowercasing composed and decomposed dotted I
	// otherwise produces different strings. Normalize the lowercase result too.
	return norm.NFC.String(strings.ToLower(norm.NFC.String(realPath)))
}

var errFileTargetChanged = errors.New("the path leads to a different file now; check the path and try again")

func (t *WriteFileTool) changePath(path string) fileChangePath {
	return fileChangePath{t.agentHome, t.restrict, t.Name(), path, t.patterns, fspolicy.PathGrantAccessWrite}
}

func (t *EditFileTool) changePath(path string) fileChangePath {
	return fileChangePath{t.agentHome, t.restrict, t.Name(), path, t.patterns, fspolicy.PathGrantAccessRead | fspolicy.PathGrantAccessWrite}
}

func (t *AppendFileTool) changePath(path string) fileChangePath {
	return fileChangePath{t.agentHome, t.restrict, t.Name(), path, t.patterns, fspolicy.PathGrantAccessRead | fspolicy.PathGrantAccessWrite}
}

func writeFileChange(ctx context.Context, handle *PathHandle, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return handle.WriteFile(data)
}

type fileChangePath struct {
	agentHome string
	restrict  bool
	toolName  string
	path      string
	patterns  []*regexp.Regexp
	access    uint64
}

func (p fileChangePath) authorize(ctx context.Context) (*PathHandle, fspolicy.FSPolicy, *ToolResult) {
	policy, err := ResolveTurnFSPolicy(ctx, p.agentHome, p.restrict)
	if err != nil {
		return nil, policy, ErrorResult(fmt.Sprintf("failed to resolve filesystem policy: %v", err))
	}
	if policy.WorkDir != "" {
		if denied := guardMetadataPath(policy.WorkDir, p.path, "write"); denied != nil {
			return nil, policy, denied
		}
	}
	handle, err := resolveAutoCheckedPath(ctx, policy, p.toolName, FSOpWrite, p.path, p.patterns, p.access)
	if err != nil {
		return nil, policy, PermissionDeniedResult(p.toolName, err, err.Error())
	}
	return handle, policy, nil
}

// lock returns a fresh authorized handle and a release function. The caller
// owns the handle and must hold the stripe through the destination check and
// all file I/O. Do not retain the first handle while waiting for the stripe.
func (p fileChangePath) lock(ctx context.Context) (*PathHandle, func(), *ToolResult) {
	if err := ctx.Err(); err != nil {
		return nil, nil, ErrorResult(err.Error()).WithError(err)
	}
	first, _, refusal := p.authorize(ctx)
	if refusal != nil {
		return nil, nil, refusal
	}
	realPath, err := first.RealPath()
	if closeErr := errors.Join(err, first.Close()); closeErr != nil {
		return nil, nil, ErrorResult(closeErr.Error()).WithError(closeErr)
	}
	if pin, ok := ApprovalPinFrom(ctx).(fileChangeApprovalPin); ok && pin.realPath != realPath {
		return nil, nil, ErrorResult(errFileTargetChanged.Error()).WithError(errFileTargetChanged)
	}

	stripe := task.TaskFileLock.Get(FilePathKey(realPath))
	if !fileChangeLockSeams || !tryObservedFileChangeLock(ctx, realPath, stripe) {
		stripe.Lock()
	}
	keepLock := false
	defer func() {
		if !keepLock {
			stripe.Unlock()
		}
	}()
	if fileChangeLockSeams {
		observeFileChangeLockAcquired(ctx, realPath, stripe)
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return nil, nil, ErrorResult(cancelErr.Error()).WithError(cancelErr)
	}

	handle, _, refusal := p.authorize(ctx)
	if refusal != nil {
		return nil, nil, refusal
	}
	current, err := handle.RealPath()
	// Compare exact paths, not keys: two distinct files can share a key.
	if err == nil && current != realPath {
		err = errFileTargetChanged
	}
	if err != nil {
		err = errors.Join(err, handle.Close())
		return nil, nil, ErrorResult(err.Error()).WithError(err)
	}

	if refusal := p.bindFileChangeLink(ctx, handle); refusal != nil {
		if err := handle.Close(); err != nil {
			refusal.WithError(errors.Join(refusal.Err, err))
		}
		return nil, nil, refusal
	}
	keepLock = true
	return handle, stripe.Unlock, nil
}
