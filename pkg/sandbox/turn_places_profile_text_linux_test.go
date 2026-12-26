//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// Two rows that judge the rendered macOS profile TEXT on Linux, where
// sandbox-exec cannot run:
//
//  1. The lists stand in the walked order. A policy that puts the same path
//     under several lists at once is rendered with the real renderer, and
//     every probe is judged twice: by a walk over the policy in the order
//     the profile writes its lists, and by reading that order out of the
//     rendered text itself. The two verdicts and the expected value must
//     agree on every probe, and the five lists of the final deny block must
//     appear in the text in the walked order. This is the proof that the
//     walk the pkg/tools rows use counts every ban list in the order the
//     profile writes them.
//
//  2. The own-place link rows' logic, measured on the profile text: no entry
//     of the derived policy names where a link in an own place leads,
//     writing to the target stays refused, reading stays governed by the
//     open model (the direct path and the path through the link resolve to
//     the same place and are judged identically), and the control without
//     the links keeps the own cache writable.
//
// Both rows run in this package because the renderer is unexported here.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// turnTextUnder reports whether path is root itself or lies below it.
func turnTextUnder(root, path string) bool {
	root, path = filepath.Clean(root), filepath.Clean(path)
	return root == path || strings.HasPrefix(path, root+string(filepath.Separator))
}

