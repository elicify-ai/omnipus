// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// The turn's own places: the installed programs and the document cache of its
// work folder. They live in the data folder, beside the work folder
// (environmentsetup.WorkdirPlaces), where the home guard refuses everything
// by default. HomeGuard.OwnPlaces re-admits exactly these folders for every
// tool, filled only by ResolveTurnFSPolicy, the way HomeGuard.SkillFolders
// re-admits loadable skill folders:
//
//   - the programs: bash may read and run them, never write; the file tools
//     and a preview's dev server may also change them (mayWriteOwnPrograms);
//   - their cache and temp folders and the document cache: also write.
//
// Another work folder's places stay refused; only the cross-workspace setup
// authority reads the programs of the workspaces it may read, and its bash may
// also read and run them. God Mode's kernel floor does not grant them, so
// there bash cannot open them (setupPrograms). Paths are
// compared after links are resolved, so a link in an own place that leads
// elsewhere is judged by the ordinary rules for where it leads.

// turnOwnPlaces returns the own places of workDir under home. A work folder
// that does not exist has none. A failure leaves them out (the guard then
// refuses them) and is logged, as an unresolved skill set is.
func turnOwnPlaces(home, workDir string) []fspolicy.AllowRoot {
	if home == "" || workDir == "" {
		return nil
	}
	places, err := environmentsetup.WorkdirPlaces(home, workDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logger.WarnCF("tools", "installed programs of the work folder are not reachable this turn",
				map[string]any{"work_dir": workDir, "error": err.Error()})
		}
		return nil
	}
	return []fspolicy.AllowRoot{
		{Path: places.Env, Writable: false},
		{Path: places.Cache, Writable: true},
		{Path: places.Tmp, Writable: true},
		{Path: places.DocumentCache, Writable: true},
	}
}

// mayWriteOwnPrograms reports whether the file tools and a preview's dev server
// may change the turn's own installed programs. They always could while the
// programs were part of the work folder, except in an agent's own home, where
// the folder that held them (.omnipus) is closed to every tool. The same
// condition still decides.
func mayWriteOwnPrograms(policy fspolicy.FSPolicy) bool {
	return !fspolicy.IsCarveOut(filepath.Join(policy.WorkDir, ".omnipus", "env"), policy)
}

// setupPrograms returns the programs installed for the workspaces that the
// cross-workspace setup authority may read, and nothing for any other turn. It
// is the list the file tools use: ResolveTurnFSPolicy put it in the home guard.
func setupPrograms(policy fspolicy.FSPolicy) []fspolicy.AllowRoot {
	root := filepath.Join(policy.HomeGuard.Home, filepath.FromSlash(fspolicy.InstalledProgramsRoot))
	var programs []fspolicy.AllowRoot
	for _, entry := range policy.HomeGuard.Allow {
		if entry.Writable || !fspolicy.CoversForGrant(root, entry.Path) {
			continue
		}
		if _, own := fspolicy.OwnPlaceFor(entry.Path, policy); !own {
			programs = append(programs, entry)
		}
	}
	return programs
}

// existingFolders returns the entries that are a folder now, not a link to one.
func existingFolders(entries []fspolicy.AllowRoot) []fspolicy.AllowRoot {
	var found []fspolicy.AllowRoot
	for _, entry := range entries {
		info, err := os.Lstat(entry.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.WarnCF("tools", "installed programs of another work folder are not reachable this turn",
				map[string]any{"path": entry.Path, "error": err.Error()})
		}
		if err == nil && info.IsDir() {
			found = append(found, entry)
		}
	}
	return found
}

// bashPlaceFor returns the turn's own place, or the programs open to its setup
// authority, that p lies in.
func bashPlaceFor(p string, policy fspolicy.FSPolicy) (place fspolicy.AllowRoot, own, found bool) {
	if place, own = fspolicy.OwnPlaceFor(p, policy); own {
		return place, true, true
	}
	for _, programs := range setupPrograms(policy) {
		if fspolicy.CoversForGrant(programs.Path, p) {
			return programs, false, true
		}
	}
	return fspolicy.AllowRoot{}, false, false
}

// insideBashPlace reports whether p lies in a place bashPlaceFor names both as
// written and after links are resolved.
func insideBashPlace(p string, policy fspolicy.FSPolicy) bool {
	if _, _, found := bashPlaceFor(p, policy); !found {
		return false
	}
	_, _, found := bashPlaceFor(resolvePreflightPath(p), policy)
	return found
}

