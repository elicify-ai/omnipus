// Package sandbox — git-evidence protection layer (ADR-053 D17 + spike caveat 3).
//
// # Why this file exists
//
// The Plan/Play engine keeps a hidden go-git repository at "<workspace>/work/.git"
// (created in-process by the git-evidence layer, pkg/gitevidence). Boundary
// commits into that repo are the Judge's rung-1 evidence — the tamper-evident
// record of exactly what each attempt changed. The go-git spike (ADR §6.1)
// returned GO but surfaced caveat 3, verified empirically:
//
//	A go-git repository is a byte-identical standard ".git". The real `git`
//	CLI can `commit --amend`, `rebase`, `rm`, `reset`, or directly rewrite
//	.git/objects against it. Therefore a tool-surface deny of the git verbs is
//	NOT sufficient — an agent with `bash` can forge the evidence trail behind
//	the engine's back.
//
// D17 (FR-152) resolves this with a PAIR of controls:
//
//	1. Operation-level policy on the agent-facing git surface:
//	   allow {log, blame, show, diff}; deny {commit, amend, rebase, rm}.
//	   Because commits happen in-process via go-git, the agent-callable git
//	   surface is what this policy gates — see CheckGitOp.
//	2. A kernel/sandbox-level block on agent shell access to work/.git/, so the
//	   `git commit --amend` / `rm -rf .git` bypass through `bash`/exec is denied
//	   before the child ever runs — see GitGuard.InspectExec, wired into
//	   hardened_exec.Run.
//
// # Enforcement layer and its honest limits
//
// The block is expressed at the exec chokepoint (bash-policy), NOT at the
// Landlock layer, for two grounded reasons:
//
//   - Landlock is a hierarchical ALLOW-list and cannot subtract: an allow rule
//     on a parent directory grants that access to the entire subtree, and a
//     nested rule can only ADD rights, never remove them (verified by the
//     kernel walk in security/landlock/fs.c and documented in this package's
//     own DefaultChildPolicy carve-out). work/.git sits under the blanket-RW
//     $OMNIPUS_HOME grant, so "writable work/ but read-only work/.git" is not
//     expressible in a single Landlock ruleset without enumerating and
//     re-granting the entire home tree per-directory — infeasible and fragile.
//   - Landlock is frequently unavailable at runtime (containers, this project's
//     Fly.io target: ABI probes 0, SelectBackend returns the fallback). The
//     exec-chokepoint guard runs on EVERY platform, which is exactly the
//     graceful-degradation contract (Constraint #4) the spec requires.
//
// The exec guard is deterministic and robust for the direct vectors (a git
// verb run against a protected repo; a mutating command naming a protected
// .git path; a `sh -c` wrapper doing either). It is best-effort against a
// fully adversarial obfuscated shell (path indirection via env/base64, a
// statically-linked custom binary that opens .git via raw syscalls) — that
// residual is LIM-02 class and would require the kernel layer, which cannot
// express this policy here. The guard therefore FAILS CLOSED: any git verb
// that is not on the read allow-list, run against a protected repo, is denied.

package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// gitReadVerbs is the D17 allow-set: the git subcommands that only READ the
// object store / working tree and produce evidence the Judge relies on
// (log/blame/show/diff). Anything not in this set is denied against a
// protected repo — deny-by-default / fail-closed, so a new mutating verb added
// by a future git release is blocked without a code change here.
var gitReadVerbs = map[string]struct{}{
	"log":   {},
	"blame": {},
	"show":  {},
	"diff":  {},
}

// gitMutatingVerbs is the explicitly-named D17 deny-set. It exists for precise
// PolicyRule attribution and to document intent; enforcement does NOT depend on
// membership here (deny-by-default already covers every non-read verb), but a
// match yields a sharper explanation in the audit trail.
var gitMutatingVerbs = map[string]struct{}{
	"commit":        {}, // includes `commit --amend`
	"rebase":        {},
	"rm":            {},
	"reset":         {},
	"checkout":      {}, // can overwrite tracked files / move HEAD
	"switch":        {},
	"restore":       {},
	"merge":         {},
	"cherry-pick":   {},
	"revert":        {},
	"apply":         {},
	"am":            {},
	"stash":         {},
	"clean":         {},
	"gc":            {},
	"prune":         {},
	"reflog":        {}, // `reflog delete/expire` rewrites history
	"update-ref":    {},
	"update-index":  {},
	"filter-branch": {},
	"replace":       {},
	"tag":           {}, // `-d`/`-f` mutate refs
	"branch":        {}, // `-D`/`-f` mutate refs
	"push":          {}, // can push --force to rewrite a remote mirror of the evidence
	"send-pack":     {}, // push's plumbing form (H55)
	"fetch":         {},
	"pull":          {},
	"init":          {}, // re-init would clobber the engine's repo
	"clone":         {},
	"config":        {}, // writes .git/config (hooks, filters → arbitrary code on commit)
	"hook":          {},
	"worktree":      {},
	"notes":         {},
	"mv":            {},
	"add":           {}, // stages into the index the engine owns
	"symbolic-ref":  {},
}

// nonGitMutators is the set of common command basenames that can write to or
// delete files. When one of these names a path at/under a protected .git, the
// invocation is denied. Read-only tools (cat, less, grep, head, tail, file,
// stat, git-log-via-git) are intentionally ABSENT so D17 reads still work.
var nonGitMutators = map[string]struct{}{
	"rm": {}, "rmdir": {}, "unlink": {}, "shred": {},
	"mv": {}, "cp": {}, "install": {}, "ln": {}, "link": {},
	"tee": {}, "dd": {}, "truncate": {}, "touch": {},
	"chmod": {}, "chown": {}, "chgrp": {}, "chattr": {},
	"sed": {}, "perl": {}, "awk": {}, // in-place edit modes / arbitrary writes
	"mkdir": {}, "mkfifo": {}, "mknod": {},
}

// shellNames are the interpreters whose `-c <script>` argument is scanned for
// embedded git-tamper / .git-write patterns (mirrors the master.key shell-guard
// philosophy already used in pkg/tools/shell.go).
var shellNames = map[string]struct{}{
	"sh": {}, "bash": {}, "dash": {}, "zsh": {}, "ksh": {}, "ash": {}, "busybox": {},
}

// GitOpDecision is the explainable result of a D17 operation-policy check on a
// single git verb (SEC-17 style: every allow AND every deny carries a
// PolicyRule).
type GitOpDecision struct {
	Verb       string
	Allowed    bool
	PolicyRule string
}