// turnTextRegexLiteral escapes a literal path for a regular expression, as
// the rendered profile carries it: bytes a regex would treat specially carry
// a backslash, plain characters stand as themselves. Built here from the
// path itself, so the expectation does not lean on the renderer.
func turnTextRegexLiteral(path string) string {
	var b strings.Builder
	b.Grow(len(path) * 2)
	for i := 0; i < len(path); i++ {
		c := path[i]
		isPlain := c >= 0x80 ||
			(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '/' || c == '_' || c == '-'
		if !isPlain {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

// turnTextDecodeRegexLiteral folds a rendered regex term back to the literal
// path it names: the anchor marker goes, every escape pair returns to its
// one character.
func turnTextDecodeRegexLiteral(expr string) string {
	expr = strings.TrimPrefix(expr, "^")
	var b strings.Builder
	b.Grow(len(expr))
	for i := 0; i < len(expr); i++ {
		if expr[i] == '\\' && i+1 < len(expr) {
			i++
		}
		b.WriteByte(expr[i])
	}
	return b.String()
}

// turnTextProfileVerdict reads the rendered profile text and returns the
// verdict the text carries for probe: the last filter that governs the probe
// decides, and a blanket allow (the open model's file-read* line) decides
// only when no specific filter governs — the measured precedence rule of the
// renderer. Only the line shapes the renderer emits are understood.
func turnTextProfileVerdict(t *testing.T, text, probe string, write bool) string {
	verdict, _ := turnTextProfileVerdictLine(t, text, probe, write)
	return verdict
}

// turnTextProfileVerdictLine is turnTextProfileVerdict with the line that
// decided, so a failure message can name exactly which rendered filter
// produced the verdict.
func turnTextProfileVerdictLine(t *testing.T, text, probe string, write bool) (string, string) {
	t.Helper()
	blanket := false
	verdict := ""
	winner := ""
	for _, line := range strings.Split(text, "\n") {
		var verb string
		switch {
		case strings.HasPrefix(line, "(allow "):
			verb = "allow"
		case strings.HasPrefix(line, "(deny ") && line != "(deny default)":
			verb = "deny"
		default:
			continue
		}
		var op string
		switch {
		case strings.Contains(line, "file-read*"):
			op = "read"
		case strings.Contains(line, "file-write*"):
			op = "write"
		default:
			continue // process-exec, metadata, network lines carry no file access
		}
		if write != (op == "write") {
			continue
		}
		governs, blanketLine, ok := turnTextLineGoverns(t, line, probe)
		if !ok {
			continue
		}
		if blanketLine {
			blanket = blanket || verb == "allow"
			continue
		}
		if governs {
			verdict = verb
			winner = line
		}
	}
	if verdict != "" {
		return verdict, winner
	}
	if blanket {
		return "allow", ""
	}
	return "deny", "" // (deny default)
}

// turnTextLineGoverns reports whether one rendered filter line governs probe.
// blanketLine marks a blanket allow with no path term at all.
func turnTextLineGoverns(t *testing.T, line, probe string) (governs, blanket bool, _ bool) {
	t.Helper()
	top, nots := turnTextTerms(t, line)
	if len(top) == 0 && len(nots) == 0 {
		return false, true, true // blanket allow, no term
	}
	for _, term := range top {
		if !turnTextTermMatches(term, probe) {
			return false, false, true
		}
	}
	for _, term := range nots {
		if turnTextTermMatches(term, probe) {
			return false, false, true // an open place: the deny does not reach here
		}
	}
	return true, false, true
}

// turnTextTermMatches reports whether one subpath/literal/regex term matches
// probe.
func turnTextTermMatches(term turnTextTerm, probe string) bool {
	switch term.kind {
	case "subpath":
		return turnTextUnder(term.path, probe)
	case "literal":
		return filepath.Clean(term.path) == filepath.Clean(probe)
	case "regex":
		return strings.HasPrefix(filepath.Clean(probe), turnTextDecodeRegexLiteral(term.path))
	}
	return false
}

// turnTextTerm is one path term of a rendered filter.
type turnTextTerm struct {
	kind string // subpath, literal or regex
	path string
}

// turnTextTerms splits one rendered filter line into its top-level path
// terms and the path terms of its require-not exceptions.
func turnTextTerms(t *testing.T, line string) (top, nots []turnTextTerm) {
	t.Helper()
	rest := line
	if start := strings.Index(rest, "(require-all "); start >= 0 {
		inner := rest[start+len("(require-all "):]
		if end := strings.LastIndex(inner, ")"); end >= 0 {
			inner = inner[:end]
		}
		// Pull the require-not exceptions out first; whatever path terms
		// remain are the terms the deny itself carries.
		for {
			mark := strings.Index(inner, "(require-not (")
			if mark < 0 {
				break
			}
			tail := inner[mark+len("(require-not ("):]
			closeAt := strings.Index(tail, "))")
			require.NotEqual(t, -1, closeAt, "a require-not exception must close: %s", line)
			term := turnTextTermOf(t, tail[:closeAt])
			require.NotNil(t, term, "a require-not exception must carry a path term: %s", line)
			nots = append(nots, *term)
			inner = inner[:mark] + tail[closeAt+2:]
		}
		rest = inner
	}
	for {
		term := turnTextTermOf(t, rest)
		if term == nil {
			break
		}
		top = append(top, *term)
		// Advance past this term's closing quote so the scan cannot find it
		// again.
		needle := "subpath \""
		switch term.kind {
		case "regex":
			needle = "regex #\""
		case "literal":
			needle = "literal \""
		}
		consumed := rest[strings.Index(rest, needle)+len(needle):]
		at := strings.Index(consumed, "\"")
		if at < 0 {
			break
		}
		rest = consumed[at+1:]
	}
	return top, nots
}

// turnTextTermOf reads the first subpath/literal/regex path term of s, or
// nil when none is left. The needles carry no opening paren so the inner
// content of a require-not exception parses the same way as a full line.
func turnTextTermOf(t *testing.T, s string) *turnTextTerm {
	t.Helper()
	for _, kind := range []string{"subpath \"", "literal \""} {
		start := strings.Index(s, kind)
		if start < 0 {
			continue
		}
		rest := s[start+len(kind):]
		end := strings.Index(rest, "\"")
		require.NotEqual(t, -1, end, "a %sterm must close: %s", kind, s)
		return &turnTextTerm{kind: strings.TrimSuffix(kind, " \""), path: rest[:end]}
	}
	mark := strings.Index(s, "regex #\"")
	if mark >= 0 {
		rest := s[mark+len("regex #\""):]
		end := strings.Index(rest, "\"")
		require.NotEqual(t, -1, end, "a regex term must close: %s", s)
		return &turnTextTerm{kind: "regex", path: rest[:end]}
	}
	return nil
}

// turnTextStructVerdict walks the policy in the order the profile writes its
// lists and returns the verdict of the last entry that matches path: the
// filesystem rules first, then the final deny block — denied paths,
// write-denied paths, the closed folders (whose deny carries their open
// places as exceptions), denied nodes, and the denied prefixes last. This is
// the same walk the pkg/tools rows use; it is restated here because this
// package cannot import that one.
func turnTextStructVerdict(policy *SandboxPolicy, path string, write bool) string {
	verdict := "deny" // (deny default)
	for _, rule := range policy.FilesystemRules {
		if !turnTextUnder(rule.Path, path) {
			continue
		}
		if write && rule.Access&AccessWrite != 0 {
			verdict = "allow"
		}
		if !write && rule.Access&(AccessRead|AccessExecute) != 0 {
			verdict = "allow"
		}
	}
	for _, denied := range policy.DeniedPaths {
		if turnTextUnder(denied, path) {
			verdict = "deny"
		}
	}
	for _, denied := range policy.WriteDeniedPaths {
		if write && turnTextUnder(denied, path) {
			verdict = "deny"
		}
	}
	for _, folder := range policy.ClosedFolders {
		root := filepath.Join(folder.DataFolder, filepath.FromSlash(folder.Path))
		if !turnTextUnder(root, path) {
			continue
		}
		open := folder.Writable
		if !write {
			open = folder.Readable
		}
		closed := true
		for _, rel := range open {
			if turnTextUnder(filepath.Join(root, filepath.FromSlash(rel)), path) {
				closed = false
				break
			}
		}
		if closed {
			verdict = "deny"
		}
	}
	for _, node := range policy.DeniedNodes {
		if filepath.Clean(node) == filepath.Clean(path) && write {
			verdict = "deny"
		}
	}
	for _, prefix := range policy.DeniedPathPrefixes {
		if strings.HasPrefix(filepath.Clean(path), prefix) {
			verdict = "deny"
		}
	}
	return verdict
}

// turnTextNoEntryNames asserts that no entry of the policy names any of the
// targets, in either direction — the same check the pkg/tools link rows make
// on the struct.
func turnTextNoEntryNames(t *testing.T, policy *SandboxPolicy, targets ...string) {
	t.Helper()
	for _, rule := range policy.FilesystemRules {
		for _, target := range targets {
			require.False(t, turnTextUnder(rule.Path, target) || turnTextUnder(target, rule.Path),
				"a filesystem rule names the link's target: %s", rule.Path)
		}
	}
	for _, denied := range policy.DeniedPaths {
		for _, target := range targets {
			require.False(t, turnTextUnder(denied, target) || turnTextUnder(target, denied),
				"the denied-path list names the link's target: %s", denied)
		}
	}
	for _, denied := range policy.WriteDeniedPaths {
		for _, target := range targets {
			require.False(t, turnTextUnder(denied, target) || turnTextUnder(target, denied),
				"the write-denied list names the link's target: %s", denied)
		}
	}
	for _, node := range policy.DeniedNodes {
		for _, target := range targets {
			require.NotEqual(t, filepath.Clean(node), filepath.Clean(target),
				"the denied-node list names the link's target: %s", node)
		}
	}
	for _, folder := range policy.ClosedFolders {
		root := filepath.Join(folder.DataFolder, filepath.FromSlash(folder.Path))
		places := append(append([]string{}, folder.Readable...), folder.Writable...)
		for _, rel := range places {
			place := filepath.Join(root, filepath.FromSlash(rel))
			for _, target := range targets {
				require.False(t, turnTextUnder(place, target) || turnTextUnder(target, place),
					"a closed folder names the link's target as one of its open places: %s", place)
			}
		}
	}
}

// TestTurnPlacesProfileTextListsStandInTheWalkedOrder: every probe is judged
// three ways and the three must agree — the expected value, the walk over
// the policy in the order the profile writes its lists, and the rendered
// text itself. The final deny block's five lists must also appear in the
// text in the walked order.
func TestTurnPlacesProfileTextListsStandInTheWalkedOrder(t *testing.T) {
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	mk := func(rel string) string {
		p := filepath.Join(home, rel)
		require.NoError(t, os.MkdirAll(p, 0o750))
		return p
	}
	plainDir := mk("plain")
	deniedDir := mk("plain/denied")
	writeDeniedDir := mk("plain/wdenied")
	nodeDir := mk("plain/node")
	openParent := mk("rooms")
	openDir := mk("rooms/open")
	closedDir := mk("vault")
	prefixDir := mk("plain/pref")
	punctDir := mk("plain/pref.2+x")

	// The derivation's geometry: an open place of a closed folder always
	// carries its own filesystem rule, so its right does not depend on the
	// folder's deny having an exception.
	openRel, err := filepath.Rel(home, openParent)
	require.NoError(t, err)
	closedRel, err := filepath.Rel(home, closedDir)
	require.NoError(t, err)
	policy := SandboxPolicy{
		FilesystemRules: []PathRule{
			{Path: plainDir, Access: AccessRead | AccessWrite},
			{Path: openDir, Access: AccessRead | AccessWrite},
		},
		DeniedPaths:      []string{deniedDir},
		WriteDeniedPaths: []string{writeDeniedDir},
		ClosedFolders: []ClosedFolder{
			{DataFolder: home, Path: filepath.ToSlash(openRel), Readable: []string{"open"}, Writable: []string{"open"}},
			{DataFolder: home, Path: closedRel},
		},
		DeniedNodes:        []string{nodeDir},
		DeniedPathPrefixes: []string{prefixDir, punctDir},
	}

	text, err := renderSeatbeltProfile(policy)
	require.NoError(t, err, "the profile must render")
	require.NotEmpty(t, text)

	// The denied-prefix deny names the prefix escaped and anchored. Presence
	// and anchor carry their own messages, so a lost rule and a lost anchor
	// fail differently.
	prefixDenyAt := strings.Index(text, "(deny file-read* (regex #\"")
	require.GreaterOrEqual(t, prefixDenyAt, 0, "the denied-prefix deny must appear in the rendered text")
	require.True(t, strings.HasPrefix(text[prefixDenyAt+len("(deny file-read* (regex #\""):],
		"^"+turnTextRegexLiteral(prefixDir)+"\"))"),
		"the denied-prefix rule must be anchored at the start of the path")
	require.Contains(t, text, "(deny file-read* (regex #\"^"+turnTextRegexLiteral(punctDir)+"\"))",
		"the denied-prefix deny for the punctuated folder must appear escaped and anchored in the rendered text")

	// The final deny block's five lists stand in the walked order in the
	// text itself.
	secretSet := strings.Index(text, ";; --- Secret set: denied last")
	readOnlyBranches := strings.Index(text, ";; --- Read-only branches: write denied last")
	foldersClosed := strings.Index(text, ";; --- Folders closed as a whole")
	deniedNodes := strings.Index(text, "(deny file-write* (literal \""+nodeDir+"\"))")
	deniedPrefixes := strings.Index(text, "(deny file-read* (regex #\"^"+turnTextRegexLiteral(prefixDir)+"\"))")
	deniedPaths := strings.Index(text, "(deny file-read* (subpath \""+deniedDir+"\"))")
	for name, at := range map[string]int{
		"the secret-set block":   secretSet,
		"the denied-path deny":   deniedPaths,
		"the read-only branches": readOnlyBranches,
		"the closed folders":     foldersClosed,
		"the denied-node deny":   deniedNodes,
		"the denied-prefix deny": deniedPrefixes,
	} {
		require.GreaterOrEqual(t, at, 0, "%s must appear in the rendered text", name)
	}
	order := []struct {
		name string
		at   int
	}{
		{"the secret-set block", secretSet},
		{"the denied-path deny", deniedPaths},
		{"the read-only branches", readOnlyBranches},
		{"the closed folders", foldersClosed},
		{"the denied-node deny", deniedNodes},
		{"the denied-prefix deny", deniedPrefixes},
	}
	for i := 1; i < len(order); i++ {
		require.Less(t, order[i-1].at, order[i].at,
			"%s must stand after %s in the rendered text, as the walk counts them", order[i].name, order[i-1].name)
	}

	// Every probe: expected, walk and text must agree.
	type probeCase struct {
		path     string
		write    bool
		expected string
		why      string
	}
	cases := []probeCase{
		{plainDir + "/file", true, "allow", "an allowed folder is writable"},
		{deniedDir + "/file", true, "deny", "a denied path is unreachable for writes"},
		{deniedDir + "/file", false, "deny", "a denied path is unreachable for reads too"},
		{writeDeniedDir + "/file", true, "deny", "a read-only branch never gains a write, not over an allow"},
		{writeDeniedDir + "/file", false, "allow", "a read-only branch stays readable"},
		{nodeDir, true, "deny", "the denied node itself must not be written"},
		{nodeDir, false, "allow", "the denied node's entry deny is write-only"},
		{nodeDir + "/child", true, "allow", "the denied node covers the entry and nothing below"},
		{closedDir + "/file", true, "deny", "a closed folder with no open place denies"},
		{openDir + "/file", true, "allow", "an open place keeps its own right"},
		{openParent + "/off", true, "deny", "a closed folder denies beside its open place, entries that do not exist yet included"},
		{prefixDir + "/sub/file", true, "deny", "a denied prefix covers paths under it, after everything else"},
		{punctDir + "/sub/file", true, "deny", "a denied prefix with punctuation covers paths under it, over the folder's allow"},
	}
	for _, c := range cases {
		require.Equal(t, c.expected, turnTextStructVerdict(&policy, c.path, c.write),
			"the walk must give %q for %s (write=%v): %s", c.expected, c.path, c.write, c.why)
		require.Equal(t, c.expected, turnTextProfileVerdict(t, text, c.path, c.write),
			"the rendered text must agree with the walk for %s (write=%v): %s", c.path, c.write, c.why)
	}
}

// turnTextLinkFixture builds the agent's own home the link rows use: the
// work folder, the installed env with bin, cache and temp. The returner of
// the base registration restores it.
func turnTextLinkFixture(t *testing.T) (home, work, env, envCache, envTmp string) {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	work = filepath.Join(home, "agents", "self", "work")
	require.NoError(t, os.MkdirAll(work, 0o750))
	rel, err := filepath.Rel(home, filepath.Join(home, "agents", "self"))
	require.NoError(t, err)
	env = filepath.Join(home, "toolchains", "environment", "local", rel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(env, "bin"), 0o755))
	envCache = filepath.Join(env, "cache")
	require.NoError(t, os.MkdirAll(envCache, 0o755))
	envTmp = filepath.Join(env, "tmp")
	require.NoError(t, os.MkdirAll(envTmp, 0o755))
	return home, work, env, envCache, envTmp
}

// turnTextRegisterBase pins the boot half for one row and restores the old
// value afterwards.
func turnTextRegisterBase(t *testing.T, home string) {
	t.Helper()
	old, present := RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			RegisterTurnPolicyBase(&old)
		} else {
			RegisterTurnPolicyBase(nil)
		}
	})
	RegisterTurnPolicyBase(&TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})
}

