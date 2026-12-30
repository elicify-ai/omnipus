package omnpkg

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// ExportSource is the store edge the gateway fills (ADR D1): the engine never
// reads the data folder around the stores. An error the source returns as a
// *PackageError (for example agent_not_found) is passed through unchanged.
type ExportSource interface {
	// AgentRecord returns the stored record JSON for id.
	AgentRecord(id string) ([]byte, error)
	// AgentHomeDir returns the agent's home folder (holds SOUL.md / AGENT.md).
	AgentHomeDir(id string) (string, error)
	// IsCoreAgent reports built-in / system / shipped-subagent agents (D4).
	IsCoreAgent(id string) bool
}

// exportRemovedFields are the top-level record fields Field mapping removes at
// export (home path, timestamps, lock flag, skill grants).
var exportRemovedFields = []string{"workspace", "created_at", "updated_at", "locked", "skill_grants", "programs"}

// exportRemovedSubagentFields are the retired/unused subagents fields (ADR A3).
var exportRemovedSubagentFields = []string{"allow_agents", "model"}

// executorRuntimeFields are the host-specific, possibly secret executor
// values that never travel: removed at export, ignored at import (Field
// mapping rows subagents.executor.*; spec D6 amended).
var executorRuntimeFields = []string{"cli_path", "cli_args", "env_overrides"}

// NeedsSecretKindExecutorEnv is the needs_secrets kind of an external
// worker's removed environment override (FR-014).
const NeedsSecretKindExecutorEnv = "executor_env"

// NeedsSecretKindProgram is the needs_secrets kind of a connected program
// switched on for the exported agent (connected programs FR-022). Name is
// the program entry id. Neither the token nor the switch travels: the
// shared login is entered on the target under Settings -> Programs.
const NeedsSecretKindProgram = "program"

// Export packs the selected agents into w as one format 3 bundle (manifest
// first, then each agent's files in name order; B2A-05, B2A-06, Field mapping
// Export column, FR-018 bounded source reads). Every agent is captured and
// every refusal answered before the first byte is written to w.
func Export(ctx context.Context, src ExportSource, sel Selection, w io.Writer) error {
	agents, err := collectBundle(ctx, src, sel)
	if err != nil {
		return err
	}
	leftOut, err := bundleLeftOut(agents, effectiveTypes(sel, ScopeAgents))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ids := make([]string, 0, len(agents))
	for _, a := range agents {
		ids = append(ids, a.id)
	}
	return writeBundle(w, bundleHeader{
		scope:     ScopeAgents,
		selection: &ManifestSelection{Scope: ScopeAgents, AgentIDs: ids},
		leftOut:   leftOut,
		needs:     bundleNeedsSecrets(agents),
		createdAt: time.Now().UTC().Truncate(time.Second),
	}, agentBundleElements(agents))
}

// bundleAgent is one captured agent with its source ID.
type bundleAgent struct {
	id string
	*exportedAgent
}

// checkSelection refuses no ID, more than MaxBundleAgents IDs and the same ID
// twice with export_selection_invalid (B2A-03).
func checkSelection(sel Selection) error {
	switch n := len(sel.AgentIDs); {
	case n == 0:
		return newErr(CodeExportSelectionInvalid, "reason", "select at least one agent")
	case n > MaxBundleAgents:
		return newErr(CodeExportSelectionInvalid, "reason", "select at most 50 agents", "count", strconv.Itoa(n))
	}
	seen := make(map[string]bool, len(sel.AgentIDs))
	for _, id := range sel.AgentIDs {
		if seen[id] {
			return newErr(CodeExportSelectionInvalid, "reason", "the same agent is selected twice", "agent_id", id)
		}
		seen[id] = true
	}
	return nil
}

// collectBundle checks the selection, captures every selected agent in
// selection order (the first refusal wins and names its agent in
// details.agent_id, B2A-03) and returns them in bundle order: name with letter
// case ignored, then source ID (B2A-05).
func collectBundle(ctx context.Context, src ExportSource, sel Selection) ([]bundleAgent, error) {
	if err := checkSelection(sel); err != nil {
		return nil, err
	}
	return collectAgents(ctx, src, sel.AgentIDs)
}

