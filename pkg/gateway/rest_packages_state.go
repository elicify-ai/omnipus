package gateway

// rest_packages_state.go: GET /api/v1/packages/import/{staging_id}
// (getPackageImport, base I33; spec B8 B8R-16, B8R-22; CA rulings 77, 79, 92
// and 95): the state of one import, read from its journal and the staging
// registry, so a reload or a lost answer can show the result and whether
// "Undo this import" is still offered. It reads only: it never begins,
// repeats or finishes an apply or an undo, and never writes the journal.

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// handlePackageImportGet answers the readback of staging id. A journal on disk
// decides the state; without one the registry does: a ready upload is
// staging, an apply that has not written its journal yet is applying, an
// import this gateway finished whose folder a sweep removed is 404
// import_not_found (CA ruling 92), and an ID it never held is 404
// staging_not_found.
func (a *restAPI) handlePackageImportGet(w http.ResponseWriter, id string) {
	if _, err := uuid.Parse(id); err != nil || strings.ContainsAny(id, `/\.`) {
		writePackageError(w, packageErr(omnpkg.CodeStagingNotFound), nil)
		return
	}
	j, err := omnpkg.ReadJournal(filepath.Join(a.packageStagingBase(), id))
	if errors.Is(err, fs.ErrNotExist) {
		a.writeStagingOnlyState(w, id)
		return
	}
	if err != nil {
		slog.Error("packages: read import journal", "staging_id", id, "error", err)
		jsonErr(w, http.StatusInternalServerError, "the import journal could not be read")
		return
	}
	body, err := a.packageImportState(j, packageNow())
	if errors.Is(err, errPackageImportNotCommitted) {
		writePackageError(w, packageErr(omnpkg.CodeImportNotFound), nil)
		return
	}
	if err != nil {
		slog.Error("packages: derive import state", "staging_id", id, "error", err)
		jsonErr(w, http.StatusInternalServerError, "the import state could not be read")
		return
	}
	jsonOK(w, body)
}

// writeStagingOnlyState answers for an ID that has no journal on disk.
func (a *restAPI) writeStagingOnlyState(w http.ResponseWriter, id string) {
	st, err := a.packageRegistry().State(id)
	if err != nil {
		writePackageError(w, packageErr(omnpkg.CodeStagingNotFound), nil)
		return
	}
	switch st {
	case omnpkg.StagingReady:
		jsonOK(w, gen.PackageImportState{State: gen.PackageImportStateStateStaging})
	case omnpkg.StagingApplying:
		jsonOK(w, gen.PackageImportState{State: gen.PackageImportStateStateApplying})
	case omnpkg.StagingDone:
		// Finished here, and its retained folder is gone (the sweep after
		// the 7 days, or an import that was not kept): no import to read.
		writePackageError(w, packageErr(omnpkg.CodeImportNotFound), nil)
	default:
		writePackageError(w, packageErr(omnpkg.CodeStagingNotFound), nil)
	}
}

// errPackageImportNotCommitted is a journal that never became an import a
// person can read back: an apply that failed and was undone automatically.
var errPackageImportNotCommitted = errors.New("the import was not committed")

