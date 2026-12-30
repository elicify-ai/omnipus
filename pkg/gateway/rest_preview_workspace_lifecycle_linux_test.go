//go:build linux && s1seams

package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

const previewDeleteTestLimit = 5 * time.Second

func TestPreviewDeletion_StartAndDeleteDoNotDeadlock(t *testing.T) {
	api, _ := krbBoot(t, t.TempDir())
	require.NotNil(t, api.devServers, "use the actual boot workspace lookup")
	id := createWorkspaceViaAPI(t, api, "Concurrent preview delete", "")
	port := previewprocess.FreePort(t)
	inDelete := make(chan struct{})
	resumeDelete := make(chan bool, 1)
	abort := sync.OnceFunc(func() { close(resumeDelete) })
	defer abort()
	oldTasks := deleteWorkspaceTasksFn
	t.Cleanup(func() { deleteWorkspaceTasksFn = oldTasks })
	deleteWorkspaceTasksFn = func(home, target string) error {
		if target == id {
			// The actual Delete holds the workspace record lock here. Pause at
			// the task store boundary; leave the real lookup on the registry.
			close(inDelete)
			if !<-resumeDelete {
				return errors.New("test abandoned the paused Delete after a lock-order timeout")
			}
		}
		return oldTasks(home, target)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, workspaceDeleteURL(t, api, id), nil)
	deleted := make(chan struct{})
	go func() {
		api.handleWorkspaceDelete(w, r, id)
		close(deleted)
	}()
	awaitPreviewDeleteStep(t, inDelete, "Delete did not enter the task cascade while holding the workspace lock")

	type reservation struct {
		token string
		port  int32
		err   error
	}
	started := make(chan reservation, 1)
	go func() {
		token, chosen, err := api.devServers.ReserveWorkspaceStart("mia", id, port, port, port, 1)
		started <- reservation{token, chosen, err}
	}()
	select {
	case result := <-started:
		require.NoError(t, result.err)
		require.Equal(t, port, result.port)
		require.NotEmpty(t, result.token)
		// This reserve did not spawn. Give it back before allowing deletion
		// to settle, so this test isolates the lock order from child shutdown.
		api.devServers.ReleaseReservation(result.token)
	case <-time.After(previewDeleteTestLimit):
		// Release the workspace lock before Delete can wait on the registry
		// so both goroutines can unwind on a timeout.
		abort()
		awaitPreviewDeleteStep(t, deleted, "Delete did not unwind after the lock-order timeout")
		select {
		case result := <-started:
			if result.token != "" {
				api.devServers.ReleaseReservation(result.token)
			}
		case <-time.After(previewDeleteTestLimit):
			t.Error("reserve did not unwind after Delete released the workspace lock")
		}
		t.Fatal("preview reserve waited for the workspace lock held by Delete; the registry and workspace locks can deadlock")
	}
	resumeDelete <- true
	awaitPreviewDeleteStep(t, deleted, "workspace Delete did not finish after preview reserve completed")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.False(t, workspace.Exists(api.homePath, id))
	require.Zero(t, api.devServers.Count(), "no reservation may remain after Delete")
}

func TestPreviewStartup_RefusesAfterWorkspaceDeleted(t *testing.T) {
	api, _ := krbBoot(t, t.TempDir())
	id := createWorkspaceViaAPI(t, api, "Gone before preview reserve", "")
	deletePreviewWorkspace(t, api, id)
	port := previewprocess.FreePort(t)
	reg := api.devServers
	token, chosen, err := reg.ReserveWorkspaceStart("mia", id, port, port, port, 1)
	assert.ErrorIs(t, err, sandbox.ErrDevServerWorkspaceGone, "deleted workspace must be refused at reservation")
	assert.Empty(t, token)
	assert.Zero(t, chosen)
	assert.Zero(t, reg.Count(), "the refusal must not allocate a reservation")
	if token != "" {
		reg.ReleaseReservation(token)
	}

	// A stale turn can have an independent, still-accessible working folder.
	// Keep it real so a missing directory cannot mask the workspace check.
	work := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(work, "preview.sh"), []byte("exit 3\n"), 0o600))
	const command = "sh preview.sh"
	cfg := &config.Config{Gateway: config.GatewayConfig{PublicURL: "http://127.0.0.1"}}
	tool := tools.NewWebServeTool(work, "mia", func() *config.Config { return cfg }, agent.NewServedSubdirs(), reg,
		tools.WebServeDevConfig{PortRange: [2]int32{port, port}, MaxConcurrent: 2, Tier3Commands: []string{command}}, nil, nil, 60, 86400)
	ctx := tools.WithTurnWorkspaceDir(tools.WithWorkspaceID(tools.WithTranscriptSessionID(t.Context(), "late-preview"), id), work)
	result := tool.Execute(ctx, map[string]any{"path": ".", "command": command, "port": float64(port)})
	require.True(t, result.IsError)
	require.Equal(t, "I couldn’t start the preview because the workspace was deleted.", result.ForUser, "a late start needs the deleted-workspace card sentence")
	require.Zero(t, reg.Count())
}