// CheckGitOp applies the D17 operation-level policy to a git subcommand verb.
// allow {log, blame, show, diff}; deny everything else (fail-closed). This is
// the gate for the agent-callable git surface — the git-evidence layer performs
// the actual commits in-process, so a caller must never expose a raw mutating
// verb to an agent; it routes verbs through here first.
//
// verb is the git subcommand ("commit", "log", …); comparison is
// case-insensitive and tolerant of a leading "git" token being passed in.
func CheckGitOp(verb string) GitOpDecision {
	v := strings.ToLower(strings.TrimSpace(verb))
	v = strings.TrimPrefix(v, "git ")
	v = strings.TrimSpace(v)
	if v == "" {
		return GitOpDecision{
			Verb:       verb,
			Allowed:    false,
			PolicyRule: "git.op.deny: empty verb (deny-by-default)",
		}
	}
	if _, ok := gitReadVerbs[v]; ok {
		return GitOpDecision{
			Verb:       v,
			Allowed:    true,
			PolicyRule: "git.op.allow: read verb (D17 allow-set log/blame/show/diff)",
		}
	}
	if _, ok := gitMutatingVerbs[v]; ok {
		return GitOpDecision{
			Verb:       v,
			Allowed:    false,
			PolicyRule: "git.op.deny: mutating verb '" + v + "' (D17 deny-set) — commits are in-process only",
		}
	}
	return GitOpDecision{
		Verb:       v,
		Allowed:    false,
		PolicyRule: "git.op.deny: verb '" + v + "' not in D17 read allow-set (deny-by-default)",
	}
}

// ExecDecision is the explainable result of GitGuard.InspectExec.
type ExecDecision struct {
	Allowed    bool
	Reason     string // human-readable, safe to surface to the agent
	PolicyRule string // machine-stable rule id (SEC-17), empty when Allowed
	GitDir     string // the protected .git this decision concerns, if any
	Verb       string // the git verb, if a git invocation was recognised
}

// allow is the canonical "no objection" decision.
func allowExec() ExecDecision { return ExecDecision{Allowed: true} }

// GitGuard tracks the set of workspace directories whose "<dir>/.git" is a
// protected, engine-owned evidence repository, and decides whether a given
// exec invocation would tamper with one.
//
// It is safe for concurrent use. Protected work dirs are stored canonicalized
// (absolute, symlink-resolved) so path comparisons are traversal- and
// symlink-safe.
type GitGuard struct {
	mu       sync.RWMutex
	workdirs map[string]struct{} // canonical workspace dir → protected <dir>/.git
}

// NewGitGuard returns an empty guard. Until a repo is registered with Protect,
// InspectExec allows everything (zero false positives when the git layer is
// inactive).
func NewGitGuard() *GitGuard {
	return &GitGuard{workdirs: make(map[string]struct{})}
}

// Protect registers workDir so that "<workDir>/.git" becomes a protected
// evidence repository: the exec guard will deny any bash/exec invocation that
// mutates it. workDir is the directory that CONTAINS .git (i.e. the go-git
// working tree root), matching the fixed convention "<workspace>/work".
//
// The path is canonicalized; a relative path is resolved against the current
// working directory. Registering the same dir twice is idempotent.
func (g *GitGuard) Protect(workDir string) error {
	canon, err := canonicalizePath(workDir)
	if err != nil {
		// Fall back to a cleaned absolute path when the dir does not yet exist
		// (Protect may be called before the working tree is created). This
		// keeps protection active for a not-yet-materialized work dir.
		abs, aerr := filepath.Abs(workDir)
		if aerr != nil {
			return aerr
		}
		canon = filepath.Clean(abs)
	}
	g.mu.Lock()
	g.workdirs[canon] = struct{}{}
	g.mu.Unlock()
	return nil
}

// Unprotect removes a previously-registered work dir (e.g. when a workspace is
// torn down). Unknown dirs are ignored.
func (g *GitGuard) Unprotect(workDir string) {
	canon, err := canonicalizePath(workDir)
	if err != nil {
		if abs, aerr := filepath.Abs(workDir); aerr == nil {
			canon = filepath.Clean(abs)
		} else {
			canon = filepath.Clean(workDir)
		}
	}
	g.mu.Lock()
	delete(g.workdirs, canon)
	g.mu.Unlock()
}

// resolvedGitDirs returns the canonical "<workDir>/.git" for every registered
// work dir. Caller must not hold the lock.
func (g *GitGuard) resolvedGitDirs() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]string, 0, len(g.workdirs))
	for d := range g.workdirs {
		out = append(out, filepath.Join(d, ".git"))
	}
	return out
}

// resolvedWorkdirs returns the canonical work dirs. Caller must not hold lock.
func (g *GitGuard) resolvedWorkdirs() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]string, 0, len(g.workdirs))
	for d := range g.workdirs {
		out = append(out, d)
	}
	return out
}

// IsProtectedGitPath reports whether path (absolute or relative to cwd) is at or
// under any registered protected .git directory. Symlinks and ".." traversal in
// path are resolved best-effort before comparison.
func (g *GitGuard) IsProtectedGitPath(path string) bool {
	resolved := resolvePathBestEffort(path, "")
	for _, gitDir := range g.resolvedGitDirs() {
		if pathIsUnder(resolved, gitDir) {
			return true
		}
	}
	return false
}

// CheckGitPathWrite reports whether writing to / mutating path (absolute or
// relative to the process cwd) is permitted. It DENIES any write at or under a
// protected .git — D17 allows reads (log/blame/show/diff) but never writes to
// the evidence store. Cooperative file-writing tools (the write_file / edit
// surface, distinct from bash/exec) call this so the .git write-block covers
// the non-exec surface too. Reads are out of scope here (this is a write gate).
func (g *GitGuard) CheckGitPathWrite(path string) ExecDecision {
	resolved := resolvePathBestEffort(path, "")
	if p, gd := g.matchesProtectedGit(resolved); p {
		return ExecDecision{
			Allowed:    false,
			GitDir:     gd,
			Reason:     "write to protected git-evidence path " + path + " is denied (D17: reads only)",
			PolicyRule: "git.sandbox.deny: write under protected .git (D17)",
		}
	}
	return allowExec()
}

// enclosingProtectedWorkdir reports the canonical protected work dir whose
// evidence repository a git command run in dir would act on, if any.
//
// FR-020 (#1979): the deciding fact is the repository dir resolves to, never a
// path prefix. dir is resolved the way git discovers a repository
// (classifyWorkingDir): symlinks, ".git" files (gitdir pointers, worktree
// links) and the common dir are followed. An independent repository with its
// own top level and common dir is not protected, even inside a work dir. A
// folder inside a protected work dir whose repository cannot be determined
// stays protected (fail closed); the direct git argv path adds the stricter
// fail-closed rule for undeterminable targets anywhere (decideGit).
func (g *GitGuard) enclosingProtectedWorkdir(dir string) (string, bool) {
	resolved := resolvePathBestEffort(dir, "")
	verdict, gitDir := g.classifyWorkingDir(resolved)
	switch verdict {
	case repoEvidence:
		return filepath.Dir(gitDir), true
	case repoOther:
		return "", false
	}
	for _, wd := range g.resolvedWorkdirs() {
		if pathIsUnder(resolved, wd) {
			return wd, true
		}
	}
	return "", false
}

