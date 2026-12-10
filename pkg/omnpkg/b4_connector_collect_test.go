package omnpkg_test

// b4_connector_collect_test.go — B4T-01 and B4T-03: the export side of the
// connector kind (closure, rows, needs_secrets, left-out rows) and the
// reader rule B4C-11 on hand-built fixtures.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestB4ConnectorKindInfo(t *testing.T) {
	info := connectorKindUnderTest(t).Info()
	require.Equal(t, omnpkg.ElementTypeConnector, info.Type)
	require.Equal(t, 1, info.Schema)
	require.Equal(t, "omnipus/connectors/", info.Prefix)
	require.EqualValues(t, 64<<10, info.MaxFileBytes)
	require.Equal(t, 500, info.MaxPerBundle)
	require.Equal(t, omnpkg.OrderConnector, info.Order)
	require.Equal(t, omnpkg.PhaseBeforeAgents, info.WritePhase)
	require.Equal(t, omnpkg.PhaseBeforeAgents, info.PublishPhase)
	require.Empty(t, info.OwnerTypes)
	require.Equal(t, []string{omnpkg.LeftOutTypeConnector}, info.ClaimsLeftOut)
	require.Equal(t, "MCP server", info.LabelOne)
	require.Equal(t, "MCP servers", info.LabelMany)
}

func TestB4ConnectorSourceID(t *testing.T) {
	// field table: "c" + first 16 hex of SHA-256(name)
	require.Equal(t, "c"+"2cf24dba5fb0a30e", omnpkg.ConnectorSourceID("hello"))
	require.NotEqual(t, omnpkg.ConnectorSourceID("GitHub"), omnpkg.ConnectorSourceID("github"))
}

func b4ExportHost(t *testing.T) *credHost {
	h := newCredHost(t)
	h.Config.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"github": {Enabled: true, Command: "/usr/local/bin/npx", Args: []string{"-y", "mcp-server-github", "--token", "ghp_abcdefghijklmnop1234"},
			EnvRefs: map[string]string{"GITHUB_TOKEN": "mcp_github_GITHUB_TOKEN"}, Env: map[string]string{"B_LIT": "x"}, EnvFile: "/home/me/.env"},
		"Zeta":   {URL: "https://user:pw@api.example.com/v1?api_key=sk123&x=1", Type: "http", HeaderRefs: map[string]string{"Authorization": "mcp_Zeta_header_Authorization"}},
		"alpha":  {Command: "uvx", Args: []string{"mcp-server-fetch"}},
		"broken": {}, // no command, no URL
		"unused": {Command: "node"},
	}
	h.Records["w1"] = []byte(`{"id":"w1","tools":{"mcp":{"servers":[{"id":"github"},{"id":"Zeta"},{"id":"missing"},{"id":"github"}]}}}`)
	h.Records["w2"] = []byte(`{"id":"w2","tools":{"mcp":{"servers":[{"id":"alpha"}]}}}`)
	h.Records["w3"] = []byte(`{"id":"w3"}`)
	return h
}

func TestB4ConnectorDependencies(t *testing.T) {
	h := b4ExportHost(t)
	k := connectorKindUnderTest(t)
	got, err := k.Dependencies(h, []omnpkg.ElementRef{
		{Type: omnpkg.ElementTypeAgent, ID: "w1"}, {Type: omnpkg.ElementTypeAgent, ID: "w2"}, {Type: omnpkg.ElementTypeAgent, ID: "w3"},
		{Type: omnpkg.ElementTypeSkill, ID: "notes"},
	})
	require.NoError(t, err)
	// configured only, de-duplicated, ordered by name case ignored
	require.Equal(t, []omnpkg.ElementRef{
		{Type: omnpkg.ElementTypeConnector, ID: "alpha"},
		{Type: omnpkg.ElementTypeConnector, ID: "github"},
		{Type: omnpkg.ElementTypeConnector, ID: "Zeta"},
	}, got)
}

func TestB4ConnectorCatalog(t *testing.T) {
	h := b4ExportHost(t)
	long := strings.Repeat("n", 513)
	h.Config.Tools.MCP.Servers[long] = config.MCPServerConfig{Command: "node"}
	items, err := connectorKindUnderTest(t).Catalog(h)
	require.NoError(t, err)
	byID := map[string]omnpkg.CatalogItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	require.True(t, byID["github"].Exportable)
	require.Equal(t, "connector:github", byID["github"].Ref)
	require.NotEmpty(t, byID["github"].ExcludeEffect)
	require.False(t, byID["broken"].Exportable)
	require.NotEmpty(t, byID["broken"].Reason)
	require.False(t, byID[long].Exportable, "a name over 512 bytes is not exportable")
}

