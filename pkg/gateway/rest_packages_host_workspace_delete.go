package gateway

// rest_packages_host_workspace_delete.go — DeleteWorkspace of the package
// import's WorkspaceAccess (epic #1094 B6, B6W-19, D6-12, RQ2; base U2h,
// I41). It runs the existing workspace delete stages in place, with the
// import actor, and then verifies every stage by ID. A stage that left
// something is named in an error wrapping omnpkg.ErrWorkspaceCleanupIncomplete,
// so the Undo item is never reported done while data remains.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Names of the delete stages in a cleanup-incomplete error, one per stage,
// in the cascade's order (B6W-19). They are the words the person and the
// audit read; a stage is named only when its own artifact is left.
const (
	leftRecord            = "record"
	leftTasks             = "tasks"
	leftChannelBinding    = "channel binding"
	leftMainSession       = "main session"
	leftSessionTranscript = "session transcript"
	leftSessionStatistics = "session statistics"
	leftSessionUpload     = "session upload"
	leftHeartbeatJob      = "heartbeat job"
	leftMailboxConfig     = "mailbox configuration"
	leftManifestCred      = "manifest credential"
	leftPrivateMailState  = "private mail state"
	leftMailWatcherState  = "mail watcher state"
	leftBrowserProfile    = "browser profile"
	leftMountStore        = "mount store"
	leftDelegationStore   = "delegation store"
	leftMedia             = "media"
	leftWorkspaceFolder   = "workspace folder"
	leftWorkspacePlaces   = "installed programs or document cache"
)

// Cleanup manifest line prefixes (D6-12): written once before any delete
// stage, never re-derived.
const (
	manifestAgentPrefix   = "agent:"
	manifestMailboxPrefix = "mailbox:"
)

// deleteTargets is what the cascade will remove, read before the first
// stage: the counts of the outcome and the by-ID addresses the verification
// needs after the stages ran (a removed mail pair identity can no longer be
// read afterwards).
type deleteTargets struct {
	tasks       int
	mains       []string
	mailAgents  []string          // manifest agents plus agents with a bound mailbox
	pairIDs     map[string]string // mail agent -> private mail cache pair ID
	credentials []string          // exact credential keys to remove
}

// deleteWorkspace is DeleteWorkspace on a running gateway (a is not nil).
func (w *packageWorkspaceAccess) deleteWorkspace(ctx context.Context, a *restAPI, id, expectedRevision string, manifest []string, guard *omnpkg.UndoGuard) (omnpkg.WorkspaceDeleteOutcome, error) {
	var out omnpkg.WorkspaceDeleteOutcome
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !validWorkspaceID(id) {
		return out, fmt.Errorf("%w: %q", workspace.ErrInvalidWorkspaceID, id)
	}
	targets, err := readDeleteTargets(a, id, manifest)
	if err != nil {
		return out, fmt.Errorf("workspace import: delete %s: %w", id, err)
	}
	rd := &restAPIHandleWorkspaceDelete{a: a, id: id, actor: w.actor, expectedRevision: expectedRevision}
	present, err := deleteRecordStage(ctx, rd, guard)
	if err != nil {
		return out, err
	}
	if !present {
		// RQ2: the record is gone (an earlier call removed it, or a crash
		// stopped after it). The hard stages run again by ID; the others
		// follow below exactly as for a present record.
		out.NotFound = true
		rd.ws = storedWorkspace{ID: id}
		if err = deleteWorkspaceTasksFn(a.homePath, id); err != nil {
			return out, fmt.Errorf("workspace import: delete %s: tasks: %w", id, err)
		}
		if _, err = unbindWorkspaceChannelsFn(a, id); err != nil {
			return out, fmt.Errorf("workspace import: delete %s: channel bindings: %w", id, err)
		}
	}
	rd.releaseRuntimeResources()
	if rd.previewStopWarning != "" && w.onDeleteWarning != nil {
		w.onDeleteWarning("Workspace deleted, but " + rd.previewStopWarning)
	}
	removeManifestMailState(a, id, targets)
	rd.removeBrowserAndStores()
	if _, statErr := os.Lstat(workspace.WorkspaceDir(a.homePath, id)); statErr == nil {
		rd.removeMediaAndDirectory()
	} else {
		rd.removeProgramsAndCache() // a retry after the folder itself went
	}
	left, err := verifyWorkspaceDeleted(a, id, targets)
	if err != nil {
		return out, fmt.Errorf("workspace import: verify delete of %s: %w", id, err)
	}
	if rd.loginsRemoveFailed {
		left = append(left, "saved website logins")
	}
	if len(left) == 1 && left[0] == leftWorkspacePlaces {
		return out, fmt.Errorf("%w: workspace %s: %w", omnpkg.ErrWorkspaceCleanupIncomplete, id, environmentsetup.ErrPlacesRemain)
	}
	if len(left) > 0 {
		return out, fmt.Errorf("%w: workspace %s left: %s", omnpkg.ErrWorkspaceCleanupIncomplete, id, strings.Join(left, ", "))
	}
	out.TasksRemoved = targets.tasks
	out.ChatsRemoved = len(targets.mains)
	return out, nil
}