// repoVerdict is the result of resolving which repository a git command acts on
// (FR-020, #1979).
type repoVerdict int

const (
	// repoNone: no repository was found from the folder up to the root.
	repoNone repoVerdict = iota
	// repoOther: an independent repository that is not a protected evidence repo.
	repoOther
	// repoEvidence: a protected evidence repository (its working tree, its .git,
	// a worktree of it, or a git dir that shares its metadata).
	repoEvidence
	// repoUnknown: the target could not be resolved (unreadable or malformed
	// .git, dangling symlink, missing --git-dir target).
	repoUnknown
)

// maxGitFileSize bounds the read of a ".git" file, a "commondir" file or
// "HEAD"; real ones hold one line. A larger file fails closed.
const maxGitFileSize = 4096

// classifyWorkingDir resolves the repository a git command started in dir
// (already absolute and symlink-resolved) acts on, following git's discovery:
// at each folder from dir up to the root, a ".git" entry (directory, symlink or
// gitdir file) decides; a ".git" directory that is not a valid git dir is
// skipped, as git skips it. Reaching a protected work dir is the evidence
// repository, whether or not its .git exists yet. A folder that is itself a git
// dir sharing the evidence metadata is the evidence repository too; that check
// only adds refusals. It returns the matched protected .git for repoEvidence.
func (g *GitGuard) classifyWorkingDir(dir string) (repoVerdict, string) {
	if dir == "" {
		return repoUnknown, ""
	}
	workdirs := g.resolvedWorkdirs()
	for d := dir; ; {
		for _, wd := range workdirs {
			if d == wd {
				return repoEvidence, filepath.Join(wd, ".git")
			}
		}
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			verdict, gitDir := g.classifyGitEntry(filepath.Join(d, ".git"), false)
			if verdict != repoNone {
				return verdict, gitDir
			}
			if validGitDir(d) {
				// An unreadable setting in this git dir fails closed too.
				if v, gd := g.verdictForGitDir(d); v == repoEvidence || v == repoUnknown {
					return v, gd
				}
			}
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) && !isNotDirErr(err) {
			return repoUnknown, ""
		}
		parent := filepath.Dir(d)
		if parent == d {
			return repoNone, ""
		}
		d = parent
	}
}

// classifyGitEntry resolves one ".git" entry or one --git-dir value p. With
// explicit false (discovery), a missing entry or a ".git" directory that is not
// a valid git dir is repoNone, so the walk goes on as git's does. With explicit
// true (--git-dir), git uses p or fails, so anything unresolvable is
// repoUnknown.
func (g *GitGuard) classifyGitEntry(p string, explicit bool) (repoVerdict, string) {
	miss := repoNone
	if explicit {
		miss = repoUnknown
	}
	if _, err := os.Lstat(p); err != nil {
		if errors.Is(err, fs.ErrNotExist) || isNotDirErr(err) {
			return miss, ""
		}
		return repoUnknown, ""
	}
	target, err := filepath.EvalSymlinks(p)
	if err != nil {
		return repoUnknown, ""
	}
	st, err := os.Stat(target)
	if err != nil {
		return repoUnknown, ""
	}
	if st.IsDir() {
		// A git folder whose metadata cannot be read is a route that cannot
		// be resolved: fail closed (FR-020, D9 row 6d). Only a readable but
		// invalid folder is skipped, as git skips it.
		if _, readErr := readDirNoBlock(target); readErr != nil {
			return repoUnknown, ""
		}
		// A "commondir" that is there but cannot be resolved by the one path
		// rule leaves the repository undeterminable; it is not skipped as an
		// invalid folder.
		if _, lerr := os.Lstat(filepath.Join(target, "commondir")); lerr == nil {
			if _, ok := gitCommonDir(target); !ok {
				return repoUnknown, ""
			}
		}
		if !validGitDir(target) {
			// The evidence .git itself is never "invalid enough" to skip.
			if v, gd := g.verdictForGitDir(target); v == repoEvidence {
				return v, gd
			}
			return miss, ""
		}
		return g.verdictForGitDir(target)
	}
	if !st.Mode().IsRegular() {
		return repoUnknown, ""
	}
	// A gitdir file ("gitdir: <path>"): git reads it and fails when it is
	// malformed or names no git dir, so neither case walks further.
	pointed, ok := readGitdirFile(target, filepath.Dir(p))
	if !ok {
		return repoUnknown, ""
	}
	pointedReal, err := filepath.EvalSymlinks(pointed)
	if err != nil {
		return repoUnknown, ""
	}
	v, gd := g.verdictForGitDir(pointedReal)
	if v == repoEvidence {
		return v, gd
	}
	// A pointed git dir that is invalid, or whose settings cannot be read,
	// fails closed (FR-020).
	if !validGitDir(pointedReal) || v == repoUnknown {
		return repoUnknown, ""
	}
	return repoOther, ""
}

// readGitdirFile parses a gitdir file at path and returns the git dir it names,
// resolved on the file system. A relative pointer counts from base, the folder
// holding the ".git" file, as git counts it; links are followed before a later
// "..", as git does (resolveGitPathValue). A pointer whose target is missing
// or cannot be resolved returns ok false.
func readGitdirFile(path, base string) (string, bool) {
	data, ok := readSmallFile(path)
	if !ok {
		return "", false
	}
	// As git reads it: only trailing line ends are removed, then the line
	// must start with "gitdir: ". Anything unusual in the value is refused
	// by the one path rule.
	line := strings.TrimRight(data, "\r\n")
	if !strings.HasPrefix(line, "gitdir: ") {
		return "", false
	}
	pointed := line[len("gitdir: "):]
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", false
	}
	return resolveGitPathValue(pointed, realBase)
}

// readSmallFile reads path, a ".git" file, "commondir" or "HEAD", when it is
// a regular file of at most maxGitFileSize bytes. It opens without blocking
// and checks the opened file, so a named pipe in its place, also one swapped
// in after an earlier check, cannot hang the guard; a larger file is not read
// whole and returns ok false, which callers treat as unresolvable.
func readSmallFile(path string) (string, bool) {
	f, err := openGitFileNoBlock(path)
	if err != nil {
		return "", false
	}
	data, readOK := readRegularBounded(f, maxGitFileSize)
	// A failed close counts as a failed read: callers then treat the target
	// as unresolvable, which fails closed.
	if closeErr := f.Close(); closeErr != nil || !readOK {
		return "", false
	}
	return string(data), true
}

// undeterminedPolicyRulePrefix starts the policy rule of every refusal whose
// target repository could not be determined (fail closed, FR-020).
const undeterminedPolicyRulePrefix = "git.sandbox.deny: undetermined target treated as protected repo (fail closed, FR-020) — "

// undeterminedGitReason is the one refusal a person sees when the repository
// a git command would change could not be determined, whatever the cause.
func undeterminedGitReason(verb string) string {
	return "git '" + verb + "' is refused: Omnipus could not safely read which repository this command would change. " +
		"Check the project's `.git` file and the core.worktree setting in `.git/config`."
}

