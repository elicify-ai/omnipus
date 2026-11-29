//go:build goolm && stdjson

package gateway

// Test 70, Dataset D13 row 22 and the rows that go with it (Skills & Tools #1963,
// spec rev 13b plus the amendment 072f09d2a; C-19 "An ordinary save that would
// remove the last old value of a deferred file is refused" and its writers table;
// W5-01 "Effects outside config.json come after every refusal"; N5-01).
//
// A config.json whose conversion is deferred (a skill list is incomplete, here
// W1's folder is unavailable) keeps every old key. One ordinary save that would
// remove the LAST old key is refused: 409 skills_not_listable with the sentence
// of the row, config.json byte-identical, and the same save succeeds after the
// folder is back and the gateway restarted. The writers of the table are driven
// the way a person or an agent meets them: PATCH /security/permissions (trust),
// DELETE and PATCH /mcp-servers/{id}, and the system agent's remove_mcp_server;
// add_mcp_server updating the same server must keep its deferred member.
//
// What each instrument can and cannot see (checked, not assumed):
//   - the audit entry: the only proof that the instrument sees an entry of the
//     trust writer is the successful save after the repair (exactly one entry), so
//     "no entry for the refused change" is not a check that cannot fail. The MCP
//     writers emit no audit entry at all, so that clause is asserted for the trust
//     writer only;
//   - the live config: this start is a partial gateway without a reload pipeline,
//     so "the live config is unchanged" would pass for any outcome of a REST
//     writer; it is asserted only for the system agent's tool, whose publication
//     (MutateConfig) is wired, and its control is the successful removal after
//     the repair;
//   - the write hook of W5-01: the control is the same request after the repair,
//     which must show writes, so an empty list before it is observable.
//
// Oracles are the verbatim columns of D13 row 22 and the test table's row 70
// additions; nothing here is read off the code under test.

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// uwSentenceMount is the `error` of D13 row 22, verbatim.
	uwSentenceMount = "Not saved: the skills in W1 can't be read right now (its folder isn't available), " +
		"and saving this change would lose the permission they carried over from before. Save again once they can be read."
	// uwSentenceList is the sentence of N5-01 (the list of workspaces cannot be read), verbatim.
	uwSentenceList = "Not saved: the skills in your workspaces can't be read right now (the list of workspaces can't be read), " +
		"and saving this change would lose the permission they carried over from before. Save again once they can be read."

	// The one old value each variant of the dataset row keeps in config.json.
	uwOldTrust    = "sandbox.skill_trust=warn_unverified"
	uwOldDeferred = "tools.mcp.servers." + nsServer + ".deferred"

	// The credential names the REST writers of an MCP server use for it.
	uwEnvCredName    = "mcp_" + nsServer + "_API_KEY"
	uwHeaderCredName = "mcp_" + nsServer + "_header_Authorization"
)

// uwRefusalWant is what a refused save answers: the details member and the sentence.
type uwRefusalWant struct {
	details  map[string]any
	sentence string
}

var (
	// D13 row 22: W1's folder is unavailable.
	uwWantMountW1 = uwRefusalWant{
		details:  map[string]any{"reason": "mount_unavailable", "workspace_id": "w1"},
		sentence: uwSentenceMount,
	}
	// N5-01: the list of workspaces cannot be read; no workspace is named.
	uwWantListUnreadable = uwRefusalWant{
		details:  map[string]any{"reason": "workspace_list_unreadable"},
		sentence: uwSentenceList,
	}
)

// uwRefusalFixture is one variant of the dataset row on disk while W1's folder
// is unavailable.
type uwRefusalFixture struct {
	h      *upgradefix.Home
	before string // config.json before any start
	repair func() // makes W1's folder available again
}

// uwRefusalBase is the dataset's old config.json with the global Skill value
// allow and no tools.manifest: no `compressed`, no `preview_all_lazy`, no
// per-skill key.
func uwRefusalBase(t *testing.T) map[string]any {
	t.Helper()
	doc := upgradefix.ParseObject(t, "old config", []byte(upgradefix.OldConfig))
	upgradefix.Set(doc, "allow", "sandbox", "tool_policies", "Skill")
	upgradefix.Delete(doc, "tools", "manifest")
	return doc
}