// deleteRecordStage runs removeRecord (tasks, channel unbind, record, under
// one LockID hold, after the guard) when the record exists. It reports
// whether the record was there.
func deleteRecordStage(ctx context.Context, rd *restAPIHandleWorkspaceDelete, guard *omnpkg.UndoGuard) (bool, error) {
	a, id := rd.a, rd.id
	st, err := workspace.ReadState(a.homePath, id)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("workspace import: delete %s: read record: %w", id, err)
	}
	// The stage's own state-only check gets the revision just read: the
	// import's combined revision and the guard are checked inside the hold
	// (checkBeforeRemoval), never by this state-only comparison.
	target := "/api/v1/workspaces/" + url.PathEscape(id) + "?revision=" + url.QueryEscape(st.Revision)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return false, fmt.Errorf("workspace import: delete %s: %w", id, err)
	}
	rec := newDeleteRecorder()
	rd.w, rd.r = rec, req
	if !rd.removeRecord(guard) {
		rd.ws.ID = id
		return true, nil
	}
	switch {
	case rd.guardErr != nil:
		return true, rd.guardErr
	case rec.code == http.StatusNotFound:
		return false, nil // removed between the read and the hold
	case rec.code == http.StatusConflict && guard != nil:
		// Ruling 108 Q1: under a person-undo guard every mismatch is a
		// change since approval, never a plain revision error.
		return true, &omnpkg.PartChangedError{Part: "ws:record"}
	}
	return true, fmt.Errorf("workspace import: delete %s: record stage answered %d: %s", id, rec.code, strings.TrimSpace(rec.body.String()))
}

// checkBeforeRemoval is the import's check inside removeRecord's LockID
// hold (base U2h). Ordinary deletes (no guard, no expected revision) pass.
func (rd *restAPIHandleWorkspaceDelete) checkBeforeRemoval(guard *omnpkg.UndoGuard) error {
	if guard != nil {
		return rd.checkUndoGuard(guard)
	}
	if rd.expectedRevision == "" {
		return nil
	}
	st, err := workspace.ReadImportStateLocked(rd.a.homePath, rd.id)
	if err != nil {
		return fmt.Errorf("workspace import: delete %s: %w", rd.id, err)
	}
	if st.Combined != rd.expectedRevision {
		return fmt.Errorf("%w: current revision %s", workspace.ErrRevisionConflict, st.Combined)
	}
	return nil
}

