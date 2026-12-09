package gateway

// T14: spec-base I32, S15, section 2.1, DBASE-2/7; CA194, CA209 CQ1/3,
// CA210; contracts/components/schemas/PackageCatalog.yaml. Expectations were
// planned before reading handler output. Registered HTTP/auth, BuildCatalog,
// the wire mapper, and real skill/connector dependency readers stay real.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
)

const (
	baseCatalogPath  = "/api/v1/packages/catalog"
	baseCatalogOwner = "t14-owner"
	baseCatalogRoot  = "t14-catalog-root"
	baseCatalogOwned = "t14-catalog-owned"
	baseCatalogBlank = "t14-catalog-blank"
)

// A spec-derived DBASE-7 instrument fixture, NOT a captured handler response:
// root dependency, owned row, unticked owner option, unavailable history.
const baseCatalogExample = `{
  "scopes":[{"scope":"everything","label":"Everything","available":true,"default_types":["memory","knowledge","files"]}],
  "kinds":[{"kind":"agent","label_one":"agent","label_many":"Agents","available":true,"root_eligible":true},
           {"kind":"agent_memory","label_one":"memory","label_many":"Memory","available":true,"root_eligible":false,"include_option":"memory"}],
  "items":[{"ref":"agent:writer","kind":"agent","id":"writer","name":"Writer","exportable":true,"agent_kind":"main","requires":["skill:notes"]},
           {"ref":"skill:notes","kind":"skill","id":"notes","name":"Notes","exportable":true,"requires":[]},
           {"ref":"agent_memory:writer","kind":"agent_memory","id":"writer","name":"Writer memory","exportable":true,"requires":[],"owner":"agent:writer","bytes":7}],
  "options":[{"type":"memory","label":"Memory","description":"Include the owner's notes.","available":true,"owner_kinds":["agent"],"default_on":false},
             {"type":"chat_history","label":"Chat history","description":"Past chats.","available":false,"unavailable_reason":"Chat history comes in a later version.","owner_kinds":["agent"],"default_on":false}]
}`

// Faults/recording are scoped to a unique test home in T14's isolated child.
// Only that child registers probe kinds; the shared gateway test process keeps
// its real registry unchanged. No production hook or registry replacement.
var baseCatalogProbeHomes = struct {
	sync.Mutex
	byHome map[string]*baseCatalogProbeState
}{byHome: map[string]*baseCatalogProbeState{}}

type baseCatalogProbeState struct {
	sync.Mutex
	failCatalog      bool
	failDependencies bool
	catalogCalls     int
	dependencyCalls  [][]omnpkg.ElementRef
}

type baseCatalogProbeKind struct {
	*gwLoopKind // Existing inert read methods; import methods are not exercised.
	variant     string
}

func baseCatalogRegisterProbeKinds() {
	for i, variant := range []string{baseCatalogRoot, baseCatalogOwned, baseCatalogBlank} {
		base := newGWLoopKind(10)
		base.info = omnpkg.KindInfo{
			Type: variant, Schema: 1, Prefix: "omnipus/" + variant + "/",
			Order: 980 + i, WritePhase: 10, PublishPhase: 10,
			LabelOne: "catalog probe", LabelMany: "Catalog probes",
		}
		if variant == baseCatalogOwned {
			base.info.OwnerTypes = []string{omnpkg.ElementTypeAgent}
			base.info.IncludeOption = omnpkg.IncludeMemory
		}
		if variant == baseCatalogBlank {
			// CA210 expressly forbids hiding a registered kind by its labels.
			base.info.LabelOne, base.info.LabelMany = "", ""
		}
		omnpkg.RegisterKind(&baseCatalogProbeKind{gwLoopKind: base, variant: variant})
	}
}

func baseCatalogProbeFor(h omnpkg.Host) *baseCatalogProbeState {
	baseCatalogProbeHomes.Lock()
	defer baseCatalogProbeHomes.Unlock()
	return baseCatalogProbeHomes.byHome[h.Home()]
}