// collectAgents captures the agents ids in that order (a core agent is
// refused with core_agent_not_exportable at its place) and returns them in
// bundle order: name, then ID.
func collectAgents(ctx context.Context, src ExportSource, ids []string) ([]bundleAgent, error) {
	agents := make([]bundleAgent, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if src.IsCoreAgent(id) {
			return nil, newErr(CodeCoreAgentNotExportable, "agent_id", id)
		}
		agent, err := collectAgentFiles(src, id)
		if err != nil {
			return nil, withAgentID(err, id)
		}
		agents = append(agents, bundleAgent{id: id, exportedAgent: agent})
	}
	slices.SortStableFunc(agents, func(a, b bundleAgent) int {
		if c := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); c != 0 {
			return c
		}
		return strings.Compare(a.id, b.id)
	})
	return agents, nil
}

// AgentLocker is implemented by an ExportSource that can hold one agent's
// entity lock while the export reads its files (agentstore.Store.
// CaptureForExport; large files LJ-05, DLJ-3): read runs under the lock, and
// no store write to that agent happens meanwhile. A source without it is
// read without a lock (tests, the landed Export).
type AgentLocker interface {
	CaptureAgent(id string, read func() error) error
}

// capturedAgent is one agent of an ExportToFile run: its element with files
// captured through the run's sink (memory under the budget, else the private
// store), its own left_out rows and its needs_secrets. No file bytes or
// stored record are kept here.
type capturedAgent struct {
	id, name string
	kind     string // the review's agent kind (main, worker, external_worker)
	element  BundleElement
	leftOut  []LeftOutItem
	needs    []NeedsSecret
}

// captureAgents captures the agents ids for ExportToFile (DLJ-3): each under
// its own entity lock when src is an AgentLocker, with the landed reads and
// refusals (collectAgentFiles), then every file through CaptureBytes so the
// run holds at most the sink's memory budget whatever the agent count. The
// result is in bundle order: name with letter case ignored, then ID.
func captureAgents(ctx context.Context, h Host, src ExportSource, ids []string) ([]capturedAgent, error) {
	locker, _ := src.(AgentLocker)
	out := make([]capturedAgent, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if src.IsCoreAgent(id) {
			return nil, newErr(CodeCoreAgentNotExportable, "agent_id", id)
		}
		var ca capturedAgent
		read := func() error {
			a, err := collectAgentFiles(src, id)
			if err != nil {
				return withAgentID(err, id)
			}
			ca, err = captureAgent(h, id, a)
			return err
		}
		var err error
		if locker != nil {
			err = locker.CaptureAgent(id, read)
		} else {
			err = read()
		}
		if err != nil {
			return nil, err
		}
		out = append(out, ca)
	}
	slices.SortStableFunc(out, func(a, b capturedAgent) int {
		if c := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); c != 0 {
			return c
		}
		return strings.Compare(a.id, b.id)
	})
	return out, nil
}

// captureAgent turns one read agent into its captured form; the bytes a
// holds are dropped with it.
func captureAgent(h Host, id string, a *exportedAgent) (capturedAgent, error) {
	own, err := planLeftOut(a)
	if err != nil {
		return capturedAgent{}, fmt.Errorf("omnpkg: agent %s: %w", id, err)
	}
	for i := range own {
		own[i].SourceID = id
	}
	files := make([]BundleFile, 0, len(a.files))
	for _, f := range a.files {
		bf, err := CaptureBytes(h, f.path, f.body, 0o644)
		if err != nil {
			return capturedAgent{}, err
		}
		files = append(files, bf)
	}
	return capturedAgent{
		id: id, name: a.name, kind: a.kind, leftOut: own, needs: a.needsSecrets(id),
		element: BundleElement{
			Element: ManifestElement{Type: ElementTypeAgent, Schema: AgentSchemaVersion, SourceID: id, Name: a.name},
			Files:   files,
		},
	}, nil
}

