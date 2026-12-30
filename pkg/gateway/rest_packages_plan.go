// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_plan.go: the export review ("plan") routes of epic #1094
// slice B1 (spec docs/internal/specs/export-import-b1-spec.md, "API and Data",
// FR-001…FR-009): POST /api/v1/packages/export/plan and
// GET /api/v1/packages/export/plan/{plan_id}, over an in-memory plan store.
// The review writes nothing, writes no audit entry and uses no upload slot.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const (
	// packagePlanStoreCap is the most reviews the gateway holds (FR-008).
	packagePlanStoreCap = 32
	// packageCodePlanNotFound answers an unknown, malformed or expired review.
	packageCodePlanNotFound = "plan_not_found"
	// packagePlanReadPrefix is the read route's subtree prefix.
	packagePlanReadPrefix = "/api/v1/packages/export/plan/"
)

// packagePlanStore holds reviews in memory, keyed by plan_id. It keeps the
// response (the generated wire value), the selection the review resolved and
// its capture digest (large files DLJ-4, base I17): never bundle bytes. Plans
// do not survive a gateway restart.
type packagePlanStore struct {
	plans map[string]packageHeldPlan
}

// packageHeldPlan is one held review: what GET …/plan/{plan_id} answers, and
// what GET …/plan/{plan_id}/file exports and compares. actor is the session
// that created it: only that session may export it (spec-base
// downloadPackageExport, CA ruling 136); any other gets plan_stale.
type packageHeldPlan struct {
	wire   gen.PackageExportPlan
	sel    omnpkg.Selection
	digest string
	actor  string
}

// put stores p, first making room when the store is full: expired reviews
// are dropped, then the oldest by created_at until one place is free (FR-008).
func (s *packagePlanStore) put(p packageHeldPlan) {
	if s.plans == nil {
		s.plans = map[string]packageHeldPlan{}
	}
	if len(s.plans) >= packagePlanStoreCap {
		now := packageNow()
		for id, held := range s.plans {
			if !now.Before(held.wire.ExpiresAt) {
				delete(s.plans, id)
			}
		}
	}
	if over := len(s.plans) - packagePlanStoreCap + 1; over > 0 {
		ids := make([]string, 0, len(s.plans))
		for id := range s.plans {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool {
			return s.plans[ids[i]].wire.CreatedAt.Before(s.plans[ids[j]].wire.CreatedAt)
		})
		for _, id := range ids[:over] {
			delete(s.plans, id)
		}
	}
	s.plans[p.wire.PlanId.String()] = p
}

// get returns the review while now is before its expires_at (FR-007). An
// expired review is dropped on the way.
func (s *packagePlanStore) get(id string) (packageHeldPlan, bool) {
	p, ok := s.plans[id]
	if !ok {
		return packageHeldPlan{}, false
	}
	if !packageNow().Before(p.wire.ExpiresAt) {
		delete(s.plans, id)
		return packageHeldPlan{}, false
	}
	return p, true
}

func (a *restAPI) storePackagePlan(p packageHeldPlan) {
	a.packages.mu.Lock()
	defer a.packages.mu.Unlock()
	a.packages.plans.put(p)
}

func (a *restAPI) loadPackagePlan(id string) (packageHeldPlan, bool) {
	a.packages.mu.Lock()
	defer a.packages.mu.Unlock()
	return a.packages.plans.get(id)
}

