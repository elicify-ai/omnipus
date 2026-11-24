//go:build omnipus_uat_seams

package gateway

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// FR-055 and spec "Fault build" (spec line 1803): in the build tagged
// omnipus_uat_seams the packageT5 seams are switched on by the two start-up
// variables, read once at start. This is the positive control of
// TestB2UATSeamsAbsentFromDefaultBuild: the same child process, the same check,
// the opposite expectation. It compiles only with the tag, so a default run never
// sees it; run it with
//
//	go test -tags goolm,stdjson,omnipus_uat_seams -p 1 -count=1 -v -run '^TestB2UATSeams' ./pkg/gateway/
//
// and count the named result lines. On the unchanged release the tag selects no
// production code, so every row here fails: the child finds no seam switched on.
// Each variable is tried alone, so a build that honours only one of them fails.
func TestB2UATSeamsHonourEnvInFaultBuild(t *testing.T) {
	for _, step := range b2SeamSteps {
		for _, variant := range []struct{ name, failValue, pauseValue string }{
			{"fail_only", step + ":1", ""},
			{"pause_only", "", step + ":1:3600"},
		} {
			t.Run(step+"_"+variant.name, func(t *testing.T) {
				out, err := b2RunSeamChild(t, variant.failValue, variant.pauseValue, "on")
				require.NoError(t, err, "FR-055: the fault build must switch a seam on from its start-up variable (%s, step %s); child output:\n%s", variant.name, step, out)
				require.Contains(t, out, "switched_on=true", "the child found the seam the variable switches on")
			})
		}
	}
}
