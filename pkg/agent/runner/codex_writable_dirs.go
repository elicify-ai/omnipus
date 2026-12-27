// codex_writable_dirs.go — the one extra writable folder a Codex run with an
// isolated copy needs (FR-011, #1979), and the refusal when that copy is not
// safe to open (FR-029).
//
// Codex's workspace-write sandbox keeps "<writable folder>/.git" read-only, so
// a helper working in its own copy could not commit there. For a run with a
// copy, the driver therefore adds exactly the copy's own ".git" folder with
// --add-dir (added to the person's own writable folders, not replacing them).
// Nothing else is opened, and a run without a copy gets no extra argument.
//
// Before a run with a copy starts, the copy gets the same check every
// helper's turn gets (gitevidence.VerifyCopyGitDir). A copy that fails it is
// refused with a sentence the person sees; the copy is left as it is.

package runner

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
)

// codexCopyGitDir returns the real path of the copy's own ".git" folder, or
// an error whose text is the sentence the person sees. It fails closed: the
// run must work in the copy, and the copy must pass VerifyCopyGitDir.
func codexCopyGitDir(copyDir, sourceRepo, workDir string) (string, error) {
	if verr := gitevidence.VerifyCopyGitDir(copyDir, sourceRepo); verr != nil {
		return "", codexTurnRefusal(copyDir, gitevidence.PlainCopyProblem(verr), verr)
	}
	if err := codexRunWorksInCopy(copyDir, workDir); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(copyDir)
	if err == nil {
		resolved, err = filepath.Abs(resolved)
	}
	if err != nil {
		// FR-029: the person reads the one plain reason; the path and the
		// system error go to the log.
		slog.Warn("runner/codex: the isolated copy's path could not be read",
			"copy", copyDir, "error", err.Error())
		return "", codexTurnRefusal(copyDir, gitevidence.CopyUnreadablePlain, err)
	}
	return filepath.Join(resolved, ".git"), nil
}

// codexRunWorksInCopy is nil when workDir is the copy folder itself.
func codexRunWorksInCopy(copyDir, workDir string) error {
	copyInfo, copyErr := os.Stat(copyDir)
	workInfo, workErr := os.Stat(workDir)
	if copyErr == nil && workErr == nil && os.SameFile(copyInfo, workInfo) {
		return nil
	}
	return codexTurnRefusal(copyDir, fmt.Sprintf("its working folder is %q", workDir), nil)
}

// codexTurnRefusal is the spec's unsafe-copy turn text (#1979), word for word.
func codexTurnRefusal(copyDir, reason string, cause error) error {
	return &codexCopyRefusalError{text: fmt.Sprintf(
		"The helper's turn was refused: its isolated copy at %s could not be checked safely (%s). The copy stays at %s. Delegate new work instead.",
		copyDir, reason, copyDir), cause: cause}
}

// codexCopyRefusalError is a refused run whose text is the exact sentence the
// person sees; the underlying cause stays reachable with errors.Is/As.
type codexCopyRefusalError struct {
	text  string
	cause error
}

func (e *codexCopyRefusalError) Error() string { return e.text }

func (e *codexCopyRefusalError) Unwrap() error { return e.cause }

// codexRefuseUnsafeCopy is the refusal Run returns before anything starts:
// nil for a run without a copy or with a copy that passes the checks.
func codexRefuseUnsafeCopy(opts RunOptions) error {
	if opts.IsolatedCopyDir == "" {
		return nil
	}
	_, err := codexCopyGitDir(opts.IsolatedCopyDir, opts.IsolatedCopySourceRepo, opts.WorkDir)
	return err
}

// codexWritableDirArgs returns the --add-dir arguments for a Codex run. A run
// without an isolated copy gets none. Run refuses an unsafe copy before it
// builds the arguments; should the copy change in between, no folder is opened
// (fail closed) and Codex's own sandbox refuses the helper's commits.
func codexWritableDirArgs(opts RunOptions) []string {
	if opts.IsolatedCopyDir == "" {
		return nil
	}
	gitDir, err := codexCopyGitDir(opts.IsolatedCopyDir, opts.IsolatedCopySourceRepo, opts.WorkDir)
	if err != nil {
		slog.Warn("runner/codex: the isolated copy's .git is not opened for writing (FR-011)",
			"run_id", opts.RunID, "copy", opts.IsolatedCopyDir, "error", err.Error())
		return nil
	}
	return []string{"--add-dir", gitDir}
}
