// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build linux

package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// A failed lookup during the root walk must never fall back to a plain open:
// the plain open follows links, so a lookup that fails once must end in an
// error, never in a handle reached through the link. The lookup is the
// replaceable package variable statRulePath, so the test can make exactly
// one lookup fail; with the lookup working again the same path is refused
// by the link class instead.

func TestRulePathOpener_FailedLookupNeverOpensThroughLink(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "elsewhere")
	root := filepath.Join(base, "work")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	inside := filepath.Join(root, "inside")
	if err := os.Symlink(target, inside); err != nil {
		t.Fatalf("fixture: %v", err)
	}

	opener, err := newRulePathOpener(SandboxPolicy{NoLinkRoots: []string{root}})
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	defer opener.close()

	previous := statRulePath
	calls := 0
	statRulePath = func(name string, st *unix.Stat_t) error {
		calls++
		if calls == 1 {
			// The search permission above the work folder is off for one
			// lookup only.
			return syscall.EACCES
		}
		return unix.Stat(name, st)
	}
	defer func() { statRulePath = previous }()

	fd, err := opener.open(inside)
	if fd != -1 || err == nil {
		t.Fatalf("Fails before the fix: a failed lookup during the root walk still opened the rule as a handle (fd=%d, err=%v); want an error instead of a handle", fd, err)
	}
	if calls < 1 {
		t.Fatalf("the replaceable lookup was never called; the root walk bypassed it")
	}

	// Control: with the lookup working again, the same path is refused for
	// the link itself, by the link class, never opened.
	fd2, err2 := opener.open(inside)
	if fd2 != -1 || !errors.Is(err2, errRulePathIsLink) {
		t.Fatalf("control: the link itself was not refused by its own class (fd=%d, err=%v)", fd2, err2)
	}
}
