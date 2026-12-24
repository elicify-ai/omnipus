//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-032: a read of the helper's copy must finish inside its 10-second
// limit however many files the helper changed. A git process per changed file
// breaks that on a slower machine, so the number of git processes one read
// starts must not grow with the number of changed files: the goal's "has
// anything changed?" look and the verifier's diff are each counted with 10
// and with 1,000 changed files.
//
// Uses the fixture of isolation_copy_manyfiles_1979_test.go.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
)

// gitCount1979Slack is how many more git processes the larger read may start,
// for steps that batch their input.
const gitCount1979Slack = 5

// gitCount1979Record puts a git first on PATH that writes one line per start
// and then runs the real git. It returns a function that runs one read and
// reports the git processes it started, with those that read one blob.
func gitCount1979Record(t *testing.T) func(t *testing.T, read func()) (total, oneBlob int) {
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
	return func(t *testing.T, read func()) (total, oneBlob int) {
		t.Helper()
		if werr := os.WriteFile(log, nil, 0o644); werr != nil {
			t.Fatal(werr)
		}
		read()
		data, rerr := os.ReadFile(log)
		if rerr != nil {
			t.Fatal(rerr)
		}
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			if line == "" {
				continue
			}
			total++
			if strings.Contains(line, "cat-file blob ") {
				oneBlob++
			}
		}
		if total == 0 {
			t.Fatal("PRECONDITION: the read started no recorded git, so the count proves nothing")
		}
		return total, oneBlob
	}
}

func TestIsolationCopyGitCount1979_DoesNotGrowWithChangedFiles(t *testing.T) {
	f, childID, iso := manyFiles1979Copy(t)
	count := gitCount1979Record(t)
	reads := []struct {
		name string
		read func(t *testing.T)
	}{
		{"goal_look", func(t *testing.T) {
			if _, err := f.al.reminderScopedDiff(childID, geRow17WSID); err != nil {
				t.Errorf("the goal look must read the copy, got: %v", err)
			}
		}},
		{"verifier_diff", func(t *testing.T) {
			diff, err := gitevidence.DiffCopySinceBase(
				context.Background(), iso.SourceRepo, iso.Path, iso.BaseCommit, f.al.copyDiffSecretCheck())
			if err != nil || diff.Evidence == nil || diff.Evidence.Total == 0 {
				t.Errorf("the verifier diff must list the differences, got error %v", err)
			}
		}},
	}

	resetGoalTriggerStateForTest()
	t.Cleanup(resetGoalTriggerStateForTest)
	few, fewBlob := map[string]int{}, map[string]int{}
	manyFiles1979Change(t, iso.Path, 10)
	for _, r := range reads {
		few[r.name], fewBlob[r.name] = count(t, func() { r.read(t) })
	}
	manyFiles1979Change(t, iso.Path, manyFiles1979Count)
	for _, r := range reads {
		t.Run(r.name, func(t *testing.T) {
			many, manyBlob := count(t, func() { r.read(t) })
			t.Logf("git processes: %d with 10 changed files (%d read one blob), %d with %d changed files (%d read one blob)",
				few[r.name], fewBlob[r.name], many, manyFiles1979Count, manyBlob)
			if many > few[r.name]+gitCount1979Slack {
				t.Errorf("git processes grew from %d to %d when the changed files grew from 10 to %d; "+
					"they must not grow with the number of changed files (FR-032)",
					few[r.name], many, manyFiles1979Count)
			}
		})
	}
}