func (k *baseCatalogProbeKind) Catalog(h omnpkg.Host) ([]omnpkg.CatalogItem, error) {
	s := baseCatalogProbeFor(h)
	if s == nil {
		return nil, nil
	}
	s.Lock()
	defer s.Unlock()
	switch k.variant {
	case baseCatalogRoot:
		s.catalogCalls++
		if s.failCatalog {
			return nil, errors.New("T14 Catalog fault")
		}
		return []omnpkg.CatalogItem{{
			Ref: baseCatalogRoot + ":root", Kind: baseCatalogRoot, ID: "root",
			Name: "Root probe", Exportable: true, Requires: []string{"skill:t14-used"},
			ExcludeEffect: "The probe is not included.",
		}}, nil
	case baseCatalogOwned:
		return []omnpkg.CatalogItem{{
			Ref: baseCatalogOwned + ":notes", Kind: baseCatalogOwned, ID: "notes",
			Name: "Owned notes", Exportable: true, Owner: "agent:" + baseCatalogOwner, Bytes: 7,
		}}, nil
	default:
		return nil, nil
	}
}

func (k *baseCatalogProbeKind) Dependencies(h omnpkg.Host, chosen []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	s := baseCatalogProbeFor(h)
	if s == nil || k.variant != baseCatalogRoot {
		return nil, nil
	}
	s.Lock()
	defer s.Unlock()
	s.dependencyCalls = append(s.dependencyCalls, append([]omnpkg.ElementRef(nil), chosen...))
	for _, ref := range chosen {
		if s.failDependencies && ref == (omnpkg.ElementRef{Type: omnpkg.ElementTypeAgent, ID: baseCatalogOwner}) {
			return nil, errors.New("T14 Dependencies fault")
		}
	}
	return nil, nil
}

func baseCatalogSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	path := filepath.Join(filepath.Dir(gatewayTestCallerFile(t)), "..", "..", "contracts", "components", "schemas", "PackageCatalog.yaml")
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(newYAMLSchemaLoader(t))
	schema, err := compiler.Compile("file://" + path)
	require.NoError(t, err, "compile authoritative PackageCatalog contract")
	return schema
}

func baseCatalogStrict(raw []byte) (gen.PackageCatalog, error) {
	var got gen.PackageCatalog
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		return got, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return got, fmt.Errorf("catalog has trailing data: %w", err)
		}
		return got, errors.New("catalog has a trailing JSON value")
	}
	return got, nil
}

func baseCatalogRequire(t *testing.T, schema *jsonschema.Schema, res packageHTTP) gen.PackageCatalog {
	t.Helper()
	require.Equal(t, http.StatusOK, res.Code, "registered catalog GET, not a 501 not_built stub: %s", res.Body)
	require.Contains(t, res.Hdr.Get("Content-Type"), "application/json")
	var value any
	require.NoError(t, json.Unmarshal(res.Body, &value))
	require.NoError(t, schema.Validate(value), "real HTTP output must obey the whole contract")
	got, err := baseCatalogStrict(res.Body)
	require.NoError(t, err, "strict generated PackageCatalog decode")
	require.NotNil(t, got.Scopes, "scopes must be present and non-null")
	require.NotNil(t, got.Kinds, "kinds must be present and non-null")
	require.NotNil(t, got.Items, "items must be present and non-null")
	require.NotNil(t, got.Options, "options must be present and non-null")
	return got
}

func baseCatalogGET(t *testing.T, api *restAPI) packageHTTP {
	t.Helper()
	return serveRegisteredPackage(t, api, packageAuthRequest(t, http.MethodGet, baseCatalogPath, nil))
}

func baseCatalogInstallSkill(t *testing.T, api *restAPI, slug string) {
	t.Helper()
	dir := filepath.Join(api.homePath, "skills", slug)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	body := "---\nname: " + slug + "\ndescription: T14 local skill fixture\n---\n# Notes\nWrite notes.\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o600))
}

func baseCatalogProbeFixture(t *testing.T) (*restAPI, *baseCatalogProbeState) {
	t.Helper()
	api := packageAPI(t)
	baseCatalogInstallSkill(t, api, "t14-used")
	seedListedAgent(t, api, config.AgentConfig{
		ID: baseCatalogOwner, Name: "Probe owner", Type: config.AgentTypeCustom, Skills: []string{"t14-used"},
	})
	state := &baseCatalogProbeState{}
	baseCatalogProbeHomes.Lock()
	baseCatalogProbeHomes.byHome[api.homePath] = state
	baseCatalogProbeHomes.Unlock()
	return api, state
}

