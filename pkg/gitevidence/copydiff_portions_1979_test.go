//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979 FR-032: the copy diff reads the old content of the changed files in
// portions of at most 16 MiB, not all at once, so its memory use does not
// grow with the total size of what a helper changed. Three changed files of
// about 7 MiB each do not fit one portion: all three are listed, their old
// content takes more than one content read, and each patch holds its own
// file's content only.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// portions1979Size is the size of each file: under the limit for showing a
// patch, and three of them well over one 16 MiB portion.
const portions1979Size = 7 << 20

// portions1979Record puts a git first on PATH that writes one line per start
// and then runs the real git. It returns where the lines are written.
func portions1979Record(t *testing.T) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("find git: %v", err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "starts")
	script := "#!/bin/sh\nprintf '%s\\n' \"$(printf '%s ' \"$@\" | tr '\\n' ' ')\" >> '" + log + "'\n" +
		"exec '" + realGit + "' \"$@\"\n"
	if werr := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); werr != nil {
		t.Fatal(werr)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestCopyDiffPortions1979_LargeOldContentIsReadInPortions(t *testing.T) {
	files := []struct {
		name, line, rewritten string
	}{
		// The old lines are lower case only and the new contents are upper
		// case and a digit, so no patch can blend the two.
		{"alpha.txt", "content of file alpha\n", "REWRITTEN1"},
		{"beta.txt", "content of file beta\n", "REWRITTEN2"},
		{"gamma.txt", "content of file gamma\n", "REWRITTEN3"},
	}
	dir, _ := ccRepo(t)
	for _, f := range files {
		writeFile(t, dir, f.name, strings.Repeat(f.line, portions1979Size/len(f.line)))
	}
	ccGit(t, dir, "add", "-A")
	ccGit(t, dir, "commit", "-q", "-m", "large files")
	base := ccGit(t, dir, "rev-parse", "HEAD")

	ctx := context.Background()
	copyDir := filepath.Join(filepath.Dir(dir), "children", "s-portions")
	if err := CreateChildCopy(ctx, dir, copyDir, ChildCopyBranch("s-portions"), base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	for _, f := range files {
		writeFile(t, copyDir, f.name, f.rewritten)
	}

	log := portions1979Record(t)
	diff, err := DiffCopySinceBase(ctx, dir, copyDir, base, func(string, []byte) (bool, string) { return false, "" })
	if err != nil {
		t.Fatalf("DiffCopySinceBase: %v", err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("PRECONDITION: no git start was recorded: %v", err)
	}
	reads := 0
	for _, line := range strings.Split(string(data), "\n") {
		// The trailing space keeps the size listing (--batch-check) out.
		if strings.Contains(line, "cat-file --batch ") {
			reads++
		}
	}
	t.Logf("content reads (cat-file --batch): %d for %d files of about %d MiB", reads, len(files), portions1979Size>>20)
	if reads < 2 {
		t.Errorf("%d content read(s): about %d MiB of old content must be read in more than one portion (FR-032)",
			reads, len(files)*portions1979Size>>20)
	}

	if diff.Evidence == nil || len(diff.Evidence.Files) != len(files) {
		t.Fatalf("the diff must list all %d changed files (FR-032)", len(files))
	}
	patches := map[string]string{}
	for _, fd := range diff.Evidence.Files {
		patches[fd.Path] = fd.Patch
	}
	for i, f := range files {
		patch, ok := patches[f.name]
		if !ok {
			t.Errorf("%s is missing from the diff", f.name)
			continue
		}
		// Compare counts, never print a patch of this size.
		want := portions1979Size / len(f.line)
		if got := strings.Count(patch, "-"+f.line); got != want {
			t.Errorf("%s: the patch removes %d of its %d old lines", f.name, got, want)
		}
		if !strings.Contains(patch, "+"+f.rewritten) {
			t.Errorf("%s: the patch lacks its own new content", f.name)
		}
		for j, other := range files {
			if i != j && (strings.Contains(patch, other.line) || strings.Contains(patch, other.rewritten)) {
				t.Errorf("%s: the patch holds content of %s", f.name, other.name)
			}
		}
	}
}
