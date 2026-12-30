package gateway

// Traces to: /workspace/logs/1094/spec-b6-workspace.md lines 126, 191, 235, 534.
// This fixture uses real stores. No delete implementation is supplied by tests.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/media/library"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

var b6DeleteFixtureNumber atomic.Uint64

type b6DeleteFixture struct {
	api         *restAPI
	id, other   string
	manifest    []string
	files       map[string]string
	otherFiles  map[string]string
	mainIDs     []string
	chatIDs     []string
	jobID       string
	otherJobID  string
	cronPath    string
	credential  string
	otherCred   string
	key         []byte
	stateRev    string
	combinedRev string
}

func b6Write(t *testing.T, path string, data []byte) {
	t.Helper()
	// B6W-19, spec-b6-workspace.md line 235: every tested stage has real persisted data.
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	// B6W-19, spec-b6-workspace.md line 235: write failures must not produce empty fixtures.
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

func b6Read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	// B6W-19, spec-b6-workspace.md line 235: read back the actual persisted artifact.
	require.NoError(t, err, "read fixture %s", path)
	return data
}

func newB6DeleteFixture(t *testing.T, count int) *b6DeleteFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	// Use the real boot layout: agents.defaults.workspace is home/workspace,
	// not home itself (the shared store derives its home from its parent).
	initialCfg := &config.Config{
		Version: config.CurrentVersion,
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}, List: u1Roster()},
		// The delete's browser stage reads the running loop's browser pool,
		// and the loop builds that pool only with the browser family on —
		// "off means off" builds none. This fixture runs with it on; no
		// Chrome is started, the pool only resolves the profile directory.
		Tools: config.ToolsConfig{Browser: config.BrowserToolConfig{ToolConfig: config.ToolConfig{Enabled: true}}},
	}
	seedAgentEntities(t, home, initialCfg.Agents.List)
	al := mustAgentLoop(t, initialCfg, bus.NewMessageBus(), &restMockProvider{})
	env := &u1Env{api: &restAPI{agentLoop: al, homePath: home}, home: home}
	// D6-12, spec-b6-workspace.md line 191: sessions and uploads must share the SAME installation home.
	require.Equal(t, filepath.Join(home, "sessions"), env.store(t).BaseDir(), "fixture must use the real shared store, not a second store above the gateway home")
	id := fmt.Sprintf("b6-delete-%d", b6DeleteFixtureNumber.Add(1))
	f := &b6DeleteFixture{api: env.api, id: id, other: id + "-other", key: bytes.Repeat([]byte{0x42}, 32)}
	f.files, f.otherFiles = map[string]string{}, map[string]string{}
	f.credential = mailboxCredKey("mia", f.id)
	f.otherCred = mailboxCredKey("mia", f.other)
	f.api.credStore = credentials.NewStore(filepath.Join(env.home, "credentials.json"))
	// B6W-19, spec-b6-workspace.md line 235: use the real encrypted credential store.
	require.NoError(t, f.api.credStore.UnlockWithKey(f.key))
	t.Cleanup(f.api.credStore.Close)

	cfg := f.api.agentLoop.GetConfig()
	cfg.Version = config.CurrentVersion
	cfg.Channels = map[string]config.ChannelInstanceConfig{}
	cfg.Mailboxes = config.MailboxesConfig{"mia": {}}
	f.cronPath = filepath.Join(env.home, "cron", "jobs.json")
	cs := cron.NewCronService(f.cronPath)
	f.api.cronService.Store(cs)

	for _, ws := range []string{f.id, f.other} {
		paths := f.files
		cred := f.credential
		if ws == f.other {
			paths, cred = f.otherFiles, f.otherCred
		}
		env.seedWorkspace(t, ws, false, "mia")
		paths["record"] = filepath.Join(env.home, "workspaces", ws+".json")
		paths["folder"] = workspace.WorkspaceDir(env.home, ws)
		paths["instructions"] = filepath.Join(paths["folder"], "AGENT.md")
		b6Write(t, paths["instructions"], []byte("Instructions for "+ws))
		paths["work_files"] = filepath.Join(paths["folder"], "work", "notes.txt")
		b6Write(t, paths["work_files"], []byte("work for "+ws))
		paths["shared_memory"] = filepath.Join(paths["folder"], "shared_memory", "notes.md")
		b6Write(t, paths["shared_memory"], []byte("memory for "+ws))
		paths["tasks"] = filepath.Join(env.home, "tasks", ws+"-task-0.json")
		for i := 0; i < count; i++ {
			writeTaskFile(t, env.home, fmt.Sprintf("%s-task-%d", ws, i), ws, "inbox")
		}
		cfg.Channels["telegram."+ws] = config.ChannelInstanceConfig{
			Type: "telegram", Enabled: true, WorkspaceID: ws, Identity: &config.ChannelIdentity{Kind: "agent", ID: "mia"},
		}
		// /workspace/logs/1094/spec-base.md line 486; /workspace/logs/1094/spec-b6-workspace.md line 235;
		// CHECK F3: exercise ordinary unbind with a truly enabled channel, not false -> false.
		require.True(t, cfg.Channels["telegram."+ws].Enabled, "fixture channel must start enabled")
		cfg.Mailboxes["mia"][ws] = config.MailboxConfig{WorkspaceID: ws, PasswordRef: cred}
		// B6W-19, spec-b6-workspace.md line 235: mailbox credentials must really exist before delete.
		require.NoError(t, f.api.credStore.Set(cred, "password-for-"+ws))
		ident, err := config.LoadOrMintMailPairIdentity(env.home, "mia", ws)
		// B6W-19, spec-b6-workspace.md line 235: private mail state belongs to this exact pair.
		require.NoError(t, err)
		paths["private_mail_state"] = filepath.Join(env.home, "mail-cache", ident.PairID, "folders.enc")
		b6Write(t, paths["private_mail_state"], []byte("private mail for "+ws))
		paths["mail_watcher_state"] = filepath.Join(env.home, "email-watch", mailWatcherStateFileName("mia", ws))
		b6Write(t, paths["mail_watcher_state"], []byte("{}"))

		pool := f.api.agentLoop.BrowserPool()
		// B6W-19, spec-b6-workspace.md line 235: a nil pool must not silently omit the browser stage.
		require.NotNil(t, pool, "BLOCKED: fixture cannot reach the running loop's browser pool")
		key, err := browser.ParseBrowsingKeyString("ws:" + ws)
		// B6W-19, spec-b6-workspace.md line 235: resolve the real by-ID browser key.
		require.NoError(t, err)
		profile, err := pool.ProfileDirFor(key)
		// B6W-19, spec-b6-workspace.md line 235: verify the pool's actual directory, not a guessed path.
		require.NoError(t, err)
		paths["browser_profile"] = profile
		b6Write(t, filepath.Join(profile, "Default", "Cookies"), []byte("cookies for "+ws))

		paths["mount_store"], err = workspace.MountStorePath(env.home, ws)
		// B6W-19, spec-b6-workspace.md line 235: address the real out-of-folder mount store.
		require.NoError(t, err)
		b6Write(t, paths["mount_store"], []byte(fmt.Sprintf(`{"workspace_id":%q,"mounts":[]}`, ws)))
		paths["delegation_store"], err = workspace.DelegationStorePath(env.home, ws)
		// B6W-19, spec-b6-workspace.md line 235: address the real out-of-folder delegation store.
		require.NoError(t, err)
		unlock := workspace.LockID(ws)
		err = workspace.SaveDelegation(env.home, ws, []workspace.DelegationEdge{{FromAgent: "mia", ToAgent: "mia"}})
		unlock()
		// B6W-19, spec-b6-workspace.md line 235: persist a nonempty graph so omission is detectable.
		require.NoError(t, err)
		lib, err := library.New(env.home, ws)
		// B6W-19, spec-b6-workspace.md line 235: seed the real workspace media library.
		require.NoError(t, err)
		_, _, err = lib.UploadFixture("note.txt", bytes.NewBufferString("media for "+ws))
		// B6W-19, spec-b6-workspace.md line 235: upload real bytes and a real manifest.
		require.NoError(t, err)
		paths["media"] = lib.Path()

		every := int64(time.Hour / time.Millisecond)
		job, err := cs.AddJobFull(cron.JobSpec{Name: heartbeatJobName(ws, "mia"), AgentID: "mia", Schedule: cron.CronSchedule{Kind: "every", EveryMS: &every}})
		// P5, spec-b6-workspace.md line 126: a real ID-addressed heartbeat exists.
		require.NoError(t, err)
		if ws == f.id {
			f.jobID = job.ID
		} else {
			f.otherJobID = job.ID
		}
		for i, agentID := range []string{"mia", "jim"}[:count] {
			meta, err := env.store(t).GetOrCreateMainSession(ws, agentID)
			// B6W-19, spec-b6-workspace.md line 235: real shared mains, including jim outside today's team.
			require.NoError(t, err)
			err = env.store(t).AppendTranscriptStrict(meta.ID, session.TranscriptEntry{ID: "b6-message", Role: "user", AgentID: agentID, Content: "message for " + ws, Timestamp: time.Now().UTC(), Tokens: 7})
			// D6-12, spec-b6-workspace.md line 191: deletion includes transcript and statistics.
			require.NoError(t, err)
			// D6-12, spec-b6-workspace.md line 191: make the statistics durable before snapshotting.
			require.NoError(t, env.store(t).FlushSessionStats(meta.ID))
			transcript, err := env.store(t).ReadTranscript(meta.ID)
			// D6-12, spec-b6-workspace.md line 191: prove the session has real persisted content before testing its deletion.
			require.NoError(t, err)
			// D6-12, spec-b6-workspace.md line 191: an empty/no-op transcript writer is not a valid cascade fixture.
			require.Len(t, transcript, 1)
			// D6-12, spec-b6-workspace.md line 191: verify this exact workspace's message, not merely a metadata directory.
			require.Equal(t, "message for "+ws, transcript[0].Content)
			persisted, err := env.store(t).GetMeta(meta.ID)
			// D6-12, spec-b6-workspace.md line 191: read statistics through the actual shared store.
			require.NoError(t, err)
			// D6-12, spec-b6-workspace.md line 191: the statistics are nonempty real work that must be deleted.
			require.Equal(t, 7, persisted.Stats.TokensTotal)
			paths[fmt.Sprintf("main_session_%d", i)] = filepath.Join(env.store(t).BaseDir(), meta.ID)
			paths[fmt.Sprintf("uploads_%d", i)] = filepath.Join(env.home, "uploads", meta.ID)
			b6Write(t, filepath.Join(paths[fmt.Sprintf("uploads_%d", i)], "attachment.txt"), []byte("upload for "+ws))
			if ws == f.id {
				f.mainIDs = append(f.mainIDs, meta.ID)
			}
			f.chatIDs = append(f.chatIDs, meta.ID)
		}
	}
	raw, err := json.Marshal(cfg)
	// B6W-19, spec-b6-workspace.md line 235: seed live and durable configuration consistently.
	require.NoError(t, err)
	b6Write(t, filepath.Join(env.home, "config.json"), raw)
	state, err := workspace.ReadState(env.home, f.id)
	// D6-12, spec-b6-workspace.md line 191: use the actual stage revision.
	require.NoError(t, err)
	f.stateRev = state.Revision
	f.combinedRev = workspace.CombinedRevision(state.Revision, workspace.RevisionForInstructions(string(b6Read(t, f.files["instructions"]))))
	f.manifest = []string{"workspace:" + f.id, "agent:mia", "agent:jim", "mailbox:" + f.credential}
	return f
}