func baseCatalogRequireWholeError(t *testing.T, res packageHTTP) {
	t.Helper()
	require.Equal(t, http.StatusInternalServerError, res.Code, "one failed kind must fail the WHOLE catalog: %s", res.Body)
	require.Contains(t, res.Hdr.Get("Content-Type"), "application/json")
	var got gen.ErrorResponse
	dec := json.NewDecoder(bytes.NewReader(res.Body))
	dec.DisallowUnknownFields()
	require.NoError(t, dec.Decode(&got), "writePackageErr must produce the generated error carrier, never a partial catalog")
	require.NotEmpty(t, got.Error, "the failure needs an explicit error, not an empty success")
	var obj map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(res.Body, &obj))
	for _, field := range []string{"scopes", "kinds", "items", "options"} {
		require.NotContains(t, obj, field, "no partial %s after a kind failure", field)
	}
}

// The single parent permits exactly one gateway test symbol to run. No t.Parallel:
// fixtures use their own homes and real environment-backed bearer authentication.
func TestBaseCatalogT14(t *testing.T) {
	if os.Getenv(baseCatalogChildEnv) != "1" {
		baseCatalogChildVerified = false
		// Register before the executor so removing its call cannot pass silently.
		// No T14 selection means no guard is registered.
		t.Cleanup(func() {
			require.True(t, baseCatalogChildVerified, "T14 isolation executor did not confirm all 30 child PASS witnesses")
		})
		baseCatalogRunIsolated(t)
		return
	}
	baseCatalogRegisterProbeKinds()
	schema := baseCatalogSchema(t)
	t.Run("contract_instrument", func(t *testing.T) { baseCatalogInstrument(t, schema) })
	t.Run("registered_get_strict_nonnull_catalog_not_stub", func(t *testing.T) {
		got := baseCatalogRequire(t, schema, baseCatalogGET(t, packageAPI(t)))
		require.Empty(t, got.Items, "empty install must not invent catalog items")
		names := make([]string, 0, len(got.Scopes))
		for _, scope := range got.Scopes {
			names = append(names, string(scope.Scope))
		}
		sort.Strings(names)
		require.Equal(t, []string{"agents", "everything", "pick", "workspace"}, names, "section 2.1 export scopes")
	})
	t.Run("post_is_405", func(t *testing.T) {
		api := packageAPI(t)
		res := serveRegisteredPackage(t, api, packageAuthRequest(t, http.MethodPost, baseCatalogPath, nil))
		require.Equal(t, http.StatusMethodNotAllowed, res.Code, "catalog is GET-only: %s", res.Body)
	})
	t.Run("no_token_is_401", func(t *testing.T) {
		api := packageAPI(t)
		// Positive control: same real registration/auth with the fixture bearer.
		baseCatalogRequire(t, schema, baseCatalogGET(t, api))
		req := packageAuthRequest(t, http.MethodGet, baseCatalogPath, nil)
		req.Header.Del("Authorization")
		res := serveRegisteredPackage(t, api, req)
		require.Equal(t, http.StatusUnauthorized, res.Code, "absence of token, not an inaccessible route: %s", res.Body)
	})
	t.Run("agents_excluded_and_folded_name_then_id_order", baseCatalogAgents)
	t.Run("requires_real_assigned_skills_and_connectors_only", func(t *testing.T) { baseCatalogDependencies(t, schema) })
	t.Run("registered_root_owned_and_blank_label_rows", func(t *testing.T) { baseCatalogRows(t, schema) })
	t.Run("catalog_failure_is_whole_500", func(t *testing.T) { baseCatalogFailure(t, schema, false) })
	t.Run("dependencies_failure_is_whole_500", func(t *testing.T) { baseCatalogFailure(t, schema, true) })
	t.Run("history_unavailable_options_unticked_and_everything_defaults", func(t *testing.T) { baseCatalogOptions(t, schema) })
}

