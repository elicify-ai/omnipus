// shell_folder_words.go: reads a write target in a command as the shell reads
// it, so that the bash path guard can judge a path in a connected folder or in
// the workspace by its full name, whatever characters the name contains.

package tools

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

// folderWriteCommands are the commands whose operands are the files they write
// or delete, opened exactly as named. Of cp only the destination counts.
var folderWriteCommands = setOf(
	"touch", "truncate", "tee", "mkdir", "cp", "mv", "rm", "rmdir", "unlink", "shred",
)

// plainOperators are the separators and output redirects of a plain command.
var plainOperators = setOf(";", "&&", "||", "|", ">", ">>", ">|", ">&")

// otherShellBuiltins are the commands built into dash or bash, and the keywords
// that programIntroducingKeywords leaves out. Missing on purpose are cd, echo,
// exit, false, printf, pwd, test and true, which a plain command may use
// (plainProgram has the one exception for printf).
var otherShellBuiltins = setOf(
	".", ":", "[", "alias", "bg", "bind", "break", "builtin", "caller", "chdir", "command",
	"compgen", "complete", "compopt", "continue", "declare", "dirs", "disown", "enable", "eval",
	"exec", "export", "fc", "fg", "getopts", "hash", "help", "history", "jobs", "kill", "let",
	"local", "logout", "mapfile", "popd", "pushd", "read", "readarray", "readonly", "return",
	"set", "shift", "shopt", "source", "suspend", "times", "trap", "type", "typeset", "ulimit",
	"umask", "unalias", "unset", "wait",
	"case", "coproc", "for", "function", "select", "time",
)

// folderWords finds the write targets of one command that lie in a folder the
// turn may write to.
type folderWords struct {
	text  pathUseClassifier
	roots []string
	home  string
	// plain is plainCommand's answer. Without it no target is recognised.
	plain bool
}

// folderWord is one recognised write target.
type folderWord struct {
	path string
	// rootEnd is the offset just past the folder's own name in the command, and
	// past the slash that follows it unless the rest holds a list of paths.
	rootEnd int
	// inside is false when the path leaves the folder through a link, contains
	// Omnipus's data folder, or is the folder itself in a command that would
	// take it away.
	inside bool
}

// newFolderWords prepares cmd. The result recognises nothing on Windows, whose
// shell quotes differently, and nothing in a command that is not plain.
func newFolderWords(cmd string, policy fspolicy.FSPolicy, home string) folderWords {
	if runtime.GOOS == "windows" {
		return folderWords{}
	}
	mask, balanced := shellQuoteMask(cmd)
	w := folderWords{text: pathUseClassifier{cmd: cmd, mask: mask}, home: home}
	for _, root := range append(slices.Clone(policy.AllowedRoots), policy.WorkDir) {
		if root = filepath.Clean(root); filepath.IsAbs(root) && root != "/" {
			w.roots = append(w.roots, root)
		}
	}
	w.plain = balanced && !hasLineContinuation(cmd) && w.plainCommand()
	return w
}

// at returns the write target whose path begins at start, for a candidate that
// the ordinary scan ends at end. ok is false when the word is not a write
// target in a known folder, or when the candidate already covers the folder's
// name.
func (w folderWords) at(start, end int) (word folderWord, ok bool) {
	if !w.plain || start < 0 || start >= len(w.text.cmd) {
		return folderWord{}, false
	}
	wordStart := start
	for wordStart > 0 && (w.text.cmd[wordStart-1] == '\'' || w.text.cmd[wordStart-1] == '"') {
		wordStart--
	}
	if wordStart > 0 && (w.text.mask[wordStart-1] || !endsLiteralWord(w.text.cmd[wordStart-1])) {
		return folderWord{}, false
	}
	return w.targetAt(wordStart, end)
}

