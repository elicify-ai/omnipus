package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/media/library"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oracle: CA rulings 108/110 + addendum 2cc3ed4 at
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md;
// /workspace/logs/1094/spec-b6-workspace.md::RQ2/B6W-19: api nil alone is the refusal.
func TestB6DeleteWorkspaceNeedsRunningGateway(t *testing.T) {
	t.Run("api_nil_boot_deps", func(t *testing.T) {
		t.Log("oracle: CA108/110 + addendum 2cc3ed4; B6 RQ2/B6W-19")
		f := newB6NeedsRunningFixture(t)
		bootHost := b6DeleteWorkspaceBootHost(t, f)
		concrete, ok := bootHost.(*packageHost)
		require.True(t, ok, "oracle: CA108/110: row 8 must use the actual boot Host")
		require.Nil(t, concrete.d.api, "oracle: CA110: row 8's boot deps have no API")
		// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
		require.Nil(t, concrete.d.api, "oracle: CA110: row 8 cannot hide a request API on the Host")
		before := b6NeedsRunningSnapshot(t, f) // After real boot setup; before DeleteWorkspace.
		out, err := bootHost.Workspaces().DeleteWorkspace(context.Background(), f.id, "", f.manifest, nil)
		// CA108/110: api-nil boot refusal before any stage, no reported removal.
		assert.ErrorIs(t, err, omnpkg.ErrNeedsRunningGateway)
		assert.Equal(t, omnpkg.WorkspaceDeleteOutcome{}, out)
		// Same no-side-effect oracle as the old delete-pack fixture, over the whole home.
		assert.Equal(t, before, b6NeedsRunningSnapshot(t, f))
	})
}

// oracle: CA110 + addendum 2cc3ed4: each error-bearing WorkspaceAccess
// operation refuses at api nil before any stage. CA115 resolves
// IsWorkerAgent/DelegationDepthCeiling: real boot-config values, no error or sentinel requirement.
func TestB6BootWorkspaceAccessNeedsRunningGateway(t *testing.T) {
	cases := []struct {
		name string
		call func(omnpkg.WorkspaceAccess, *b6NeedsRunningFixture) error
	}{
		{"TeamMemberCheck", func(w omnpkg.WorkspaceAccess, _ *b6NeedsRunningFixture) error {
			return w.TeamMemberCheck("mia")
		}},
		{"ValidateDelegation", func(w omnpkg.WorkspaceAccess, _ *b6NeedsRunningFixture) error {
			_, err := w.ValidateDelegation(map[string]bool{"mia": true, "jim": true}, []workspace.DelegationEdge{{FromAgent: "mia", ToAgent: "jim"}})
			return err
		}},
		{"JoinWorkspaceTeam", func(w omnpkg.WorkspaceAccess, f *b6NeedsRunningFixture) error {
			_, err := w.JoinWorkspaceTeam(context.Background(), f.id, "jim", "")
			return err
		}},
		{"WorkspaceCreated", func(w omnpkg.WorkspaceAccess, f *b6NeedsRunningFixture) error {
			return w.WorkspaceCreated(context.Background(), f.id)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("oracle: CA110 + addendum 2cc3ed4: api nil refusal before any stage")
			f := newB6NeedsRunningFixture(t)
			b6NeedsRunningSettleSeedChats(t, f)
			h := b6DeleteWorkspaceBootHost(t, f)
			before := b6NeedsRunningSnapshot(t, f)
			require.NotPanics(t, func() {
				require.ErrorIs(t, tc.call(h.Workspaces(), f), omnpkg.ErrNeedsRunningGateway, "%s must refuse api-nil boot deps", tc.name)
			})
			require.Equal(t, before, b6NeedsRunningSnapshot(t, f), "%s must not change any persisted fixture state", tc.name)
		})
	}
}

// CA103/110 require the one real boot assembly, never a request Host with
// services stripped or a test-authored Host/constructor/sentinel implementation.
// BE1's agreed call is newBootPackageHost(packageHostDeps{... api: nil}).
// f.api only seeds the real stores: never pass it as the boot Host's api.
func b6DeleteWorkspaceBootHost(t *testing.T, f *b6NeedsRunningFixture) omnpkg.Host {
	t.Helper()
	cfg := f.api.agentLoop.GetConfig()
	require.NotNil(t, cfg, "fixture supplies the real boot configuration")
	home := f.api.homePath
	path := filepath.Join(home, "config.json")
	return newBootPackageHost(packageHostDeps{
		home: home, configPath: path,
		config:       func() *config.Config { return cfg },
		configWriter: bootConfigWriter(path, cfg),
		creds:        f.api.credStore, api: nil,
	})
}

