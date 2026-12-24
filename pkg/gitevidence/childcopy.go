// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// Child copies (#1979, spec "delegation-isolated-workspace-spec.md"): a
// delegated child can work in its own complete copy of one project
// repository, with its own .git folder. The source repository's .git is
// never shared with the copy: the copy receives the base commit by a fetch,
// and at the end the source takes the copy's branch back by a fetch. These
// functions sit beside the plan-engine isolation ladder in isolation.go and
// never call into it (FR-018).
//
//   - InspectRepository / SameRepositoryAt: the named folder must itself be
//     a repository (no upward search, R2), and identity is decided by file
//     identity, never by a name, a prefix or path text (R9, FR-028).
//   - ResolveCopyBase: the cached origin/HEAD commit, else the HEAD commit,
//     with no network fetch (FR-008); an unborn repository is ErrNoCommits (R3).
//   - CreateChildCopy: git init in the copy folder, a fetch of only the base
//     commit (with its history) from the source, the branch and its checkout,
//     and the source's origin URL and author identity in the copy's config.
//     No hardlinks, no shared object store, no alternates (FR-007, FR-008).
//   - FetchChildCopy / CheckChildCopy: at the end the source fetches only the
//     copy's branch, after the copy's .git passed VerifyCopyGitDir; the check
//     compares the fetched tip with the base and the copy's files with the
//     base using the source's git data and a private index (FR-012, FR-029,
//     FR-036). No engine git call reads the copy's configuration once the
//     helper has worked in it.
//   - RemoveChildCopy / SettleAdmissionCopy: the copy folder is deleted
//     without any git call; a link in its place is never followed.
//   - VerifyRecoveryCandidate: the crash-leftover check of FR-037, read from
//     the copy's files without running git.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	// ErrCopyUnsafe: the copy's .git is not a plain folder of its own (a
	// link, a gitdir file, a commondir pointer, alternates, or a link inside
	// its object store), so Omnipus neither fetches from it nor deletes it.
	ErrCopyUnsafe = errors.New("gitevidence: isolated copy's git folder is not a plain folder of its own")
	// ErrCopyFolderExists: the copy folder is already there, so a new copy
	// is not created in it and the folder is left untouched.
	ErrCopyFolderExists = errors.New("gitevidence: isolated copy folder already exists")
	// ErrGitDataOutside: the repository's git folder or its common folder
	// resolves outside the workspace the repository is named in (#1979).
	ErrGitDataOutside = errors.New("gitevidence: the repository's git data lies outside its workspace")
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
	// GitDir is the real git folder of the checkout at TopLevel (the
	// common folder itself, unless it is a linked worktree).
	GitDir string
}

// GitDataWithin is nil when id's git folder and common folder both lie
// inside root, compared by real path (symlinks followed) (#1979). A git
// folder or common folder elsewhere is ErrGitDataOutside, as a
// *CopyProblemError; a root that cannot be resolved is another error, so
// the caller refuses instead of skipping the check.
func (id RepoIdentity) GitDataWithin(root string) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("gitevidence: resolve %s: %w", root, err)
	}
	for _, dir := range []string{id.GitDir, id.CommonDir} {
		if dir == "" || !insideDir(realRoot, dir) {
			return copyProblem(ErrGitDataOutside, "the project's git data is not inside its workspace",
				fmt.Sprintf("git folder %s, common folder %s, workspace %s", id.GitDir, id.CommonDir, realRoot))
		}
	}
	return nil
}