// programsWriteRefusal refuses a command whose text shows a write into
// installed programs that the turn may read. "" means the text shows none.
//
// Reading and running installed programs takes many shapes (`source
// <env>/venv/bin/activate`, `PATH=<env>/bin:$PATH`, an interpreter's later
// argument), so this asks for a visible write instead of for a proven read.
// What the text cannot show, the kernel sandbox refuses: it grants the
// programs read and execute only.
func programsWriteRefusal(command string, policy fspolicy.FSPolicy) string {
	for _, target := range commandWriteTargets(command) {
		clean := filepath.Clean(target)
		for _, p := range []string{clean, resolvePreflightPath(clean)} {
			place, own, found := bashPlaceFor(p, policy)
			if !found || place.Writable {
				continue
			}
			owner := "this work folder"
			if !own {
				owner = "another work folder"
			}
			return fmt.Sprintf(
				"Command blocked: %q is inside the installed programs of %s (%s). bash may read and run "+
					"them but not change them. Install or change programs with environment_setup.",
				clean, owner, place.Path)
		}
	}
	return ""
}

// commandWriteTargets lists the absolute paths the command text shows as
// written: ClassifyPathOperations' writes, plus the destination of a copy,
// link or move whose sources are relative, which that classifier leaves out.
func commandWriteTargets(command string) []string {
	var targets []string
	for _, seg := range splitShellSegments(command) {
		ops, ok := classifySegmentPathOperations(seg)
		if !ok {
			continue
		}
		for _, op := range ops {
			if op.Access&fspolicy.PathGrantAccessWrite != 0 {
				targets = append(targets, op.Path)
			}
		}
		words, ok := tokenizeShellWords(seg)
		if !ok {
			continue
		}
		head, args := resolveShellHead(words)
		switch strings.ToLower(filepath.Base(head)) {
		case "cp", "ln", "install", "mv":
			if n := len(args); n > 0 && isAbsShellPath(args[n-1]) {
				targets = append(targets, args[n-1])
			}
		}
	}
	return targets
}

// prepareDevServer makes everything ready that a preview's dev server needs
// from its work folder: the folder for temporary files, with the environment
// entry that names it, and then the kernel policy, which grants that folder
// only when it exists. proxy is the egress proxy the dev server is pointed at
// (see devServerKernelPolicy).
func prepareDevServer(policy fspolicy.FSPolicy, proxy ...*sandbox.EgressProxy) ([]string, *sandbox.SandboxPolicy, error) {
	tempEnv, err := previewTempFolder(policy.WorkDir)
	if err != nil {
		return nil, nil, fmt.Errorf("the preview was not started: its folder for temporary files could not be prepared: %w", err)
	}
	kernelPolicy, err := devServerKernelPolicy(policy, proxy...)
	if err != nil {
		return nil, nil, fmt.Errorf("sandbox policy error: %w", err)
	}
	return tempEnv, kernelPolicy, nil
}

