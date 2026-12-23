// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// Child copies (#1979, spec "delegation-isolated-workspace-spec.md"): a
// delegated child can work in its own linked git worktree of one project
// repository. These functions sit beside the plan-engine isolation ladder in
// isolation.go and never call into it (FR-018): no rung degrades to a shared
// subfolder, and removal is never forced.
//
//   - InspectRepository / SameRepository: the named folder must itself be a
//     repository (no upward search, R2), and identity is decided by resolved
//     real paths, never by a name or prefix (R9, FR-028). Both read the
//     repository with go-git, so no git program and no repository-supplied
//     callback runs, and they answer even where git is not installed.
//   - ResolveCopyBase: the cached origin/HEAD commit, else the HEAD commit,
//     with no network fetch (FR-008); an unborn repository is ErrNoCommits (R3).
//   - CreateChildCopy / CheckChildCopy / RemoveChildCopy: the engine's git
//     operations on a copy, run with repository-supplied callbacks disabled
//     (FR-029) and reporting git's own output on failure (D-A2, D5 row 2).
//     Clean/changed is always compared against the base saved at admission
//     (FR-012, FR-036).
//   - VerifyRecoveryCandidate: the crash-leftover check of FR-037.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

var (
	// ErrNotARepository: the named folder is missing, or is not itself the
	// top of a git repository (a folder inside some other repository's
	// working tree does not count; there is no upward search).
	ErrNotARepository = errors.New("gitevidence: not a git repository")
	// ErrNoCommits: the repository has no commit to base a copy on.
	ErrNoCommits = errors.New("gitevidence: repository has no commits")
	// ErrGitMissing: the git program is not installed (S5).
	ErrGitMissing = errors.New("gitevidence: git is not installed")
	// ErrCopyMissing: the copy folder is gone, so the end-of-copy check
	// cannot decide (FR-024); it never reports such a copy as clean.
	ErrCopyMissing = errors.New("gitevidence: isolated copy folder is missing")
	// ErrCopyNotAWorktree: the copy folder exists but is no longer the top
	// of its own checkout, so the end-of-copy check cannot decide.
	ErrCopyNotAWorktree = errors.New("gitevidence: isolated copy folder is not its own checkout")
)

// GitError is a failed engine git operation with git's own output, which
// notices quote (D-A2: "<git's own output, quoted>").
type GitError struct {
	Op     string
	Output string
	Err    error
}

func (e *GitError) Error() string {
	return fmt.Sprintf("gitevidence: git %s: %v (%s)", e.Op, e.Err, e.Output)
}

func (e *GitError) Unwrap() error { return e.Err }

// RepoIdentity is a repository's resolved real top level and git common
// directory (symlinks followed).
type RepoIdentity struct {
	TopLevel  string
	CommonDir string
}

// SameRepository reports whether two identities name one repository: the
// same top level or the same git common directory (R9, FR-028). A linked
// worktree shares its main repository's common directory, so it matches.
func SameRepository(a, b RepoIdentity) bool {
	return a.TopLevel == b.TopLevel || a.CommonDir == b.CommonDir
}

// GitAvailable reports whether the git program is installed (R4).
func GitAvailable() bool { return systemGitAvailable() }

// ChildCopyBranch is the branch name of a child session's copy (FR-008).
func ChildCopyBranch(childSessionID string) string {
	return "worktree-" + childSessionID
}

// InspectRepository resolves dir and returns its identity. dir itself must
// hold the repository's ".git" (a folder, or a gitdir file of a linked
// worktree); otherwise the result is ErrNotARepository.
func InspectRepository(dir string) (RepoIdentity, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RepoIdentity{}, fmt.Errorf("%w: %s does not exist", ErrNotARepository, dir)
		}
		return RepoIdentity{}, fmt.Errorf("gitevidence: resolve %s: %w", dir, err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return RepoIdentity{}, fmt.Errorf("gitevidence: resolve %s: %w", dir, err)
	}
	gitDir, err := resolveDotGit(resolved)
	if err != nil {
		return RepoIdentity{}, err
	}
	commonDir, err := resolveCommonDir(gitDir)
	if err != nil {
		return RepoIdentity{}, err
	}
	return RepoIdentity{TopLevel: resolved, CommonDir: commonDir}, nil
}

