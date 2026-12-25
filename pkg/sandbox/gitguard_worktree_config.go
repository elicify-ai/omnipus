package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	gitconfig "github.com/go-git/go-git/v5/plumbing/format/config"
)

// maxGitConfigSize bounds the read of a repository config file. Real ones are
// a few kilobytes; a larger file cannot be judged and fails closed.
const maxGitConfigSize = 1 << 20

// worktreeConfigVerdict reads core.worktree from the "config" and
// "config.worktree" files of a git dir and of its common dir (FR-020, #1979).
// A relative value counts from the folder holding that file, as git counts it
// from the git dir. A value that leads to or into a protected .git makes the
// repository the evidence repository: git would write that folder's files on
// checkout. A file that exists but cannot be read or parsed, or a value whose
// target cannot be known, is repoUnknown. Otherwise repoOther. The setting as
// such is never refused: submodules use it normally, and a value naming the
// work folder itself is fine.
func (g *GitGuard) worktreeConfigVerdict(dirs ...string) (repoVerdict, string) {
	seen := map[string]bool{}
	for _, d := range dirs {
		for _, name := range []string{"config", "config.worktree"} {
			p := filepath.Join(d, name)
			if seen[p] {
				continue
			}
			seen[p] = true
			values, ok := readCoreWorktree(p)
			if !ok {
				return repoUnknown, ""
			}
			for _, v := range values {
				if v == "" {
					continue
				}
				if strings.HasPrefix(v, "~") {
					return repoUnknown, ""
				}
				if !filepath.IsAbs(v) {
					v = filepath.Join(d, v)
				}
				target := resolvePathBestEffort(v, "")
				if hit, gd := g.matchesProtectedGit(target); hit {
					return repoEvidence, gd
				}
			}
		}
	}
	return repoOther, ""
}

// readCoreWorktree returns every core.worktree value in the git config file at
// p, parsed with go-git's config decoder. A missing file holds none; a file
// that cannot be read, is too large or does not parse returns ok false.
func readCoreWorktree(p string) ([]string, bool) {
	info, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || isNotDirErr(err) {
			return nil, true
		}
		return nil, false
	}
	if !info.Mode().IsRegular() || info.Size() > maxGitConfigSize {
		return nil, false
	}
	// #nosec G304 -- reading the config of the repository under inspection is
	// this function's purpose; it only reads, bounded by maxGitConfigSize.
	f, err := os.Open(p)
	if err != nil {
		return nil, false
	}
	cfg := gitconfig.New()
	decodeErr := gitconfig.NewDecoder(f).Decode(cfg)
	// A failed close counts as a failed read, which fails closed.
	if closeErr := f.Close(); closeErr != nil || decodeErr != nil {
		return nil, false
	}
	// A file may hold several [core] sections; git reads every one.
	var values []string
	for _, s := range cfg.Sections {
		if s.IsName("core") {
			values = append(values, s.OptionAll("worktree")...)
		}
	}
	return values, true
}
