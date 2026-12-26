// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// The write side of the closed folders in the macOS profile text: the turn's
// own programs stay read-only while the cache and temp folders inside them stay
// writable. A write deny without exceptions on the programs would come last and
// close those two as well.

type closedWriteCase struct {
	home, base, env, doc, otherEnv string
	in                             TurnPolicyInput
	authored                       fspolicy.FSPolicy
}

// newClosedWriteCase builds a turn as bash gets it: the programs read-only, its
// own cache, temp and document cache writable. God Mode's floor (floor) does not
// know the turn's own places; the bash tool opens them afterwards (profile).
// Nothing is created in the closed folders.
func newClosedWriteCase(t *testing.T, floor bool) closedWriteCase {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	work := filepath.Join(home, "workspaces", "a", "work")
	require.NoError(t, os.MkdirAll(work, 0o750))
	c := closedWriteCase{home: home, base: filepath.Join(home, "toolchains", "environment", "local")}
	c.env = filepath.Join(c.base, "workspaces", "a", "work", "env")
	c.otherEnv = filepath.Join(c.base, "workspaces", "b", "work", "env")
	c.doc = filepath.Join(home, "cache", "documents", "workspaces", "a", "work")
	c.authored = fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined, CarveOuts: fspolicy.SecretPaths(home)}
	if !floor {
		c.authored.HomeGuard.OwnPlaces = append(c.writablePlaces(),
			fspolicy.AllowRoot{Path: c.env}, fspolicy.AllowRoot{Path: c.doc, Writable: true})
	}
	c.in = TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen, Floor: floor, AllowRoots: []fspolicy.AllowRoot{
		{Path: c.env}, {Path: c.doc, Writable: true},
	}}
	return c
}

func (c closedWriteCase) writablePlaces() []fspolicy.AllowRoot {
	return []fspolicy.AllowRoot{
		{Path: filepath.Join(c.env, "cache"), Writable: true},
		{Path: filepath.Join(c.env, "tmp"), Writable: true},
	}
}

func (c closedWriteCase) profile(t *testing.T, extra ...PathRule) string {
	t.Helper()
	policy := DeriveKernelPolicy(c.authored, c.in)
	if c.in.Floor {
		policy.ClosedFolders = OpenInClosedFolders(policy.ClosedFolders, c.writablePlaces()...)
	}
	policy.FilesystemRules = append(policy.FilesystemRules, extra...)
	text, err := renderSeatbeltProfile(policy)
	require.NoError(t, err)
	return text
}

func plainWriteDeny(path string) string {
	return fmt.Sprintf("(deny file-write* (subpath %q))", path)
}

// ownPlacesWriteDeny is the write rule over the installed programs of every
// work folder, with exactly the turn's two writable places as exceptions.
func (c closedWriteCase) ownPlacesWriteDeny() string {
	return fmt.Sprintf("(deny file-write* (require-all (subpath %q) (require-not (subpath %q)) (require-not (subpath %q))))",
		c.base, filepath.Join(c.env, "cache"), filepath.Join(c.env, "tmp"))
}

func TestClosedFolders_OwnCacheAndTempStayWritable(t *testing.T) {
	for name, floor := range map[string]bool{"ordinary": false, "god mode": true} {
		t.Run(name, func(t *testing.T) {
			c := newClosedWriteCase(t, floor)
			text := c.profile(t)
			assert.NotContains(t, text, plainWriteDeny(c.env),
				"a deny on the whole programs folder also closes its cache and temp folders")
			assert.Contains(t, text, c.ownPlacesWriteDeny(), "the programs themselves stay closed for writes")
		})
	}
}

func TestClosedFolders_OtherProgramsOpenForReadingStayUnwritable(t *testing.T) {
	c := newClosedWriteCase(t, false)
	c.in.AllowRoots = append(c.in.AllowRoots, fspolicy.AllowRoot{Path: c.otherEnv})
	text := c.profile(t)
	assert.Contains(t, text, c.ownPlacesWriteDeny(), "another work folder's programs are no exception for writes")
	assert.NotContains(t, text, plainWriteDeny(c.otherEnv))
}