// withAgentID adds details.agent_id to a coded refusal about one agent that
// does not name it yet (B2A-03); other errors pass through unchanged.
func withAgentID(err error, id string) error {
	var pe *PackageError
	if !errors.As(err, &pe) {
		return err
	}
	if pe.Detail == nil {
		pe.Detail = map[string]string{}
	}
	if _, ok := pe.Detail["agent_id"]; !ok {
		pe.Detail["agent_id"] = id
	}
	return err
}

// bundleNeedsSecrets lists every agent's needs_secrets rows in bundle order.
func bundleNeedsSecrets(agents []bundleAgent) []NeedsSecret {
	out := make([]NeedsSecret, 0, len(agents))
	for _, a := range agents {
		out = append(out, a.needsSecrets(a.id)...)
	}
	return out
}

// packagedFile is one payload entry in package order.
type packagedFile struct {
	path string
	body []byte
}

// exportedAgent is one agent's captured package content.
type exportedAgent struct {
	files    []packagedFile
	name     string
	envNames []string // removed executor environment-override names (FR-014)
	programs []string // switched-on connected programs, declared not carried (FR-022)
	// stored is the record as the store returned it, before cleaning. Only
	// the export review reads it, to say which removed settings were present
	// (names only; B1 left_out rules). It never enters the package.
	stored []byte
	kind   string // the review's agent kind (main, worker, external_worker)
}

// needsSecrets lists what the target must supply, in package order: the
// removed executor environment-override names (FR-014), then the switched-on
// connected programs (#1960 FR-022). Export and the export review share it, so
// the review shows exactly the package's needs_secrets.
func (a *exportedAgent) needsSecrets(id string) []NeedsSecret {
	// Non-nil even when empty (the package writes needs_secrets as []);
	// append grows it for the programs.
	secrets := make([]NeedsSecret, 0, len(a.envNames))
	for _, n := range a.envNames {
		secrets = append(secrets, NeedsSecret{Name: n, UsedBy: id, Kind: NeedsSecretKindExecutorEnv})
	}
	for _, p := range a.programs {
		secrets = append(secrets, NeedsSecret{Name: p, UsedBy: id, Kind: NeedsSecretKindProgram})
	}
	return secrets
}

// collectAgentFiles reads and cleans the record and captures SOUL.md and
// AGENT.md, applying the export refusals (FR-010, FR-011, FR-018, FR-019).
// An external worker has no native prompt: its SOUL.md is never packaged
// (Field mapping row SOUL.md) and its runtime values are removed.
func collectAgentFiles(src ExportSource, id string) (*exportedAgent, error) {
	raw, err := src.AgentRecord(id)
	if err != nil {
		return nil, sourceErr("read agent record", err)
	}
	// The stored record is bounded like every other agent file (B2A-04).
	if len(raw) > MaxAgentFileBytes {
		return nil, newErr(CodeAgentFileUnreadable, "file", AgentRecordName, "check", CheckTooLarge, "agent_id", id)
	}
	v, err := parseRecordView(raw)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: agent %s: stored record is not valid JSON: %w", id, err)
	}
	ac := v.asAgentConfig()
	switch {
	case v.isCoreType():
		return nil, newErr(CodeCoreAgentNotExportable, "agent_id", id)
	case ac.IsWorker() && blank(v.Description):
		return nil, fieldErr(CodeElementNotCreatable, "description", "a worker needs a description")
	}
	external := ac.IsExternalCLIWorker()
	home, err := src.AgentHomeDir(id)
	if err != nil {
		return nil, sourceErr("resolve agent home", err)
	}
	var soul []byte
	if !external {
		var soulPresent bool
		soul, soulPresent, err = readSourceFile(home, AgentSoulName)
		if err != nil {
			return nil, err
		}
		if !soulPresent || blank(string(soul)) {
			return nil, newErr(CodeAgentPromptMissing, "agent_id", id)
		}
	}
	agentMD, mdPresent, err := readSourceFile(home, AgentInstructionsNm)
	if err != nil {
		return nil, err
	}
	record, envNames, err := cleanRecordForExport(raw)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: agent %s: %w", id, err)
	}
	files := []packagedFile{{path: agentRecordPath(id), body: record}}
	if !external {
		files = append(files, packagedFile{path: agentSoulPath(id), body: soul})
	}
	if mdPresent {
		files = append(files, packagedFile{path: agentInstructionsPath(id), body: agentMD})
	}
	kind := PlanKindMain
	switch {
	case external:
		kind = PlanKindExternalWorker
	case ac.IsWorker():
		kind = PlanKindWorker
	}
	return &exportedAgent{files: files, name: v.Name, envNames: envNames, programs: exportedPrograms(v.Programs),
		stored: raw, kind: kind}, nil
}

