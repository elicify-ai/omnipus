// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// errRulePathIsLink reports a rule path that leads through a link below a
// no-link root. The path gets no rule; the command still runs.
var errRulePathIsLink = errors.New("the path is a link or leads through one, and links are not followed there")

// errNoLinkOpenUnavailable stops the command: without openat2 the rule could
// only be opened by following links. The text reaches the user.
var errNoLinkOpenUnavailable = errors.New("this command was not started: this system does not let Omnipus open the command's folders safely. " +
	"Update the container software or allow the openat2 system call, then run it again")

// errNoLinkOpenBusy stops the command after the kernel kept reporting that a
// folder on the way was moving. The text reaches the user.
var errNoLinkOpenBusy = errors.New("this command was not started: a folder it needs was being moved at the same moment. " +
	"Run the command again")

// errRulePathLookup stops the command: a folder on the way to a rule path
// could not be checked, so it is unknown whether links may be followed there.
// The text reaches the user.
var errRulePathLookup = errors.New("this command was not started: a folder needed for its access rules could not be checked. " +
	"Run the command again")

// statRulePath looks at one folder on the way to a rule path. Tests replace it.
var statRulePath = unix.Stat

// noLinkOpenAttempts bounds the retries when the kernel reports that a folder
// moved while the path was being resolved (EAGAIN).
const noLinkOpenAttempts = 4

type fileIdentity struct{ dev, ino uint64 }

type noLinkRoot struct {
	id fileIdentity
	fd int
}

// rulePathOpener opens the paths of one policy's filesystem rules. A path
// below one of the policy's NoLinkRoots is opened from that folder's handle
// without following any link; every other path is opened as named.
//
// Roots are recognized by file identity rather than by text, because the same
// folder reaches the rule list in several spellings (the data folder as
// declared, the working folder symlink-resolved).
type rulePathOpener struct {
	dataFolder, dataFolderReal string
	roots                      []noLinkRoot
	rootPaths                  []string // every root, in the form anchor returns
	missingRoots               []string // the roots that did not exist when the opener was made
	callPaths                  []string // opened for this command by name
	logged                     map[string]struct{}
}

// newRulePathOpener opens the policy's no-link roots. A root that does not
// exist is remembered: nothing at or below it is opened, even if the folder is
// back a moment later. Close the opener after the last rule was added.
func newRulePathOpener(policy SandboxPolicy) (*rulePathOpener, error) {
	o := &rulePathOpener{dataFolder: policy.DataFolder, dataFolderReal: policy.DataFolderReal, callPaths: policy.CallPaths}
	for _, path := range policy.NoLinkRoots {
		anchored, err := o.anchor(path)
		if err != nil {
			o.close()
			return nil, err
		}
		o.rootPaths = append(o.rootPaths, anchored)
		fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) {
			o.missingRoots = append(o.missingRoots, anchored)
			continue
		}
		if err != nil {
			o.close()
			return nil, fmt.Errorf("open folder %q: %w", path, err)
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			closeRuleFd(fd, path)
			o.close()
			return nil, fmt.Errorf("inspect folder %q: %w", path, err)
		}
		o.roots = append(o.roots, noLinkRoot{id: identityOf(&st), fd: fd})
	}
	return o, nil
}

// skipped reports whether err only means that path gets no rule, and records
// the reason. A link is always recorded, a missing path only at or below a
// no-link root or if it was opened for this command by name: ordinary system
// paths are missing on many machines.
func (o *rulePathOpener) skipped(path string, err error) bool {
	switch {
	case errors.Is(err, errRulePathIsLink):
		o.logOnce(path, errRulePathIsLink.Error())
	case errors.Is(err, unix.ENOENT):
		anchored, anchorErr := o.anchor(path)
		if (anchorErr == nil && underAny(anchored, o.rootPaths)) || slices.Contains(o.callPaths, filepath.Clean(path)) {
			o.logOnce(path, "the path does not exist")
		}
	default:
		return false
	}
	return true
}

// logOnce records why a path got no rule. Several rules can expand to the same
// path; one line per path and command is enough.
func (o *rulePathOpener) logOnce(path, reason string) {
	if _, done := o.logged[path]; done {
		return
	}
	if o.logged == nil {
		o.logged = map[string]struct{}{}
	}
	o.logged[path] = struct{}{}
	slog.Info("sandbox: no access rule for this path", "path", path, "reason", reason)
}

func underAny(path string, roots []string) bool {
	for _, root := range roots {
		if pathIsUnder(path, root) {
			return true
		}
	}
	return false
}

