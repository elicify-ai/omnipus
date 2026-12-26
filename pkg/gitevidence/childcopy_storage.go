package gitevidence

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	formatcfg "github.com/go-git/go-git/v5/plumbing/format/config"
)

// repoConfigLimit is the largest repository settings file read when looking
// for git storage options.
const repoConfigLimit = 1 << 20

// UnsupportedStorageOption names the first git storage option (a repository
// extension in the [extensions] section of the repository's settings file:
// objectformat, partialclone, worktreeconfig, relativeworktrees, refstorage,
// preciousobjects, or one git does not know) that isolated copies do not
// support, or "" when there is none (#1979 R11). The name is the one git
// records, in lower case. Four more signals get a name Omnipus gives: a
// remote marked as a promisor (a clone made with --filter) is
// partialclone, a shallow file in the common git folder (a clone made
// with --depth) is shallow, an objects folder that is a link or not a
// folder is objectslink, and an objects/info/alternates entry in the
// common git folder (a clone made with --shared or --reference) is
// alternates. The default values objectformat=sha1 and
// refstorage=files are no option. The settings file is read as a plain file
// within a size limit; a missing file means no option.
func UnsupportedStorageOption(id RepoIdentity) (string, error) {
	data, err := readPlainFile(filepath.Join(id.CommonDir, "config"), repoConfigLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("gitevidence: read the repository settings: %w", err)
	}
	cfg := formatcfg.New()
	if err = formatcfg.NewDecoder(bytes.NewReader(data)).Decode(cfg); err != nil {
		return "", fmt.Errorf("gitevidence: read the repository settings: %w", err)
	}
	for _, s := range cfg.Sections {
		if !strings.EqualFold(s.Name, "extensions") {
			continue
		}
		for _, opt := range s.Options {
			key := strings.ToLower(opt.Key)
			value := strings.ToLower(strings.TrimSpace(opt.Value))
			if (key == "objectformat" && value == "sha1") || (key == "refstorage" && value == "files") {
				continue
			}
			return key, nil
		}
	}
	if promisorRemote(cfg) {
		return "partialclone", nil
	}
	if name, err := shallowRepository(id); err != nil || name != "" {
		return name, err
	}
	if name, err := objectsLink(id); err != nil || name != "" {
		return name, err
	}
	return sourceAlternates(id)
}

// objectsLink is "objectslink" when the repository's objects folder (in its
// common git folder) is a link or not a folder: a copy's alternates line
// and the helper's read access would follow it somewhere else.
func objectsLink(id RepoIdentity) (string, error) {
	info, err := os.Lstat(id.objectsDir())
	if err != nil {
		return "", fmt.Errorf("gitevidence: look at the objects folder: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "objectslink", nil
	}
	return "", nil
}

// sourceAlternates is "alternates" when the repository's common git folder
// holds an objects/info/alternates entry: the repository borrows objects
// from another one, so a copy linked to its objects folder would depend on
// a third folder too.
func sourceAlternates(id RepoIdentity) (string, error) {
	_, err := os.Lstat(filepath.Join(id.CommonDir, "objects", "info", "alternates"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("gitevidence: look for borrowed objects: %w", err)
	}
	return "alternates", nil
}

// shallowRepository is "shallow" when the repository's common git folder
// holds a shallow file (a clone made with --depth): its history is cut
// off, so a copy cannot be given the full ancestry.
func shallowRepository(id RepoIdentity) (string, error) {
	_, err := os.Lstat(filepath.Join(id.CommonDir, "shallow"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("gitevidence: look for a shallow history: %w", err)
	}
	return "shallow", nil
}

// promisorRemote reports whether a remote of the repository is marked
// remote.<name>.promisor=true: a partial clone. git records a clone made
// with --filter that way, without the partialclone extension.
func promisorRemote(cfg *formatcfg.Config) bool {
	for _, s := range cfg.Sections {
		if !strings.EqualFold(s.Name, "remote") {
			continue
		}
		for _, sub := range s.Subsections {
			for _, opt := range sub.Options {
				if !strings.EqualFold(opt.Key, "promisor") {
					continue
				}
				// git's spellings of true; a key without a value is true too.
				switch strings.ToLower(strings.TrimSpace(opt.Value)) {
				case "", "true", "yes", "on", "1":
					return true
				}
			}
		}
	}
	return false
}

// PlainReason is the reason a person sees for a failed git step: git's own
// output when git reported something, otherwise the error text without the
// internal package prefix.
func PlainReason(err error) string {
	var gitErr *GitError
	if errors.As(err, &gitErr) && strings.TrimSpace(gitErr.Output) != "" {
		return strings.TrimSpace(gitErr.Output)
	}
	return withoutPrefix(err.Error())
}

func withoutPrefix(s string) string { return strings.ReplaceAll(s, "gitevidence: ", "") }
