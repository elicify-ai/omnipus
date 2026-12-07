package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B8R-07 / CA151 Q6 / PackageImportUndoneDetails.reason. Neither the
// expected word nor the error class is inferred from running an import.
func TestB8UndoAnswer_ReasonClassifiesTypedAndWrappedCauses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		want  string
	}{
		{"nil", nil, "step_failed"},
		{"ordinary", errors.New("synthetic step failure"), "step_failed"},
		{"other_package_error", &omnpkg.PackageError{Code: "target_ambiguous", Detail: map[string]string{"reason": "changed_since_preview"}}, "step_failed"},
		{"target_changed", &omnpkg.PackageError{Code: "target_changed"}, "target_changed"},
		{"wrapped_target_changed", fmt.Errorf("step: %w", &omnpkg.PackageError{Code: "target_changed"}), "target_changed"},
		{"changed_since_preview", &omnpkg.PackageError{Code: "target_changed", Detail: map[string]string{"reason": "changed_since_preview"}}, "changed_since_preview"},
		{"wrapped_changed_since_preview", fmt.Errorf("step: %w", &omnpkg.PackageError{Code: "target_changed", Detail: map[string]string{"reason": "changed_since_preview"}}), "changed_since_preview"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := packageUndo{cause: tc.cause}
			require.Equal(t, tc.want, u.undoneReason(), "typed cause, not message matching or a generic failure")
		})
	}
}

// Exercise the real answerUndo adapter on an explicitly supplied inverse
// outcome, with a real staging registry/journal/audit host. This does NOT
// simulate a store compare, run an inverse, or close the phase-signal gap.
func TestB8UndoAnswer_CompareRefusal409KeepsTargetAndUndoneDetails(t *testing.T) {
	for _, tc := range []struct {
		name               string
		cause              error
		status             int
		code, reason       string
		target, incomplete bool
	}{
		{"ordinary_complete", errors.New("synthetic step failure"), http.StatusInternalServerError, "import_rolled_back", "step_failed", false, false},
		{"other_package_complete", &omnpkg.PackageError{Code: "target_ambiguous"}, http.StatusInternalServerError, "import_rolled_back", "step_failed", false, false},
		{"target_changed_complete", &omnpkg.PackageError{Code: "target_changed", Detail: map[string]string{"target": "b8-notes"}}, http.StatusConflict, "target_changed", "target_changed", true, false},
		{"wrapped_preview_changed_complete", fmt.Errorf("step: %w", &omnpkg.PackageError{Code: "target_changed", Detail: map[string]string{"target": "b8-notes", "reason": "changed_since_preview"}}), http.StatusConflict, "target_changed", "changed_since_preview", true, false},
		{"target_changed_incomplete", &omnpkg.PackageError{Code: "target_changed", Detail: map[string]string{"target": "b8-notes"}}, http.StatusInternalServerError, "import_rollback_incomplete", "target_changed", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			reg := f.api.packageRegistry()
			dir, err := reg.Dir(f.id)
			require.NoError(t, err)
			require.NoError(t, reg.BeginApply(f.id), "fixture: response adapter starts with an applying staging")
			plan := &omnpkg.ImportPlan{Items: []omnpkg.JournalItem{{Ref: "skill:B8-Notes", Kind: "skill", Target: "b8-notes", Action: "replace", State: omnpkg.ItemStateUndone}}}
			host := f.api.newPackageHost("b8-first-person", &omnpkg.RunContext{})
			run := &packageApplyRun{a: f.api, ctx: packageCtx(t), stagingID: f.id, stagingDir: dir, workspaceID: f.ws, actor: "b8-first-person", mode: "replace", kinds: &packageKinds{plan: plan, host: host}}
			u := &packageUndo{cause: tc.cause, causeRef: "skill:B8-Notes"}
			want := map[string]any{"staging_id": f.id, "reason": tc.reason, "failed_ref": "skill:B8-Notes", "removed_with_work": []any{}}
			state := omnpkg.JournalRolledBack
			if tc.target {
				want["target"] = "b8-notes"
			}
			if tc.incomplete {
				u.errs = []error{errors.New("synthetic inverse failure")}
				u.failedRef, u.failedStep = "skill:B8-Notes", "skill"
				u.leftovers = []string{"skill_folder"}
				want["failed_step"], want["leftovers"], want["leftover_count"] = "skill", []any{"skill_folder"}, float64(1)
				state = omnpkg.JournalRollbackIncomplete
			}
			w := newPackageDeadlineRecorder()
			run.answerUndo(w, u)
			got := requirePackageStatus(t, packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}, tc.status, tc.code)
			require.NotNil(t, got.Details)
			require.Equal(t, want, *got.Details, "all specified target and inverse details survive the actual response adapter")
			if tc.incomplete {
				saved, journalErr := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
				require.NoError(t, journalErr)
				require.Equal(t, state, saved.State, "CA157(a): incomplete rollback keeps its durable recovery journal")
			} else {
				_, statErr := os.Stat(dir)
				require.ErrorIs(t, statErr, os.ErrNotExist, "CA157(a): clean rolled_back staging is retired, with no pending inverse work")
			}
		})
	}
}
