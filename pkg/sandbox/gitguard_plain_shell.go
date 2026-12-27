package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// plainGitCommandHint is the sentence a refused shell script from a protected
// work folder carries: how to run a git command in a project instead (#1979).
const plainGitCommandHint = "To work in a project, run one plain git command with -C <project folder>, for example add, commit, merge or pull."

// plainScriptForbidden holds every character that makes a shell script more
// than one plain command: separators, redirections, expansions, substitutions,
// escapes, globs, comments and line breaks. A script holding any of them, even
// inside quotes, keeps the substring rules of inspectShell.
const plainScriptForbidden = ";&|<>$()`\\*?[]{}~#\n\r"

// plainGitSubcommands are the git subcommands a single plain command may run
// from a protected work folder, decided by the exact check (inspectGitArgs) or,
// for init, by plainGitInit. Every other subcommand keeps the substring rules.
var plainGitSubcommands = map[string]struct{}{
	"add": {}, "commit": {}, "merge": {}, "checkout": {}, "switch": {}, "restore": {},
	"branch": {}, "tag": {}, "stash": {}, "reset": {}, "revert": {}, "cherry-pick": {},
	"config": {}, "fetch": {}, "pull": {}, "rm": {}, "mv": {}, "clean": {}, "init": {},
}

// splitPlainGitScript reports whether script is exactly one plain git command
// and returns its words as the shell would split them: blanks separate words,
// single and double quotes group and are removed. A script with any character
// of plainScriptForbidden, an unbalanced quote, or a first word other than
// "git" is not plain.
func splitPlainGitScript(script string) ([]string, bool) {
	if strings.ContainsAny(script, plainScriptForbidden) {
		return nil, false
	}
	var words []string
	var cur strings.Builder
	inWord := false
	var quote rune
	for _, r := range script {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
			inWord = true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if inWord {
		words = append(words, cur.String())
	}
	if len(words) < 2 || words[0] != "git" {
		return nil, false
	}
	return words, true
}

// hasDotDotElement reports whether a path has a ".." element. Paths are joined
// and cleaned by text before links are followed, so "link/.." could leave the
// folder it seems to name; such a script keeps the substring rules.
func hasDotDotElement(p string) bool {
	for _, e := range strings.Split(p, "/") {
		if e == ".." {
			return true
		}
	}
	return false
}

// decidePlainGitScript decides a single plain git command (the words of
// splitPlainGitScript) run from a protected work folder. handled is false when
// the command is outside the narrow rule: a global option other than -C or
// -c user.name / -c user.email, a subcommand not in plainGitSubcommands, a ".."
// in a -C value, an argument naming a protected .git, or a config scope outside
// the project. The caller then keeps the substring rules.
func (g *GitGuard) decidePlainGitScript(words []string, cwd string) (ExecDecision, bool) {
	effCwd := cwd
	if effCwd == "" {
		effCwd = "."
	}
	i := 1
	for ; i < len(words); i++ {
		w := words[i]
		if w == "-C" || w == "-c" {
			if i+1 >= len(words) {
				return ExecDecision{}, false
			}
			v := words[i+1]
			if w == "-C" {
				if hasDotDotElement(v) {
					return ExecDecision{}, false
				}
				effCwd = joinDir(effCwd, v)
			} else if !identityConfigValue(v) {
				return ExecDecision{}, false
			}
			i++
			continue
		}
		if strings.HasPrefix(w, "-") {
			return ExecDecision{}, false
		}
		break
	}
	if i >= len(words) {
		return ExecDecision{}, false
	}
	verb, verbArgs := words[i], words[i+1:]
	if _, ok := plainGitSubcommands[verb]; !ok {
		return ExecDecision{}, false
	}
	if g.wordsNameProtectedGit(verbArgs, effCwd, cwd) {
		return ExecDecision{}, false
	}
	if verb == "config" && configLeavesTheProject(verbArgs) {
		return ExecDecision{}, false
	}
	if verb == "init" {
		return g.plainGitInit(verbArgs, effCwd), true
	}
	return g.inspectGitArgs(words[1:], cwd), true
}

// identityConfigValue reports whether a -c value sets user.name or user.email.
func identityConfigValue(v string) bool {
	key, _, ok := strings.Cut(v, "=")
	if !ok {
		return false
	}
	key = strings.ToLower(key)
	return key == "user.name" || key == "user.email"
}

// wordsNameProtectedGit reports whether an argument, or the value of an
// "--option=value" argument, resolves inside a protected .git, judged from the
// effective folder and from the starting folder.
func (g *GitGuard) wordsNameProtectedGit(args []string, effCwd, cwd string) bool {
	for _, a := range args {
		candidates := []string{a}
		if strings.HasPrefix(a, "-") {
			if _, v, ok := strings.Cut(a, "="); ok {
				candidates = []string{v}
			} else {
				continue
			}
		}
		for _, c := range candidates {
			if c == "" {
				continue
			}
			for _, base := range []string{effCwd, cwd} {
				if p, _ := g.matchesProtectedGit(resolvePathBestEffort(c, base)); p {
					return true
				}
			}
		}
	}
	return false
}

// configLeavesTheProject reports a git config option that reads or writes a
// file other than the project's own config: --global, --system, --file, -f and
// --blob, also abbreviated.
func configLeavesTheProject(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "-f") {
			return true
		}
		if !strings.HasPrefix(a, "--") {
			continue
		}
		name, _, _ := strings.Cut(a[2:], "=")
		if name == "" {
			continue
		}
		for _, full := range []string{"global", "system", "file", "blob"} {
			if strings.HasPrefix(full, name) {
				return true
			}
		}
	}
	return false
}

