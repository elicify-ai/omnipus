package gateway

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// CA: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// BASE: /workspace/logs/1094/spec-base.md; B4: /workspace/logs/1094/spec-b4-connectors.md.
// HC: /workspace/wt/a-1094-worker22-red/pkg/omnpkg/host.go; S6: /workspace/logs/1094/spec-b6-workspace.md.
// B3: /workspace/logs/1094/spec-b3-skills.md. All expected literals below are seeded fixture inputs.
// oracle: CA ruling 110 + addendum 2cc3ed4; Host.Home/RunningConfig and the cited contracts for every leaf.
func TestB6BootHostMethodsWithoutAPI(t *testing.T) {
	cases := []struct {
		name string
		call func(*testing.T, *b6BootMethodFixture)
	}{
		{"Home", func(t *testing.T, b *b6BootMethodFixture) {
			require.Equal(t, b.home, b.host.Home(), "oracle: Host.Home + CA110: use the named boot home, never api")
		}},
		{"RunningConfig", func(t *testing.T, b *b6BootMethodFixture) {
			require.NotNil(t, b.cfg, "fixture must supply a real boot config object")
			require.Same(t, b.cfg, b.host.RunningConfig(), "oracle: Host.RunningConfig + CA110: the boot config object, not a file reload or api")
		}},
		{"UpdateConfig", func(t *testing.T, b *b6BootMethodFixture) {
			// B4 line 263 / CA line 413: positive fixture control before the boot write.
			require.Equal(t, 8071, b.cfg.Gateway.Port)
			wr, err := b.host.UpdateConfig(func(c *config.Config) error { c.Gateway.Port = 8072; return nil })
			require.NoError(t, err)                                  // CA lines 413–414; B4 line 263.
			require.Equal(t, omnpkg.PersistenceDone, wr.Persistence) // BASE line 358; HC lines 30–34/79–82.
			require.Equal(t, 8072, b.cfg.Gateway.Port)               // B4 line 263: same boot object is updated.
			var disk config.Config
			require.NoError(t, json.Unmarshal(b6BootRead(t, b.configPath), &disk)) // B4 line 263: independent persisted read-back.
			require.Equal(t, 8072, disk.Gateway.Port)                              // B4 line 263: config.json changed too.
		}},
		{"ReconcileMCP", func(t *testing.T, b *b6BootMethodFixture) {
			before := b6BootRead(t, b.configPath)
			require.NoError(t, b.host.ReconcileMCP())             // B4 line 263; CA lines 376/413–414: no loop, no-op.
			require.Equal(t, before, b6BootRead(t, b.configPath)) // B4 line 263: no-op does not rewrite config.
		}},
		{"CredentialNames", func(t *testing.T, b *b6BootMethodFixture) {
			names, err := b.host.CredentialNames()
			require.NoError(t, err)                                                           // CA lines 377/413–414; HC lines 37–38.
			require.ElementsMatch(t, []string{"b6_boot_delete_me", "b6_boot_keep_me"}, names) // HC lines 37–38; BASE line 836: names, not values.
		}},
		{"DeleteCredentials", func(t *testing.T, b *b6BootMethodFixture) {
			wr, err := b.host.DeleteCredentials([]string{"b6_boot_delete_me"})
			require.NoError(t, err)                                  // CA lines 377/413–414; HC lines 39–41.
			require.Equal(t, omnpkg.PersistenceDone, wr.Persistence) // HC lines 39–41/79–82; BASE line 358.
			reopened := credentials.NewStore(filepath.Join(b.home, "credentials.json"))
			require.NoError(t, reopened.UnlockWithKey(b.key)) // HC lines 39–41: inspect the real persisted store, synthetic key only.
			t.Cleanup(reopened.Close)
			names, err := reopened.List()
			require.NoError(t, err)                                      // HC lines 39–41: durable read-back must succeed.
			require.ElementsMatch(t, []string{"b6_boot_keep_me"}, names) // HC lines 39–41: exact requested deletion, retain other key.
			value, err := reopened.Get("b6_boot_keep_me")
			require.NoError(t, err)                    // HC lines 39–41: unrelated stored entry remains readable.
			require.Equal(t, "boot-keep-value", value) // HC lines 39–41: unchanged synthetic control value.
		}},
		{"CredentialInUse", func(t *testing.T, b *b6BootMethodFixture) {
			used, err := b.host.CredentialInUse("b6_boot_config_ref")
			require.NoError(t, err) // B4 line 264; CA lines 413–414: names-only check, even without that store entry.
			require.True(t, used)   // B4 line 264; HC lines 42–47: the seeded PasswordRef names it.
			used, err = b.host.CredentialInUse("b6_boot_not_referenced")
			require.NoError(t, err) // B4 line 264; CA lines 413–414.
			require.False(t, used)  // B4 line 264; HC lines 42–47: no config reference, catches an always-in-use result.
		}},
		{"AgentRecord", func(t *testing.T, b *b6BootMethodFixture) {
			raw, err := b.host.AgentRecord("b6-boot-custom")
			require.NoError(t, err) // CA lines 413–414; HC lines 48–50.
			var got config.AgentConfig
			require.NoError(t, json.Unmarshal(raw, &got))                            // HC lines 48–50: stored record JSON, not an empty success.
			require.Equal(t, "b6-boot-custom", got.ID)                               // HC lines 48–50: fixture record identity.
			require.Equal(t, "Boot record", got.Name)                                // HC lines 48–50: real fixture content.
			require.Equal(t, "custom", string(got.Type))                             // HC lines 48–50: real fixture content.
			require.Equal(t, []string{"b6-boot-remove", "b6-boot-keep"}, got.Skills) // HC lines 48–50: real stored grants.
		}},
		{"AgentHomeDir", func(t *testing.T, b *b6BootMethodFixture) {
			dir, err := b.host.AgentHomeDir("b6-boot-custom")
			require.NoError(t, err)                                                  // CA lines 413–414; HC lines 51–52.
			require.Equal(t, filepath.Join(b.home, "agents", "b6-boot-custom"), dir) // HC lines 51–52: seeded agent's actual home.
		}},
		{"IsCoreAgent", func(t *testing.T, b *b6BootMethodFixture) {
			require.True(t, b.host.IsCoreAgent("b6-boot-system"))  // S6 line 165; HC lines 55–58: seeded system entry, not a hardcoded shipped ID.
			require.False(t, b.host.IsCoreAgent("b6-boot-custom")) // S6 line 165; HC lines 55–58: custom control is not core.
		}},
		{"RemoveSkillGrants", func(t *testing.T, b *b6BootMethodFixture) {
			wr, err := b.host.RemoveSkillGrants("b6-boot-remove")
			require.NoError(t, err)                                  // B3 line 188; CA lines 413–414; HC lines 59–61.
			require.Equal(t, omnpkg.PersistenceDone, wr.Persistence) // BASE line 358; HC lines 59–61/79–82.
			for id, want := range map[string][]string{
				"b6-boot-custom":  {"b6-boot-keep"},
				"b6-boot-other":   {"b6-boot-other-keep"},
				"b6-boot-control": {"b6-boot-control-only"},
			} {
				got, err := agentstore.New(b.home).Get(id)
				require.NoError(t, err)            // HC lines 59–61; B3 line 188: read actual persisted agent grants.
				require.Equal(t, want, got.Skills) // HC lines 59–61: remove only requested slug from every agent; preserve controls.
			}
		}},
		{"Checkpoint", func(t *testing.T, b *b6BootMethodFixture) {
			item := &omnpkg.JournalItem{Ref: "skill:b6-boot-remove", Kind: "skill", Target: "b6-boot-remove", Action: omnpkg.ItemActionAdd, Phase: 10, State: omnpkg.ItemStateKept, KeptReason: "unverified_item"}
			require.NoError(t, b.host.Checkpoint(item)) // CA lines 384–385/413–414; BASE line 323; HC lines 68–70.
			j, err := omnpkg.ReadJournal(b.journalDir)
			require.NoError(t, err)                                // BASE line 323 / HC lines 68–70: independently reopen the real journal.
			require.Equal(t, []omnpkg.JournalItem{*item}, j.Items) // CA lines 384–385: supplied state/reason must be saved, not the stale applying copy.
		}},
		{"Run", func(t *testing.T, b *b6BootMethodFixture) {
			got := b.host.Run()
			require.NotNil(t, got)       // BASE line 322; CA lines 413–414; HC lines 64–67.
			require.Equal(t, b.run, got) // BASE lines 322–333; HC lines 64–67: the seeded recovery facts, not an empty run.
			require.Same(t, b.run, got, "oracle: CA110 + constructor RunContext contract: preserve the constructor's pointer, not an equal copy")
			require.Same(t, b.run, b.host.Run(), "oracle: constructor RunContext is reused on every Run call")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Log("oracle: CA ruling 110 + addendum 2cc3ed4; boot method contracts cited by this leaf")
			b := b6NewBootMethodFixture(t, tc.name)
			concrete, ok := b.host.(*packageHost)
			require.True(t, ok, "oracle: CA110: exercise the real boot Host, not a test implementation")
			require.Nil(t, concrete.d.api, "oracle: CA110: boot deps contain no running gateway")
			// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
			require.Nil(t, concrete.d.api, "oracle: CA110: no request gateway hidden in the boot Host")
			// CA lines 413–414: an api-nil boot method must not panic; turn a panic into this leaf's failure, never a pass.
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("CA 110 lines 413–414: %s panicked with api nil: %v", tc.name, p)
				}
			}()
			tc.call(t, b)
		})
	}
}

