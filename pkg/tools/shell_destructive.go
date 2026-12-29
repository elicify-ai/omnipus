// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// shell_destructive.go decides what happens to a shell command under
// Auto-approve before it runs: it is refused, it shows one card, or it runs.
//
// A card appears only when a part of the command visibly destroys something:
// a git form that throws work away (gitThrowsAway) or a deletion outside the
// workspace and the connected folders (deleteTargets). Everything Omnipus
// already knows it will refuse is refused first, so no card is shown for it.
//
// The check reads text. It does not see a deletion inside a script, behind a
// variable or in a program of its own.

package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// destructiveKind is the adr092_kind of the card for a command that visibly
// destroys something. The answer counts for this one call.
const destructiveKind = "destructive"

// maxTargetsOnCard is how many delete targets a card names one by one.
const maxTargetsOnCard = 10

// newFileOutsideRefusal answers a command that would create a file or folder
// outside while the kernel sandbox is active on Linux: the sandbox can only
// open what already exists.
const newFileOutsideRefusal = "New files can't be created in this folder. Connect the folder to the workspace first; then it works."

// shellWord is one word of a command as the program receives it.
type shellWord struct {
	text string
	// glob is true when the shell would expand the word as a file name pattern.
	glob bool
}

// commandPart is one part of a command: the program it runs and its arguments,
// without wrappers (sudo, env, timeout …), assignments and redirections.
type commandPart struct {
	source  string
	program string
	args    []shellWord
}

// commandParts splits command as the operator rules do and reads each part.
// A part that cannot be read is left out: it does not ask.
func commandParts(command string) []commandPart {
	var parts []commandPart
	for _, segment := range splitShellSegments(command) {
		if part, ok := readCommandPart(segment); ok {
			parts = append(parts, part)
		}
	}
	return parts
}

func readCommandPart(segment string) (commandPart, bool) {
	if _, ok := tokenizeShellWords(segment); !ok {
		return commandPart{}, false
	}
	c := newPathUseClassifier(segment)
	if c.lineContinuation {
		return commandPart{}, false
	}
	words := c.segmentCommandWords(0, len(segment))
	programs, _ := c.commandWordRoles(0, len(segment))
	program := -1
	for i, w := range words {
		if programs[w[0]] {
			program = i
		}
	}
	if program < 0 {
		return commandPart{}, false
	}
	part := commandPart{source: strings.TrimSpace(segment)}
	for i := program; i < len(words); i++ {
		start, end := words[i][0], words[i][1]
		word, ok := readShellWord(segment[start:end])
		if !ok {
			return commandPart{}, false
		}
		if i == program {
			part.program = programName(word.text)
			continue
		}
		for j := start; j < end; j++ {
			if !c.mask[j] && strings.IndexByte("*?[", segment[j]) >= 0 {
				word.glob = true
			}
		}
		part.args = append(part.args, word)
	}
	return part, true
}

// readShellWord returns the value of one word. On Windows a backslash separates
// folders and escapes nothing.
func readShellWord(raw string) (shellWord, bool) {
	if runtime.GOOS == "windows" {
		text := strings.NewReplacer(`"`, "", "'", "").Replace(raw)
		return shellWord{text: text, glob: strings.ContainsAny(text, "*?")}, true
	}
	value, ok := tokenizeShellWords(raw)
	if !ok || len(value) != 1 {
		return shellWord{}, false
	}
	return shellWord{text: value[0]}, true
}

