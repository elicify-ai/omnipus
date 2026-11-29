package gateway

// Test 68, TestUpgrade_LeavesNoUpgradeState (Skills & Tools redesign, #1963;
// final spec rev 13b, test table row 68). Oracles: Scenario S-133 (no upgrade
// state on disk), SC-010, ST-27, the contract row of C-2
// (`PermissionSettings.upgrade_unfinished` removed, founder rule 2026-11-28),
// the note under S-76 that `GET /security/permissions` never returns it and a
// PATCH body naming it still gets the unknown-member 400 (Dataset D6), and the
// ruling work list rows N1, N2, N7, N10, N11, N14 and N20.
//
// What it does. It starts three data folders for real (the same calls the
// gateway makes: logging and data model, config load, agent loop; a mock model
// transport, no network, no spawned child) and compares them:
//
//   - a FRESH INSTALL of this build holding the same skills and workspace,
//     on which the person sets the carried values through the real writers in
//     the S-133 order (the service, Mia's Ask override while every skill's
//     global value is Allow, each skill's global Deny, the service's level and
//     Ask key, trust Ask), then restarts it;
//   - two PRE-RELEASE folders, written by hand from S-133 (loading switch on
//     and off; old trust word; global Skill deny; Mia Skill ask; Omnipus and
//     Jim Skill allow; one service with deferred true and no global key),
//     each started once.
//
// For each upgraded folder: the named old items are all gone; every file exists
// in the fresh install too (apart from user content and generic artifacts);
// every key path of config.json and of each agent record exists in the fresh
// install's same file; GET /security/permissions has no upgrade_unfinished
// member and a PATCH naming it still gets 400 with nothing stored. One more
// subtest guards the contract files the C-2 row names.
//
// No native seam is used: the start is the real start, so this test compiles
// against the production tree before the backend lands and fails there for the
// right reason (leftover upgrade state), never with a compile error.
//
// Instrument: every detector is first run on synthetic input that must
// trigger it, and on the hand-written pre-release folder before it is
// started (it must hold each old item the detector looks for).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	nsServer = "github"
	// nsServerCommand is installed nowhere, so no start can spawn a child.
	nsServerCommand = "omnipus-nostate-no-such-server"
	nsProjectKey    = "project:w1/notes"
	nsAlphaID       = "aaaaaaaa-0000-4000-8000-00000000000a"
	nsBetaID        = "bbbbbbbb-0000-4000-8000-00000000000b"
)

// nsOldConfig is the pre-release config.json of S-133, literal: old trust
// word, global Skill deny (no other value of it), the loading switch and the
// old preview switch, and one service with deferred true and no global key.
// Never marshalled from production structs: a round trip could erase the
// exact old values.
func nsOldConfig(loadingSwitchOn bool) string {
	return `{"version":1,"sandbox":{"tool_policies":{"Skill":"deny"},"skill_trust":"warn_unverified"},` +
		`"tools":{"manifest":{"compressed":` + strconv.FormatBool(loadingSwitchOn) + `,"preview_all_lazy":false},` +
		`"mcp":{"enabled":true,"servers":{"` + nsServer + `":{"enabled":true,"type":"stdio","command":"` +
		nsServerCommand + `","deferred":true}}}}}`
}

// nsOldRecords are the pre-release agent records of S-133: Mia holds her own
// Skill ask, Omnipus and Jim the seeded Skill allow. They name no granted
// skill (S-133 names none; test 49 covers granted skills).
var nsOldRecords = map[string]string{
	"mia":     `{"id":"mia","name":"Mia","tools":{"builtin":{"policies":{"Skill":"ask"}}}}`,
	"omnipus": `{"id":"omnipus","name":"Omnipus","tools":{"builtin":{"policies":{"Skill":"allow"}}}}`,
	"jim":     `{"id":"jim","name":"Jim","tools":{"builtin":{"policies":{"Skill":"allow"}}}}`,
}

const nsRecordDir = "entities/agents"

