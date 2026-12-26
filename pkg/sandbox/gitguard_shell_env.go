package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// gitPathAssignment finds a literal GIT_DIR, GIT_WORK_TREE or GIT_COMMON_DIR
// assignment in a shell script ("GIT_DIR=x git …", "export GIT_DIR=x",
// "env GIT_DIR=x git …"), with its value word.
var gitPathAssignment = regexp.MustCompile(`(?:^|[\s;&|(])(?:export[ \t]+)?(GIT_DIR|GIT_WORK_TREE|GIT_COMMON_DIR)=(` + pathWord + `)?`)

// gitPathOption finds the operand of -C, --git-dir or --work-tree, with "="
// or blanks between, in the run of options of one git command.
var gitPathOption = regexp.MustCompile(`(?:^|[\s;&|(])(-C|--git-dir|--work-tree)(?:=|[ \t]*)(` + pathWord + `)`)

// gitCommandWord finds an unquoted "git" command word followed by a blank.
var gitCommandWord = regexp.MustCompile(`(?:^|[\s;&|(])git[ \t]`)

// gitOptionsBeforeVerb matches, from right after "git", the options git
// reads before its verb: value-taking options with a separate value, and any
// other word that starts with "-" (glued values such as -Cdir or
// --git-dir=dir included).
var gitOptionsBeforeVerb = regexp.MustCompile(`^(?:[ \t]*(?:(?:-C|-c|--git-dir|--work-tree|--namespace|--exec-path|--config-env)[ \t]+` + gitShellWord + `|-` + gitShellWord + `))*`)

// scriptLinkCommand finds an unquoted "ln" command word.
var scriptLinkCommand = regexp.MustCompile(`(?:^|[\s;&|(])ln(?:[ \t]|$)`)

// nearestExistingFolder returns p when it exists, or else the nearest
// folder above it that exists; "" when none does.
func nearestExistingFolder(p string) string {
	for d := p; ; {
		if _, err := os.Lstat(d); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			return ""
		}
		d = up
	}
}

// scriptPathValue is one literal git path value of a script: the option or
// variable that carries it, and its raw word.
type scriptPathValue struct{ kind, word string }

// scriptPathValues lists the git path values of script: the -C, --git-dir and
// --work-tree operands that a git command reads before its verb, in script
// order, then the GIT_DIR, GIT_WORK_TREE and GIT_COMMON_DIR assignments. Both
// are read only outside quoted text, so a commit message, another program's
// options (grep -C 3, make -C dir) and git options after the verb
// (commit -C HEAD) are not path values.
func scriptPathValues(script string) []scriptPathValue {
	masked := maskQuotedText(script)
	var out []scriptPathValue
	for _, loc := range gitCommandWord.FindAllStringIndex(masked, -1) {
		from := loc[1] - 1 // the blank after "git"
		run := gitOptionsBeforeVerb.FindStringIndex(script[from:])
		if run == nil || run[1] == 0 {
			continue
		}
		maskedRun := masked[from : from+run[1]]
		for _, m := range gitPathOption.FindAllStringSubmatchIndex(maskedRun, -1) {
			out = append(out, scriptPathValue{maskedRun[m[2]:m[3]], script[from+m[4] : from+m[5]]})
		}
	}
	for _, m := range gitPathAssignment.FindAllStringSubmatchIndex(masked, -1) {
		word := ""
		if m[4] >= 0 {
			word = script[m[4]:m[5]]
		}
		out = append(out, scriptPathValue{masked[m[2]:m[3]], word})
	}
	return out
}

