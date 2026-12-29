package omnpkg

// kind_connector.go — the MCP server kind (epic #1094 landing 1, slice B4,
// spec-b4-connectors r6: B4C-01 to B4C-33; base S3, S8, S9). One ItemKind in
// one file. The cleaning rules are connector_clean.go; this file reads the
// running config through Host, writes it through Host.UpdateConfig and keeps
// its undo state in the journal item (Pending, Before).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/mcp"
)

// Connector kind limits (B4C-08, B4C-11).
const (
	connectorPrefix         = "omnipus/connectors/"
	maxConnectorRecordBytes = 64 << 10
	// maxConnectors is the most connectors one bundle carries (B4C-08:
	// raised to 500 to match the 500-agent limit, founder Q125).
	maxConnectors = 500
	// maxConnectorNameBytes is the PackageElementRef.id limit: a longer
	// server name is listed as not exportable (catalog).
	maxConnectorNameBytes = 512
	// connectorDownloadsLimit bounds the wait for a start that uses the folder.
	connectorDownloadsLimit = 20 * time.Second
)

// Pending markers of a connector item (B4C-18, B4C-29; request R4).
const (
	connectorPendingCred      = "cred:"
	connectorPendingReconcile = "reconcile"
)

// Connector undo parts and leftovers (B4C-18; base U2f, S8 leftovers).
const (
	connectorPartPrefix       = "mcp:"
	connectorLeftoverKey      = "connector_key:"
	connectorLeftoverReconcle = "mcp_reconcile"
)

// Server-written texts (spec-b4 "Screen text").
const (
	connectorExcludeEffect     = "Agents that use it lose this assignment on the other install."
	connectorAddressCheckCode  = "connector_address_check"
	connectorAddressCheckMsg   = "Web addresses and start commands are copied with parts that look like keys removed. Some keys can still be there, for example in the server's host name. Check them before you share this file."
	connectorDetailAdded       = "Added switched off."
	connectorDetailReplaced    = "Settings replaced. Switched off; check it, then switch it on."
	connectorDetailMerged      = "Kept as it is. The imported agents use it."
	connectorNotExportableName = "This MCP server's name is too long to export."
	connectorNotExportableAddr = "This MCP server has no web address and no start command, so it can't be exported."
)

// Left-out reasons of the connector kind (contract R7).
const (
	connectorReasonNotConfigured      = "not_configured"
	connectorReasonQueryRemoved       = "query_removed"
	connectorReasonPathSegmentRemoved = "path_segment_removed"
	connectorReasonArgRemoved         = "arg_removed"
)

// Needs-secrets kinds of a connector (B4C-05).
const (
	NeedsSecretKindConnectorEnv    = "connector_env"
	NeedsSecretKindConnectorHeader = "connector_header"
)

// CredentialInUseChecker is the Host service B4C-29 needs (request R4,
// Host.CredentialInUse): true when anything in the config still references
// the credential name, from the one names-only enumeration the product
// resolves credentials from. Until BE1 adds it to Host, a Host without it
// counts as an enumeration failure: the name is kept and the item stays not
// undone (B4C-29), never deleted on a guess.
type CredentialInUseChecker interface {
	CredentialInUse(name string) (bool, error)
}

// errCredentialCheckUnavailable: the Host cannot say whether a name is used.
var errCredentialCheckUnavailable = errors.New("omnpkg: credential use check unavailable")

// errNoConfigChange: an undo closure found nothing to change; the config
// file is left as it was and the step counts as settled.
var errNoConfigChange = errors.New("omnpkg: no config change")

type connectorKind struct{}

func init() { RegisterKind(connectorKind{}) }

func (connectorKind) Info() KindInfo {
	return KindInfo{
		Type:          ElementTypeConnector,
		Schema:        ConnectorRecordSchema,
		Prefix:        connectorPrefix,
		MaxFileBytes:  maxConnectorRecordBytes,
		MaxPerBundle:  maxConnectors,
		Order:         OrderConnector,
		WritePhase:    PhaseBeforeAgents,
		PublishPhase:  PhaseBeforeAgents,
		LabelOne:      "MCP server",
		LabelMany:     "MCP servers",
		ClaimsLeftOut: []string{LeftOutTypeConnector},
	}
}

// ConnectorSourceID is the bundle source_id of server name (field table):
// "c" + the first 16 hex characters of SHA-256(name).
func ConnectorSourceID(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "c" + hex.EncodeToString(sum[:])[:16]
}

func connectorRecordPath(sourceID string) string { return connectorPrefix + sourceID + ".json" }

func connectorServers(h Host) map[string]config.MCPServerConfig {
	if cfg := h.RunningConfig(); cfg != nil {
		return cfg.Tools.MCP.Servers
	}
	return nil
}

func sortedServerNames(servers map[string]config.MCPServerConfig) []string {
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sortConnectorNames(names)
	return names
}

// sortConnectorNames orders by name, case ignored, then the exact name
// (B4C-01).
func sortConnectorNames(names []string) {
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
}

func (connectorKind) Catalog(h Host) ([]CatalogItem, error) {
	servers := connectorServers(h)
	out := make([]CatalogItem, 0, len(servers))
	for _, name := range sortedServerNames(servers) {
		it := CatalogItem{
			Ref:           ElementTypeConnector + ":" + name,
			Kind:          ElementTypeConnector,
			ID:            name,
			Name:          name,
			Exportable:    true,
			ExcludeEffect: connectorExcludeEffect,
		}
		switch _, cl := CleanConnector(name, servers[name]); {
		case len(name) > maxConnectorNameBytes:
			it.Exportable, it.Reason = false, connectorNotExportableName
		case cl.LeftOut:
			it.Exportable, it.Reason = false, connectorNotExportableAddr
		}
		out = append(out, it)
	}
	return out, nil
}