// nsOldTrustWords are the three retired trust words (C-3).
var nsOldTrustWords = []string{"block_unverified", "warn_unverified", "allow_all"}

// ---------------------------------------------------------------------------
// The real start.

// nsSeedUserContent creates a data folder holding only user content: the
// installed skills alpha and beta and workspace W1 with a mounted project
// folder holding the project skill notes (Mia in its core team). The names
// are not built-in skill names (the S-16 note in test 69).
func nsSeedUserContent(t *testing.T) *upgradefix.Home {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	h := &upgradefix.Home{Dir: dir}
	h.InstallSkill(t, "alpha", nsAlphaID)
	h.InstallSkill(t, "beta", nsBetaID)
	h.SeedWorkspaceW1(t)
	return h
}

// nsLogs collects a start's log lines. The boot writers log while the test
// runs, so reads and writes are serialized.
type nsLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *nsLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *nsLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// nsStart is one real start of a data folder: the run context the gateway
// builds up to the agent loop, the REST view of it and the start's log.
type nsStart struct {
	rc   *runContextWithOptions
	api  *restAPI // the real handlers on the real agent loop (a partial gateway: no reload pipeline)
	logs *nsLogs
	stop func() // ends the start the way a process exit would; runs once, and again at cleanup
}

// nsBoot runs the real start of a data folder up to the agent loop, like the
// gateway does (logging and data model, then config, credentials, roster and
// skill permissions, then the agent loop), with a mock model transport.
func nsBoot(t *testing.T, home string) *nsStart {
	t.Helper()
	return nsBootWith(t, home, &restMockProvider{})
}

// nsBootWith is nsBoot with the model transport chosen by the caller (test 70
// scripts one Skill call per turn to observe the outcome of a real turn).
func nsBootWith(t *testing.T, home string, model providers.LLMProvider) *nsStart {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	t.Setenv("OMNIPUS_MASTER_KEY", strings.Repeat("0", 64)) // synthetic fixture only
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // no HTTP server; optional provisioning gets the cancellation (as crashBoot does)
	rc := &runContextWithOptions{ctx: ctx, homePath: home, configPath: filepath.Join(home, "config.json"), allowEmptyStartup: true}
	st := &nsStart{rc: rc, logs: &nsLogs{}}
	var once sync.Once
	st.stop = func() {
		once.Do(func() {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), bootBackgroundStopTimeout)
			defer stopCancel()
			rc.stopBootBackgroundWriters(stopCtx)
			requireBootWritersJoined(t, rc.bootBackgroundDone)
			if rc.liveLimits != nil {
				agent.SetLiveWindowLookup(nil)
				rc.liveLimits.Close()
			}
			if rc.agentLoop != nil {
				rc.agentLoop.Close()
			}
			if rc.credStore != nil {
				rc.credStore.Close()
			}
			logger.DisableFileLogging()
		})
	}
	t.Cleanup(st.stop)
	if err := bootLoggingAndDataModel(home); err != nil {
		t.Fatalf("the start: logging and data model failed: %v", err)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(st.logs, nil)))
	if err, stopped := rc.loadConfigAndProvider(); err != nil || stopped {
		t.Fatalf("the start: config, credentials, roster and skill permissions failed (stopped=%v): %v\nstart log:\n%s", stopped, err, st.logs)
	}
	rc.cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "test-model"} // in memory only
	rc.provider = model
	if err, stopped := rc.initializeAgentLoop(); err != nil || stopped {
		t.Fatalf("the start: agent loop failed (stopped=%v): %v\nstart log:\n%s", stopped, err, st.logs)
	}
	st.api = &restAPI{agentLoop: rc.agentLoop, homePath: home}
	return st
}

// nsGuardProcess forbids the network and restores the log default at the end
// of the test; both are process-wide.
func nsGuardProcess(t *testing.T) {
	t.Helper()
	oldTransport := http.DefaultTransport
	http.DefaultTransport = bootDownloadTransport(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("test 68 instrument forbids network: " + r.URL.Host)
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	oldLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(oldLogger) })
}

