//go:build goolm && stdjson

package gateway

// R8 RED tests — V-1 (Mac hands-on 2dc3042ad, fix round R8): on a fresh
// instance no Omnipus tool row shows Allow/Ask/Deny because GET
// /security/permissions serves sandbox.tool_policies as stored, and nothing
// stores the shipped defaults, while the server enforces them. The fail row
// and spec pin three facts:
//
//   - FR-011 / S-04: every tool row shows exactly one value and "Unset" never
//     appears — so the read model's `policies` must be complete for the
//     static catalog even when the file stores no key.
//   - V-1 fail row: what the screen shows must equal what the server
//     enforces. The enforced value of a tool with no stored key is the
//     shipped default (strictest wins with an agent's own value), the same
//     value the runtime reads through config.ReadPersistedToolCeiling — the
//     authority the per-turn skill authority already uses. The Ask filter of
//     the page matches rows only when this equality holds.
//   - Spec line 149 (CA 8174d41, final sentence): "a key with no stored value
//     counts as equal when the request sends the value GET returned for it
//     (the enforced value); nothing is written and no audit entry is made."
//     A real change (a different valid value) is written and audited as
//     today (CA ruling db5edd6, V-1 A).
//
// Every expected value below is derived from the spec or computed from the
// enforced-value authority; none is read off GET's response.
//
// RED today: readPermissionSettings builds `policies` from the stored file
// only, so on the fresh fixture below `policies` carries no catalog entry
// and the CA no-op sentence's equality never holds for an unstored key.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// r8ReadPolicies GETs the read model and returns its `policies` member.
func r8ReadPolicies(t *testing.T, api *restAPI, routes routeTable) map[string]any {
	t.Helper()
	w := getPermissions(t, api, routes)
	require.Equal(t, http.StatusOK, w.Code, "GET /security/permissions must answer, body: %s", w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "body: %s", w.Body.String())
	policies, ok := body["policies"].(map[string]any)
	require.True(t, ok, "C-2 policies must be an object, got: %s", w.Body.String())
	return policies
}

// r8StoredToolPolicies reads sandbox.tool_policies from the stored
// config.json (nil when the file carries none).
func r8StoredToolPolicies(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc struct {
		Sandbox struct {
			ToolPolicies map[string]any `json:"tool_policies"`
		} `json:"sandbox"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	return doc.Sandbox.ToolPolicies
}

// r8DifferentValidValue returns a spec-valid policy word different from got,
// so the real-change control always requests a change.
func r8DifferentValidValue(got string) string {
	if got == "deny" {
		return "ask"
	}
	return "deny"
}

// TestPermissionsGet_ServesTheEnforcedValues is the V-1 pin (FR-011, S-04):
// on a fresh instance, for a tool with no stored key, GET reports the value
// the server enforces — so the screen can show it and the Ask filter can
// match the rows the server enforces as Ask.
func TestPermissionsGet_ServesTheEnforcedValues(t *testing.T) {
	api, routes := newPermissionsAPI(t)
	configPath := filepath.Join(api.homePath, "config.json")

	// Fixture precondition: a fresh instance stores no tool policy key. If a
	// future fixture pre-stores one, this test must switch its unstored key.
	stored := r8StoredToolPolicies(t, configPath)
	require.Nil(t, stored["send_email"], "fixture precondition: send_email has no stored key on a fresh instance")

	enforced, err := config.ReadPersistedToolCeiling(api.homePath)
	require.NoError(t, err, "the enforced-value authority reads the fixture home")
	require.NotEmpty(t, enforced, "the shipped ceiling covers the static catalog")

	policies := r8ReadPolicies(t, api, routes)
	for key := range enforced {
		got, ok := policies[key]
		assert.True(t, ok, "FR-011: %s has no stored key, so GET must report the enforced value, not omit the row", key)
		if !ok {
			continue
		}
		assert.Equal(t, string(enforced[key]), got,
			"V-1: what the screen is told for %s must be the enforced value (shipped default, strictest wins)", key)
	}

	// S-04's Ask filter: the rows GET reports as ask are exactly the rows the
	// server enforces as ask.
	wantAsk := map[string]bool{}
	for key, value := range enforced {
		if value == config.ToolPolicyAsk {
			wantAsk[key] = true
		}
	}
	gotAsk := map[string]bool{}
	for key, value := range policies {
		if value == "ask" {
			gotAsk[key] = true
		}
	}
	assert.Equal(t, wantAsk, gotAsk, "S-04: the Ask filter matches the rows the server enforces as Ask")
}

// TestPermissionsPatch_UnstoredKeyAtItsEnforcedValueIsANoOp pins the CA
// sentence of spec line 149: sending the enforced value for a key that is
// not stored counts as equal — nothing is written and no audit entry is
// made. The control proves the same PATCH with a different valid value is
// written and audited as today (CA ruling V-1 A).
func TestPermissionsPatch_UnstoredKeyAtItsEnforcedValueIsANoOp(t *testing.T) {
	api, routes := newPermissionsAPI(t)
	auditDir := attachTestAuditor(t, api)
	configPath := filepath.Join(api.homePath, "config.json")

	before, err := os.ReadFile(configPath)
	require.NoError(t, err)
	enforced, err := config.ReadPersistedToolCeiling(api.homePath)
	require.NoError(t, err)
	enforcedValue, ok := enforced["send_email"]
	require.True(t, ok, "send_email is a static catalog tool with a shipped default")

	// The CA sentence: the value GET returned for the unstored key changes
	// nothing.
	w := patchPermissions(t, api, routes, `{"policies":{"send_email":"`+string(enforcedValue)+`"}}`)
	require.Equal(t, http.StatusOK, w.Code, "an equal save is accepted, body: %s", w.Body.String())

	after, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(before, after),
		"spec line 149: a key with no stored value counts as equal at the enforced value; nothing is written (file byte-identical)")
	assert.Nil(t, r8StoredToolPolicies(t, configPath)["send_email"],
		"nothing is written: the key stays unstored, so a later default change still reaches the install")
	entries := readAuditEntries(t, auditDir, audit.EventSecuritySettingChange)
	for _, entry := range entries {
		resource, _ := entry["resource"].(string)
		assert.NotContains(t, resource, "sandbox.tool_policies.send_email",
			"spec line 149: no audit entry is made for the equal save")
	}

	// Control (CA ruling V-1 A): a real change is written and audited as
	// today. The requested value differs from what GET returned, so the save
	// is a change.
	real := r8DifferentValidValue(string(enforcedValue))
	entriesBefore := len(readAuditEntries(t, auditDir, audit.EventSecuritySettingChange))
	w = patchPermissions(t, api, routes, `{"policies":{"send_email":"` + real + `"}}`)
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	afterReal, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.False(t, bytes.Equal(before, afterReal), "control: a real change writes the file")
	stored := r8StoredToolPolicies(t, configPath)
	require.Equal(t, real, stored["send_email"], "control: the changed value is stored under sandbox.tool_policies.send_email")
	entries = readAuditEntries(t, auditDir, audit.EventSecuritySettingChange)
	require.Len(t, entries, entriesBefore+1, "control: one EmitSecuritySettingChange per changed key (spec line 150)")
	last := entries[len(entries)-1]
	resource, _ := last["resource"].(string)
	assert.Contains(t, resource, "sandbox.tool_policies.send_email", "control: the entry names the changed resource (spec line 150)")
}