// Test observations and seed handles only; this does not implement Host.
// All helpers used below are in this file or already on the pinned BE1 chain,
// not in the separate eight-commit delete pack.
type b6NeedsRunningFixture struct {
	api      *restAPI // Seeds real stores only; must NOT become the boot Host's api.
	id       string
	manifest []string
	paths    []string // Real store roots that the whole-home snapshot must actually include.
}

func newB6NeedsRunningFixture(t *testing.T) *b6NeedsRunningFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	cfg := &config.Config{
		Version: config.CurrentVersion,
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}, List: u1Roster()},
		Channels:  map[string]config.ChannelInstanceConfig{},
		Mailboxes: config.MailboxesConfig{"mia": {}},
	}
	seedAgentEntities(t, home, cfg.Agents.List)
	al := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})
	env := &u1Env{api: &restAPI{agentLoop: al, homePath: home}, home: home}
	require.Equal(t, filepath.Join(home, "sessions"), env.store(t).BaseDir(), "use the actual install's shared store")
	f := &b6NeedsRunningFixture{api: env.api, id: "b6-needs-running"}
	key := bytes.Repeat([]byte{0x42}, 32) // Synthetic fixture encryption key, never a product credential.
	f.api.credStore = credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, f.api.credStore.UnlockWithKey(key))
	t.Cleanup(f.api.credStore.Close)
	cfg = al.GetConfig()
	cfg.Channels = map[string]config.ChannelInstanceConfig{}
	cfg.Mailboxes = config.MailboxesConfig{"mia": {}}
	cs := cron.NewCronService(filepath.Join(home, "cron", "jobs.json"))
	f.api.cronService.Store(cs)
	// Match every durable area the old count=1 target/control fixture seeded.
	for _, id := range []string{f.id, f.id + "-other"} {
		env.seedWorkspace(t, id, false, "mia")
		folder := workspace.WorkspaceDir(home, id)
		f.paths = append(f.paths, filepath.Join(home, "workspaces", id+".json"), folder)
		for rel, content := range map[string]string{"AGENT.md": "instructions", "work/notes.txt": "work", "shared_memory/notes.md": "memory"} {
			b6NeedsRunningWrite(t, filepath.Join(folder, filepath.FromSlash(rel)), []byte(content+" for "+id))
		}
		writeTaskFile(t, home, id+"-task-0", id, "inbox")
		cfg.Channels["telegram."+id] = config.ChannelInstanceConfig{Type: "telegram", Enabled: true, WorkspaceID: id, Identity: &config.ChannelIdentity{Kind: "agent", ID: "mia"}}
		require.True(t, cfg.Channels["telegram."+id].Enabled, "refusal must preserve a genuinely enabled binding")
		cred := mailboxCredKey("mia", id)
		cfg.Mailboxes["mia"][id] = config.MailboxConfig{WorkspaceID: id, PasswordRef: cred}
		require.NoError(t, f.api.credStore.Set(cred, "synthetic-password-for-"+id))
		ident, err := config.LoadOrMintMailPairIdentity(home, "mia", id)
		require.NoError(t, err)
		b6NeedsRunningWrite(t, filepath.Join(home, "mail-cache", ident.PairID, "folders.enc"), []byte("private mail for "+id))
		b6NeedsRunningWrite(t, filepath.Join(home, "email-watch", mailWatcherStateFileName("mia", id)), []byte("{}"))
		pool := al.BrowserPool()
		require.NotNil(t, pool, "fixture must include real browser-profile bytes")
		bkey, err := browser.ParseBrowsingKeyString("ws:" + id)
		require.NoError(t, err)
		profile, err := pool.ProfileDirFor(bkey)
		require.NoError(t, err)
		b6NeedsRunningWrite(t, filepath.Join(profile, "Default", "Cookies"), []byte("cookies for "+id))
		f.paths = append(f.paths, filepath.Join(profile, "Default", "Cookies"))
		mount, err := workspace.MountStorePath(home, id)
		require.NoError(t, err)
		b6NeedsRunningWrite(t, mount, []byte(fmt.Sprintf(`{"workspace_id":%q,"mounts":[]}`, id)))
		unlock := workspace.LockID(id)
		err = workspace.SaveDelegation(home, id, []workspace.DelegationEdge{{FromAgent: "mia", ToAgent: "mia"}})
		unlock()
		require.NoError(t, err)
		delegation, err := workspace.DelegationStorePath(home, id)
		require.NoError(t, err)
		f.paths = append(f.paths, mount, delegation,
			filepath.Join(home, "tasks", id+"-task-0.json"),
			filepath.Join(home, "mail-cache", ident.PairID, "folders.enc"),
			filepath.Join(home, "email-watch", mailWatcherStateFileName("mia", id)))
		lib, err := library.New(home, id)
		require.NoError(t, err)
		_, _, err = lib.UploadFixture("note.txt", bytes.NewBufferString("media for "+id))
		require.NoError(t, err)
		f.paths = append(f.paths, lib.Path())
		every := int64(time.Hour / time.Millisecond)
		_, err = cs.AddJobFull(cron.JobSpec{Name: heartbeatJobName(id, "mia"), AgentID: "mia", Schedule: cron.CronSchedule{Kind: "every", EveryMS: &every}})
		require.NoError(t, err)
		meta, err := env.store(t).GetOrCreateMainSession(id, "mia")
		require.NoError(t, err)
		err = env.store(t).AppendTranscriptStrict(meta.ID, session.TranscriptEntry{ID: "b6-message", Role: "user", AgentID: "mia", Content: "message for " + id, Timestamp: time.Now().UTC(), Tokens: 7})
		require.NoError(t, err)
		require.NoError(t, env.store(t).FlushSessionStats(meta.ID))
		transcript, err := env.store(t).ReadTranscript(meta.ID)
		require.NoError(t, err)
		require.Len(t, transcript, 1)
		require.Equal(t, "message for "+id, transcript[0].Content)
		persisted, err := env.store(t).GetMeta(meta.ID)
		require.NoError(t, err)
		require.Equal(t, 7, persisted.Stats.TokensTotal, "same nonempty durable statistics as the old fixture")
		b6NeedsRunningWrite(t, filepath.Join(home, "uploads", meta.ID, "attachment.txt"), []byte("upload for "+id))
		f.paths = append(f.paths, filepath.Join(env.store(t).BaseDir(), meta.ID), filepath.Join(home, "uploads", meta.ID, "attachment.txt"))
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	b6NeedsRunningWrite(t, filepath.Join(home, "config.json"), raw)
	f.manifest = []string{"workspace:" + f.id, "agent:mia", "agent:jim", "mailbox:" + mailboxCredKey("mia", f.id)}
	return f
}

