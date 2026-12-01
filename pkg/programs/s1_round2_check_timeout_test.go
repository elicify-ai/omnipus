package programs

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// Oracle: #1960 RED round 2, D / pod F-3; ProgramIdentityCheck contract:
// omitted/zero defaults to 20 on save, 1..30 is retained, negatives and 31
// are refused. Literal 20 is the specified oracle, not read from runtime.
func TestS1Round2CustomProgramCheckTimeoutDefaultsOnSave(t *testing.T) {
	for _, seconds := range []int{-1, 0, 1, 2, 20, 29, 30, 31} {
		t.Run(fmt.Sprintf("timeout_%d", seconds), func(t *testing.T) {
			req := acmeBase()
			req.IdentityCheck = &ProgramIdentityCheck{
				ProgramWord: "acme", Args: []string{"whoami"}, TimeoutSeconds: seconds,
			}
			normalized, err := NormalizeCustomRequest(req, []ProgramEntry{githubPreset()})
			if seconds < 0 || seconds > 30 {
				var invalid *ValidationError
				require.ErrorAs(t, err, &invalid, "D: invalid timeout is a field-validation refusal")
				require.False(t, invalid.Conflict, "D: invalid timeout is a 400, not a conflict")
				require.Contains(t, invalid.Message, "timeout", "D: name the offending field")
				return
			}
			require.NoError(t, err, "D: zero/empty timeout defaults on save; positive 1..30 stays valid")
			require.NotNil(t, normalized.IdentityCheck)
			want := seconds
			if seconds == 0 {
				want = 20 // D / F-3 and ProgramIdentityCheck's specified default.
			}
			require.Equal(t, want, normalized.IdentityCheck.TimeoutSeconds, "D: save the exact timeout, not a runtime-only fallback")
			require.NoError(t, ValidateCustomRequest(req, []ProgramEntry{githubPreset()}), "D: validation and normalization must agree")
			again, err := NormalizeCustomRequest(normalized, []ProgramEntry{githubPreset()})
			require.NoError(t, err)
			require.Equal(t, normalized, again, "normalizing an already normalized request is idempotent")
		})
	}
}
