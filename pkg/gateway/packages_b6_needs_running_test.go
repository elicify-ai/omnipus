package gateway

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
)

// Traces to: /workspace/logs/1094/spec-b6-workspace.md lines 166 (RQ2), 235 (B6W-19).
// CA rulings 103 and 108 Q2, /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 375, 406:
// DeleteWorkspace itself refuses on the Host built through production boot dependencies, before any stage.
func TestB6DeleteWorkspaceNeedsRunningGateway(t *testing.T) {
	for _, name := range []string{"agent_loop_not_set", "cron_service_not_set", "both_not_set"} {
		t.Run(name, func(t *testing.T) {
			f := newB6DeleteFixture(t, 1)
			bootHost := b6DeleteWorkspaceBootHost(t, f, name)
			// Snapshot after boot setup, immediately before the deletion boundary.
			before := b6TargetSnapshot(t, f)
			out, err := bootHost.Workspaces().DeleteWorkspace(context.Background(), f.id, "", f.manifest, nil)
			// R108 Q2, /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md line 406;
			// /workspace/logs/1094/spec-b6-workspace.md lines 166, 235: DeleteWorkspace itself refuses before its first stage.
			assert.ErrorIs(t, err, omnpkg.ErrNeedsRunningGateway)
			// R108 Q2 line 406: no stage runs; do not report any removals.
			assert.Equal(t, omnpkg.WorkspaceDeleteOutcome{}, out)
			// R108 Q2 line 406: preserve the entire persisted target/config/credential/cron before-image.
			assert.Equal(t, before, b6TargetSnapshot(t, f))
		})
	}
}

// Traces to: CA 103 line 375 and CA 108 Q2 line 406,
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// This helper must obtain the production boot-deps Host, never manufacture a second Host or strip request services.
// Preserve all three named cases; unsupported boot permutations stay individually BLOCKED, never duplicates or skips.
func b6DeleteWorkspaceBootHost(t *testing.T, f *b6DeleteFixture, bootCase string) omnpkg.Host {
	t.Helper()
	// CA 103 line 375 and CA 108 Q2 line 406, /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md:
	// the required packageHostDeps/newPackageHost boot assembly is absent at this HEAD; BE1 supplies the real path.
	t.Fatalf("BLOCKED: real boot-deps Host assembly is unavailable for %s; required by CA 103 and CA 108 Q2", bootCase)
	return nil // Unreachable after Fatalf; never a successful nil Host or a fake implementation.
}