// targetAt returns the write target that is the word beginning at wordStart. A
// folder whose name ends at or before the offset covered is passed over. A
// folder in another spelling that the file system accepts (an accent, upper or
// lower case, a link) is found by identity, in the same order, when no folder
// matched as text; the target is then judged under the folder's own path.
func (w folderWords) targetAt(wordStart, covered int) (word folderWord, ok bool) {
	path, ends, literal := literalWord(w.text.cmd, wordStart)
	if !literal || covered >= ends[len(ends)-1] || slices.Contains(strings.Split(path, "/"), "..") {
		return folderWord{}, false
	}
	folderItself, isTarget := w.writeTarget(filepath.Clean(path), wordStart)
	if !isTarget {
		return folderWord{}, false
	}
	for _, asText := range []bool{true, false} {
		for _, root := range w.roots {
			named := 0 // how much of the word names the folder
			if !asText {
				_, named = fspolicy.GrantedRootOf(path, []string{root})
			} else if path == root || strings.HasPrefix(path, root+"/") {
				named = len(root)
			}
			if named == 0 || covered >= ends[named-1] {
				continue
			}
			target := filepath.Clean(root + path[named:])
			last := named - 1
			if len(ends) > named && !strings.Contains(target[len(root):], ":/") {
				last++ // the slash
			}
			return folderWord{
				path:    target,
				rootEnd: ends[last],
				inside: (folderItself || target != root) && staysInFolder(target, root) &&
					(w.home == "" || !fspolicy.CoversForDeny(target, w.home)),
			}, true
		}
	}
	return folderWord{}, false
}

// cuts reports whether raw stops in the middle of a known folder's name.
func (w folderWords) cuts(raw string) bool {
	return slices.ContainsFunc(w.roots, func(root string) bool {
		return len(root) > len(raw) && strings.HasPrefix(root, raw) && root[len(raw)] != '/'
	})
}

// writeTarget reports whether the word at wordStart, whose value is path, is
// the target of an output redirect or an operand of a folderWriteCommands
// command, and whether that use may name the connected folder itself.
func (w folderWords) writeTarget(path string, wordStart int) (folderItself, ok bool) {
	segStart, segEnd := w.text.segmentBounds(wordStart)
	if w.text.precededByOutputRedirect(wordStart, segStart) {
		return true, true
	}
	words := w.text.segmentCommandWords(segStart, segEnd)
	if len(words) == 0 || words[0][0] == wordStart {
		return false, false
	}
	name := w.text.cmd[words[0][0]:words[0][1]]
	switch name {
	case "rm", "rmdir", "unlink", "shred":
		return false, true
	case "mv":
		return isLastOperand(w.text.cmd[words[0][0]:segEnd], path), true
	case "cp":
		return true, isLastOperand(w.text.cmd[words[0][0]:segEnd], path)
	}
	return true, folderWriteCommands[name]
}

// isLastOperand reports whether path is the last word of a cp or mv command
// and no earlier word names it or can be an option that changes which word is
// the destination.
func isLastOperand(segment, path string) bool {
	words, ok := tokenizeShellWords(segment)
	if !ok || len(words) < 3 || filepath.Clean(words[len(words)-1]) != path {
		return false
	}
	return !slices.ContainsFunc(words[1:len(words)-1], func(word string) bool {
		return filepath.Clean(word) == path || (strings.HasPrefix(word, "-") && strings.ContainsAny(word, "tT")) ||
			strings.ContainsAny(word[:min(1, len(word))], "*?[{")
	})
}