// turnTextDerive derives the bash turn's kernel policy the way the product
// does, in its two steps: the authored policy of the turn with its own
// places in the home guard and the allowances as extra allow roots, then —
// after the derivation — the own programs' read-and-execute rule, the env's
// cache and temp read-and-write rules, and the no-link root above the
// programs.
func turnTextDerive(t *testing.T, home, work, env, envCache, envTmp string) *SandboxPolicy {
	t.Helper()
	authored := fspolicy.FSPolicy{
		WorkDir:   work,
		Scope:     fspolicy.FSScopeConfined,
		HomeGuard: fspolicy.BaseHomeGuard(home),
	}
	authored.HomeGuard.OwnPlaces = []fspolicy.AllowRoot{
		{Path: env, Writable: false},
		{Path: envCache, Writable: true},
		{Path: envTmp, Writable: true},
	}
	roots := []fspolicy.AllowRoot{
		{Path: env},
	}
	policy, err := KernelPolicyForTurn(authored, roots...)
	require.NoError(t, err, "the turn policy must derive")
	require.NotNil(t, policy, "a registered boot base must yield a per-turn policy")
	policy.FilesystemRules = append(policy.FilesystemRules,
		PathRule{Path: filepath.Clean(env), Access: AccessRead | AccessExecute},
		PathRule{Path: filepath.Clean(envCache), Access: AccessRead | AccessWrite},
		PathRule{Path: filepath.Clean(envTmp), Access: AccessRead | AccessWrite},
	)
	policy.NoLinkRoots = append(policy.NoLinkRoots, filepath.Dir(filepath.Clean(env)))
	return policy
}

