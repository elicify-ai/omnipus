package gateway

// Test 73, TestUpgrade_TrustAuditEntry (Skills & Tools redesign, #1963; spec
// rev 13b plus amendment 072f09d2a, test table row 73). Oracles: C-3 (an old
// trust word converts with the other old values of config.json; the gateway's
// own start writes ONE audit entry, resource sandbox.skill_trust, old word,
// new word, actor system; nothing is stored to remember a pending entry, so two
// named cases leave no entry), Scenario S-33 (its And-lines), review NM-05, and
// Dataset D3 (rows 1 to 4 and row 10).
//
// What it observes: the audit file of the data folder itself
// (<home>/system/audit.jsonl, written by the logger a real start opens), and
// the stored value in config.json. No return flag and no in-memory accessor.
//
// Rows (expectation written first: ta/expect-U16-test73.md):
//   - instrument: a real emitter writes entries and the reader returns exactly
//     the trust entry, so every "no entry" below could have failed;
//   - the three old words: a real start converts, writes exactly one entry
//     (event, resource, old word, new word, actor), and a second start adds none;
//   - a command's config load converts first: the gateway start, and the next,
//     write no entry;
//   - the gateway stops after the conversion write and before the entry (the
//     start ends after the config load, so the agent loop and the audit logger
//     are never built): no entry at that or any later start;
//   - an empty or absent trust value is not an old word: nothing is written
//     and no entry; a stored new word stays as it is (D3 row 10).
//
// Expected to arrive GREEN (the backend implemented auditOldTrustConversion
// and (*config.Config).TrustConversion before these rows): conformance guards,
// no RED proof. CHECK's mutation targets: the `ok` test of auditOldTrustConversion
// (inverted or removed), a durable "audit pending" record read at a later
// start, the entry written on every start, empty treated as warn_unverified,
// the actor left empty or set to a user.

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/logger"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// taResource and taActor are the spec's words (C-3, S-33); taEvent is the
	// event EmitSecuritySettingChange writes (its contract, pkg/audit).
	taResource = "sandbox.skill_trust"
	taActor    = "system"
	taEvent    = "security_setting_change"
)

// taWords are the three retired trust words and their translation (C-3,
// Dataset D3 rows 1 to 3).
var taWords = []struct{ old, new string }{
	{"block_unverified", "deny"},
	{"warn_unverified", "ask"},
	{"allow_all", "allow"},
}

// taConfig is a pre-release config.json holding what this test needs, as
// literal text (never marshalled from production structs, so no round trip can
// alter the old value). The audit log is switched on explicitly: with the
// default alone a logger that cannot be built would let the start go on without
// audit, and a missing entry would then look like a conversion defect.
func taConfig(trustMember string) string {
	members := `"audit_log":true`
	if trustMember != "" {
		members += "," + trustMember
	}
	return `{"version":1,"sandbox":{` + members + `}}`
}

// taHome creates a data folder holding the given config.json.
func taHome(t *testing.T, configJSON string) string {
	t.Helper()
	home := t.TempDir()
	taEnv(t, home)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), []byte(configJSON), 0o600))
	return home
}

// taEnv points the process at a data folder, as nsBootWith does.
func taEnv(t *testing.T, home string) {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	t.Setenv("OMNIPUS_MASTER_KEY", strings.Repeat("0", 64)) // synthetic fixture only
}

// taEntries returns the audit entries about the trust setting, read from the
// audit file under dir/system.
func taEntries(t *testing.T, dir string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, entry := range readAuditEventsForTest(t, filepath.Join(dir, "system")) {
		if entry["resource"] == taResource {
			out = append(out, entry)
		}
	}
	return out
}

