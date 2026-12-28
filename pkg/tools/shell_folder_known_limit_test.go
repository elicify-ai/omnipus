//go:build linux || darwin

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Known limit: a command that changes something and names the working folder with its full address through a link is refused. Relative names work.
func TestFolderSpelling_KnownLimitLinkedWorkSource(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	realRoot := filepath.Join(base, "fixture")
	require.NoError(t, os.Mkdir(realRoot, 0o700))
	linkedRoot := filepath.Join(base, "linked-fixture")
	require.NoError(t, os.Symlink(realRoot, linkedRoot))

	w := newSpellingWorldAt(t, linkedRoot, "connected", ShellModeAsk, false)
	resolvedWork, err := filepath.EvalSymlinks(w.work)
	require.NoError(t, err)
	require.NotEqual(t, w.work, resolvedWork, "the two work-folder addresses must differ")

	for _, op := range []string{"cp", "mv"} {
		t.Run(op, func(t *testing.T) {
			const content = "ordinary workspace file\n"
			name := op + "-source.txt"
			linkedSource := filepath.Join(w.work, name)
			resolvedSource := filepath.Join(resolvedWork, name)
			destination := filepath.Join(w.mount, op+"-destination.txt")
			require.NoError(t, os.WriteFile(resolvedSource, []byte(content), 0o600))
			spellingMustHaveContent(t, linkedSource, content)
			spellingMustBeAbsent(t, destination)

			res := w.exec(t, op+" "+spellingQuote(linkedSource)+" "+spellingQuote(destination))
			spellingRefused(t, res, "linked source for "+op)
			require.Contains(t, res.ForLLM, "path outside working dir")
			require.Contains(t, res.ForLLM, linkedSource, "the guard must identify the refused source, not the destination")
			require.Contains(t, res.ForLLM, "To work in that folder, request a mount for it (request_mount).")
			spellingMustHaveContent(t, resolvedSource, content)
			spellingMustBeAbsent(t, destination)

			res = w.exec(t, op+" "+spellingQuote(resolvedSource)+" "+spellingQuote(destination))
			spellingAllowed(t, res, "resolved source for "+op)
			spellingMustHaveContent(t, destination, content)
			if op == "mv" {
				spellingMustBeAbsent(t, resolvedSource)
			} else {
				spellingMustHaveContent(t, resolvedSource, content)
			}
		})
	}

	t.Run("own-target", func(t *testing.T) {
		spellingKnownLimitOwnTargets(t, w, base, resolvedWork)
	})
}

func spellingKnownLimitOwnTargets(t *testing.T, w spellingWorld, base, resolvedWork string) {
	t.Helper()
	const original = "original working-folder content\n"
	const updated = "updated"
	type diskState struct {
		kind string
		text string
	}
	absent := diskState{kind: "absent"}
	originalFile := diskState{kind: "file", text: original}
	check := func(t *testing.T, target string, state diskState) {
		t.Helper()
		switch state.kind {
		case "absent":
			spellingMustBeAbsent(t, target)
		case "file":
			spellingMustHaveContent(t, target, state.text)
		case "directory":
			entries, err := os.ReadDir(target)
			require.NoError(t, err)
			require.Empty(t, entries)
		default:
			t.Fatalf("unexpected fixture state: %q", state.kind)
		}
	}

	const copyName = "own-copy-source.txt"
	copySource := filepath.Join(resolvedWork, copyName)
	require.NoError(t, os.WriteFile(copySource, []byte(original), 0o600))
	for _, tc := range []struct {
		name, command, file string
		before, after       diskState
	}{
		{"touch", "touch ", "own-touch.txt", absent, diskState{kind: "file"}},
		{"redirect", "printf " + updated + " > ", "own-redirect.txt", originalFile, diskState{kind: "file", text: updated}},
		{"mkdir", "mkdir ", "own-directory", absent, diskState{kind: "directory"}},
		{"cp", "cp " + copyName + " ", "own-copy.txt", absent, originalFile},
		{"rm", "rm ", "own-remove.txt", originalFile, absent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(resolvedWork, tc.file)
			linkedTarget := filepath.Join(w.work, tc.file)
			if tc.before.kind == "file" {
				require.NoError(t, os.WriteFile(target, []byte(tc.before.text), 0o600))
			}
			check(t, target, tc.before)
			if tc.name == "rm" {
				rel, err := filepath.Rel(base, target)
				require.NoError(t, err)
				require.True(t, filepath.IsLocal(rel) && rel != ".", "the removal target must be inside this test's scratch folder")
				actual, err := filepath.EvalSymlinks(linkedTarget)
				require.NoError(t, err)
				require.Equal(t, target, actual, "the linked target must resolve to the fixture file")
				info, err := os.Lstat(target)
				require.NoError(t, err)
				require.True(t, info.Mode().IsRegular(), "the removal target must be a regular file")
			}

			res := w.exec(t, tc.command+spellingQuote(linkedTarget))
			spellingRefused(t, res, "linked working-folder target")
			require.Contains(t, res.ForLLM, "path outside working dir")
			require.Contains(t, res.ForLLM, linkedTarget, "the guard must identify the refused target")
			check(t, target, tc.before)
			spellingMustHaveContent(t, copySource, original)

			res = w.exec(t, tc.command+spellingQuote(tc.file))
			spellingAllowed(t, res, "relative working-folder target")
			check(t, target, tc.after)
			spellingMustHaveContent(t, copySource, original)
		})
	}
}