// sourceErr passes a coded source error through and wraps any other.
func sourceErr(what string, err error) error {
	var pe *PackageError
	if errors.As(err, &pe) {
		return err
	}
	return fmt.Errorf("omnpkg: %s: %w", what, err)
}

// readSourceFile reads home/name without following links, as a regular file
// only, bounded to MaxAgentFileBytes (FR-018). An absent file reports
// present=false; every other problem refuses with agent_file_unreadable.
// name is one of the fixed file names (SOUL.md, AGENT.md): a name that is not
// a plain local path is refused before anything is opened.
func readSourceFile(home, name string) ([]byte, bool, error) {
	unreadable := func(check string) error {
		return newErr(CodeAgentFileUnreadable, "file", name, "check", check)
	}
	if !filepath.IsLocal(name) {
		return nil, false, unreadable(CheckUnreadable)
	}
	path := filepath.Join(home, name)
	before, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, unreadable(CheckUnreadable)
	}
	if before.Mode()&fs.ModeSymlink != 0 {
		return nil, false, unreadable(CheckLink)
	}
	if !before.Mode().IsRegular() {
		return nil, false, unreadable(CheckNotRegular)
	}
	// A file nobody may read (mode 000) is refused the same way whether or
	// not the gateway runs with privileges that would bypass the mode.
	if before.Mode().Perm()&0o444 == 0 {
		return nil, false, unreadable(CheckUnreadable)
	}
	if before.Size() > MaxAgentFileBytes {
		return nil, false, unreadable(CheckTooLarge)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, unreadable(CheckUnreadable)
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil {
		return nil, false, unreadable(CheckUnreadable)
	}
	// The path was swapped between the check and the open (for example for a
	// link): refuse rather than read what it points at now.
	if !os.SameFile(before, after) {
		return nil, false, unreadable(CheckLink)
	}
	body, err := io.ReadAll(io.LimitReader(f, MaxAgentFileBytes+1))
	if err != nil {
		return nil, false, unreadable(CheckUnreadable)
	}
	if len(body) > MaxAgentFileBytes {
		return nil, false, unreadable(CheckTooLarge)
	}
	return body, true, nil
}

// cleanRecordForExport removes the fields Field mapping's Export column
// removes and keeps every other stored value as it is. It also returns the
// names of the removed executor environment overrides, sorted (FR-014).
func cleanRecordForExport(raw []byte) ([]byte, []string, error) {
	var rec map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, nil, fmt.Errorf("stored record is not a JSON object: %w", err)
	}
	for _, k := range exportRemovedFields {
		delete(rec, k)
	}
	var envNames []string
	if subRaw, ok := rec["subagents"]; ok && string(subRaw) != "null" {
		var sub map[string]json.RawMessage
		if err := json.Unmarshal(subRaw, &sub); err != nil {
			return nil, nil, fmt.Errorf("stored subagents is not a JSON object: %w", err)
		}
		for _, k := range exportRemovedSubagentFields {
			delete(sub, k)
		}
		if execRaw, ok := sub["executor"]; ok && string(execRaw) != "null" {
			cleaned, names, err := cleanExecutorForExport(execRaw)
			if err != nil {
				return nil, nil, err
			}
			sub["executor"], envNames = cleaned, names
		}
		cleaned, err := json.Marshal(sub)
		if err != nil {
			return nil, nil, fmt.Errorf("encode subagents: %w", err)
		}
		rec["subagents"] = cleaned
	}
	out, err := json.Marshal(rec)
	return out, envNames, err
}