// checkUndoGuard compares the whole delete footprint with what the person
// approved and marks every part before the first destructive step (U2a,
// U2f, U2h; CA ruling 111). It runs inside removeRecord's LockID hold, so
// it reads with workspaceFootprintLocked, the function behind
// WorkspaceFootprint and so behind the workspace kind's Changed. A changed
// part is a *omnpkg.PartChangedError and nothing is removed; a failed Mark
// also removes nothing.
func (rd *restAPIHandleWorkspaceDelete) checkUndoGuard(guard *omnpkg.UndoGuard) error {
	live, err := workspaceFootprintLocked(rd.a, rd.id, nil)
	if err != nil {
		return fmt.Errorf("workspace import: undo guard for %s: %w", rd.id, err)
	}
	if err := omnpkg.CheckUndoParts(guard.Approved, guard.Marks, live, nil); err != nil {
		return err
	}
	if guard.Mark == nil {
		return fmt.Errorf("workspace import: undo guard for %s: no mark function", rd.id)
	}
	if err := guard.Mark(footprintAllAbsent(guard.Approved, live)); err != nil {
		return fmt.Errorf("workspace import: undo guard for %s: mark: %w", rd.id, err)
	}
	return nil
}

// readDeleteTargets reads the by-ID addresses and counts before any stage.
func readDeleteTargets(a *restAPI, id string, manifest []string) (deleteTargets, error) {
	t := deleteTargets{pairIDs: map[string]string{}}
	if err := scanTasks(a.homePath, func(_ string, tk task.Task) {
		if taskInWorkspace(tk, id) {
			t.tasks++
		}
	}); err != nil {
		return t, fmt.Errorf("scan tasks: %w", err)
	}
	if store := sessionStoreOf(a); store != nil {
		metas, err := store.ListSessions()
		if err != nil {
			return t, fmt.Errorf("list sessions: %w", err)
		}
		for _, m := range metas {
			if m != nil && mainSessionOfWorkspace(m.ID, id) {
				t.mains = append(t.mains, m.ID)
			}
		}
	}
	agents := map[string]bool{}
	for _, line := range manifest {
		switch {
		case strings.HasPrefix(line, manifestAgentPrefix):
			agents[strings.TrimPrefix(line, manifestAgentPrefix)] = true
		case strings.HasPrefix(line, manifestMailboxPrefix):
			t.credentials = appendUnique(t.credentials, strings.TrimPrefix(line, manifestMailboxPrefix))
		}
	}
	if cfg := configOf(a); cfg != nil {
		for agentID, boxes := range cfg.Mailboxes {
			if mailboxBoundToWorkspace(boxes, id) {
				agents[agentID] = true
				t.credentials = appendUnique(t.credentials, mailboxCredKey(agentID, id))
			}
		}
	}
	for agentID := range agents {
		if strings.TrimSpace(agentID) == "" {
			continue
		}
		t.mailAgents = append(t.mailAgents, agentID)
		pairID, ok, err := existingMailPairID(a.homePath, agentID, id)
		if err != nil {
			return t, err
		}
		if ok {
			t.pairIDs[agentID] = pairID
		}
	}
	return t, nil
}

// existingMailPairID reads the private mail pair ID of (agent, workspace)
// without minting one when there is none.
func existingMailPairID(home, agentID, id string) (string, bool, error) {
	path, err := config.MailPairIdentityPath(home, agentID, id)
	if err != nil {
		return "", false, fmt.Errorf("mail pair identity: %w", err)
	}
	if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	} else if err != nil {
		return "", false, fmt.Errorf("mail pair identity: %w", err)
	}
	ident, err := config.LoadOrMintMailPairIdentity(home, agentID, id)
	if err != nil {
		return "", false, fmt.Errorf("mail pair identity: %w", err)
	}
	return ident.PairID, true, nil
}