func nsCall(handler func(http.ResponseWriter, *http.Request), method, target, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	handler(w, withAdminRole(r))
	return w
}

func nsPatch(api *restAPI, body string) *httptest.ResponseRecorder {
	return nsCall(api.HandlePermissionSettings, http.MethodPatch, "/api/v1/security/permissions", body)
}

func nsGet(api *restAPI) *httptest.ResponseRecorder {
	return nsCall(api.HandlePermissionSettings, http.MethodGet, "/api/v1/security/permissions", "")
}

func nsAddServer(api *restAPI) *httptest.ResponseRecorder {
	body := `{"name":"` + nsServer + `","transport":"stdio","command":"` + nsServerCommand + `"}`
	return nsCall(api.HandleMCPServers, http.MethodPost, "/api/v1/mcp-servers", body)
}

// ---------------------------------------------------------------------------
// What is on disk.

// nsSnapshot is what the comparisons read from a data folder at rest.
type nsSnapshot struct {
	files   []string          // every file and link, relative, slash-separated, sorted
	config  []byte            // config.json
	records map[string][]byte // entities/agents/<id>.json, by relative path
}

func nsSnap(t *testing.T, dir string) nsSnapshot {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil // a temp file removed while walking
			}
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	require.NoError(t, err, "read the data folder's file list")
	sort.Strings(files)
	snap := nsSnapshot{files: files, records: map[string][]byte{}}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	require.NoError(t, err, "read actual persisted config.json")
	snap.config = raw
	for _, rel := range files {
		if path.Dir(rel) == nsRecordDir && strings.HasSuffix(rel, ".json") && !strings.HasPrefix(path.Base(rel), ".") {
			raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
			require.NoError(t, err, "read actual persisted %s", rel)
			snap.records[rel] = raw
		}
	}
	return snap
}

// nsHasKey reports whether the object path exists, even with a null value.
func nsHasKey(root map[string]any, keys ...string) bool {
	var current any = root
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return false
		}
		next, ok := object[key]
		if !ok {
			return false
		}
		current = next
	}
	return true
}

// nsNamedItems lists every item of the S-133 "none of" list found in a folder:
// a file named entities/.skill-permissions-upgrade* (checked as any file with
// that name prefix, anywhere), sandbox.migrations, tools.manifest.compressed,
// tools.manifest.preview_all_lazy, a service's deferred, an old trust word and
// a per-agent Skill tool value. The global Skill value is NOT in the list (the
// end state keeps it at Allow).
func nsNamedItems(files []string, configRaw []byte, records map[string][]byte) []string {
	var found []string
	for _, rel := range files {
		if strings.HasPrefix(path.Base(rel), ".skill-permissions-upgrade") {
			found = append(found, "file "+rel)
		}
	}
	var cfg map[string]any
	if err := json.Unmarshal(configRaw, &cfg); err != nil {
		found = append(found, "config.json is not a JSON object: "+err.Error())
		cfg = map[string]any{}
	}
	for _, keys := range [][]string{
		{"sandbox", "migrations"},
		{"tools", "manifest", "compressed"},
		{"tools", "manifest", "preview_all_lazy"},
	} {
		if nsHasKey(cfg, keys...) {
			found = append(found, "config.json: "+strings.Join(keys, "."))
		}
	}
	if servers := upgradefix.Child(upgradefix.Child(upgradefix.Child(cfg, "tools"), "mcp"), "servers"); servers != nil {
		for id := range servers {
			if nsHasKey(cfg, "tools", "mcp", "servers", id, "deferred") {
				found = append(found, "config.json: tools.mcp.servers."+id+".deferred")
			}
		}
	}
	if trust, ok := upgradefix.Path(cfg, "sandbox", "skill_trust").(string); ok {
		for _, word := range nsOldTrustWords {
			if trust == word {
				found = append(found, "config.json: sandbox.skill_trust = "+word)
			}
		}
	}
	for rel, raw := range records {
		var record map[string]any
		if err := json.Unmarshal(raw, &record); err != nil {
			found = append(found, rel+" is not a JSON object: "+err.Error())
			continue
		}
		if nsHasKey(record, "tools", "builtin", "policies", "Skill") {
			found = append(found, rel+": tools.builtin.policies.Skill")
		}
	}
	sort.Strings(found)
	return found
}