// cleanExecutorForExport removes the executor's runtime values (program path,
// environment overrides, CLI arguments; Field mapping executor rows) and
// returns the override names, sorted. Values never leave this function.
func cleanExecutorForExport(raw json.RawMessage) (json.RawMessage, []string, error) {
	var exec map[string]json.RawMessage
	if err := json.Unmarshal(raw, &exec); err != nil {
		return nil, nil, fmt.Errorf("stored subagents.executor is not a JSON object: %w", err)
	}
	var names []string
	if envRaw, ok := exec["env_overrides"]; ok && string(envRaw) != "null" {
		var env map[string]json.RawMessage
		if err := json.Unmarshal(envRaw, &env); err != nil {
			return nil, nil, fmt.Errorf("stored subagents.executor.env_overrides is not a JSON object: %w", err)
		}
		for name := range env {
			names = append(names, name)
		}
		sort.Strings(names)
	}
	for _, k := range executorRuntimeFields {
		delete(exec, k)
	}
	cleaned, err := json.Marshal(exec)
	if err != nil {
		return nil, nil, fmt.Errorf("encode subagents.executor: %w", err)
	}
	return cleaned, names, nil
}

// bundleHeader is the part of a manifest the writer does not derive from the
// elements: what was selected, what was left out and what the target must
// supply.
type bundleHeader struct {
	scope     string
	selection *ManifestSelection
	leftOut   []LeftOutItem
	// excluded holds the refs the selection excluded; their rows are written
	// without what they name (manifestLeftOut).
	excluded  map[string]bool
	needs     []NeedsSecret
	createdAt time.Time
}

// agentBundleElements turns the captured agents into bundle elements, files
// in capture order, each read from its captured bytes.
func agentBundleElements(agents []bundleAgent) []BundleElement {
	out := make([]BundleElement, 0, len(agents))
	for _, a := range agents {
		files := make([]BundleFile, 0, len(a.files))
		for _, f := range a.files {
			body := f.body
			sum := sha256.Sum256(body)
			files = append(files, BundleFile{
				Path: f.path, Mode: 0o644, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]),
				Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil },
			})
		}
		out = append(out, BundleElement{
			Element: ManifestElement{Type: ElementTypeAgent, Schema: AgentSchemaVersion, SourceID: a.id, Name: a.name},
			Files:   files,
		})
	}
	return out
}

// memoryLeftOutInFile stands in the file for the left-out memory rows the
// download screen spells out.
const memoryLeftOutInFile = "Some memory is not in this file."

// manifestLeftOut is rows as the file records them. A file is passed on, so
// it says that something is missing, never what: a row about an item the
// selection excluded (excluded holds its ref), and a memory row that names
// an owner or files, keeps its type and reason only. Rows of one type and
// reason become one row that carries their count. An agent's row of skill
// names keeps the names that were not excluded; the excluded ones become
// such a count, each skill counted once however many agents use it. Names,
// refs and IDs of those are for the person who exports, on the download
// screen. Every other row stays as it is.
func manifestLeftOut(rows []LeftOutItem, excluded map[string]bool) []LeftOutItem {
	if rows == nil {
		return nil
	}
	type key struct{ typ, reason string }
	at := map[key]int{}
	count := map[key]int{}
	out := make([]LeftOutItem, 0, len(rows))
	add := func(r LeftOutItem, n int) {
		k := key{r.Type, r.Reason}
		count[k] += n
		if _, seen := at[k]; !seen {
			at[k] = len(out)
			out = append(out, LeftOutItem{Type: r.Type, Reason: r.Reason})
		}
	}
	excludedSkills := excludedSkillKeys(excluded)
	counted := map[string]bool{}
	for _, r := range rows {
		if r.Type == LeftOutTypeSkill && r.Reason == LeftOutReasonTypeNotExport {
			kept, gone := splitSkillNames(r.Items, excludedSkills)
			if len(gone) > 0 {
				if len(kept) > 0 {
					r.Items = kept
					out = append(out, r)
				}
				n := 0
				for _, k := range gone {
					if !counted[k] {
						counted[k] = true
						n++
					}
				}
				add(r, n)
				continue
			}
		}
		isExcluded := r.Reason == LeftOutReasonExcludedByUser || (r.Ref != "" && excluded[r.Ref])
		// A memory row that names nothing (the part was not chosen) stays.
		namesMemory := r.Type == ElementTypeAgentMemory && (len(r.Items) > 0 || r.Ref != "" || r.SourceID != "")
		if !isExcluded && !namesMemory {
			out = append(out, r)
			continue
		}
		add(r, 1)
	}
	for k, i := range at {
		out[i].Message = leftOutInFile(k.typ, count[k])
	}
	return out
}