// removeManifestMailState removes what the mailbox stage cannot reach once
// the mailbox configuration is gone (B6-S-11c, D6-12): every manifest
// credential by its exact key, and each mail pair's private state. Both are
// best-effort here; the verification names anything left.
func removeManifestMailState(a *restAPI, id string, t deleteTargets) {
	for _, key := range t.credentials {
		if err := a.removeStoredCredential(key); err != nil {
			logsafeWarn("workspace import: delete: manifest credential removal failed",
				"workspace_id", id, "error_type", fmt.Sprintf("%T", err))
		}
	}
	for _, agentID := range t.mailAgents {
		if _, ok := t.pairIDs[agentID]; ok {
			if _, statErr := os.Lstat(mailPairIdentityFile(a.homePath, agentID, id)); statErr == nil {
				a.runMailboxRemovalCascade(agentID, id)
				continue
			}
			if err := removeMailCacheSubtree(a.homePath, t.pairIDs[agentID]); err != nil {
				logsafeWarn("workspace import: delete: private mail state removal failed",
					"workspace_id", id, "agent_id", agentID, "error", err)
			}
		}
		if err := removePrivateFile(mailWatcherStatePath(a.homePath, agentID, id)); err != nil {
			logsafeWarn("workspace import: delete: mail watcher state removal failed",
				"workspace_id", id, "agent_id", agentID, "error", err)
		}
	}
}

// verifyWorkspaceDeleted reads every stage back by ID and returns the names
// of the stages that left something, in cascade order. A nested artifact is
// named by its own stage only (media inside the workspace folder is media).
func verifyWorkspaceDeleted(a *restAPI, id string, t deleteTargets) ([]string, error) {
	var left []string
	var leftPaths []string
	add := func(name, path string) {
		for _, have := range left {
			if have == name {
				return
			}
		}
		left = append(left, name)
		if path != "" {
			leftPaths = append(leftPaths, path)
		}
	}
	exists := func(path string) (bool, error) {
		_, err := os.Lstat(path)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	check := func(name, path string) error {
		ok, err := exists(path)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if ok {
			add(name, path)
		}
		return nil
	}

	if err := check(leftRecord, filepath.Join(a.homePath, "workspaces", id+".json")); err != nil {
		return nil, err
	}
	tasksLeft := false
	if err := scanTasks(a.homePath, func(_ string, tk task.Task) {
		if taskInWorkspace(tk, id) {
			tasksLeft = true
		}
	}); err != nil {
		return nil, fmt.Errorf("%s: %w", leftTasks, err)
	}
	if tasksLeft {
		add(leftTasks, "")
	}
	cfg := configOf(a)
	if cfg != nil {
		for _, inst := range cfg.Channels {
			if channelBoundToWorkspace(inst, id) {
				add(leftChannelBinding, "")
			}
		}
	}
	if err := verifyMainSessions(a, id, t, add, exists); err != nil {
		return nil, err
	}
	if cs := a.cronService.Load(); cs != nil {
		for _, j := range cs.ListJobs(true) {
			if heartbeatJobOfWorkspace(j.Name, id) {
				add(leftHeartbeatJob, "")
			}
		}
	}
	if cfg != nil {
		for _, boxes := range cfg.Mailboxes {
			if mailboxBoundToWorkspace(boxes, id) {
				add(leftMailboxConfig, "")
			}
		}
	}
	for _, key := range t.credentials {
		if !credentialGone(a, key) {
			add(leftManifestCred, "")
		}
	}
	for _, agentID := range t.mailAgents {
		if pairID, ok := t.pairIDs[agentID]; ok {
			if err := check(leftPrivateMailState, filepath.Join(a.homePath, mailCacheDirName, pairID)); err != nil {
				return nil, err
			}
		}
		if err := check(leftMailWatcherState, mailWatcherStatePath(a.homePath, agentID, id)); err != nil {
			return nil, err
		}
	}
	if pool := browserPoolFor(a); pool != nil {
		if key, err := browser.ParseBrowsingKeyString("ws:" + id); err == nil {
			if dir, derr := pool.ProfileDirFor(key); derr == nil {
				if err := check(leftBrowserProfile, dir); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, s := range []struct {
		name string
		path func(home, id string) (string, error)
	}{{leftMountStore, workspace.MountStorePath}, {leftDelegationStore, workspace.DelegationStorePath}} {
		path, err := s.path(a.homePath, id)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.name, err)
		}
		if err := check(s.name, path); err != nil {
			return nil, err
		}
	}
	folder := workspace.WorkspaceDir(a.homePath, id)
	if err := check(leftMedia, filepath.Join(folder, "media")); err != nil {
		return nil, err
	}
	ok, err := exists(folder)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", leftWorkspaceFolder, err)
	}
	if ok && !holdsAny(folder, leftPaths) {
		add(leftWorkspaceFolder, folder)
	}
	places, err := environmentsetup.RemainingWorkdirPlaces(a.homePath, environmentsetup.WorkspaceKey(id))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", leftWorkspacePlaces, err)
	}
	for _, path := range places {
		add(leftWorkspacePlaces, path)
	}
	return left, nil
}