// nsIsUserContentOrArtifact is the S-133 exemption: user content (agents,
// skills, workspaces, sessions, logs) and generic artifacts (.tmp-*,
// config.json.lock, entities/agents/<id>.lock). Agent records are user
// content; anything else under entities/agents is compared.
func nsIsUserContentOrArtifact(rel string) bool {
	for _, prefix := range []string{"agents/", "skills/", "workspaces/", "sessions/", "logs/", "entities/mounts/"} {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	base := path.Base(rel)
	if strings.HasPrefix(base, ".tmp-") || base == "config.json.lock" {
		return true
	}
	if path.Dir(rel) == nsRecordDir {
		return strings.HasSuffix(base, ".lock") || (strings.HasSuffix(base, ".json") && !strings.HasPrefix(base, "."))
	}
	return false
}

// nsFilesOnlyIn lists the files of the upgraded folder the fresh install
// does not have, after the S-133 exemptions.
func nsFilesOnlyIn(upgraded, fresh []string) []string {
	have := map[string]bool{}
	for _, rel := range fresh {
		have[rel] = true
	}
	var extra []string
	for _, rel := range upgraded {
		if !have[rel] && !nsIsUserContentOrArtifact(rel) {
			extra = append(extra, rel)
		}
	}
	return extra
}

// nsKeyPaths lists every object key path of a JSON document, dotted, with []
// for array elements.
func nsKeyPaths(raw []byte) (map[string]bool, error) {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for key, child := range x {
				p := key
				if prefix != "" {
					p = prefix + "." + key
				}
				out[p] = true
				walk(p, child)
			}
		case []any:
			for _, child := range x {
				walk(prefix+"[]", child)
			}
		}
	}
	walk("", doc)
	return out, nil
}

// nsKeyPathsOnlyIn lists the key paths of upgraded the fresh document lacks.
func nsKeyPathsOnlyIn(upgraded, fresh []byte) ([]string, error) {
	up, err := nsKeyPaths(upgraded)
	if err != nil {
		return nil, fmt.Errorf("the upgraded file is not JSON: %w", err)
	}
	fr, err := nsKeyPaths(fresh)
	if err != nil {
		return nil, fmt.Errorf("the fresh install's file is not JSON: %w", err)
	}
	var only []string
	for p := range up {
		if !fr[p] {
			only = append(only, p)
		}
	}
	sort.Strings(only)
	return only, nil
}

// nsMember reports whether a JSON object body has the named top-level member.
func nsMember(body []byte, name string) (bool, error) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(body, &members); err != nil {
		return false, err
	}
	_, ok := members[name]
	return ok, nil
}

// ---------------------------------------------------------------------------
// The fresh install.

// nsFresh is the reference of the comparison: a fresh install of this build
// with the carried values set the way a person sets them.
type nsFresh struct {
	ready bool
	snap  nsSnapshot
}