// scriptGitPathVerdict judges the literal git path values a shell script
// passes by the one path rule (resolveGitPathValue), against cwd (#1979): the
// operands of -C, --git-dir and --work-tree, and GIT_DIR, GIT_WORK_TREE and
// GIT_COMMON_DIR assignments. A value counts from the folder the previous -C
// reached, or else from cwd. A -C, --work-tree or GIT_WORK_TREE value leading
// into a protected .git, or a --git-dir, GIT_DIR or GIT_COMMON_DIR value
// naming or sharing one, is repoEvidence. A value that cannot be resolved,
// also one holding a quote, an expansion or a backslash the guard does not
// evaluate, is repoUnknown. Otherwise, and without any such value,
// repoOther. Like every check in this file it reads the script text, not a
// shell (LIM-02).
func (g *GitGuard) scriptGitPathVerdict(script, cwd string) repoVerdict {
	values := scriptPathValues(script)
	if len(values) == 0 {
		return repoOther
	}
	base := resolvePathBestEffort(cwd, "")
	cur := base
	makesLink := scriptLinkCommand.MatchString(maskQuotedText(script))
	result := repoOther
	for _, pv := range values {
		value := unquoteShellWord(pv.word)
		if value == "" {
			continue
		}
		if strings.ContainsAny(value, "$`\\\"'") || base == "" {
			result = repoUnknown
			continue
		}
		resolved, exists, ok := resolveGitPathValueMissingOK(value, cur)
		if (!ok || !exists) && cur != base {
			if r2, e2, ok2 := resolveGitPathValueMissingOK(value, base); ok2 && (e2 || !ok) {
				resolved, exists, ok = r2, e2, ok2
			}
		}
		if !ok {
			result = repoUnknown
			continue
		}
		if pv.kind == "-C" {
			cur = resolved
		}
		if p, _ := g.matchesProtectedGit(resolved); p {
			return repoEvidence
		}
		// A target that does not exist yet is judged by where it would land:
		// git asks its question from the nearest folder that exists, with
		// every link followed. A script that makes a link gets no such
		// reading, because the link can change where the value lands.
		if !exists {
			if makesLink {
				result = repoUnknown
				continue
			}
			switch v, _ := g.classifyWorkingDir(nearestExistingFolder(resolved)); v {
			case repoEvidence:
				return repoEvidence
			case repoUnknown:
				result = repoUnknown
			}
			continue
		}
		switch pv.kind {
		case "-C", "--work-tree", "GIT_WORK_TREE":
			continue
		}
		switch v, _ := g.classifyGitEntry(resolved, true); v {
		case repoEvidence:
			return repoEvidence
		case repoUnknown:
			result = repoUnknown
		}
	}
	return result
}

// unquoteShellWord removes one pair of quotes that encloses the whole word.
// A word quoted only in part keeps its quotes, so the caller sees it as a
// value it does not evaluate.
func unquoteShellWord(w string) string {
	if len(w) >= 2 {
		if (w[0] == '\'' && w[len(w)-1] == '\'') || (w[0] == '"' && w[len(w)-1] == '"') {
			inner := w[1 : len(w)-1]
			if !strings.ContainsRune(inner, rune(w[0])) {
				return inner
			}
		}
	}
	return w
}

// shellGitEnvRefusal refuses a script that runs a mutating git command while
// a git path value it passes reaches a protected repository, or cannot be
// resolved. It reports false when the script runs none of the listed
// mutating git commands.
func shellGitEnvRefusal(verdict repoVerdict, lower string) (ExecDecision, bool) {
	if verdict != repoEvidence && verdict != repoUnknown {
		return ExecDecision{}, false
	}
	for _, pat := range gitMutatingScriptPatterns() {
		if !strings.Contains(lower, pat) {
			continue
		}
		if verdict == repoUnknown {
			verb := "commit"
			if f := strings.Fields(pat); len(f) > 1 && f[0] == "git" {
				verb = f[1]
			}
			return ExecDecision{
				Allowed:    false,
				Verb:       verb,
				Reason:     undeterminedGitReason(verb) + " " + plainGitCommandHint,
				PolicyRule: undeterminedPolicyRulePrefix + "shell git path value (pattern '" + pat + "')",
			}, true
		}
		return ExecDecision{
			Allowed:    false,
			Reason:     "shell script runs a mutating git command in the protected evidence repo. " + plainGitCommandHint,
			PolicyRule: "git.sandbox.deny: shell git path value reaches protected repo (pattern '" + pat + "')",
		}, true
	}
	return ExecDecision{}, false
}