// insideDir reports whether path is dir or lies below it.
func insideDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SameRepositoryAt reports whether id names the repository whose top
// folder is top (R9, FR-028), by file identity (os.SameFile), never by path
// text: id's top level is the same folder as top, or id's git common
// directory is the same folder as top/.git, or as the common directory a
// gitdir file at top/.git points to (a linked worktree shares its main
// repository's common directory). A top or top/.git that does not exist is
// (false, nil); every other failure to read either side is an error, so
// the caller can refuse instead of skipping the check.
func SameRepositoryAt(id RepoIdentity, top string) (bool, error) {
	same, err := sameFile(id.TopLevel, top)
	if err != nil || same {
		return same, err
	}
	dotGit := filepath.Join(top, ".git")
	info, err := os.Stat(dotGit)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("gitevidence: read %s: %w", dotGit, err)
	}
	if info.IsDir() {
		return sameFile(id.CommonDir, dotGit)
	}
	gitDir, err := resolveDotGit(top)
	if err != nil {
		return false, err
	}
	common, err := resolveCommonDir(gitDir)
	if err != nil {
		return false, err
	}
	return sameFile(id.CommonDir, common)
}

// sameFile reports whether a and b are the same file or folder. A b that
// does not exist is (false, nil); a missing a, or any other failure, is an
// error.
func sameFile(a, b string) (bool, error) {
	bi, err := os.Stat(b)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("gitevidence: read %s: %w", b, err)
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false, fmt.Errorf("gitevidence: read %s: %w", a, err)
	}
	return os.SameFile(ai, bi), nil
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
	return RepoIdentity{TopLevel: resolved, CommonDir: commonDir, GitDir: gitDir}, nil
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
// session may adopt (FR-037): its .git is a plain folder of its own (see
// VerifyCopyGitDir) and its HEAD names branch. Everything is read from the
// copy's files; no git program runs and no configuration is read. A failed
// check, a missing folder or an unsafe .git included, is (false, nil); only
// a state that could not be read is an error.
func VerifyRecoveryCandidate(copyDir, branch string) (bool, error) {
	if err := VerifyCopyGitDir(copyDir); err != nil {
		if errors.Is(err, ErrCopyMissing) || errors.Is(err, ErrCopyUnsafe) {
			return false, nil
		}
		return false, err
	}
	headFile := filepath.Join(copyDir, ".git", "HEAD")
	info, err := os.Lstat(headFile)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("gitevidence: read %s: %w", headFile, err)
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	raw, err := os.ReadFile(headFile)
	if err != nil {
		return false, fmt.Errorf("gitevidence: read %s: %w", headFile, err)
	}
	return strings.TrimSpace(string(raw)) == "ref: refs/heads/"+branch, nil
}

// CopyProblemError is a VerifyCopyGitDir or GitDataWithin refusal: Kind is
// ErrCopyMissing, ErrCopyUnsafe or ErrGitDataOutside, Plain the reason in plain words for a person ("its .git
// folder is a link"), Detail the path-level fact for logs.
type CopyProblemError struct {
	Kind   error
	Plain  string
	Detail string
}

func (e *CopyProblemError) Error() string { return e.Kind.Error() + ": " + e.Detail }

func (e *CopyProblemError) Unwrap() error { return e.Kind }

func copyProblem(kind error, plain, detail string) error {
	return &CopyProblemError{Kind: kind, Plain: plain, Detail: detail}
}

// PlainCopyProblem is the plain-words reason of a VerifyCopyGitDir error:
// the rule that failed, or, when the check itself could not run, "it could
// not be checked: " and the system's reason (for example "permission
// denied").
func PlainCopyProblem(err error) string {
	var problem *CopyProblemError
	if errors.As(err, &problem) {
		return problem.Plain
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return "it could not be checked: " + pathErr.Err.Error()
	}
	return "it could not be checked: " + err.Error()
}