// agentMCPView is the part of a stored agent record that names its MCP
// servers (tools.mcp.servers[].id).
type agentMCPView struct {
	Tools *struct {
		MCP struct {
			Servers []struct {
				ID string `json:"id"`
			} `json:"servers"`
		} `json:"mcp"`
	} `json:"tools"`
}

func agentServerIDs(h Host, agentID string) ([]string, error) {
	raw, err := h.AgentRecord(agentID)
	if err != nil {
		return nil, err
	}
	var v agentMCPView
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("omnpkg: read MCP servers of agent %s: %w", agentID, err)
	}
	if v.Tools == nil {
		return nil, nil
	}
	ids := make([]string, 0, len(v.Tools.MCP.Servers))
	for _, s := range v.Tools.MCP.Servers {
		if s.ID != "" && !slices.Contains(ids, s.ID) {
			ids = append(ids, s.ID)
		}
	}
	return ids, nil
}

// Dependencies: the configured servers named by the chosen agents (B4C-01).
func (connectorKind) Dependencies(h Host, chosen []ElementRef) ([]ElementRef, error) {
	servers := connectorServers(h)
	seen := map[string]bool{}
	var names []string
	for _, ref := range chosen {
		if ref.Type != ElementTypeAgent {
			continue
		}
		ids, err := agentServerIDs(h, ref.ID)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if _, ok := servers[id]; ok && !seen[id] {
				seen[id] = true
				names = append(names, id)
			}
		}
	}
	sortConnectorNames(names)
	out := make([]ElementRef, 0, len(names))
	for _, n := range names {
		out = append(out, ElementRef{Type: ElementTypeConnector, ID: n})
	}
	return out, nil
}

func (connectorKind) Owned(Host, ElementRef, []string) ([]ElementRef, error) { return nil, nil }

func (connectorKind) Collect(_ context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	servers := connectorServers(h)
	var kc KindCapture
	names := make([]string, 0, len(refs))
	for _, r := range refs {
		if r.Type == ElementTypeConnector {
			names = append(names, r.ID)
		}
	}
	sortConnectorNames(names)
	if len(names) > maxConnectors {
		return kc, newErr(CodeTooManyConnectors, "count", strconv.Itoa(len(names)), "limit", strconv.Itoa(maxConnectors))
	}
	requiredBy := selectionRequiredBy(h)
	var checked []string
	for _, name := range names {
		c, ok := servers[name]
		if !ok {
			return KindCapture{}, newErr(CodeConnectorNotFound, "connector", name)
		}
		exportRef := ElementTypeConnector + ":" + name
		rec, cl := CleanConnector(name, c)
		if cl.LeftOut {
			kc.LeftOut = append(kc.LeftOut, LeftOutItem{
				Type: LeftOutTypeConnector, Reason: LeftOutReasonNotCarried, Ref: exportRef, Items: []string{name},
				Message: name + " is not included: it has no web address and no start command.",
			})
			continue
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			return KindCapture{}, fmt.Errorf("omnpkg: encode connector %q: %w", name, err)
		}
		sid := ConnectorSourceID(name)
		path := connectorRecordPath(sid)
		bf, err := CaptureBytes(h, path, raw, 0o644)
		if err != nil {
			return KindCapture{}, fmt.Errorf("omnpkg: capture connector %q: %w", name, err)
		}
		kc.Elements = append(kc.Elements, BundleElement{
			Element: ManifestElement{
				Type: ElementTypeConnector, Schema: ConnectorRecordSchema, SourceID: sid, Name: name,
				Files: []string{path}, Bytes: int64(len(raw)), Ref: ElementTypeConnector + ":" + sid,
			},
			Files: []BundleFile{bf},
		})
		for _, n := range rec.EnvNames {
			kc.NeedsSecret = append(kc.NeedsSecret, NeedsSecret{Name: n, UsedBy: name, Kind: NeedsSecretKindConnectorEnv, UsedByRef: exportRef})
		}
		for _, n := range rec.HeaderNames {
			kc.NeedsSecret = append(kc.NeedsSecret, NeedsSecret{Name: n, UsedBy: name, Kind: NeedsSecretKindConnectorHeader, UsedByRef: exportRef})
		}
		kc.LeftOut = append(kc.LeftOut, connectorCleaningRows(name, exportRef, cl)...)
		if cl.AddressCheck {
			checked = append(checked, name)
		}
		kc.Rows = append(kc.Rows, ItemRow{
			Ref: exportRef, Kind: ElementTypeConnector, KindLabel: "MCP servers", SourceID: name, Name: name,
			Action: RowActionExport, Bytes: int64(len(raw)), FileCount: 1,
			RequiredBy: requiredBy[exportRef], SecretNames: append(ConnectorSecretNames(rec), cl.RemovedKeys...),
			AddressCheck: cl.AddressCheck, OpenTarget: "mcp_servers", ExcludeEffect: connectorExcludeEffect,
		})
	}
	kc.LeftOut = append(kc.LeftOut, notConfiguredRows(h, servers)...)
	if len(checked) > 0 {
		kc.Disclosures = append(kc.Disclosures, PlanDisclosure{Code: connectorAddressCheckCode, Message: connectorAddressCheckMsg, Items: checked})
	}
	return kc, nil
}

// selectionRequiredBy maps an item ref to the refs that pulled it in.
func selectionRequiredBy(h Host) map[string][]string {
	out := map[string][]string{}
	if sel := h.Run().Selection; sel != nil {
		for _, it := range sel.Items {
			out[it.Ref.Type+":"+it.Ref.ID] = it.RequiredBy
		}
	}
	return out
}