// handlePackageExportPlanCreate is POST /api/v1/packages/export/plan (FR-001,
// FR-002): the same capture, cleaning and refusals as the export, answered as
// 201 PackageExportPlan.
func (a *restAPI) handlePackageExportPlanCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req gen.PackageExportPlanRequest
	if tooLarge, err := decodePackagePlanRequest(r, &req); err != nil {
		if tooLarge {
			jsonErr(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		jsonErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	sel, field, ok := packagePlanSelection(req)
	if !ok {
		jsonErrField(w, http.StatusBadRequest, packagePlanFieldMsg[field], field)
		return
	}
	if packageT5.PlanOpenSecretFile != nil {
		packageT5.PlanOpenSecretFile()
	}
	src := &packageExportSource{a: a}
	plan, err := packageBuildExportPlan(a.newPackageHost("", nil), src, sel, packageNow())
	if err != nil {
		a.writeExportErr(w, "export plan", err)
		return
	}
	wire, err := packagePlanToWire(plan)
	if err != nil {
		writePackageErr(w, "export plan", err)
		return
	}
	// size_estimate_bytes: the items' bytes only (CA ruling A, 4 Dec); the
	// review's capture is admitted through the disk ledger with it.
	estimate := plan.SizeEstimateBytes()
	wire.SizeEstimateBytes = &estimate
	actor := a.packageActor(r)
	// The second capture admits the size through the disk ledger. The digest
	// held is the one of the capture the rows above came from: anything that
	// changed after it makes the download ask for a fresh review.
	digest, err := a.packageReviewDigest(r.Context(), actor, sel, packageSizeEstimate(wire))
	if err != nil {
		a.writeExportErr(w, "export plan", err)
		return
	}
	if plan.CaptureDigest != "" {
		digest = plan.CaptureDigest
	}
	a.storePackagePlan(packageHeldPlan{wire: wire, sel: sel, digest: digest, actor: actor})
	writeJSON(w, http.StatusCreated, wire)
}

// packageBuildExportPlan is the engine's review builder. A variable only so
// the route tests can see the Selection a request becomes without depending
// on the review the engine builds from it.
var packageBuildExportPlan = omnpkg.BuildExportPlan

// packagePlanFieldMsg is the 400 text for a request member outside the
// contract's enums (the route's only own refusals).
var packagePlanFieldMsg = map[string]string{
	"scope": `scope is required and must be one of "agents", "pick", "workspace", "everything"`,
	"types": `types may only contain "memory", "knowledge", "files"`,
}

// packagePlanSelection maps the review request onto the engine's selection
// (landing 1 base S5): scope, agent_ids, roots, exclude and types as given.
// It refuses only what the contract's enums rule out (scope, a types value),
// answering the member's name; every selection rule (no_roots,
// scope_roots_mismatch, counts, duplicates, root kinds, exclude) is the one
// resolver's (omnpkg.ResolveSelection), reached through BuildExportPlan.
// Absent types keeps the scope's default; types given, even empty, is exactly
// that list (TypesGiven).
func packagePlanSelection(req gen.PackageExportPlanRequest) (sel omnpkg.Selection, field string, ok bool) {
	if !req.Scope.Valid() {
		return omnpkg.Selection{}, "scope", false
	}
	sel = omnpkg.Selection{
		Scope:    string(req.Scope),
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

// packageElementRefs maps wire element refs onto the engine's; nil stays nil.
func packageElementRefs(refs *[]gen.PackageElementRef) []omnpkg.ElementRef {
	if refs == nil {
		return nil
	}
	out := make([]omnpkg.ElementRef, 0, len(*refs))
	for _, r := range *refs {
		out = append(out, omnpkg.ElementRef{Type: r.Type, ID: r.Id})
	}
	return out
}

// packageReviewDigest runs the export's capture for the review and returns
// the capture digest the file route compares (DLJ-4). Its run folder under
// backups/.exports/ is only a path: it is created only when a capture is
// over the memory rule, and removed when the review ends either way. The
// captures are admitted through the disk ledger with the plan's size
// estimate (DLJ-20 phase 3): a refusal is 507 insufficient_disk.
func (a *restAPI) packageReviewDigest(ctx context.Context, actor string, sel omnpkg.Selection, estimate int64) (string, error) {
	dir := filepath.Join(omnpkg.ExportsDir(a.homePath), uuid.NewString())
	defer removePackageExportRun(dir)
	h := a.newPackageHost(actor, &omnpkg.RunContext{Op: omnpkg.RunOpReview})
	return omnpkg.ReviewDigestOpts(ctx, h, packageReviewSource{s: &packageExportSource{a: a}}, sel, dir,
		omnpkg.ReviewOptions{Ledger: a.packageLedger(), SizeEstimate: estimate})
}

// packageSizeEstimate is the plan's size_estimate_bytes, 0 when absent.
func packageSizeEstimate(p gen.PackageExportPlan) int64 {
	if p.SizeEstimateBytes == nil {
		return 0
	}
	return *p.SizeEstimateBytes
}

// packageReviewSource is the export's store edge for the review: the same
// reads, but not an omnpkg.AgentLocker. The agent's entity lock is taken
// through a lock file in the store, and the review writes nothing (FR-006,
// TestExportPlanHandler_WritesNothing). The export's own capture is the one
// under the lock (DLJ-3); the review only needs the shape for its digest.
type packageReviewSource struct{ s *packageExportSource }

func (r packageReviewSource) AgentRecord(id string) ([]byte, error)  { return r.s.AgentRecord(id) }
func (r packageReviewSource) AgentHomeDir(id string) (string, error) { return r.s.AgentHomeDir(id) }
func (r packageReviewSource) IsCoreAgent(id string) bool             { return r.s.IsCoreAgent(id) }

// handlePackageExportPlanRead is GET /api/v1/packages/export/plan/{plan_id}
// (FR-007): the stored review unchanged while held, else 404 plan_not_found.
// A review another signed-in user created answers exactly like an unknown
// one (CA ruling on the BE-G review, F2), the same owner check as the export
// and the file download.
func (a *restAPI) handlePackageExportPlanRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, _ := strings.CutPrefix(r.URL.Path, packagePlanReadPrefix)
	// Landing 1 (CA ruling 09:52Z, Q-LJ-3 A): GET …/plan/{plan_id}/file is
	// the plain download link of a review (downloadPackageExport,
	// rest_packages_download.go).
	if planID, sub, _ := strings.Cut(id, "/"); planID != "" && sub == "file" {
		a.handlePackageExportDownload(w, r, planID)
		return
	}
	held, ok := a.loadPackagePlan(id)
	if !ok || held.actor != a.packageActor(r) {
		writePackageError(w, packageErr(packageCodePlanNotFound), nil)
		return
	}
	writeJSON(w, http.StatusOK, held.wire)
}

// decodePackagePlanRequest decodes the review request strictly (an unknown
// property is a 400) and then reads the rest of the body through the route's
// 1 MiB limiter. tooLarge reports that limit.
func decodePackagePlanRequest(r *http.Request, dst *gen.PackageExportPlanRequest) (tooLarge bool, err error) {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err = dec.Decode(dst)
	if err == nil {
		if _, err = io.Copy(io.Discard, r.Body); err != nil {
			err = fmt.Errorf("read request body: %w", err)
		}
	}
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe), err
}

// packagePlanToWire maps the engine's review onto the generated wire type.
// The two share their JSON field names; decoding strictly makes any drift
// between them an error rather than a silently dropped field.
func packagePlanToWire(plan *omnpkg.ExportPlan) (gen.PackageExportPlan, error) {
	var wire gen.PackageExportPlan
	raw, err := json.Marshal(plan)
	if err != nil {
		return wire, fmt.Errorf("encode export plan: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return wire, fmt.Errorf("map export plan to its wire type: %w", err)
	}
	return wire, nil
}
