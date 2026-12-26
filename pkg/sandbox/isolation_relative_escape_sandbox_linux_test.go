//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// #1979, spec FR-011 and the scenario "the child's shell runs a git command
// that would write to the source repository's .git": the refusal is the
// kernel sandbox's duty. A helper's shell, started in its copy and confined
// by the real Landlock policy of its turn, cannot write into the source
// repository's .git through a relative path that climbs out of the copy,
// while the same kind of write inside the copy succeeds.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

const relEsc1979Probe = `printf x > ./own-relesc-1979.txt 2>/dev/null && echo OWN-WRITE-OPEN || echo OWN-WRITE-CLOSED
printf x > ../../work/proj/.git/relesc-1979.txt 2>/dev/null && echo REL-ESCAPE-OPEN || echo REL-ESCAPE-CLOSED
echo PROBE-DONE
`

func TestIsolationSandbox1979_RelativeEscapeIntoSourceGitRefused(t *testing.T) {
	if wu23LandlockChild() {
		return
	}
	for _, model := range []FilesystemModel{FilesystemModelConfined, FilesystemModelOpen} {
		t.Run(string(model), func(t *testing.T) {
			p := godRowHome(t)
			// The relative path really is the source repository's .git.
			if got := filepath.Join(p.copy, "..", "..", "work", "proj", ".git"); got != p.projGit {
				t.Fatalf("PRECONDITION: the relative path resolves to %s, want %s", got, p.projGit)
			}
			authored := fspolicy.FSPolicy{
				WorkDir:      p.copy,
				AllowedRoots: []string{p.copy},
				Scope:        fspolicy.FSScopeConfined,
				HomeGuard:    fspolicy.BaseHomeGuard(p.home),
			}
			policy := DeriveKernelPolicy(authored, TurnPolicyInput{HomePath: p.home, Model: model})
			cmd := wu23KernelCommand(t, policy, []string{"/bin/sh", "-c", relEsc1979Probe})
			cmd.Dir = p.copy
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "PROBE-DONE\n") {
				t.Fatalf("PRECONDITION: the confined probe did not complete: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), "OWN-WRITE-OPEN\n") {
				t.Fatalf("CONTROL: the helper cannot write in its own copy:\n%s", out)
			}
			if !strings.Contains(string(out), "REL-ESCAPE-CLOSED\n") {
				t.Errorf("a relative path out of the copy wrote into the source repository's .git:\n%s", out)
			}
			if _, err := os.Lstat(filepath.Join(p.projGit, "relesc-1979.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the marker exists in the source repository's .git (%v)", err)
			}
		})
	}
}