func TestB4ConnectorCollect(t *testing.T) {
	h := b4ExportHost(t)
	h.RunCtx.Selection = &omnpkg.ResolvedSelection{
		AgentIDs: []string{"w1", "w2"},
		Items: []omnpkg.ResolvedItem{
			{Ref: omnpkg.ElementRef{Type: omnpkg.ElementTypeConnector, ID: "github"}, RequiredBy: []string{"agent:w1"}},
		},
	}
	k := connectorKindUnderTest(t)
	kc, err := k.Collect(context.Background(), h, []omnpkg.ElementRef{
		{Type: omnpkg.ElementTypeConnector, ID: "Zeta"}, {Type: omnpkg.ElementTypeConnector, ID: "github"},
		{Type: omnpkg.ElementTypeConnector, ID: "broken"},
	})
	require.NoError(t, err)

	require.Len(t, kc.Elements, 2)
	gh := kc.Elements[0].Element
	require.Equal(t, "github", gh.Name, "ordered by name, case ignored")
	sid := omnpkg.ConnectorSourceID("github")
	require.Equal(t, sid, gh.SourceID)
	require.Equal(t, "connector:"+sid, gh.Ref)
	require.Equal(t, []string{"omnipus/connectors/" + sid + ".json"}, gh.Files)
	require.Equal(t, 1, gh.Schema)
	require.Equal(t, gh.Files[0], kc.Elements[0].Files[0].Path)
	require.EqualValues(t, 0o644, kc.Elements[0].Files[0].Mode)

	// needs_secrets: names only, per connector
	ns := make([]string, 0, len(kc.NeedsSecret))
	for _, n := range kc.NeedsSecret {
		ns = append(ns, n.Kind+"/"+n.UsedByRef+"/"+n.Name)
	}
	require.ElementsMatch(t, []string{
		"connector_env/connector:github/B_LIT", "connector_env/connector:github/GITHUB_TOKEN",
		"connector_header/connector:Zeta/Authorization",
	}, ns)

	// rows: required_by from the selection, removed keys in secret_names
	require.Len(t, kc.Rows, 2)
	row := kc.Rows[0]
	require.Equal(t, "connector:github", row.Ref)
	require.Equal(t, omnpkg.RowActionExport, row.Action)
	require.Equal(t, []string{"agent:w1"}, row.RequiredBy)
	require.True(t, row.AddressCheck)
	require.Contains(t, row.SecretNames, "--token")
	require.Equal(t, "mcp_servers", row.OpenTarget)

	reasons := map[string][]string{}
	for _, lo := range kc.LeftOut {
		reasons[lo.Reason] = append(reasons[lo.Reason], lo.Ref)
	}
	require.Equal(t, []string{"connector:broken"}, reasons[omnpkg.LeftOutReasonNotCarried])
	require.Equal(t, []string{"connector:github"}, reasons[omnpkg.LeftOutReasonHostPath], "env_file")
	require.Equal(t, []string{"connector:Zeta"}, reasons[omnpkg.LeftOutReasonSecretValue], "sign-in part")
	require.Equal(t, []string{"connector:Zeta"}, reasons["query_removed"])
	require.Equal(t, []string{"connector:github"}, reasons["arg_removed"])
	require.Equal(t, []string{"agent:w1"}, reasons["not_configured"])
	for _, lo := range kc.LeftOut {
		if lo.Reason == "not_configured" {
			require.Equal(t, []string{"missing"}, lo.Items)
		}
	}

	require.Len(t, kc.Disclosures, 1)
	require.Equal(t, "connector_address_check", kc.Disclosures[0].Code)
	require.Equal(t, []string{"github", "Zeta"}, kc.Disclosures[0].Items)

	// The guarantee (B4C-09): no stored value or ref string in any output.
	els := make([]omnpkg.ManifestElement, 0, len(kc.Elements))
	for _, e := range kc.Elements {
		els = append(els, e.Element)
	}
	raw, err := json.Marshal([]any{els, kc.LeftOut, kc.NeedsSecret, kc.Rows, kc.Disclosures})
	require.NoError(t, err)
	for _, secret := range []string{"ghp_abcdefghijklmnop1234", "mcp_github_GITHUB_TOKEN", "/home/me/.env", "user:pw", "sk123", "mcp_Zeta_header_Authorization"} {
		require.NotContains(t, string(raw), secret)
	}
}

func TestB4ConnectorCollectNotFound(t *testing.T) {
	h := b4ExportHost(t)
	_, err := connectorKindUnderTest(t).Collect(context.Background(), h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeConnector, ID: "gone"}})
	require.Equal(t, omnpkg.CodeConnectorNotFound, omnpkg.CodeOf(err))
}

