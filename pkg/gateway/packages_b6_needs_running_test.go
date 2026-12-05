package gateway

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
)

// CA: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// S6: /workspace/logs/1094/spec-b6-workspace.md.
// CA 110 lines 413–418: api nil alone is the boot refusal; not nil loop/cron under a non-nil api.
func TestB6DeleteWorkspaceNeedsRunningGateway(t *testing.T) {
	t.Run("api_nil_boot_deps", func(t *testing.T) {
		f := newB6DeleteFixture(t, 1)
		bootHost := b6DeleteWorkspaceBootHost(t, f)
		before := b6TargetSnapshot(t, f) // After real boot setup; before DeleteWorkspace.
		out, err := bootHost.Workspaces().DeleteWorkspace(context.Background(), f.id, "", f.manifest, nil)
		// CA 108 line 406, CA 110 lines 413–414/418; S6 lines 166/235: api-nil boot refusal.
		assert.ErrorIs(t, err, omnpkg.ErrNeedsRunningGateway)
		// CA 108 line 406 and CA 110 lines 413/418: before any stage, no reported removal.
		assert.Equal(t, omnpkg.WorkspaceDeleteOutcome{}, out)
		// CA 108 line 406 and CA 110 lines 413/418: all persisted target/config/credential/cron bytes unchanged.
		assert.Equal(t, before, b6TargetSnapshot(t, f))
	})
}

// CA 103 line 375, amended by CA 110 lines 413–415/418: reuse the real boot assembly, api nil.
// No second Host, request Host with services stripped, or test-authored deletion/sentinel implementation.
func b6DeleteWorkspaceBootHost(t *testing.T, f *b6DeleteFixture) omnpkg.Host {
	t.Helper()
	// CA 103 line 375 / CA 110 lines 413–418: BE1's production deps/constructor are absent at this source.
	t.Fatal("BLOCKED: real packageHostDeps/newPackageHost boot assembly with api nil is unavailable; required by CA 103 and CA 110")
	return nil // Unreachable; never a successful nil Host, skip, or fake implementation.
}
