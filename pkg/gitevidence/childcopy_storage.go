package gitevidence

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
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
// records, in lower case. The default values objectformat=sha1 and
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
	return "", nil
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
