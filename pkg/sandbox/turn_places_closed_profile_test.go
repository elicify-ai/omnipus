// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// Rule-level counterpart of turn_places_closed_darwin_test.go, without a
// build tag so it runs on every platform: the per-turn policy rendered as the
// macOS profile text must close the two base folders that hold every work
// folder's installed programs (toolchains/environment/local) and document
// caches (cache/documents) as a whole — except this turn's own places, with
// the exception standing INSIDE the deny rule, and with no allow after the
// first deny (an allow after it would reopen the narrower denials inside).
// Reading excepts the turn's own places AND the folders on the way to them,
// each as a single folder; writing excepts only the own places, so nothing
// may be created or renamed on the way. The same closed folders apply in the
// God Mode floor path. With no own places at all, both folders are closed
// completely.
//
// These rows derive the expected profile shape from that requirement. The
// companion darwin file proves the same requirement through real children;
// the pkg/tools preview-server row covers the policy the preview server
// composes.

// profileProgramsBase and profileDocBase are the two base folders.
func profileProgramsBase(home string) string {
	return filepath.Join(home, "toolchains", "environment", "local")
}

func profileDocBase(home string) string {
	return filepath.Join(home, "cache", "documents")
}

// profileHome builds the layout: work folders a and b, both base folders
// present, a's own places installed. b has no places — the requirement holds
// also for folders that do not exist yet, so none are created.
func profileHome(t *testing.T) (home, workA, envA, docA string) {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	workA = filepath.Join(home, "workspaces", "a", "work")
	require.NoError(t, os.MkdirAll(workA, 0o750))
	require.NoError(t, os.MkdirAll(profileProgramsBase(home), 0o755))
	require.NoError(t, os.MkdirAll(profileDocBase(home), 0o755))
	envA = filepath.Join(profileProgramsBase(home), "workspaces", "a", "work", "env")
	docA = filepath.Join(profileDocBase(home), "workspaces", "a", "work")
	require.NoError(t, os.MkdirAll(envA, 0o755))
	require.NoError(t, os.MkdirAll(docA, 0o755))
	return home, workA, envA, docA
}

// profileRegisterBase registers the per-turn base the derivation reads.
func profileRegisterBase(t *testing.T, home string) {
	t.Helper()
	RegisterTurnPolicyBase(&TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})
	t.Cleanup(func() { RegisterTurnPolicyBase(nil) })
}

// profileTurnPolicy derives the per-turn policy for work folder a, with the
// bash turn's runtime allowances when withOwnPlaces is set (the programs
// folder read+execute, the document base folder read-only, the work folder's
// own document cache writable).
func profileTurnPolicy(t *testing.T, home, work, env, docCache string, withOwnPlaces, floor bool) SandboxPolicy {
	t.Helper()
	authored := fspolicy.FSPolicy{
		WorkDir:   work,
		Scope:     fspolicy.FSScopeConfined,
		CarveOuts: fspolicy.SecretPaths(home),
	}
	in := TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen, Floor: floor}
	if withOwnPlaces {
		// The app fills HomeGuard.OwnPlaces from the work folder's places
		// before the derivation runs: the programs readable and runnable
		// but not writable, their cache and temp and the document cache
		// writable. A failure leaves them out, as the turn leaves them out.
		if places, perr := environmentsetup.WorkdirPlaces(home, work); perr == nil {
			authored.HomeGuard.OwnPlaces = []fspolicy.AllowRoot{
				{Path: places.Env, Writable: false},
				{Path: places.Cache, Writable: true},
				{Path: places.Tmp, Writable: true},
				{Path: places.DocumentCache, Writable: true},
			}
		}
		// The shell's own hand-in: the programs folder readable and
		// runnable but not writable, its cache and tmp writable, the
		// document runtime prefix at its product place, and the turn's
		// document cache writable. The folder above the document cache is
		// NOT handed in — the rule may not name it.
		in.AllowRoots = []fspolicy.AllowRoot{
			{Path: filepath.Clean(env), Writable: false},
			{Path: filepath.Clean(filepath.Join(home, "toolchains", "documents")), Writable: false},
			{Path: filepath.Clean(docCache), Writable: true},
			{Path: filepath.Clean(filepath.Join(env, "cache")), Writable: true},
			{Path: filepath.Clean(filepath.Join(env, "tmp")), Writable: true},
		}
	}
	policy := DeriveKernelPolicy(authored, in)
	return policy
}

func profileRender(t *testing.T, policy SandboxPolicy) []string {
	t.Helper()
	text, err := renderSeatbeltProfile(policy)
	require.NoError(t, err)
	return strings.Split(text, "\n")
}