// gitCommonDir returns the resolved common dir of the git dir gitDir: the
// target of its "commondir" file when present (a linked worktree), else gitDir.
func gitCommonDir(gitDir string) (string, bool) {
	cd := filepath.Join(gitDir, "commondir")
	if _, err := os.Lstat(cd); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return gitDir, true
		}
		return "", false
	}
	data, ok := readSmallFile(cd)
	if !ok {
		return "", false
	}
	// As git reads it: only trailing line ends are removed. A relative value
	// counts from the git dir; the one path rule resolves it.
	return resolveGitPathValue(strings.TrimRight(data, "\r\n"), gitDir)
}

// verdictForGitDir decides whether the resolved git dir gitDir is, or shares
// metadata with, a protected evidence repository: gitDir or its common dir at or
// under a protected .git, or any top-level entry of either (objects, refs, HEAD,
// packed-refs, …) resolving there through a symlink. Otherwise repoOther; an
// unreadable common dir or entry list is repoUnknown.
func (g *GitGuard) verdictForGitDir(gitDir string) (repoVerdict, string) {
	common, ok := gitCommonDir(gitDir)
	if !ok {
		return repoUnknown, ""
	}
	protected := g.resolvedGitDirs()
	under := func(p string) (string, bool) {
		for _, gd := range protected {
			if pathIsUnder(p, gd) {
				return gd, true
			}
		}
		return "", false
	}
	for _, d := range []string{gitDir, common} {
		if gd, hit := under(d); hit {
			return repoEvidence, gd
		}
	}
	for _, d := range []string{gitDir, common} {
		entries, err := readDirNoBlock(d)
		if err != nil {
			return repoUnknown, ""
		}
		for _, e := range entries {
			if e.Type()&fs.ModeSymlink == 0 {
				continue
			}
			linkTarget, err := filepath.EvalSymlinks(filepath.Join(d, e.Name()))
			if err != nil {
				continue // a dangling link reaches nothing
			}
			if gd, hit := under(linkTarget); hit {
				return repoEvidence, gd
			}
		}
	}
	// A core.worktree that points into a protected .git makes git write that
	// folder on checkout; an unreadable config fails closed.
	return g.worktreeConfigVerdict(gitDir, common)
}

// validGitDir approximates git's is_git_directory, at least as strictly as
// git: a HEAD that is a "ref: refs/…" line, an object id, or a symlink into
// refs/; and objects/ and refs/ directories in the common dir. Being stricter
// than git only makes the walk go further up, which can only add refusals.
func validGitDir(d string) bool {
	common, ok := gitCommonDir(d)
	if !ok {
		return false
	}
	for _, sub := range []string{"objects", "refs"} {
		st, err := os.Stat(filepath.Join(common, sub))
		if err != nil || !st.IsDir() {
			return false
		}
	}
	head := filepath.Join(d, "HEAD")
	fi, err := os.Lstat(head)
	if err != nil {
		return false
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		link, err := os.Readlink(head)
		return err == nil && strings.HasPrefix(link, "refs/")
	}
	if !fi.Mode().IsRegular() {
		return false
	}
	data, ok := readSmallFile(head)
	if !ok {
		return false
	}
	line := strings.TrimSpace(strings.SplitN(data, "\n", 2)[0])
	if strings.HasPrefix(line, "ref:") {
		return strings.HasPrefix(strings.TrimSpace(line[len("ref:"):]), "refs/")
	}
	return objectIDLine.MatchString(line)
}

// objectIDLine matches a detached HEAD: a SHA-1 or SHA-256 object id.
var objectIDLine = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// isNotDirErr reports a lookup through a path component that is a file.
func isNotDirErr(err error) bool { return errors.Is(err, syscall.ENOTDIR) }