// connectorCleaningRows are the left-out rows of what cleaning removed
// (spec-b4 screen text). Names and counts only, never a value.
func connectorCleaningRows(name, ref string, cl ConnectorCleaning) []LeftOutItem {
	var out []LeftOutItem
	add := func(reason, msg string, items []string) {
		out = append(out, LeftOutItem{Type: LeftOutTypeConnector, Reason: reason, Message: msg, Items: items, Ref: ref})
	}
	if cl.EnvFileDropped {
		add(LeftOutReasonHostPath, "The environment file setting of "+name+" is not included. Set it again after import if the server needs it.", nil)
	}
	if cl.URL.UserinfoRemoved {
		add(LeftOutReasonSecretValue, "The sign-in part of the web address of "+name+" is not included.", nil)
	}
	if len(cl.URL.QueryNamesRemoved) > 0 {
		add(connectorReasonQueryRemoved, "The values after ? in the web address of "+name+" are not included.", cl.URL.QueryNamesRemoved)
	}
	if n := cl.URL.PathSegmentsRemoved; n > 0 {
		add(connectorReasonPathSegmentRemoved, strconv.Itoa(n)+" parts of the address or start arguments of "+name+" looked like keys and were replaced with REMOVED.", nil)
	}
	if n := cl.ArgsRemoved + cl.CommandRemoved; n > 0 {
		add(connectorReasonArgRemoved, strconv.Itoa(n)+" parts of the address or start arguments of "+name+" looked like keys and were replaced with REMOVED.", nil)
	}
	return out
}

// notConfiguredRows: a chosen agent assigned to a server that is not
// configured here (B4C-01), one row per agent.
func notConfiguredRows(h Host, servers map[string]config.MCPServerConfig) []LeftOutItem {
	sel := h.Run().Selection
	if sel == nil {
		return nil
	}
	var out []LeftOutItem
	for _, id := range sel.AgentIDs {
		ids, err := agentServerIDs(h, id)
		if err != nil {
			continue // the agent kind reports an unreadable record itself
		}
		var missing []string
		for _, s := range ids {
			if _, ok := servers[s]; !ok {
				missing = append(missing, s)
			}
		}
		if len(missing) == 0 {
			continue
		}
		sortConnectorNames(missing)
		out = append(out, LeftOutItem{
			Type: LeftOutTypeConnector, Reason: connectorReasonNotConfigured, Items: missing, SourceID: id,
			Ref:     ElementTypeAgent + ":" + id,
			Message: "This agent is assigned to MCP servers that are not set up on this install. The assignments are not included.",
		})
	}
	return out
}

// connectorRecordFields is the set of fields a connector record may hold;
// any other top-level field is refused (B4C-11 forbidden_field).
var connectorForbiddenFields = []string{"env", "env_refs", "env_file", "headers", "header_refs"}

func invalidConnector(el ManifestElement, reason string) *PackageError {
	return newErr(CodeInvalidElement, "element_type", ElementTypeConnector, "element", el.SourceID, "reason", reason)
}

// Check is the reader rule B4C-11 for one connector element.
func (connectorKind) Check(el ManifestElement, m *Manifest, payload PayloadSource) error {
	if m != nil {
		n := 0
		for _, e := range m.Elements {
			if e.Type == ElementTypeConnector {
				n++
			}
		}
		if n > maxConnectors {
			return newErr(CodeTooManyConnectors, "count", strconv.Itoa(n), "limit", strconv.Itoa(maxConnectors))
		}
	}
	if el.Schema > ConnectorRecordSchema {
		return newErr(CodeElementSchemaTooNew, "element", el.SourceID)
	}
	path := connectorRecordPath(el.SourceID)
	if len(el.Files) != 1 || el.Files[0] != path {
		return invalidConnector(el, "file_layout")
	}
	rec, err := readConnectorRecord(el, payload)
	if err != nil {
		return err
	}
	if rec.Name != el.Name || !validServerName(rec.Name) {
		return invalidConnector(el, "bad_name")
	}
	if ConnectorSourceID(rec.Name) != el.SourceID {
		return invalidConnector(el, "identity_mismatch")
	}
	switch rec.Type {
	case ConnectorTypeStdio:
		if rec.Command == "" || rec.URL != "" {
			return invalidConnector(el, "bad_type")
		}
	case ConnectorTypeSSE, ConnectorTypeHTTP:
		if rec.Command != "" || len(rec.Args) > 0 {
			return invalidConnector(el, "bad_type")
		}
		if !MCPURLSchemeValid(rec.URL) {
			return invalidConnector(el, "bad_url")
		}
	default:
		return invalidConnector(el, "bad_type")
	}
	if !uniqueNonEmpty(rec.EnvNames) || !uniqueNonEmpty(rec.HeaderNames) {
		return invalidConnector(el, "bad_name")
	}
	if ConnectorKeyNameClash(rec.EnvNames, rec.HeaderNames) {
		return invalidConnector(el, "key_name_clash")
	}
	return nil
}

// validServerName is the server-name rule F7 (rest_tasks.go::validateEntityID):
// non-empty, no "/", "\", "..", NUL.
func validServerName(n string) bool {
	return n != "" && !strings.ContainsAny(n, "/\\\x00") && !strings.Contains(n, "..")
}

