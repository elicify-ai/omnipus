package omnpkg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Export run folder names (large files DLJ-2): the run's private store, the
// bundle while it is written, and the finished bundle.
const (
	ExportPrivateDir = "private"
	ExportPartName   = "bundle.omnpkg.part"
	ExportBundleName = "bundle.omnpkg"
)

// LeftOutReasonExcludedByUser is the left_out reason of an item the person
// left out with exclude (base R5).
const LeftOutReasonExcludedByUser = "excluded_by_user"

// leftOutMsgExcludedByUser is the plain text of an excluded_by_user row.
const leftOutMsgExcludedByUser = "Left out because you chose not to include it."

// leftOutMsgMemoryNotIncluded is the sentence of an excluded memory that
// could have been exported. The screen also excludes a memory by itself, so
// the request does not say who chose; this sentence is true either way.
const leftOutMsgMemoryNotIncluded = "Not included in this file."

// ExportOptions are the per-request inputs of ExportToFile.
type ExportOptions struct {
	// PlanDigest is the capture digest the review stored with its plan
	// (DLJ-4, base I17). When set, a different digest of this export's
	// captures fails plan_stale before any bundle byte. Empty (the CLI's
	// POST without plan_id) skips the compare; the digest still goes into
	// the result for the audit entry.
	PlanDigest string
	// Now is the bundle's created_at; zero means the current time.
	Now time.Time
	// Ledger is the data folder's disk ledger (DLJ-20). When set, the
	// captures are admitted through one run reservation opened with
	// SizeEstimate (phase 3) and the bundle through a packing reservation
	// of payload plus tar overhead (phase 4); a refusal is
	// insufficient_disk. nil admits nothing (the CLI path).
	Ledger *DiskLedger
	// SizeEstimate is the review's size_estimate_bytes (0 when unknown).
	SizeEstimate int64
}

// ReviewOptions are the per-request inputs of ReviewDigestOpts: the disk
// ledger and the size estimate of the capture reservation (DLJ-20 phase 3),
// as in ExportOptions.
type ReviewOptions struct {
	Ledger       *DiskLedger
	SizeEstimate int64
}

// captureLedger is the capture phase's ledger input of runExportCapture.
type captureLedger struct {
	ledger   *DiskLedger
	estimate int64
}

// ExportedFile is the result of ExportToFile: the finished bundle in the run
// folder and what the audit entry and the response need.
type ExportedFile struct {
	Path        string // dir/bundle.omnpkg
	Size        int64
	SHA256      string // lowercase hex of the bundle file
	Digest      string // capture digest (ShapeDigest)
	AgentIDs    []string
	Counts      map[string]int // elements per type
	LeftOut     []LeftOutItem
	NeedsSecret []NeedsSecret
}

