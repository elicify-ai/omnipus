// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build linux

package sandbox

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The rule-path opener must never hand out a handle that was reached by
// following a link, and every kernel failure must map to a plain reason.
// A root that was missing when the opener was built stays closed even after
// the folder appears (with a link inside), and each failure kind gets its
// own plain text.

func TestRulePathOpener_MissingRootStaysClosed(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "work")
	target := filepath.Join(base, "elsewhere")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("fixture: %v", err)
	}

	// The root does not exist yet when the opener is built.
	opener, err := newRulePathOpener(SandboxPolicy{NoLinkRoots: []string{root}})
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	defer opener.close()

	// Now the folder appears, carrying a link that points out of the root.
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(root, "inside")); err != nil {
		t.Fatalf("fixture: %v", err)
	}

	cases := []struct {
		name string
		path string
	}{
		{"root itself", root},
		{"path below the root", filepath.Join(root, "inside")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fd, err := opener.open(tc.path)
			if fd != -1 || err == nil {
				t.Fatalf("Fails before the fix: a rule under a folder that was missing when the opener was built opened as a handle (fd=%d, err=%v); want no handle", fd, err)
			}
			// The caller, not open(), writes the log line — through
			// opener.skipped, exactly as the product's policy apply does.
			var logBuf bytes.Buffer
			previousLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
			classified := opener.skipped(tc.path, err)
			slog.SetDefault(previousLogger)
			if !classified {
				t.Fatalf("the caller could not classify the refusal of %q: %v", tc.path, err)
			}
			if !strings.Contains(logBuf.String(), tc.path) {
				t.Fatalf("no log line named the rule path %q; log:\n%s", tc.path, logBuf.String())
			}
		})
	}
}

func TestNoLinkOpenError_Messages(t *testing.T) {
	cases := []struct {
		name        string
		in          error
		wantClass   error  // plain class the mapped error must carry
		wantText    string // plain text the mapped error must contain
		absentClass error  // plain class the mapped error must NOT carry
	}{
		{"link", unix.ELOOP, errRulePathIsLink, "link", nil},
		{"missing call", unix.ENOSYS, errNoLinkOpenUnavailable, "openat2", nil},
		{"refused call", unix.EPERM, errNoLinkOpenUnavailable, "openat2", nil},
		{"moved folder", unix.EAGAIN, nil, "was being moved at the same moment. Run the command again", nil},
		{"missing folder", unix.ENOENT, unix.ENOENT, "", errNoLinkOpenUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := noLinkOpenError(tc.in)
			if got == nil {
				t.Fatalf("noLinkOpenError(%v) returned nil, want an error", tc.in)
			}
			if tc.wantClass != nil && !errors.Is(got, tc.wantClass) {
				t.Fatalf("Fails before the fix: noLinkOpenError(%v) does not carry the plain class for this case: %v", tc.in, got)
			}
			if tc.wantText != "" && !strings.Contains(got.Error(), tc.wantText) {
				t.Fatalf("Fails before the fix: noLinkOpenError(%v) misses the plain reason %q; got: %v", tc.in, tc.wantText, got)
			}
			if tc.absentClass != nil && errors.Is(got, tc.absentClass) {
				t.Fatalf("noLinkOpenError(%v) must keep the plain missing-folder error, not rewrite it: %v", tc.in, got)
			}
		})
	}
}