func uniqueNonEmpty(list []string) bool {
	seen := make(map[string]bool, len(list))
	for _, s := range list {
		if s == "" || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

// readConnectorRecord reads the element's record to its end (r3 I9) and
// decodes it strictly: a JSON object of at most 64 KiB, schema 1, no
// forbidden field.
func readConnectorRecord(el ManifestElement, payload PayloadSource) (ConnectorRecord, error) {
	var rec ConnectorRecord
	r, err := payload.Open(connectorRecordPath(el.SourceID))
	if err != nil {
		return rec, err
	}
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, maxConnectorRecordBytes+1))
	if err != nil {
		return rec, err
	}
	if len(raw) > maxConnectorRecordBytes {
		return rec, invalidConnector(el, "too_large")
	}
	if _, err := io.Copy(io.Discard, r); err != nil { // reach EOF so the checksum is verified
		return rec, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return rec, invalidConnector(el, "not_an_object")
	}
	for _, f := range connectorForbiddenFields {
		if _, ok := obj[f]; ok {
			return rec, invalidConnector(el, "forbidden_field")
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&rec); err != nil {
		return rec, invalidConnector(el, "not_an_object")
	}
	if rec.Schema > ConnectorRecordSchema {
		return rec, newErr(CodeElementSchemaTooNew, "element", el.SourceID)
	}
	if rec.Schema != ConnectorRecordSchema {
		return rec, invalidConnector(el, "schema")
	}
	return rec, nil
}

// targetMatch is the outcome of the common zero/one/many rule (B8 D8-2,
// D8-3) for one bundle item.
type targetMatch struct {
	Action  string // add, replace, merge
	Target  string // the chosen candidate (replace, merge)
	Choices []ItemTargetChoice
}

// matchExisting applies B8's matching for one bundle ref: mode new (or no
// candidate, or an explicit Add as new decision) adds; one candidate takes
// the mode's action; several need a chosen target_id among them. Built-in
// targets were removed from candidates by the caller.
func matchExisting(run *RunContext, ref string, candidates []ItemTargetChoice) (targetMatch, error) {
	m := targetMatch{Action: ItemActionAdd}
	if len(candidates) > 1 {
		m.Choices = candidates
	}
	mode := run.Mode
	if mode != ItemActionReplace && mode != ItemActionMerge {
		return m, nil
	}
	d, decided := run.Decisions[ref]
	if decided && d.Action == ItemActionAdd {
		return m, nil
	}
	if decided && d.Action != "" && d.Action != mode {
		return m, newErr(CodeTargetNotAllowed, "ref", ref, "target_id", d.TargetID, "reason", "action_not_in_mode")
	}
	// CA ruling 147: a target_id that is not a candidate is refused, also
	// when there are no candidates; only a row without one adds.
	pick := ""
	switch {
	case decided && d.TargetID != "":
		for _, c := range candidates {
			if c.ID == d.TargetID {
				pick = c.ID
			}
		}
		if pick == "" {
			return m, newErr(CodeTargetNotAllowed, "ref", ref, "target_id", d.TargetID, "reason", "not_a_candidate")
		}
	case len(candidates) == 0:
		return m, nil
	case len(candidates) == 1:
		pick = candidates[0].ID
	default:
		return m, newErr(CodeTargetAmbiguous, "ref", ref, "reason", TargetReasonNoPick)
	}
	m.Action, m.Target = mode, pick
	return m, nil
}

// connectorPlanned is one bundle connector during Plan.
type connectorPlanned struct {
	el  ManifestElement
	rec ConnectorRecord
}

func (k connectorKind) Plan(_ context.Context, h Host, els []ManifestElement, payload PayloadSource, _ bool) (KindPlan, error) {
	var kp KindPlan
	run := h.Run()
	var items []connectorPlanned
	for _, el := range els {
		if el.Type != ElementTypeConnector {
			continue
		}
		if err := k.Check(el, nil, payload); err != nil {
			return KindPlan{}, err
		}
		rec, err := readConnectorRecord(el, payload)
		if err != nil {
			return KindPlan{}, err
		}
		items = append(items, connectorPlanned{el: el, rec: rec})
	}
	if len(items) == 0 {
		return kp, nil
	}
	sort.SliceStable(items, func(i, j int) bool { return connectorNameLess(items[i].rec.Name, items[j].rec.Name) })
	stored, err := h.CredentialNames()
	if err != nil {
		return KindPlan{}, fmt.Errorf("omnpkg: list credential names: %w", err)
	}
	alloc := newConnectorAllocator(connectorServers(h), stored)
	kp.Renames.Connectors = map[string]string{}
	picked := map[string]string{} // target name → bundle ref that picked it
	for n, p := range items {
		ref := p.el.Ref
		if ref == "" {
			ref = ElementTypeConnector + ":" + p.el.SourceID
		}
		m, err := matchExisting(run, ref, alloc.candidates(p.rec.Name))
		if err != nil {
			return KindPlan{}, err
		}
		if m.Target != "" {
			if prev, dup := picked[m.Target]; dup {
				return KindPlan{}, newErr(CodeTargetAmbiguous, "ref", ref, "reason", TargetReasonPickedTwice, "other_ref", prev)
			}
			picked[m.Target] = ref
		}
		it := JournalItem{Ref: ref, Kind: ElementTypeConnector, Action: m.Action, State: ItemStatePlanned, Phase: PhaseBeforeAgents}
		row := ItemRow{
			Ref: ref, Kind: ElementTypeConnector, KindLabel: "MCP servers", SourceID: p.el.SourceID, Name: p.rec.Name,
			Action: m.Action, AddressCheck: p.rec.URL != "" || p.rec.Command != "" || len(p.rec.Args) > 0,
			OpenTarget: "mcp_servers", TargetChoices: m.Choices,
		}
		removed := ConnectorRemovedKeys(p.rec.Command, p.rec.Args, p.rec.URL)
		switch m.Action {
		case ItemActionAdd:
			final, aerr := alloc.allocate(p.rec)
			if aerr != nil {
				return KindPlan{}, aerr
			}
			entry := ConnectorConfigForImport(p.rec, final)
			it.Target = final
			it.Fingerprint, err = ConnectorEntryFingerprint(final, entry)
			if err != nil {
				return KindPlan{}, err
			}
			for _, ref := range ConnectorDerivedRefs(final, p.rec.EnvNames, p.rec.HeaderNames) {
				it.Pending = append(it.Pending, connectorPendingCred+ref)
			}
			row.ProposedName, row.Renamed = final, final != p.rec.Name
			row.SecretNames = append(ConnectorSecretNames(p.rec), removed...)
			row.Details = []string{connectorDetailAdded}
			if row.Renamed {
				kp.Warnings = append(kp.Warnings, Warning{Code: WarnConnectorRenamed, Ref: ref, Items: []string{p.rec.Name, final},
					Message: connectorRenamedMessage(p.rec.Name, final)})
			}
		case ItemActionReplace:
			live := alloc.servers[m.Target]
			entry, newRefs, kept := replaceEntry(p.rec, m.Target, live, alloc)
			it.Target = m.Target
			if it.TargetRevision, err = ConnectorEntryFingerprint(m.Target, live); err != nil {
				return KindPlan{}, err
			}
			if it.Fingerprint, err = ConnectorEntryFingerprint(m.Target, entry); err != nil {
				return KindPlan{}, err
			}
			for _, r := range newRefs {
				it.Pending = append(it.Pending, connectorPendingCred+r)
			}
			row.TargetID, row.TargetName, row.ProposedName = m.Target, m.Target, m.Target
			row.SecretNames = append(notIn(ConnectorSecretNames(p.rec), kept), removed...)
			row.Details = []string{connectorDetailReplaced}
		case ItemActionMerge:
			it.Target = m.Target
			if it.TargetRevision, err = ConnectorEntryFingerprint(m.Target, alloc.servers[m.Target]); err != nil {
				return KindPlan{}, err
			}
			row.TargetID, row.TargetName, row.ProposedName = m.Target, m.Target, m.Target
			row.Details = []string{connectorDetailMerged}
		}
		it.Receipts = "connector-" + strconv.Itoa(n+1)
		kp.Renames.Connectors[p.rec.Name] = it.Target
		kp.Items = append(kp.Items, it)
		kp.Rows = append(kp.Rows, row)
	}
	return kp, nil
}

func connectorNameLess(a, b string) bool {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	if la != lb {
		return la < lb
	}
	return a < b
}

func notIn(list []string, drop map[string]bool) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if !drop[s] {
			out = append(out, s)
		}
	}
	return out
}