// build starts a folder holding only user content, sets the carried values
// through the real writers in the S-133 order, restarts it and keeps its
// files. A step that does not end as S-133 needs fails BLOCKED, naming it.
func (f *nsFresh) build(t *testing.T) {
	h := nsSeedUserContent(t)
	first := nsBoot(t, h.Dir)
	api := first.api
	step := func(name string, w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("BLOCKED: fresh install step %q ended with status %d, want %d: %s — S-133 needs the fresh install to hold the values a person sets through the screens",
				name, w.Code, want, strings.TrimSpace(w.Body.String()))
		}
	}
	step("add the service "+nsServer, nsAddServer(api), http.StatusCreated)
	// (1) Mia's Ask override, while every skill's global value is Allow
	// (C-20 offers an agent only values at least as strict as the global one).
	step("1: every skill's global value Allow",
		nsPatch(api, `{"skill_policies":{"alpha":"allow","beta":"allow","`+nsProjectKey+`":"allow"}}`), http.StatusOK)
	step("1: Mia's Ask override on the project skill",
		putAgentSkills(t, api, "mia", `{"policies":{"`+nsProjectKey+`":"ask"}}`), http.StatusOK)
	// (2) each skill's global Deny.
	step("2: each skill's global value Deny",
		nsPatch(api, `{"skill_policies":{"alpha":"deny","beta":"deny","`+nsProjectKey+`":"deny"}}`), http.StatusOK)
	// (3) the service's level and Ask key. A person's detour makes both keys
	// exist whatever the fresh default is (Q-TRUST-KEY in the expectation file).
	for _, body := range []string{
		`{"visibility":{"mcp_` + nsServer + `_*":"name_and_description"}}`,
		`{"visibility":{"mcp_` + nsServer + `_*":"hidden"}}`,
		`{"policies":{"mcp_` + nsServer + `_*":"deny"}}`,
		`{"policies":{"mcp_` + nsServer + `_*":"ask"}}`,
	} {
		step("3: the service's level and Ask key "+body, nsPatch(api, body), http.StatusOK)
	}
	// (4) trust Ask, by the same detour.
	for _, body := range []string{`{"skill_trust":"deny"}`, `{"skill_trust":"ask"}`} {
		step("4: trust "+body, nsPatch(api, body), http.StatusOK)
	}
	first.stop()
	second := nsBoot(t, h.Dir) // the restart: the start-time reconciliation runs once more
	second.stop()
	f.snap = nsSnap(t, h.Dir)
	f.ready = true
}

// requireReady fails BLOCKED when the fresh install could not be built.
func (f *nsFresh) requireReady(t *testing.T) {
	t.Helper()
	if !f.ready {
		t.Fatalf("BLOCKED: the fresh install of this build could not be prepared (see the subtest \"fresh install: the person sets the carried values\") — S-133, SC-010 compare against it")
	}
}

// ---------------------------------------------------------------------------
// One pre-release folder.

// nsUpgraded is what one started pre-release folder shows.
type nsUpgraded struct {
	snap                      nsSnapshot
	getCode                   int
	getBody                   []byte
	patchCode                 int
	patchBody                 []byte
	configBefore, configAfter []byte // config.json around the PATCH
}

// start writes the pre-release folder, checks the detector sees its old
// items, starts it, reads the settings page and then ends the start.
func (u *nsUpgraded) start(t *testing.T, loadingSwitchOn bool) {
	h := nsSeedUserContent(t)
	h.Write(t, upgradefix.ConfigRel, nsOldConfig(loadingSwitchOn))
	for id, body := range nsOldRecords {
		h.Write(t, nsRecordDir+"/"+id+".json", body)
	}
	t.Run("instrument: the detector sees every old item of the pre-release folder", func(t *testing.T) {
		pre := nsSnap(t, h.Dir)
		want := []string{
			"config.json: sandbox.skill_trust = warn_unverified",
			"config.json: tools.manifest.compressed",
			"config.json: tools.manifest.preview_all_lazy",
			"config.json: tools.mcp.servers." + nsServer + ".deferred",
			nsRecordDir + "/jim.json: tools.builtin.policies.Skill",
			nsRecordDir + "/mia.json: tools.builtin.policies.Skill",
			nsRecordDir + "/omnipus.json: tools.builtin.policies.Skill",
		}
		assert.Equal(t, want, nsNamedItems(pre.files, pre.config, pre.records),
			"the hand-written pre-release folder must hold exactly these named old items before it is started")
	})
	st := nsBoot(t, h.Dir)
	api := st.api
	get := nsGet(api)
	u.getCode, u.getBody = get.Code, get.Body.Bytes()
	cfgPath := filepath.Join(h.Dir, "config.json")
	before, err := os.ReadFile(cfgPath)
	require.NoError(t, err, "read actual persisted config.json before the PATCH")
	patch := nsPatch(api, `{"upgrade_unfinished":[]}`)
	after, err := os.ReadFile(cfgPath)
	require.NoError(t, err, "read actual persisted config.json after the PATCH")
	u.patchCode, u.patchBody = patch.Code, patch.Body.Bytes()
	u.configBefore, u.configAfter = before, after
	st.stop()
	u.snap = nsSnap(t, h.Dir)
}