// VerifyCopyGitDir is nil when copyDir is a plain copy of its own: a real
// folder (not a link) whose .git is a plain folder of its own: not a link,
// not a gitdir file, with no commondir pointer, no objects/info/alternates,
// and no link or special file anywhere inside objects/. Only then may the
// source fetch from it (FR-029), and only then may a turn run in it. A
// missing folder is ErrCopyMissing, a failed rule ErrCopyUnsafe (both as a
// *CopyProblemError), and a state that could not be read another error.
func VerifyCopyGitDir(copyDir string) error {
	info, err := os.Lstat(copyDir)
	if errors.Is(err, os.ErrNotExist) {
		return copyProblem(ErrCopyMissing, "the folder is missing", copyDir)
	}
	if err != nil {
		return fmt.Errorf("gitevidence: check copy folder %s: %w", copyDir, err)
	}
	if !info.IsDir() {
		return copyProblem(ErrCopyUnsafe, "its place holds a link or a file instead of a folder", copyDir+" is not a folder")
	}
	gitDir := filepath.Join(copyDir, ".git")
	if err := requirePlainDir(gitDir, "its .git folder"); err != nil {
		return err
	}
	for _, pointer := range []struct{ rel, plain string }{
		{"commondir", "its .git folder points to another repository's data"},
		{filepath.Join("objects", "info", "alternates"), "its .git folder borrows objects from another repository"},
	} {
		p := filepath.Join(gitDir, pointer.rel)
		_, err := os.Lstat(p)
		if err == nil {
			return copyProblem(ErrCopyUnsafe, pointer.plain, p+" exists")
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("gitevidence: check %s: %w", p, err)
		}
	}
	objects := filepath.Join(gitDir, "objects")
	if err := requirePlainDir(objects, "its .git objects folder"); err != nil {
		return err
	}
	return filepath.WalkDir(objects, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("gitevidence: check %s: %w", p, walkErr)
		}
		if t := d.Type(); t&os.ModeSymlink != 0 || (!t.IsDir() && !t.IsRegular()) {
			return copyProblem(ErrCopyUnsafe, "its .git objects folder holds a link or a special file", p+" is a link or a special file")
		}
		return nil
	})
}

// requirePlainDir is nil when p is a folder and not a link; name is the
// folder in plain words ("its .git folder").
func requirePlainDir(p, name string) error {
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return copyProblem(ErrCopyUnsafe, name+" is missing", p+" is missing")
	}
	if err != nil {
		return fmt.Errorf("gitevidence: check %s: %w", p, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return copyProblem(ErrCopyUnsafe, name+" is a link", p+" is not a plain folder")
	}
	if !info.IsDir() {
		return copyProblem(ErrCopyUnsafe, name+" is a file, not a folder", p+" is not a plain folder")
	}
	return nil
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
	return runEngineGitInput(ctx, "", "", args...)
}

