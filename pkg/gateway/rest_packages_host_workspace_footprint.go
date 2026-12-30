package gateway

// rest_packages_host_workspace_footprint.go — the person-undo footprint of a
// workspace (epic #1094 B6, D6-12, B6W-19; base U2b/I39, U2g/I40, U2h; CA
// ruling 111). One read-only function lists everything the delete cascade of
// DeleteWorkspace removes, found with the same matchers as its stages
// (workspace_delete_matchers.go). It serves the decide pass (workspace
// Changed), the baseline after AfterCommit and the guard inside removeRecord.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Footprint part prefixes (CA ruling 111, the interface comment of
// omnpkg.WorkspaceAccess.WorkspaceFootprint).
const (
	partWorkspaceRecord       = "ws:record"
	partWorkspaceInstructions = "ws:instructions"
	partFilePrefix            = "file:"
	partTaskPrefix            = "task:"
	partBindingPrefix         = "binding:"
	partCronPrefix            = "cron:"
	partSessionPrefix         = omnpkg.WorkspaceSessionPart
	partMailboxPrefix         = "mailbox:"
	partCredentialPrefix      = "cred:"
	partMailStatePrefix       = "mailstate:"
	partBrowserProfile        = "browser:profile"
	partMountPrefix           = "mount:"
	partDelegationPrefix      = "delegation:"
	partMediaPrefix           = "media:"
)

// Names inside workspaces/<id>/ that have their own part: AGENT.md is
// ws:instructions, media/ is one media part per top-level entry.
const (
	workspaceInstructionsFile = "AGENT.md"
	workspaceMediaDir         = "media"
)

// WorkspaceFootprint returns the whole delete footprint of workspace id
// (CA ruling 111). It takes LockID(id) for the read; the guard inside
// removeRecord, which already holds it, reads with workspaceFootprintLocked.
// The boot Host (no running services) answers ErrNeedsRunningGateway.
func (w *packageWorkspaceAccess) WorkspaceFootprint(ctx context.Context, id string, manifest []string) (omnpkg.UndoParts, error) {
	d := w.deps()
	if err := d.needsRunning(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validWorkspaceID(id) {
		return nil, fmt.Errorf("%w: %q", workspace.ErrInvalidWorkspaceID, id)
	}
	unlock := workspace.LockID(id)
	defer unlock()
	return workspaceFootprintLocked(d.api, id, manifest)
}

// workspaceFootprintLocked reads the footprint while the caller holds
// LockID(id). A part whose store holds nothing for the workspace is absent
// from the map. A store that cannot be read is an error: a check that
// cannot be answered keeps the workspace (U2).
func workspaceFootprintLocked(a *restAPI, id string, manifest []string) (omnpkg.UndoParts, error) {
	parts := omnpkg.UndoParts{}
	targets, err := readDeleteTargets(a, id, manifest)
	if err != nil {
		return nil, fmt.Errorf("workspace footprint %s: %w", id, err)
	}
	for _, step := range []func(*restAPI, string, deleteTargets, omnpkg.UndoParts) error{
		footprintRecord,
		footprintFolder,
		footprintTasks,
		footprintBindings,
		footprintCron,
		footprintSessions,
		footprintMail,
		footprintBrowserAndStores,
	} {
		if err := step(a, id, targets, parts); err != nil {
			return nil, fmt.Errorf("workspace footprint %s: %w", id, err)
		}
	}
	return parts, nil
}

// footprintRecord: ws:record is the state revision (record and graph,
// RevisionForState); ws:instructions the revision of AGENT.md.
func footprintRecord(a *restAPI, id string, _ deleteTargets, parts omnpkg.UndoParts) error {
	st, err := workspace.ReadStateLocked(a.homePath, id)
	recordPresent := err == nil
	switch {
	case recordPresent:
		parts[partWorkspaceRecord] = st.Revision
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("record: %w", err)
	}
	instrPresent := true
	if _, statErr := os.Lstat(filepath.Join(workspace.WorkspaceDir(a.homePath, id), workspaceInstructionsFile)); statErr != nil {
		if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("instructions: %w", statErr)
		}
		instrPresent = false
	}
	if !recordPresent && !instrPresent {
		return nil
	}
	instr, err := workspace.ReadInstructionsForManagement(a.homePath, id)
	if err != nil {
		return fmt.Errorf("instructions: %w", err)
	}
	parts[partWorkspaceInstructions] = workspace.RevisionForInstructions(instr)
	return nil
}