// excludedSkillKeys is the skill keys of the excluded skill refs: an agent's
// list can spell a skill in another letter case than its folder.
func excludedSkillKeys(excluded map[string]bool) map[string]bool {
	out := map[string]bool{}
	for ref, on := range excluded {
		if slug, ok := strings.CutPrefix(ref, ElementTypeSkill+":"); ok && on {
			out[skills.SkillKey(slug)] = true
		}
	}
	return out
}

// splitSkillNames parts an agent's skill names into those that were not
// excluded and the skill keys of those that were.
func splitSkillNames(names []string, excludedSkills map[string]bool) (kept, gone []string) {
	for _, name := range names {
		if k := skills.SkillKey(name); excludedSkills[k] {
			gone = append(gone, k)
		} else {
			kept = append(kept, name)
		}
	}
	return kept, gone
}

// leftOutInFile is the sentence of n left-out rows of one type and reason as
// the file records them.
func leftOutInFile(typ string, n int) string {
	switch {
	case typ == ElementTypeAgentMemory:
		return memoryLeftOutInFile
	case n == 1:
		return "1 item is not in this file."
	}
	return strconv.Itoa(n) + " items are not in this file."
}

// bundleManifest builds the format 3 manifest of elements (format 4 when they
// hold a built-in agent's memory, needsBuiltInMemoryFormat), in the given
// order (base BASE-01, S2): every element carries its ref "<type>:<source_id>"
// and a requires list (empty when it uses nothing); its files, byte total
// and executable paths come from its BundleFiles, whose size and hash are
// the captured ones. The manifest must pass the reader's ref rules, so the
// writer never writes a bundle the reader refuses.
func bundleManifest(h bundleHeader, elements []BundleElement) (*Manifest, error) {
	needs := h.needs
	if needs == nil {
		needs = []NeedsSecret{}
	}
	version := FormatVersionItems
	if needsBuiltInMemoryFormat(elements) {
		version = FormatVersionBuiltInMemory
	}
	m := &Manifest{
		Format:        FormatName,
		FormatVersion: version,
		Scope:         h.scope,
		Elements:      make([]ManifestElement, 0, len(elements)),
		Counts:        map[string]int{},
		Files:         map[string]FileInfo{},
		SourceBuild:   config.GetVersion(),
		CreatedAt:     h.createdAt,
		NeedsSecrets:  needs,
		LeftOut:       manifestLeftOut(h.leftOut, h.excluded),
		Selection:     h.selection,
	}
	for _, be := range elements {
		el := be.Element
		ref := elementRef(el)
		if el.Ref != "" && el.Ref != ref {
			return nil, fmt.Errorf("omnpkg: element %s carries ref %q", ref, el.Ref)
		}
		el.Ref = ref
		if el.Requires == nil {
			el.Requires = []string{}
		}
		el.Files = make([]string, 0, len(be.Files))
		el.Bytes = 0
		el.Executable = nil
		for _, f := range be.Files {
			if _, dup := m.Files[f.Path]; dup {
				return nil, fmt.Errorf("omnpkg: %s is written twice", f.Path)
			}
			m.Files[f.Path] = FileInfo{SHA256: f.SHA256, Size: f.Size}
			el.Files = append(el.Files, f.Path)
			el.Bytes += f.Size
			if f.Mode&0o111 != 0 {
				el.Executable = append(el.Executable, f.Path)
			}
		}
		m.Counts[el.Type]++
		m.Elements = append(m.Elements, el)
	}
	if err := checkManifestRefs(m); err != nil {
		return nil, fmt.Errorf("omnpkg: the bundle would not read back: %w", err)
	}
	return m, nil
}