// runEngineGitInput is runEngineGit with a private index file and stdin
// text ("" for none of either). With an index file, git also takes no
// optional locks. The environment is built here from fixed entries only, so
// the closed child environment stays the single environment source.
func runEngineGitInput(ctx context.Context, indexFile, stdin string, args ...string) (string, error) {
	if !systemGitAvailable() {
		return "", ErrGitMissing
	}
	// #nosec G204 -- engine-internal git plumbing; every path is resolved by
	// the engine before the call, and no argument is raw agent input.
	cmd := exec.CommandContext(ctx, "git", args...)
	env := append(sandbox.ScrubGatewayEnv(), "GIT_TERMINAL_PROMPT=0")
	if indexFile != "" {
		env = append(env, "GIT_INDEX_FILE="+indexFile, "GIT_OPTIONAL_LOCKS=0")
	}
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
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
			if strings.HasPrefix(args[i], "--git-dir=") || strings.HasPrefix(args[i], "--work-tree=") {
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

// CreateChildCopy creates copyDir as a complete copy of repoDir with its own
// .git folder, on a new branch at base (FR-007, FR-008): git init in the
// copy folder, a fetch of only base (with its full history) from the source
// into the branch, the source's origin URL and author identity written into
// the copy's configuration, and a checkout of the branch. Nothing is shared
// with the source: no hardlinks, no shared object store, no alternates. The
// source repository is only read. Every call runs with the repository
// callbacks the source's configuration names disabled (FR-029); the copy's
// configuration at this point is the one written here. copyDir must not
// exist yet (ErrCopyFolderExists); a failure part-way leaves a partial
// folder that the caller settles.
func CreateChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) error {
	if !systemGitAvailable() {
		return ErrGitMissing
	}
	if !isFullHexHash(base) {
		return fmt.Errorf("gitevidence: base %q is not a full commit id", base)
	}
	if _, err := os.Lstat(copyDir); err == nil {
		return fmt.Errorf("%w: %s", ErrCopyFolderExists, copyDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("gitevidence: check copy folder %s: %w", copyDir, err)
	}
	src, err := InspectRepository(repoDir)
	if err != nil {
		return err
	}
	pre, err := engineGitArgs(ctx, src.TopLevel)
	if err != nil {
		return err
	}
	settings, err := copySettingsFromSource(ctx, src.TopLevel)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(copyDir), 0o700); err != nil {
		return fmt.Errorf("gitevidence: prepare parent folder of %s: %w", copyDir, err)
	}
	if err = os.Mkdir(copyDir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %s", ErrCopyFolderExists, copyDir)
		}
		return fmt.Errorf("gitevidence: create copy folder %s: %w", copyDir, err)
	}
	// protocol.version=2 lets the fetch name one commit by its id, whatever
	// protocol version a user configuration asks for.
	pre = append(pre, "-c", "protocol.version=2")
	run := func(args ...string) error {
		_, runErr := runEngineGit(ctx, append(append([]string{}, pre...), args...)...)
		return runErr
	}
	if err = run("init", "-q", "--template=", copyDir); err != nil {
		return err
	}
	if err = run("-C", copyDir, "fetch", "-q", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules",
		src.TopLevel, base+":refs/heads/"+branch); err != nil {
		return err
	}
	for _, kv := range settings {
		if err = run("-C", copyDir, "config", "--local", kv[0], kv[1]); err != nil {
			return err
		}
	}
	return run("-C", copyDir, "checkout", "-q", branch)
}

// copySettingsFromSource returns the settings a copy takes over from its
// source so that commit and push work as in the source: the origin URL
// (with the usual fetch rule) and the author identity, each only when the
// source has it.
func copySettingsFromSource(ctx context.Context, srcTop string) ([][2]string, error) {
	var settings [][2]string
	for _, key := range []string{"remote.origin.url", "user.name", "user.email"} {
		value, ok, err := gitConfigValue(ctx, srcTop, key)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		settings = append(settings, [2]string{key, value})
		if key == "remote.origin.url" {
			settings = append(settings, [2]string{"remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*"})
		}
	}
	return settings, nil
}

// gitConfigValue reads one configuration value of the repository at dir;
// ok is false when the key is not set.
func gitConfigValue(ctx context.Context, dir, key string) (value string, ok bool, err error) {
	out, err := gitInRepo(ctx, dir, "config", "--get", key)
	if err != nil {
		if isExitCode(err, 1) {
			return "", false, nil
		}
		return "", false, err
	}
	return strings.TrimRight(out, "\n"), true, nil
}

// isExitCode reports whether err is a git run that exited with code.
func isExitCode(err error, code int) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == code
}

// FetchChildCopy takes the copy's branch over into the source repository
// (end of the run, after every process of the helper is gone): the source
// fetches only refs/heads/<branch> from copyDir's .git into its own branch
// of the same name. The copy is checked first with VerifyCopyGitDir; when
// that fails nothing is fetched and the error says why. The fetch runs in
// the source with its callbacks disabled; it reads no configuration of the
// copy beyond what serving a fetch reads, and never forces an existing
// source branch.
func FetchChildCopy(ctx context.Context, repoDir, copyDir, branch string) error {
	if err := VerifyCopyGitDir(copyDir); err != nil {
		return err
	}
	_, err := gitInRepo(ctx, repoDir, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules",
		filepath.Join(copyDir, ".git"), "refs/heads/"+branch+":refs/heads/"+branch)
	return err
}