// footprintFolder: file:<name> per top-level entry of workspaces/<id>/ and
// media:<name> per top-level entry of its media folder, each hashed as a
// tree; the work tree has one part per file instead (CA ruling 149 Q4).
func footprintFolder(a *restAPI, id string, _ deleteTargets, parts omnpkg.UndoParts) error {
	folder := workspace.WorkspaceDir(a.homePath, id)
	if err := footprintTopLevel(folder, partFilePrefix, parts, workspaceInstructionsFile, workspaceMediaDir, workspaceWorkDir); err != nil {
		return fmt.Errorf("workspace folder: %w", err)
	}
	// Keep the full tree hash; only its part name is scoped so that a
	// removed memory folder is own progress for this workspace alone.
	const memoryFolder = partFilePrefix + ".omnipus"
	if hash, ok := parts[memoryFolder]; ok {
		delete(parts, memoryFolder)
		parts[omnpkg.WorkspaceMemoryFolderPart(id)] = hash
	}
	if err := footprintWorkTree(filepath.Join(folder, workspaceWorkDir), id, parts); err != nil {
		return fmt.Errorf("work folder: %w", err)
	}
	if err := footprintTopLevel(filepath.Join(folder, workspaceMediaDir), partMediaPrefix, parts); err != nil {
		return fmt.Errorf("media: %w", err)
	}
	return nil
}

// workspaceWorkDir is the work tree the work-file and knowledge kinds write
// into (workspaces/<id>/work/).
const workspaceWorkDir = "work"

// footprintWorkTree adds one part per file of the work tree, named and
// hashed exactly as the work-file and knowledge kinds name and mark their
// files (omnpkg.WorkPart, omnpkg.WorkFileHash; CA ruling 149 Q4), so their
// undo's marks are own progress for the workspace guard. Folders have no
// part (the kinds remove the folders they made without a mark). An entry
// that is neither a folder nor a regular file (a link, a device) gets a
// part from its kind and link text, never followed. A non-folder work entry
// is one part named for the work folder itself. Absent: no parts.
func footprintWorkTree(dir, id string, parts omnpkg.UndoParts) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		sum, ok, herr := treeHash(dir)
		if herr != nil {
			return herr
		}
		if ok {
			parts[partFilePrefix+workspaceWorkDir] = sum
		}
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		sum, ok, err := omnpkg.WorkFileHash(root, rel)
		if err != nil {
			return err
		}
		if !ok {
			target, _ := os.Readlink(p)
			sum = "nonregular:" + strconv.FormatUint(uint64(d.Type()), 8) + ":" + target
		}
		parts[omnpkg.WorkPart(id, rel)] = sum
		return nil
	})
}

// footprintTopLevel adds prefix+name per entry of dir (absent dir: none),
// skipping the names in skip.
func footprintTopLevel(dir, prefix string, parts omnpkg.UndoParts, skip ...string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if slices.Contains(skip, e.Name()) {
			continue
		}
		sum, ok, err := treeHash(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		if ok {
			parts[prefix+e.Name()] = sum
		}
	}
	return nil
}

// footprintTasks: task:<id> per install-wide task of the workspace.
func footprintTasks(a *restAPI, id string, _ deleteTargets, parts omnpkg.UndoParts) error {
	var hashErr error
	err := scanTasks(a.homePath, func(taskID string, t task.Task) {
		if hashErr != nil || !taskInWorkspace(t, id) {
			return
		}
		sum, err := jsonHash(t)
		if err != nil {
			hashErr = err
			return
		}
		parts[partTaskPrefix+taskID] = sum
	})
	if err = errors.Join(err, hashErr); err != nil {
		return fmt.Errorf("tasks: %w", err)
	}
	return nil
}

// footprintBindings: binding:<channel key> per channel instance bound to
// the workspace.
func footprintBindings(a *restAPI, id string, _ deleteTargets, parts omnpkg.UndoParts) error {
	cfg := configOf(a)
	if cfg == nil {
		return nil
	}
	for key, inst := range cfg.Channels {
		if !channelBoundToWorkspace(inst, id) {
			continue
		}
		sum, err := jsonHash(inst)
		if err != nil {
			return fmt.Errorf("channel binding %s: %w", key, err)
		}
		parts[partBindingPrefix+key] = sum
	}
	return nil
}

// footprintCron: cron:<job id> per heartbeat job of the workspace. The run
// state is left out: a scheduled run is not an edit of the job.
func footprintCron(a *restAPI, id string, _ deleteTargets, parts omnpkg.UndoParts) error {
	cs := a.cronService.Load()
	if cs == nil {
		return nil
	}
	for _, j := range cs.ListJobs(true) {
		if !heartbeatJobOfWorkspace(j.Name, id) {
			continue
		}
		j.State = cron.CronJobState{}
		sum, err := jsonHash(j)
		if err != nil {
			return fmt.Errorf("heartbeat job %s: %w", j.ID, err)
		}
		parts[partCronPrefix+j.ID] = sum
	}
	return nil
}

// footprintSessions: session:<id> per standing main session of the
// workspace, its folder (transcript, statistics) and its uploads hashed as
// one tree, as DeleteSession removes them.
func footprintSessions(a *restAPI, _ string, t deleteTargets, parts omnpkg.UndoParts) error {
	store := sessionStoreOf(a)
	if store == nil {
		return nil
	}
	for _, sid := range t.mains {
		sum, ok, err := treesHash(filepath.Join(store.BaseDir(), sid), filepath.Join(a.homePath, "uploads", sid))
		if err != nil {
			return fmt.Errorf("main session %s: %w", sid, err)
		}
		if ok {
			parts[partSessionPrefix+sid] = sum
		}
	}
	return nil
}