// A granted folder that contains the programs is an exception of the closed
// folder, so there only the programs' own deny keeps them read-only.
func TestClosedFolders_ProgramsUnderAGrantedFolderKeepTheirDeny(t *testing.T) {
	for name, granted := range map[string]func(closedWriteCase) string{
		"folder above the programs": func(c closedWriteCase) string { return filepath.Dir(c.env) },
		"the closed folder itself":  func(c closedWriteCase) string { return c.base },
	} {
		t.Run(name, func(t *testing.T) {
			c := newClosedWriteCase(t, false)
			c.in.AllowedPaths = []string{granted(c)}
			assert.Contains(t, c.profile(t), plainWriteDeny(c.env))
		})
	}
}

// Paths outside the closed folders keep their deny, also one whose name only
// starts like a closed folder's.
func TestClosedFolders_ReadOnlyPathsOutsideKeepTheirDeny(t *testing.T) {
	c := newClosedWriteCase(t, false)
	shared := filepath.Join(c.home, "toolchains", "environment", "shared", "g1")
	lookalike := filepath.Join(c.home, "toolchains", "environment", "local2", "x")
	c.in.AllowRoots = append(c.in.AllowRoots, fspolicy.AllowRoot{Path: shared}, fspolicy.AllowRoot{Path: lookalike})
	text := c.profile(t)
	for _, path := range []string{shared, lookalike, filepath.Join(c.home, "skills")} {
		assert.Contains(t, text, plainWriteDeny(path))
	}
}

func TestLeaveToClosedFolders_ComparesPathElements(t *testing.T) {
	folder := ClosedFolder{DataFolder: filepath.Clean(t.TempDir()), Path: "local", Writable: []string{"env"}}
	at := func(rel string) string { return filepath.Join(folder.DataFolder, filepath.FromSlash(rel)) }
	in := []string{at("local/env"), at("local/env/bin"), at("local/env2"), at("local2"), at("other")}
	assert.Equal(t, []string{at("local/env"), at("local/env/bin"), at("local2"), at("other")},
		leaveToClosedFolders(in, []ClosedFolder{folder}))
	assert.Equal(t, at("local/env2"), in[2], "the caller's list stays as it was")
}

func TestClosedFolders_LinkInOwnPlaceIsNotFollowed(t *testing.T) {
	c := newClosedWriteCase(t, false)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(c.env, 0o755))
	cache := filepath.Join(c.env, "cache")
	if err := os.Symlink(outside, cache); err != nil {
		t.Fatalf("NOT RUN: symlinks are unavailable on this host: %v", err)
	}
	text := c.profile(t, PathRule{Path: cache, Access: AccessRead | AccessWrite})
	assert.False(t, strings.Contains(text, outside), "the link's target must appear in no rule")
	assert.Contains(t, text, fmt.Sprintf("(allow file-write* (subpath %q))", cache))
}

// The data folder itself may be reached through a link: the rules then name the
// folders where they really are.
func TestClosedFolders_RulesFollowALinkToTheDataFolder(t *testing.T) {
	c := newClosedWriteCase(t, false)
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(c.home, link); err != nil {
		t.Fatalf("NOT RUN: symlinks are unavailable on this host: %v", err)
	}
	c.in.HomePath = link
	rel, err := filepath.Rel(c.home, filepath.Join(c.env, "cache"))
	require.NoError(t, err)
	text := c.profile(t, PathRule{Path: filepath.Join(link, rel), Access: AccessRead | AccessWrite})
	assert.Contains(t, text, fmt.Sprintf("(allow file-write* (subpath %q))", filepath.Join(c.env, "cache")))
	assert.Contains(t, text, fmt.Sprintf("(allow file-read* (literal %q))", link))
	assert.Contains(t, text, c.ownPlacesWriteDeny())
}
