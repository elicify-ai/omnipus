package sandbox

import (
	"regexp"
	"strings"
)

// gitPathAssignment finds a literal GIT_DIR, GIT_WORK_TREE or GIT_COMMON_DIR
// assignment in a shell script ("GIT_DIR=x git …", "export GIT_DIR=x",
// "env GIT_DIR=x git …"), with its value word.
var gitPathAssignment = regexp.MustCompile(`(?:^|[\s;&|(])(?:export[ \t]+)?(GIT_DIR|GIT_WORK_TREE|GIT_COMMON_DIR)=(` + pathWord + `)?`)

// gitPathOption finds the operand of -C, --git-dir or --work-tree in a
// script, with "=" or blanks between.
var gitPathOption = regexp.MustCompile(`(?:^|[\s;&|(])(-C|--git-dir|--work-tree)(?:=|[ \t]*)(` + pathWord + `)`)

// scriptPathValue is one literal git path value of a script: the option or
// variable that carries it, and its raw word.
type scriptPathValue struct{ kind, word string }

// scriptPathValues lists the -C, --git-dir and --work-tree operands of script
// in script order, then its GIT_DIR, GIT_WORK_TREE and GIT_COMMON_DIR
// assignments.
func scriptPathValues(script string) []scriptPathValue {
	options := gitPathOption.FindAllStringSubmatch(script, -1)
	assignments := gitPathAssignment.FindAllStringSubmatch(script, -1)
	out := make([]scriptPathValue, 0, len(options)+len(assignments))
	for _, m := range options {
		out = append(out, scriptPathValue{m[1], m[2]})
	}
	for _, m := range assignments {
		out = append(out, scriptPathValue{m[1], m[2]})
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
		resolved, ok := resolveGitPathValue(value, cur)
		if !ok && cur != base {
			resolved, ok = resolveGitPathValue(value, base)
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
