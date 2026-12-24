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

// storageOptionNames spells the git storage options (repository
// extensions) as git documents them; the settings file stores them in any
// case.
var storageOptionNames = map[string]string{
	"objectformat":      "objectFormat",
	"partialclone":      "partialClone",
	"worktreeconfig":    "worktreeConfig",
	"relativeworktrees": "relativeWorktrees",
	"refstorage":        "refStorage",
	"preciousobjects":   "preciousObjects",
}

// UnsupportedStorageOption names the first git storage option (a repository
// extension in the [extensions] section of the repository's settings file)
// that isolated copies do not support, or "" when there is none (#1979
// R11). The default values objectFormat=sha1 and refStorage=files are no
// option. An option git does not know is named as written. The settings
// file is read as a plain file within a size limit; a missing file means no
// option.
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
			if name, ok := storageOptionNames[key]; ok {
				return name, nil
			}
			return opt.Key, nil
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