// ExportToFile is the one export function (large files DLJ-1), run inside
// the request. It resolves sel (ResolveSelection), captures the agents and
// calls each registered kind's Collect with that kind's refs, every file
// going through the run's capture sink (in memory under the budget, else the
// run's private store dir/private), computes the capture digest and compares
// it with o.PlanDigest, writes dir/bundle.omnpkg.part, runs the export check
// (DLJ-19) and renames the file to dir/bundle.omnpkg.
//
// h.Run() must be this request's run: Op RunOpExport (or empty, then set),
// Selection is set here to the resolved selection; a nil Private is opened
// on dir/private. The caller owns dir (NewExportRun) and removes it when the
// response ends, on success and on every refusal; ExportToFile removes the
// part file it wrote when it fails. ctx is checked between captures and
// before writing; a cancelled export returns ctx.Err().
func ExportToFile(ctx context.Context, h Host, src ExportSource, sel Selection, dir string, o ExportOptions) (ef *ExportedFile, err error) {
	c, rs, end, err := runExportCapture(ctx, h, src, sel, dir, RunOpExport, captureLedger{ledger: o.Ledger, estimate: o.SizeEstimate})
	if err != nil {
		return nil, err
	}
	defer func() {
		if eerr := end(); eerr != nil && err == nil {
			ef, err = nil, eerr
		}
	}()
	digest := ShapeDigest(exportShape(c))
	if o.PlanDigest != "" && digest != o.PlanDigest {
		return nil, newErr(CodePlanStale)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	excluded := make(map[string]bool, len(sel.Exclude))
	for _, x := range sel.Exclude {
		excluded[refText(x)] = true
	}
	header := bundleHeader{
		scope:     rs.Scope,
		selection: manifestSelection(rs, sel, c.agentIDs),
		leftOut:   c.leftOut,
		excluded:  excluded,
		needs:     c.needs,
		createdAt: now.UTC().Truncate(time.Second),
	}
	// The captures are written: their reservation goes back before packing
	// asks, so the estimate and the bundle never promise the same bytes.
	releaseRunReservation(h.Run())
	var pack *Reservation
	if o.Ledger != nil {
		if pack, err = reservePacking(o.Ledger, c.elements); err != nil {
			return nil, err
		}
		// The bundle stays in the run folder its owner removes: nothing to
		// remove here, so Release cannot fail.
		defer func() { _ = pack.Release(nil) }()
	}
	part := filepath.Join(dir, ExportPartName)
	size, sum, err := writeBundleFile(part, header, c.elements, pack)
	if err == nil {
		err = checkExport(ctx, part, c.elements)
	}
	final := filepath.Join(dir, ExportBundleName)
	if err == nil {
		if rerr := os.Rename(part, final); rerr != nil {
			err = newErr(codeExportWriteFailed)
		}
	}
	if err != nil {
		if rerr := os.Remove(part); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("omnpkg: remove export part file: %w", rerr))
		}
		return nil, err
	}
	return &ExportedFile{
		Path: final, Size: size, SHA256: sum, Digest: digest,
		AgentIDs: c.agentIDs, Counts: elementCounts(c.elements),
		LeftOut: c.leftOut, NeedsSecret: c.needs,
	}, nil
}

// ReviewDigest is the review's half of the plan binding (DLJ-4, base I17):
// it runs the export's capture exactly as ExportToFile does (ResolveSelection,
// the core-agent refusal, the agents and every kind's Collect through the
// run's capture sink, R5) and returns the capture digest the review stores
// with its plan, so the file route's export can compare it. It packs
// nothing. While every capture stays in memory it writes nothing; a capture
// beyond the memory rule creates dir/private on first use, and the caller
// removes dir when the review ends (dir need not exist).
//
// h.Run() must be this request's run: Op RunOpReview (or empty, then set);
// Selection is set here to the resolved selection.
func ReviewDigest(ctx context.Context, h Host, src ExportSource, sel Selection, dir string) (string, error) {
	return ReviewDigestOpts(ctx, h, src, sel, dir, ReviewOptions{})
}

// ReviewDigestOpts is ReviewDigest with the disk ledger (DLJ-20 phase 3): the
// run's capture reservation is opened with o.SizeEstimate before the first
// capture, and released when the review ends.
func ReviewDigestOpts(ctx context.Context, h Host, src ExportSource, sel Selection, dir string, o ReviewOptions) (string, error) {
	c, _, end, err := runExportCapture(ctx, h, src, sel, dir, RunOpReview, captureLedger{ledger: o.Ledger, estimate: o.SizeEstimate})
	if err != nil {
		return "", err
	}
	digest := ShapeDigest(exportShape(c))
	if err = end(); err != nil {
		return "", err
	}
	return digest, nil
}