// CheckChildCopy reports whether the copy at copyDir changed against base,
// the commit saved at admission (FR-012, FR-036). It needs no fetch: a clean
// copy is removed without its branch ever reaching the project, and only a
// changed copy is fetched. Changed means: the copy has no branch named
// branch, or HEAD or any branch (its own included), tag, stash or other ref
// of the copy names a commit other than base (read from the copy's files,
// see copyRefs); a nested repository (a .git anywhere below the copy's top);
// or a file in the copy that differs from base (modified, deleted, renamed,
// or untracked; an ignored file counts only when the rule hiding it comes
// from a .gitignore base did not have, see ignoredByNewRule). The files are
// compared with the source's git folder, which already has base, and a
// private index, submodules ignored, so no configuration of the copy is
// read. A missing folder, a copy whose .git is not a plain folder of its
// own, or refs that cannot be read is an error: the check could not decide
// (FR-024).
func CheckChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) (changed bool, err error) {
	if verr := VerifyCopyGitDir(copyDir); verr != nil {
		if errors.Is(verr, ErrCopyUnsafe) {
			return false, fmt.Errorf("%w: %w", ErrCopyNotAWorktree, verr)
		}
		return false, verr
	}
	refs, err := copyRefs(copyDir)
	if err != nil {
		return false, err
	}
	if _, ok := refs["refs/heads/"+branch]; !ok {
		return true, nil // its own branch is gone: keep the copy as it is
	}
	// Work committed anywhere in the copy (its branch, another branch, a
	// tag, a stash, a detached HEAD) is lost if the copy is removed: any ref
	// away from base counts as changed.
	for _, sha := range refs {
		if sha != base {
			return true, nil
		}
	}
	nested, err := hasNestedRepository(copyDir)
	if err != nil || nested {
		return nested, err
	}
	return filesDifferFromBase(ctx, repoDir, copyDir, base)
}

// hasNestedRepository reports whether any ".git" entry (folder, file or
// link) exists below copyDir other than the copy's own .git. Links are not
// followed.
func hasNestedRepository(copyDir string) (bool, error) {
	own := filepath.Join(copyDir, ".git")
	found := false
	err := filepath.WalkDir(copyDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("gitevidence: check %s: %w", p, walkErr)
		}
		if p == own {
			return filepath.SkipDir
		}
		if d.Name() == ".git" {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

// copyRefs reads, from the copy's files alone (no git program, no
// configuration), every commit its refs name: HEAD, each branch, tag,
// stash and other ref under refs/ (loose files and packed-refs), and the
// HEAD of every worktree added inside the copy. Symbolic refs are followed;
// one that leads nowhere (an unborn branch) maps to "". A ref store this
// reader does not understand, a link or an unreadable entry is an error.
func copyRefs(copyDir string) (map[string]string, error) {
	gitDir := filepath.Join(copyDir, ".git")
	if _, err := os.Lstat(filepath.Join(gitDir, "reftable")); err == nil {
		return nil, fmt.Errorf("%w: %s uses a ref store that cannot be read from its files", ErrCopyUnsafe, copyDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("gitevidence: check %s: %w", gitDir, err)
	}
	raw := map[string]string{}
	readRefFile := func(name, p string) error {
		info, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("gitevidence: read %s: %w", p, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %s is not a plain file", ErrCopyUnsafe, p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("gitevidence: read %s: %w", p, err)
		}
		raw[name] = strings.TrimSpace(string(data))
		return nil
	}
	packed := filepath.Join(gitDir, "packed-refs")
	if info, err := os.Lstat(packed); err == nil {
		// Same plain-file rule as every other ref file: a link, a pipe or
		// another special file keeps the copy and is never opened.
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s is not a plain file", ErrCopyUnsafe, packed)
		}
		data, readErr := os.ReadFile(packed)
		if readErr != nil {
			return nil, fmt.Errorf("gitevidence: read %s: %w", packed, readErr)
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
				continue
			}
			sha, name, ok := strings.Cut(line, " ")
			if !ok {
				return nil, fmt.Errorf("gitevidence: unreadable line in %s", packed)
			}
			raw[name] = sha
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("gitevidence: read %s: %w", packed, err)
	}
	refsDir := filepath.Join(gitDir, "refs")
	err := filepath.WalkDir(refsDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("gitevidence: read %s: %w", p, walkErr)
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(gitDir, p)
		if err != nil {
			return err
		}
		return readRefFile(filepath.ToSlash(rel), p)
	})
	if err != nil {
		return nil, err
	}
	if headErr := readRefFile("HEAD", filepath.Join(gitDir, "HEAD")); headErr != nil {
		return nil, headErr
	}
	worktrees := filepath.Join(gitDir, "worktrees")
	entries, err := os.ReadDir(worktrees)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("gitevidence: read %s: %w", worktrees, err)
	}
	for _, e := range entries {
		if wtErr := readRefFile("worktrees/"+e.Name()+"/HEAD", filepath.Join(worktrees, e.Name(), "HEAD")); wtErr != nil {
			return nil, wtErr
		}
	}
	resolved := make(map[string]string, len(raw))
	for name, value := range raw {
		for hops := 0; strings.HasPrefix(value, "ref:") && hops < 10; hops++ {
			value = raw[strings.TrimSpace(strings.TrimPrefix(value, "ref:"))]
		}
		if strings.HasPrefix(value, "ref:") {
			return nil, fmt.Errorf("gitevidence: symbolic ref %s in %s does not end", name, copyDir)
		}
		if value != "" && !isFullCommitID(value) {
			return nil, fmt.Errorf("gitevidence: ref %s in %s holds %q, not a commit name", name, copyDir, value)
		}
		resolved[name] = value
	}
	return resolved, nil
}

