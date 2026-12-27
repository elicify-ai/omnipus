package sandbox

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	gitconfig "github.com/go-git/go-git/v5/plumbing/format/config"
)

// maxGitConfigSize bounds the read of a repository config file. Real ones are
// a few kilobytes; a larger file cannot be judged and fails closed.
const maxGitConfigSize = 1 << 20

// maxGitPathLinkHops bounds the links followed while resolving one path
// value; more than that cannot be judged and fails closed.
const maxGitPathLinkHops = 40

// worktreeKeyAssignment finds every "worktree =" assignment in a raw config
// file, in any letter case, whatever section or comment it stands in.
var worktreeKeyAssignment = regexp.MustCompile(`(?i)worktree[ \t]*=`)

// worktreeConfigVerdict reads core.worktree from the "config" and
// "config.worktree" files of a git dir and of its common dir (FR-020, #1979).
// A relative value counts from the folder holding that file, as git counts it
// from the git dir. A value that leads to or into a protected .git makes the
// repository the evidence repository: git would write that folder's files on
// checkout. A file that exists but cannot be read or parsed, a file with more
// than one value, or a value whose target cannot be known, is repoUnknown.
// Otherwise repoOther. The setting as such is never refused: submodules use it
// normally, and a value naming the work folder itself is fine.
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
			if !ok || len(values) > 1 {
				return repoUnknown, ""
			}
			for _, v := range values {
				if v == "" {
					continue
				}
				if strings.HasPrefix(v, "~") {
					return repoUnknown, ""
				}
				target, ok := resolveGitPathValue(v, d)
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

// resolveGitPathValue is the one path rule of the git guard (#1979). It
// resolves a raw path value the guard reads (core.worktree, a "commondir"
// file, the "gitdir:" line of a .git file, -C, --git-dir, --work-tree and a
// literal GIT_DIR, GIT_WORK_TREE or GIT_COMMON_DIR) the way git reaches it,
// and refuses (ok false) what is unusual instead of copying git's handling:
// a control character, a leading or trailing space, on Windows a leading
// slash without a drive, a target that does not exist, any step through /proc
// or through a special entry such as a Windows junction, and too many links.
// A relative value starts at base, which must be an absolute folder already
// resolved through links.
func resolveGitPathValue(raw, base string) (string, bool) {
	if raw == "" || strings.IndexFunc(raw, unicode.IsControl) >= 0 || strings.TrimSpace(raw) != raw {
		return "", false
	}
	return walkGitPath(raw, base, true)
}

// resolveGitPathValueMissingOK is resolveGitPathValue for a value whose
// target may not exist yet: a value that fails only because a part of it
// is missing resolves through its existing part and reports exists false.
// Every other refusal of the one path rule (a control character, a
// leading or trailing blank, /proc, a special entry, a link loop, a
// Windows root-relative value) still reports ok false.
func resolveGitPathValueMissingOK(raw, base string) (resolved string, exists, ok bool) {
	if p, found := resolveGitPathValue(raw, base); found {
		return p, true, true
	}
	if raw == "" || strings.TrimSpace(raw) != raw || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", false, false
	}
	p, walked := walkGitPath(raw, base, false)
	if !walked {
		return "", false, false
	}
	return p, false, true
}

// walkGitPath resolves raw step by step on the real file system, as git does
// when it changes into a folder: a link is followed before a later "..", and
// ".." goes to the parent of the folder actually reached. Nothing is cleaned
// by text first, which would drop "lnk/.." before the link is seen. With
// strict, a missing step returns ok false; without it, the missing rest is
// appended cleaned (it holds no link to follow). A step through /proc, a
// special entry, more than maxGitPathLinkHops links, on Windows a value or
// link with a leading slash and no drive, or any other lookup error returns
// ok false.
func walkGitPath(raw, base string, strict bool) (string, bool) {
	if windowsRootRelative(raw) {
		return "", false
	}
	cur := base
	rest := raw
	if filepath.IsAbs(raw) {
		vol := filepath.VolumeName(raw)
		cur = vol + string(filepath.Separator)
		rest = raw[len(vol):]
	}
	if !filepath.IsAbs(cur) || throughProc(cur) {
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
		if throughProc(next) {
			return "", false
		}
		info, err := os.Lstat(next)
		if err != nil {
			if strict || (!errors.Is(err, fs.ErrNotExist) && !isNotDirErr(err)) {
				return "", false
			}
			return filepath.Join(append([]string{next}, pending...)...), true
		}
		if info.Mode()&specialEntryModes != 0 {
			return "", false
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			cur = next
			continue
		}
		hops++
		if hops > maxGitPathLinkHops {
			return "", false
		}
		link, err := os.Readlink(next)
		if err != nil || link == "" || windowsRootRelative(link) {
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

// specialEntryModes are the entry types a path step may not be: a Windows
// junction or other reparse point (ModeIrregular), a device, a named pipe or a
// socket.
const specialEntryModes = fs.ModeIrregular | fs.ModeDevice | fs.ModeCharDevice | fs.ModeNamedPipe | fs.ModeSocket

// throughProc reports a step into /proc on a system that has it. /proc/self
// names the guard's own process when the guard reads it and git's process
// when git does, so no answer reached through it holds for git; /dev/fd links
// there too.
func throughProc(p string) bool {
	return runtime.GOOS != "windows" && pathIsUnder(p, "/proc")
}

// windowsRootRelative reports, on Windows, a path with a leading slash and no
// drive: git treats it as absolute, Go as relative.
func windowsRootRelative(p string) bool {
	if runtime.GOOS != "windows" || p == "" || filepath.VolumeName(p) != "" {
		return false
	}
	return p[0] == '/' || p[0] == '\\'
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
// or does not parse returns ok false. Where go-git may read the file
// differently from git, ok is false too: a control character in the raw file
// other than a line end or a tab (a lone carriage return is seen here, before
// go-git drops it), a value holding a control character (a newline from a
// continued line, a tab), or a raw text with a different number of
// "worktree =" assignments than the values go-git found. The file is opened
// without blocking and checked as a regular file before any read, so a named
// pipe swapped in cannot hang the guard, and the read itself is bounded, so a
// file that grows after the check cannot exceed the limit.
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
	if !rawConfigControlsOK(data) {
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

// rawConfigControlsOK reports whether the raw config text holds no control
// character other than a newline, a tab, or a carriage return directly before
// a newline. Text that is not valid UTF-8 is refused as well.
func rawConfigControlsOK(data []byte) bool {
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size <= 1 {
			return false
		}
		switch {
		case r == '\n' || r == '\t':
		case r == '\r':
			if i+1 >= len(data) || data[i+1] != '\n' {
				return false
			}
		case unicode.IsControl(r):
			return false
		}
		i += size
	}
	return true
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