// runExportCapture is the capture both ExportToFile and ReviewDigest run: it
// checks ctx and the run's op (op, or empty, then set to op), resolves sel,
// gives a run without a private store one over dir/private that is created
// only when a capture first needs it, refuses core agents and collects. On
// success the caller must call end once it no longer reads the captures (its
// error is the private folder's close failure); on an error everything is
// already ended. With cl.ledger set, the run's capture reservation is opened
// with cl.estimate before the first capture (a refusal is insufficient_disk
// with nothing captured) and end releases it.
func runExportCapture(ctx context.Context, h Host, src ExportSource, sel Selection, dir, op string, cl captureLedger) (c *exportCapture, rs *ResolvedSelection, end func() error, err error) {
	if err = ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	rc := h.Run()
	if rc == nil {
		return nil, nil, nil, fmt.Errorf("omnpkg: %s needs the request's run context", op)
	}
	switch rc.Op {
	case "":
		rc.Op = op
	case op:
	default:
		return nil, nil, nil, fmt.Errorf("omnpkg: %s run has op %q", op, rc.Op)
	}
	rs, err = ResolveSelection(h, src, sel)
	if err != nil {
		return nil, nil, nil, err
	}
	rc.Selection = rs
	var lazy *lazyDirStore
	if rc.Private == nil {
		lazy = &lazyDirStore{dir: filepath.Join(dir, ExportPrivateDir)}
		rc.Private = lazy
	}
	end = func() error {
		EndRunCaptures(rc)
		if lazy == nil {
			return nil
		}
		if cerr := lazy.Close(); cerr != nil {
			return fmt.Errorf("omnpkg: close the run's private folder: %w", cerr)
		}
		return nil
	}
	err = openRunReservation(rc, cl)
	if err == nil {
		err = refuseCoreAgents(src, sel, rs)
	}
	if err == nil {
		c, err = collectExport(ctx, h, src, rs, effectiveTypes(sel, rs.Scope))
	}
	if err != nil {
		if eerr := end(); eerr != nil {
			err = errors.Join(err, eerr)
		}
		return nil, nil, nil, err
	}
	return c, rs, end, nil
}

// lazyDirStore is a PrivateStore over dir that opens (and creates) dir only
// at the first Create, so a run whose captures all stay in memory leaves no
// folder behind. Before that, Open finds nothing, Remove has nothing to
// remove and List is empty. One run uses it from one goroutine.
type lazyDirStore struct {
	dir   string
	store *DirStore
}

func (l *lazyDirStore) Create(name string) (io.WriteCloser, error) {
	if l.store == nil {
		s, err := OpenDirStore(l.dir)
		if err != nil {
			return nil, err
		}
		l.store = s
	}
	return l.store.Create(name)
}

func (l *lazyDirStore) Open(name string) (io.ReadCloser, error) {
	if l.store == nil {
		return nil, fmt.Errorf("omnpkg: private store %q: %w", name, fs.ErrNotExist)
	}
	return l.store.Open(name)
}

func (l *lazyDirStore) Remove(name string) error {
	if l.store == nil {
		return nil
	}
	return l.store.Remove(name)
}

func (l *lazyDirStore) List(prefix string) ([]string, error) {
	if l.store == nil {
		return nil, nil
	}
	return l.store.List(prefix)
}

// TempDir opens the folder like Create, then makes the scratch folder in it.
func (l *lazyDirStore) TempDir(prefix string) (string, error) {
	if l.store == nil {
		s, err := OpenDirStore(l.dir)
		if err != nil {
			return "", err
		}
		l.store = s
	}
	return l.store.TempDir(prefix)
}

// Close closes the folder if it was opened.
func (l *lazyDirStore) Close() error {
	if l.store == nil {
		return nil
	}
	return l.store.Close()
}

// refuseCoreAgents refuses the first core agent in selection order (B2):
// the request's agent_ids, then its agent roots, then any other resolved
// agent; ResolveSelection leaves them to the export.
func refuseCoreAgents(src ExportSource, sel Selection, rs *ResolvedSelection) error {
	order := slices.Clone(sel.AgentIDs)
	for _, r := range sel.Roots {
		if r.Type == ElementTypeAgent {
			order = append(order, r.ID)
		}
	}
	order = append(order, rs.AgentIDs...)
	for _, id := range order {
		if src.IsCoreAgent(id) {
			return newErr(CodeCoreAgentNotExportable, "agent_id", id)
		}
	}
	return nil
}