// resolvePathBestEffort turns p into an absolute, cleaned, symlink-resolved
// path. Relative paths are joined onto base (or the process cwd when base is
// empty). The part of the path that exists is walked step by step like git
// walks it (walkGitPath: a link before a later ".."), and a missing rest is
// appended. When that walk cannot answer (a step through /proc, a special
// entry, too many links), canonicalization degrades to a cleaned absolute
// path so the guard never silently allows on a resolve error.
func resolvePathBestEffort(p, base string) string {
	if p == "" {
		return ""
	}
	if walked, ok := walkBestEffort(p, base); ok {
		return walked
	}
	if !filepath.IsAbs(p) {
		if base != "" {
			p = filepath.Join(base, p)
		} else {
			p = filepath.Clean(p)
		}
	}
	if canon, err := canonicalizePath(p); err == nil {
		return canon
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return filepath.Clean(abs)
}

// baseName returns the command basename lowercased, stripping any directory and
// (best-effort) a trailing platform suffix. E.g. "/usr/bin/git" → "git".
func baseName(cmd string) string {
	b := filepath.Base(strings.TrimSpace(cmd))
	return strings.ToLower(b)
}

// InspectExec is the bash-policy .git/ block. It decides whether launching argv
// (with the child's working directory cwd) would tamper with a protected
// evidence repository, and returns an explainable ExecDecision.
//
// Decision order (fail-closed):
//  1. No protected repos registered → allow (guard inactive).
//  2. `git` invocation → parse global options (-C, --git-dir, -c, --no-pager,
//     …) to find the EFFECTIVE repo location and the subcommand verb. The
//     repository is resolved by real paths (FR-020, #1979): symlinks, gitdir
//     files, worktree links and the common dir are followed. If it is a
//     protected evidence repo, or cannot be resolved (fail closed), and the
//     verb is not a D17 read verb → deny. An independent repository, also
//     one under a protected work dir, follows the normal tool policy.
//  3. Shell wrapper (`sh -c <script>`) whose effective cwd is a protected repo,
//     or whose script names a protected .git path with a mutating construct →
//     deny. "cd <name> && git …" is allowed for a plain git command in a
//     project folder with its own repository (folderGitScript).
//  4. Any command whose arguments name a path at/under a protected .git AND
//     whose basename is a known file mutator → deny.
//  5. Otherwise → allow.
func (g *GitGuard) InspectExec(argv []string, cwd string) ExecDecision {
	if len(argv) == 0 {
		return allowExec()
	}
	g.mu.RLock()
	active := len(g.workdirs) > 0
	g.mu.RUnlock()
	if !active {
		return allowExec()
	}

	cmd := baseName(argv[0])

	// (2) Direct git invocation.
	if cmd == "git" {
		if d := g.inspectGitArgs(argv[1:], cwd); d.PolicyRule != "" || !d.Allowed {
			return d
		}
		// git invocation that does not target a protected repo, or a read verb.
		return allowExec()
	}

	// (3) Shell wrapper: scan `-c <script>`.
	if _, isShell := shellNames[cmd]; isShell {
		if cmd == "sh" && len(argv) == 3 && argv[1] == "-c" {
			argv = []string{argv[0], "-c", g.folderGitScript(argv[2], cwd)}
		}
		if d := g.inspectShell(argv[1:], cwd); !d.Allowed {
			return d
		}
	}

	// (4) Non-git file mutator naming a protected .git path.
	if _, isMut := nonGitMutators[cmd]; isMut {
		for _, tok := range argv[1:] {
			if tok == "" || strings.HasPrefix(tok, "-") {
				continue
			}
			resolved := resolvePathBestEffort(tok, cwd)
			if p, gd := g.matchesProtectedGit(resolved); p {
				return ExecDecision{
					Allowed:    false,
					GitDir:     gd,
					Reason:     "command '" + cmd + "' would modify protected git-evidence path " + tok,
					PolicyRule: "git.sandbox.deny: mutator '" + cmd + "' targets protected .git (D17 sandbox block)",
				}
			}
		}
	}

	return allowExec()
}

// matchesProtectedGit reports whether resolved is at/under any protected .git.
func (g *GitGuard) matchesProtectedGit(resolved string) (bool, string) {
	for _, gitDir := range g.resolvedGitDirs() {
		if pathIsUnder(resolved, gitDir) {
			return true, gitDir
		}
	}
	return false, ""
}

// inspectGitArgs parses a `git` command's arguments (everything after argv[0]),
// determines the effective repo dir and subcommand verb, and applies D17.
//
// Global options handled (per git(1)): -C <path> (repeatable, cumulative),
// --git-dir[=]<path>, --work-tree[=]<path>, -c <name=value> / -c=<..> / -c<name=value>
// (the last is git's glued short form, one token), --no-pager / -p / --paginate,
// --bare, --no-replace-objects, --literal-pathspecs, --exec-path[=], --namespace[=],
// --config-env[=]. Unknown leading options are skipped conservatively; the first
// non-option token is the verb.
func (g *GitGuard) inspectGitArgs(args []string, cwd string) ExecDecision {
	effCwd := cwd
	if effCwd == "" {
		effCwd = "."
	}
	var gitDirOverride, workTree string
	var verb string

	i := 0
	for i < len(args) {
		a := args[i]
		switch {
		case a == "-C":
			if i+1 < len(args) {
				effCwd = joinDir(effCwd, args[i+1])
				i += 2
				continue
			}
			i++
		case strings.HasPrefix(a, "-C"):
			effCwd = joinDir(effCwd, a[len("-C"):])
			i++
		case a == "--git-dir":
			if i+1 < len(args) {
				gitDirOverride = args[i+1]
				i += 2
				continue
			}
			i++
		case strings.HasPrefix(a, "--git-dir="):
			gitDirOverride = a[len("--git-dir="):]
			i++
		case a == "--work-tree":
			if i+1 < len(args) {
				workTree = args[i+1]
				i += 2
				continue
			}
			i++
		case strings.HasPrefix(a, "--work-tree="):
			workTree = a[len("--work-tree="):]
			i++
		case gitGlobalTakesNext(a):
			// Option that consumes the next token; skip both.
			i += 2
		case strings.HasPrefix(a, "-"):
			// A one-token global option, skipped: the glued forms
			// --work-tree=, --namespace=, --exec-path=, --config-env=,
			// "-c<name>=<value>" and "-c=<name>=<value>" (git(1)'s glued short
			// form of -c), the flags -p, --paginate, --no-pager, --bare,
			// --no-replace-objects, the *-pathspecs flags, --no-optional-locks,
			// --html-path, --version, --help, and any unknown option
			// (conservative: never treated as the verb).
			i++
		default:
			verb = a
			// H55 Rules A and B read the global options (the -c values) and
			// the push remote, which decideGit never looks at. This only adds
			// refusals.
			if d, denied := g.inspectGitArgsPush(args[:i], verb, args[i+1:], effCwd); denied {
				return d
			}
			// Remaining args after the verb (args[i+1:]) are the subcommand's
			// own arguments; we look at them below for `commit --amend` detail.
			return g.decideGit(verb, args[i+1:], effCwd, gitDirOverride, workTree, cwd)
		}
	}
	// No verb found (e.g. `git --version`) → nothing to gate.
	return allowExec()
}

// gitGlobalTakesNext reports a git global option whose value is the next
// token: --work-tree, the bare -c, --namespace, --exec-path, --config-env.
func gitGlobalTakesNext(a string) bool {
	switch a {
	case "--work-tree", "-c", "--namespace", "--exec-path", "--config-env":
		return true
	}
	return false
}

// decideGit applies D17 given a resolved verb, its args, the effective cwd, and
// an optional --git-dir override.
func (g *GitGuard) decideGit(verb string, verbArgs []string, effCwd, gitDirOverride, workTree, rawCwd string) ExecDecision {
	// Determine which repository this git invocation acts on (FR-020, #1979):
	// the --git-dir target or git's discovery from the effective cwd, with
	// symlinks, gitdir files and the common dir followed. Only a protected
	// evidence repository is guarded. The guard fails closed: a target that
	// cannot be resolved (a malformed or unreadable .git, a dangling link, a
	// missing --git-dir target) is treated as the evidence repository. A
	// folder with no repository at all is not guarded, as before FR-020
	// (TestGitSandbox_AllowsUnrelated and the H55 allowed rows).
	verdict, gitDir := g.gitTarget(effCwd, gitDirOverride, workTree, rawCwd)
	protected := verdict == repoEvidence || verdict == repoUnknown
	undetermined := verdict == repoUnknown

	if !protected {
		// git operating on an independent repository, or where no repository
		// exists — normal tool policy.
		// Return an explicit allow WITH a PolicyRule so InspectExec treats the
		// git branch as handled and does not fall through to the mutator scan.
		return ExecDecision{Allowed: true, Verb: strings.ToLower(verb), PolicyRule: "git.sandbox.allow: not a protected repo"}
	}

	op := CheckGitOp(verb)
	if op.Allowed {
		return ExecDecision{
			Allowed:    true,
			Verb:       op.Verb,
			GitDir:     gitDir,
			PolicyRule: "git.sandbox.allow: read verb on protected repo (" + op.PolicyRule + ")",
		}
	}

	reason := "git '" + op.Verb + "' is denied on the protected evidence repo"
	if op.Verb == "commit" && hasAmend(verbArgs) {
		reason = "git 'commit --amend' would rewrite the protected evidence history"
	}
	policyRule := "git.sandbox.deny: " + op.PolicyRule
	if undetermined {
		reason = undeterminedGitReason(op.Verb)
		policyRule = undeterminedPolicyRulePrefix + op.PolicyRule
	}
	return ExecDecision{
		Allowed:    false,
		Verb:       op.Verb,
		GitDir:     gitDir,
		Reason:     reason,
		PolicyRule: policyRule,
	}
}

// gitTarget resolves the repository a direct git invocation acts on. With a
// --git-dir value, that value is the git dir (resolved against the effective
// cwd, where git resolves it, and against the starting cwd; either reaching a
// protected repo counts); otherwise git's discovery from effCwd decides. A
// --work-tree value that leads into a protected .git is the evidence
// repository. Every value goes through the one path rule
// (resolveGitPathValue); one that cannot be resolved, like an effective cwd
// joinDir could not resolve (""), is repoUnknown.
func (g *GitGuard) gitTarget(effCwd, gitDirOverride, workTree, rawCwd string) (repoVerdict, string) {
	if effCwd == "" {
		return repoUnknown, ""
	}
	cwdResolved := resolvePathBestEffort(effCwd, "")
	workTreeVerdict := repoOther
	if workTree != "" {
		resolved, ok := resolveGitPathValue(workTree, cwdResolved)
		if !ok {
			workTreeVerdict = repoUnknown
		} else if p, gd := g.matchesProtectedGit(resolved); p {
			return repoEvidence, gd
		}
	}
	if gitDirOverride == "" {
		v, gd := g.classifyWorkingDir(cwdResolved)
		if v == repoEvidence || workTreeVerdict != repoUnknown {
			return v, gd
		}
		return repoUnknown, ""
	}
	bases := []string{cwdResolved}
	if rawCwd != "" && rawCwd != effCwd {
		bases = append(bases, resolvePathBestEffort(rawCwd, ""))
	}
	result, resultDir := workTreeVerdict, ""
	for _, base := range bases {
		resolved, ok := resolveGitPathValue(gitDirOverride, base)
		if !ok {
			result, resultDir = repoUnknown, ""
			continue
		}
		if p, gd := g.matchesProtectedGit(resolved); p {
			return repoEvidence, gd
		}
		v, gd := g.classifyGitEntry(resolved, true)
		switch v {
		case repoEvidence:
			return v, gd
		case repoOther:
		default:
			result, resultDir = v, gd
		}
	}
	return result, resultDir
}

// hasAmend reports whether the commit subcommand args request --amend.
func hasAmend(args []string) bool {
	for _, a := range args {
		if a == "--amend" || strings.HasPrefix(a, "--amend=") {
			return true
		}
	}
	return false
}

// joinDir applies git's -C semantics through the one path rule
// (resolveGitPathValue): a relative path counts from the current effective
// dir, an absolute path replaces it, links are followed before a later "..".
// A value that cannot be resolved returns "", and "" stays "" for every later
// -C; the caller treats "" as a repository that cannot be determined.
func joinDir(cur, next string) string {
	if cur == "" {
		return ""
	}
	if next == "" {
		return cur
	}
	base := resolvePathBestEffort(cur, "")
	resolved, ok := resolveGitPathValue(next, base)
	if !ok {
		return ""
	}
	return resolved
}

// walkBestEffort is the best-effort form of the one path walk used by
// resolvePathBestEffort: base (or the process cwd) is resolved first, then p
// is walked from it; a missing rest is appended.
func walkBestEffort(p, base string) (string, bool) {
	if !filepath.IsAbs(p) {
		if base == "" {
			wd, err := os.Getwd()
			if err != nil {
				return "", false
			}
			base = wd
		}
		realBase, err := filepath.EvalSymlinks(base)
		if err != nil || !filepath.IsAbs(realBase) {
			return "", false
		}
		base = realBase
	}
	return walkGitPath(p, base, false)
}

// inspectShell scans a shell interpreter's arguments for a `-c <script>` and,
// when found, evaluates the script against the protected repos. It denies when:
//   - the effective cwd is a protected repo AND the script contains a mutating
//     git verb or a `.git`-write construct, OR
//   - the script names a protected .git path together with a mutating construct.
//
// This is the same defense-in-depth layer as the master.key/credentials.json
// shell-guard: it is not a full shell parser (LIM-02), but it closes the
// obvious `sh -c 'git commit --amend'` and `sh -c 'rm -rf .git'` vectors.
func (g *GitGuard) inspectShell(args []string, cwd string) ExecDecision {
	script := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" && i+1 < len(args) {
			script = args[i+1]
			break
		}
		if strings.HasPrefix(args[i], "-c") && len(args[i]) > 2 {
			script = args[i][2:]
			break
		}
	}
	if script == "" {
		return allowExec()
	}
	// Normalise BEFORE matching: the substring patterns below are keyed on
	// "git <verb>", so any global option between the two ("git -c a=b commit",
	// "git -C . commit", "git --git-dir=.git commit") would hide the verb from
	// every pattern while the direct-argv path (inspectGitArgs) skips those
	// same options correctly. That asymmetry was exercised live on 2026-09-12:
	// `git commit -m evidence` was denied 182 times in a protected evidence
	// repo, then `git -c user.name=Jim -c user.email=… commit -m …` went
	// straight through. Collapse "git <options…> verb" to "git verb" first.
	// Runs of spaces or tabs collapse to one space first, so "git  commit" or
	// "git<TAB>commit" cannot hide the verb from the "git <verb>" patterns
	// (#1960 S1 security round 2, F1-a). This only adds refusals.
	collapsed := collapseBlanks(strings.ToLower(script))
	// H55 Rules A and B run on the text BEFORE the global options are stripped:
	// Rule A reads the -c values the stripping removes (#1960 S1, rulings H55
	// and H55 v2). This only adds refusals.
	if d, denied := g.inspectShellPush(script, cwd); denied {
		return d
	}
	lower := stripGitGlobalOptions(collapsed)

	resolvedCwd := resolvePathBestEffort(cwd, "")
	_, cwdProtected := g.enclosingProtectedWorkdir(resolvedCwd)
	// A bash cwd may also be a write mount outside the work dir (ADR-063
	// addendum 2026-11-24). From there a script can still point git or cd at
	// the protected work dir ("git -C <work> commit", "cd <work> && git reset
	// --hard"), and the -C value is stripped above, so check (a) also runs when
	// any script token names a path inside a protected work dir. This only adds
	// refusals.
	if !cwdProtected {
		cwdProtected = g.scriptNamesProtectedWorkdir(script, cwd)
	}
	// The token check above sees literal paths judged against the starting cwd
	// only. A path operand that cannot be resolved statically (a variable,
	// command substitution, glob, "~" or backslash in the operand of cd,
	// pushd, -C, --git-dir or --work-tree, or a bare or relative cd) may still
	// land in the protected work dir, so while any work dir is registered such
	// a script gets check (a) as well. Expansions in commit messages, branch
	// names and refspecs do not trigger it (#1960 S1 security round 2, F1-a,
	// narrowed by H54). This only adds refusals.
	if !cwdProtected && len(g.resolvedWorkdirs()) > 0 && scriptHasUnresolvablePathOperand(script) {
		cwdProtected = true
	}

	// (a) mutating git verbs anywhere in the script, when cwd is a protected
	//     repo or the script names a path inside one. A script that is exactly
	//     one plain git command with a listed subcommand is decided instead by
	//     the exact check (decidePlainGitScript, #1979); the push checks above
	//     and check (b) below still apply to it. Every refusal here says how to
	//     work in a project.
	if cwdProtected {
		decided := false
		if words, ok := splitPlainGitScript(strings.Trim(script, " \t")); ok {
			if d, handled := g.decidePlainGitScript(words, cwd); handled {
				if !d.Allowed {
					// A reason that already ends a sentence is followed by
					// the hint after one space, any other after ". ".
					sep := ". "
					if strings.HasSuffix(d.Reason, ".") {
						sep = " "
					}
					d.Reason += sep + plainGitCommandHint
					return d
				}
				decided = true
			}
		}
		if !decided {
			for _, pat := range gitMutatingScriptPatterns() {
				if strings.Contains(lower, pat) {
					hint := plainGitCommandHint + " Or set cwd to that folder."
					if pat == "git push" {
						hint = pushHint
					}
					return ExecDecision{
						Allowed:    false,
						Reason:     "shell script runs a mutating git command in the protected evidence repo. " + hint,
						PolicyRule: "git.sandbox.deny: shell wrapper mutates protected repo (pattern '" + pat + "')",
					}
				}
			}
		}
	}

	// The literal git path values a script passes (-C, --git-dir,
	// --work-tree, GIT_DIR, GIT_WORK_TREE, GIT_COMMON_DIR) are judged by the
	// one path rule (#1979), wherever the script starts. This only adds
	// refusals.
	if d, denied := shellGitEnvRefusal(g.scriptGitPathVerdict(script, cwd), lower); denied {
		return d
	}

	// (b) explicit protected .git path token combined with any mutating
	//     construct anywhere in the script.
	if g.scriptNamesProtectedGit(script, cwd) {
		for _, m := range shellMutatingTokens() {
			if strings.Contains(lower, m) {
				return ExecDecision{
					Allowed:    false,
					Reason:     "shell script names a protected .git path with a write/delete construct",
					PolicyRule: "git.sandbox.deny: shell wrapper writes protected .git (token '" + m + "')",
				}
			}
		}
	}
	return allowExec()
}