// previewTempFolder creates the folder for temporary files of a preview's dev
// server and returns the environment entry that names it. It is the folder the
// shell commands of the same work folder use, created by the same function, so
// a symlink on the way is refused. A TMPDIR of the gateway is the person's own
// value: the dev server inherits it, and nothing is added. A work folder that
// does not exist has no such folder.
func previewTempFolder(workDir string) ([]string, error) {
	dir, err := environmentsetup.EnsureDocumentCache(config.OmnipusHomeDir(), workDir)
	if errors.Is(err, fs.ErrNotExist) {
		logger.WarnCF("tools", "web_serve: no folder for temporary files, the work folder does not exist",
			map[string]any{"work_dir": workDir, "error": err.Error()})
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if os.Getenv("TMPDIR") != "" {
		return nil, nil
	}
	return []string{"TMPDIR=" + dir}, nil
}

// devServerKernelPolicy derives the kernel policy of a preview's dev server:
// the turn's own policy plus the places of its work folder that lie beside it,
// only of this work folder. The document cache is also the preview's folder for
// temporary files (previewTempFolder). Omnipus creates the folder before the
// preview starts; the preview process itself never creates it. A document cache
// that does not exist is left out. The result is nil where no per-turn policy
// is in force (sandbox.KernelPolicyForTurn).
//
// proxy is the egress proxy the dev server's environment points at; its
// listener port joins the ports the server may connect to, as for a bash
// command. Without a proxy, left out or nil, no port is added.
func devServerKernelPolicy(policy fspolicy.FSPolicy, proxy ...*sandbox.EgressProxy) (*sandbox.SandboxPolicy, error) {
	if _, enforced := sandbox.RegisteredTurnPolicyBase(); !enforced {
		return sandbox.KernelPolicyForTurn(policy)
	}
	home := config.OmnipusHomeDir()
	programs, err := environmentsetup.WorkdirEnvPaths(home, policy.WorkDir)
	if err != nil {
		return nil, fmt.Errorf("installed programs could not be resolved: %w", err)
	}
	// On purpose different from bash: a dev server may also write its programs.
	writePrograms := programs.WorkspacePrefix != "" && mayWriteOwnPrograms(policy)
	var roots []fspolicy.AllowRoot
	if programs.WorkspacePrefix != "" {
		roots = append(roots, fspolicy.AllowRoot{Path: programs.WorkspacePrefix, Writable: writePrograms})
	}
	// A work folder that does not exist has no document cache.
	places, err := environmentsetup.WorkdirPlaces(home, policy.WorkDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("document cache could not be resolved: %w", err)
	}
	if err == nil {
		info, statErr := os.Lstat(places.DocumentCache)
		if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
			return nil, fmt.Errorf("document cache could not be checked: %w", statErr)
		}
		if statErr == nil && info.IsDir() {
			roots = append(roots, fspolicy.AllowRoot{Path: places.DocumentCache, Writable: true})
		}
	}
	var network sandbox.TurnNetwork
	for _, p := range proxy {
		if network.EgressProxyPort, err = egressProxyListenerPort(p); err != nil {
			return nil, err
		}
	}
	derived, err := sandbox.KernelPolicyForTurnWithNetwork(policy, network, roots...)
	if err != nil || derived == nil {
		return nil, err
	}
	withPrograms := withOwnProgramRules(*derived, programs)
	if writePrograms {
		withPrograms.FilesystemRules = append(withPrograms.FilesystemRules, sandbox.PathRule{
			Path: filepath.Clean(programs.WorkspacePrefix), Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute,
		})
	}
	return &withPrograms, nil
}

// programsNoLinkRoot returns the no-link root for an installation folder: the
// folder above it. A root is itself opened as named, so the installation folder
// as its own root would be followed if it were a link. No installer can write
// in the folder above.
func programsNoLinkRoot(prefix string) string {
	return filepath.Dir(filepath.Clean(prefix))
}

// withOwnProgramRules adds the kernel rules of the work folder's installed
// programs to policy: read and execute on the programs, read and write on
// their cache and temp folders. No write right is taken from another rule:
// the programs are not inside any writable folder of the turn. The bash turn,
// a preview's dev server and God Mode's floor all get the programs from here;
// the floor is derived without the turn's own places, so the cache and temp
// folders are also opened in the closed folders here.
//
// No link is followed at or below the programs folder (programsNoLinkRoot): an
// install script may write anything in it, a link in place of its cache folder
// included, and the write rule for that folder must never follow one.
func withOwnProgramRules(policy sandbox.SandboxPolicy, rt environmentsetup.RuntimeEnv) sandbox.SandboxPolicy {
	rules := append([]sandbox.PathRule(nil), policy.FilesystemRules...)
	if rt.WorkspacePrefix != "" {
		rules = append(rules, sandbox.PathRule{Path: filepath.Clean(rt.WorkspacePrefix), Access: sandbox.AccessRead | sandbox.AccessExecute})
		policy.NoLinkRoots = append(append([]string(nil), policy.NoLinkRoots...), programsNoLinkRoot(rt.WorkspacePrefix))
	}
	for _, path := range rt.Writable {
		rules = append(rules, sandbox.PathRule{Path: filepath.Clean(path), Access: sandbox.AccessRead | sandbox.AccessWrite})
		policy.ClosedFolders = sandbox.OpenInClosedFolders(policy.ClosedFolders, fspolicy.AllowRoot{Path: path, Writable: true})
	}
	policy.FilesystemRules = rules
	return policy
}
