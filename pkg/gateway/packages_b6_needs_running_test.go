package gateway

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
)

// Traces to: /workspace/logs/1094/spec-b6-workspace.md line 166 (RQ2), line 235 (B6W-19).
// CA rulings 102–103, /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 366–379:
// one Host implementation; this existing boundary must refuse services it does not have, without inventing a boot type.
func TestB6DeleteWorkspaceNeedsRunningGateway(t *testing.T) {
	for _, tc := range []struct {
		name           string
		noLoop, noCron bool
	}{
		{"agent_loop_not_set", true, false},
		{"cron_service_not_set", false, true},
		{"both_not_set", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB6DeleteFixture(t, 1)
			before := b6TargetSnapshot(t, f)
			if tc.noLoop {
				f.api.agentLoop = nil
			}
			if tc.noCron {
				f.api.cronService.Store(nil)
			}
			out, err := (&packageWorkspaceAccess{a: f.api}).DeleteWorkspace(context.Background(), f.id, "", f.manifest, nil)
			// RQ2, spec-b6-workspace.md line 166; CA 103: refuse this boundary with the exact service-unavailable sentinel.
			assert.ErrorIs(t, err, omnpkg.ErrNeedsRunningGateway)
			// RQ2, spec-b6-workspace.md line 166: no stage ran and no removals may be reported.
			assert.Equal(t, omnpkg.WorkspaceDeleteOutcome{}, out)
			// D6-12, spec-b6-workspace.md line 191: a deferred cleanup must preserve all actual state for the later pass.
			assert.Equal(t, before, b6TargetSnapshot(t, f))
		})
	}
}