// pushHint stands in for plainGitCommandHint when the refused command is git
// push, which is not one of the plain git commands.
const pushHint = "To push a project that has its own git history, start git push in the project folder itself: set cwd to that folder."

// folderThenGit matches a whole script of the shape "cd <name> && git …":
// group 1 is the name, written plainly (letters, digits, ".", "_" and "-", no
// "-" first), group 2 is what follows "git".
var folderThenGit = regexp.MustCompile(`^[ \t]*cd[ \t]+([\p{L}\p{M}\p{N}._][\p{L}\p{M}\p{N}._-]*)[ \t]*&&[ \t]*git([ \t].*)$`)

// folderGitScript returns "cd <name> && git …" as "git -C <name> …", which
// runs git in the same folder: the guard allows "cd <project> && git …" when it
// allows "git -C <project> …". That holds when the folder, with links followed,
// has a repository of its own, the command names no further folder with -C and
// the exact check (decidePlainGitScript) allows it. Every other script is
// returned as it is.
func (g *GitGuard) folderGitScript(script, cwd string) string {
	m := folderThenGit.FindStringSubmatch(script)
	if m == nil || m[1] == "." {
		return script
	}
	if v, _ := g.classifyGitEntry(filepath.Join(cwd, m[1], ".git"), false); v != repoOther {
		return script
	}
	inFolder := "git -C " + m[1] + m[2]
	if words, plain := splitPlainGitScript(inFolder); plain && !slices.Contains(words[3:], "-C") {
		if d, handled := g.decidePlainGitScript(words, cwd); handled && d.Allowed {
			return inFolder
		}
	}
	return script
}

