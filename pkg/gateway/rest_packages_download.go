// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_download.go: GET /api/v1/packages/export/plan/{plan_id}/file
// (contract operation downloadPackageExport; epic #1094 landing 1, large
// files DLJ-17, DLJ-1, DLJ-4, DLJ-9, LJ-06, LJ-10, LJ-12, LJ-33). The page's
// plain download link of a review: each GET builds, checks and audits a
// fresh export of the review's selection inside the request, then streams
// it. There is no cached download.

package gateway

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// handlePackageExportDownload answers the file route for planID. The guards
// (withAuth, RequireNotBypass) and the method check ran before it. An
// unknown, expired or malformed plan_id, or a plan another session created
// (spec-base downloadPackageExport: the plan belongs to the requesting
// session), is 409 plan_stale before any disk access (LJ-33, base I34); a
// held review is exported under the long-operation deadlines (DLJ-9, the
// export row of longOpRoutes).
func (a *restAPI) handlePackageExportDownload(w http.ResponseWriter, r *http.Request, planID string) {
	held, ok := a.loadPackagePlan(planID)
	if !ok || held.actor != a.packageActor(r) {
		writePackageError(w, packageErr(omnpkg.CodePlanStale), nil)
		return
	}
	withLongOpRoute(longOpExport, func(w http.ResponseWriter, r *http.Request) {
		a.streamPackageExport(w, r, held)
	})(w, r)
}

// streamPackageExport is DLJ-17 after the plan lookup: wait for the package
// slot (LJ-12; a second export waits, never refused), build the export in a
// fresh run folder bound to the review's digest (DLJ-1, DLJ-4: a different
// shape is 409 plan_stale before any byte or audit entry), write the audit
// entry (LJ-06; its failure is 500 audit_failed with no bytes), then stream
// the bundle with Content-Length and the review's file name. The run folder
// is removed when the response ends, on success and on every refusal
// (LJ-10). A request whose context ends before the audit entry writes no
// entry.
func (a *restAPI) streamPackageExport(w http.ResponseWriter, r *http.Request, held packageHeldPlan) {
	planID := held.wire.PlanId.String()
	release, err := omnpkg.AcquirePackageOp(r.Context())
	if err != nil {
		slog.Info("packages: export download ended while waiting for the package slot", "plan_id", planID, "error", err)
		writePackageErr(w, "export download", err)
		return
	}
	defer release()
	dir, err := omnpkg.NewExportRun(a.homePath)
	if err != nil {
		writePackageErr(w, "export download", err)
		return
	}
	defer removePackageExportRun(dir)
	actor := a.packageActor(r)
	h := a.newPackageHost(actor, &omnpkg.RunContext{Op: omnpkg.RunOpExport})
	ef, err := omnpkg.ExportToFile(r.Context(), h, &packageExportSource{a: a}, held.sel, dir,
		omnpkg.ExportOptions{PlanDigest: held.digest, Now: packageNow(),
			Ledger: a.packageLedger(), SizeEstimate: packageSizeEstimate(held.wire)})
	if err != nil {
		a.writeExportErr(w, "export download", err)
		return
	}
	f, err := os.Open(ef.Path)
	if err != nil {
		writePackageErr(w, "export download", fmt.Errorf("open the finished bundle: %w", err))
		return
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			slog.Warn("packages: close the finished bundle failed", "plan_id", planID, "error", cerr)
		}
	}()
	if err := a.packageAudit("export", actor, strings.Join(ef.AgentIDs, ","), map[string]string{
		"plan_id":        planID,
		"package_sha256": ef.SHA256,
		"capture_digest": ef.Digest,
		"counts":         packageCountsText(ef.Counts),
	}); err != nil {
		slog.Error("packages: export download refused because the audit write failed", "plan_id", planID, "error", err)
		writePackageError(w, packageErr(packageCodeAuditFailed), nil)
		return
	}
	applyPackageDownloadHeaders(w, held.wire.FileName)
	w.Header().Set("Content-Length", strconv.FormatInt(ef.Size, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(longOpBody(w, r), f); err != nil {
		slog.Warn("packages: export download body ended early", "plan_id", planID, "error", err)
	}
}

// packageCountsText is the audit entry's element counts per type, sorted by
// type: "agent=2,skill=1".
func packageCountsText(counts map[string]int) string {
	types := make([]string, 0, len(counts))
	for t := range counts {
		types = append(types, t)
	}
	slices.Sort(types)
	parts := make([]string, 0, len(types))
	for _, t := range types {
		parts = append(parts, t+"="+strconv.Itoa(counts[t]))
	}
	return strings.Join(parts, ",")
}

// removePackageExportRun removes an export or review run folder; a folder
// that was never created is not an error. A removal that fails is logged
// and the folder stays for the start-up wipe of DLJ-2 (omnpkg.WipeExports)
// and the ledger's retained cleanup rows (DLJ-20).
func removePackageExportRun(dir string) {
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Error("packages: remove the export run folder failed", "run", dir, "error", err)
	}
}
