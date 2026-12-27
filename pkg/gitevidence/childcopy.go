// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// Child copies (#1979, spec "delegation-isolated-workspace-spec.md"): a
// delegated child can work in its own copy of one project repository,
// with its own .git folder. The copy reads the source's history through one
// alternates line naming the source's objects folder (read only for the
// helper); nothing else of the source's .git is shared with the copy,
// and at the end the source takes the copy's new commits and branch back,
// both without a git transfer command between the two (see "Engine git"
// below). These
// functions sit beside the plan-engine isolation ladder in isolation.go and
// never call into it (FR-018).
//
//   - InspectRepository / SameRepositoryAt: the named folder must itself be
//     a repository (no upward search, R2), and identity is decided by file
//     identity, never by a name, a prefix or path text (R9, FR-028).
//   - ResolveCopyBase: the cached origin/HEAD commit, else the HEAD commit,
//     with no network fetch (FR-008); an unborn repository is ErrNoCommits (R3).
//   - CreateChildCopy: git init in the copy folder, one alternates line
//     naming the source's own objects folder (the copy reads the source's
//     history there and keeps its new objects itself), the branch and its
//     checkout, and the source's origin URL and author identity in the
//     copy's config. No hardlinks; nothing is written into the source
//     (FR-007, FR-008).
//   - FetchChildCopy / CheckChildCopy: at the end the source takes only the
//     copy's branch, after the copy's .git passed VerifyCopyGitDir; the check
//     compares the copy's refs with the base and the copy's files with the
//     base using the source's objects and a private index (FR-012, FR-029,
//     FR-036). No engine git call reads the copy's or the source's
//     configuration.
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
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/storage"

	"github.com/elicify-ai/omnipus/pkg/logger"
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
	// link, a gitdir file, a commondir pointer, an alternates file other
	// than the one line Omnipus wrote, or a link inside its object store),
	// so Omnipus neither fetches from it nor deletes it.
	ErrCopyUnsafe = errors.New("gitevidence: isolated copy's git folder is not a plain folder of its own")
	// ErrCopyUnreadable: the copy check could not read the copy's git data,
	// so it could not decide (FR-029, D-A5).
	ErrCopyUnreadable = errors.New("gitevidence: isolated copy's git data could not be read")
	// ErrCopyFolderExists: the copy folder is already there, so a new copy
	// is not created in it and the folder is left untouched.
	ErrCopyFolderExists = errors.New("gitevidence: isolated copy folder already exists")
	// ErrGitDataOutside: the repository's git folder or its common folder
	// resolves outside the workspace the repository is named in (#1979).
	ErrGitDataOutside = errors.New("gitevidence: the repository's git data lies outside its workspace")
	// ErrRefStore: the repository keeps its refs in a store Omnipus does not
	// write (reftable), so no branch is written into it.
	ErrRefStore = errors.New("gitevidence: the repository's ref store cannot be written safely")
	// ErrSHA256Repository: the repository names its objects with SHA-256,
	// which the branch writer does not support; no copy is made.
	ErrSHA256Repository = errors.New("gitevidence: SHA-256 repositories are not supported for isolated copies")
	// errNotPlainFile: a file the engine reads itself is a link or a special
	// file (a named pipe, a socket or a device), so it is not opened.
	errNotPlainFile = errors.New("gitevidence: not a plain file")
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
func VerifyRecoveryCandidate(copyDir, sourceRepo, branch string) (bool, error) {
	if err := VerifyCopyGitDir(copyDir, sourceRepo); err != nil {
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
	// Cause is the error the check met when it could not read the copy
	// (Kind ErrCopyUnreadable); nil otherwise.
	Cause error
}

func (e *CopyProblemError) Error() string { return e.Kind.Error() + ": " + e.Detail }

// Unwrap reports Kind and, when the check could not read the copy, the
// error it met.
func (e *CopyProblemError) Unwrap() []error {
	if e.Cause == nil {
		return []error{e.Kind}
	}
	return []error{e.Kind, e.Cause}
}

// CopyUnreadablePlain is the reason a person reads for every copy check
// error that is neither "missing" nor "unsafe" (FR-029, D-A5): one
// sentence for all of them, with no system text.
const CopyUnreadablePlain = "Omnipus could not read all of its git data"

// ErrCopyFilesUnreadable is a copy whose working files (outside its .git)
// could not all be read: a folder the end-of-copy check walks, or a file
// git reports as changed or new that the check opens.
var ErrCopyFilesUnreadable = errors.New("gitevidence: isolated copy's files could not be read")

// CopyFilesUnreadablePlain is the reason a person reads when the copy's
// working files could not all be read, in the walk or when a changed or
// new file is opened (FR-029): one sentence, no system text; the folder
// and the system error go to the log.
const CopyFilesUnreadablePlain = "Omnipus could not read all files in this copy"

// unreadableCopyProblem returns err unchanged when it already names a copy
// problem, or an unsafe or missing copy. Any other error is a read error:
// the copy folder and the system error go to the log as a warning, and the
// person reads plain (kind and the error stay reachable with errors.Is).
func unreadableCopyProblem(copyDir string, err error, kind error, plain, logMsg string) error {
	var problem *CopyProblemError
	if errors.As(err, &problem) || errors.Is(err, ErrCopyUnsafe) || errors.Is(err, ErrCopyMissing) {
		return err
	}
	logger.WarnCF("gitevidence", logMsg, map[string]any{
		"copy":  copyDir,
		"error": err.Error(),
	})
	return &CopyProblemError{Kind: kind, Plain: plain, Detail: err.Error(), Cause: err}
}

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
		return "it could not be checked: " + withoutPrefix(pathErr.Err.Error())
	}
	return "it could not be checked: " + withoutPrefix(err.Error())
}