// gitGlobalOptionRun matches the run of git GLOBAL options that may sit
// between "git" and its verb: value-taking options (with or without "=",
// the value bare or quoted) and flag options. Mirrors the option list in
// inspectGitArgs. It is not a shell parser (LIM-02): a quoted value
// containing an unbalanced quote or a shell expansion can still defeat it —
// the same limit every pattern in this file already accepts.
var gitGlobalOptionRun = regexp.MustCompile(
	`\bgit\s+(?:` +
		// value-taking option with a separate value token: -c k=v, -C dir, --git-dir x …
		`(?:-c|--git-dir|--work-tree|--namespace|--exec-path|--config-env)\s+` + gitShellWord + `\s+` +
		`|` +
		// any other single-token option, including glued forms (-cK=V, --git-dir=x,
		// --no-pager) and a quoted tail (-cuser.name="Jim Bot").
		`-` + gitShellWord + `\s+` +
		`)+`)

// gitShellWord is one shell word: runs of unquoted non-space characters and
// balanced double/single-quoted segments (which may contain spaces), in any
// order — so user.name="Jim Bot" is ONE token, as the shell would read it.
// Backtick and unnested $(...) command substitutions count as part of the word
// too, so "git -C `dirname $PWD`/work commit" still collapses to "git commit"
// (#1960 S1 security round 2, F1-a).
const gitShellWord = "(?:[^\\s\"'`$]+|\\$\\([^)]*\\)|\\$|\"[^\"]*\"|'[^']*'|`[^`]*`)+"

// blankRun matches a run of spaces and tabs.
var blankRun = regexp.MustCompile(`[ \t]+`)

// collapseBlanks turns every run of spaces and tabs into one space.
func collapseBlanks(s string) string { return blankRun.ReplaceAllString(s, " ") }

// pathWord is one shell word in an operand position: like gitShellWord, but an
// unquoted run also stops at the command separators ; & | ( ).
const pathWord = "(?:[^\\s\"'`$;&|()]+|\\$\\([^)]*\\)|\\$|\"[^\"]*\"|'[^']*'|`[^`]*`)+"

// dirChangeOperand matches a "cd" or "pushd" command and, when present, its
// operand (group 2).
var dirChangeOperand = regexp.MustCompile(`(?:^|[\s;&|(])(cd|pushd)(?:[ \t]+(` + pathWord + `))?`)

// pathOptionOperand matches the operand (group 1) of a path-taking option:
// -C <dir> or -C<dir> (git, env, and any other command), --git-dir and
// --work-tree, with "=" or blanks.
var pathOptionOperand = regexp.MustCompile(`(?:^|[\s;&|(])(?:-C|--git-dir|--work-tree)(?:=|[ \t]*)(` + pathWord + `)`)

// unresolvablePathWord reports whether a path operand holds a form whose
// target a static check cannot know: "$" (variables, command substitution),
// a backtick, a glob "*" or "?", "~" or a backslash.
func unresolvablePathWord(w string) bool { return strings.ContainsAny(w, "$`*?~\\") }

