// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_export.go: POST /api/v1/packages/export (epic #1094 S1a T-5;
// spec revision 7 FR-010, FR-011, FR-013, FR-015, FR-016, FR-017).

package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/agenthome"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// handlePackageExport is POST /api/v1/packages/export (FR-010; slice B2
// B2A-03, B2A-05, B2A-07; base S5). The request's whole selection (scope,
// agent_ids, roots, exclude, types) is exported by writeSelectionExport; an
// export that cannot be audited, or is over the limit, sends no bytes
// (FR-016).
func (a *restAPI) handlePackageExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req packageExportRequest
	if tooLarge, err := decodePackageJSON(r, &req); err != nil {
		if tooLarge {
			jsonErr(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		jsonErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	// A plan_id that is not a UUID (empty included) names no review: 409
	// plan_stale before any disk access (LJ-33, base I34), not a body error.
	var planID uuid.UUID
	if req.PlanID != nil {
		var err error
		if planID, err = uuid.Parse(*req.PlanID); err != nil {
			writePackageError(w, packageErr(omnpkg.CodePlanStale), nil)
			return
		}
	}
	sel, field, ok := packageExportSelection(req.PackageExportRequest)
	if !ok {
		jsonErrField(w, http.StatusBadRequest, packagePlanFieldMsg[field], field)
		return
	}
	var bind packageExportBinding
	if req.PlanID != nil {
		// An unknown or expired plan, or one another session created
		// (CA ruling 136), is plan_stale before any byte or audit entry.
		held, ok := a.loadPackagePlan(planID.String())
		if !ok || held.actor != a.packageActor(r) {
			writePackageError(w, packageErr(omnpkg.CodePlanStale), nil)
			return
		}
		bind = packageExportBinding{planID: planID.String(), digest: held.digest,
			estimate: packageSizeEstimate(held.wire), fileName: held.wire.FileName}
	}
	withLongOpRoute(longOpExport, func(w http.ResponseWriter, r *http.Request) {
		a.writeSelectionExport(w, r, sel, bind)
	})(w, r)
}

// packageExportRequest is the generated export request with plan_id read as
// text, so a malformed plan_id is the contract's 409 plan_stale rather than
// a JSON decode 400. The outer PlanID shadows the embedded PlanId for the
// same JSON name; every other member is the generated type's.
type packageExportRequest struct { // not-wire-format: decode-only view of the generated PackageExportRequest, plan_id as text
	gen.PackageExportRequest
	PlanID *string `json:"plan_id,omitempty"`
}

// packageExportBinding is the review an export follows (plan_id; BASE-24):
// the request's selection is resolved again and its capture digest must be
// the review's, else 409 plan_stale before any byte or audit entry. The zero
// value is an export without plan_id (the CLI), resolved at export time.
type packageExportBinding struct {
	planID   string
	digest   string
	estimate int64
	fileName string // the review's file_name
}

// packageExportSelection maps the export request onto the engine's selection
// the way packagePlanSelection maps the review's (base S5; the contract gives
// both requests the same selection shape): scope absent means agents; a scope
// or types value outside the contract's enums is the member's plain 400;
// every selection rule is the resolver's, reached through ExportToFile.
func packageExportSelection(req gen.PackageExportRequest) (sel omnpkg.Selection, field string, ok bool) {
	scope := omnpkg.ScopeAgents
	if req.Scope != nil {
		if !req.Scope.Valid() {
			return omnpkg.Selection{}, "scope", false
		}
		scope = string(*req.Scope)
	}
	sel = omnpkg.Selection{
		Scope:    scope,
		AgentIDs: req.AgentIds,
		Roots:    packageElementRefs(req.Roots),
		Exclude:  packageElementRefs(req.Exclude),
	}
	if req.Types != nil {
		sel.TypesGiven = true
		sel.Types = make([]string, 0, len(*req.Types))
		for _, t := range *req.Types {
			if !t.Valid() {
				return omnpkg.Selection{}, "types", false
			}
			sel.Types = append(sel.Types, string(t))
		}
	}
	return sel, "", true
}

// oneStepExportTooLarge names the limit this route refuses at: its own, which
// is lower than the limit of the reviewed download.
const oneStepExportTooLarge = "the bundle would be larger than 64 MB, the most this export sends in one step; " +
	"export fewer agents at a time, or use Start export on the Export & Import page, which sends up to 8 GB"

// writeSelectionExport is the export of sel through the one export function
// (omnpkg.ExportToFile, large files DLJ-1; base S5 and B4C-06: the same
// capture as the review): wait for the package slot, build the bundle in a
// fresh run folder, refuse a bundle over omnpkg.MaxExportBundleBytes with
// export_too_large (B2A-07), write the audit entry (its failure is 500
// audit_failed with no bytes, FR-016), then send the bundle. The run folder
// is removed when the response ends, on success and on every refusal
// (FR-017).
func (a *restAPI) writeSelectionExport(w http.ResponseWriter, r *http.Request, sel omnpkg.Selection, bind packageExportBinding) {
	release, err := omnpkg.AcquirePackageOp(r.Context())
	if err != nil {
		writePackageErr(w, "export", err)
		return
	}
	defer release()
	dir, err := omnpkg.NewExportRun(a.homePath)
	if err != nil {
		writePackageErr(w, "export", err)
		return
	}
	defer removePackageExportRun(dir)
	actor := a.packageActor(r)
	src := &packageExportSource{a: a}
	now := packageNow()
	ef, err := omnpkg.ExportToFile(r.Context(), a.newPackageHost(actor, &omnpkg.RunContext{Op: omnpkg.RunOpExport}),
		src, sel, dir, omnpkg.ExportOptions{PlanDigest: bind.digest, Now: now, Ledger: a.packageLedger(),
			SizeEstimate: bind.estimate})
	if err != nil {
		a.writeExportErr(w, "export", err)
		return
	}
	if ef.Size > omnpkg.MaxExportBundleBytes {
		writePackageErrorText(w, packageErr(omnpkg.CodeExportTooLarge, "limit", strconv.Itoa(omnpkg.MaxExportBundleBytes)),
			oneStepExportTooLarge, nil)
		return
	}
	f, err := os.Open(ef.Path)
	if err != nil {
		writePackageErr(w, "export", fmt.Errorf("open the finished bundle: %w", err))
		return
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			slog.Warn("packages: close the finished bundle failed", "error", cerr)
		}
	}()
	details := map[string]string{"package_sha256": ef.SHA256}
	if bind.planID != "" {
		details["plan_id"] = bind.planID
	}
	if err := a.packageAudit("export", actor, strings.Join(ef.AgentIDs, ","), details); err != nil {
		logsafeError("packages: export refused because the audit write failed", "agent_ids", ef.AgentIDs, "error", err)
		writePackageError(w, packageErr(packageCodeAuditFailed), nil)
		return
	}
	name := bind.fileName
	if name == "" {
		name = omnpkg.BundleFileName(src.agentNames(ef.AgentIDs), now)
	}
	applyPackageDownloadHeaders(w, name)
	w.Header().Set("Content-Length", strconv.FormatInt(ef.Size, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(longOpBody(w, r), f); err != nil {
		logsafeDebug("packages: write export body failed", "agent_ids", ef.AgentIDs, "error", err)
	}
}

// packageExportSource is the engine's store edge for export: the stored
// record from the agent store and the agent's home folder. It never opens
// config.json, credentials or keys (FR-013).
type packageExportSource struct {
	a     *restAPI
	names map[string]string // agent ID to name, as last read, for the download file name
}

func (s *packageExportSource) AgentRecord(id string) ([]byte, error) {
	name, rec, err := packageAgentRecordAt(s.a.homePath, id)
	if err != nil {
		return nil, err
	}
	if s.names == nil {
		s.names = map[string]string{}
	}
	s.names[id] = name
	return rec, nil
}

// agentNames is the names of the agents ids, in that order, as AgentRecord
// read them (the resolver and the capture may each read an agent; an ID is
// counted once).
func (s *packageExportSource) agentNames(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.names[id])
	}
	return out
}

// packageAgentRecordAt is the export rule for an agent's stored record under
// the data directory home, with no running api (CA ruling 115 item 4): a bad
// or unknown ID is agent_not_found; any other store error is returned as is.
// It returns the agent's name and its record as JSON.
func packageAgentRecordAt(home, id string) (name string, record []byte, err error) {
	if agentstore.ValidateAgentID(id) != nil {
		return "", nil, packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	agent, err := agentstore.New(home).Get(id)
	if errors.Is(err, entity.ErrNotFound) {
		return "", nil, packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	if err != nil {
		return "", nil, err
	}
	record, err = json.Marshal(agent)
	if err != nil {
		return "", nil, err
	}
	return agent.Name, record, nil
}

// CaptureAgent runs read under the agent's entity lock
// (agentstore.Store.CaptureForExport; omnpkg.AgentLocker, LJ-05, DLJ-3), so no
// store write to the agent happens while its files are captured. AgentRecord
// inside read uses the store's lock-free Get, so the lock is not taken twice.
// A bad ID or a missing agent is agent_not_found; read's own error is
// returned as read returned it.
func (s *packageExportSource) CaptureAgent(id string, read func() error) error {
	var readErr error
	err := agentstore.New(s.a.homePath).CaptureForExport(id, func(string) error {
		readErr = read()
		return readErr
	})
	if readErr != nil {
		return readErr
	}
	if errors.Is(err, agentstore.ErrInvalidAgentID) || errors.Is(err, entity.ErrNotFound) {
		return packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	return err
}

// AgentHomeDir is the folder the running agent uses (CA ruling 87): the
// runtime's own rule, agenthome.Resolve over the agent's entry in the
// running config and the agent defaults. A custom home (AgentConfig.Home)
// is that folder; any other agent gets agents/<id> under the data
// directory. The ID is checked the same way AgentRecord checks it (which
// runs first) and must be a single local path element.
// errNoAgentHomeConfig is packageAgentHomeDirAt's refusal without a config
// (CA ruling 117): an internal error, not a wire code.
var errNoAgentHomeConfig = errors.New("agent home folder: no config to resolve it from")

func (s *packageExportSource) AgentHomeDir(id string) (string, error) {
	return packageAgentHomeDirAt(s.a.agentLoop.GetConfig(), id)
}

// packageAgentHomeDirAt is the export rule for an agent's home folder over a
// config with no running api (CA ruling 115 item 4): the request method and
// the boot Host both call it. A bad or non-local ID is agent_not_found. A nil
// cfg is an error, never a default path (CA ruling 117: unlike
// packageIsCoreAgentIn, a guessed home would read the wrong folder).
func packageAgentHomeDirAt(cfg *config.Config, id string) (string, error) {
	if agentstore.ValidateAgentID(id) != nil {
		return "", packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	if !filepath.IsLocal(id) {
		return "", packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	if cfg == nil {
		return "", errNoAgentHomeConfig
	}
	ac := &config.AgentConfig{ID: id}
	for i := range cfg.Agents.List {
		if cfg.Agents.List[i].ID == id {
			ac = &cfg.Agents.List[i]
			break
		}
	}
	return agenthome.Resolve(ac, &cfg.Agents.Defaults), nil
}

// IsCoreAgent reports built-in, system and shipped agents (Dataset D4): a
// shipped core ID, or a live roster entry of type core or system. Built-in
// agents are never exported (chief ruling 4).
func (s *packageExportSource) IsCoreAgent(id string) bool {
	return packageIsCoreAgentIn(s.a.agentLoop.GetConfig(), id)
}

// packageIsCoreAgentIn is the one export rule for built-in, system and
// shipped agents, over a config with no running api (CA ruling 115 item 4):
// the request method and the boot Host both call it. A nil cfg counts only
// the shipped core, subagent-tier and system ID checks.
func packageIsCoreAgentIn(cfg *config.Config, id string) bool {
	cid := coreagent.CoreAgentID(id)
	if coreagent.IsCoreAgent(id) || coreagent.IsSubagentTierID(cid) || coreagent.IsSystemAgentID(cid) {
		return true
	}
	if cfg == nil {
		return false
	}
	for _, ac := range cfg.Agents.List {
		if ac.ID == id {
			return ac.Locked || ac.Type == config.AgentTypeCore || ac.Type == config.AgentTypeSystem
		}
	}
	return false
}