// placesTurnPolicyRulesOnly is the composition with only its second half:
// the allowances as extra allow roots and the rules added after the
// derivation, the own places missing from the home guard. The subtest over it
// holds so a composition whose first half is missing could not keep the
// closed base folder's deny over the own cache and temp while the second
// half grants them.
func placesTurnPolicyRulesOnly(t *testing.T, home, work, env, docCache string) *SandboxPolicy {
	t.Helper()
	authored := fspolicy.FSPolicy{
		WorkDir:   work,
		Scope:     fspolicy.FSScopeConfined,
		CarveOuts: fspolicy.SecretPaths(home),
	}
	extra := []fspolicy.AllowRoot{
		{Path: filepath.Clean(env), Writable: false},
		{Path: filepath.Clean(filepath.Join(home, "toolchains", "documents")), Writable: false},
		{Path: filepath.Clean(docCache), Writable: true},
	}
	kp, err := KernelPolicyForTurn(authored, extra...)
	require.NoError(t, err)
	require.NotNil(t, kp, "a registered turn-policy base must yield a per-turn policy")
	policy := *kp
	places, err := environmentsetup.WorkdirPlaces(home, work)
	require.NoError(t, err, "the work folder's own places must resolve")
	policy.FilesystemRules = append(policy.FilesystemRules,
		PathRule{Path: filepath.Clean(places.Env), Access: AccessRead | AccessExecute},
		PathRule{Path: filepath.Clean(places.Cache), Access: AccessRead | AccessWrite},
		PathRule{Path: filepath.Clean(places.Tmp), Access: AccessRead | AccessWrite},
	)
	policy.NoLinkRoots = append(policy.NoLinkRoots, filepath.Dir(filepath.Clean(places.Env)))
	return &policy
}