func baseCatalogAgents(t *testing.T) {
	api := packageAPI(t)
	// Scrambled b/A/a insertion distinguishes case-sensitive sort, insertion
	// order and a missing ID tie-break. Expected IDs derive from DBASE-2.
	for _, a := range []config.AgentConfig{
		{ID: "custom-b", Name: "b", Type: config.AgentTypeCustom},
		{ID: "custom-z", Name: "A", Type: config.AgentTypeCustom},
		{ID: "custom-a", Name: "a", Type: config.AgentTypeCustom},
		{ID: "t14-locked", Name: "Locked", Type: config.AgentTypeCustom, Locked: true},
		{ID: "t14-core", Name: "Core", Type: config.AgentTypeCore},
		{ID: "t14-system", Name: "System", Type: config.AgentTypeSystem},
	} {
		seedListedAgent(t, api, a)
	}
	// Shipped identities deliberately lack Locked/core/system flags: this
	// independently catches removal of identity-based built-in exclusion.
	for _, id := range []coreagent.CoreAgentID{
		coreagent.IDJim, coreagent.IDMia, coreagent.IDOmnipus,
		coreagent.IDWorker, coreagent.IDPlanner, coreagent.IDResearcher,
		coreagent.IDJudge, coreagent.IDPlanSupervisor,
	} {
		seedListedAgent(t, api, config.AgentConfig{ID: string(id), Name: "Built in", Type: config.AgentTypeCustom})
	}
	got := baseCatalogRequire(t, baseCatalogSchema(t), baseCatalogGET(t, api))
	var ids, names []string
	for _, item := range got.Items {
		if item.Kind == "agent" {
			ids, names = append(ids, item.Id), append(names, item.Name)
			require.Equal(t, "agent:"+item.Id, item.Ref)
			require.True(t, item.Exportable)
			require.NotNil(t, item.AgentKind)
			require.Equal(t, "main", string(*item.AgentKind))
			require.Equal(t, []string{}, item.Requires, "unassigned fixture agents have no dependencies")
		}
	}
	require.Equal(t, []string{"custom-a", "custom-z", "custom-b"}, ids, "ONLY eligible agents, folded name then ID")
	require.Equal(t, []string{"a", "A", "b"}, names, "preserve display case, do not case-fold the display name")
}

func baseCatalogDependencies(t *testing.T, schema *jsonschema.Schema) {
	api := packageAPI(t)
	for _, slug := range []string{"t14-used", "t14-unused"} {
		baseCatalogInstallSkill(t, api, slug)
	}
	cfg := api.agentLoop.GetConfig()
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"t14-used":   {Enabled: true, Type: "http", URL: "https://synthetic.invalid/used"},
		"t14-unused": {Enabled: true, Type: "http", URL: "https://synthetic.invalid/unused"},
	}
	seedListedAgent(t, api, config.AgentConfig{
		ID: baseCatalogOwner, Name: "Owner", Type: config.AgentTypeCustom, Skills: []string{"t14-used"},
		Tools: &config.AgentToolsCfg{MCP: config.AgentMCPToolsCfg{Servers: []config.AgentMCPServerBinding{{ID: "t14-used"}}}},
	})
	seedListedAgent(t, api, config.AgentConfig{ID: "t14-unassigned", Name: "Unassigned", Type: config.AgentTypeCustom})
	got := baseCatalogRequire(t, schema, baseCatalogGET(t, api))
	requiredBy := map[string][]string{}
	var installed []string
	for _, item := range got.Items {
		switch item.Kind {
		case "agent":
			requiredBy[item.Id] = item.Requires
		case "skill", "connector":
			installed = append(installed, item.Ref)
		}
	}
	sort.Strings(installed)
	require.Equal(t, []string{"connector:t14-unused", "connector:t14-used", "skill:t14-unused", "skill:t14-used"}, installed,
		"positive controls: assigned AND unassigned objects really exist in the catalog")
	deps := append([]string{}, requiredBy[baseCatalogOwner]...)
	sort.Strings(deps)
	require.Equal(t, []string{"connector:t14-used", "skill:t14-used"}, deps, "CQ1: actual assignments, not every installed object")
	require.Equal(t, []string{}, requiredBy["t14-unassigned"], "another agent must not inherit the owner's dependencies")
}

