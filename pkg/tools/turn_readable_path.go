package tools

import (
	"context"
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
// patterns. restrict and patterns are the values read_file was built with. It
// reads no content and records nothing: a "no" only means that the path is not
// named to the agent.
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
	info, err := handle.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false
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
