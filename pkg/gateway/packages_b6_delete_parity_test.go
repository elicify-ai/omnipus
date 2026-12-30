package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Traces to: /workspace/logs/1094/spec-base.md line 486 (U2h);
// /workspace/logs/1094/spec-b6-workspace.md line 235 (B6W-19), line 534 (B6T-12).
// PARITY, GREEN-FIRST: this checks ordinary deletion is unchanged. It proves no
// new package DeleteWorkspace implementation: that method is independently RED.
// Equivalent copies of one real fixture take REST vs the same stages with nil guard.
func TestB6DeleteWorkspaceNilGuardRESTParity(t *testing.T) {
	stages := newB6DeleteFixture(t, 2)
	b6SettleSeedChats(t, stages)
	stagesBefore := b6ControlSnapshot(t, stages)
	request := func(f *b6DeleteFixture) *http.Request {
		r := httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+f.id+"?revision="+f.stateRev, nil)
		return r.WithContext(contextWithUser(context.Background(), "alice"))
	}
	stageResponse := httptest.NewRecorder()
	rd := &restAPIHandleWorkspaceDelete{a: stages.api, w: stageResponse, r: request(stages), id: stages.id}
	stopped := true
	switch remove := any(rd.removeRecord).(type) {
	case func() bool:
		// Base U2h, spec-base.md line 486: the pre-guard ordinary-delete signature is the parity baseline.
		stopped = remove()
	case func(*omnpkg.UndoGuard) bool:
		// Base U2h, spec-base.md line 486: ordinary deletes pass nil, never an empty person-undo guard.
		stopped = remove(nil)
	case func(...*omnpkg.UndoGuard) bool:
		// Base U2h, spec-base.md line 486: a variadic optional guard also preserves unchanged ordinary callers.
		stopped = remove(nil)
	default:
		// Base U2h, spec-base.md line 486: a changed undocumented signature cannot silently bypass parity.
		t.Fatal("BLOCKED: unsupported removeRecord signature; ordinary-delete nil-guard parity must be retained")
	}
	// Base U2h, spec-base.md line 486: ordinary record removal must actually complete before best-effort stages.
	require.False(t, stopped, "ordinary delete stopped: %s", stageResponse.Body.String())
	rd.releaseRuntimeResources()
	rd.removeBrowserAndStores()
	rd.removeMediaAndDirectory()
	rd.auditAndRespond()
	b6AssertDeletedByID(t, stages)
	b6AssertControl(t, stages, stagesBefore)
	// Keep OMNIPUS_HOME aligned with each copy while its real config refresh runs.
	rest := newB6DeleteFixture(t, 2)
	b6SettleSeedChats(t, rest)
	restBefore := b6ControlSnapshot(t, rest)
	restResponse := httptest.NewRecorder()
	rest.api.HandleWorkspaces(restResponse, request(rest))
	// Base U2h, spec-base.md line 486: the REST outcome remains successful, not just equally unsuccessful.
	require.Equal(t, http.StatusOK, restResponse.Code, restResponse.Body.String())
	// Base U2h, spec-base.md line 486: nil-guard stages preserve the actual REST status.
	assert.Equal(t, restResponse.Code, stageResponse.Code)
	// Base U2h, spec-base.md line 486: preserve complete mutation content, not only HTTP status.
	assert.JSONEq(t, restResponse.Body.String(), stageResponse.Body.String())
	b6AssertDeletedByID(t, rest)
	b6AssertControl(t, rest, restBefore)
}