// footprintMail: mailbox:<agent> per mailbox entry bound to the workspace,
// cred:<key> per credential key of the cascade (name and presence only,
// never the value; BASE-05), mailstate:<agent> per agent's private mail
// cache and watcher state.
func footprintMail(a *restAPI, id string, t deleteTargets, parts omnpkg.UndoParts) error {
	if cfg := configOf(a); cfg != nil {
		for agentID, boxes := range cfg.Mailboxes {
			if !mailboxBoundToWorkspace(boxes, id) {
				continue
			}
			sum, err := jsonHash(boxes[id])
			if err != nil {
				return fmt.Errorf("mailbox configuration %s: %w", agentID, err)
			}
			parts[partMailboxPrefix+agentID] = sum
		}
	}
	for _, key := range t.credentials {
		present, err := credentialPresent(a, key)
		if err != nil {
			return fmt.Errorf("credential %s: %w", key, err)
		}
		parts[partCredentialPrefix+key] = stringHash(key + "\x00" + strconv.FormatBool(present))
	}
	for _, agentID := range t.mailAgents {
		cache := ""
		if pairID, ok := t.pairIDs[agentID]; ok {
			cache = filepath.Join(a.homePath, mailCacheDirName, pairID)
		}
		sum, ok, err := treesHash(cache, mailWatcherStatePath(a.homePath, agentID, id))
		if err != nil {
			return fmt.Errorf("private mail state %s: %w", agentID, err)
		}
		if ok {
			parts[partMailStatePrefix+agentID] = sum
		}
	}
	return nil
}

// footprintBrowserAndStores: browser:profile, mount:<id> and
// delegation:<id>, each present only when its file or folder exists.
func footprintBrowserAndStores(a *restAPI, id string, _ deleteTargets, parts omnpkg.UndoParts) error {
	if pool := browserPoolFor(a); pool != nil {
		if key, err := browser.ParseBrowsingKeyString("ws:" + id); err == nil {
			if dir, derr := pool.ProfileDirFor(key); derr == nil {
				sum, ok, err := treeHash(dir)
				if err != nil {
					return fmt.Errorf("browser profile: %w", err)
				}
				if ok {
					parts[partBrowserProfile] = sum
				}
			}
		}
	}
	for _, s := range []struct {
		prefix string
		path   func(home, id string) (string, error)
	}{{partMountPrefix, workspace.MountStorePath}, {partDelegationPrefix, workspace.DelegationStorePath}} {
		path, err := s.path(a.homePath, id)
		if err != nil {
			return err
		}
		sum, ok, err := treeHash(path)
		if err != nil {
			return fmt.Errorf("%s store: %w", s.prefix, err)
		}
		if ok {
			parts[s.prefix+id] = sum
		}
	}
	return nil
}

// credentialPresent answers whether key is stored: a typed not-found is
// absent; any other error cannot be answered.
func credentialPresent(a *restAPI, key string) (bool, error) {
	if a.credStore == nil {
		return false, errors.New("credential store not available")
	}
	_, err := a.credStore.Get(key)
	var missing *credentials.NotFoundError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &missing):
		return false, nil
	}
	return false, err
}

// treesHash hashes several roots as one part (labelled by position); ok is
// false when none of them exists. An empty root is skipped.
func treesHash(roots ...string) (string, bool, error) {
	h := sha256.New()
	found := false
	for i, root := range roots {
		if root == "" {
			continue
		}
		sum, ok, err := treeHash(root)
		if err != nil {
			return "", false, err
		}
		if ok {
			found = true
			fmt.Fprintf(h, "%d\x00%s\n", i, sum)
		}
	}
	if !found {
		return "", false, nil
	}
	return hex.EncodeToString(h.Sum(nil)), true, nil
}

// treeHash is the SHA-256 over the sorted (path, type and mode, size,
// content SHA-256 or link target) of root and everything below it, never
// following a link. ok is false when root does not exist.
func treeHash(root string) (string, bool, error) {
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		content := ""
		switch {
		case info.Mode().IsRegular():
			content, err = fileHash(p)
		case info.Mode()&fs.ModeSymlink != 0:
			content, err = os.Readlink(p)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%o\x00%d\x00%s\n", filepath.ToSlash(rel), uint32(info.Mode()), info.Size(), content)
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return hex.EncodeToString(h.Sum(nil)), true, nil
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func jsonHash(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return stringHash(string(b)), nil
}

func stringHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// footprintAllAbsent is the guard's marks before the cascade removes every
// part: each approved or live part ends absent (UndoEndAbsent).
func footprintAllAbsent(approved, live omnpkg.UndoParts) map[string]string {
	ends := make(map[string]string, len(approved)+len(live))
	for k := range approved {
		ends[k] = omnpkg.UndoEndAbsent
	}
	for k := range live {
		ends[k] = omnpkg.UndoEndAbsent
	}
	return ends
}