// effectiveTypes is the request's include options as the resolver applies
// them (r3 I11): given types as given, else the scope's default.
func effectiveTypes(sel Selection, scope string) []string {
	if scope == "" {
		scope = ScopeAgents
	}
	return (&resolver{sel: sel, scope: scope}).effectiveTypes()
}

// exportCapture is everything captured for one export, in bundle order.
type exportCapture struct {
	elements []BundleElement
	leftOut  []LeftOutItem
	needs    []NeedsSecret
	agentIDs []string
	// agentKinds is each captured agent's kind (main, worker,
	// external_worker), for its review row.
	agentKinds map[string]string
	// rows are the review rows the registered kinds wrote in their Collect,
	// and disclosures their disclosures, in kind order (the review reads
	// them; the bundle does not).
	rows        []ItemRow
	disclosures []PlanDisclosure
	// agentRequires is each captured agent's requires as selection refs
	// (the review row's; connector:<name>), keyed by the agent's ref. The
	// agent element's requires hold the same items as bundle refs.
	agentRequires map[string][]string
}

// collectExport captures the agents (captureAgents: each under its entity
// lock through the run's sink, DLJ-3; core agents refused with
// core_agent_not_exportable in selection order) and each
// registered kind's items through its Collect, then puts the elements in
// the resolved order, applies R5 (requires keep only included refs; each
// excluded item is one left_out row) and refuses an item no
// registered kind captures.
func collectExport(ctx context.Context, h Host, src ExportSource, rs *ResolvedSelection, types []string) (*exportCapture, error) {
	agents, err := captureAgents(ctx, h, src, rs.AgentIDs)
	if err != nil {
		return nil, err
	}
	c := &exportCapture{agentKinds: make(map[string]string, len(agents))}
	if len(agents) > 0 {
		c.leftOut = bundleWideLeftOut(len(agents), types)
	} else if slices.ContainsFunc(rs.Items, func(it ResolvedItem) bool { return it.Ref.Type == ElementTypeWorkspace }) {
		// A workspace without agents has the owned parts, but the agent
		// texts (session, team) are not about it.
		for _, o := range includeOptionRows {
			c.leftOut = append(c.leftOut, ownedTypeRows(o.option, o.rowType, o.label, types)...)
		}
	}
	for _, a := range agents {
		c.elements = append(c.elements, a.element)
		c.agentIDs = append(c.agentIDs, a.id)
		c.agentKinds[a.id] = a.kind
		c.leftOut = append(c.leftOut, a.leftOut...)
		c.needs = append(c.needs, a.needs...)
	}
	byType := map[string][]ElementRef{}
	for _, it := range rs.Items {
		if it.Ref.Type != ElementTypeAgent {
			byType[it.Ref.Type] = append(byType[it.Ref.Type], it.Ref)
		}
	}
	for _, k := range Kinds() {
		typ := k.Info().Type
		refs := byType[typ]
		if len(refs) == 0 {
			continue
		}
		delete(byType, typ)
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		kc, err := k.Collect(ctx, h, refs)
		if err != nil {
			return nil, err
		}
		c.elements = append(c.elements, kc.Elements...)
		c.leftOut = append(c.leftOut, kc.LeftOut...)
		c.needs = append(c.needs, kc.NeedsSecret...)
		c.rows = append(c.rows, kc.Rows...)
		c.disclosures = append(c.disclosures, kc.Disclosures...)
	}
	if len(byType) > 0 {
		left := slices.Sorted(maps.Keys(byType))
		return nil, fmt.Errorf("omnpkg: no registered kind captures selected type %q", left[0])
	}
	fillAgentRequires(c, rs.Items)
	orderElements(c.elements, rs.Items)
	if exclErr := applyExclusions(h, src, c, rs.Excluded); exclErr != nil {
		return nil, exclErr
	}
	return c, nil
}