// connectorAllocator is the final-name rule B4C-12 over one view of the
// config and the stored credential names.
type connectorAllocator struct {
	servers  map[string]config.MCPServerConfig
	taken    map[string]bool // lower-case names: configured and given earlier
	usedRefs map[string]bool // stored names, configured refs, earlier derived refs
}

func newConnectorAllocator(servers map[string]config.MCPServerConfig, stored []string) *connectorAllocator {
	a := &connectorAllocator{servers: servers, taken: map[string]bool{}, usedRefs: map[string]bool{}}
	for name, c := range servers {
		a.taken[strings.ToLower(name)] = true
		for _, r := range c.EnvRefs {
			a.usedRefs[r] = true
		}
		for _, r := range c.HeaderRefs {
			a.usedRefs[r] = true
		}
	}
	for _, s := range stored {
		a.usedRefs[s] = true
	}
	return a
}

// candidates are the configured servers whose match key equals name's
// (B4C-30), sorted.
func (a *connectorAllocator) candidates(name string) []ItemTargetChoice {
	key := strings.ToLower(strings.TrimSpace(name))
	var names []string
	for n := range a.servers {
		if strings.ToLower(strings.TrimSpace(n)) == key {
			names = append(names, n)
		}
	}
	sortConnectorNames(names)
	out := make([]ItemTargetChoice, 0, len(names))
	for _, n := range names {
		out = append(out, ItemTargetChoice{ID: n, Name: n})
	}
	return out
}

func (a *connectorAllocator) free(cand string, rec ConnectorRecord) bool {
	if a.taken[strings.ToLower(cand)] {
		return false
	}
	for _, r := range ConnectorDerivedRefs(cand, rec.EnvNames, rec.HeaderNames) {
		if a.usedRefs[r] {
			return false
		}
	}
	return true
}

// allocate gives rec its final name (B4C-12) and reserves the name and its
// derived refs for the rest of the bundle.
func (a *connectorAllocator) allocate(rec ConnectorRecord) (string, error) {
	for i := 0; i <= maxImportSuffix; i++ {
		cand := rec.Name
		switch {
		case i == 1:
			cand = rec.Name + "-imported"
		case i > 1:
			cand = rec.Name + "-imported-" + strconv.Itoa(i)
		}
		if a.free(cand, rec) {
			a.taken[strings.ToLower(cand)] = true
			for _, r := range ConnectorDerivedRefs(cand, rec.EnvNames, rec.HeaderNames) {
				a.usedRefs[r] = true
			}
			return cand, nil
		}
	}
	return "", newErr(CodeNameSuffixExhausted, "type", ElementTypeConnector, "name", rec.Name)
}

// replaceEntry builds the entry a Replace writes over live target (B4C-31):
// the bundle's cleaned fields, switched off, and per key name the target's
// literal and ref kept as they were; a name with neither gets a new ref.
// It returns the entry, the new refs (import-owned) and the kept names.
func replaceEntry(rec ConnectorRecord, target string, live config.MCPServerConfig, a *connectorAllocator) (config.MCPServerConfig, []string, map[string]bool) {
	out := ConnectorConfigForImport(rec, target)
	out.EnvRefs, out.HeaderRefs = nil, nil
	kept := map[string]bool{}
	var newRefs []string
	keep := func(name string, lit, refs map[string]string, outLit, outRefs *map[string]string, derive func(string) string) {
		v, hasLit := lit[name]
		r, hasRef := refs[name]
		if hasLit {
			if *outLit == nil {
				*outLit = map[string]string{}
			}
			(*outLit)[name] = v
		}
		if hasRef {
			if *outRefs == nil {
				*outRefs = map[string]string{}
			}
			(*outRefs)[name] = r
		}
		if hasLit || hasRef {
			kept[name] = true
			return
		}
		nr := derive(name)
		if *outRefs == nil {
			*outRefs = map[string]string{}
		}
		(*outRefs)[name] = nr
		if a == nil || !a.usedRefs[nr] {
			newRefs = append(newRefs, nr)
		}
	}
	for _, n := range rec.EnvNames {
		keep(n, live.Env, live.EnvRefs, &out.Env, &out.EnvRefs, func(k string) string { return ConnectorEnvRef(target, k) })
	}
	for _, n := range rec.HeaderNames {
		keep(n, live.Headers, live.HeaderRefs, &out.Headers, &out.HeaderRefs, func(k string) string { return ConnectorHeaderRef(target, k) })
	}
	return out, newRefs, kept
}