// taStoredTrust reads sandbox.skill_trust from the stored config.json.
func taStoredTrust(t *testing.T, home string) (value string, present bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "config.json"))
	require.NoError(t, err)
	var doc struct {
		Sandbox struct {
			SkillTrust *string `json:"skill_trust"`
		} `json:"sandbox"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc), "config.json: %s", raw)
	if doc.Sandbox.SkillTrust == nil {
		return "", false
	}
	return *doc.Sandbox.SkillTrust, true
}

// taRestart runs one full real start of the data folder and ends it the way a
// process exit would.
func taRestart(t *testing.T, home string) {
	t.Helper()
	nsBoot(t, home).stop()
}

// taStopAfterConfigLoad is the first half of the real start (logging and data
// model, then the config load with its conversion write) and nothing more: the
// agent loop and the audit logger are never built, as when the gateway stops
// after the conversion write and before the entry (C-3, second named case).
func taStopAfterConfigLoad(t *testing.T, home string) {
	t.Helper()
	taEnv(t, home)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rc := &runContextWithOptions{ctx: ctx, homePath: home, configPath: filepath.Join(home, "config.json"), allowEmptyStartup: true}
	logs := &nsLogs{}
	require.NoError(t, bootLoggingAndDataModel(home), "the start: logging and data model failed")
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() {
		if rc.credStore != nil {
			rc.credStore.Close()
		}
		logger.DisableFileLogging()
	})
	err, stopped := rc.loadConfigAndProvider()
	require.False(t, stopped || err != nil, "the start: config load failed (stopped=%v): %v\nstart log:\n%s", stopped, err, logs)
	require.Nil(t, rc.agentLoop, "instrument: this start must end before the agent loop exists")
}

func TestUpgrade_TrustAuditEntry(t *testing.T) {
	nsGuardProcess(t)
	t.Run("instrument", taInstrumentRows)
	t.Run("a real start converts the old word and audits it once", taConvertRows)
	t.Run("a command converted the word before the first start", taCommandFirstRow)
	t.Run("the gateway stops after the conversion write and before the entry", taStopBeforeEntryRow)
	t.Run("an empty or absent trust value is not an old word", taEmptyRows)
	t.Run("a stored new word is not rewritten and not audited", taStoredNewWordRows)
}

func taInstrumentRows(t *testing.T) {
	t.Run("the reader returns the trust entry a real emitter wrote and no other", func(t *testing.T) {
		dir := t.TempDir()
		require.Empty(t, taEntries(t, dir), "no audit file yet: no entry")
		auditDir := filepath.Join(dir, "system")
		require.NoError(t, os.MkdirAll(auditDir, 0o700))
		lg, err := audit.NewLogger(audit.LoggerConfig{Dir: auditDir, MaxSizeBytes: 1 << 20, RetentionDays: 1})
		require.NoError(t, err)
		t.Cleanup(func() { _ = lg.Close() })
		ctx := context.WithValue(context.Background(), ctxkey.UserContextKey{}, taActor)
		require.NoError(t, audit.EmitSecuritySettingChange(ctx, lg, "sandbox.tool_policies.bash", "ask", "deny"))
		require.NoError(t, audit.EmitSecuritySettingChange(ctx, lg, taResource, "warn_unverified", "ask"))
		entries := taEntries(t, dir)
		require.Len(t, entries, 1, "the filter keeps the trust entry and drops the other setting's entry")
		assert.Equal(t, taEvent, entries[0]["event"])
		assert.Equal(t, "warn_unverified", entries[0]["old_value"])
		assert.Equal(t, "ask", entries[0]["new_value"])
		assert.Equal(t, taActor, entries[0]["actor"])
	})
	t.Run("the fixtures hold the old word before any start", func(t *testing.T) {
		for _, w := range taWords {
			home := taHome(t, taConfig(`"skill_trust":"`+w.old+`"`))
			value, present := taStoredTrust(t, home)
			require.True(t, present)
			require.Equal(t, w.old, value, "Given: config.json holds the old word %s", w.old)
		}
	})
}

// taConvertRows: S-33 and test row 73 (1): a real start of a folder holding an
// old word converts it, writes exactly one entry, and a second start none.
func taConvertRows(t *testing.T) {
	for _, w := range taWords {
		t.Run(w.old+" becomes "+w.new, func(t *testing.T) {
			home := taHome(t, taConfig(`"skill_trust":"`+w.old+`"`))
			require.Empty(t, taEntries(t, home), "Given: no trust entry exists")

			taRestart(t, home)
			value, _ := taStoredTrust(t, home)
			assert.Equal(t, w.new, value, "the start converted the old word %s in config.json", w.old)
			entries := taEntries(t, home)
			require.Len(t, entries, 1, "exactly one audit entry for the conversion this start made")
			assert.Equal(t, taEvent, entries[0]["event"])
			assert.Equal(t, taResource, entries[0]["resource"])
			assert.Equal(t, w.old, entries[0]["old_value"], "the entry names the old word")
			assert.Equal(t, w.new, entries[0]["new_value"], "the entry names the new word")
			assert.Equal(t, taActor, entries[0]["actor"], "the actor is the system")

			taRestart(t, home)
			value, _ = taStoredTrust(t, home)
			assert.Equal(t, w.new, value, "the second start leaves the converted value alone")
			assert.Len(t, taEntries(t, home), 1, "a second start writes none")
		})
	}
}

// taCommandFirstRow: test row 73 (2), the first named case of C-3: another
// command that loads the config converts the word, so the gateway start finds
// none and writes no entry, at that or any later start.
func taCommandFirstRow(t *testing.T) {
	home := taHome(t, taConfig(`"skill_trust":"warn_unverified"`))
	_, err := config.LoadConfig(filepath.Join(home, "config.json"))
	require.NoError(t, err, "the command's own config load")
	value, _ := taStoredTrust(t, home)
	require.Equal(t, "ask", value, "instrument: the command's load converted the old word in config.json")
	require.Empty(t, taEntries(t, home), "the command writes no entry")

	taRestart(t, home)
	assert.Empty(t, taEntries(t, home), "the gateway start finds no old word and writes no entry")
	taRestart(t, home)
	assert.Empty(t, taEntries(t, home), "nor does any later start")
	value, _ = taStoredTrust(t, home)
	assert.Equal(t, "ask", value)
}

// taStopBeforeEntryRow: test row 73 (3), the second named case of C-3: the
// start ends after the conversion write and before the entry; nothing is stored
// to remember it, so no later start writes the entry either.
func taStopBeforeEntryRow(t *testing.T) {
	home := taHome(t, taConfig(`"skill_trust":"warn_unverified"`))
	taStopAfterConfigLoad(t, home)
	value, _ := taStoredTrust(t, home)
	require.Equal(t, "ask", value, "instrument: the conversion write happened before the stop")
	require.Empty(t, taEntries(t, home), "no audit logger was open at that start: no entry")

	taRestart(t, home)
	assert.Empty(t, taEntries(t, home), "the next start finds no old word and writes no entry")
	taRestart(t, home)
	assert.Empty(t, taEntries(t, home), "nor does any later start")
}

// taEmptyRows: S-33 And-line and test row 73 (4): an empty or absent value is
// not an old-shape value, so nothing is converted and no entry is written.
func taEmptyRows(t *testing.T) {
	forms := []struct{ name, member string }{
		{"stored as the empty string", `"skill_trust":""`},
		{"absent", ``},
	}
	for _, f := range forms {
		t.Run(f.name, func(t *testing.T) {
			home := taHome(t, taConfig(f.member))
			for start := 1; start <= 2; start++ {
				taRestart(t, home)
				value, _ := taStoredTrust(t, home)
				assert.Empty(t, value, "start %d: the empty value is read as ask and never written as a word", start)
				assert.Empty(t, taEntries(t, home), "start %d: no entry for an empty value", start)
			}
		})
	}
}

// taStoredNewWordRows: Dataset D3 row 10, "stored value already ask, start
// twice: no rewrite, no audit entry"; the same for the other two new words.
func taStoredNewWordRows(t *testing.T) {
	for _, word := range []string{"allow", "ask", "deny"} {
		t.Run(word, func(t *testing.T) {
			home := taHome(t, taConfig(`"skill_trust":"`+word+`"`))
			for start := 1; start <= 2; start++ {
				taRestart(t, home)
				value, _ := taStoredTrust(t, home)
				assert.Equal(t, word, value, "start %d: a stored new word is left alone", start)
				assert.Empty(t, taEntries(t, home), "start %d: no entry for a value that was not converted", start)
			}
		})
	}
}