// check runs the S-133 comparisons for one started pre-release folder.
func (u *nsUpgraded) check(t *testing.T, fresh *nsFresh) {
	t.Run("holds none of the named upgrade items", func(t *testing.T) {
		assert.Empty(t, nsNamedItems(u.snap.files, u.snap.config, u.snap.records),
			"S-133 / SC-010: the upgraded folder must hold none of entities/.skill-permissions-upgrade*, sandbox.migrations, "+
				"tools.manifest.compressed, tools.manifest.preview_all_lazy, a service's deferred, an old trust word, a per-agent Skill tool value")
	})
	t.Run("every file exists in the fresh install too", func(t *testing.T) {
		fresh.requireReady(t)
		assert.Empty(t, nsFilesOnlyIn(u.snap.files, fresh.snap.files),
			"S-133: files of the upgraded folder the fresh install does not have (user content and generic artifacts are exempt)")
	})
	t.Run("every key path of config.json exists in the fresh install too", func(t *testing.T) {
		fresh.requireReady(t)
		only, err := nsKeyPathsOnlyIn(u.snap.config, fresh.snap.config)
		require.NoError(t, err)
		assert.Empty(t, only, "S-133 / SC-010 (0 keys exist only because of the upgrade): key paths of the upgraded config.json the fresh install's "+
			"config.json does not have; an emptied parent object that a removed key leaves behind counts, for example tools.manifest")
	})
	t.Run("every key path of each agent record exists in the fresh install too", func(t *testing.T) {
		fresh.requireReady(t)
		require.NotEmpty(t, u.snap.records, "setup: the upgraded folder holds agent records")
		for rel, raw := range u.snap.records {
			freshRaw, ok := fresh.snap.records[rel]
			if !ok {
				t.Errorf("S-133: the upgraded folder holds %s and the fresh install does not", rel)
				continue
			}
			only, err := nsKeyPathsOnlyIn(raw, freshRaw)
			require.NoError(t, err, rel)
			assert.Empty(t, only, "S-133 / SC-010 (0 keys exist only because of the upgrade): key paths of the upgraded %s the fresh install's record "+
				"does not have; an emptied parent object that a removed key leaves behind counts", rel)
		}
	})
	t.Run("GET /security/permissions has no upgrade_unfinished member", func(t *testing.T) {
		require.Equal(t, http.StatusOK, u.getCode, "setup: the settings page reads; body %s", u.getBody)
		has, err := nsMember(u.getBody, "upgrade_unfinished")
		require.NoError(t, err, "the page body is a JSON object")
		assert.False(t, has, "S-133 / C-2: GET /security/permissions never returns upgrade_unfinished; body %s", u.getBody)
	})
	t.Run("a PATCH naming upgrade_unfinished gets 400 and stores nothing", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest, u.patchCode, "C-2 / Dataset D6: the existing 400 for an unknown member; body %s", u.patchBody)
		assert.Equal(t, string(u.configBefore), string(u.configAfter), "a refused PATCH writes nothing")
	})
}

// ---------------------------------------------------------------------------
// The contract (work list N14).

// nsContractFiles are the files the C-2 row names: they lose the member.
var nsContractFiles = []string{
	"contracts/components/schemas/PermissionSettings.yaml",
	"pkg/gateway/inboundschemas/PermissionSettings.yaml",
	"contracts/openapi.yaml",
	"pkg/api/generated/openapi_types.gen.go",
	"src/lib/api/generated/openapi-types.ts",
	"src/lib/api/generated/schemas.ts",
}

