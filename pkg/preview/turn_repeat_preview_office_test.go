//go:build darwin || linux

package preview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// assertConverterProfilePosture checks the MV-3 posture facts that do not
// depend on which folders are listed: the 3 socket rules (the socket
// folder's read, write and bind/connect) rendered for the captured socket
// folder — passed in its real, links-followed form, resolved while the call
// was live — the explicit network deny, and exactly 2 Mach lookups.
func assertConverterProfilePosture(t *testing.T, cs converterStart, profile, socketReal string) {
	t.Helper()
	require.Len(t, cs.policy.UnixSocketRules, 1, "T-102/MV-3: the converter carries exactly the socket folder rule")
	require.Contains(t, profile, fmt.Sprintf("(allow network-bind (subpath %q))", socketReal), "T-102/MV-3: the socket bind rule is in the profile")
	require.Contains(t, profile, fmt.Sprintf("(allow network-outbound (subpath %q))", socketReal), "T-102/MV-3: the socket connect rule is in the profile")
	require.Contains(t, profile, fmt.Sprintf("(allow file-write* (subpath %q))", socketReal), "T-102/MV-3: the socket folder write rule is in the profile")
	require.Contains(t, profile, "(deny network*)", "T-102/MV-3: the profile denies network")
	mach := 0
	for _, line := range strings.Split(profile, "\n") {
		if strings.Contains(line, "(allow mach-lookup") {
			mach++
		}
	}
	require.Equal(t, 2, mach, "T-102/MV-3: exactly 2 Mach lookups (the macOS preamble's two)")
}