// uwRefusalTrustConfig is the variant whose last old value is the old trust word.
func uwRefusalTrustConfig(t *testing.T) string {
	t.Helper()
	return upgradefix.Marshal(t, uwRefusalBase(t))
}

// uwRefusalServerConfig is the variant whose last old value is a server's
// `deferred: true` (no trust word, no other old key).
func uwRefusalServerConfig(t *testing.T, server map[string]any) string {
	t.Helper()
	doc := uwRefusalBase(t)
	upgradefix.Delete(doc, "sandbox", "skill_trust")
	upgradefix.Set(doc, true, "tools", "mcp", "enabled")
	upgradefix.Set(doc, server, "tools", "mcp", "servers", nsServer)
	return upgradefix.Marshal(t, doc)
}

// uwDeferredServer is the server literal tests 68 and 69 start with: a stdio
// server whose command is installed nowhere (no start can spawn a child).
func uwDeferredServer() map[string]any {
	return map[string]any{"enabled": true, "type": "stdio", "command": nsServerCommand, "deferred": true}
}

// uwRefusalSeed writes the S-110 folder with the variant's config.json, checks
// that the variant keeps exactly one old value (a variant that is not the row's
// fails loudly) and makes W1's folder unavailable.
func uwRefusalSeed(t *testing.T, config, wantOld string) uwRefusalFixture {
	t.Helper()
	h := upgradefix.SeedS110(t)
	h.Write(t, upgradefix.ConfigRel, config)
	uwSettleOtherWriters(t, h)
	require.Equal(t, []string{wantOld}, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)),
		"fixture: config.json keeps exactly this variant's one old value")
	fx := uwRefusalFixture{h: h, before: string(h.Read(t, upgradefix.ConfigRel))}
	fx.repair = uwCauseMountFolder.apply(t, h)
	return fx
}

// uwRefusalStart starts the folder while W1's folder is unavailable. Every such
// start leaves config.json byte-identical and logs an Error that names the file
// and W1 (<stored>, <diagnostic>).
func uwRefusalStart(t *testing.T, fx uwRefusalFixture, why string) *uwStart {
	t.Helper()
	st := uwBoot(t, fx.h.Dir)
	uwRequireByteIdentical(t, fx, why+": after the start")
	uwRequireLine(t, "error", st.diag(t).errs, why+": <diagnostic>, an Error at this start naming config.json and W1", "config.json", "w1")
	return st
}

func uwRequireByteIdentical(t *testing.T, fx uwRefusalFixture, why string) {
	t.Helper()
	assert.Equal(t, fx.before, string(fx.h.Read(t, upgradefix.ConfigRel)), "%s: <stored> config.json is byte-identical to before", why)
}

// uwRequireSkillsNotListable asserts the answer of a refused save: 409, code
// skills_not_listable, the details and the sentence, and a body that is valid
// against the canonical ErrorResponse schema (not only field by field).
func uwRequireSkillsNotListable(t *testing.T, w *httptest.ResponseRecorder, want uwRefusalWant, why string) {
	t.Helper()
	if !assert.Equal(t, http.StatusConflict, w.Code, "%s: the refused save answers 409; body %s", why, w.Body.String()) {
		return
	}
	var body gen.ErrorResponse
	if !assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "%s: the 409 body decodes as ErrorResponse: %s", why, w.Body.String()) {
		return
	}
	code := ""
	if body.Code != nil {
		code = *body.Code
	}
	var details map[string]any
	if body.Details != nil {
		details = *body.Details
	}
	assert.Equal(t, "skills_not_listable", code, "%s: <diagnostic> the answer's code", why)
	assert.Equal(t, want.details, details, "%s: <diagnostic> the answer's details", why)
	assert.Equal(t, want.sentence, body.Error, "%s: <diagnostic> the answer's sentence", why)
	invalid, serverSide := validateBodyAgainstSchema("ErrorResponse", w.Body.Bytes())
	assert.False(t, serverSide, "%s: the canonical ErrorResponse schema compiles", why)
	assert.Empty(t, invalid, "%s: the 409 body is valid against the canonical ErrorResponse schema; body %s", why, w.Body.String())
}