// VerifyCopyGitDir is nil when copyDir is a plain copy of its own: a real
// folder (not a link) whose .git is a plain folder of its own: not a link,
// not a gitdir file, with no commondir pointer, an objects/info/alternates
// that is a plain file holding exactly the one line Omnipus wrote (the
// objects folder of the project at sourceRepo, ProjectObjectsDir), and no
// link or special file anywhere inside objects/. Only then may the source
// fetch from it (FR-029), and only then may a turn run in it. A missing
// folder is ErrCopyMissing, a failed rule ErrCopyUnsafe, and a state that
// could not be read ErrCopyUnreadable, all as a *CopyProblemError. A
// project that was moved or deleted, so that its objects folder cannot be
// found or read, is ErrCopyUnreadable. For ErrCopyUnreadable the path and
// the error met go to the log, and the reason a person reads is
// CopyUnreadablePlain.
func VerifyCopyGitDir(copyDir, sourceRepo string) error {
	_, err := VerifiedProjectObjectsDir(copyDir, sourceRepo)
	return err
}

// VerifiedProjectObjectsDir is VerifyCopyGitDir that also returns, when the
// check passed, the project objects folder it compared the copy's
// alternates line with: the exact value a turn in the copy may read
// (FR-008). On any failure the folder is "".
func VerifiedProjectObjectsDir(copyDir, sourceRepo string) (string, error) {
	objects, err := verifyCopyGitDir(copyDir, sourceRepo)
	if err == nil {
		return objects, nil
	}
	var problem *CopyProblemError
	if errors.As(err, &problem) {
		return "", err
	}
	logger.WarnCF("gitevidence", "isolated copy check could not read the git data", map[string]any{
		"copy":  copyDir,
		"error": err.Error(),
	})
	return "", &CopyProblemError{Kind: ErrCopyUnreadable, Plain: CopyUnreadablePlain, Detail: err.Error(), Cause: err}
}

func verifyCopyGitDir(copyDir, sourceRepo string) (string, error) {
	info, err := os.Lstat(copyDir)
	if errors.Is(err, os.ErrNotExist) {
		return "", copyProblem(ErrCopyMissing, "the folder is missing", copyDir)
	}
	if err != nil {
		return "", fmt.Errorf("gitevidence: check copy folder %s: %w", copyDir, err)
	}
	if !info.IsDir() {
		return "", copyProblem(ErrCopyUnsafe, "its place holds a link or a file instead of a folder", copyDir+" is not a folder")
	}
	gitDir := filepath.Join(copyDir, ".git")
	if err = requirePlainDir(gitDir, "its .git folder"); err != nil {
		return "", err
	}
	commondir := filepath.Join(gitDir, "commondir")
	if _, err = os.Lstat(commondir); err == nil {
		return "", copyProblem(ErrCopyUnsafe, "its .git folder points to another repository's data", commondir+" exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("gitevidence: check %s: %w", commondir, err)
	}
	objects := filepath.Join(gitDir, "objects")
	if err = requirePlainDir(objects, "its .git objects folder"); err != nil {
		return "", err
	}
	projectObjects, err := verifyCopyAlternates(filepath.Join(objects, "info", "alternates"), sourceRepo)
	if err != nil {
		return "", err
	}
	if err := filepath.WalkDir(objects, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("gitevidence: check %s: %w", p, walkErr)
		}
		if t := d.Type(); t&os.ModeSymlink != 0 || (!t.IsDir() && !t.IsRegular()) {
			return copyProblem(ErrCopyUnsafe, "its .git objects folder holds a link or a special file", p+" is a link or a special file")
		}
		return nil
	}); err != nil {
		return "", err
	}
	return projectObjects, nil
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

// copyAlternatesPlain is the reason a person reads when the copy's link to
// the project's history is not the one Omnipus wrote.
const copyAlternatesPlain = "its link to the project's history was changed"

// copyAlternatesLimit is the largest alternates file read: one line naming
// a folder.
const copyAlternatesLimit = 1 << 16

// ProjectObjectsDir is the objects folder of the project at sourceRepo: the
// one line a copy's objects/info/alternates holds, and the one folder a
// helper in the copy may read in the project (FR-008). It is the real path
// of the project's common git folder joined with "objects".
func ProjectObjectsDir(sourceRepo string) (string, error) {
	src, err := InspectRepository(sourceRepo)
	if err != nil {
		return "", err
	}
	return src.objectsDir(), nil
}

// ProjectLinkRoot is the folder from which the kernel rule for objects, the
// project objects folder of the project at sourceRepo, is opened without
// following links (#1979 FR-011). The root itself is reached with links, so
// it must lie above every folder that could be swapped for a link. It is the
// folder that holds the topmost .git on the way to objects: p for
// p/.git/objects, the main repository's folder for a linked worktree, and
// super for a submodule's super/.git/modules/mod/objects (nested ones too).
// With no .git on the way it is the project's own folder when objects lies
// below it, otherwise the folder above the project's common git folder.
func ProjectLinkRoot(sourceRepo, objects string) (string, error) {
	obj := filepath.Clean(objects)
	if root, ok := topmostDotGitHolder(obj); ok {
		return root, nil
	}
	src, err := InspectRepository(sourceRepo)
	if err != nil {
		return "", err
	}
	top := filepath.Clean(src.TopLevel)
	if strings.HasPrefix(obj, top+string(filepath.Separator)) {
		return top, nil
	}
	return filepath.Dir(filepath.Dir(obj)), nil
}

// topmostDotGitHolder is the folder holding the first ".git" element of the
// absolute path p, and whether p has one below the file system root.
func topmostDotGitHolder(p string) (string, bool) {
	vol := filepath.VolumeName(p)
	rest := strings.TrimPrefix(p[len(vol):], string(filepath.Separator))
	holder := vol + string(filepath.Separator)
	for _, elem := range strings.Split(rest, string(filepath.Separator)) {
		if elem == ".git" {
			return filepath.Clean(holder), holder != vol+string(filepath.Separator)
		}
		holder = filepath.Join(holder, elem)
	}
	return "", false
}