// isFullCommitID is true for a full SHA-1 or SHA-256 object name.
func isFullCommitID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// WorkOutsideBranch reports whether some of the helper's work is only in
// the copy and not on branch as the source now has it (after FetchChildCopy):
// a ref of the copy (HEAD, another branch, a tag, a stash, a worktree's
// HEAD) names a commit the source branch does not contain, the copy holds a
// nested repository, or the copy's files differ from the branch tip. The
// copy's refs are read from its files; commits are looked up in the source
// only. Any error is returned, and the caller must then not claim the work
// is all on the branch.
func WorkOutsideBranch(ctx context.Context, repoDir, copyDir, branch string) (bool, error) {
	if verr := VerifyCopyGitDir(copyDir); verr != nil {
		return false, verr
	}
	out, err := gitInRepo(ctx, repoDir, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return false, err
	}
	tip := strings.TrimSpace(out)
	refs, err := copyRefs(copyDir)
	if err != nil {
		return false, err
	}
	for name, sha := range refs {
		if name == "refs/heads/"+branch || sha == tip {
			continue
		}
		if sha == "" {
			return true, nil
		}
		kind, lookErr := gitInRepoInput(ctx, repoDir, sha+"\n", "cat-file", "--batch-check=%(objecttype)")
		if lookErr != nil {
			return false, lookErr
		}
		if strings.TrimSpace(kind) != "commit" {
			return true, nil // not in the source at all, or not a commit
		}
		_, err = gitInRepo(ctx, repoDir, "merge-base", "--is-ancestor", sha, tip)
		if isExitCode(err, 1) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
	nested, err := hasNestedRepository(copyDir)
	if err != nil || nested {
		return nested, err
	}
	return filesDifferFromBase(ctx, repoDir, copyDir, tip)
}

// gitInRepoInput is gitInRepo with stdin text.
func gitInRepoInput(ctx context.Context, dir, stdin string, args ...string) (string, error) {
	pre, err := engineGitArgs(ctx, dir)
	if err != nil {
		return "", err
	}
	full := append(append(pre, "-C", dir), args...)
	return runEngineGitInput(ctx, "", stdin, full...)
}

// filesDifferFromBase compares the copy's files with base using the
// source's git folder as the repository, copyDir as the work tree and a
// private index that holds base.
func filesDifferFromBase(ctx context.Context, repoDir, copyDir, base string) (bool, error) {
	src, err := InspectRepository(repoDir)
	if err != nil {
		return false, err
	}
	gitDir, err := resolveDotGit(src.TopLevel)
	if err != nil {
		return false, err
	}
	pre, err := engineGitArgs(ctx, src.TopLevel)
	if err != nil {
		return false, err
	}
	indexDir, err := os.MkdirTemp("", "omnipus-copy-check-")
	if err != nil {
		return false, fmt.Errorf("gitevidence: private index for %s: %w", copyDir, err)
	}
	defer func() { _ = os.RemoveAll(indexDir) }()
	indexFile := filepath.Join(indexDir, "index")
	args := append(append([]string{}, pre...),
		"-c", "core.splitIndex=false", "-c", "core.untrackedCache=false",
		"--git-dir="+gitDir, "--work-tree="+copyDir)
	run := func(stdin string, more ...string) (string, error) {
		return runEngineGitInput(ctx, indexFile, stdin, append(append([]string{}, args...), more...)...)
	}
	if _, err = run("", "read-tree", base); err != nil {
		return false, err
	}
	if _, err = run("", "update-index", "-q", "--refresh", "--ignore-submodules"); err != nil {
		return false, err
	}
	if _, err = run("", "diff-files", "--quiet", "--ignore-submodules=all"); err != nil {
		if isExitCode(err, 1) {
			return true, nil
		}
		return false, err
	}
	others, err := run("", "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return false, err
	}
	if others != "" {
		return true, nil
	}
	return ignoredByNewRule(run, base)
}

// ignoredByNewRule reports whether an ignored file or folder in the copy is
// hidden by a rule base did not have (FR-012): build and install leftovers
// that base's own .gitignore files (or the source's exclude settings) hide
// leave a copy clean, but a .gitignore the helper added could hide its own
// work, so a match from a .gitignore that is not in base counts as changed.
// A changed .gitignore of base is already a change (diff-files). run is the
// private-index git runner of filesDifferFromBase; every failure is returned
// so the check never decides "clean" without knowing.
func ignoredByNewRule(run func(stdin string, args ...string) (string, error), base string) (bool, error) {
	ignored, err := run("", "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil || ignored == "" {
		return false, err
	}
	matches, err := run(ignored, "check-ignore", "-v", "-z", "--stdin")
	if err != nil {
		if isExitCode(err, 1) {
			return false, nil // none of the listed paths is ignored by a rule
		}
		return false, err
	}
	// -v -z prints four fields per path: rule file, line, pattern, path.
	fields := strings.Split(strings.TrimSuffix(matches, "\x00"), "\x00")
	if len(fields)%4 != 0 {
		return false, fmt.Errorf("gitevidence: unexpected check-ignore output (%d fields)", len(fields))
	}
	sources := map[string]bool{}
	for i := 0; i < len(fields); i += 4 {
		// The source's own exclude settings are absolute paths outside the
		// copy; a .gitignore inside the copy is a path relative to its top.
		if src := fields[i]; src != "" && !filepath.IsAbs(src) {
			sources[src] = true
		}
	}
	if len(sources) == 0 {
		return false, nil
	}
	paths := make([]string, 0, len(sources))
	for src := range sources {
		paths = append(paths, src)
	}
	sort.Strings(paths)
	// One "<base>:<path>" per line; cat-file answers "<path> missing" for a
	// rule file base does not have. Paths are taken literally.
	var query strings.Builder
	for _, src := range paths {
		if strings.ContainsAny(src, "\n\r") {
			return true, nil // a rule file name git cannot look up literally: keep the copy
		}
		query.WriteString(base + ":" + filepath.ToSlash(src) + "\n")
	}
	answer, err := run(query.String(), "cat-file", "--batch-check=%(objecttype)")
	if err != nil {
		return false, err
	}
	lines := strings.Split(strings.TrimSuffix(answer, "\n"), "\n")
	if len(lines) != len(paths) {
		return false, fmt.Errorf("gitevidence: unexpected cat-file output (%d lines for %d rule files)", len(lines), len(paths))
	}
	for _, line := range lines {
		if line != "blob" {
			return true, nil // a rule file base does not have (or not a file there)
		}
	}
	return false, nil
}

// RemovalResult says which parts of a copy a removal took away.
type RemovalResult struct {
	FolderRemoved bool
	BranchRemoved bool
}

// RemoveChildCopy removes a clean copy at the end (FR-027): it checks the
// copy with CheckChildCopy first and removes nothing unless the check
// decided "clean". It then deletes the copy folder without any git call (a
// link in its place, or a linked parent folder, is never followed), and
// last deletes the source's branch, only while it still points at base. A
// failure stops there and is returned with what was removed so far, so a
// partial removal names its survivor (D3 row 10). Nothing is retried.
func RemoveChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) (RemovalResult, error) {
	var res RemovalResult
	if !isFullHexHash(base) {
		return res, fmt.Errorf("gitevidence: base %q is not a full commit id", base)
	}
	changed, err := CheckChildCopy(ctx, repoDir, copyDir, branch, base)
	if err != nil {
		return res, err
	}
	if changed {
		return res, fmt.Errorf("gitevidence: %s has changes against its base, so it is kept", copyDir)
	}
	if err = removeCopyFolder(copyDir); err != nil {
		return res, err
	}
	res.FolderRemoved = true
	exists, err := BranchExists(repoDir, branch)
	if err != nil {
		return res, err
	}
	if exists {
		if _, err = gitInRepo(ctx, repoDir, "update-ref", "-d", "refs/heads/"+branch, base); err != nil {
			return res, err
		}
	}
	res.BranchRemoved = true
	return res, nil
}