// Write writes one connector item: the batch of one (B4C-14).
func (k connectorKind) Write(ctx context.Context, h Host, it *JournalItem, payload PayloadSource) error {
	return k.WriteBatch(ctx, h, []*JournalItem{it}, payload)
}

// connectorBeforeName is the private before-image file of a Replace item.
func connectorBeforeName(it *JournalItem) string {
	return "connector-" + strings.TrimPrefix(it.Ref, ElementTypeConnector+":") + ".before"
}

// WriteBatch writes every connector item of the phase in ONE
// Host.UpdateConfig (B4C-14, base I6, W2): before-images first (W3), every
// item applying, then the one config write whose own outcome sets each
// item's state (E1–E3).
func (connectorKind) WriteBatch(_ context.Context, h Host, items []*JournalItem, payload PayloadSource) error {
	if len(items) == 0 {
		return nil
	}
	recs := make([]ConnectorRecord, len(items))
	for i, it := range items {
		sid := strings.TrimPrefix(it.Ref, ElementTypeConnector+":")
		rec, err := readConnectorRecord(ManifestElement{SourceID: sid, Name: ""}, payload)
		if err != nil {
			return err
		}
		recs[i] = rec
	}
	// W3: the before-image of each Replace, one synced private file, before
	// the item is checkpointed applying.
	servers := connectorServers(h)
	for _, it := range items {
		if it.Action != ItemActionReplace || it.Before != "" {
			continue
		}
		live, ok := servers[it.Target]
		if !ok {
			continue // gone since the plan: the closure refuses it
		}
		name := connectorBeforeName(it)
		if err := writePrivateJSON(h.Run().Private, name, live); err != nil {
			return fmt.Errorf("omnpkg: write before-image of connector %q: %w", it.Target, err)
		}
		it.Before = name
	}
	for _, it := range items {
		it.State = ItemStateApplying
		if err := h.Checkpoint(it); err != nil {
			return err
		}
	}
	written := make([]string, len(items))
	stored, err := h.CredentialNames()
	if err != nil {
		return fmt.Errorf("omnpkg: list credential names: %w", err)
	}
	var refusal error
	res, uerr := h.UpdateConfig(func(cfg *config.Config) error {
		cur := cfg.Tools.MCP.Servers
		next := make(map[string]config.MCPServerConfig, len(items))
		alloc := newConnectorAllocator(cur, stored)
		for i, it := range items {
			entry, err := connectorEntryToWrite(it, recs[i], cur, alloc)
			if err != nil {
				refusal = err
				return err
			}
			if it.Action == ItemActionMerge {
				continue
			}
			if written[i], err = ConnectorEntryFingerprint(it.Target, entry); err != nil {
				refusal = err
				return err
			}
			next[it.Target] = entry
		}
		if cfg.Tools.MCP.Servers == nil && len(next) > 0 {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{}
		}
		for name, e := range next {
			cfg.Tools.MCP.Servers[name] = e
		}
		return nil
	})
	switch res.Persistence {
	case PersistenceDone:
		for i, it := range items {
			if it.Action == ItemActionMerge {
				it.State = ItemStateUnchanged
			} else {
				it.State, it.WrittenFingerprint = ItemStateWritten, written[i]
			}
		}
	case PersistenceNone:
		for _, it := range items {
			it.State = ItemStateRefused
		}
	default:
		if uerr == nil {
			uerr = errors.New("omnpkg: connector config write outcome unknown")
		}
		return fmt.Errorf("omnpkg: write MCP servers: %w", uerr)
	}
	for _, it := range items {
		if err := h.Checkpoint(it); err != nil {
			return err
		}
	}
	if res.Persistence == PersistenceNone {
		if refusal != nil {
			return refusal
		}
		if uerr == nil {
			uerr = errors.New("omnpkg: MCP server config not saved")
		}
		return fmt.Errorf("omnpkg: write MCP servers: %w", uerr)
	}
	return nil
}

// connectorEntryToWrite re-checks item it against the config inside the
// write's lock and returns the entry to write: an add's name and refs still
// free (B4C-12 (a), (b)), a replace's or merge's target still at
// TargetRevision (B4C-31, B4C-32).
func connectorEntryToWrite(it *JournalItem, rec ConnectorRecord, cur map[string]config.MCPServerConfig, alloc *connectorAllocator) (config.MCPServerConfig, error) {
	switch it.Action {
	case ItemActionAdd:
		if !alloc.free(it.Target, rec) {
			return config.MCPServerConfig{}, newErr(CodeTargetChanged, "target", it.Target, "reason", UndoneReasonChangedSincePreview)
		}
		alloc.taken[strings.ToLower(it.Target)] = true
		for _, r := range ConnectorDerivedRefs(it.Target, rec.EnvNames, rec.HeaderNames) {
			alloc.usedRefs[r] = true
		}
		return ConnectorConfigForImport(rec, it.Target), nil
	case ItemActionReplace, ItemActionMerge:
		live, ok := cur[it.Target]
		if !ok {
			return config.MCPServerConfig{}, newErr(CodeTargetChanged, "target", it.Target)
		}
		fp, err := ConnectorEntryFingerprint(it.Target, live)
		if err != nil {
			return config.MCPServerConfig{}, err
		}
		if fp != it.TargetRevision {
			return config.MCPServerConfig{}, newErr(CodeTargetChanged, "target", it.Target)
		}
		if it.Action == ItemActionMerge {
			return live, nil
		}
		entry, _, _ := replaceEntry(rec, it.Target, live, nil)
		return entry, nil
	}
	return config.MCPServerConfig{}, fmt.Errorf("omnpkg: connector item %s has action %q", it.Ref, it.Action)
}