// uwRequireRow22Screen is <effective> on the settings page: every skill Allow
// (the kept global value) and trust Ask (the converted view of the old word, or
// of no word).
func uwRequireRow22Screen(t *testing.T, st *uwStart, why string) {
	t.Helper()
	perms, ok := uwSettings(t, st.api, why)
	if !ok {
		return
	}
	assert.Equal(t, map[string]string{"plan": "allow", "deep-research": "allow"}, uwSkillGlobals(perms, "plan", "deep-research"),
		"%s: <effective>, every skill Allow (the kept global value)", why)
	assert.NotContains(t, []string{"deny", "ask"}, string(perms.Policies["Skill"]),
		"%s: <effective>, the Skill tool itself is not denied or asked (W-02)", why)
	assert.Equal(t, "ask", string(perms.SkillTrust), "%s: <effective>, trust shows Ask", why)
}

// uwRequireRow22Repaired is <after_repair> at the first start after the folder is
// back: config.json is new, plan, deep-research and project:w1/notes are globally
// Allow, trust shows Ask and the end state is clean.
func uwRequireRow22Repaired(t *testing.T, st *uwStart, fx uwRefusalFixture, why string) {
	t.Helper()
	assert.Empty(t, upgradefix.OldConfigValues(fx.h.JSON(t, upgradefix.ConfigRel)), "%s: <after_repair>, config.json holds no old value", why)
	if perms, ok := uwSettings(t, st.api, why); ok {
		uwRequireGlobals(t, perms, map[string]string{"plan": "allow", "deep-research": "allow", nsProjectKey: "allow"}, why+": <after_repair>")
	}
	assert.Empty(t, uwCleanEndStateProblems(t, fx.h.Dir), "%s: <after_repair>, clean end state", why)
}

// uwStoredServer returns the stored entry of the server of the dataset.
func uwStoredServer(t *testing.T, h *upgradefix.Home) (map[string]any, bool) {
	t.Helper()
	servers := upgradefix.Child(upgradefix.Child(upgradefix.Child(h.JSON(t, upgradefix.ConfigRel), "tools"), "mcp"), "servers")
	entry, found := servers[nsServer].(map[string]any)
	return entry, found
}

// uwTrustAuditEntries are the security_setting_change entries of the trust writer.
func uwTrustAuditEntries(t *testing.T, dir string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, entry := range readAuditEntries(t, dir, "security_setting_change") {
		if entry["resource"] == "sandbox.skill_trust" {
			out = append(out, entry)
		}
	}
	return out
}

// uwRowRefusedTrustPatch is D13 row 22 with the trust writer: a PATCH of
// skill_trust to allow while W1's folder is unavailable is refused, the same
// PATCH after the repair succeeds with one ordinary audit entry.
func uwRowRefusedTrustPatch(t *testing.T) {
	const why = "D13 row 22 PATCH security permissions"
	fx := uwRefusalSeed(t, uwRefusalTrustConfig(t), uwOldTrust)

	st := uwRefusalStart(t, fx, why+", start 1")
	auditDir := attachTestAuditor(t, st.api)
	uwRequireRow22Screen(t, st, why+", before the save")
	w := nsPatch(st.api, `{"skill_trust":"allow"}`)
	uwRequireSkillsNotListable(t, w, uwWantMountW1, why)
	uwRequireByteIdentical(t, fx, why+": after the refused save (the trust value is not saved)")
	uwRequireRow22Screen(t, st, why+", after the refusal (the screen returns to the stored value)")
	assert.Empty(t, uwTrustAuditEntries(t, auditDir), "%s: <diagnostic>, no audit entry for the refused change", why)
	st.stop()

	fx.repair()
	st = uwBoot(t, fx.h.Dir)
	uwRequireRow22Repaired(t, st, fx, why+", start 2 after the repair")
	auditDir = attachTestAuditor(t, st.api)
	w = nsPatch(st.api, `{"skill_trust":"allow"}`)
	require.Equal(t, http.StatusOK, w.Code, "%s: <after_repair>, the repeated save succeeds; body %s", why, w.Body.String())
	assert.Equal(t, "allow", upgradefix.Path(fx.h.JSON(t, upgradefix.ConfigRel), "sandbox", "skill_trust"), "%s: <after_repair>, trust is stored as allow", why)
	if perms, ok := uwSettings(t, st.api, why); ok {
		assert.Equal(t, "allow", string(perms.SkillTrust), "%s: <after_repair>, the settings page shows trust Allow", why)
	}
	// The control of the audit instrument: this writer's entry is visible to it.
	entries := uwTrustAuditEntries(t, auditDir)
	if assert.Len(t, entries, 1, "%s: <after_repair>, exactly one ordinary audit entry for the repeated save", why) {
		assert.Equal(t, "ask", entries[0]["old_value"], "%s: the entry's old value is the converted stored value", why)
		assert.Equal(t, "allow", entries[0]["new_value"], "%s: the entry's new value", why)
	}
}

