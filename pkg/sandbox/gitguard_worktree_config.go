package sandbox

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	gitconfig "github.com/go-git/go-git/v5/plumbing/format/config"
)

// maxGitConfigSize bounds the read of a repository config file. Real ones are
// a few kilobytes; a larger file cannot be judged and fails closed.
const maxGitConfigSize = 1 << 20

// maxWorktreeLinkHops bounds the links followed while resolving one
// core.worktree value; more than that cannot be judged and fails closed.
const maxWorktreeLinkHops = 40

// worktreeKeyAssignment finds every "worktree =" assignment in a raw config
// file, in any letter case, whatever section or comment it stands in.
var worktreeKeyAssignment = regexp.MustCompile(`(?i)worktree[ \t]*=`)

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
				target, ok := resolveWorktreeValue(v, d)
				if !ok {
					return repoUnknown, ""
				}
				if hit, gd := g.matchesProtectedGit(target); hit {
					return repoEvidence, gd
				}
			}
		}
	}
	return repoOther, ""
}

// resolveWorktreeValue resolves a raw core.worktree value the way git reaches
// it: git changes into the folder, so each step is taken on the real file
// system, a link is followed before a later ".." and ".." goes to the parent
// of the folder actually reached. Nothing is cleaned by text first, which
// would drop "lnk/.." before the link is seen. A relative value starts at
// base, the git dir holding the setting. A target that does not exist, too
// many links, or any other lookup error returns ok false.
func resolveWorktreeValue(raw, base string) (string, bool) {
	cur := base
	rest := raw
	if filepath.IsAbs(raw) {
		vol := filepath.VolumeName(raw)
		cur = vol + string(filepath.Separator)
		rest = raw[len(vol):]
	}
	if !filepath.IsAbs(cur) {
		return "", false
	}
	pending := splitPathComponents(rest)
	hops := 0
	for len(pending) > 0 {
		c := pending[0]
		pending = pending[1:]
		switch c {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, c)
		info, err := os.Lstat(next)
		if err != nil {
			return "", false
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			cur = next
			continue
		}
		hops++
		if hops > maxWorktreeLinkHops {
			return "", false
		}
		link, err := os.Readlink(next)
		if err != nil || link == "" {
			return "", false
		}
		if filepath.IsAbs(link) {
			vol := filepath.VolumeName(link)
			cur = vol + string(filepath.Separator)
			link = link[len(vol):]
		}
		pending = append(splitPathComponents(link), pending...)
	}
	return cur, true
}

// splitPathComponents splits p at every separator git accepts on this
// platform, keeping ".." and empty parts for the caller to interpret.
func splitPathComponents(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool {
		return r == '/' || r == filepath.Separator
	})
}

// readCoreWorktree returns every core.worktree value in the git config file at
// p, parsed with go-git's config decoder. A missing file holds none; a file
// that is not a regular file, cannot be read, is larger than maxGitConfigSize
// or does not parse returns ok false. Where go-git may read a value
// differently from git, ok is false too: a value holding a control character
// (a newline from a continued line, a tab), or a file whose raw text holds a
// different number of "worktree =" assignments than the values go-git found. The file is opened without blocking and
// checked as a regular file before any read, so a named pipe swapped in cannot
// hang the guard, and the read itself is bounded, so a file that grows after
// the check cannot exceed the limit.
func readCoreWorktree(p string) ([]string, bool) {
	if _, err := os.Stat(p); err != nil {
		if errors.Is(err, fs.ErrNotExist) || isNotDirErr(err) {
			return nil, true
		}
		return nil, false
	}
	f, err := openGitFileNoBlock(p)
	if err != nil {
		return nil, false
	}
	data, readOK := readRegularBounded(f, maxGitConfigSize)
	// A failed close counts as a failed read, which fails closed.
	if closeErr := f.Close(); closeErr != nil || !readOK {
		return nil, false
	}
	cfg := gitconfig.New()
	if err := gitconfig.NewDecoder(bytes.NewReader(data)).Decode(cfg); err != nil {
		return nil, false
	}
	// A file may hold several [core] sections; git reads every one.
	var values []string
	for _, s := range cfg.Sections {
		if s.IsName("core") {
			values = append(values, s.OptionAll("worktree")...)
		}
	}
	for _, v := range values {
		if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return nil, false
		}
	}
	if len(worktreeKeyAssignment.FindAllIndex(data, -1)) != len(values) {
		return nil, false
	}
	return values, true
}

// readRegularBounded reads the opened file f when it is a regular file of at
// most limit bytes. It reads at most limit+1 bytes, so a file that is or grows
// larger is detected without reading it whole.
func readRegularBounded(f *os.File, limit int64) ([]byte, bool) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false
	}
	return data, true
}

// readDirNoBlock lists the folder p like os.ReadDir, sorted by name, but opens
// it without blocking, so a named pipe swapped in for the folder after an
// earlier check fails at once instead of hanging the guard.
func readDirNoBlock(p string) ([]fs.DirEntry, error) {
	f, err := openGitFileNoBlock(p)
	if err != nil {
		return nil, err
	}
	entries, readErr := f.ReadDir(-1)
	// A failed close counts as a failed read, which fails closed.
	if closeErr := f.Close(); readErr == nil && closeErr != nil {
		readErr = closeErr
	}
	if readErr != nil {
		return nil, readErr
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}