// turnTextLinkTargets makes the folder pair the link rows aim at, outside
// every allowed folder: two folders of their own in the user's home,
// removed again by the row's own cleanup.
func turnTextLinkTargets(t *testing.T) (string, string) {
	t.Helper()
	userHome, err := os.UserHomeDir()
	require.NoError(t, err, "the user's home must be resolvable for the link target")
	base := filepath.Join(userHome, ".omnipus-test-link-target-"+t.Name())
	opened := filepath.Join(base, "opened")
	openedTmp := filepath.Join(base, "opened-tmp")
	require.NoError(t, os.MkdirAll(opened, 0o750))
	require.NoError(t, os.MkdirAll(openedTmp, 0o750))
	t.Cleanup(func() {
		if rmErr := os.RemoveAll(base); rmErr != nil {
			t.Logf("the link-target folder could not be removed again: %v", rmErr)
		}
	})
	return opened, openedTmp
}

// TestTurnPlacesOwnPlaceLinkLogicOnTheProfileText: with links in the agent's
// own cache and temp, the derived policy keeps the ordinary law for where
// they lead — no entry names the target, writing to the target stays
// refused, reading stays governed by the open model so the direct path and
// the path through the link are judged identically — and the control without
// the links keeps the own cache and temp writable.
func TestTurnPlacesOwnPlaceLinkLogicOnTheProfileText(t *testing.T) {
	home, work, env, envCache, envTmp := turnTextLinkFixture(t)
	turnTextRegisterBase(t, home)

	// Control first: with real folders, the own cache and temp are writable
	// in the rendered text, and the programs are not.
	policy := turnTextDerive(t, home, work, env, envCache, envTmp)
	text, err := renderSeatbeltProfile(*policy)
	require.NoError(t, err, "the control profile must render")
	require.Equal(t, "allow", turnTextProfileVerdict(t, text, filepath.Join(envCache, "probe"), true),
		"the control: the agent's own cache must be writable in the rendered text")
	require.Equal(t, "allow", turnTextProfileVerdict(t, text, filepath.Join(envTmp, "probe"), true),
		"the control: the agent's own temp folder must be writable in the rendered text")
	require.Equal(t, "deny", turnTextProfileVerdict(t, text, filepath.Join(env, "bin", "tool"), true),
		"the control: the installed programs must not be writable in the rendered text")

	// The links in place: derive again, because the policy of the next
	// command must see the folder as it is then.
	opened, openedTmp := turnTextLinkTargets(t)
	require.NoError(t, os.Remove(envCache))
	require.NoError(t, os.Symlink(opened, envCache))
	require.NoError(t, os.Remove(envTmp))
	require.NoError(t, os.Symlink(openedTmp, envTmp))
	linked := turnTextDerive(t, home, work, env, envCache, envTmp)

	// The struct keeps the ordinary law: no entry names where the links
	// lead.
	turnTextNoEntryNames(t, linked, opened, openedTmp)

	// The open model is what makes reading and running ride the same law on
	// both spellings: reads and execution are unrestricted except for the
	// denies, so the direct path and the path through the link resolve to
	// the same place and are judged identically.
	require.True(t, linked.ReadsOpen, "the open model must leave reads open so the link neither opens nor closes them")
	require.True(t, linked.ExecOpen, "the open model must leave execution open so the link neither opens nor closes it")

	linkedText, err := renderSeatbeltProfile(*linked)
	require.NoError(t, err, "the linked profile must render")

	// Writing to where the links lead stays refused in the rendered text —
	// the one boundary a link in an own place must hold against a place
	// outside.
	require.Equal(t, "deny", turnTextProfileVerdict(t, linkedText, filepath.Join(opened, "probe"), true),
		"writing through a link in an own place must stay refused in the rendered text")
	require.Equal(t, "deny", turnTextProfileVerdict(t, linkedText, filepath.Join(openedTmp, "probe"), true),
		"writing through the second link must stay refused in the rendered text")

	// Reading where the links lead is judged by the open model: no deny
	// names the target, so the read is allowed — exactly as the direct
	// spelling of the same path is.
	require.Equal(t, "allow", turnTextProfileVerdict(t, linkedText, filepath.Join(opened, "probe"), false),
		"reading where the link leads must be governed by the open model alone, as the direct read is")

	// The control again: without the links, the own cache and temp are
	// writable again.
	require.NoError(t, os.Remove(envCache))
	require.NoError(t, os.Remove(envTmp))
	require.NoError(t, os.MkdirAll(envCache, 0o755))
	require.NoError(t, os.MkdirAll(envTmp, 0o755))
	control := turnTextDerive(t, home, work, env, envCache, envTmp)
	controlText, err := renderSeatbeltProfile(*control)
	require.NoError(t, err, "the closing control profile must render")
	require.Equal(t, "allow", turnTextProfileVerdict(t, controlText, filepath.Join(envCache, "probe"), true),
		"the closing control: the own cache must be writable again")
	require.Equal(t, "allow", turnTextProfileVerdict(t, controlText, filepath.Join(envTmp, "probe"), true),
		"the closing control: the own temp folder must be writable again")
}