// uwRunRefusedServerWriter is rows 2 and 3: the last old value of config.json is
// a server's `deferred: true`, the writer's save is refused while W1's folder is
// unavailable (nothing changes) and succeeds after the repair.
func uwRunRefusedServerWriter(t *testing.T, why string, attempt func(api *restAPI) *httptest.ResponseRecorder, saved func(t *testing.T, h *upgradefix.Home)) {
	t.Helper()
	fx := uwRefusalSeed(t, uwRefusalServerConfig(t, uwDeferredServer()), uwOldDeferred)

	st := uwRefusalStart(t, fx, why+", start 1")
	w := attempt(st.api)
	uwRequireSkillsNotListable(t, w, uwWantMountW1, why)
	uwRequireByteIdentical(t, fx, why+": after the refused save")
	_, stillThere := uwStoredServer(t, fx.h)
	assert.True(t, stillThere, "%s: <stored> the server is still in config.json", why)
	st.stop()

	fx.repair()
	st = uwBoot(t, fx.h.Dir)
	uwRequireRow22Repaired(t, st, fx, why+", start 2 after the repair")
	w = attempt(st.api)
	require.Equal(t, http.StatusOK, w.Code, "%s: <after_repair>, the repeated save succeeds; body %s", why, w.Body.String())
	saved(t, fx.h)
}

func uwRowRefusedMCPDelete(t *testing.T) {
	const why = "D13 row 22 DELETE mcp-servers"
	uwRunRefusedServerWriter(t, why,
		func(api *restAPI) *httptest.ResponseRecorder {
			return nsCall(api.HandleMCPServers, http.MethodDelete, "/api/v1/mcp-servers/"+nsServer, "")
		},
		func(t *testing.T, h *upgradefix.Home) {
			_, stillThere := uwStoredServer(t, h)
			assert.False(t, stillThere, "%s: <after_repair>, the repeated removal took the server out of config.json", why)
		})
}

func uwRowRefusedMCPPatch(t *testing.T) {
	const why = "D13 row 22 PATCH mcp-servers"
	uwRunRefusedServerWriter(t, why,
		func(api *restAPI) *httptest.ResponseRecorder {
			return nsCall(api.HandleMCPServers, http.MethodPatch, "/api/v1/mcp-servers/"+nsServer, `{"enabled":false}`)
		},
		func(t *testing.T, h *upgradefix.Home) {
			server, found := uwStoredServer(t, h)
			if assert.True(t, found, "%s: <after_repair>, the server is still stored", why) {
				assert.Equal(t, false, server["enabled"], "%s: <after_repair>, the repeated save disabled it", why)
				assert.NotContains(t, server, "deferred", "%s: <after_repair>, the converted entry holds no deferred member", why)
			}
		})
}

// uwSystemTools wires the gateway's own system-tool dependencies onto this start
// (the production wiring: its Deps.UpdateConfigLocked is config.UpdateConfigFile)
// and returns the registered tool by name.
func uwSystemTools(t *testing.T, st *uwStart) func(name string) tools.Tool {
	t.Helper()
	rc := st.rc
	rc.runningServices = &services{restAPIRef: st.api}
	if rc.centralMCPReg == nil {
		rc.centralMCPReg = tools.NewMCPRegistry()
	}
	rc.wireSystemTools()
	return func(name string) tools.Tool {
		t.Helper()
		tool, ok := rc.centralBuiltinReg.Get(name)
		require.True(t, ok, "the gateway's system-tool wiring registers %s", name)
		return tool
	}
}