// packageImportState derives the readback from a journal at now:
//   - started, committing, rolling_back, rollback_incomplete: applying (an
//     apply or an undo is running or is finished at the next start; never
//     expired, B8R-22);
//   - committed or done: committed with undo_until = committed_at + 7 days
//     while now is before it, expired from that instant on (CA ruling 79),
//     and committed without undo_until for a journal with no commit time;
//   - rolled_back by a person undo: partly_undone when it kept an item, else
//     undone (CA ruling 77); a rolled back automatic apply was never an
//     import (errPackageImportNotCommitted).
//
// Only a committed state carries the result and undo_until.
func (a *restAPI) packageImportState(j omnpkg.JournalFile, now time.Time) (gen.PackageImportState, error) {
	switch j.State {
	case omnpkg.JournalStarted, omnpkg.JournalCommitting, omnpkg.JournalRollingBack, omnpkg.JournalRollbackIncomplete:
		return gen.PackageImportState{State: gen.PackageImportStateStateApplying}, nil
	case omnpkg.JournalRolledBack:
		if j.UndoPolicy != omnpkg.UndoPerson {
			return gen.PackageImportState{}, errPackageImportNotCommitted
		}
		for _, it := range j.Items {
			if it.State == omnpkg.ItemStateKept {
				return gen.PackageImportState{State: gen.PackageImportStateStatePartlyUndone}, nil
			}
		}
		return gen.PackageImportState{State: gen.PackageImportStateStateUndone}, nil
	case omnpkg.JournalCommitted, omnpkg.JournalDone:
		var until *time.Time
		if j.CommittedAt != nil {
			u := j.CommittedAt.UTC().Add(omnpkg.UndoWindow)
			if !now.Before(u) {
				return gen.PackageImportState{State: gen.PackageImportStateStateExpired}, nil
			}
			until = &u
		}
		res, err := a.packageReadbackResult(j, until)
		if err != nil {
			return gen.PackageImportState{}, err
		}
		return gen.PackageImportState{State: gen.PackageImportStateStateCommitted, Result: &res, UndoUntil: until}, nil
	}
	return gen.PackageImportState{}, fmt.Errorf("unknown journal state %q", j.State)
}

// packageReadbackResult prefers the result saved at commit. Only older
// journals without a saved result rely on live agent data; they cannot
// reconstruct item rows, historic warnings or secret prompts.
func (a *restAPI) packageReadbackResult(j omnpkg.JournalFile, until *time.Time) (gen.PackageImportResult, error) {
	saved, found, resultErr := completedPackageResult(j)
	if resultErr != nil {
		return gen.PackageImportResult{}, resultErr
	}
	if found {
		if !saved.Mode.Valid() || !saved.Activation.Valid() || saved.Created == nil ||
			saved.Warnings == nil || saved.NeedsSecrets == nil || saved.Items == nil {
			return gen.PackageImportResult{}, errors.New("the completed import result is incomplete")
		}
		saved.UndoUntil = until
		return saved, nil
	}

	mode := gen.PackageImportResultMode(j.Mode)
	if j.Mode == "" {
		mode = gen.PackageImportResultModeNew
	}
	if !mode.Valid() {
		return gen.PackageImportResult{}, fmt.Errorf("journal mode %q is not an import mode", j.Mode)
	}
	ids := j.IDs()
	res := gen.PackageImportResult{
		Mode:         mode,
		Activation:   gen.PackageImportResultActivationActive,
		UndoUntil:    until,
		Created:      resized(gen.PackageImportResult{}.Created, len(ids)),
		Warnings:     resized(gen.PackageImportResult{}.Warnings, 0),
		NeedsSecrets: resized(gen.PackageImportResult{}.NeedsSecrets, 0),
	}
	store := agentstore.New(a.homePath)
	for i, id := range ids {
		src, ok := j.AgentSources[id]
		if !ok || src == "" {
			return gen.PackageImportResult{}, fmt.Errorf("journal has no source ID for new agent %s", id)
		}
		res.Created[i].Type = omnpkg.ElementTypeAgent
		res.Created[i].SourceId = src
		res.Created[i].NewId = id
		ws := j.AgentWorkspaces[id]
		if ws == "" {
			ws = j.WorkspaceID // Older journals only record the selected workspace.
		}
		res.Created[i].WorkspaceId = ws
		cfg, err := store.Get(id)
		if errors.Is(err, entity.ErrNotFound) {
			// Not published (still pending, or deleted since): no live name.
			res.Activation = gen.PackageImportResultActivationPending
			continue
		}
		if err != nil {
			return gen.PackageImportResult{}, fmt.Errorf("read new agent %s: %w", id, err)
		}
		res.Created[i].Name = cfg.Name
	}
	return res, nil
}
