package gateway

// rest_packages_imports.go: GET /api/v1/packages/imports (listPackageImports,
// epic #1094 landing 1, CA ruling on wireframe Q2): the committed imports the
// staging root still holds, newest first, each with its server-derived state
// (committed, expired, applying, undone, partly_undone; CA rulings 79, 80,
// 81), so the Import page finds a finished import from a new tab or another
// browser. Reads the journals under the staging root; writes nothing. Registered in the
// local-mode package routes under adminWrap (auth, refused in bypass mode).

import (
	"log/slog"
	"net/http"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func (a *restAPI) handlePackageImportsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	list, skipped, err := omnpkg.ListUndoableImports(a.packageStagingBase(), packageNow())
	if err != nil {
		slog.Error("packages: list imports", "error", err)
		jsonErr(w, http.StatusInternalServerError, "the import list could not be read")
		return
	}
	for _, s := range skipped {
		// A journal that cannot be read is not an import Undo can act on;
		// start-up recovery keeps and reports it (staging Sweep).
		slog.Warn("packages: import journal unreadable, not listed", "staging_id", s.ID, "error", s.Err)
	}
	body := gen.PackageImportList{Imports: make([]gen.PackageImportSummary, 0, len(list))}
	for _, s := range list {
		body.Imports = append(body.Imports, gen.PackageImportSummary{
			Id:         s.ID,
			ImportedAt: s.ImportedAt,
			UndoUntil:  s.UndoUntil,
			State:      gen.PackageImportSummaryState(s.State),
			Counts:     s.Counts,
		})
	}
	jsonOK(w, body)
}