// fillAgentRequires gives each captured agent the items it pulled in
// (B3S-08 skills, B4C-08 connectors; S5 R2), in the resolved order: the
// review row's requires as selection refs (c.agentRequires) and the agent
// element's requires as the bundle refs of the same items. Only items a kind
// captured as an element count, so an item its kind left out (a connector
// not configured) never becomes a dangling requires; excluded items are
// never resolved items, and applyExclusions still filters as R5 says.
func fillAgentRequires(c *exportCapture, items []ResolvedItem) {
	captured := make(map[string]bool, len(c.elements))
	for _, be := range c.elements {
		captured[elementRef(be.Element)] = true
	}
	c.agentRequires = make(map[string][]string)
	for i := range c.elements {
		el := &c.elements[i].Element
		if el.Type != ElementTypeAgent {
			continue
		}
		self := elementRef(*el)
		for _, it := range items {
			bundle := bundleRefOf(it.Ref)
			if bundle == self || !captured[bundle] || !slices.Contains(it.RequiredBy, self) {
				continue
			}
			c.agentRequires[self] = append(c.agentRequires[self], refText(it.Ref))
			if !slices.Contains(el.Requires, bundle) {
				el.Requires = append(el.Requires, bundle)
			}
		}
	}
}

// bundleRefOf is the bundle ref of selected item r: a connector element's
// source_id is ConnectorSourceID of its server name (B4C-08, field table);
// every other kind's element keeps the item's ID.
func bundleRefOf(r ElementRef) string {
	if r.Type == ElementTypeConnector {
		return ElementTypeConnector + ":" + ConnectorSourceID(r.ID)
	}
	return refText(r)
}

// orderElements sorts elements into the resolved item order (agents in B2
// order, kinds by Order, owned parts after their owner). An element whose
// ref is not a resolved item keeps its capture order after the items.
func orderElements(elements []BundleElement, items []ResolvedItem) {
	pos := make(map[string]int, len(items))
	for i, it := range items {
		pos[refText(it.Ref)] = i
	}
	at := func(e BundleElement) int {
		if p, ok := pos[elementRef(e.Element)]; ok {
			return p
		}
		return len(items)
	}
	slices.SortStableFunc(elements, func(a, b BundleElement) int { return at(a) - at(b) })
}

// applyExclusions applies base R5: an element's requires keeps only refs
// that are not excluded, and every excluded item is one left_out row
// (excludedRow). A required ref that is neither included nor excluded is
// left in place for the writer's ref check to refuse.
func applyExclusions(h Host, src ExportSource, c *exportCapture, excluded []ElementRef) error {
	if len(excluded) == 0 {
		return nil
	}
	out := make(map[string]bool, len(excluded))
	for _, e := range excluded {
		out[refText(e)] = true
	}
	for i := range c.elements {
		el := &c.elements[i].Element
		el.Requires = slices.DeleteFunc(slices.Clone(el.Requires), func(r string) bool { return out[r] })
	}
	for i := range c.rows {
		row := &c.rows[i]
		row.Requires = slices.DeleteFunc(slices.Clone(row.Requires), func(r string) bool { return out[r] })
	}
	listed := map[string]map[string]CatalogItem{} // kind → ref → its catalog row
	for _, e := range excluded {
		if _, done := listed[e.Type]; !done {
			rows, err := catalogRowsByRef(h, e.Type)
			if err != nil {
				return err
			}
			listed[e.Type] = rows
		}
		c.leftOut = append(c.leftOut, excludedRow(h, src, e, listed[e.Type][refText(e)]))
	}
	return nil
}

// catalogRowsByRef is what kind typ lists, by ref (nothing for agents: their
// kind lists none, see catalogAgents).
func catalogRowsByRef(h Host, typ string) (map[string]CatalogItem, error) {
	rows := map[string]CatalogItem{}
	k, ok := KindOf(typ)
	if !ok {
		return rows, nil
	}
	items, err := k.Catalog(h)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: left out: %s catalog: %w", typ, err)
	}
	for _, it := range items {
		rows[it.Ref] = it
	}
	return rows, nil
}