// b6SettleSeedChats joins page publication already queued by the fixture's
// seeded main chats before the test's first snapshot.
func b6SettleSeedChats(t *testing.T, f *b6DeleteFixture) {
	t.Helper()
	store := f.api.agentLoop.GetSessionStore()
	for _, id := range f.chatIDs {
		settleChatPages(t, store, id)
	}
}

func b6TreeBytes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out[path] = string(b6Read(t, path))
		}
		return nil
	})
	// D6-12, spec-b6-workspace.md line 191: snapshots include complete persisted file content.
	require.NoError(t, err)
	return out
}

func b6TargetSnapshot(t *testing.T, f *b6DeleteFixture) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, path := range f.files {
		info, err := os.Stat(path)
		// B6T-12, spec-b6-workspace.md line 534: the before-image must contain every asserted stage.
		require.NoError(t, err, path)
		if info.IsDir() {
			for p, data := range b6TreeBytes(t, path) {
				out[p] = data
			}
		} else {
			out[path] = string(b6Read(t, path))
		}
	}
	out[f.api.configPath()] = string(b6Read(t, f.api.configPath()))
	out[f.cronPath] = string(b6Read(t, f.cronPath))
	out[filepath.Join(f.api.homePath, "credentials.json")] = string(b6Read(t, filepath.Join(f.api.homePath, "credentials.json")))
	return out
}