// turnTextPlacesFixture builds the workspace layout the closed-places
// composition rows use: work folder a with its installed env (bin with one
// program, cache, tmp), its document cache, and the two base folders in
// place. Work folder b's places do not exist.
func turnTextPlacesFixture(t *testing.T) (home, workA, envA, cacheA, tmpA, docA string) {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	workA = filepath.Join(home, "workspaces", "a", "work")
	workB := filepath.Join(home, "workspaces", "b", "work")
	for _, dir := range []string{workA, workB} {
		require.NoError(t, os.MkdirAll(dir, 0o750))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))
	envA = filepath.Join(home, "toolchains", "environment", "local", "workspaces", "a", "work", "env")
	require.NoError(t, os.MkdirAll(filepath.Join(envA, "bin"), 0o755))
	cacheA = filepath.Join(envA, "cache")
	require.NoError(t, os.MkdirAll(cacheA, 0o755))
	tmpA = filepath.Join(envA, "tmp")
	require.NoError(t, os.MkdirAll(tmpA, 0o755))
	docA = filepath.Join(home, "cache", "documents", "workspaces", "a", "work")
	require.NoError(t, os.MkdirAll(docA, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(envA, "bin", "own-tool"), []byte("#!/bin/sh\necho OWN-TOOL-RAN\n"), 0o755))
	return home, workA, envA, cacheA, tmpA, docA
}