func (o *rulePathOpener) close() {
	for _, root := range o.roots {
		closeRuleFd(root.fd, "no-link root")
	}
	o.roots = nil
}

// anchor returns path cleaned, with the declared data folder replaced by its
// real path as known at start. The data folder is an anchor of its own: its
// rules are opened from there, whatever root lies above it. Matched by text
// only, so no link elsewhere can stand in for it.
func (o *rulePathOpener) anchor(path string) (string, error) {
	clean := filepath.Clean(path)
	if o.dataFolder == "" || !pathIsUnder(clean, o.dataFolder) {
		return clean, nil
	}
	rel, err := filepath.Rel(o.dataFolder, clean)
	if err != nil {
		return "", fmt.Errorf("locate %q in the data folder: %w", path, err)
	}
	return filepath.Join(o.dataFolderReal, rel), nil
}

// open returns an O_PATH handle for path; the caller closes it. The ordinary
// open, which follows links, is reached only after every folder on the way was
// looked at and none of them is a no-link root.
func (o *rulePathOpener) open(path string) (int, error) {
	clean, err := o.anchor(path)
	if err != nil {
		return -1, err
	}
	if underAny(clean, o.missingRoots) {
		return -1, unix.ENOENT
	}
	start := "/"
	if o.dataFolderReal != "" && pathIsUnder(clean, o.dataFolderReal) {
		start = o.dataFolderReal
	}
	root, rel, found, err := o.outermostRoot(start, clean)
	if err != nil {
		return -1, err
	}
	if found {
		return openBelowNoLinks(root.fd, rel)
	}
	return unix.Open(clean, unix.O_PATH|unix.O_CLOEXEC, 0)
}

// outermostRoot walks from start down to path and returns the first folder
// that is a no-link root, with the rest of the path relative to it. The first
// match counts: a root inside another root is itself reached without
// following links. The walk stops there, so nothing below a root is looked up
// by name. A folder that cannot be looked at is an error, never "no root".
func (o *rulePathOpener) outermostRoot(start, path string) (root noLinkRoot, rel string, found bool, err error) {
	if len(o.roots) == 0 || !filepath.IsAbs(path) {
		return noLinkRoot{}, "", false, nil
	}
	rest := strings.Trim(strings.TrimPrefix(path, start), "/")
	current := start
	for {
		var st unix.Stat_t
		if err := statRulePath(current, &st); err != nil {
			if errors.Is(err, unix.ENOENT) {
				return noLinkRoot{}, "", false, err
			}
			return noLinkRoot{}, "", false, fmt.Errorf("%w (%q: %w)", errRulePathLookup, current, err)
		}
		id := identityOf(&st)
		for _, root := range o.roots {
			if root.id == id {
				if rest == "" {
					rest = "."
				}
				return root, rest, true, nil
			}
		}
		if rest == "" {
			return noLinkRoot{}, "", false, nil
		}
		var next string
		next, rest, _ = strings.Cut(rest, "/")
		current = filepath.Join(current, next)
	}
}

// openBelowNoLinks opens rel below rootFd in one kernel call that refuses any
// link on the way, the last part included. There is deliberately no fallback
// to a call that follows links.
func openBelowNoLinks(rootFd int, rel string) (int, error) {
	how := unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH,
	}
	var err error
	for range noLinkOpenAttempts {
		var fd int
		fd, err = unix.Openat2(rootFd, rel, &how)
		if err == nil {
			return fd, nil
		}
		if !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EINTR) {
			break
		}
	}
	return -1, noLinkOpenError(err)
}

// noLinkOpenError sorts a failed openat2: a link on the way means no rule, a
// missing or refused system call, or a folder that kept moving, means the
// command must not start. Everything else stays the plain error (ENOENT is the
// usual "folder missing").
func noLinkOpenError(err error) error {
	switch {
	case errors.Is(err, unix.ELOOP):
		return errRulePathIsLink
	case errors.Is(err, unix.ENOSYS), errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w (%w)", errNoLinkOpenUnavailable, err)
	case errors.Is(err, unix.EAGAIN):
		return fmt.Errorf("%w (%w)", errNoLinkOpenBusy, err)
	default:
		return err
	}
}

func identityOf(st *unix.Stat_t) fileIdentity {
	return fileIdentity{dev: uint64(st.Dev), ino: st.Ino} //nolint:unconvert // Dev is 32 bits wide on some Linux targets.
}

func closeRuleFd(fd int, path string) {
	if err := unix.Close(fd); err != nil {
		slog.Debug("Landlock: failed to close path fd", "path", path, "error", err)
	}
}
