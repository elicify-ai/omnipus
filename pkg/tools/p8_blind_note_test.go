//go:build !windows

package tools

import (
	"runtime"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/require"
)

// P8 §5.2/5.3, architect F2 and the dispatcher's clarified three-case contract:
// combined cards contain addresses/reach only; covered-network file-only cards
// contain the allowance sentence only; a no-network file-only note retains the
// non-empty Files explanation so the front end keeps its banner. Whole-note
// equality catches duplication that Contains cannot see.
func TestP8BlindCardNoteHasOnlyNetworkSentences(t *testing.T) {
	// R7 changes Linux ABI 4+ disclosure only. Preserve the proxy-running
	// qualifier, UTC date display, and all file-only note expectations.
	wantReach := p8ExpectedBlindReachSentence(t)
	for _, covered := range []bool{false, true} {
		kind := "blind_preflight"
		if covered {
			kind = "fs_preflight_blind"
		}
		for _, row := range []struct {
			name, command, addresses string
			hosts                    []string
		}{
			{"visible_host", `curl "$X" https://example.com`, "Addresses visible in the command: example.com. Variables, scripts or configuration can name others.", []string{"example.com"}},
			{"no_visible_host", `echo "$X"`, "No address is visible in the command text.", nil},
		} {
			t.Run(kind+"/"+row.name, func(t *testing.T) {
				tool, ctx, human := p8BlindFixture(t, 0)
				now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
				security.SetApprovalGrantStoreClock(tool.approvalGrants, func() time.Time { return now }, func() time.Duration { return 0 })
				want := row.addresses + " " + wantReach
				if covered {
					end, ok := tool.approvalGrants.RecordNetworkGrantFor("agent-1", row.hosts, time.Hour)
					require.True(t, ok, "instrument: seed a real covering timed allowance")
					require.Equal(t, now.Add(time.Hour), end)
					require.True(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
					// Fixed-clock arithmetic: 12:00 UTC + 1 hour = 13:00 UTC.
					want = "Network is already allowed until 13:00 UTC on 5 Dec 2026, and this click adds no network access."
				} else {
					require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
				}
				perm, refused := tool.enforceShellPermissionMode(ctx, row.command)
				require.Nil(t, refused)
				require.NotNil(t, perm)
				card := p8OnlyCard(t, human, row.command, kind)
				require.Equal(t, want, card["note"], "§5.2: server note must not repeat the card's headline or Files explanation, or omit network context")
			})
		}
	}
	t.Run("fs_preflight_blind/no_network_required", func(t *testing.T) {
		tool, _, _ := p8BlindFixture(t, 0)
		// Exercise the real note builder's no-network branch directly. The
		// four cases above capture the other branches at the approval boundary.
		require.Equal(t,
			"This run only. No file access is added; the sandbox and protected-file rules still apply.",
			tool.blindCardNote("agent-1", networkNeed{}, false),
			"the accepted non-empty fallback must keep the file-only banner without duplicating its headline")
	})
}

// P8 fix-round R7 / SEC-03: these literal expectations come from the approved
// TCP-only/UDP-unconfined correction, not the production sentence. Select only
// the actual native platform and ABI; no run establishes the other variants.
func p8ExpectedBlindReachSentence(t *testing.T) string {
	t.Helper()
	const macOS = "Approving lets this command reach any address on ports 53, 80 and 443, plus Omnipus's local proxy port when one is running. The operating system limits ports, not addresses; the proxy's address list still applies to traffic sent through it."
	const olderLinux = macOS + " Port limits are not enforced on this system, so approving allows any port."
	const tcpOnlyLinux = "Approving lets this command reach any address on TCP destination ports 53, 80 and 443, plus Omnipus's local proxy port when one is running. The operating system limits TCP ports, not addresses; UDP ports are not confined. The proxy's address list still applies to traffic sent through it."

	abi := sandbox.ProbeLandlockABI()
	t.Logf("R7 reconciled note profile: GOOS=%s; probed Landlock ABI=%d", runtime.GOOS, abi)
	if runtime.GOOS == "linux" {
		if abi >= 4 {
			return tcpOnlyLinux
		}
		return olderLinux
	}
	return macOS
}