func baseCatalogRows(t *testing.T, schema *jsonschema.Schema) {
	api, _ := baseCatalogProbeFixture(t)
	got := baseCatalogRequire(t, schema, baseCatalogGET(t, api))
	seen := map[string]int{}
	for _, item := range got.Items {
		switch item.Ref {
		case baseCatalogRoot + ":root":
			seen[item.Ref]++
			raw, err := json.Marshal(item)
			require.NoError(t, err)
			require.JSONEq(t, `{"ref":"t14-catalog-root:root","kind":"t14-catalog-root","id":"root","name":"Root probe","exportable":true,"requires":["skill:t14-used"],"exclude_effect":"The probe is not included."}`, string(raw))
		case baseCatalogOwned + ":notes":
			seen[item.Ref]++
			raw, err := json.Marshal(item)
			require.NoError(t, err)
			require.JSONEq(t, `{"ref":"t14-catalog-owned:notes","kind":"t14-catalog-owned","id":"notes","name":"Owned notes","exportable":true,"requires":[],"owner":"agent:t14-owner","bytes":7}`, string(raw))
		}
	}
	require.Equal(t, map[string]int{baseCatalogRoot + ":root": 1, baseCatalogOwned + ":notes": 1}, seen)
	kindSeen := map[string]int{}
	for _, kind := range got.Kinds {
		require.NotContains(t, []string{"session", "workspace_memory"}, kind.Kind, "CA210: reserved, not registered")
		switch kind.Kind {
		case baseCatalogRoot, baseCatalogOwned, baseCatalogBlank:
			kindSeen[kind.Kind]++
			require.True(t, kind.Available)
			require.NotNil(t, kind.RootEligible)
			require.Equal(t, kind.Kind != baseCatalogOwned, *kind.RootEligible)
			if kind.Kind == baseCatalogOwned {
				require.NotNil(t, kind.IncludeOption)
				require.Equal(t, "memory", *kind.IncludeOption)
			}
			if kind.Kind == baseCatalogBlank {
				require.Equal(t, "", kind.LabelOne)
				require.Equal(t, "", kind.LabelMany)
			} else {
				require.Equal(t, "catalog probe", kind.LabelOne)
				require.Equal(t, "Catalog probes", kind.LabelMany)
			}
		}
	}
	require.Equal(t, map[string]int{baseCatalogRoot: 1, baseCatalogOwned: 1, baseCatalogBlank: 1}, kindSeen,
		"registered kinds, including the CA210 blank-label probe, must not be hidden")
	memory := 0
	for _, option := range got.Options {
		if option.Type == "memory" {
			memory++
			require.True(t, option.Available, "the registered owned probe enables its Include option")
			require.Contains(t, option.OwnerKinds, "agent", "owned-kind metadata must reach the option's owner mapping")
			if option.DefaultOn != nil {
				require.False(t, *option.DefaultOn, "DBASE-7/CA210: the actual selected owner does not tick its option")
			}
		}
	}
	require.Equal(t, 1, memory, "DBASE-7: one unticked memory option for the actual owner fixture")
}

func baseCatalogFailure(t *testing.T, schema *jsonschema.Schema, dependencies bool) {
	api, state := baseCatalogProbeFixture(t)
	healthy := baseCatalogRequire(t, schema, baseCatalogGET(t, api))
	refs := make([]string, 0, len(healthy.Items))
	for _, item := range healthy.Items {
		refs = append(refs, item.Ref)
	}
	require.Contains(t, refs, "agent:"+baseCatalogOwner, "positive control: real agent frontier exists")
	require.Contains(t, refs, baseCatalogRoot+":root", "positive control: the same kind can supply a good row")
	state.Lock()
	require.Equal(t, 1, state.catalogCalls, "healthy Catalog edge was reached")
	require.Equal(t, [][]omnpkg.ElementRef{{{Type: omnpkg.ElementTypeAgent, ID: baseCatalogOwner}}}, state.dependencyCalls,
		"Dependencies must receive the real chosen agent, not an empty frontier")
	state.failDependencies, state.failCatalog = dependencies, !dependencies
	state.Unlock()
	baseCatalogRequireWholeError(t, baseCatalogGET(t, api))
	state.Lock()
	defer state.Unlock()
	if dependencies {
		require.Equal(t, 1, state.catalogCalls, "dependency failure stops before another Catalog pass")
	} else {
		require.Equal(t, 2, state.catalogCalls, "the failing Catalog edge was reached, not another 500")
	}
	require.Equal(t, [][]omnpkg.ElementRef{
		{{Type: omnpkg.ElementTypeAgent, ID: baseCatalogOwner}},
		{{Type: omnpkg.ElementTypeAgent, ID: baseCatalogOwner}},
	}, state.dependencyCalls, "fault edge reached with the exact real agent on both requests")
}

