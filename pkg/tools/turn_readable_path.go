package tools

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
)

// TurnReadablePath reports whether read_file of this turn can read the regular
// file at hostPath, and the path to name to the agent for it: relative to the
// turn's working folder when the file is inside it, else the absolute path.
//
// It applies the rules read_file itself applies, in the same order: the turn's
// filesystem policy (ResolveTurnFSPolicy), the guard for an agent's own
// metadata files, then the path check for a read with the operator's allowed
// patterns. restrict and patterns are the values read_file was built with. Then
// it opens the file as read_file does and closes it. It reads no content and
// records nothing: a "no" only means that the path is not named to the agent.
func TurnReadablePath(
	ctx context.Context, agentHome string, restrict bool, patterns []*regexp.Regexp, hostPath string,
) (string, bool) {
	if hostPath == "" || !filepath.IsAbs(hostPath) {
		return "", false
	}
	policy, err := ResolveTurnFSPolicy(ctx, agentHome, restrict)
	if err != nil || policy.WorkDir == "" {
		return "", false
	}
	if denied := guardMetadataPath(policy.WorkDir, hostPath, "read"); denied != nil {
		return "", false
	}
	handle, err := ResolvePathAllowingPatterns(ctx, policy, "read_file", "", FSOpRead, hostPath, patterns)
	if err != nil {
		return "", false
	}
	defer func() {
		if closeErr := handle.Close(); closeErr != nil {
			slog.Warn("attached file: closing the path handle failed", "error", closeErr)
		}
	}()
	// The file is opened the way read_file opens it, and closed again: a file
	// that is there and cannot be opened is not named to the agent.
	file, err := handle.OpenRegularNonBlocking()
	if err != nil {
		slog.Warn("attached file: not named to the agent, it cannot be opened", "cause", fileFailureKind(err))
		return "", false
	}
	if closeErr := file.Close(); closeErr != nil {
		slog.Warn("attached file: closing the file failed", "error", closeErr)
	}
	realPath, err := handle.RealPath()
	if err != nil {
		return "", false
	}
	if rel, relErr := filepath.Rel(policy.WorkDir, realPath); relErr == nil &&
		rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return filepath.ToSlash(rel), true
	}
	return realPath, true
}

// fileFailureKind names why an open or a write of a file failed, without the
// path.
func fileFailureKind(err error) string {
	switch {
	case errors.Is(err, fs.ErrExist):
		return "name taken"
	case errors.Is(err, fs.ErrNotExist):
		return "missing"
	case errors.Is(err, fs.ErrPermission):
		return "no permission"
	case errors.Is(err, ErrImageSourceNotRegular):
		return "not a regular file"
	default:
		return "other"
	}
}