// profileDenyLines returns the deny lines except the profile-wide default
// deny, which stands above the whole profile, not over the base folders.
func profileDenyLines(lines []string) []string {
	var out []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "(deny") && trimmed != "(deny default)" {
			out = append(out, trimmed)
		}
	}
	return out
}

// profileHasDeny: some deny rule names the operation and the path.
func profileHasDeny(denyLines []string, op, path string) bool {
	for _, line := range denyLines {
		if strings.Contains(line, op) && strings.Contains(line, path) {
			return true
		}
	}
	return false
}

// profileDenyWithException: the deny rule for op on base carries its
// exception INSIDE the rule, and each wanted path is named by its own whole
// require-not term — `(require-not (subpath "<path>"))` or
// `(require-not (literal "<path>"))`, with the closing quote. A longer
// excepted path whose text merely contains a shorter one's path never
// satisfies the shorter one's check.
func profileDenyWithException(denyLines []string, op, base string, own []string) bool {
	for _, line := range denyLines {
		if !strings.Contains(line, op) || !strings.Contains(line, base) || !strings.Contains(line, "require-not") {
			continue
		}
		all := true
		for _, o := range own {
			quoted := strconv.Quote(o)
			if !strings.Contains(line, "(require-not (subpath "+quoted+"))") &&
				!strings.Contains(line, "(require-not (literal "+quoted+"))") {
				all = false
			}
		}
		if all {
			return true
		}
	}
	return false
}

// profileNoAllowAfterDeny: after the first FILE deny rule no file allow may
// follow. Network rules (deny network*, then the allowed ports) stand
// between the file denies and are not part of this check.
func profileNoAllowAfterDeny(lines []string) bool {
	first := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "(deny file-") {
			first = i
			break
		}
	}
	if first < 0 {
		return false
	}
	for _, line := range lines[first+1:] {
		if strings.Contains(line, "(allow file-") {
			return false
		}
	}
	return true
}

// profileNamesExactFolder: some READ deny rule names exactly this folder — a
// `(subpath "<folder>")` or `(literal "<folder>")` term — not merely a
// longer path whose text contains the folder's path. Write-only literal
// denies of a way folder are an existing, separate rule and do not count.
func profileNamesExactFolder(denyLines []string, folder string) bool {
	quoted := strconv.Quote(folder)
	for _, line := range denyLines {
		if !strings.Contains(line, "file-read*") {
			continue
		}
		if strings.Contains(line, "(subpath "+quoted+")") || strings.Contains(line, "(literal "+quoted+")") {
			return true
		}
	}
	return false
}

// TestTurnPlacesClosed_ProfileClosesBaseFoldersAroundOwnPlaces pins the
// rendered shape for a turn with own places: both base folders denied for
// reading and writing as a whole; the own places and the folders on the way
// excepted inside the read rule; only the own places excepted inside the
// write rule; the folders above the base folders nameable by no deny rule,
// so they stay passable for reading; no allow after the first deny. Before
// the closed-folder rules exist this fails: the derived policy holds no
// deny over the base folders, so none of the rules below can be found.
func TestTurnPlacesClosed_ProfileClosesBaseFoldersAroundOwnPlaces(t *testing.T) {
	home, workA, envA, docA := profileHome(t)
	profileRegisterBase(t, home)

	policy := profileTurnPolicy(t, home, workA, envA, docA, true, false)
	lines := profileRender(t, policy)
	denies := profileDenyLines(lines)

	programsBase := profileProgramsBase(home)
	docBase := profileDocBase(home)

	assert.True(t, profileHasDeny(denies, "file-read*", programsBase),
		"the programs base folder must be denied for reading as a whole")
	assert.True(t, profileHasDeny(denies, "file-write*", programsBase),
		"the programs base folder must be denied for writing as a whole")
	assert.True(t, profileHasDeny(denies, "file-read*", docBase),
		"the document base folder must be denied for reading as a whole")
	assert.True(t, profileHasDeny(denies, "file-write*", docBase),
		"the document base folder must be denied for writing as a whole")

	// Reading excepts the own places and the folders on the way, inside the
	// deny rule. The way to the programs folder runs over the work folder's
	// keyed folder. The turn's document cache is its own place under the
	// other base folder, so it belongs only to that folder's rule below.
	keyFolder := filepath.Join(programsBase, "workspaces", "a", "work")
	assert.True(t, profileDenyWithException(denies, "file-read*", programsBase, []string{envA, keyFolder}),
		"the read deny on the programs base folder must except the own programs folder and the folders on the way, inside the rule")
	assert.True(t, profileDenyWithException(denies, "file-read*", docBase, []string{docA}),
		"the read deny on the document base folder must except the own document cache, inside the rule")

	// Writing excepts exactly the turn's writable own places: the programs
	// folder itself is not writable, so it is no exception; the cache and
	// tmp folders of the own programs are. Nothing may be created or renamed
	// on the way.
	assert.True(t, profileDenyWithException(denies, "file-write*", programsBase,
		[]string{filepath.Join(envA, "cache"), filepath.Join(envA, "tmp")}),
		"the write deny on the programs base folder must except exactly the turn's writable own places")
	assert.False(t, profileDenyWithException(denies, "file-write*", programsBase, []string{envA}),
		"the write deny must not except the programs folder itself: the shell may not write programs")
	assert.False(t, profileDenyWithException(denies, "file-write*", programsBase, []string{keyFolder}),
		"the write deny must not except the folders on the way: creating or renaming there must stay denied")
	assert.True(t, profileDenyWithException(denies, "file-write*", docBase, []string{docA}),
		"the write deny on the document base folder must except only the own document cache")

	// The folders above the base folders stay passable for reading: no deny
	// rule may name exactly one of them — a rule for a whole way folder
	// would close the other workspaces' keyed folders too.
	for _, folder := range []string{
		filepath.Join(home, "toolchains"),
		filepath.Join(home, "toolchains", "environment"),
		filepath.Join(home, "cache"),
	} {
		assert.False(t, profileNamesExactFolder(denies, folder),
			"%s must stay passable for reading: no deny rule may name exactly this folder", folder)
	}

	assert.True(t, profileNoAllowAfterDeny(lines),
		"no allow may follow a deny: an allow after the closed-folder rules would reopen the narrower denials inside")
}

