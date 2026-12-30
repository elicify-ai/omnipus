package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func b6ControlSnapshot(t *testing.T, f *b6DeleteFixture) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, path := range f.otherFiles {
		info, err := os.Stat(path)
		// B6W-19, spec-b6-workspace.md line 235: all stages must match the target by ID only.
		require.NoError(t, err, "unrelated workspace artifact %s", path)
		if info.IsDir() {
			for p, data := range b6TreeBytes(t, path) {
				out[p] = data
			}
		} else {
			out[path] = string(b6Read(t, path))
		}
	}
	return out
}

func b6AssertControl(t *testing.T, f *b6DeleteFixture, before map[string]string) {
	t.Helper()
	// B6W-19, spec-b6-workspace.md line 235: another ID's records, files, sessions and mail state survive byte-for-byte.
	assert.Equal(t, before, b6ControlSnapshot(t, f))
	cfg := f.api.agentLoop.GetConfig()
	// B6W-19, spec-b6-workspace.md line 235: an unrelated binding is not removed or disabled by this cascade.
	assert.Equal(t, f.other, cfg.Channels["telegram."+f.other].WorkspaceID)
	// B6W-19, spec-b6-workspace.md line 235: another mailbox configuration is retained.
	assert.Equal(t, f.otherCred, cfg.Mailboxes["mia"][f.other].PasswordRef)
	got, err := f.api.credStore.Get(f.otherCred)
	// B6W-19, spec-b6-workspace.md line 235: exact-key removal must leave a different key readable.
	require.NoError(t, err)
	// B6W-19, spec-b6-workspace.md line 235: retained credential content must be unchanged, not an empty fallback.
	assert.Equal(t, "password-for-"+f.other, got)
	job, ok := f.api.cronService.Load().GetJob(f.otherJobID)
	// P5, spec-b6-workspace.md line 126: the unrelated job remains addressable by ID.
	assert.True(t, ok)
	// P5, spec-b6-workspace.md line 126: the retained job still belongs to the other workspace.
	assert.Equal(t, heartbeatJobName(f.other, "mia"), job.Name)
}

func b6AssertDeletedByID(t *testing.T, f *b6DeleteFixture) {
	t.Helper()
	for stage, path := range f.files {
		_, err := os.Lstat(path)
		// B6W-19, spec-b6-workspace.md line 235: verify every stage on disk, including session transcripts/statistics/uploads.
		assert.ErrorIs(t, err, os.ErrNotExist, "stage %s left %s", stage, path)
	}
	leftTasks := []string{}
	err := scanTasks(f.api.homePath, func(id string, task task.Task) {
		if task.WorkspaceID == f.id {
			leftTasks = append(leftTasks, id)
		}
	})
	// B6W-19, spec-b6-workspace.md line 235: a successful read-back must account for every target task.
	require.NoError(t, err)
	// B6W-19, spec-b6-workspace.md line 235: no task with the deleted workspace ID remains.
	assert.Empty(t, leftTasks)
	cfg := f.api.agentLoop.GetConfig()
	for key, ch := range cfg.Channels {
		// B6W-19, spec-b6-workspace.md line 235: no live channel may retain the deleted workspace binding.
		assert.NotEqual(t, f.id, ch.WorkspaceID, "live binding %s", key)
	}
	ch := cfg.Channels["telegram."+f.id]
	// B6W-19, spec-b6-workspace.md line 235: unbind clears the channel's identity as well as its workspace.
	assert.Nil(t, ch.Identity)
	// /workspace/logs/1094/spec-base.md line 486 preserves ordinary deletion;
	// /workspace/logs/1094/spec-b6-workspace.md line 235 reuses that cascade.
	// Characterization/inferred flag detail: require true -> false, not the fixture's old false -> false.
	assert.False(t, ch.Enabled)
	for agentID, boxes := range cfg.Mailboxes {
		// B6W-19, spec-b6-workspace.md line 235: verify every agent's mailbox entry by target ID.
		assert.NotContains(t, boxes, f.id, agentID)
	}
	var disk config.Config
	// B6W-19, spec-b6-workspace.md line 235: durable config must agree with live cleanup.
	require.NoError(t, json.Unmarshal(b6Read(t, f.api.configPath()), &disk))
	// B6W-19, spec-b6-workspace.md line 235: the binding is durably cleared, not only changed in memory.
	assert.Empty(t, disk.Channels["telegram."+f.id].WorkspaceID)
	// B6W-19, spec-b6-workspace.md line 235: mailbox removal is durable.
	assert.NotContains(t, disk.Mailboxes["mia"], f.id)

	store := credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
	// B6W-19, spec-b6-workspace.md line 235: reopen the real credential file to exclude in-memory-only success.
	require.NoError(t, store.UnlockWithKey(f.key))
	defer store.Close()
	_, err = store.Get(f.credential)
	var missing *credentials.NotFoundError
	// B6W-19, spec-b6-workspace.md line 235: only an exact not-found proves credential removal, not a generic error.
	if assert.ErrorAs(t, err, &missing) {
		// B6W-19, spec-b6-workspace.md line 235: the missing key must be the manifest key.
		assert.Equal(t, f.credential, missing.Name)
	}
	metas, err := f.api.agentLoop.GetSessionStore().ListSessions()
	// P5, spec-b6-workspace.md line 126: enumerate the real shared store after cleanup.
	require.NoError(t, err)
	for _, meta := range metas {
		ws, _, main := session.SplitMainSessionID(meta.ID)
		// B6W-19, spec-b6-workspace.md line 235: former members' mains must also be gone.
		assert.False(t, main && ws == f.id, "surviving main %s", meta.ID)
	}
	cs := cron.NewCronService(f.cronPath)
	// P5, spec-b6-workspace.md line 126: reload the persisted jobs instead of trusting the in-memory service.
	require.NoError(t, cs.Load())
	_, exists := cs.GetJob(f.jobID)
	// B6W-19, spec-b6-workspace.md line 235: the heartbeat job is durably gone by ID.
	assert.False(t, exists, "heartbeat job %s survived", f.jobID)
}