// resolveDotGit returns the real git directory of the checkout at top.
func resolveDotGit(top string) (string, error) {
	dotGit := filepath.Join(top, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s has no .git of its own", ErrNotARepository, top)
		}
		return "", fmt.Errorf("gitevidence: read %s: %w", dotGit, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		resolved, rerr := filepath.EvalSymlinks(dotGit)
		if rerr != nil {
			return "", fmt.Errorf("%w: %s: %w", ErrNotARepository, dotGit, rerr)
		}
		st, serr := os.Stat(resolved)
		if serr != nil || !st.IsDir() {
			return "", fmt.Errorf("%w: %s is not a git directory", ErrNotARepository, dotGit)
		}
		return resolved, nil
	}
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		return "", fmt.Errorf("gitevidence: read %s: %w", dotGit, err)
	}
	line := strings.TrimSpace(string(raw))
	target, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return "", fmt.Errorf("%w: %s is neither a folder nor a gitdir file", ErrNotARepository, dotGit)
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(top, target)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", fmt.Errorf("%w: gitdir %s of %s: %w", ErrNotARepository, target, top, err)
	}
	return resolved, nil
}

// resolveCommonDir follows a linked worktree's "commondir" file; a main
// repository's git directory is its own common directory.
func resolveCommonDir(gitDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if errors.Is(err, os.ErrNotExist) {
		return gitDir, nil
	}
	if err != nil {
		return "", fmt.Errorf("gitevidence: read commondir of %s: %w", gitDir, err)
	}
	common := strings.TrimSpace(string(raw))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	resolved, err := filepath.EvalSymlinks(common)
	if err != nil {
		return "", fmt.Errorf("%w: common dir %s of %s: %w", ErrNotARepository, common, gitDir, err)
	}
	return resolved, nil
}

// openNamedRepository opens dir with go-git after InspectRepository has
// confirmed dir itself is the repository.
func openNamedRepository(dir string) (*git.Repository, error) {
	if _, err := InspectRepository(dir); err != nil {
		return nil, err
	}
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{
		DetectDotGit:          false,
		EnableDotGitCommonDir: true,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNotARepository, dir, err)
	}
	return repo, nil
}

// ResolveCopyBase returns the commit a new copy of dir is based on: the
// cached origin/HEAD commit when the repository has one (it wins over any
// local HEAD state, a detached HEAD included), else the HEAD commit. Nothing
// is fetched (FR-008). A repository with neither is ErrNoCommits (R3).
func ResolveCopyBase(dir string) (string, error) {
	repo, err := openNamedRepository(dir)
	if err != nil {
		return "", err
	}
	ref, err := repo.Reference(plumbing.NewRemoteHEADReferenceName("origin"), true)
	switch {
	case err == nil:
		return commitOf(repo, ref, "origin/HEAD")
	case !errors.Is(err, plumbing.ErrReferenceNotFound):
		return "", fmt.Errorf("gitevidence: read origin/HEAD of %s: %w", dir, err)
	}
	head, err := repo.Head()
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", fmt.Errorf("%w: %s", ErrNoCommits, dir)
	}
	if err != nil {
		return "", fmt.Errorf("gitevidence: read HEAD of %s: %w", dir, err)
	}
	return commitOf(repo, head, "HEAD")
}

func commitOf(repo *git.Repository, ref *plumbing.Reference, what string) (string, error) {
	c, err := repo.CommitObject(ref.Hash())
	if err != nil {
		return "", fmt.Errorf("gitevidence: %s (%s) is not a readable commit: %w", what, ref.Hash(), err)
	}
	return c.Hash.String(), nil
}

// BranchExists reports whether dir's repository has a local branch named
// branch (R6).
func BranchExists(dir, branch string) (bool, error) {
	repo, err := openNamedRepository(dir)
	if err != nil {
		return false, err
	}
	_, err = repo.Reference(plumbing.NewBranchReferenceName(branch), false)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("gitevidence: read branch %s of %s: %w", branch, dir, err)
	}
	return true, nil
}

// VerifyRecoveryCandidate reports whether copyDir is a leftover copy this
// session may adopt (FR-037): it exists, is a linked worktree of repoDir's
// repository, and is checked out on branch. A failed check is (false, nil);
// only an unreadable state is an error.
func VerifyRecoveryCandidate(repoDir, copyDir, branch string) (bool, error) {
	src, err := InspectRepository(repoDir)
	if err != nil {
		return false, err
	}
	cp, err := InspectRepository(copyDir)
	if errors.Is(err, ErrNotARepository) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if cp.CommonDir != src.CommonDir || cp.TopLevel == src.TopLevel {
		return false, nil
	}
	repo, err := openNamedRepository(copyDir)
	if err != nil {
		return false, err
	}
	head, err := repo.Storer.Reference(plumbing.HEAD)
	if err != nil {
		return false, fmt.Errorf("gitevidence: read HEAD of %s: %w", copyDir, err)
	}
	return head.Type() == plumbing.SymbolicReference &&
		head.Target() == plumbing.NewBranchReferenceName(branch), nil
}