func TestPreviewDeletion_PackageWorkspaceUndoStopsPreviewBeforeFolderRemoval(t *testing.T) {
	f := newB6DeleteFixture(t, 1)
	reg := workspacePreviewRegistry(t, f.api)
	_, port := startWorkspaceDeletePreview(t, f.api, reg, f.id, "preview-agent", "serve")
	dir := workspace.WorkspaceDir(f.api.homePath, f.id)
	duringStop := make(chan error, 2)
	reg.SetPreviewStopSignalHookForTest(func() error {
		_, err := os.Stat(dir)
		select {
		case duringStop <- err:
		default:
		}
		return nil // observe the real signal; do not replace it
	})
	out, err := f.api.newPackageHost("alice", nil).Workspaces().DeleteWorkspace(t.Context(), f.id, "", f.manifest, nil)
	require.NoError(t, err)
	require.False(t, out.NotFound)
	select {
	case err := <-duringStop:
		require.NoError(t, err, "import Undo must signal the preview while its workspace folder still exists")
	default:
		t.Fatal("import Undo never signalled the running preview")
	}
	require.NoDirExists(t, dir)
	require.NoError(t, previewprocess.BindError(port), "Undo must have freed the preview port")
}

func TestPreviewDeletion_PackageWorkspaceUndoWarnsWhenPreviewStopIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name       string
		incomplete bool
	}{
		{"complete", false},
		{"incomplete", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB8GatewayFixture(t, true)
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
				b8WorkspaceElement(t, "undo-preview-probe", "Undo Preview Probe", []string{}))
			b8UploadBundle(t, f, bundle)
			plan := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
			require.Equal(t, "add", string(b8Row(t, plan.Items, "workspace:undo-preview-probe").Action))
			got := b8Apply(t, f, f.first, "replace", plan.PlanDigest, nil)
			require.Equal(t, http.StatusOK, got.Code, "workspace import must apply: %s", got.Body)
			id := b8WorkspaceAddTarget(t, f)
			reg := workspacePreviewRegistry(t, f.api)
			// The working directory is separate so the fixture and log do not
			// change the imported workspace's fingerprint before person Undo.
			_, port := startWorkspaceDeletePreviewIn(t, reg, id, "preview-agent", "serve", t.TempDir())
			reg.SetPreviewStopSignalHookForTest(func() error { return unix.EPERM })
			reg.SetPreviewHardStopHookForTest(func() error { return unix.EPERM })
			dir := workspace.WorkspaceDir(f.api.homePath, id)
			if tc.incomplete {
				require.NotZero(t, os.Geteuid(), "the folder cleanup fixture needs ordinary filesystem permissions")
				info, err := os.Stat(dir)
				require.NoError(t, err)
				// Use the real filesystem refusal so retries cannot remove the
				// folder. Changing the mode does not change imported content.
				require.NoError(t, os.Chmod(dir, 0o500))
				t.Cleanup(func() { assert.NoError(t, os.Chmod(dir, info.Mode().Perm())) })
			}
			undone := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
			require.False(t, workspace.Exists(f.api.homePath, id), "a refused signal must not keep the deleted record")
			require.Zero(t, reg.Count(), "a refused signal must still revoke the link")
			require.ErrorIs(t, previewprocess.BindError(port), unix.EADDRINUSE, "the refused signal must leave the fixture running")
			const warning = "Workspace deleted, but a development preview is still running. End it on the computer running Omnipus."
			if tc.incomplete {
				require.Equal(t, http.StatusInternalServerError, undone.Code, "%s", undone.Body)
				require.DirExists(t, dir, "the independent folder cleanup fault must leave a real leftover")
				er := decodePackageErr(t, undone.Body)
				require.NotNil(t, er.Code)
				require.Equal(t, "import_rollback_incomplete", *er.Code)
				require.NotNil(t, er.Details)
				require.Equal(t, warning, (*er.Details)["reason"], "incomplete Undo must keep the preview stop warning")
				return
			}
			require.Equal(t, http.StatusOK, undone.Code, "%s", undone.Body)
			require.NoDirExists(t, dir)
			var answer gen.PackageImportUndoResult
			require.NoError(t, json.Unmarshal(undone.Body, &answer))
			require.NotNil(t, answer.Warnings, "complete Undo must return the warning")
			warnings := make(map[string]string)
			for _, w := range *answer.Warnings {
				warnings[w.Code] = w.Message
			}
			require.Equal(t, warning, warnings["workspace_preview_stop_unconfirmed"], "complete Undo must keep the preview stop warning")
		})
	}
}