// verifyCopyAlternates is nil when p, the copy's objects/info/alternates, is
// a plain file holding exactly one line, the objects folder of the project
// at sourceRepo, and that folder is a folder Omnipus can read. A missing
// file, a link, a special file, another line or an extra line fails the
// rule (ErrCopyUnsafe); a project whose objects folder cannot be found or
// read was moved or deleted, so the check cannot decide.
func verifyCopyAlternates(p, sourceRepo string) (string, error) {
	data, err := readPlainFile(p, copyAlternatesLimit)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", copyProblem(ErrCopyUnsafe, copyAlternatesPlain, p+" is missing")
	case errors.Is(err, errNotPlainFile):
		return "", copyProblem(ErrCopyUnsafe, copyAlternatesPlain, p+" is a link or a special file")
	case err != nil:
		return "", fmt.Errorf("gitevidence: check %s: %w", p, err)
	}
	line, rest, _ := strings.Cut(string(data), "\n")
	if rest != "" || line == "" {
		return "", copyProblem(ErrCopyUnsafe, copyAlternatesPlain, p+" does not hold exactly one line")
	}
	// The expected line is worked out fresh on every check and compared
	// byte for byte; links in the copy's own line are not resolved, so a
	// project path that now leads elsewhere counts as changed.
	want, err := ProjectObjectsDir(sourceRepo)
	if err != nil {
		return "", fmt.Errorf("gitevidence: find the project's objects folder for %s: %w", p, err)
	}
	if line != want {
		return "", copyProblem(ErrCopyUnsafe, copyAlternatesPlain, p+" names "+line+", not "+want)
	}
	// The objects folder must be a real folder: a link there could aim the
	// helper's read access somewhere else.
	info, err := os.Lstat(want)
	if err != nil {
		return "", fmt.Errorf("gitevidence: read the project's objects folder %s: %w", want, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", copyProblem(ErrCopyUnsafe, copyAlternatesPlain, want+" is not a plain folder")
	}
	return want, nil
}

// writeCopyAlternates writes the copy's objects/info/alternates: exactly
// one line, the project's objects folder. The file is created new; one
// already there is an error.
func writeCopyAlternates(copyObjects, projectObjects string) error {
	info := filepath.Join(copyObjects, "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		return fmt.Errorf("gitevidence: prepare %s: %w", info, err)
	}
	p := filepath.Join(info, "alternates")
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("gitevidence: write %s: %w", p, err)
	}
	if _, err = f.WriteString(projectObjects + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("gitevidence: write %s: %w", p, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("gitevidence: write %s: %w", p, err)
	}
	return nil
}

// Engine git (FR-029, #1979): every git call that does work runs with an
// empty git folder Omnipus made itself (engineGitDir) as its git folder,
// never with the project's or the copy's, so no setting, hook, filter,
// file-system monitor or transfer command of either repository is read.
// Objects come from GIT_OBJECT_DIRECTORY, files from --work-tree. The
// system and global settings are switched off, and so is the lazy fetch of
// missing objects. Branches are written without git, with go-git, into the
// common git folder. The only git calls left with a repository of the
// person as their git folder are pure lookups of settings (gitLookup).

// engineEnv lists the variables an engine git call that does work adds to
// the closed child environment: no prompt, no system or global settings and
// no lazy fetch, plus extra.
func engineEnv(extra ...string) []string {
	return append([]string{
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_NO_LAZY_FETCH=1",
	}, extra...)
}

// gitRun is one git call: args, the variables it adds to the closed child
// environment, its working folder and stdin text ("" for none).
type gitRun struct {
	args  []string
	env   []string
	dir   string
	stdin string
}