// writeBundle writes manifest.json first, then each element's files in
// bundle order, as a tar compressed with a zstd window of at most
// MaxDecoderWindow (FR-008), streaming into w. Each file is read through its
// Open and must give exactly its captured size and hash; any difference
// stops the write (export_write_failed), so the manifest never lists bytes
// the bundle does not carry.
func writeBundle(w io.Writer, h bundleHeader, elements []BundleElement) error {
	m, err := bundleManifest(h, elements)
	if err != nil {
		return err
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("omnpkg: encode manifest: %w", err)
	}
	zw, err := zstd.NewWriter(w, zstd.WithWindowSize(MaxDecoderWindow), zstd.WithEncoderConcurrency(1))
	if err != nil {
		return fmt.Errorf("omnpkg: open zstd encoder: %w", err)
	}
	tw := tar.NewWriter(zw)
	manifestFile := BundleFile{Path: ManifestEntry, Mode: 0o644, Size: int64(len(manifest)),
		Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(manifest)), nil }}
	if err := writeBundleEntry(tw, manifestFile, h.createdAt, false); err != nil {
		return errors.Join(err, zw.Close())
	}
	for _, be := range elements {
		for _, f := range be.Files {
			if err := writeBundleEntry(tw, f, h.createdAt, true); err != nil {
				return errors.Join(err, zw.Close())
			}
		}
	}
	if err := tw.Close(); err != nil {
		return errors.Join(fmt.Errorf("omnpkg: close tar: %w", err), zw.Close())
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("omnpkg: close zstd: %w", err)
	}
	return nil
}

// writeBundleEntry writes one tar entry from f.Open: mode 0755 when f is
// executable, else 0644. When checkHash is set the bytes must hash to
// f.SHA256; the size must always be exactly f.Size.
func writeBundleEntry(tw *tar.Writer, f BundleFile, modTime time.Time, checkHash bool) error {
	mode := int64(0o644)
	if f.Mode&0o111 != 0 {
		mode = 0o755
	}
	if !f.ModTime.IsZero() {
		modTime = f.ModTime // whole seconds in the archive
	}
	hdr := &tar.Header{Name: f.Path, Typeflag: tar.TypeReg, Mode: mode, Size: f.Size, ModTime: modTime}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("omnpkg: write tar header %s: %w", f.Path, err)
	}
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("%w: omnpkg: open %s: %w", newErr(codeExportWriteFailed), f.Path, err)
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tw, hash), io.LimitReader(rc, f.Size))
	if err == nil && n == f.Size {
		var one [1]byte
		if extra, _ := io.ReadFull(rc, one[:]); extra > 0 {
			err = fmt.Errorf("%s is longer than its captured size %d", f.Path, f.Size)
		}
	}
	if cerr := rc.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return fmt.Errorf("%w: omnpkg: write %s: %w", newErr(codeExportWriteFailed), f.Path, err)
	case n != f.Size:
		return fmt.Errorf("%w: omnpkg: %s gave %d bytes, captured %d", newErr(codeExportWriteFailed), f.Path, n, f.Size)
	case checkHash && hex.EncodeToString(hash.Sum(nil)) != f.SHA256:
		return fmt.Errorf("%w: omnpkg: %s no longer matches its captured hash", newErr(codeExportWriteFailed), f.Path)
	}
	return nil
}

// exportedPrograms returns the agent's switched-on program ids, in stored
// order without blanks or repeats, for needs_secrets (FR-022).
func exportedPrograms(ids []string) []string {
	var out []string
	for _, id := range ids {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