// Traces to: /workspace/logs/1094/spec-b6-workspace.md lines 126 (P5), 235 (B6W-19), 534 (B6T-12).
// Given two workspaces with real artifacts in each stage, deletion removes only the target.
func TestB6DeleteWorkspace(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprintf("FullDeleteVerifiedByID/%d_tasks_and_mains", count), func(t *testing.T) {
			f := newB6DeleteFixture(t, count)
			b6SettleSeedChats(t, f)
			before := b6ControlSnapshot(t, f)
			// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
			out, err := f.api.newPackageHost("alice", nil).Workspaces().DeleteWorkspace(context.Background(), f.id, "", f.manifest, nil)
			// B6W-19, spec-b6-workspace.md line 235: a successful full delete returns real removed counts.
			assert.NoError(t, err)
			// B6W-19, spec-b6-workspace.md line 235: this target existed, unlike a resumed absent-record call.
			assert.False(t, out.NotFound)
			// B6W-19, spec-b6-workspace.md line 235: different real task inputs require different counts (not hardcoded).
			assert.Equal(t, count, out.TasksRemoved)
			// [INFERRED] /workspace/logs/1094/spec-b6-workspace.md line 234 requires tasks/chats removed counts;
			// line 235 requires removed counts and removal of matching main sessions.
			// Interpret ChatsRemoved as one per deleted standing main session (not per transcript entry).
			// The field-to-unit mapping is not explicitly defined; also flagged in the test plan.
			assert.Equal(t, count, out.ChatsRemoved)
			b6AssertDeletedByID(t, f)
			b6AssertControl(t, f, before)
		})
	}
}

// Traces to: /workspace/logs/1094/spec-b6-workspace.md lines 126, 166 (RQ2), 191 (D6-12), 434–438, 534.
// Given a crash with the record and mailbox config already gone, both attempts use the original manifest.
func TestB6DeleteWorkspaceRecordGoneResumesManifest(t *testing.T) {
	f := newB6DeleteFixture(t, 2)
	b6SettleSeedChats(t, f)
	before := b6ControlSnapshot(t, f)
	manifest := append([]string(nil), f.manifest...)
	// D6-12, spec-b6-workspace.md line 191: stage the persisted crash boundary, not a mocked delete result.
	require.NoError(t, os.Remove(f.files["record"]))
	delete(f.api.agentLoop.GetConfig().Mailboxes["mia"], f.id)
	raw, err := json.Marshal(f.api.agentLoop.GetConfig())
	// B6-S-11c, spec-b6-workspace.md lines 434–438: mailbox config is already removed before credentials/private state.
	require.NoError(t, err)
	b6Write(t, f.api.configPath(), raw)
	oldRemove := removeAllFn
	blocked := false
	removeAllFn = func(path string) error {
		if path == f.files["folder"] {
			blocked = true
			return errors.New("b6 fixture: final directory removal interrupted")
		}
		return oldRemove(path)
	}
	t.Cleanup(func() { removeAllFn = oldRemove })
	// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
	w := f.api.newPackageHost("alice", nil).Workspaces()
	_, err = w.DeleteWorkspace(context.Background(), f.id, "", manifest, nil)
	// RQ2, spec-b6-workspace.md line 166: an unverifiable remaining stage is a typed incomplete result.
	assert.ErrorIs(t, err, omnpkg.ErrWorkspaceCleanupIncomplete)
	// B6W-19, spec-b6-workspace.md line 235: even an absent record must reach the remaining stages.
	assert.True(t, blocked, "the absent-record call never tried the remaining folder stage")
	// RQ2, spec-b6-workspace.md line 166: the failed folder remains for a second pass.
	assert.DirExists(t, f.files["folder"])
	removeAllFn = oldRemove
	_, err = w.DeleteWorkspace(context.Background(), f.id, "", manifest, nil)
	// RQ2, spec-b6-workspace.md line 166: second call finishes from the original cleanup manifest.
	assert.NoError(t, err)
	// D6-12, spec-b6-workspace.md line 191: the caller's immutable manifest is not rewritten or rederived.
	assert.Equal(t, f.manifest, manifest)
	b6AssertDeletedByID(t, f)
	b6AssertControl(t, f, before)
	out, err := w.DeleteWorkspace(context.Background(), f.id, "", manifest, nil)
	// RQ2, spec-b6-workspace.md line 166: further calls are idempotent.
	assert.NoError(t, err)
	// RQ2, spec-b6-workspace.md line 166: repeated cleanup does not invent removals.
	assert.Equal(t, omnpkg.WorkspaceDeleteOutcome{NotFound: true}, out)
}