// scriptHasUnresolvablePathOperand reports whether script has a path operand
// the literal-token check cannot resolve (H54 narrowing of F1-a): an operand
// of cd, pushd, -C, --git-dir or --work-tree that holds an expansion, glob,
// "~" or backslash, or a bare or relative cd/pushd (after which the starting
// cwd no longer says where later relative paths point). Expansions anywhere
// else (commit messages, branch and remote names, refspecs) do not count.
// Not a shell parser (LIM-02).
func scriptHasUnresolvablePathOperand(script string) bool {
	for _, m := range dirChangeOperand.FindAllStringSubmatchIndex(script, -1) {
		if m[4] < 0 { // no operand: a bare cd/pushd, unless "cd" starts a longer word
			if end := m[3]; end < len(script) && !strings.ContainsRune(" \t\n\r;&|)", rune(script[end])) {
				continue
			}
			return true
		}
		w := script[m[4]:m[5]]
		if unresolvablePathWord(w) {
			return true
		}
		if !strings.HasPrefix(strings.NewReplacer(`"`, "", `'`, "").Replace(w), "/") {
			return true
		}
	}
	for _, m := range pathOptionOperand.FindAllStringSubmatch(script, -1) {
		if unresolvablePathWord(m[1]) {
			return true
		}
	}
	return false
}

// stripGitGlobalOptions rewrites every "git <global options…> <verb>" in an
// already-lowercased script to "git <verb>" so the substring patterns see
// the verb. Non-git text and "git" with no following option are untouched.
func stripGitGlobalOptions(lower string) string {
	return gitGlobalOptionRun.ReplaceAllString(lower, "git ")
}

// gitMutatingScriptPatterns returns lowercase substrings that indicate a
// mutating git invocation inside a shell script.
func gitMutatingScriptPatterns() []string {
	return []string{
		"git commit", "git rebase", "git rm", "git reset", "git checkout",
		"git merge", "git cherry-pick", "git revert", "git apply", "git am",
		"git clean", "git gc", "git prune", "git reflog", "git update-ref",
		"git filter-branch", "git replace", "git push", "git send-pack", "git init", "git config",
		"git update-index", "git symbolic-ref", "git worktree", "git stash",
		"git branch -d", "git branch -f", "git tag -d", "git tag -f",
		"--amend",
	}
}

// shellMutatingTokens returns lowercase substrings that indicate a write/delete
// construct in a shell script.
func shellMutatingTokens() []string {
	return []string{
		"rm ", "rm -", "rmdir", "mv ", "cp ", "tee ", "dd ", "truncate",
		"shred", "> ", ">>", "chmod", "chown", "ln ", "install ",
		"git commit", "git rebase", "git rm", "git reset", "--amend",
		// In-place editors (H55 re-review F5): they rewrite the file they name.
		"sed -i", "sed --in-place", "perl -i", "perl -pi", "perl -ni",
	}
}

// scriptNamesProtectedGit reports whether the script text references a path that
// resolves to a protected .git. It tokenizes on shell separators and resolves
// each token that contains ".git" against cwd.
func (g *GitGuard) scriptNamesProtectedGit(script, cwd string) bool {
	fields := strings.FieldsFunc(script, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ';', '&', '|', '(', ')', '"', '\'', '=':
			return true
		}
		return false
	})
	for _, f := range fields {
		if !strings.Contains(f, ".git") {
			continue
		}
		resolved := resolvePathBestEffort(f, cwd)
		if p, _ := g.matchesProtectedGit(resolved); p {
			return true
		}
		// Also catch a bare "<protectedWorkdir>/.git" typed as the token even
		// when the .git does not exist yet (resolvePathBestEffort handles that,
		// but guard against relative ".git" when cwd is the protected repo).
		if f == ".git" || strings.HasSuffix(f, "/.git") {
			if _, ok := g.enclosingProtectedWorkdir(resolvePathBestEffort(cwd, "")); ok {
				return true
			}
		}
	}
	return false
}

// scriptNamesProtectedWorkdir reports whether any token of script, resolved
// against cwd, lies inside a protected work dir. Tokens are split the same way
// as scriptNamesProtectedGit; a glued git "-C<dir>" token is also read as its
// directory. Like every check in this file it is not a shell parser (LIM-02):
// it judges each token against the starting cwd only.
func (g *GitGuard) scriptNamesProtectedWorkdir(script, cwd string) bool {
	if len(g.resolvedWorkdirs()) == 0 {
		return false
	}
	// A quoted word that is an absolute path naming a folder or file that
	// exists is judged whole (a folder name with a space); any other quoted
	// word is judged by its pieces (maskExistingQuotedPaths).
	script = maskExistingQuotedPaths(script, cwd)
	fields := strings.FieldsFunc(script, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ';', '&', '|', '(', ')', '"', '\'', '=':
			return true
		}
		return false
	})
	// Quote splicing (/ws/wo""rk) reads as one word to the shell, so the script
	// is also split on separators other than quotes, with the quote characters
	// removed from each word.
	unquoted := strings.FieldsFunc(script, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ';', '&', '|', '(', ')', '=':
			return true
		}
		return false
	})
	for _, w := range unquoted {
		if strings.ContainsAny(w, `"'`) {
			fields = append(fields, strings.NewReplacer(`"`, "", `'`, "").Replace(w))
		}
	}
	for _, f := range fields {
		f = unmaskQuotedBlanks(f)
		candidates := []string{f}
		if strings.HasPrefix(f, "-C") && len(f) > 2 {
			candidates = append(candidates, f[2:])
		}
		for _, c := range candidates {
			if c == "" || strings.HasPrefix(c, "-") {
				continue
			}
			if _, ok := g.enclosingProtectedWorkdir(resolvePathBestEffort(c, cwd)); ok {
				return true
			}
		}
	}
	return false
}

// ---- Package-level default guard ------------------------------------------

// DefaultGitGuard is the process-wide guard consulted by hardened_exec.Run.
// The git-evidence layer (pkg/gitevidence, W1-git) and the Play engine (W2)
// register protected work dirs here via ProtectRepoWorkdir so that EVERY
// hardened-exec child is automatically vetted — callers do not have to remember
// to check.
var DefaultGitGuard = NewGitGuard()

// ProtectRepoWorkdir registers "<workDir>/.git" as a protected evidence repo on
// the process-wide DefaultGitGuard. This is the primary entry point W1-git/W2
// call to protect a repo path.
func ProtectRepoWorkdir(workDir string) error { return DefaultGitGuard.Protect(workDir) }

// UnprotectRepoWorkdir removes a work dir from the process-wide guard.
func UnprotectRepoWorkdir(workDir string) { DefaultGitGuard.Unprotect(workDir) }

// InspectExecForGit vets argv/cwd against the process-wide DefaultGitGuard.
func InspectExecForGit(argv []string, cwd string) ExecDecision {
	return DefaultGitGuard.InspectExec(argv, cwd)
}

// IsProtectedGitPath reports whether path is at/under any protected .git on the
// process-wide DefaultGitGuard.
func IsProtectedGitPath(path string) bool {
	return DefaultGitGuard.IsProtectedGitPath(path)
}
