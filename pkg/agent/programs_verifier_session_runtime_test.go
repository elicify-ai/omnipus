package agent

// Drive the real verifier dispatch without a supplied job origin. The actual
// child must run without a login. The missing-origin case is not storage damage
// and must not emit its recovery note (one origin per job, rule 6).
import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgramProvenance_ActualVerifierSession(t *testing.T) {
	t.Run("S144_verifier_without_job_origin_runs_without_login", func(t *testing.T) {
		f := newProgramsTurnFixture(t)
		dev := f.mainSession("sales", "dev")
		control, controlResult := programsCountInput(t, f, dev, "s144-verifier-control", programsWebInput())
		require.Equal(t, "16", control, "instrument: this fixture's actual connected identity receives the token on trusted web input")
		require.NotContains(t, controlResult, "Connected programs were not used for this command:")

		inst, ok := f.al.GetRegistry().GetAgent("dev")
		require.True(t, ok)
		verifier, err := f.al.GetSessionStore().NewVerifierSession("dev")
		require.NoError(t, err)
		path := filepath.Join(f.home, "workspaces", "sales", "work", "s144-verifier-count")
		const call = "s144-verifier-count"
		command := fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'PROVENANCE_CHILD_RAN'", path)
		f.provider.setScript(verifier.ID, []providers.LLMResponse{wu5BashCall(call, command), wu5Stop("verifier probe completed")})

		ctx := tools.WithWorkspaceID(context.Background(), "sales")
		_, _, _, err = f.al.dispatchVerifierTurn(ctx, inst, "check the verified work", "s144-verifier", verifier.ID)
		require.NoError(t, err, "instrument: the real verifier dispatch completed its turn")

		result := f.provider.resultForCall(verifier.ID, call)
		require.Contains(t, result, "PROVENANCE_CHILD_RAN", "instrument: the verifier's actual command ran; a refusal or a missed request cannot establish zero")
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "0", strings.TrimSpace(string(raw)), "the verifier command has no supplied job origin and receives no login")
		assert.NotContains(t, result, programsDamagedOriginNotice, "missing runtime origin is not damaged storage")
	})
}