// filterKeyPattern matches the filter driver commands git would run on
// checkout and status (clean, smudge, long-running process).
var filterKeyPattern = regexp.MustCompile(`^filter\.(.+)\.(clean|smudge|process)$`)

// engineGitArgs returns the leading "-c" arguments that switch off the
// callbacks a repository's configuration can make git run (FR-029): hooks,
// the file-system monitor and content filter drivers. Filter names are read
// from the configuration git itself sees (includes followed); reading
// configuration runs no callback.
func engineGitArgs(ctx context.Context, repoDir string) ([]string, error) {
	args := []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
	}
	out, err := runEngineGit(ctx, append(append([]string{}, args...),
		"-C", repoDir, "config", "--name-only", "--get-regexp", `^filter\.`)...)
	if err != nil {
		var ge *GitError
		// git config exits 1 when no key matches: no filter is configured.
		if errors.As(err, &ge) && ge.Output == "" {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
				return args, nil
			}
		}
		return nil, err
	}
	names := map[string]bool{}
	for _, key := range strings.Split(strings.TrimSpace(out), "\n") {
		if m := filterKeyPattern.FindStringSubmatch(strings.TrimSpace(key)); m != nil {
			names[m[1]] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		args = append(args,
			"-c", "filter."+n+".clean=",
			"-c", "filter."+n+".smudge=",
			"-c", "filter."+n+".process=",
			"-c", "filter."+n+".required=false",
		)
	}
	return args, nil
}