// uwListedRevision is the revision list_mcp_servers gives for the server, the
// token remove_mcp_server and add_mcp_server take as expected_revision.
func uwListedRevision(t *testing.T, list tools.Tool, why string) string {
	t.Helper()
	res := list.Execute(context.Background(), map[string]any{"name": nsServer})
	require.False(t, res.IsError, "%s: list_mcp_servers answers: %s", why, res.ForLLM)
	var body struct {
		Servers []struct {
			Name     string `json:"name"`
			Revision string `json:"revision"`
		} `json:"servers"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &body), "%s: list_mcp_servers answers JSON: %s", why, res.ForLLM)
	require.Len(t, body.Servers, 1, "%s: list_mcp_servers names the one server: %s", why, res.ForLLM)
	require.Equal(t, nsServer, body.Servers[0].Name, "%s: the listed server", why)
	require.NotEmpty(t, body.Servers[0].Revision, "%s: the listed revision", why)
	return body.Servers[0].Revision
}

// uwRowRefusedRemoveTool is D13 row 22 with the system agent's writer: the tool
// fails with the same sentence and publishes nothing; the repeated removal after
// the repair succeeds and is published (the control of the live-config reads).
func uwRowRefusedRemoveTool(t *testing.T) {
	const why = "D13 row 22 system agent remove_mcp_server"
	fx := uwRefusalSeed(t, uwRefusalServerConfig(t, uwDeferredServer()), uwOldDeferred)

	st := uwRefusalStart(t, fx, why+", start 1")
	tool := uwSystemTools(t, st)
	revision := uwListedRevision(t, tool("list_mcp_servers"), why)
	res := tool("remove_mcp_server").Execute(context.Background(), map[string]any{"name": nsServer, "confirm": true, "expected_revision": revision})
	assert.True(t, res.IsError, "%s: the tool fails; it answered %s", why, res.ForLLM)
	assert.Contains(t, res.ForLLM, uwSentenceMount, "%s: <diagnostic>, the tool's failure carries the same sentence", why)
	uwRequireByteIdentical(t, fx, why+": after the refused removal")
	assert.Contains(t, st.rc.agentLoop.GetConfig().Tools.MCP.Servers, nsServer, "%s: nothing is published, the live config still holds the server", why)
	assert.Equal(t, revision, uwListedRevision(t, tool("list_mcp_servers"), why+", again"), "%s: the server's revision is the same", why)
	st.stop()

	fx.repair()
	st = uwBoot(t, fx.h.Dir)
	uwRequireRow22Repaired(t, st, fx, why+", start 2 after the repair")
	tool = uwSystemTools(t, st)
	revision = uwListedRevision(t, tool("list_mcp_servers"), why+", after the repair")
	res = tool("remove_mcp_server").Execute(context.Background(), map[string]any{"name": nsServer, "confirm": true, "expected_revision": revision})
	require.False(t, res.IsError, "%s: <after_repair>, the repeated removal succeeds; it answered %s", why, res.ForLLM)
	_, stillThere := uwStoredServer(t, fx.h)
	assert.False(t, stillThere, "%s: <after_repair>, the server is out of config.json", why)
	assert.NotContains(t, st.rc.agentLoop.GetConfig().Tools.MCP.Servers, nsServer, "%s: <after_repair>, the removal is published (the control of the live-config reads)", why)
}

// uwIssueEnvReference stores a credential the way a secret card does (a version
// bound to the exact recipient of the saved server and its environment key) and
// returns its reference.
func uwIssueEnvReference(t *testing.T, st *uwStart, envKey, value string) string {
	t.Helper()
	saved := &config.Config{}
	saved.Tools.MCP.Servers = map[string]config.MCPServerConfig{nsServer: {Enabled: true, Type: "stdio", Command: nsServerCommand}}
	recipients, _, _, err := secretrequest.ResolveRecipient(saved, secretrequest.Input{Server: nsServer, EnvKey: envKey})
	require.NoError(t, err, "fixture: the recipient of %s on %s", envKey, nsServer)
	require.Len(t, recipients, 1, "fixture: one recipient")
	receipt, err := uwCredStore(t, st).CommitCard("uw-request-"+envKey, "uw-session",
		[]credentials.CardValue{{BaseName: secretrequest.ReferenceBase(recipients[0]), Recipient: recipients[0], Value: value}}, time.Now())
	require.NoError(t, err, "fixture: commit the card's secret")
	require.Len(t, receipt.References, 1, "fixture: one stored reference")
	return receipt.References[0]
}

// uwRowAddToolKeepsDeferred is the row 70 addition for add_mcp_server: updating
// the last deferred server through its real permitted update path (attaching
// env_refs) is not refused, because it removes no old value, and the stored
// entry keeps its deferred member.
func uwRowAddToolKeepsDeferred(t *testing.T) {
	const why = "D13 row 22 system agent add_mcp_server"
	fx := uwRefusalSeed(t, uwRefusalServerConfig(t, uwDeferredServer()), uwOldDeferred)

	st := uwRefusalStart(t, fx, why+", start 1")
	tool := uwSystemTools(t, st)
	ref := uwIssueEnvReference(t, st, "API_KEY", "stored-env-secret")
	revision := uwListedRevision(t, tool("list_mcp_servers"), why)
	res := tool("add_mcp_server").Execute(context.Background(), map[string]any{
		"name": nsServer, "env_refs": map[string]any{"API_KEY": ref}, "expected_revision": revision,
	})
	assert.False(t, res.IsError, "%s: the update is not refused (it removes no old value); it answered %s", why, res.ForLLM)
	server, found := uwStoredServer(t, fx.h)
	if assert.True(t, found, "%s: the server is still stored", why) {
		assert.Equal(t, map[string]string{"API_KEY": ref}, upgradefix.StringMap(upgradefix.Child(server, "env_refs")),
			"%s: <stored> the reference is attached", why)
		assert.Equal(t, true, server["deferred"], "%s: <stored> the entry keeps the member its type does not know, deferred", why)
	}
}

// uwCredStore is the credential store the start opened (nsBoot unlocks it with
// the synthetic fixture key).
func uwCredStore(t *testing.T, st *uwStart) *credentials.Store {
	t.Helper()
	require.NotNil(t, st.rc.credStore, "fixture: the start opened its credential store")
	return st.rc.credStore
}

// uwReadCredentials reads credential values from the store. Store.Get decrypts
// from credentials.json on every call (the store keeps only its key in memory),
// so a read-back sees what is on disk, not a cached copy.
func uwReadCredentials(t *testing.T, store *credentials.Store, names ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range names {
		value, err := store.Get(name)
		require.NoError(t, err, "read-back: credential %s", name)
		out[name] = value
	}
	return out
}

// uwRowRefusedWritesNoSecretFirst is W5-01: a PATCH /mcp-servers/{id} that changes
// an environment secret and a header secret of the last deferred server is
// refused before any effect outside config.json: no atomic write is attempted
// and both stored credentials read back unchanged. After the repair the same
// request writes both (the control of both instruments).
func uwRowRefusedWritesNoSecretFirst(t *testing.T) {
	const why = "D13 row 22 W5-01 PATCH mcp-servers"
	const patch = `{"env":{"API_KEY":"new-env-secret"},"headers":{"Authorization":"new-header-secret"}}`
	server := uwDeferredServer()
	server["env_refs"] = map[string]any{"API_KEY": uwEnvCredName}
	server["header_refs"] = map[string]any{"Authorization": uwHeaderCredName}
	fx := uwRefusalSeed(t, uwRefusalServerConfig(t, server), uwOldDeferred)
	writes := uwRecordWrites(t)
	seeded := map[string]string{uwEnvCredName: "old-env-secret", uwHeaderCredName: "old-header-secret"}

	st := uwRefusalStart(t, fx, why+", start 1")
	store := uwCredStore(t, st)
	st.api.credStore = store // the REST writer reads and writes credentials through the start's own store
	for name, value := range seeded {
		require.NoError(t, store.Set(name, value), "fixture: store credential %s", name)
	}
	require.Equal(t, seeded, uwReadCredentials(t, store, uwEnvCredName, uwHeaderCredName), "fixture (instrument): the read-back sees the stored values")
	mark := writes.mark()
	w := nsCall(st.api.HandleMCPServers, http.MethodPatch, "/api/v1/mcp-servers/"+nsServer, patch)
	uwRequireSkillsNotListable(t, w, uwWantMountW1, why)
	assert.Empty(t, writes.since(mark), "%s: W5-01, no atomic write was attempted before the refusal", why)
	uwRequireByteIdentical(t, fx, why+": after the refused save")
	assert.Equal(t, seeded, uwReadCredentials(t, store, uwEnvCredName, uwHeaderCredName), "%s: W5-01, both credentials read back unchanged", why)
	st.stop()

	fx.repair()
	st = uwBoot(t, fx.h.Dir)
	store = uwCredStore(t, st)
	st.api.credStore = store
	mark = writes.mark()
	w = nsCall(st.api.HandleMCPServers, http.MethodPatch, "/api/v1/mcp-servers/"+nsServer, patch)
	require.Equal(t, http.StatusOK, w.Code, "%s: <after_repair>, the same request succeeds; body %s", why, w.Body.String())
	assert.NotEmpty(t, writes.since(mark), "%s: control, the write hook sees the writes of the same request after the repair", why)
	assert.Equal(t, map[string]string{uwEnvCredName: "new-env-secret", uwHeaderCredName: "new-header-secret"},
		uwReadCredentials(t, store, uwEnvCredName, uwHeaderCredName), "%s: control, both credentials hold the new values after the repair", why)
}

// uwRowRefusedListUnreadable is N5-01: while the list of workspaces cannot be
// read the refusal says so (no workspace is named); the reason follows what the
// lock reads now, so the same request on the same start, with the list readable
// again, is refused with the mount reason; after the repair it succeeds.
func uwRowRefusedListUnreadable(t *testing.T) {
	const why = "D13 row 22 N5-01 PATCH security permissions"
	fx := uwRefusalSeed(t, uwRefusalTrustConfig(t), uwOldTrust)

	st := uwRefusalStart(t, fx, why+", start 1")
	folder := fx.h.Path("workspaces")
	info, err := os.Stat(folder)
	require.NoError(t, err, "fixture: the workspaces folder exists")
	require.True(t, info.IsDir(), "fixture: the workspaces path is a folder")
	mode := info.Mode().Perm()
	// The temp folder cannot be removed while a folder inside it has mode 0; this
	// cleanup is registered after the temp folder's own, so it runs first.
	t.Cleanup(func() { _ = os.Chmod(folder, mode) })
	require.NoError(t, os.Chmod(folder, 0), "fixture: take every permission off the workspaces folder")
	_, listErr := os.ReadDir(folder)
	require.ErrorIs(t, listErr, fs.ErrPermission, "fixture (instrument): the list of workspaces cannot be read; a mode of 0 does not bind for root, and this process has uid %d", os.Geteuid())

	w := nsPatch(st.api, `{"skill_trust":"allow"}`)
	uwRequireSkillsNotListable(t, w, uwWantListUnreadable, why+", the list of workspaces cannot be read")
	uwRequireByteIdentical(t, fx, why+": after the refusal for the list")

	require.NoError(t, os.Chmod(folder, mode), "the list of workspaces can be read again")
	w = nsPatch(st.api, `{"skill_trust":"allow"}`)
	uwRequireSkillsNotListable(t, w, uwWantMountW1, why+", the same request on the same start, the list readable again")
	uwRequireByteIdentical(t, fx, why+": after the refusal for the folder")
	st.stop()

	fx.repair()
	st = uwBoot(t, fx.h.Dir)
	uwRequireRow22Repaired(t, st, fx, why+", start 2 after the repair")
	w = nsPatch(st.api, `{"skill_trust":"allow"}`)
	require.Equal(t, http.StatusOK, w.Code, "%s: <after_repair>, the repeated save succeeds; body %s", why, w.Body.String())
	assert.Equal(t, "allow", upgradefix.Path(fx.h.JSON(t, upgradefix.ConfigRel), "sandbox", "skill_trust"), "%s: <after_repair>, trust is stored as allow", why)
}