// excludedRow is the left_out row of excluded item e with its name in Items:
// excluded_by_user, or the real reason when the item could not have been
// exported (the screen excludes those by itself). The answer comes from the
// check that marks the item in the catalog: the export's own agent check, or
// row, the item's catalog row.
func excludedRow(h Host, src ExportSource, e ElementRef, row CatalogItem) LeftOutItem {
	out := LeftOutItem{
		Type: e.Type, Reason: LeftOutReasonExcludedByUser, Message: leftOutMsgExcludedByUser,
		SourceID: e.ID, Ref: refText(e),
	}
	name := row.Name
	switch e.Type {
	case ElementTypeAgent:
		name = ownerDisplayName(h, e)
		if _, err := collectAgentFiles(src, e.ID); err != nil {
			out.Reason, out.Message = agentLeftOutReason(err), agentUnlistedReason(err)
		}
	default:
		if e.Type == ElementTypeAgentMemory {
			out.Message = leftOutMsgMemoryNotIncluded
		}
		if owner, ok := splitOwnerRef(e.ID); ok && e.Type == ElementTypeAgentMemory {
			if builtIn, isBuiltIn := builtInMemoryName(owner); isBuiltIn {
				name = builtInMemoryLabel(builtIn)
			} else {
				name = ownerDisplayName(h, owner) // the row's own name is the same for every owner
			}
		}
		if row.Reason != "" && !row.Exportable {
			out.Reason, out.Message = LeftOutReasonNotCarried, row.Reason
			// Another owned part is only refused when it can't be read. A
			// memory that can't be read now is not_carried; one that can be
			// is excluded_by_user, whatever an earlier list showed.
			if row.Owner != "" && e.Type != ElementTypeAgentMemory {
				out.Reason = CheckUnreadable
			}
		}
	}
	if name != "" {
		out.Items = []string{name}
	}
	return out
}

// agentLeftOutReason is the left_out reason of an agent the export refuses:
// not_carried when something is missing in it, else unreadable.
func agentLeftOutReason(err error) string {
	var pe *PackageError
	if errors.As(err, &pe) && (pe.Code == CodeAgentPromptMissing || pe.Code == CodeElementNotCreatable) {
		return LeftOutReasonNotCarried
	}
	return CheckUnreadable
}

// ownerDisplayName names an agent or workspace in a left_out row. An agent
// whose record can't be read has the name the running config knows, else its
// ID: naming what is left out must not fail the export.
func ownerDisplayName(h Host, owner ElementRef) string {
	if name, err := memoryOwnerName(h, owner); err == nil {
		return name
	}
	for _, a := range customAgents(h) {
		if a.ID == owner.ID && strings.TrimSpace(a.Name) != "" {
			return strings.TrimSpace(a.Name)
		}
	}
	return owner.ID
}

// manifestSelection is the manifest's selection block: scope, the exported
// agents, and the request's roots and include options as refs. What the
// request excluded is not written: the file does not name what is not in it.
// That holds for a root too: an item chosen by itself and also excluded is
// left out of the file (the exclusion wins), so it is no root here.
func manifestSelection(rs *ResolvedSelection, sel Selection, agentIDs []string) *ManifestSelection {
	ms := &ManifestSelection{Scope: rs.Scope, AgentIDs: agentIDs, Types: sel.Types}
	if ms.AgentIDs == nil {
		ms.AgentIDs = []string{}
	}
	for _, r := range sel.Roots {
		if slices.Contains(sel.Exclude, r) {
			continue
		}
		ms.Roots = append(ms.Roots, refText(r))
	}
	return ms
}