// runEngineGit runs git with the closed child environment and returns its
// standard output; a failure carries git's combined output.
func runEngineGit(ctx context.Context, args ...string) (string, error) {
	if !systemGitAvailable() {
		return "", ErrGitMissing
	}
	// #nosec G204 -- engine-internal git plumbing; every path is resolved by
	// the engine before the call, and no argument is raw agent input.
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(sandbox.ScrubGatewayEnv(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		op := "command"
		for i := 0; i < len(args); i++ {
			if args[i] == "-c" || args[i] == "-C" {
				i++
				continue
			}
			op = args[i]
			break
		}
		output := strings.TrimSpace(strings.TrimSpace(stderr.String()) + "\n" + strings.TrimSpace(stdout.String()))
		return "", &GitError{Op: op, Output: output, Err: err}
	}
	return stdout.String(), nil
}

// gitInRepo runs one engine git command in dir with callbacks disabled.
func gitInRepo(ctx context.Context, dir string, args ...string) (string, error) {
	pre, err := engineGitArgs(ctx, dir)
	if err != nil {
		return "", err
	}
	full := append(append(pre, "-C", dir), args...)
	return runEngineGit(ctx, full...)
}

// CreateChildCopy creates copyDir as a linked worktree of repoDir on a new
// branch at base (FR-007, FR-008). copyDir must not exist yet; the branch
// must not exist (git refuses, and the error carries git's output).
func CreateChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) error {
	if !systemGitAvailable() {
		return ErrGitMissing
	}
	if !isFullHexHash(base) {
		return fmt.Errorf("gitevidence: base %q is not a full commit id", base)
	}
	if _, err := os.Lstat(copyDir); err == nil {
		return fmt.Errorf("gitevidence: copy folder %s already exists", copyDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("gitevidence: check copy folder %s: %w", copyDir, err)
	}
	if err := os.MkdirAll(filepath.Dir(copyDir), 0o700); err != nil {
		return fmt.Errorf("gitevidence: prepare parent folder of %s: %w", copyDir, err)
	}
	_, err := gitInRepo(ctx, repoDir, "worktree", "add", "-b", branch, copyDir, base)
	return err
}

// CheckChildCopy reports whether the copy at copyDir changed against base,
// the commit saved at admission (FR-012, FR-036). Changed means a tracked
// change, a staged change, an untracked file, a rename, a deletion, or a
// HEAD or branch tip other than base; gitignored files alone do not count.
// A missing folder, a folder that is no longer its own checkout, or a
// missing branch is an error: the check could not decide (FR-024).
func CheckChildCopy(ctx context.Context, copyDir, branch, base string) (changed bool, err error) {
	info, err := os.Stat(copyDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("%w: %s", ErrCopyMissing, copyDir)
	}
	if err != nil {
		return false, fmt.Errorf("gitevidence: check copy folder %s: %w", copyDir, err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%w: %s is not a folder", ErrCopyMissing, copyDir)
	}
	if _, ierr := InspectRepository(copyDir); ierr != nil {
		return false, fmt.Errorf("%w: %s: %w", ErrCopyNotAWorktree, copyDir, ierr)
	}
	head, err := gitInRepo(ctx, copyDir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return false, err
	}
	tip, err := gitInRepo(ctx, copyDir, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(head) != base || strings.TrimSpace(tip) != base {
		return true, nil
	}
	status, err := gitInRepo(ctx, copyDir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return false, err
	}
	return status != "", nil
}

// RemovalResult says which parts of a copy a removal took away.
type RemovalResult struct {
	FolderRemoved bool
	BranchRemoved bool
}

// RemoveChildCopy removes a clean copy: first the worktree (never forced,
// so git refuses a copy with tracked changes or untracked files), then the
// branch, and the branch only while it still points at base. A failure
// stops there and is returned with what was removed so far, so a partial
// removal names its survivor (FR-027, D3 row 10). Nothing is retried.
func RemoveChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) (RemovalResult, error) {
	var res RemovalResult
	if !systemGitAvailable() {
		return res, ErrGitMissing
	}
	if !isFullHexHash(base) {
		return res, fmt.Errorf("gitevidence: base %q is not a full commit id", base)
	}
	if _, err := gitInRepo(ctx, repoDir, "worktree", "remove", copyDir); err != nil {
		return res, err
	}
	res.FolderRemoved = true
	if _, err := gitInRepo(ctx, repoDir, "update-ref", "-d", "refs/heads/"+branch, base); err != nil {
		return res, err
	}
	res.BranchRemoved = true
	return res, nil
}

// AdmissionLeftover is what a settled admission copy left on disk: the
// folder, the branch, or both. Empty means nothing remains.
type AdmissionLeftover struct {
	Folder string
	Branch string
}

// Empty reports whether nothing was left behind.
func (l AdmissionLeftover) Empty() bool { return l.Folder == "" && l.Branch == "" }

// SettleAdmissionCopy applies the narrow admission rule (#1979 FR-030, CA
// 15:27Z Q3) to the copy one admission created at copyDir on branch from
// base: it removes only a commit-free copy. A folder is removed only while
// it is a checkout whose HEAD is still base, through git worktree remove
// without force, so a dirty or locked copy stays. The branch is deleted only
// while it still points at base. A folder that is not a checkout (a partial
// creation) is never deleted; it is reported. Every refusal or failure is
// part of the returned leftover, and err joins the failures.
func SettleAdmissionCopy(ctx context.Context, repoDir, copyDir, branch, base string) (AdmissionLeftover, error) {
	var left AdmissionLeftover
	var errs []error
	if !systemGitAvailable() {
		return AdmissionLeftover{Folder: copyDir, Branch: branch}, ErrGitMissing
	}
	if !isFullHexHash(base) {
		return AdmissionLeftover{Folder: copyDir, Branch: branch}, fmt.Errorf("gitevidence: base %q is not a full commit id", base)
	}
	if _, err := os.Lstat(copyDir); err == nil {
		if ferr := settleAdmissionFolder(ctx, repoDir, copyDir, base); ferr != nil {
			left.Folder = copyDir
			errs = append(errs, ferr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		left.Folder = copyDir
		errs = append(errs, fmt.Errorf("gitevidence: check copy folder %s: %w", copyDir, err))
	}
	exists, err := BranchExists(repoDir, branch)
	switch {
	case err != nil:
		left.Branch = branch
		errs = append(errs, err)
	case exists:
		if _, derr := gitInRepo(ctx, repoDir, "update-ref", "-d", "refs/heads/"+branch, base); derr != nil {
			left.Branch = branch
			errs = append(errs, derr)
		}
	}
	return left, errors.Join(errs...)
}

func settleAdmissionFolder(ctx context.Context, repoDir, copyDir, base string) error {
	if _, err := InspectRepository(copyDir); err != nil {
		return fmt.Errorf("gitevidence: %s is not a checkout, so it is kept: %w", copyDir, err)
	}
	head, err := gitInRepo(ctx, copyDir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if strings.TrimSpace(head) != base {
		return fmt.Errorf("gitevidence: %s is not at its base commit, so it is kept", copyDir)
	}
	_, err = gitInRepo(ctx, repoDir, "worktree", "remove", copyDir)
	return err
}
