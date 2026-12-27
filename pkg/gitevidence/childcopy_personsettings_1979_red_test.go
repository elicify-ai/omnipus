//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979: the person's own git settings apply to a helper's copy. Files their
// global ignore list names do not keep the copy, and commits in the copy carry
// their name and email.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestChildCopyPersonSettings1979(t *testing.T) {
	const list = ".DS_Store\n"
	listNamedInConfig := func(t *testing.T, home string) {
		writeFile(t, home, "global-ignore", list)
		writeFile(t, home, ".gitconfig", "[core]\n\texcludesFile = "+filepath.Join(home, "global-ignore")+"\n")
	}
	listInDefaultPlace := func(t *testing.T, _ string) {
		writeFile(t, os.Getenv("XDG_CONFIG_HOME"), "git/ignore", list)
	}
	rows := []struct {
		name    string
		setup   func(t *testing.T, home string)
		file    string
		changed bool
	}{
		{"file_named_by_the_configured_global_list", listNamedInConfig, ".DS_Store", false},
		{"file_named_by_the_default_global_list", listInDefaultPlace, "sub/.DS_Store", false},
		{"file_the_global_list_does_not_name", listNamedInConfig, "notes.txt", true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			x := xfer1979New(t)
			row.setup(t, os.Getenv("HOME"))
			x.create(t)
			writeFile(t, x.copyDir, row.file, "content\n")

			changed, err := CheckChildCopy(context.Background(), x.source, x.copyDir, x.branch, x.base)
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if changed != row.changed {
				t.Errorf("changed = %t, want %t", changed, row.changed)
			}
		})
	}

	t.Run("commits_in_the_copy_carry_the_persons_name_and_email", func(t *testing.T) {
		x := xfer1979New(t)
		home := os.Getenv("HOME")
		writeFile(t, home, ".gitconfig", "[user]\n\tname = Person Example\n\temail = person@example.invalid\n")
		x.create(t)

		writeFile(t, x.copyDir, "c.txt", "c\n")
		git := func(args ...string) string {
			cmd := exec.Command("git", append([]string{"-C", x.copyDir}, args...)...)
			// Only the copy's own settings: no identity from the environment,
			// the person's global file or the system.
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		git("add", "--", "c.txt")
		git("commit", "-q", "-m", "helper work")
		if got, want := git("log", "-1", "--format=%an <%ae>"), "Person Example <person@example.invalid>"; got != want {
			t.Errorf("author = %q, want %q", got, want)
		}
	})
}