// Test-only observations of real boot dependencies; not a Host implementation.
type b6BootMethodFixture struct {
	host       omnpkg.Host
	cfg        *config.Config
	home       string
	configPath string
	key        []byte
	journalDir string
	run        *omnpkg.RunContext
}

// CA 103 line 375, amended by CA 110 lines 413–415: use BE1's actual boot-deps construction.
// Seed the fixed real-store inputs specified in this proposal; no test-authored method implementations.
func b6NewBootMethodFixture(t *testing.T, method string) *b6BootMethodFixture {
	t.Helper()
	// oracle: task 3 + CA110/115/87: the real boot export methods now exist;
	// remove only the commissioned prerequisite block, retaining every leaf oracle.
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	cfg := config.DefaultConfig()
	cfg.Gateway.Port = 8071 // Fixed input of the retained UpdateConfig case.
	cfg.Mailboxes = config.MailboxesConfig{"b6-boot-custom": {
		"boot-workspace": {Enabled: true, WorkspaceID: "boot-workspace", PasswordRef: "b6_boot_config_ref"},
	}}
	cfg.Agents.List = []config.AgentConfig{
		{ID: "b6-boot-custom", Name: "Boot record", Type: "custom", Skills: []string{"b6-boot-remove", "b6-boot-keep"}},
		{ID: "b6-boot-other", Name: "Other record", Type: "custom", Skills: []string{"b6-boot-other-keep", "b6-boot-remove"}},
		{ID: "b6-boot-control", Name: "Control record", Type: "custom", Skills: []string{"b6-boot-control-only"}},
		{ID: "b6-boot-system", Name: "System record", Type: "system", Locked: true},
	}
	seedAgentEntities(t, home, cfg.Agents.List)
	for _, record := range cfg.Agents.List {
		require.NoError(t, os.MkdirAll(filepath.Join(home, "agents", record.ID), 0o700), "seed the real agent home")
	}
	configPath := filepath.Join(home, "config.json")
	raw, err := json.Marshal(cfg)
	require.NoError(t, err, "seed the retained boot config inputs")
	require.NoError(t, os.WriteFile(configPath, raw, 0o600), "seed actual config.json")
	key := bytes.Repeat([]byte{0x36}, 32) // Synthetic fixture key, never an operator key.
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(key))
	t.Cleanup(store.Close)
	require.NoError(t, store.Set("b6_boot_delete_me", "boot-delete-value"))
	require.NoError(t, store.Set("b6_boot_keep_me", "boot-keep-value"))
	journalDir := filepath.Join(home, "backups", ".staging", "boot-host")
	private, err := omnpkg.OpenDirStore(filepath.Join(journalDir, omnpkg.StagingPrivateDir))
	require.NoError(t, err, "open the real recovery private store")
	t.Cleanup(func() { require.NoError(t, private.Close()) })
	stale := omnpkg.JournalItem{Ref: "skill:b6-boot-remove", Kind: "skill", Target: "b6-boot-remove", Action: omnpkg.ItemActionAdd, Phase: 10, State: omnpkg.ItemStateApplying}
	require.NoError(t, omnpkg.WriteJournal(journalDir, omnpkg.JournalFile{
		Version: omnpkg.JournalVersionItems, State: omnpkg.JournalStarted,
		Mode: "new", UndoPolicy: omnpkg.UndoAutomatic, Items: []omnpkg.JournalItem{stale},
	}), "seed an actual stale journal item for the retained Checkpoint case")
	run := &omnpkg.RunContext{Op: omnpkg.RunOpRecover, Mode: "new", UndoPolicy: omnpkg.UndoAutomatic, Private: private}
	host := newBootPackageHost(packageHostDeps{
		home: home, configPath: configPath,
		config:       func() *config.Config { return cfg },
		configWriter: bootConfigWriter(configPath, cfg),
		creds:        store, mcp: nil, journalDir: journalDir, run: run, api: nil,
	})
	// oracle: CA110/115: all retained calls use the actual API-nil boot Host.
	require.Nil(t, host.d.api, "boot fixture must not gain a runtime API dependency: %s", method)
	return &b6BootMethodFixture{host: host, cfg: cfg, home: home, configPath: configPath, key: key, journalDir: journalDir, run: run}
}

// b6BootRead has the same fatal-on-read-error behavior as the old b6Read,
// without importing a helper from the separate eight-commit delete pack.
func b6BootRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "read real boot config %s", path)
	return data
}

// oracle: /workspace/logs/1094/spec-b6-workspace.md::RQ2/B6T-12 and
// /workspace/logs/1094/spec-base.md::J3, not an unstated CA110 recovery counter.
func TestB6BootRecoverySecondPassBeforeListener(t *testing.T) {
	t.Log("oracle: B6 RQ2/B6T-12 + BASE J3: retry running-gateway leftovers after services exist and before prepareListener")
	// oracle: CA119: real startup, all unfinished journals, one extra pass only.
	b6ObserveRecoveryBeforeListener(t)
}