// nsContractDeleted are the two schema files the C-2 row deletes.
var nsContractDeleted = []string{
	"contracts/components/schemas/SkillUpgradeUnfinishedAgent.yaml",
	"pkg/gateway/inboundschemas/SkillUpgradeUnfinishedAgent.yaml",
}

// nsContractMentions counts the removed identifiers in a file's text.
func nsContractMentions(text string) string {
	var parts []string
	for _, name := range []string{"SkillUpgradeUnfinishedAgent", "upgrade_unfinished"} {
		if n := strings.Count(text, name); n > 0 {
			parts = append(parts, fmt.Sprintf("%s x%d", name, n))
		}
	}
	return strings.Join(parts, ", ")
}

// ---------------------------------------------------------------------------

func TestUpgrade_LeavesNoUpgradeState(t *testing.T) {
	nsGuardProcess(t)
	t.Run("instrument: the detectors fire on synthetic input", func(t *testing.T) {
		t.Run("named items", func(t *testing.T) {
			clean := `{"sandbox":{"tool_policies":{"Skill":"allow"},"skill_trust":"ask"},"tools":{"manifest":{},"mcp":{"servers":{"s":{"enabled":true}}}}}`
			assert.Empty(t, nsNamedItems([]string{"config.json", "entities/agents/mia.json"}, []byte(clean),
				map[string][]byte{"entities/agents/mia.json": []byte(`{"id":"mia","tools":{"builtin":{"policies":{"bash":"ask"}}}}`)}),
				"a new-shape folder holds none (the global Skill value stays: the end state is Skill allow)")
			cases := map[string]string{
				"config.json: sandbox.migrations":                     `{"sandbox":{"migrations":{"x":1}}}`,
				"config.json: tools.manifest.compressed":              `{"tools":{"manifest":{"compressed":false}}}`,
				"config.json: tools.manifest.preview_all_lazy":        `{"tools":{"manifest":{"preview_all_lazy":true}}}`,
				"config.json: tools.mcp.servers.s.deferred":           `{"tools":{"mcp":{"servers":{"s":{"deferred":false}}}}}`,
				"config.json: sandbox.skill_trust = block_unverified": `{"sandbox":{"skill_trust":"block_unverified"}}`,
				"config.json: sandbox.skill_trust = warn_unverified":  `{"sandbox":{"skill_trust":"warn_unverified"}}`,
				"config.json: sandbox.skill_trust = allow_all":        `{"sandbox":{"skill_trust":"allow_all"}}`,
			}
			for want, doc := range cases {
				assert.Equal(t, []string{want}, nsNamedItems(nil, []byte(doc), nil), "must detect %s", want)
			}
			assert.Equal(t, []string{"entities/agents/jim.json: tools.builtin.policies.Skill"},
				nsNamedItems(nil, []byte(`{}`), map[string][]byte{"entities/agents/jim.json": []byte(`{"tools":{"builtin":{"policies":{"Skill":"allow"}}}}`)}),
				"a per-agent Skill value of any content is detected")
			assert.Equal(t, []string{"file entities/.skill-permissions-upgrade-ledger.json", "file system/.skill-permissions-upgrade.lock"},
				nsNamedItems([]string{"entities/.skill-permissions-upgrade-ledger.json", "system/.skill-permissions-upgrade.lock", "entities/mounts/w1.json"}, []byte(`{}`), nil),
				"upgrade files are detected by name, wherever they are")
		})
		t.Run("file list", func(t *testing.T) {
			upgraded := []string{
				"config.json", "config.json.lock", "system/.tmp-1", "agents/mia/notes.md", "skills/alpha/SKILL.md",
				"workspaces/w1.json", "sessions/s1.jsonl", "logs/a.log", "entities/mounts/w1.json",
				"entities/agents/mia.json", "entities/agents/mia.lock",
				"entities/.skill-permissions-upgrade-ledger.json", "entities/agents/.skill-permissions-upgrade-x.json", "system/extra.json",
			}
			fresh := []string{"config.json"}
			assert.Equal(t, []string{"entities/.skill-permissions-upgrade-ledger.json", "entities/agents/.skill-permissions-upgrade-x.json", "system/extra.json"},
				nsFilesOnlyIn(upgraded, fresh), "only non-exempt files missing from the fresh install are reported")
			assert.Empty(t, nsFilesOnlyIn(fresh, upgraded), "the direction is upgraded minus fresh")
		})
		t.Run("key paths", func(t *testing.T) {
			only, err := nsKeyPathsOnlyIn([]byte(`{"a":{"b":1,"c":[{"d":1}]},"e":null}`), []byte(`{"a":{"b":2,"c":[{"f":1}]}}`))
			require.NoError(t, err)
			assert.Equal(t, []string{"a.c[].d", "e"}, only, "paths, not values, are compared; arrays by element shape")
			_, err = nsKeyPathsOnlyIn([]byte(`{`), []byte(`{}`))
			assert.Error(t, err, "a non-JSON file is an error, never an empty comparison")
		})
		t.Run("member and contract mentions", func(t *testing.T) {
			has, err := nsMember([]byte(`{"skill_trust":"ask","upgrade_unfinished":[]}`), "upgrade_unfinished")
			require.NoError(t, err)
			assert.True(t, has)
			has, err = nsMember([]byte(`{"skill_trust":"ask"}`), "upgrade_unfinished")
			require.NoError(t, err)
			assert.False(t, has)
			assert.Equal(t, "SkillUpgradeUnfinishedAgent x2, upgrade_unfinished x1",
				nsContractMentions("SkillUpgradeUnfinishedAgent upgrade_unfinished SkillUpgradeUnfinishedAgent"))
			assert.Empty(t, nsContractMentions("skill_trust"))
		})
	})

	fresh := &nsFresh{}
	t.Run("fresh install: the person sets the carried values", func(t *testing.T) { fresh.build(t) })
	t.Run("fresh install: the reference itself holds none of the named items", func(t *testing.T) {
		fresh.requireReady(t)
		assert.Empty(t, nsNamedItems(fresh.snap.files, fresh.snap.config, fresh.snap.records),
			"instrument for S-133 / SC-010: the comparison is only meaningful when the fresh install of the same build carries no upgrade state itself "+
				"(a reference that holds the old upgrade files or keys hides the same leftovers in the upgraded folder; C-19, NM-03: nothing marks an upgrade and no seed writes a per-agent Skill)")
	})

	for _, on := range []bool{true, false} {
		label := "off"
		if on {
			label = "on"
		}
		t.Run("pre-release folder, loading switch "+label, func(t *testing.T) {
			u := &nsUpgraded{}
			u.start(t, on)
			u.check(t, fresh)
		})
	}

	t.Run("contract: the C-2 row's files lost upgrade_unfinished and SkillUpgradeUnfinishedAgent", func(t *testing.T) {
		root := filepath.Join("..", "..")
		var leftovers []string
		for _, rel := range nsContractFiles {
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			require.NoError(t, err, "setup: the contract file %s named by the C-2 row must exist", rel)
			require.Contains(t, string(raw), "skill_trust", "control: %s still holds the PermissionSettings members, so the search reads the right file", rel)
			if mentions := nsContractMentions(string(raw)); mentions != "" {
				leftovers = append(leftovers, rel+": "+mentions)
			}
		}
		for _, rel := range nsContractDeleted {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
				leftovers = append(leftovers, rel+": the file still exists (the C-2 row deletes it)")
			} else if !errors.Is(err, fs.ErrNotExist) {
				require.NoError(t, err, "setup: stat %s", rel)
			}
		}
		assert.Empty(t, leftovers, "C-2 contract row (founder rule 2026-11-28): the member and its schema are gone from the contract and the generated types")
	})
}