// b6NeedsRunningSettleSeedChats joins page publication already queued by the
// fixture's seeded main chats before the test's first snapshot, the same step
// b6SettleSeedChats does for the delete fixture.
func b6NeedsRunningSettleSeedChats(t *testing.T, f *b6NeedsRunningFixture) {
	t.Helper()
	store := f.api.agentLoop.GetSessionStore()
	for _, workspaceID := range []string{f.id, f.id + "-other"} {
		id, err := session.MainSessionID(workspaceID, "mia")
		require.NoError(t, err)
		settleChatPages(t, store, id)
	}
}

func b6NeedsRunningWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

// Complete own-home snapshot, including config, credentials, cron and all
// target/control files. Include directory entries/modes too, so empty-directory
// removal or a newly created artifact cannot hide behind an unchanged file list.
type b6NeedsRunningEntry struct {
	Mode fs.FileMode
	Data string
}

func b6NeedsRunningSnapshot(t *testing.T, f *b6NeedsRunningFixture) map[string]b6NeedsRunningEntry {
	t.Helper()
	out := map[string]b6NeedsRunningEntry{}
	err := filepath.WalkDir(f.api.homePath, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := b6NeedsRunningEntry{Mode: info.Mode()}
		if !d.IsDir() {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("fixture contains a non-regular file: %s", path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry.Data = string(data)
		}
		out[path] = entry
		return nil
	})
	require.NoError(t, err, "snapshot every real persisted boot-refusal fixture artifact")
	require.Contains(t, out, filepath.Join(f.api.homePath, "config.json"))
	require.Contains(t, out, filepath.Join(f.api.homePath, "credentials.json"))
	require.Contains(t, out, filepath.Join(f.api.homePath, "cron", "jobs.json"))
	for _, path := range f.paths {
		require.Contains(t, out, path, "snapshot must actually include every real store root and seeded artifact")
	}
	return out
}