// programName is the bare, lower-case name of the program a word names.
func programName(word string) string {
	if runtime.GOOS == "windows" {
		word = strings.ReplaceAll(word, `\`, "/")
	}
	name := lowerASCII(word[strings.LastIndexByte(word, '/')+1:])
	if runtime.GOOS == "windows" {
		name = strings.TrimSuffix(name, ".exe")
	}
	return name
}

// --- git --------------------------------------------------------------------

// gitOptionsWithValue are git's own options, before the subcommand, whose
// value is the next word.
var gitOptionsWithValue = setOf("-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env", "--attr-source")

// flagSet is what one git subcommand was given: long flags without their
// value, single letters, and the other words.
type flagSet struct {
	long    map[string]bool
	short   map[byte]bool
	targets []string
}

func (f flagSet) has(names ...string) bool {
	for _, name := range names {
		if f.long[name] || (len(name) == 2 && f.short[name[1]]) {
			return true
		}
	}
	return false
}

// wholeTree reports whether a target stands for the whole project.
func (f flagSet) wholeTree() bool {
	return slices.Contains(f.targets, ".") || slices.Contains(f.targets, ":/")
}

// readFlags sorts args. valueLetters are the short options that take a value,
// attached or as the next word.
func readFlags(args []shellWord, valueLetters string) flagSet {
	f := flagSet{long: map[string]bool{}, short: map[byte]bool{}}
	for i := 0; i < len(args); i++ {
		word := args[i].text
		switch {
		case word == "--":
			for _, rest := range args[i+1:] {
				f.targets = append(f.targets, rest.text)
			}
			return f
		case strings.HasPrefix(word, "--"):
			name, _, _ := strings.Cut(word, "=")
			f.long[name] = true
		case len(word) > 1 && word[0] == '-':
			for j := 1; j < len(word); j++ {
				f.short[word[j]] = true
				if strings.IndexByte(valueLetters, word[j]) >= 0 {
					if j == len(word)-1 {
						i++ // the value is the next word
					}
					break
				}
			}
		default:
			f.targets = append(f.targets, word)
		}
	}
	return f
}

// gitThrowsAway reports whether a git command throws work away: it discards
// changes or files that are not committed, or removes or overwrites a branch
// or a stash.
func gitThrowsAway(args []shellWord) bool {
	for len(args) > 0 && strings.HasPrefix(args[0].text, "-") {
		skip := 1
		if gitOptionsWithValue[args[0].text] {
			skip = 2
		}
		args = args[min(skip, len(args)):]
	}
	if len(args) == 0 {
		return false
	}
	subcommand, args := args[0].text, args[1:]
	switch subcommand {
	case "reset":
		return readFlags(args, "").has("--hard")
	case "clean":
		f := readFlags(args, "e")
		return f.has("-f", "--force") && !f.has("-n", "--dry-run")
	case "restore":
		f := readFlags(args, "s")
		stagedOnly := f.has("-S", "--staged") && !f.has("-W", "--worktree")
		return f.wholeTree() && !stagedOnly
	case "checkout":
		f := readFlags(args, "bB")
		return f.wholeTree() || f.has("-f", "--force")
	case "switch":
		return readFlags(args, "cC").has("-f", "--force", "--discard-changes")
	case "push":
		f := readFlags(args, "o")
		return f.has("-f", "--force", "--force-with-lease", "-d", "--delete") ||
			slices.ContainsFunc(f.targets, func(target string) bool {
				return strings.HasPrefix(target, "+") || strings.HasPrefix(target, ":")
			})
	case "branch":
		f := readFlags(args, "u")
		return f.has("-D") || (f.has("-d", "--delete") && f.has("-f", "--force"))
	case "stash":
		return len(args) > 0 && (args[0].text == "drop" || args[0].text == "clear")
	}
	return false
}

// --- deletions --------------------------------------------------------------

// deleteTarget is one file or folder a delete command names.
type deleteTarget struct {
	program string
	// written is the target as the command names it, made absolute. place is
	// the same with links on the way resolved, but not a link in the last
	// position: deleting a link removes the link. referent has every link
	// resolved.
	written, place, referent string
	// full is true when the command names the target by its full path.
	full bool
	glob bool
	// removes is false for a program that only overwrites (shred without -u).
	removes bool
}

// deleteOperands returns the words of part that name what it deletes, and
// whether they are removed or only overwritten. A part that deletes nothing
// returns nil.
func deleteOperands(part commandPart) (operands []shellWord, removes bool) {
	windows := runtime.GOOS == "windows"
	switch part.program {
	case "rm", "rmdir", "unlink", "shred":
	case "del", "erase", "rd", "remove-item":
		if !windows {
			return nil, false
		}
	case "find":
		return findDeleteOperands(part.args), true
	default:
		return nil, false
	}
	removes = part.program != "shred"
	options := true
	for _, arg := range part.args {
		switch {
		case options && arg.text == "--":
			options = false
		case options && len(arg.text) > 1 && arg.text[0] == '-':
			if part.program == "shred" && (strings.HasPrefix(arg.text, "--remove") || (arg.text[1] != '-' && strings.Contains(arg.text, "u"))) {
				removes = true
			}
		case windows && len(arg.text) <= 3 && strings.HasPrefix(arg.text, "/"):
			// A switch of del and rd: /s, /q, /f.
		default:
			operands = append(operands, arg)
		}
	}
	return operands, removes
}

// findDeleteOperands returns the start folders of a find command that has
// -delete.
func findDeleteOperands(args []shellWord) []shellWord {
	if !slices.ContainsFunc(args, func(w shellWord) bool { return w.text == "-delete" }) {
		return nil
	}
	i := 0
	for i < len(args) && (args[i].text == "-H" || args[i].text == "-L" || args[i].text == "-P" || strings.HasPrefix(args[i].text, "-O")) {
		i++
	}
	var starts []shellWord
	for ; i < len(args) && !strings.HasPrefix(args[i].text, "-") && args[i].text != "!"; i++ {
		starts = append(starts, args[i])
	}
	if len(starts) == 0 {
		return []shellWord{{text: "."}}
	}
	return starts
}

// deleteTargets lists what the readable parts of a command delete. A relative
// name counts from cwd or from the folder a plain `cd` in front of it names;
// after a `cd` that cannot be followed, relative names are left out.
func deleteTargets(parts []commandPart, cwd string) []deleteTarget {
	var targets []deleteTarget
	dir := cwd
	for _, part := range parts {
		if part.program == "cd" {
			dir = folderAfterCD(dir, part.args)
			continue
		}
		operands, removes := deleteOperands(part)
		for _, operand := range operands {
			written, full := operand.text, filepath.IsAbs(operand.text)
			switch {
			case full:
			case written == "~" || strings.HasPrefix(written, "~/"):
				home, err := os.UserHomeDir()
				if err != nil {
					continue
				}
				written, full = filepath.Join(home, written[1:]), true
			case dir == "":
				continue
			default:
				written = filepath.Join(dir, written)
			}
			written = filepath.Clean(written)
			targets = append(targets, deleteTarget{
				program: part.program, written: written, place: resolvedPlace(written), referent: resolvePreflightPath(written),
				full: full, glob: operand.glob, removes: removes,
			})
		}
	}
	return targets
}

func folderAfterCD(dir string, args []shellWord) string {
	if len(args) != 1 || args[0].glob || args[0].text == "" || strings.IndexByte("-~", args[0].text[0]) >= 0 {
		return ""
	}
	if filepath.IsAbs(args[0].text) {
		return filepath.Clean(args[0].text)
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, args[0].text)
}

// resolvedPlace resolves the links on the way to path, but not path itself.
func resolvedPlace(path string) string {
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolvePreflightPath(parent), filepath.Base(path))
}

// --- the decision -----------------------------------------------------------

// autoPlan is what a command gets when it may go on: its file access for this
// one call and, if it visibly destroys something, the text of its card.
type autoPlan struct {
	pathGrants []fspolicy.PathGrant
	question   string
}

// folderRulesUnreadable begins the card of a deletion when the folder rules of
// this turn cannot be resolved, so nobody can tell where it lies.
const folderRulesUnreadable = "Omnipus can't read its folder rules right now."

// planAutoCommand decides one command under Auto-approve. It returns a refusal
// for everything that is known to be refused, and asks nothing itself.
func (t *ExecTool) planAutoCommand(ctx context.Context, command string) (autoPlan, *ToolResult) {
	sessionID, agentID := ToolTranscriptSessionID(ctx), ToolAgentID(ctx)
	existing := t.approvalGrants.PathGrantsFor(sessionID, agentID)
	readConfined := ReadConfined(ctx)
	policy, policyErr := ResolveTurnFSPolicy(ctx, t.workingDir, t.restrictToWorkspace, existing)

	// A command that cannot be read gets no extra folder.
	grants := existing
	cwd := t.shellRunCWD(ctx)
	parts := commandParts(command)
	targets := deleteTargets(parts, cwd)
	ops, readable := ClassifyPathOperations(command)
	locked := sandbox.TurnPolicyBaseInstalled()
	// Without the folder rules no command starts under the kernel sandbox, and
	// a path outside cannot be judged. A plain read is left to the text guard.
	if policyErr != nil && (locked || (readable && len(ops) > 0 && !onlyReads(command))) {
		return autoPlan{}, ErrorResult(fmt.Sprintf("resolve turn filesystem policy: %v", policyErr))
	}
	if policyErr == nil && readable && len(ops) > 0 {
		var refused *ToolResult
		if grants, refused = oneCallGrants(policy, ops, readConfined); refused != nil {
			return autoPlan{}, refused
		}
	}

	var found deletions
	if policyErr == nil {
		found = sortDeletions(policy, targets, locked, readConfined)
	}

	// The checks that run again right before the start, with the same folder
	// and the same access.
	if msg, protected := t.guardCommandClassified(ctx, command, cwd, grants); msg != "" {
		switch {
		case protected:
			return autoPlan{}, ProtectedInternalFileResult(t.Name(), msg)
		case len(found.outside) > 0 && strings.HasPrefix(msg, outsideWorkDirMarker):
			return autoPlan{}, deleteOutsideRefusal(found.outside[0], locked)
		default:
			return autoPlan{}, ErrorResult(msg)
		}
	}
	opened := lockOpensForWriting(policy)
	for _, d := range found.outside {
		if (locked && d.program == "rm" && !opened(d.place)) || (d.glob && t.restrictToWorkspace) {
			return autoPlan{}, deleteOutsideRefusal(d, locked)
		}
	}
	if locked {
		for _, d := range targets {
			if besideDataFolder(d, policy) {
				return autoPlan{}, dataFolderRefusal(d)
			}
		}
		if namesNewFileOutside(policy, command, readConfined, opened) {
			return autoPlan{}, ErrorResult(newFileOutsideRefusal)
		}
	}
	if policyErr != nil && len(targets) > 0 {
		return autoPlan{pathGrants: grants, question: folderRulesUnreadable + "\n" + destructiveNote(parts, targets, "")}, nil
	}
	return autoPlan{pathGrants: grants, question: destructiveNote(parts, found.ask, " outside the workspace")}, nil
}

// onlyReads reports whether every part of command is a plain call of a program
// that has no option to write a file or to run another program.
func onlyReads(command string) bool {
	return !slices.ContainsFunc(splitShellSegments(command), func(segment string) bool {
		part, ok := readCommandPart(segment)
		if !ok || !shellRuleSimpleSegment(segment) {
			return true
		}
		switch part.program {
		case "rg":
			return rgRunsCommands(segment)
		case "echo", "pwd", "which", "true", "false", ":", "test", "[", "exit":
			return false
		case "git":
			return len(part.args) == 0 || !slices.Contains([]string{"status", "log", "diff", "show"}, part.args[0].text)
		}
		return !readOnlyShellCommands[part.program]
	})
}

// deletions are the delete targets of one command, sorted.
type deletions struct {
	// outside are the targets that lie outside by the path as written.
	outside []deleteTarget
	// ask are the targets that need the person's yes, if nothing refuses them.
	ask []deleteTarget
}

// sortDeletions compares each target with what this turn may write. A target
// that is a protected file is left to the refusals for those files.
func sortDeletions(policy fspolicy.FSPolicy, targets []deleteTarget, locked, readConfined bool) deletions {
	inside := func(path string) bool {
		return EvaluateFSPreflight(policy, path, fspolicy.PathGrantAccessWrite, readConfined).Contained
	}
	var found deletions
	for _, d := range targets {
		if locked && d.program == "rm" && !d.glob {
			if _, err := os.Lstat(d.place); errors.Is(err, os.ErrNotExist) {
				continue // nothing to delete
			}
		}
		if verdict := EvaluateFSPreflight(policy, d.referent, fspolicy.PathGrantAccessWrite, readConfined); verdict.Contained || verdict.Refused {
			continue
		}
		// Deleting a link inside that leads outside removes only the link.
		// A path through such a link, and shred, reach what lies outside.
		reachesOutside := !inside(d.place) || d.program == "shred"
		switch {
		case !d.full:
			// The sandbox decides about a relative name; without it a
			// deletion that really reaches outside asks.
			if !locked && reachesOutside {
				found.ask = append(found.ask, d)
			}
		case inside(d.place) || inside(d.written):
			if d.program == "rm" || (!locked && reachesOutside) {
				found.ask = append(found.ask, d)
			}
		default:
			found.outside = append(found.outside, d)
			if !locked || d.program == "rm" {
				found.ask = append(found.ask, d)
			}
		}
	}
	return found
}

// oneCallGrants returns the running allowances in policy plus one exact
// allowance, for this call only, for every path outside that the command names
// and may not reach yet. Nothing is stored. Protected files and the folders of
// the preview programs are refused.
func oneCallGrants(policy fspolicy.FSPolicy, ops []PathOperation, readConfined bool) ([]fspolicy.PathGrant, *ToolResult) {
	for _, op := range ops {
		resolved := resolvePreflightPath(op.Path)
		verdict := EvaluateFSPreflight(policy, resolved, op.Access, readConfined)
		if verdict.Refused {
			return nil, ErrorResult(fmt.Sprintf(
				"Command blocked by safety guard (secret set, ADR-092 FR-037): %s — %s", resolved, verdict.PolicyRule))
		}
		if verdict.Contained {
			continue
		}
		// Office preview spec §3.2: a preview program folder is never opened
		// for writing.
		if op.Access&fspolicy.PathGrantAccessWrite != 0 {
			folders := component.ProtectedFolders(config.OmnipusHomeDir())
			if hit := component.FirstProtectedOverlap(folders, resolved); hit != nil {
				return nil, ErrorResult(fmt.Sprintf(
					"Command blocked by safety guard (preview program folder): %s — agents can never get write access to the %s program folder %s.",
					resolved, hit.Name, hit.Path))
			}
		}
		policy.PathGrants = append(slices.Clip(policy.PathGrants), fspolicy.PathGrant{Path: resolved, Access: op.Access})
	}
	return policy.PathGrants, nil
}

// deleteOutsideRefusal says first how deleting works, then what was refused.
// rm is named only without the kernel sandbox, where it works in any folder.
func deleteOutsideRefusal(d deleteTarget, locked bool) *ToolResult {
	text := "Connect the folder to the workspace first (request_mount); then this command works there."
	if !locked {
		text += " Or delete it with rm and its full path (rm -r for a folder, no wildcard); that asks for approval."
	}
	return ErrorResult(text + fmt.Sprintf(
		" Command blocked by safety guard: %q is outside the workspace and its connected folders. Nothing was run.", d.written))
}

// besideDataFolder reports whether a target lies directly in a connected
// folder that contains Omnipus's data folder, or directly in a folder on the
// way to it. The kernel sandbox opens such a folder entry by entry, so nothing
// can be removed from it. A target that does not exist is left alone:
// `rm -f` on it does nothing.
func besideDataFolder(d deleteTarget, policy fspolicy.FSPolicy) bool {
	if !d.removes {
		return false
	}
	home := resolvePreflightPath(config.OmnipusHomeDir())
	places := []string{d.place}
	if d.glob {
		matches, err := filepath.Glob(d.written)
		if err != nil {
			return false
		}
		places = places[:0]
		for _, match := range matches {
			places = append(places, resolvedPlace(match))
		}
	}
	return slices.ContainsFunc(places, func(place string) bool {
		if _, err := os.Lstat(place); err != nil {
			return false
		}
		parent := filepath.Dir(place)
		if parent == place || !isWithinWorkspace(home, parent) || isWithinWorkspace(parent, home) {
			return false
		}
		return slices.ContainsFunc(policy.AllowedRoots, func(root string) bool {
			return fspolicy.CoversForGrant(filepath.Clean(root), parent)
		})
	})
}

func dataFolderRefusal(d deleteTarget) *ToolResult {
	return ErrorResult(fmt.Sprintf(
		"%q can't be deleted here: it lies in a connected folder that also contains Omnipus's data folder, and that data is protected. "+
			"Connect a folder below it to the workspace; then deleting works there. Nothing was run.", d.written))
}

// namesNewFileOutside reports whether command would create a file or folder
// outside that does not exist before it starts, in a place the kernel sandbox
// does not open for writing. Only Linux needs this: its sandbox can open only
// what already exists. Omnipus's data folder has rules of its own and is left
// to them.
func namesNewFileOutside(policy fspolicy.FSPolicy, command string, readConfined bool, opened func(string) bool) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	home := resolvePreflightPath(config.OmnipusHomeDir())
	for _, op := range creatingPathOperations(command) {
		path := resolvePreflightPath(op.Path)
		if safePaths[filepath.Clean(op.Path)] || isWithinWorkspace(path, home) ||
			EvaluateFSPreflight(policy, path, op.Access, readConfined).Contained {
			continue
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		if !opened(path) {
			return true
		}
	}
	return false
}

// lockOpensForWriting returns a check whether the kernel sandbox opens the place of a
// path for writing in this turn. The rules are derived once, at the first
// question. If that fails, every place counts as open: the start of the
// command derives the same rules and refuses with the error.
func lockOpensForWriting(policy fspolicy.FSPolicy) func(path string) bool {
	derive := sync.OnceValues(func() (*sandbox.SandboxPolicy, error) { return sandbox.KernelPolicyForTurn(policy) })
	return func(path string) bool {
		kernel, err := derive()
		return err != nil || kernel == nil || opensForWriting(kernel.FilesystemRules, path)
	}
}

// opensForWriting reports whether an existing folder above path is open for
// writing. A rule for a path that does not exist opens nothing.
func opensForWriting(rules []sandbox.PathRule, path string) bool {
	return slices.ContainsFunc(rules, func(rule sandbox.PathRule) bool {
		root := filepath.Clean(rule.Path)
		if rule.Access&sandbox.AccessWrite == 0 || root == path || !fspolicy.CoversForGrant(root, path) {
			return false
		}
		_, err := os.Stat(root)
		return err == nil
	})
}

// --- the card ---------------------------------------------------------------

// destructiveNote is the card's text, "" when nothing visibly destroys
// something. where says where the targets lie, "" when that is unknown.
func destructiveNote(parts []commandPart, targets []deleteTarget, where string) string {
	var sentences []string
	for _, part := range parts {
		if part.program == "git" && gitThrowsAway(part.args) {
			sentences = append(sentences, "This git command can throw work away for good: "+part.source)
		}
	}
	if len(targets) > 0 {
		sentences = append(sentences, deleteNote(targets, where))
	}
	return strings.Join(sentences, "\n")
}

func deleteNote(targets []deleteTarget, where string) string {
	if len(targets) <= maxTargetsOnCard {
		lines := make([]string, 1, 1+len(targets))
		lines[0] = "This deletes" + where + ", for good:"
		for _, d := range targets {
			lines = append(lines, d.written+targetDetail(d))
		}
		return strings.Join(lines, "\n")
	}
	folder := filepath.Dir(targets[0].written)
	folders := false
	for _, d := range targets {
		for !isWithinWorkspace(filepath.Dir(d.written), folder) && filepath.Dir(folder) != folder {
			folder = filepath.Dir(folder)
		}
		folders = folders || isFolder(d)
	}
	note := fmt.Sprintf("This deletes %d files or folders%s, for good. All of them are in %s", len(targets), where, folder)
	if folders {
		note += "\nA folder among them is deleted with everything in it."
	}
	return note
}

// targetDetail says what the name of a target alone does not show.
func targetDetail(d deleteTarget) string {
	info, err := os.Lstat(d.place)
	switch {
	case err != nil:
		return ""
	case info.Mode()&os.ModeSymlink != 0:
		return " (only the link, not what it leads to)"
	case isFolder(d):
		return " (with everything in it)"
	}
	return ""
}

func isFolder(d deleteTarget) bool {
	info, err := os.Lstat(d.place)
	return err == nil && info.IsDir() && d.program != "rmdir"
}

// askDestructive shows the one card of a command and records the question and
// the answer. The answer counts for this call; nothing is stored. ruleAsks
// tells that an operator rule wants approval for the command as well.
func (t *ExecTool) askDestructive(ctx context.Context, command, note string, ruleAsks bool) *ToolResult {
	sessionID, agentID := ToolTranscriptSessionID(ctx), ToolAgentID(ctx)
	if ruleAsks {
		note += "\nAn operator rule also asks for approval of this command."
	}
	t.emitPreflightEscalation(ctx, sessionID, agentID, command, audit.ShellPreflightFilesystem,
		"the command visibly destroys something", note)
	approved, reason := false, "no_approver_configured"
	switch {
	case ToolAutoDenyAsk(ctx):
		reason = unattendedShellDenyReason(ctx)
	case t.approvalRequester != nil:
		approved, reason, _ = t.approvalRequester.RequestShellApproval(ctx, sessionID, agentID, t.Name(), ToolCallID(ctx), ToolTurnID(ctx),
			map[string]any{"command": command, "adr092_kind": destructiveKind, "note": note})
	}
	t.emitApprovalDecision(ctx, sessionID, agentID, command, destructiveKind, approved, reason, false)
	if approved {
		return nil
	}
	return shellDenialResult(ctx, reason, fmt.Sprintf(
		"Command blocked: it destroys something and was not approved (%s). Nothing was run.", reason))
}