func writePrivateJSON(p PrivateStore, name string, v any) error {
	if p == nil {
		return errReceiptsUnnamed
	}
	if ok, _ := SafeFileName(name); !ok {
		return fmt.Errorf("omnpkg: unsafe private file name %q", name)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w, err := p.Create(name)
	if err != nil {
		return err
	}
	if _, err := w.Write(raw); err != nil {
		_ = w.Close()
		return err
	}
	return w.Close()
}

func readPrivateJSON(p PrivateStore, name string, v any) error {
	if p == nil {
		return errReceiptsUnnamed
	}
	r, err := p.Open(name)
	if err != nil {
		return err
	}
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func (connectorKind) Publish(context.Context, Host, *JournalItem) error { return nil }

// connectorPart is the one undo part of a connector entry (U2f).
func connectorPart(name string) string { return connectorPartPrefix + name }

func connectorLiveParts(servers map[string]config.MCPServerConfig, name string) (UndoParts, error) {
	parts := UndoParts{}
	if c, ok := servers[name]; ok {
		fp, err := ConnectorEntryFingerprint(name, c)
		if err != nil {
			return nil, err
		}
		parts[connectorPart(name)] = fp
	}
	return parts, nil
}

// Undo is the one undo of a connector item (B4C-18, B4C-28, B4C-29,
// B4C-33), live and at start-up. Only a written item is owned; an applying
// one is kept and listed as unverified (L-O); every other state is never
// touched.
func (connectorKind) Undo(ctx context.Context, h Host, it JournalItem) error {
	switch it.State {
	case ItemStateWritten, ItemStatePublished:
	case ItemStateApplying:
		it.State, it.KeptReason = ItemStateKept, UndoKeptUnverifiedItem
		return h.Checkpoint(&it)
	default:
		return nil // planned, refused, unchanged, kept, undone: not owned
	}
	run := h.Run()
	var before *config.MCPServerConfig
	if it.Action == ItemActionReplace {
		var b config.MCPServerConfig
		if it.Before == "" || readPrivateJSON(run.Private, it.Before, &b) != nil {
			return fmt.Errorf("omnpkg: before_image_missing:%s", it.Ref)
		}
		before = &b
	}
	// Step 1: the reconcile marker first, so a crash after the config write
	// still reconciles (B4C-18 step 2).
	if !slices.Contains(it.Pending, connectorPendingReconcile) {
		it.Pending = append(it.Pending, connectorPendingReconcile)
		if err := h.Checkpoint(&it); err != nil {
			return err
		}
	}
	if err := undoConnectorEntry(h, run.Guard, it, before); err != nil {
		return err
	}
	// Step 2: one reconcile after the entry was removed or restored. A server
	// that is gone also ends its running test and loses its download folder;
	// the marker stays until that is done, so a repeated undo does it again.
	var testErr error
	if before == nil {
		testErr = mcp.CancelRetries(h.Home(), it.Target)
	}
	if err := h.ReconcileMCP(); err != nil {
		return fmt.Errorf("omnpkg: %s: %w", connectorLeftoverReconcle, errors.Join(err, testErr))
	}
	if before == nil {
		if err := errors.Join(testErr, removeConnectorDownloads(ctx, h, it.Target)); err != nil {
			return fmt.Errorf("omnpkg: clean up after connector %q: %w", it.Target, err)
		}
	}
	it.Pending = slices.DeleteFunc(it.Pending, func(p string) bool { return p == connectorPendingReconcile })
	if err := h.Checkpoint(&it); err != nil {
		return err
	}
	// Step 3: the import-owned credential names nothing uses any more.
	if err := undoConnectorCredentials(h, &it); err != nil {
		return err
	}
	it.State = ItemStateUndone
	return h.Checkpoint(&it)
}

// removeConnectorDownloads deletes the download folder of the removed server
// name, unless a server was added again under that name.
func removeConnectorDownloads(ctx context.Context, h Host, name string) error {
	// The person may have left the page: delete the folder all the same.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), connectorDownloadsLimit)
	defer cancel()
	return mcp.RemoveServerCache(ctx, h.Home(), name, func() bool {
		_, again := connectorServers(h)[name]
		return again
	})
}

// undoConnectorEntry settles the config entry. An added server leaves as any
// removed server does: with the agents' assignments and permission entries
// for it (agentstore.RemoveMCPServers). A replaced entry is restored under
// the same name, so its assignments stay.
func undoConnectorEntry(h Host, guard *UndoGuard, it JournalItem, before *config.MCPServerConfig) error {
	if before != nil {
		return writeConnectorUndo(h, guard, it, before)
	}
	_, err := agentstore.RemoveMCPServers(h.Home(), h.ConfigPath(), []string{it.Target},
		func() error { return writeConnectorUndo(h, guard, it, nil) })
	return err
}

// writeConnectorUndo removes an added entry or restores a replaced one in
// one UpdateConfig; under person undo the guard runs inside that hold. It
// returns an error also when that is saved but the running settings could not
// take it in; a repeated undo then saves the same settings again for them.
func writeConnectorUndo(h Host, guard *UndoGuard, it JournalItem, before *config.MCPServerConfig) error {
	part := connectorPart(it.Target)
	applied, appliedErr := connectorUndoApplied(h, it.Target, before)
	if appliedErr != nil {
		return appliedErr
	}
	var guardErr error
	res, err := h.UpdateConfig(func(cfg *config.Config) error {
		servers := cfg.Tools.MCP.Servers
		live, ok := servers[it.Target]
		endHash := UndoEndAbsent
		if before != nil {
			fp, err := ConnectorEntryFingerprint(it.Target, *before)
			if err != nil {
				return err
			}
			endHash = fp
		}
		if guard != nil {
			parts, err := connectorLiveParts(servers, it.Target)
			if err != nil {
				return err
			}
			if err := CheckUndoParts(guard.Approved, guard.Marks, parts, []string{part}); err != nil {
				guardErr = err
				return err
			}
		}
		// Already settled: the add is gone, or the restore already holds.
		if !ok && before == nil {
			if !applied {
				return nil
			}
			return errNoConfigChange
		}
		if ok && before != nil {
			if fp, err := ConnectorEntryFingerprint(it.Target, live); err == nil && fp == endHash {
				if !applied {
					return nil
				}
				return errNoConfigChange
			}
		}
		if guard != nil {
			if err := guard.Mark(map[string]string{part: endHash}); err != nil {
				guardErr = err
				return err
			}
		}
		if before == nil {
			delete(servers, it.Target)
			config.DropMCPServerPolicies(cfg.Sandbox.ToolPolicies, it.Target, slices.Collect(maps.Keys(servers)))
			return nil
		}
		if servers == nil {
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{}
		}
		cfg.Tools.MCP.Servers[it.Target] = *before
		return nil
	})
	switch {
	case guardErr != nil:
		return guardErr
	case errors.Is(err, errNoConfigChange):
		return nil
	case res.Persistence == PersistenceDone && err != nil:
		return fmt.Errorf("omnpkg: undo of connector %q saved, but not in use yet: %w", it.Target, err)
	case res.Persistence == PersistenceDone:
		return nil
	case err == nil:
		return fmt.Errorf("omnpkg: undo of connector %q not saved", it.Target)
	}
	return fmt.Errorf("omnpkg: undo of connector %q: %w", it.Target, err)
}

// connectorUndoApplied reports whether the running settings already are as the
// undo leaves them: without the server name, or with its entry before.
func connectorUndoApplied(h Host, name string, before *config.MCPServerConfig) (bool, error) {
	live, ok := connectorServers(h)[name]
	if !ok || before == nil {
		return !ok && before == nil, nil
	}
	running, err := ConnectorEntryFingerprint(name, live)
	if err != nil {
		return false, err
	}
	want, err := ConnectorEntryFingerprint(name, *before)
	return running == want, err
}

// undoConnectorCredentials deletes each import-owned credential name in
// Pending that nothing references any more (B4C-29); a name in use is
// dropped without deleting. An unanswerable use check keeps the name.
func undoConnectorCredentials(h Host, it *JournalItem) error {
	var names []string
	for _, p := range it.Pending {
		if n, ok := strings.CutPrefix(p, connectorPendingCred); ok {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	checker, _ := h.(CredentialInUseChecker)
	var del, left []string
	var causes []error
	for _, n := range names {
		if checker == nil {
			left = append(left, n)
			continue
		}
		used, err := checker.CredentialInUse(n)
		switch {
		case err != nil:
			left = append(left, n)
			causes = append(causes, err)
		case !used:
			del = append(del, n)
		}
	}
	if len(del) > 0 {
		res, err := h.DeleteCredentials(del)
		switch {
		case err != nil:
			left = append(left, del...)
			causes = append(causes, err)
		case res.Persistence != PersistenceDone:
			left = append(left, del...)
			causes = append(causes, fmt.Errorf("omnpkg: credential delete not persisted (%s)", res.Persistence))
		}
	}
	keep := map[string]bool{}
	for _, n := range left {
		keep[connectorPendingCred+n] = true
	}
	it.Pending = slices.DeleteFunc(it.Pending, func(p string) bool {
		return strings.HasPrefix(p, connectorPendingCred) && !keep[p]
	})
	if err := h.Checkpoint(it); err != nil {
		return err
	}
	if len(left) == 0 {
		return nil
	}
	sort.Strings(left)
	keys := make([]string, 0, len(left))
	for _, n := range left {
		keys = append(keys, connectorLeftoverKey+it.Target+"/"+connectorKeyOf(it.Target, n))
	}
	cause := errCredentialCheckUnavailable
	if checker != nil {
		cause = errors.New("omnpkg: credential clean-up incomplete")
	}
	return errors.Join(append([]error{fmt.Errorf("%w: %s", cause, strings.Join(keys, ", "))}, causes...)...)
}

// connectorKeyOf is the KEY part of a derived ref mcp_<server>_<KEY>.
func connectorKeyOf(server, ref string) string {
	return strings.TrimPrefix(ref, "mcp_"+server+"_")
}

// Present: this item's step is complete (base I5, D8-18): an add written
// and its entry present; a replace written and holding what it wrote; a
// merge unchanged with its target present.
func (connectorKind) Present(_ context.Context, h Host, it JournalItem) (bool, error) {
	live, ok := connectorServers(h)[it.Target]
	switch {
	case !ok:
		return false, nil
	case it.State == ItemStateUnchanged:
		return it.Action == ItemActionMerge || it.Action == ItemActionReplace, nil
	case it.State != ItemStateWritten && it.State != ItemStatePublished:
		return false, nil
	case it.Action == ItemActionReplace:
		fp, err := ConnectorEntryFingerprint(it.Target, live)
		return err == nil && fp == it.WrittenFingerprint, err
	}
	return true, nil
}

// Changed is the person-undo check (B4C-18, base I30, U2f): one part
// mcp:<name>; changed when the entry is gone or differs from what the
// import wrote.
func (connectorKind) Changed(_ context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	parts, err := connectorLiveParts(connectorServers(h), it.Target)
	if err != nil {
		return true, "The MCP server's settings could not be read.", nil, err
	}
	fp, ok := parts[connectorPart(it.Target)]
	switch {
	case !ok:
		return true, "The MCP server was deleted after the import.", parts, nil
	case fp != it.WrittenFingerprint:
		return true, "The MCP server was changed after the import.", parts, nil
	}
	return false, "", parts, nil
}

var (
	_ BatchWriter   = connectorKind{}
	_ ChangeChecker = connectorKind{}
)

// connectorRenamedMessage is the text of connector_renamed (CA ruling 191
// item 1).
func connectorRenamedMessage(name, final string) string {
	return "A connector named \"" + name + "\" already exists here, so this one is added as \"" + final + "\"."
}