// exportShape is the capture's shape for the digest (DLJ-4): elements with
// owner and requires, left_out rows and needs_secrets; no contents or sizes.
func exportShape(c *exportCapture) PlanShape {
	var s PlanShape
	for _, be := range c.elements {
		el := be.Element
		s.Elements = append(s.Elements, ShapeElement{Type: el.Type, SourceID: el.SourceID, Owner: el.Owner, Requires: el.Requires})
	}
	for _, l := range c.leftOut {
		s.LeftOut = append(s.LeftOut, ShapeLeftOut{Type: l.Type, Reason: l.Reason, SourceID: l.SourceID, Items: l.Items})
	}
	for _, n := range c.needs {
		s.NeedsSecrets = append(s.NeedsSecrets, ShapeSecret{Name: n.Name, Kind: n.Kind, UsedBy: n.UsedBy})
	}
	return s
}

// elementCounts counts the elements per type.
func elementCounts(elements []BundleElement) map[string]int {
	counts := map[string]int{}
	for _, e := range elements {
		counts[e.Element.Type]++
	}
	return counts
}

// writeBundleFile writes the bundle to path (created new, 0600) and returns
// its size and SHA-256. A write or sync failure is export_write_failed (no
// host path in the answer); a refusal of writeBundle passes through.
func writeBundleFile(path string, h bundleHeader, elements []BundleElement, res *Reservation) (int64, string, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, "", newErr(codeExportWriteFailed)
	}
	sum := sha256.New()
	cw := &countWriter{w: io.MultiWriter(countedWriter{w: f, r: res}, sum)}
	werr := writeBundle(cw, h, elements)
	if werr == nil {
		if err = f.Sync(); err != nil {
			werr = newErr(codeExportWriteFailed)
		}
	}
	if err = f.Close(); err != nil && werr == nil {
		werr = newErr(codeExportWriteFailed)
	}
	if werr != nil {
		return 0, "", werr
	}
	return cw.n, hex.EncodeToString(sum.Sum(nil)), nil
}

// countWriter counts the bytes written through it.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// openRunReservation opens the run's capture reservation with cl.estimate
// (a negative estimate counts as 0) and binds it to the run's capture sink.
// No ledger, no admission.
func openRunReservation(rc *RunContext, cl captureLedger) error {
	if cl.ledger == nil {
		return nil
	}
	res, err := cl.ledger.Reserve(max(cl.estimate, 0))
	if err != nil {
		return err
	}
	if err = bindRunReservation(rc, res); err != nil {
		return errors.Join(err, res.Release(nil))
	}
	return nil
}

// Packing bound terms (DLJ-20 phase 4): per file a tar header, an extended
// (PAX) header with its data block for a long name, the padding to a block,
// and its manifest entry; per element its manifest entry; a fixed part for
// the manifest's own entry, its header fields and the tar end blocks.
const (
	packPerFile    = 4 << 10
	packPerElement = 4 << 10
	packFixed      = 1 << 20
	packZstdFixed  = 64 << 10
)

// packBound is an upper bound of the bundle file the packer writes for
// elements: the payload plus tar and manifest overhead, plus the zstd
// worst-case growth of incompressible input (1/256 plus a fixed frame
// overhead). An overflow is an error.
func packBound(elements []BundleElement) (int64, error) {
	total := int64(packFixed)
	add := func(n int64) bool {
		if n < 0 || n > math.MaxInt64-total {
			return false
		}
		total += n
		return true
	}
	for _, el := range elements {
		if !add(packPerElement) {
			return 0, errPackBound
		}
		for _, f := range el.Files {
			if !add(f.Size) || !add(packPerFile) {
				return 0, errPackBound
			}
		}
	}
	if !add(total>>8) || !add(packZstdFixed) {
		return 0, errPackBound
	}
	return total, nil
}

var errPackBound = errors.New("omnpkg: the bundle size bound overflows")

// reservePacking admits the bundle's packBound on l before the first bundle
// byte (DLJ-20 phase 4).
func reservePacking(l *DiskLedger, elements []BundleElement) (*Reservation, error) {
	bound, err := packBound(elements)
	if err != nil {
		return nil, err
	}
	return l.Reserve(bound)
}