// TestTurnPlacesClosed_ProfileWithoutOwnPlacesClosesBaseFoldersFully: a turn
// with no own places keeps both base folders closed completely — the deny
// rules carry no exception at all.
func TestTurnPlacesClosed_ProfileWithoutOwnPlacesClosesBaseFoldersFully(t *testing.T) {
	home, workA, _, _ := profileHome(t)
	profileRegisterBase(t, home)

	policy := profileTurnPolicy(t, home, workA, "", "", false, false)
	lines := profileRender(t, policy)
	denies := profileDenyLines(lines)

	for _, base := range []string{profileProgramsBase(home), profileDocBase(home)} {
		assert.True(t, profileHasDeny(denies, "file-read*", base),
			"%s must be denied for reading for a turn with no own places", base)
		assert.True(t, profileHasDeny(denies, "file-write*", base),
			"%s must be denied for writing for a turn with no own places", base)
		for _, line := range denies {
			if strings.Contains(line, base) {
				assert.NotContains(t, line, "require-not",
					"%s must stay closed completely: no exception may stand in its deny rules", base)
			}
		}
	}
	assert.True(t, profileNoAllowAfterDeny(lines),
		"no allow may follow a deny")
}

// TestTurnPlacesClosed_ProfileGodModeClosesBaseFolders: the God Mode floor
// path carries the same closed folders, with the turn's own places excepted.
func TestTurnPlacesClosed_ProfileGodModeClosesBaseFolders(t *testing.T) {
	home, workA, envA, docA := profileHome(t)
	profileRegisterBase(t, home)

	policy := profileTurnPolicy(t, home, workA, envA, docA, true, true)
	lines := profileRender(t, policy)
	denies := profileDenyLines(lines)

	programsBase := profileProgramsBase(home)
	docBase := profileDocBase(home)
	assert.True(t, profileHasDeny(denies, "file-read*", programsBase),
		"the programs base folder must be denied in the God Mode floor too")
	assert.True(t, profileHasDeny(denies, "file-write*", programsBase),
		"the programs base folder must be denied for writing in the God Mode floor too")
	assert.True(t, profileHasDeny(denies, "file-read*", docBase),
		"the document base folder must be denied in the God Mode floor too")
	assert.True(t, profileHasDeny(denies, "file-write*", docBase),
		"the document base folder must be denied for writing in the God Mode floor too")
	assert.True(t, profileDenyWithException(denies, "file-read*", programsBase, []string{envA}),
		"the God Mode read deny must except the own programs folder")
	assert.True(t, profileDenyWithException(denies, "file-write*", docBase, []string{docA}),
		"the God Mode write deny must except the own document cache")
	assert.True(t, profileNoAllowAfterDeny(lines), "no allow may follow a deny in the God Mode floor")

	// And a God Mode turn without own places closes both folders completely.
	empty := profileTurnPolicy(t, home, workA, "", "", false, true)
	emptyLines := profileRender(t, empty)
	emptyDenies := profileDenyLines(emptyLines)
	for _, base := range []string{programsBase, docBase} {
		assert.True(t, profileHasDeny(emptyDenies, "file-read*", base),
			"%s must be denied in the God Mode floor with no own places", base)
	}
	assert.True(t, profileNoAllowAfterDeny(emptyLines))
}