// plainCommand reports whether the command consists only of literal words and
// file name patterns, quotes, line breaks and plainOperators, with every
// program run under its own name. A write target may contain any character.
func (w folderWords) plainCommand() bool {
	c := w.text
	for i := 0; i < len(c.cmd); {
		if !c.mask[i] && strings.IndexByte(" \t\n", c.cmd[i]) >= 0 {
			i++
			continue
		}
		end := i
		for end < len(c.cmd) && !c.mask[end] && strings.IndexByte(";&|>", c.cmd[end]) >= 0 {
			end++
		}
		if end > i {
			if !plainOperators[c.cmd[i:end]] {
				return false
			}
			i = end
			continue
		}
		for end < len(c.cmd) && (c.mask[end] || !endsLiteralWord(c.cmd[end])) {
			end++
		}
		if !c.plainWord(i, end) {
			if _, isTarget := w.targetAt(i, 0); !isTarget {
				return false
			}
		}
		i = end
	}
	for i := 0; i < len(c.cmd); i++ {
		segStart, segEnd := c.segmentBounds(i)
		words := c.segmentCommandWords(segStart, segEnd)
		if len(words) > 0 && !c.plainProgram(words) {
			return false
		}
		i = segEnd // the separator, which the loop steps over
	}
	return true
}

// plainWord reports whether the shell takes the word [start, end) literally or
// as a file name pattern. It is false for an empty range: the byte at start is
// then an operator that a plain command does not have.
func (c pathUseClassifier) plainWord(start, end int) bool {
	if start == end || c.cmd[start] == '#' || strings.ContainsAny(c.cmd[start:end], "$`\r") {
		return false
	}
	for i := start; i < end; i++ {
		if !c.mask[i] && strings.IndexByte("{}[]", c.cmd[i]) >= 0 {
			return false
		}
	}
	return true
}

// plainProgram reports whether a command's first word is a program name that
// is not a keyword, an assignment, a wrapper, one of otherShellBuiltins or
// `printf -v`, which sets a variable.
func (c pathUseClassifier) plainProgram(words [][2]int) bool {
	name := c.cmd[words[0][0]:words[0][1]]
	if name == "printf" && len(words) > 1 {
		format := stripShellQuotes(c.cmd[words[1][0]:words[1][1]])
		if format != "" && strings.IndexByte("-*?", format[0]) >= 0 {
			return false
		}
	}
	return !programIntroducingKeywords[name] && !otherShellBuiltins[name] && !shellrule.IsWrapperCommand(filepath.Base(name)) &&
		!strings.ContainsFunc(name, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("_-+./", r)
		})
}

// staysInFolder reports whether path is still inside root once links are
// resolved. A link whose target is missing counts as leaving.
func staysInFolder(path, root string) bool {
	resolved, err := resolvePathAgainstExistingAncestor(path)
	if err != nil {
		return false
	}
	resolvedRoot, err := resolvePathAgainstExistingAncestor(root)
	if err != nil || !resolvedExistingRoot(root, resolvedRoot) || !isWithinWorkspace(resolved, resolvedRoot) {
		return false
	}
	info, err := os.Lstat(resolved)
	return errors.Is(err, os.ErrNotExist) || (err == nil && info.Mode()&os.ModeSymlink == 0)
}

// literalWord returns the value of the shell word that begins at start, and
// for each byte of the value the offset just past it in s. ok is false when
// the shell would expand the word or its quotes do not close.
func literalWord(s string, start int) (value string, ends []int, ok bool) {
	var out []byte
	var quote byte
	var opened, closed bool // unquoted braces; a pair can expand
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote == 0 && endsLiteralWord(c) {
			break
		}
		switch {
		case quote != 0 && c == quote:
			quote = 0
			continue
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
			continue
		case c == '\\' && quote != '\'':
			if i+1 == len(s) {
				return "", nil, false
			}
			if quote == 0 || strings.IndexByte("$`\"\\", s[i+1]) >= 0 {
				i++
				c = s[i]
			}
		case quote != '\'' && (c == '$' || c == '`'), quote == 0 && strings.IndexByte("*?[", c) >= 0:
			return "", nil, false
		case quote == 0:
			opened = opened || c == '{'
			closed = closed || c == '}'
		}
		out = append(out, c)
		ends = append(ends, i+1)
	}
	return string(out), ends, quote == 0 && len(out) > 0 && (!opened || !closed)
}

// endsLiteralWord reports whether an unquoted c separates shell words.
func endsLiteralWord(c byte) bool {
	return strings.IndexByte(" \t\r\n;|&()<>", c) >= 0
}
