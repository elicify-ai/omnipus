//go:build darwin || linux

package tools

import (
	"runtime"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// R7's oracle is derived from the founder-approved SEC-03 correction, not
// blindReachSentence output. Keep the exact pre-round macOS/older-ABI copy;
// the new Linux copy names TCP destination ports and the UDP exception.
// No fake OS/kernel probe, production mutation, copied function, or skip.
// A run covers ONLY its logged native platform and ABI, never all variants.
func TestP8BlindReachSentenceMatchesNativeBoundary(t *testing.T) {
	const macOS = "Approving lets this command reach any address on ports 53, 80 and 443, plus Omnipus's local proxy port when one is running. The operating system limits ports, not addresses; the proxy's address list still applies to traffic sent through it."
	const olderLinux = macOS + " Port limits are not enforced on this system, so approving allows any port."
	const tcpOnlyLinux = "Approving lets this command reach any address on TCP destination ports 53, 80 and 443, plus Omnipus's local proxy port when one is running. The operating system limits TCP ports, not addresses; UDP ports are not confined. The proxy's address list still applies to traffic sent through it."

	abi := sandbox.ProbeLandlockABI()
	want := macOS
	profile := "macOS (unchanged control)"
	if runtime.GOOS == "linux" {
		want, profile = olderLinux, "Linux ABI below 4 (unchanged control)"
		if abi >= 4 {
			want, profile = tcpOnlyLinux, "Linux ABI 4+ (TCP only, UDP unconfined)"
		}
	}
	t.Logf("R7 native profile: %s; GOOS=%s; probed Landlock ABI=%d", profile, runtime.GOOS, abi)
	t.Run("exact-reach-sentence", func(t *testing.T) {
		assert.Equal(t, want, blindReachSentence(), "R7: card must disclose this platform's actual port boundary")
	})
	t.Run("real-combined-approval-note", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		const command = `echo "$X"`
		perm, refused := tool.enforceShellPermissionMode(ctx, command)
		require.Nil(t, refused)
		require.NotNil(t, perm)
		card := p8OnlyCard(t, human, command, "blind_preflight")
		assert.Equal(t, "No address is visible in the command text. "+want, card["note"],
			"R7: actual server note must convey the corrected reach without changing address or file-note ownership")
	})
}