// removeCopyFolder deletes copyDir and everything in it without running
// git. A missing folder is nothing to do. copyDir and its parent folder
// must be real folders, not links, so the deletion never reaches through a
// link to somewhere else.
func removeCopyFolder(copyDir string) error {
	info, err := os.Lstat(copyDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("gitevidence: check copy folder %s: %w", copyDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("gitevidence: %s is not a plain folder, so it is not removed", copyDir)
	}
	parent := filepath.Dir(copyDir)
	pinfo, err := os.Lstat(parent)
	if err != nil {
		return fmt.Errorf("gitevidence: check folder %s: %w", parent, err)
	}
	if pinfo.Mode()&os.ModeSymlink != 0 || !pinfo.IsDir() {
		return fmt.Errorf("gitevidence: %s is not a plain folder, so %s is not removed", parent, copyDir)
	}
	if err = os.RemoveAll(copyDir); err != nil {
		return fmt.Errorf("gitevidence: remove copy folder %s: %w", copyDir, err)
	}
	return nil
}

// AdmissionLeftover is what a settled admission copy left on disk: the
// folder, or nothing.
type AdmissionLeftover struct {
	Folder string
}

// Empty reports whether nothing was left behind.
func (l AdmissionLeftover) Empty() bool { return l.Folder == "" }

// SettleAdmissionCopy removes the copy folder one admission created at
// copyDir and could not bind (#1979 FR-030): the folder belongs to this
// same attempt and no helper has worked in it, so it is deleted without any
// git call, never through a link. The source repository holds nothing of
// the copy (the branch exists only in the copy until the end-of-run fetch),
// so nothing else is settled. A folder that could not be removed is the
// returned leftover, with the reason as err.
func SettleAdmissionCopy(copyDir string) (AdmissionLeftover, error) {
	if err := removeCopyFolder(copyDir); err != nil {
		return AdmissionLeftover{Folder: copyDir}, err
	}
	return AdmissionLeftover{}, nil
}