// verifyMainSessions checks the workspace's standing main sessions in the
// shared store, then the parts DeleteSession removes for each session the
// cascade saw: its transcript, statistics and uploads.
func verifyMainSessions(a *restAPI, id string, t deleteTargets, add func(string, string), exists func(string) (bool, error)) error {
	store := sessionStoreOf(a)
	if store == nil {
		return nil
	}
	metas, err := store.ListSessions()
	if err != nil {
		return fmt.Errorf("%s: %w", leftMainSession, err)
	}
	listed := map[string]bool{}
	for _, m := range metas {
		if m != nil && mainSessionOfWorkspace(m.ID, id) {
			listed[m.ID] = true
			add(leftMainSession, filepath.Join(store.BaseDir(), m.ID))
		}
	}
	for _, sid := range t.mains {
		if !listed[sid] {
			for _, part := range []struct{ name, file string }{
				{leftSessionTranscript, "transcript.jsonl"},
				{leftSessionStatistics, "stats.json"},
			} {
				ok, err := exists(filepath.Join(store.BaseDir(), sid, part.file))
				if err != nil {
					return fmt.Errorf("%s: %w", part.name, err)
				}
				if ok {
					add(part.name, filepath.Join(store.BaseDir(), sid, part.file))
				}
			}
		}
		up := filepath.Join(a.homePath, "uploads", sid)
		ok, err := exists(up)
		if err != nil {
			return fmt.Errorf("%s: %w", leftSessionUpload, err)
		}
		if ok {
			add(leftSessionUpload, up)
		}
	}
	return nil
}

// credentialGone reports whether key is provably absent: only a typed
// not-found answer counts. A locked or unreadable store is not proof.
func credentialGone(a *restAPI, key string) bool {
	store := a.credStore
	if store == nil {
		return false
	}
	_, err := store.Get(key)
	var missing *credentials.NotFoundError
	return errors.As(err, &missing)
}

// holdsAny reports whether one of paths lies inside dir.
func holdsAny(dir string, paths []string) bool {
	prefix := filepath.Clean(dir) + string(filepath.Separator)
	for _, p := range paths {
		if strings.HasPrefix(filepath.Clean(p), prefix) {
			return true
		}
	}
	return false
}

func mailWatcherStatePath(home, agentID, id string) string {
	return filepath.Join(home, mailWatchDirName, mailWatcherStateFileName(agentID, id))
}

func mailPairIdentityFile(home, agentID, id string) string {
	path, err := config.MailPairIdentityPath(home, agentID, id)
	if err != nil {
		return ""
	}
	return path
}

func sessionStoreOf(a *restAPI) *session.UnifiedStore {
	if a == nil || a.agentLoop == nil {
		return nil
	}
	return a.agentLoop.GetSessionStore()
}

func configOf(a *restAPI) *config.Config {
	if a == nil || a.agentLoop == nil {
		return nil
	}
	return a.agentLoop.GetConfig()
}

func appendUnique(list []string, s string) []string {
	if strings.TrimSpace(s) == "" {
		return list
	}
	for _, have := range list {
		if have == s {
			return list
		}
	}
	return append(list, s)
}

// deleteRecorder is the response writer the delete stages answer into when
// the import runs them; DeleteWorkspace maps its status to an error.
type deleteRecorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func newDeleteRecorder() *deleteRecorder {
	return &deleteRecorder{header: http.Header{}, code: http.StatusOK}
}

func (r *deleteRecorder) Header() http.Header         { return r.header }
func (r *deleteRecorder) WriteHeader(code int)        { r.code = code }
func (r *deleteRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }
