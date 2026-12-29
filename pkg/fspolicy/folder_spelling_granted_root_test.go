//go:build linux || darwin

package fspolicy

// Rows that call GrantedRootOf. Kept in their own file; the other
// folder-spelling rule rows remain in folder_spelling_rules_test.go.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFolderSpellingRule_LinuxTwoFoldersStaySeparate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only row")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	nfc := filepath.Join(base, ruleBueroNFC)
	nfd := filepath.Join(base, ruleBueroNFD)
	require.NoError(t, os.MkdirAll(nfc, 0o755))
	require.NoError(t, os.MkdirAll(nfd, 0o755))
	infoNFC, err := os.Stat(nfc)
	require.NoError(t, err)
	infoNFD, err := os.Stat(nfd)
	require.NoError(t, err)
	if os.SameFile(infoNFC, infoNFD) {
		t.Skip("not run: this file system folds the two spellings into one folder")
	}
	require.NoError(t, os.WriteFile(filepath.Join(nfc, "one.txt"), []byte("one"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(nfd, "two.txt"), []byte("two"), 0o600))

	require.True(t, CoversForGrant(nfc, filepath.Join(nfc, "inside.txt")), "stored spelling covers its own folder")
	require.False(t, CoversForGrant(nfc, filepath.Join(nfd, "inside.txt")), "connecting one spelling must not cover the other")
	require.False(t, CoversForGrant(nfd, filepath.Join(nfc, "inside.txt")), "connecting the other spelling must not cover the first")
	root, length := GrantedRootOf(filepath.Join(nfc, "inside.txt"), []string{nfc})
	require.Equal(t, nfc, root)
	require.Equal(t, len(nfc), length)
	root, length = GrantedRootOf(filepath.Join(nfd, "inside.txt"), []string{nfc})
	require.Empty(t, root)
	require.Zero(t, length)
	require.False(t, SameLocationForDeny(nfc, nfd), "the two spellings are two different folders")
}

func TestFolderSpellingRule_MissingConnectedFolderStaysClosed(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, "home", "omnipus")
	work := filepath.Join(home, "workspaces", "w-1", "work")
	require.NoError(t, os.MkdirAll(work, 0o755))
	policy := folderRulePolicy(home, work)

	connectedDir := filepath.Join(base, "connected")
	missingRoot := filepath.Join(connectedDir, ruleBueroNFC)
	otherRoot := filepath.Join(connectedDir, ruleBueroNFD)
	otherSpelling := filepath.Join(otherRoot, "new.txt")
	ownPath := filepath.Join(missingRoot, "new.txt")

	require.False(t, CoversForGrant(missingRoot, otherSpelling),
		"a missing folder must not grant another spelling")
	require.False(t, CoversForGrant(otherRoot, ownPath),
		"a missing other-spelling folder must not grant the connected spelling")
	root, length := GrantedRootOf(otherSpelling, []string{missingRoot})
	require.Empty(t, root)
	require.Zero(t, length)
	root, length = GrantedRootOf(ownPath, []string{otherRoot})
	require.Empty(t, root)
	require.Zero(t, length)
	root, length = GrantedRootOf(otherSpelling, []string{missingRoot, home})
	require.Empty(t, root)
	require.Zero(t, length)
	root, length = GrantedRootOf(ownPath, []string{otherRoot, home})
	require.Empty(t, root)
	require.Zero(t, length)
	require.True(t, IsCarveOut(filepath.Join(home, "master.key"), policy),
		"a missing protected file still stays closed")
	require.True(t, IsCarveOut(filepath.Join(home, "logs", "not-there.txt"), policy),
		"a missing file in a protected folder still stays closed")
}

func grantedRootCPUTime(t *testing.T) time.Duration {
	t.Helper()
	var usage syscall.Rusage
	require.NoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

func TestFolderSpellingRule_LongPathCPUBound(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	rootOne := filepath.Join(base, "root-one")
	rootTwo := filepath.Join(base, "root-two")
	require.NoError(t, os.MkdirAll(rootOne, 0o755))
	require.NoError(t, os.MkdirAll(rootTwo, 0o755))
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))
	sep := string(filepath.Separator)
	parts := make([]string, 1900)
	for i := range parts {
		parts[i] = "a"
	}
	cases := []struct {
		name, path string
	}{
		{"missing-parts", filepath.Join(outside, strings.Join(parts, sep), "x")},
		{"dot-parts", outside + strings.Repeat(sep+".", 1900) + sep + "x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := grantedRootCPUTime(t)
			root, length := GrantedRootOf(tc.path, []string{rootOne, rootTwo})
			used := grantedRootCPUTime(t) - before
			require.Empty(t, root)
			require.Zero(t, length)
			require.Lessf(t, used, time.Second,
				"GrantedRootOf on %s used %s of processor time, want under 1s", tc.name, used)
		})
	}
}