func TestPreviewDeletion_WorkspaceDeleteWaitsForPendingStartStop(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	id := createWorkspaceViaAPI(t, api, "Delete during preview spawn", "")
	reg := workspacePreviewRegistry(t, api)
	port := previewprocess.FreePort(t)
	token, _, err := reg.ReserveWorkspaceStart("mia", id, port, port, port, 1)
	require.NoError(t, err)
	fixture := previewprocess.New(t, t.TempDir())
	work := filepath.Join(workspace.WorkspaceDir(api.homePath, id), "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	const body = "spawned but not confirmed"
	cmd := fixture.Command("serve", "PORT", "", body)
	child, log, err := sandbox.StartDevServerChild(cmd.Args, work, work, nil, port, sandbox.Limits{WorkspaceDir: work})
	require.NoError(t, err)
	t.Cleanup(log.Close)
	process := fixture.Ready("parent")
	previewprocess.RequireListening(t, port, body)
	// Revoke the public reservation before Delete. The launcher still owns
	// the unconfirmed child; now the observer can only see the start receipt,
	// not the short-lived stop receipt for a placeholder with no PID.
	require.True(t, reg.Unregister(token))
	require.False(t, reg.ConfirmStart(token, child, "fixture"), "the unconfirmed child must still be owned by its launcher")

	joined := make(chan struct{})
	reg.SetPreviewStopJoinObserverForTest(sync.OnceFunc(func() { close(joined) }))
	signalling := make(chan struct{})
	allow := make(chan struct{})
	releaseSignal := sync.OnceFunc(func() { close(allow) })
	announce := sync.OnceFunc(func() { close(signalling) })
	reg.SetPreviewStopSignalHookForTest(func() error {
		announce()
		<-allow
		return nil
	})
	stopWasStarted := false
	defer func() {
		releaseSignal()
		if !stopWasStarted {
			assert.NoError(t, reg.StopUntrackedChild(token, child), "release the fixture even if Delete failed to join")
		}
	}()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, workspaceDeleteURL(t, api, id), nil)
	deleted := make(chan struct{})
	go func() {
		api.handleWorkspaceDelete(w, r, id)
		close(deleted)
	}()
	select {
	case <-joined:
	case <-deleted:
		t.Fatal("workspace Delete returned without joining the pending preview start")
	case <-time.After(previewDeleteTestLimit):
		t.Fatal("workspace Delete did not join the pending preview start")
	}
	stopped := make(chan error, 1)
	stopWasStarted = true
	go func() { stopped <- reg.StopUntrackedChild(token, child) }()
	awaitPreviewDeleteStep(t, signalling, "the revoked start did not reach its real stop signal")
	select {
	case <-deleted:
		t.Fatal("workspace Delete returned while the pending child's stop signal was held")
	default:
	}
	require.DirExists(t, filepath.Dir(work), "the folder must stay until the pending stop finishes")
	require.False(t, process.Exited())
	releaseSignal()
	awaitPreviewDeleteStep(t, deleted, "workspace Delete stayed blocked after the pending stop completed")
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(previewDeleteTestLimit):
		t.Fatal("stopping the pending preview did not finish")
	}
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoDirExists(t, filepath.Dir(work))
	require.NoError(t, previewprocess.BindError(port), "Delete must not return before the pending start frees its port")
}

func awaitPreviewDeleteStep(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(previewDeleteTestLimit):
		t.Fatal(message)
	}
}