// initLongOptions are the git init long options a plain command may use; an
// abbreviation must name exactly one of them. initLongTakesNext lists those
// whose value may be the next word.
var (
	initLongOptions   = []string{"quiet", "bare", "shared", "initial-branch", "object-format", "ref-format"}
	initLongTakesNext = map[string]bool{"initial-branch": true, "object-format": true, "ref-format": true}
)

// plainGitInit decides "git init [options] [folder]" from a protected work
// folder: allowed only for a folder strictly inside a protected work folder,
// outside every protected .git, that does not exist yet or is an empty folder,
// and without --separate-git-dir or --template (#1979).
func (g *GitGuard) plainGitInit(args []string, effCwd string) ExecDecision {
	refuse := func(reason string) ExecDecision {
		return ExecDecision{
			Allowed:    false,
			Verb:       "init",
			Reason:     reason,
			PolicyRule: "git.sandbox.deny: shell git init outside a new or empty folder in the work folder",
		}
	}
	const where = "git init is allowed only for a new or empty folder inside the work folder"
	operand, haveOperand := "", false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if i+1 < len(args) {
				if haveOperand || i+2 < len(args) {
					return refuse(where)
				}
				operand, haveOperand = args[i+1], true
			}
			i = len(args)
		case strings.HasPrefix(a, "--"):
			name, _, hasValue := strings.Cut(a[2:], "=")
			if name == "" || strings.HasPrefix("separate-git-dir", name) || strings.HasPrefix("template", name) {
				return refuse("git init with --separate-git-dir or --template is not allowed from the work folder")
			}
			full := ""
			for _, o := range initLongOptions {
				if strings.HasPrefix(o, name) {
					if full != "" {
						return refuse(where)
					}
					full = o
				}
			}
			if full == "" {
				return refuse(where)
			}
			if initLongTakesNext[full] && !hasValue {
				i++
			}
		case a == "-b":
			i++
		case a == "-q" || (strings.HasPrefix(a, "-b") && len(a) > 2):
		case strings.HasPrefix(a, "-"):
			return refuse(where)
		default:
			if haveOperand {
				return refuse(where)
			}
			operand, haveOperand = a, true
		}
	}
	if !haveOperand {
		// Without a folder argument git makes the repository in the folder
		// it runs in (git-init(1)): the start folder, moved by -C.
		operand = "."
	}
	if hasDotDotElement(operand) {
		return refuse(where)
	}
	if effCwd == "" {
		return refuse(where)
	}
	target := resolvePathBestEffort(operand, resolvePathBestEffort(effCwd, ""))
	for _, e := range strings.Split(filepath.ToSlash(target), "/") {
		if strings.EqualFold(e, ".git") {
			return refuse(where)
		}
	}
	if p, _ := g.matchesProtectedGit(target); p {
		return refuse(where)
	}
	inside := false
	for _, wd := range g.resolvedWorkdirs() {
		if target != wd && pathIsUnder(target, wd) {
			inside = true
			break
		}
	}
	if !inside {
		return refuse(where)
	}
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil || !info.IsDir():
		return refuse(where)
	default:
		entries, rerr := readDirNoBlock(target)
		if rerr != nil || len(entries) > 0 {
			return refuse(where)
		}
	}
	return ExecDecision{
		Allowed:    true,
		Verb:       "init",
		PolicyRule: "git.sandbox.allow: git init of a new or empty folder inside the work folder",
	}
}