// command is the one place an engine git program is made: the closed child
// environment (sandbox.ScrubGatewayEnv) with no prompt and r's variables.
func (r gitRun) command(ctx context.Context) *exec.Cmd {
	// #nosec G204 -- engine-internal git plumbing; every path is resolved by
	// the engine before the call, and no argument is raw agent input.
	cmd := exec.CommandContext(ctx, "git", r.args...)
	env := append(sandbox.ScrubGatewayEnv(), "GIT_TERMINAL_PROMPT=0")
	env = append(env, r.env...)
	cmd.Env = env
	cmd.Dir = r.dir
	// A stopped call returns even if a child of git still holds its output.
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// run runs the call and returns its standard output; a failure carries
// git's combined output as a *GitError.
func (r gitRun) run(ctx context.Context) (string, error) {
	if !systemGitAvailable() {
		return "", ErrGitMissing
	}
	cmd := r.command(ctx)
	if r.stdin != "" {
		cmd.Stdin = strings.NewReader(r.stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", &GitError{Op: gitOp(r.args), Output: combinedOutput(&stderr, &stdout), Err: err}
	}
	return stdout.String(), nil
}

func combinedOutput(stderr, stdout *bytes.Buffer) string {
	return strings.TrimSpace(strings.TrimSpace(stderr.String()) + "\n" + strings.TrimSpace(stdout.String()))
}

// gitOp is the git subcommand of args, for error messages.
func gitOp(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "-C":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return "command"
}

// gitLookup reads settings with the person's own settings in force: the
// copy takes the origin URL from the project and the author identity the
// project resolves to (the person's global identity included). It is a
// pure lookup: git config runs no hook, filter or transfer.
func gitLookup(ctx context.Context, dir string, args ...string) (string, error) {
	return gitRun{args: append([]string{"-C", dir}, args...)}.run(ctx)
}

// Size limits for the files the engine reads itself.
const (
	refFileLimit    = 64 << 10
	packedRefsLimit = 256 << 20
	ignoreListLimit = 8 << 20
)

// engineGitDir is an empty bare git folder in a private temporary folder,
// made with no template, so it holds no hook and no setting beyond what git
// init writes. Its info/exclude carries the ignore rules a check needs.
type engineGitDir struct {
	dir string
}

// newEngineGitDir makes an empty git folder for SHA-1 objects.
func newEngineGitDir(ctx context.Context) (*engineGitDir, error) {
	dir, err := os.MkdirTemp("", "omnipus-git-")
	if err != nil {
		return nil, fmt.Errorf("gitevidence: private git folder: %w", err)
	}
	g := &engineGitDir{dir: dir}
	if _, err = (gitRun{args: []string{"init", "-q", "--bare", "--template=", dir}, env: engineEnv(), dir: dir}).run(ctx); err != nil {
		g.close()
		return nil, err
	}
	return g, nil
}

func (g *engineGitDir) close() { _ = os.RemoveAll(g.dir) }

// engineCall is one call in g: objects is the object folder git reads and
// writes, workTree the files ("" for none) and index a private index file
// ("" for none).
type engineCall struct {
	objects  string
	workTree string
	index    string
	stdin    string
}

func (g *engineGitDir) cmd(c engineCall, args ...string) gitRun {
	full := []string{"--git-dir=" + g.dir}
	dir := g.dir
	if c.workTree != "" {
		full = append(full, "--work-tree="+c.workTree)
		dir = c.workTree
	}
	extra := []string{"GIT_OBJECT_DIRECTORY=" + c.objects}
	if c.index != "" {
		extra = append(extra, "GIT_INDEX_FILE="+c.index, "GIT_OPTIONAL_LOCKS=0")
	}
	return gitRun{args: append(full, args...), env: engineEnv(extra...), dir: dir, stdin: c.stdin}
}

func (g *engineGitDir) run(ctx context.Context, c engineCall, args ...string) (string, error) {
	return g.cmd(c, args...).run(ctx)
}

// transfer copies the objects revs names (one rev per line, "^" excludes)
// from the object folder from into the object folder to: pack-objects on
// one side, index-pack with its strict checks on the other, both with g as
// their git folder. No transfer command runs between the two repositories.
func (g *engineGitDir) transfer(ctx context.Context, from, to, revs string) error {
	if !systemGitAvailable() {
		return ErrGitMissing
	}
	pack := g.cmd(engineCall{objects: from}, "pack-objects", "--revs", "--stdout", "-q")
	index := g.cmd(engineCall{objects: to}, "index-pack", "--stdin", "--fix-thin", "--strict")
	r, w, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("gitevidence: object transfer: %w", err)
	}
	packCmd := pack.command(ctx)
	packCmd.Stdin = strings.NewReader(revs)
	packCmd.Stdout = w
	var packErr, indexOut, indexErr bytes.Buffer
	packCmd.Stderr = &packErr
	indexCmd := index.command(ctx)
	indexCmd.Stdin = r
	indexCmd.Stdout = &indexOut
	indexCmd.Stderr = &indexErr
	if err = indexCmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return fmt.Errorf("gitevidence: start index-pack: %w", err)
	}
	_ = r.Close()
	startErr := packCmd.Start()
	_ = w.Close()
	var runPackErr error
	if startErr != nil {
		runPackErr = startErr
	} else {
		runPackErr = packCmd.Wait()
	}
	runIndexErr := indexCmd.Wait()
	return transferError(runPackErr, strings.TrimSpace(packErr.String()), runIndexErr, combinedOutput(&indexErr, &indexOut))
}

// transferError names why an object transfer failed. When both sides
// failed, each side's own message is kept: a receiving side that stops
// early makes the sending side fail too (its pipe closes), so reporting
// only the sender would hide the reason that matters.
func transferError(packErr error, packOut string, indexErr error, indexOut string) error {
	switch {
	case packErr != nil && indexErr != nil:
		var parts []string
		for _, out := range []string{indexOut, packOut} {
			if out != "" {
				parts = append(parts, out)
			}
		}
		return &GitError{Op: "index-pack", Output: strings.Join(parts, "; "), Err: errors.Join(indexErr, packErr)}
	case packErr != nil:
		return &GitError{Op: "pack-objects", Output: packOut, Err: packErr}
	case indexErr != nil:
		return &GitError{Op: "index-pack", Output: indexOut, Err: indexErr}
	}
	return nil
}

// objectsDir is the object folder of the repository id names.
func (id RepoIdentity) objectsDir() string { return filepath.Join(id.CommonDir, "objects") }

// refStorage opens the ref store of the repository at top, whose common git
// folder is commonDir, with go-git, for reading and writing branches
// without git; branches go to the common folder (a linked worktree shares
// them). A reftable ref store is refused: it cannot be written safely from
// outside git.
func refStorage(top, commonDir string) (storage.Storer, error) {
	if _, err := os.Lstat(filepath.Join(commonDir, "reftable")); err == nil {
		return nil, fmt.Errorf("%w: %s uses the reftable ref store, which Omnipus does not write", ErrRefStore, commonDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("gitevidence: check %s: %w", commonDir, err)
	}
	repo, err := openNamedRepository(top)
	if err != nil {
		return nil, err
	}
	return repo.Storer, nil
}

// CreateChildCopy creates copyDir as a copy of repoDir with its own .git
// folder, on a new branch at base (FR-007, FR-008): git init in the copy
// folder, one objects/info/alternates line naming the source's own objects
// folder (the history is read there, not duplicated; the copy's new
// objects go into the copy), the branch and HEAD written into the copy's
// files, the files checked out with read-tree into the copy's own index,
// and the source's origin URL and author identity written into the copy's
// configuration. No hardlinks, and nothing is written into the source. A
// source that itself borrows objects (an alternates file of its own) is
// refused (R11). Every git call that does work has an
// empty git folder of Omnipus as its git folder (FR-029), so nothing the
// source's settings name runs; the source is only read. A SHA-256
// repository is refused. copyDir must not exist yet (ErrCopyFolderExists);
// a failure part-way leaves a partial folder that the caller settles.
func CreateChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) error {
	if !systemGitAvailable() {
		return ErrGitMissing
	}
	if len(base) == 64 && isFullCommitID(base) {
		return fmt.Errorf("%w: base %s", ErrSHA256Repository, base)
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
	for _, signal := range []func(RepoIdentity) (string, error){objectsLink, sourceAlternates} {
		if name, optErr := signal(src); optErr != nil {
			return optErr
		} else if name != "" {
			return fmt.Errorf("gitevidence: %s uses a git storage option (%s) that isolated copies do not support", src.TopLevel, name)
		}
	}
	if strings.ContainsAny(src.objectsDir(), "\r\n") {
		return fmt.Errorf("gitevidence: the objects folder of %s has a line break in its path", src.TopLevel)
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
	g, err := newEngineGitDir(ctx)
	if err != nil {
		return err
	}
	defer g.close()
	// The copy's own git folder, made fresh: nothing in it comes from the
	// source or the person's settings.
	if _, err = (gitRun{args: []string{"init", "-q", "--template=", copyDir}, env: engineEnv(), dir: g.dir}).run(ctx); err != nil {
		return err
	}
	copyGit := filepath.Join(copyDir, ".git")
	copyObjects := filepath.Join(copyGit, "objects")
	if err = writeCopyAlternates(copyObjects, src.objectsDir()); err != nil {
		return err
	}
	st, err := refStorage(copyDir, copyGit)
	if err != nil {
		return err
	}
	name := plumbing.NewBranchReferenceName(branch)
	if err = st.SetReference(plumbing.NewHashReference(name, plumbing.NewHash(base))); err != nil {
		return fmt.Errorf("gitevidence: write branch %s in %s: %w", branch, copyDir, err)
	}
	if err = st.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, name)); err != nil {
		return fmt.Errorf("gitevidence: write HEAD in %s: %w", copyDir, err)
	}
	for _, kv := range settings {
		if _, err = (gitRun{args: []string{"config", "--file", filepath.Join(copyGit, "config"), kv[0], kv[1]}, env: engineEnv("GIT_DIR=" + g.dir), dir: g.dir}).run(ctx); err != nil {
			return err
		}
	}
	_, err = g.run(ctx, engineCall{objects: copyObjects, workTree: copyDir, index: filepath.Join(copyGit, "index")},
		"read-tree", "-u", "--reset", base)
	return err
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

// gitConfigValue reads one configuration value of the repository at dir
// (a pure lookup, see gitLookup); ok is false when the key is not set.
func gitConfigValue(ctx context.Context, dir, key string) (value string, ok bool, err error) {
	out, err := gitLookup(ctx, dir, "config", "--get", key)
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
// (end of the run, after every process of the helper is gone). The copy is
// checked first with VerifyCopyGitDir; when that fails nothing is taken
// over and the error says why. The branch tip is read from the copy's ref
// files; the commits of the tip the source does not have yet are carried
// over by pack-objects and index-pack with an empty git folder of Omnipus,
// so no setting of the copy or the source is read (FR-029). The source's
// branch is then written with go-git into its common git folder: created
// when missing, moved forward when it is an ancestor of the tip and still
// holds the value read, and never forced. It is read back after writing.
func FetchChildCopy(ctx context.Context, repoDir, copyDir, branch string) error {
	if err := VerifyCopyGitDir(copyDir, repoDir); err != nil {
		return err
	}
	refs, err := copyRefs(copyDir)
	if err != nil {
		return err
	}
	tip := refs["refs/heads/"+branch]
	if tip == "" {
		return fmt.Errorf("gitevidence: %s has no commit on branch %s to take over", copyDir, branch)
	}
	if len(tip) == 64 {
		return fmt.Errorf("%w: branch %s at %s", ErrSHA256Repository, branch, tip)
	}
	src, err := InspectRepository(repoDir)
	if err != nil {
		return err
	}
	g, err := newEngineGitDir(ctx)
	if err != nil {
		return err
	}
	defer g.close()
	copyObjects := filepath.Join(copyDir, ".git", "objects")
	present, err := g.commitsPresent(ctx, copyObjects, src.objectsDir(), tip)
	if err != nil {
		return err
	}
	if !present[tip] {
		var revs strings.Builder
		revs.WriteString(tip + "\n")
		for sha := range present {
			revs.WriteString("^" + sha + "\n")
		}
		if err = g.transfer(ctx, copyObjects, src.objectsDir(), revs.String()); err != nil {
			return err
		}
	}
	return g.setSourceBranch(ctx, src, branch, tip)
}

// commitsPresent lists the commits of tip's history (read from the object
// folder from) that the object folder to already holds.
func (g *engineGitDir) commitsPresent(ctx context.Context, from, to, tip string) (map[string]bool, error) {
	history, err := g.run(ctx, engineCall{objects: from}, "rev-list", tip)
	if err != nil {
		return nil, err
	}
	answer, err := g.run(ctx, engineCall{objects: to, stdin: history}, "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(answer), "\n") {
		if sha, kind, ok := strings.Cut(line, " "); ok && kind == "commit" {
			present[sha] = true
		}
	}
	return present, nil
}

// setSourceBranch points the source's branch at tip with go-git (D1): the
// branch lives in the common git folder (the source may be a linked
// worktree); an existing branch is replaced only when tip contains it and
// it still holds the value read; the result is read back.
func (g *engineGitDir) setSourceBranch(ctx context.Context, src RepoIdentity, branch, tip string) error {
	st, err := refStorage(src.TopLevel, src.CommonDir)
	if err != nil {
		return err
	}
	name := plumbing.NewBranchReferenceName(branch)
	want := plumbing.NewHash(tip)
	old, err := st.Reference(name)
	switch {
	case errors.Is(err, plumbing.ErrReferenceNotFound):
		old = nil
	case err != nil:
		return fmt.Errorf("gitevidence: read branch %s of %s: %w", branch, src.TopLevel, err)
	case old.Type() != plumbing.HashReference:
		return fmt.Errorf("gitevidence: branch %s of %s is a symbolic ref, so it is not replaced", branch, src.TopLevel)
	case old.Hash() == want:
		return nil
	default:
		_, ancErr := g.run(ctx, engineCall{objects: src.objectsDir()}, "merge-base", "--is-ancestor", old.Hash().String(), tip)
		if isExitCode(ancErr, 1) {
			return fmt.Errorf("gitevidence: branch %s of %s is at %s, which %s does not contain, so it is not replaced", branch, src.TopLevel, old.Hash(), tip)
		}
		if ancErr != nil {
			return ancErr
		}
	}
	if err = st.CheckAndSetReference(plumbing.NewHashReference(name, want), old); err != nil {
		return fmt.Errorf("gitevidence: write branch %s of %s: %w", branch, src.TopLevel, err)
	}
	back, err := st.Reference(name)
	if err != nil {
		return fmt.Errorf("gitevidence: read back branch %s of %s: %w", branch, src.TopLevel, err)
	}
	if back.Hash() != want {
		return fmt.Errorf("gitevidence: branch %s of %s reads %s after writing %s", branch, src.TopLevel, back.Hash(), tip)
	}
	return nil
}

// CheckChildCopy reports whether the copy at copyDir changed against base,
// the commit saved at admission (FR-012, FR-036). It needs no transfer: a
// clean copy is removed without its branch ever reaching the project, and
// only a changed copy is handed over. Changed means: the copy has no branch
// named branch, or HEAD or any branch (its own included), tag, stash or
// other ref of the copy names a commit other than base (read from the
// copy's files, see copyRefs); a nested repository (a .git anywhere below
// the copy's top); or a file in the copy that differs from base (modified,
// deleted, renamed, or untracked; an ignored file counts only when the rule
// hiding it comes from a .gitignore base did not have, see
// ignoredByNewRule). The files are compared with the source's objects,
// which already have base, an empty git folder of Omnipus and a private
// index, submodules ignored, so no configuration of the copy or the source
// is read. A missing folder, a copy whose .git is not a plain folder of its
// own, a special file where git would read rules, or refs that cannot be
// read is an error: the check could not decide (FR-024).
func CheckChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) (changed bool, err error) {
	if verr := VerifyCopyGitDir(copyDir, repoDir); verr != nil {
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
	nested, err := scanCopyTree(copyDir)
	if err != nil || nested {
		return nested, err
	}
	src, err := InspectRepository(repoDir)
	if err != nil {
		return false, err
	}
	return filesDiffer(ctx, src, copyDir, base, base)
}

// scanCopyTree walks the copy without following links. It reports whether
// any ".git" entry (folder, file or link) exists below copyDir other than
// the copy's own .git, and refuses a .gitignore or .gitattributes that is a
// special file (a named pipe, a socket or a device): git would wait on it
// for ever, so the check could not decide.
func scanCopyTree(copyDir string) (nested bool, err error) {
	own := filepath.Join(copyDir, ".git")
	err = filepath.WalkDir(copyDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return unreadableCopyProblem(copyDir, fmt.Errorf("gitevidence: check %s: %w", p, walkErr),
				ErrCopyFilesUnreadable, CopyFilesUnreadablePlain, "isolated copy's files could not be read")
		}
		if p == own {
			return filepath.SkipDir
		}
		switch d.Name() {
		case ".git":
			nested = true
			return filepath.SkipAll
		case ".gitignore", ".gitattributes":
			if d.Type()&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice|fs.ModeIrregular) != 0 {
				return copyProblem(ErrCopyUnsafe, "it holds a special file where git reads its rules", p+" is not a plain file")
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return nested, nil
}

// copyRefs reads, from the copy's files alone (no git program, no
// configuration), every commit its refs name: HEAD, each branch, tag,
// stash and other ref under refs/ (loose files and packed-refs), and the
// HEAD of every worktree added inside the copy. Every file is opened as a
// plain file only (no link, no named pipe or other special file) and read
// up to a size limit. Symbolic refs are followed; one that leads nowhere
// (an unborn branch) maps to "". A ref store this reader does not
// understand, a link or an unreadable entry is an error; an error that is
// neither unsafe nor missing reads CopyUnreadablePlain, with the folder and
// the system error in the log (FR-029).
func copyRefs(copyDir string) (map[string]string, error) {
	refs, err := readCopyRefs(copyDir)
	if err != nil {
		return nil, unreadableCopyProblem(copyDir, err, ErrCopyUnreadable, CopyUnreadablePlain,
			"isolated copy's branches or HEAD could not be read")
	}
	return refs, nil
}

func readCopyRefs(copyDir string) (map[string]string, error) {
	gitDir := filepath.Join(copyDir, ".git")
	if _, err := os.Lstat(filepath.Join(gitDir, "reftable")); err == nil {
		return nil, fmt.Errorf("%w: %s uses a ref store that cannot be read from its files", ErrCopyUnsafe, copyDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("gitevidence: check %s: %w", gitDir, err)
	}
	raw := map[string]string{}
	readRefFile := func(name, p string) error {
		data, err := readCopyFile(p, refFileLimit)
		if err != nil {
			return err
		}
		raw[name] = strings.TrimSpace(string(data))
		return nil
	}
	packed := filepath.Join(gitDir, "packed-refs")
	data, err := readCopyFile(packed, packedRefsLimit)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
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
	}
	refsDir := filepath.Join(gitDir, "refs")
	err = filepath.WalkDir(refsDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("gitevidence: read %s: %w", p, walkErr)
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(gitDir, p)
		if relErr != nil {
			return relErr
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

// readCopyFile reads one ref file of the copy as a plain file within limit;
// a file that is not plain keeps the copy (ErrCopyUnsafe). A missing file
// is os.ErrNotExist.
func readCopyFile(p string, limit int64) ([]byte, error) {
	data, err := readPlainFile(p, limit)
	if errors.Is(err, errNotPlainFile) {
		return nil, fmt.Errorf("%w: %s is not a plain file", ErrCopyUnsafe, p)
	}
	return data, err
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

// WorkOutsideBranch is WorkOutsideBranchSince with the ignore rules taken
// from the branch tip itself; the run end uses WorkOutsideBranchSince with
// the base saved at admission.
func WorkOutsideBranch(ctx context.Context, repoDir, copyDir, branch string) (bool, error) {
	return workOutsideBranch(ctx, repoDir, copyDir, branch, "")
}

// WorkOutsideBranchSince reports whether some of the helper's work is only
// in the copy and not on branch as the source now has it (after
// FetchChildCopy): a ref of the copy (HEAD, another branch, a tag, a stash,
// a worktree's HEAD) names a commit the source branch does not contain (a
// tag counts by the commit it names), the copy holds a nested repository,
// or the copy's files differ from the branch tip. An ignored file counts
// when the rule hiding it is not in base, the commit saved at admission
// (FR-012). The copy's refs are read from its files; every git call has an
// empty git folder of Omnipus as its git folder. Any error is returned, and
// the caller must then not claim the work is all on the branch.
func WorkOutsideBranchSince(ctx context.Context, repoDir, copyDir, branch, base string) (bool, error) {
	if !isFullCommitID(base) {
		return false, fmt.Errorf("gitevidence: base %q is not a full commit id", base)
	}
	return workOutsideBranch(ctx, repoDir, copyDir, branch, base)
}

func workOutsideBranch(ctx context.Context, repoDir, copyDir, branch, base string) (bool, error) {
	if verr := VerifyCopyGitDir(copyDir, repoDir); verr != nil {
		return false, verr
	}
	src, err := InspectRepository(repoDir)
	if err != nil {
		return false, err
	}
	st, err := refStorage(src.TopLevel, src.CommonDir)
	if err != nil {
		return false, err
	}
	ref, err := st.Reference(plumbing.NewBranchReferenceName(branch))
	if err != nil {
		return false, fmt.Errorf("gitevidence: read branch %s of %s: %w", branch, src.TopLevel, err)
	}
	tip := ref.Hash().String()
	refs, err := copyRefs(copyDir)
	if err != nil {
		return false, err
	}
	g, err := newEngineGitDir(ctx)
	if err != nil {
		return false, err
	}
	defer g.close()
	copyObjects := filepath.Join(copyDir, ".git", "objects")
	for name, sha := range refs {
		if name == "refs/heads/"+branch || sha == tip {
			continue
		}
		if sha == "" {
			return true, nil
		}
		outside, lookErr := g.commitOutside(ctx, copyObjects, src.objectsDir(), sha, tip)
		if lookErr != nil || outside {
			return outside, lookErr
		}
	}
	nested, err := scanCopyTree(copyDir)
	if err != nil || nested {
		return nested, err
	}
	if base == "" {
		base = tip
	}
	return filesDiffer(ctx, src, copyDir, tip, base)
}

// commitOutside reports whether the object sha of the copy (a commit, or a
// tag that names one) is a commit the source's tip does not contain. A tag
// is followed to its commit in the copy's objects; an object that names no
// commit counts as outside.
func (g *engineGitDir) commitOutside(ctx context.Context, copyObjects, srcObjects, sha, tip string) (bool, error) {
	peeled, err := g.run(ctx, engineCall{objects: copyObjects, stdin: sha + "^{commit}\n"},
		"cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return false, err
	}
	commit, kind, _ := strings.Cut(strings.TrimSpace(peeled), " ")
	if kind != "commit" {
		return true, nil
	}
	kindInSource, err := g.run(ctx, engineCall{objects: srcObjects, stdin: commit + "\n"},
		"cat-file", "--batch-check=%(objecttype)")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(kindInSource) != "commit" {
		return true, nil // not in the source at all
	}
	_, err = g.run(ctx, engineCall{objects: srcObjects}, "merge-base", "--is-ancestor", commit, tip)
	if isExitCode(err, 1) {
		return true, nil
	}
	return false, err
}

// filesDiffer compares the copy's files with tree using the source's
// objects, an empty git folder of Omnipus, copyDir as the work tree and a
// private index that holds tree. The ignore rules are the copy's own
// .gitignore files, the source's info/exclude and the person's global
// ignore list, the last two copied into the empty folder as plain files
// (see writeExcludes). ruleBase is the commit whose .gitignore files count
// as old rules (ignoredByNewRule).
func filesDiffer(ctx context.Context, src RepoIdentity, copyDir, tree, ruleBase string) (bool, error) {
	g, err := newEngineGitDir(ctx)
	if err != nil {
		return false, err
	}
	defer g.close()
	if err = g.writeExcludes(ctx, src); err != nil {
		return false, err
	}
	call := engineCall{objects: src.objectsDir(), workTree: copyDir, index: filepath.Join(g.dir, "omnipus-check-index")}
	pre := []string{"-c", "core.splitIndex=false", "-c", "core.untrackedCache=false", "-c", "core.excludesFile=" + os.DevNull}
	run := func(stdin string, more ...string) (string, error) {
		c := call
		c.stdin = stdin
		return g.run(ctx, c, append(append([]string{}, pre...), more...)...)
	}
	if _, err = run("", "read-tree", tree); err != nil {
		return false, err
	}
	if _, err = run("", "update-index", "-q", "--refresh", "--ignore-submodules"); err != nil {
		return false, err
	}
	trackedChanged := false
	if _, err = run("", "diff-files", "--quiet", "--ignore-submodules=all"); err != nil {
		if !isExitCode(err, 1) {
			return false, err
		}
		// Deleted tracked files are left out (--diff-filter=d): a folder the
		// helper replaced by a file or a link lists its old files as deleted,
		// and those count as changed without being opened (FR-024).
		changed, nameErr := run("", "diff-files", "--name-only", "-z", "--diff-filter=d", "--ignore-submodules=all")
		if nameErr != nil {
			return false, nameErr
		}
		if err = openListedFiles(copyDir, changed); err != nil {
			return false, err
		}
		trackedChanged = true
	}
	// New files are opened too when a tracked file changed: an unreadable
	// new file beside a changed one must not be reported as kept work.
	others, err := run("", "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return false, err
	}
	if others != "" {
		if err = openListedFiles(copyDir, others); err != nil {
			return false, err
		}
		return true, nil
	}
	if trackedChanged {
		return true, nil
	}
	return ignoredByNewRule(run, ruleBase)
}

// openListedFiles opens once, reading nothing, each plain file that git
// named in list (paths relative to copyDir, each ended by a NUL byte), so
// a file git could not open is reported as unreadable, not as a change.
// The caller leaves deleted tracked files out of the list. A listed path
// that is a link, a folder or a special file, or that is gone by the time
// it is checked, is skipped and counts as changed. Only the last part of
// the path is checked without following links. Only files git already
// found changed or new are opened, so an unchanged copy costs nothing
// extra and an unreadable ignored file never blocks a clean removal.
func openListedFiles(copyDir, list string) error {
	for _, name := range strings.Split(list, "\x00") {
		if name == "" {
			continue
		}
		p := filepath.Join(copyDir, filepath.FromSlash(name))
		info, err := os.Lstat(p)
		if err == nil {
			if !info.Mode().IsRegular() {
				continue
			}
			err = openPlainFileCheck(p)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return unreadableCopyProblem(copyDir, fmt.Errorf("gitevidence: check %s: %w", p, err),
				ErrCopyFilesUnreadable, CopyFilesUnreadablePlain, "isolated copy's files could not be read")
		}
	}
	return nil
}

// writeExcludes writes the person's global ignore list and the source's
// info/exclude, in that order, into g's info/exclude, so a check sees the
// same ignore rules as git in the source without reading any setting of
// the source. Each file is read as a plain file within a size limit; a
// missing file is fine, any other failure means the check could not
// decide.
func (g *engineGitDir) writeExcludes(ctx context.Context, src RepoIdentity) error {
	person, err := personIgnoreList(ctx, g)
	if err != nil {
		return err
	}
	var rules []byte
	for _, p := range []string{person, filepath.Join(src.CommonDir, "info", "exclude")} {
		if p == "" {
			continue
		}
		data, readErr := readPlainFile(p, ignoreListLimit)
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return fmt.Errorf("gitevidence: read ignore list %s: %w", p, readErr)
		}
		rules = append(append(rules, data...), '\n')
	}
	info := filepath.Join(g.dir, "info")
	if err = os.MkdirAll(info, 0o700); err != nil {
		return fmt.Errorf("gitevidence: private ignore list: %w", err)
	}
	if err = os.WriteFile(filepath.Join(info, "exclude"), rules, 0o600); err != nil {
		return fmt.Errorf("gitevidence: private ignore list: %w", err)
	}
	return nil
}

// personIgnoreList is the path of the person's global ignore list: the
// core.excludesFile the person's settings name (a pure lookup with the
// empty folder as git folder, so no project setting is read), else git's
// default place, $XDG_CONFIG_HOME/git/ignore or ~/.config/git/ignore. ""
// means there is no such place.
func personIgnoreList(ctx context.Context, g *engineGitDir) (string, error) {
	out, err := gitRun{
		args: []string{"--git-dir=" + g.dir, "config", "--get", "--path", "core.excludesFile"},
		dir:  g.dir,
	}.run(ctx)
	switch {
	case err == nil && strings.TrimSpace(out) != "":
		return strings.TrimRight(out, "\n"), nil
	case err != nil && !isExitCode(err, 1):
		return "", err
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "git", "ignore"), nil
	}
	if home := os.Getenv("HOME"); home != "" {
		return filepath.Join(home, ".config", "git", "ignore"), nil
	}
	return "", nil
}

// ignoredByNewRule reports whether an ignored file or folder in the copy is
// hidden by a rule base did not have (FR-012): build and install leftovers
// that base's own .gitignore files (or the source's exclude settings) hide
// leave a copy clean, but a .gitignore the helper added could hide its own
// work, so a match from a .gitignore that is not in base counts as changed.
// A changed .gitignore of base is already a change (diff-files). run is the
// private-index git runner of filesDiffer; every failure is returned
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

// RemovalResult says how far a failed removal got.
type RemovalResult struct {
	// PartlyRemoved: the folder's deletion started and failed with the
	// folder still there, so it is no longer taken for an intact copy.
	PartlyRemoved bool
}

// ErrCopyRemovalWithheld is RemoveChildCopyGuarded's answer when its
// mayRemove said no after the check: nothing was removed.
var ErrCopyRemovalWithheld = errors.New("gitevidence: the copy removal was withheld after the check")

// RemoveChildCopy removes a clean copy at the end (FR-027): it checks the
// copy with CheckChildCopy first and removes nothing unless the check
// decided "clean". It then deletes the copy folder without any git call (a
// link in its place, or a linked parent folder, is never followed). That
// deletion is the whole removal (FR-012): the copy's branch lives inside
// its folder, and nothing in the source project is read or deleted. A
// deletion that fails with the folder gone still removed the copy; any
// other failed deletion is returned as partly removed, whatever is left,
// so the survivor is named (D3 row 10). Nothing is retried.
func RemoveChildCopy(ctx context.Context, repoDir, copyDir, branch, base string) (RemovalResult, error) {
	return RemoveChildCopyGuarded(ctx, repoDir, copyDir, branch, base, nil)
}

// RemoveChildCopyGuarded is RemoveChildCopy with mayRemove asked once,
// after the check and directly before the deletion; false removes nothing
// and returns ErrCopyRemovalWithheld. A nil mayRemove always removes.
func RemoveChildCopyGuarded(ctx context.Context, repoDir, copyDir, branch, base string, mayRemove func() bool) (RemovalResult, error) {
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
	if mayRemove != nil && !mayRemove() {
		return res, ErrCopyRemovalWithheld
	}
	err = removeCopyFolder(copyDir)
	var partway *copyFolderRemovalError
	if !errors.As(err, &partway) {
		return res, err
	}
	if _, statErr := os.Lstat(copyDir); errors.Is(statErr, os.ErrNotExist) {
		return res, nil
	}
	res.PartlyRemoved = true
	return res, err
}

// copyFolderRemovalError is a copy folder deletion that failed after it
// started, so part of the folder may be gone.
type copyFolderRemovalError struct {
	path string
	err  error
}

func (e *copyFolderRemovalError) Error() string {
	return fmt.Sprintf("gitevidence: remove copy folder %s: %v", e.path, e.err)
}

func (e *copyFolderRemovalError) Unwrap() error { return e.err }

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
		return &copyFolderRemovalError{path: copyDir, err: err}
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