// TestTurnPlacesClosedProfileTextKeepsOwnPlacesOpen: the composition the
// closed-places child rows run — the app's own-places shape, nothing added
// after the derivation — must leave the turn's own cache, temp and document
// cache writable in the rendered profile text (no write ban may cover them),
// keep the installed programs read-and-run only, and keep another work
// folder's places closed. On a tree whose derivation bans writes into the
// own places, the first three verdicts come back denied and the row fails.
func TestTurnPlacesClosedProfileTextKeepsOwnPlacesOpen(t *testing.T) {
	home, workA, envA, cacheA, tmpA, docA := turnTextPlacesFixture(t)
	turnTextRegisterBase(t, home)

	lim := placesTurnPolicy(t, home, workA, envA, docA, true)
	text, err := renderSeatbeltProfile(*lim.KernelPolicy)
	require.NoError(t, err, "the composed policy must render")

	require.Equal(t, "allow", turnTextProfileVerdict(t, text, filepath.Join(cacheA, "probe"), true),
		"the turn's own cache must stay writable in the rendered text: no write ban may cover it")
	require.Equal(t, "allow", turnTextProfileVerdict(t, text, filepath.Join(tmpA, "probe"), true),
		"the turn's own temp folder must stay writable in the rendered text: no write ban may cover it")
	require.Equal(t, "allow", turnTextProfileVerdict(t, text, filepath.Join(docA, "probe"), true),
		"the turn's own document cache must stay writable in the rendered text: no write ban may cover it")
	require.Equal(t, "deny", turnTextProfileVerdict(t, text, filepath.Join(envA, "bin", "own-tool"), true),
		"the installed programs must stay read-and-run only in the rendered text")

	envB := filepath.Join(home, "toolchains", "environment", "local", "workspaces", "b", "work", "env")
	require.Equal(t, "deny", turnTextProfileVerdict(t, text, filepath.Join(envB, "bin", "tool"), true),
		"another work folder's programs must stay closed in the rendered text")
	require.Equal(t, "deny", turnTextProfileVerdict(t, text, filepath.Join(home, "cache", "documents", "workspaces", "b", "work", "probe"), true),
		"another work folder's document cache must stay closed in the rendered text")

	// The composition's second half is load-bearing, proved against the same
	// rendered text with a composition that differs in exactly that half:
	// the rules after the derivation present, the own places missing from
	// the home guard. Without the own places, nothing opens the closed base
	// folder for the own cache and temp, so its deny covers them wholesale
	// and the ban alone decides. (The first half alone has no matching
	// expectation: the base policy opens the data folder for writing
	// wherever it lies, so the own places are writable with or without their
	// own rules and no plant can separate the two.)
	t.Run("rules alone meet the closed folder's deny", func(t *testing.T) {
		pol := placesTurnPolicyRulesOnly(t, home, workA, envA, docA)
		alone, err := renderSeatbeltProfile(*pol)
		require.NoError(t, err, "the planted second half must render")
		verdict, decided := turnTextProfileVerdictLine(t, alone, filepath.Join(cacheA, "probe"), true)
		require.Equal(t, "deny", verdict,
			"with only the rules after the derivation, the closed folder's deny must cover the own cache; the deciding line: %s", decided)
		verdict, decided = turnTextProfileVerdictLine(t, alone, filepath.Join(tmpA, "probe"), true)
		require.Equal(t, "deny", verdict,
			"with only the rules after the derivation, the closed folder's deny must cover the own temp folder; the deciding line: %s", decided)
	})
}