func baseCatalogOptions(t *testing.T, schema *jsonschema.Schema) {
	got := baseCatalogRequire(t, schema, baseCatalogGET(t, packageAPI(t)))
	optionTypes := make([]string, 0, len(got.Options))
	history := 0
	for _, option := range got.Options {
		optionTypes = append(optionTypes, option.Type)
		// default_on is optional in the contract; omitted false is legal.
		if option.DefaultOn != nil {
			require.False(t, *option.DefaultOn, "CA210: no option is ticked outside scope defaults: %s", option.Type)
		}
		if option.Type == "chat_history" {
			history++
			require.False(t, option.Available, "section 2.1: chat_history is ALWAYS unavailable")
			require.NotNil(t, option.UnavailableReason)
			require.NotEmpty(t, strings.TrimSpace(*option.UnavailableReason), "history must explain unavailability")
		}
	}
	sort.Strings(optionTypes)
	require.Equal(t, []string{"chat_history", "files", "knowledge", "memory"}, optionTypes, "section 2.1 Include options")
	require.Equal(t, 1, history, "history is listed exactly once, never silently omitted")
	everything := 0
	for _, scope := range got.Scopes {
		if string(scope.Scope) == "everything" {
			everything++
			require.NotNil(t, scope.DefaultTypes)
			var types []string
			for _, typ := range *scope.DefaultTypes {
				types = append(types, string(typ))
			}
			require.Equal(t, []string{"memory", "knowledge", "files"}, types, "spec 2.1: not a mirrored implementation constant")
			require.Equal(t, omnpkg.EverythingDefaultTypes, types, "the same server default drives scope choices")
		} else {
			// S5/R4: types absent means none, except for Everything.
			defaultCount := 0
			if scope.DefaultTypes != nil {
				defaultCount = len(*scope.DefaultTypes)
			}
			require.Equal(t, 0, defaultCount, "S5/R4: non-Everything scope %s must tick no include options", scope.Scope)
		}
	}
	require.Equal(t, 1, everything, "Everything scope appears exactly once")
}

func baseCatalogInstrument(t *testing.T, schema *jsonschema.Schema) {
	fresh := func() map[string]any {
		var doc map[string]any
		require.NoError(t, json.Unmarshal([]byte(baseCatalogExample), &doc))
		return doc
	}
	t.Run("complete_spec_example_round_trips", func(t *testing.T) {
		require.NoError(t, schema.Validate(fresh()), "positive control: validator can accept a real spec-shaped catalog")
		got, err := baseCatalogStrict([]byte(baseCatalogExample))
		require.NoError(t, err)
		raw, err := json.Marshal(got)
		require.NoError(t, err)
		require.JSONEq(t, baseCatalogExample, string(raw), "generated carrier preserves the full DBASE-7 example")
	})
	for _, member := range []string{"root", "scopes", "kinds", "items", "options"} {
		t.Run("reject_unknown_"+member, func(t *testing.T) {
			doc := fresh()
			if member == "root" {
				doc["surprise"] = true
			} else {
				rows, ok := doc[member].([]any)
				require.True(t, ok)
				row, ok := rows[0].(map[string]any)
				require.True(t, ok)
				row["surprise"] = true
			}
			require.Error(t, schema.Validate(doc), "contract additionalProperties:false at %s", member)
			raw, err := json.Marshal(doc)
			require.NoError(t, err)
			_, err = baseCatalogStrict(raw)
			require.ErrorContains(t, err, `unknown field "surprise"`, "generated strict decode must reject, not discard")
		})
	}
	for _, field := range []string{"scopes", "kinds", "items", "options"} {
		t.Run("reject_missing_"+field, func(t *testing.T) {
			doc := fresh()
			delete(doc, field)
			require.Error(t, schema.Validate(doc), "required array %s cannot be absent", field)
		})
		t.Run("reject_null_"+field, func(t *testing.T) {
			doc := fresh()
			doc[field] = nil
			require.Error(t, schema.Validate(doc), "required array %s cannot be null", field)
		})
	}
	for _, tc := range []struct{ member, field string }{
		{"scopes", "scope"}, {"kinds", "label_one"}, {"items", "requires"}, {"options", "owner_kinds"},
	} {
		t.Run("reject_missing_"+tc.member+"_"+tc.field, func(t *testing.T) {
			doc := fresh()
			rows, ok := doc[tc.member].([]any)
			require.True(t, ok)
			row, ok := rows[0].(map[string]any)
			require.True(t, ok)
			delete(row, tc.field)
			require.Error(t, schema.Validate(doc), "required nested field %s.%s", tc.member, tc.field)
		})
	}
	t.Run("reject_invalid_scope_enum", func(t *testing.T) {
		doc := fresh()
		rows, ok := doc["scopes"].([]any)
		require.True(t, ok)
		row, ok := rows[0].(map[string]any)
		require.True(t, ok)
		row["scope"] = "invented-scope"
		require.Error(t, schema.Validate(doc), "scope is a closed contract enum")
	})
}