func TestB4ConnectorCheck(t *testing.T) {
	k := connectorKindUnderTest(t)
	good := stdioRecord("github", "GITHUB_TOKEN")
	cases := []struct {
		name   string
		mutate func(el *omnpkg.ManifestElement, p memPayload)
		code   string
		reason string
	}{
		{"valid", func(*omnpkg.ManifestElement, memPayload) {}, "", ""},
		{"identity", func(el *omnpkg.ManifestElement, p memPayload) {
			raw := p[el.Files[0]]
			el.SourceID = "c0000000000000000"
			el.Files = []string{"omnipus/connectors/c0000000000000000.json"}
			p[el.Files[0]] = raw
		}, omnpkg.CodeInvalidElement, "identity_mismatch"},
		{"layout", func(el *omnpkg.ManifestElement, _ memPayload) {
			el.Files = append(el.Files, "omnipus/connectors/x.json")
		}, omnpkg.CodeInvalidElement, "file_layout"},
		{"name differs", func(el *omnpkg.ManifestElement, _ memPayload) { el.Name = "other" }, omnpkg.CodeInvalidElement, "bad_name"},
		{"schema", func(el *omnpkg.ManifestElement, _ memPayload) { el.Schema = 2 }, omnpkg.CodeElementSchemaTooNew, ""},
		{"forbidden", func(el *omnpkg.ManifestElement, p memPayload) {
			p[el.Files[0]] = []byte(strings.Replace(string(p[el.Files[0]]), `{"schema":1`, `{"schema":1,"env_refs":{"A":"b"}`, 1))
		}, omnpkg.CodeInvalidElement, "forbidden_field"},
		{"not object", func(el *omnpkg.ManifestElement, p memPayload) { p[el.Files[0]] = []byte(`[1]`) }, omnpkg.CodeInvalidElement, "not_an_object"},
		{"too large", func(el *omnpkg.ManifestElement, p memPayload) { p[el.Files[0]] = make([]byte, 64<<10+1) }, omnpkg.CodeInvalidElement, "too_large"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := memPayload{}
			el := connectorElement(t, p, good)
			tc.mutate(&el, p)
			err := k.Check(el, nil, p)
			if tc.code == "" {
				require.NoError(t, err)
				return
			}
			require.Equal(t, tc.code, omnpkg.CodeOf(err), "%v", err)
			if tc.reason != "" {
				require.Contains(t, err.Error(), "reason="+tc.reason)
			}
		})
	}

	recCases := []struct {
		name   string
		rec    omnpkg.ConnectorRecord
		reason string
	}{
		{"stdio with url", func() omnpkg.ConnectorRecord { r := stdioRecord("a"); r.URL = "https://x"; return r }(), "bad_type"},
		{"stdio no command", func() omnpkg.ConnectorRecord { r := stdioRecord("a"); r.Command = ""; return r }(), "bad_type"},
		{"http with command", omnpkg.ConnectorRecord{Schema: 1, Name: "a", Type: "http", URL: "https://x", Command: "npx", EnvNames: []string{}, HeaderNames: []string{}}, "bad_type"},
		{"bad url", omnpkg.ConnectorRecord{Schema: 1, Name: "a", Type: "sse", URL: "file:///etc/passwd", EnvNames: []string{}, HeaderNames: []string{}}, "bad_url"},
		{"unknown type", omnpkg.ConnectorRecord{Schema: 1, Name: "a", Type: "ws", EnvNames: []string{}, HeaderNames: []string{}}, "bad_type"},
		{"clash", omnpkg.ConnectorRecord{Schema: 1, Name: "a", Type: "stdio", Command: "x", EnvNames: []string{"header_X"}, HeaderNames: []string{"X"}}, "key_name_clash"},
		{"duplicate env", stdioRecord("a", "K", "K"), "bad_name"},
		{"bad server name", stdioRecord("a/b"), "bad_name"},
	}
	for _, tc := range recCases {
		t.Run(tc.name, func(t *testing.T) {
			p := memPayload{}
			el := connectorElement(t, p, tc.rec)
			err := k.Check(el, nil, p)
			require.Equal(t, omnpkg.CodeInvalidElement, omnpkg.CodeOf(err), "%v", err)
			require.Contains(t, err.Error(), "reason="+tc.reason)
		})
	}

	t.Run("too many", func(t *testing.T) {
		p := memPayload{}
		el := connectorElement(t, p, good)
		m := &omnpkg.Manifest{}
		for i := 0; i < 501; i++ {
			m.Elements = append(m.Elements, omnpkg.ManifestElement{Type: omnpkg.ElementTypeConnector})
		}
		require.Equal(t, omnpkg.CodeTooManyConnectors, omnpkg.CodeOf(k.Check(el, m, p)))
		m.Elements = m.Elements[:500]
		require.NoError(t, k.Check(el, m, p))
	})
}
