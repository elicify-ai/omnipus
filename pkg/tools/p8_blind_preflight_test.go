//go:build !windows

package tools

// P8 design rev 3 §5 / §8.2. The human decision is the only fake; preflights,
// the grant store, audit writer, proxy and command runner remain real.
import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

type p8Human struct {
	requests []map[string]any
	approve  bool
	reason   string
	duration time.Duration
}

func (h *p8Human) RequestShellApproval(_ context.Context, _, _, _, _, _ string, args map[string]any) (bool, string, time.Duration) {
	h.requests = append(h.requests, args)
	return h.approve, h.reason, h.duration
}

func p8BlindFixture(t *testing.T, duration time.Duration) (*ExecTool, context.Context, *p8Human) {
	t.Helper()
	tool, ctx, _, _ := permTestFixture(t, ShellModeAuto, true)
	human := &p8Human{approve: true, duration: duration}
	tool.approvalRequester = human
	return tool, WithToolCallID(ctx, "p8-call"), human
}

func p8OnlyCard(t *testing.T, h *p8Human, command, kind string) map[string]any {
	t.Helper()
	require.Len(t, h.requests, 1, "P8 §5.1: exactly one answer settles both blind checks")
	require.Equal(t, kind, h.requests[0]["adr092_kind"])
	require.Equal(t, command, h.requests[0]["command"], "the approved command cannot be rewritten")
	return h.requests[0]
}

func p8NoFileOrCommandGrant(t *testing.T, tool *ExecTool, command string) {
	t.Helper()
	store := tool.approvalGrants
	require.Empty(t, store.AllPathGrants(), "an unreadable command can never create a file grant")
	require.False(t, store.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": command}))
	resolved, err := shellrule.ResolveBinary("ls", os.Getenv("PATH"))
	require.NoError(t, err)
	require.False(t, store.IsPrefixAllowed("session-1", "agent-1", "bash", resolved, []string{"-la"}, false))
}

func TestP8BlindPreflight(t *testing.T) {
	t.Run("T-BC-1_one_combined_card_and_byte_exact_command", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		command := `ls "$OMNIPUS_ENV_PREFIX"`
		perm, refused := tool.enforceShellPermissionMode(ctx, command)
		require.Nil(t, refused)
		require.NotNil(t, perm)
		p8OnlyCard(t, human, command, "blind_preflight")
	})
	t.Run("T-BC-2_visible_hosts_are_not_the_network_boundary", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		command := `curl "$X" https://example.com`
		_, refused := tool.enforceShellPermissionMode(ctx, command)
		require.Nil(t, refused)
		card := p8OnlyCard(t, human, command, "blind_preflight")
		require.Equal(t, []string{"example.com"}, card["hosts"])
		note, ok := card["note"].(string)
		require.True(t, ok)
		require.Contains(t, note, "visible in the command")
		require.Contains(t, note, "Variables, scripts or configuration can name others.")
		require.Equal(t, "Addresses visible in the command: example.com. Variables, scripts or configuration can name others. "+p8ExpectedBlindReachSentence(t), note,
			"R7: visible addresses must be followed by the exact native port-boundary disclosure")
		require.Contains(t, note, "local proxy port")
	})
	t.Run("T-BC-3_no_visible_address_still_discloses_ports", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		command := `echo "$X"`
		_, refused := tool.enforceShellPermissionMode(ctx, command)
		require.Nil(t, refused)
		card := p8OnlyCard(t, human, command, "blind_preflight")
		note, ok := card["note"].(string)
		require.True(t, ok)
		require.Contains(t, note, "No address is visible in the command text.")
		require.Equal(t, "No address is visible in the command text. "+p8ExpectedBlindReachSentence(t), note,
			"R7: a command with no visible address must still disclose the exact native port boundary")
		require.Contains(t, note, "local proxy port")
	})
	t.Run("T-BC-4_once_runs_with_revoked_once_token_and_no_stored_authority", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		proxy, _ := s1BashProxy(t)
		tool.proxy = proxy
		upstream := startLoopbackHTTPServer(t)
		// #2291 masks the built-in proxy login in command output, so the child
		// also records its proxy address in a file for this test to read.
		command := `printf '%s' "$HTTPS_PROXY" > address.txt; printf '%s\n' "$HTTPS_PROXY"; : http://` + upstream + `/`
		result := tool.Execute(ctx, map[string]any{"command": command})
		require.False(t, result.IsError, "approved foreground command must run")
		require.NotNil(t, result.ExitCode)
		require.Equal(t, 0, *result.ExitCode)
		p8OnlyCard(t, human, command, "blind_preflight")
		address, err := os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
		require.NoError(t, err, "the child must have recorded its proxy address")
		require.NotContains(t, string(address), "[FILTERED]", "the recorded address must carry the real login, not the masked form")
		proxyURL, err := url.Parse(strings.TrimSpace(string(address)))
		require.NoError(t, err)
		require.NotNil(t, proxyURL.User)
		require.True(t, strings.HasPrefix(proxyURL.User.Username(), "once-"), "foreground child must get an opaque once- token")
		require.Regexp(t, `^once-[0-9a-f]+$`, proxyURL.User.Username(), "the 403 check below needs a real once- login")
		require.Contains(t, result.ForLLM, "[FILTERED]", "#2291: the printed proxy address must show the masked login")
		require.NotContains(t, result.ForLLM, proxyURL.User.Username(), "#2291: command output must not carry the once- token")
		require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
		p8NoFileOrCommandGrant(t, tool, command)
		transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
		response, err := client.Get("http://" + upstream + "/")
		require.NoError(t, err)
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusForbidden, response.StatusCode, "completed once token must no longer authorize even its named host")
		require.Contains(t, string(body), "not in allow-list")
	})
	t.Run("T-BC-5_timed_answer_is_only_expiring_agent_network_authority", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, time.Hour)
		elapsed := time.Duration(0)
		security.SetApprovalGrantStoreClock(tool.approvalGrants, func() time.Time { return time.Unix(0, 0).Add(elapsed) }, func() time.Duration { return elapsed })
		command := `curl "$X" https://example.com`
		_, refused := tool.enforceShellPermissionMode(ctx, command)
		require.Nil(t, refused)
		p8OnlyCard(t, human, command, "blind_preflight")
		require.True(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
		require.Equal(t, []string{"example.com"}, tool.approvalGrants.NetworkHostsFor("session-1", "agent-1"))
		p8NoFileOrCommandGrant(t, tool, command)
		elapsed = time.Hour - time.Nanosecond
		require.True(t, tool.approvalGrants.HasNetworkGrant("another-chat", "agent-1"))
		elapsed = time.Hour
		require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"), "T-BC-5 kills the no-expiry RecordNetworkGrantWithHosts mutation")
		elapsed += time.Nanosecond
		require.Empty(t, tool.approvalGrants.NetworkHostsFor("session-1", "agent-1"))
	})
	t.Run("T-BC-6_file_only_at_59_minutes_combined_again_at_61", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, time.Hour)
		elapsed := time.Duration(0)
		security.SetApprovalGrantStoreClock(tool.approvalGrants, func() time.Time { return time.Unix(0, 0).Add(elapsed) }, func() time.Duration { return elapsed })
		_, refused := tool.enforceShellPermissionMode(ctx, `ls "$OMNIPUS_ENV_PREFIX"`)
		require.Nil(t, refused)
		human.requests = nil
		elapsed = 59 * time.Minute // §8.2's specified inside-expiry representative.
		human.duration = 0         // file-only card cannot refresh the network allowance.
		_, refused = tool.enforceShellPermissionMode(ctx, `echo "$HOME"`)
		require.Nil(t, refused)
		card := p8OnlyCard(t, human, `echo "$HOME"`, "fs_preflight_blind")
		note, ok := card["note"].(string)
		require.True(t, ok)
		require.Contains(t, strings.ToLower(note), "network is already allowed")
		require.Contains(t, strings.ToLower(note), "until", "§5.1 requires an expiry, not a particular date rendering")
		human.requests = nil
		elapsed = 61 * time.Minute
		_, refused = tool.enforceShellPermissionMode(ctx, `echo "$HOME"`)
		require.Nil(t, refused)
		p8OnlyCard(t, human, `echo "$HOME"`, "blind_preflight")
	})
	t.Run("T-BC-7_same_agent_other_chat_not_other_agent", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, time.Hour)
		_, refused := tool.enforceShellPermissionMode(ctx, `echo "$X"`)
		require.Nil(t, refused)
		for _, row := range []struct{ session, agent, kind string }{
			{"another-chat", "agent-1", "fs_preflight_blind"},
			{"another-chat", "different-agent", "blind_preflight"},
		} {
			human.requests = nil
			human.duration = 0
			next := WithAgentID(WithTranscriptSessionID(ctx, row.session), row.agent)
			_, denied := tool.enforceShellPermissionMode(next, `echo "$X"`)
			require.Nil(t, denied)
			p8OnlyCard(t, human, `echo "$X"`, row.kind)
		}
	})
	p8BlindGrantInventoryCases(t)
	p8BlindRefusalCases(t)
	p8BlindAuditCases(t)
}

func p8BlindGrantInventoryCases(t *testing.T) {
	t.Helper()
	// EndFor enumerates every live bash grant, including a prefix for any
	// binary/argument family. Use it only as the last store operation; expiry
	// and once-token lifecycle cases above must retain their real state.
	instrument := security.NewApprovalGrantStore()
	_, ok := instrument.RecordFor("instrument", "bash", map[string]any{"command": "echo fixture"}, time.Hour)
	require.True(t, ok)
	_, ok = instrument.RecordPrefixGrantFor("instrument", "bash", security.ShellPrefixGrant{Binary: "/p8/other-binary", ArgPrefix: "different-prefix"}, time.Hour)
	require.True(t, ok)
	ended := instrument.EndFor(nil, "bash")
	kinds := make([]string, 0, len(ended))
	for _, grant := range ended {
		kinds = append(kinds, grant.Kind)
	}
	require.ElementsMatch(t, []string{"bash_exact", "shell_family"}, kinds, "instrument must see exact and non-ls prefix grants")
	for _, command := range []string{`ls "$OMNIPUS_ENV_PREFIX"`, `curl "$X" https://example.com`, `echo "$X"`} {
		for _, duration := range []time.Duration{0, time.Hour} {
			t.Run("T-BC-4_5_complete_grant_inventory_"+command+"_"+duration.String(), func(t *testing.T) {
				tool, ctx, human := p8BlindFixture(t, duration)
				_, refused := tool.enforceShellPermissionMode(ctx, command)
				require.Nil(t, refused)
				ended := tool.approvalGrants.EndFor(nil, "bash")
				if duration == 0 {
					require.Empty(t, ended, "once consent must leave no live file, exact, prefix or network grant for any agent")
				} else {
					// §5.1 requires RecordNetworkGrantFor(agent, hosts, duration):
					// its documented contract is named hosts OR any-address
					// authority when hosts is empty, never both.
					subject := "*"
					if strings.Contains(command, "https://example.com") {
						subject = "example.com"
					}
					want := []security.EndedAllowance{{AgentID: "agent-1", Kind: "network", Subject: subject}}
					require.ElementsMatch(t, want, ended, "timed blind consent creates only the chosen agent's network authority")
				}
				p8OnlyCard(t, human, command, "blind_preflight")
			})
		}
	}
}

// Keep each function within the same production/test size budget. Calling
// helpers directly preserves the named TestP8BlindPreflight/T-BC-* test paths.
func p8BlindRefusalCases(t *testing.T) {
	t.Helper()
	for _, reason := range []string{"deny", "cancel", "timeout", "stop", "unattended"} {
		t.Run("T-BC-8_"+reason+"_spawns_and_grants_nothing", func(t *testing.T) {
			tool, ctx, human := p8BlindFixture(t, time.Hour)
			human.approve, human.reason = false, reason
			if reason == "unattended" {
				ctx = WithAutoDenyAsk(ctx, true)
			}
			marker := filepath.Join(tool.workingDir, "must-not-exist")
			command := `printf '%s' "$X" > ` + marker
			result := tool.Execute(ctx, map[string]any{"command": command})
			require.True(t, result.IsError, "a rejected answer must not run the child")
			_, err := os.Stat(marker)
			require.ErrorIs(t, err, os.ErrNotExist)
			require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
			p8NoFileOrCommandGrant(t, tool, command)
			if reason == "unattended" {
				require.Empty(t, human.requests)
			} else {
				p8OnlyCard(t, human, command, "blind_preflight")
			}
		})
	}
	for _, action := range []shellrule.Action{shellrule.ActionDeny, shellrule.ActionAsk} {
		t.Run("T-BC-9a_D3_"+string(action)+"_refuses_before_blind_card", func(t *testing.T) {
			tool, ctx, human := p8BlindFixture(t, time.Hour)
			human.approve = false
			binary, err := shellrule.ResolveBinary("ls", os.Getenv("PATH"))
			require.NoError(t, err)
			tool.commandRules = []shellrule.Rule{{Action: action, Binary: binary}}
			command := `ls "$OMNIPUS_ENV_PREFIX"`
			_, refused := tool.enforceShellPermissionMode(ctx, command)
			require.NotNil(t, refused)
			require.True(t, refused.IsError)
			for _, request := range human.requests {
				require.NotEqual(t, "blind_preflight", request["adr092_kind"])
			}
			if action == shellrule.ActionDeny {
				require.Empty(t, human.requests)
			} else {
				require.Len(t, human.requests, 1)
			}
			require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
			p8NoFileOrCommandGrant(t, tool, command)
		})
	}
	t.Run("T-BC-9a_effective_tool_Deny_excludes_execution_before_card", func(t *testing.T) {
		tool, _, human := p8BlindFixture(t, time.Hour)
		// Tool Deny is the real upstream catalog gate, not a fake shell mode.
		filtered, policies := FilterToolsByPolicy([]Tool{tool}, "custom", &ToolPolicyCfg{GlobalPolicies: map[string]config.ToolPolicy{"bash": config.ToolPolicyDeny}, Policies: map[string]config.ToolPolicy{"bash": config.ToolPolicyAllow}})
		require.Empty(t, filtered, "an effective Deny must make this tool unreachable")
		require.NotContains(t, policies, "bash")
		require.Empty(t, human.requests)
		require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
		p8NoFileOrCommandGrant(t, tool, `ls "$OMNIPUS_ENV_PREFIX"`)
	})
	for _, duration := range []time.Duration{0, time.Hour} {
		t.Run("T-BC-9b_kernel_write_refusal_preserves_only_chosen_network_"+duration.String(), func(t *testing.T) {
			tool, ctx, human := p8BlindFixture(t, duration)
			elapsed := time.Duration(0)
			security.SetApprovalGrantStoreClock(tool.approvalGrants, func() time.Time { return time.Unix(0, 0).Add(elapsed) }, func() time.Duration { return elapsed })
			locked := filepath.Join(tool.workingDir, "read-only")
			require.NoError(t, os.Mkdir(locked, 0500))
			t.Cleanup(func() { require.NoError(t, os.Chmod(locked, 0700)) })
			// The dispatcher approved a real OS-permission refusal instead of an
			// invented internal runner mock. Unix-only file: chmod is meaningful.
			command := `d='` + locked + `'; printf '%s' "$X" > "$d/f"; code=$?; exit "$code"`
			result := tool.Execute(ctx, map[string]any{"command": command})
			require.True(t, result.IsError, result.ForLLM)
			require.NotNil(t, result.ExitCode, "a kernel refusal must reach a started child's result, not an app-level refusal")
			require.NotEqual(t, 0, *result.ExitCode)
			require.Contains(t, strings.ToLower(result.ForLLM), "permission denied")
			_, err := os.Stat(filepath.Join(locked, "f"))
			require.ErrorIs(t, err, os.ErrNotExist)
			card := p8OnlyCard(t, human, command, "blind_preflight")
			require.Empty(t, card["hosts"], "this command names no network address")
			p8NoFileOrCommandGrant(t, tool, command)
			require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "another-agent"))
			require.Equal(t, duration > 0, tool.approvalGrants.HasNetworkGrant("another-chat", "agent-1"))
			if duration > 0 {
				require.Empty(t, tool.approvalGrants.NetworkHostsFor("session-1", "agent-1"), "no-host approval stores an empty host set, not invented addresses")
			}
			elapsed = time.Hour - time.Nanosecond
			require.Equal(t, duration > 0, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
			elapsed = time.Hour
			require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"), "failure cannot renew, widen, or revoke the one-hour consent")
		})
	}
	t.Run("T-BC-9c_protected_app_refusal_precedes_any_timed_card", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, time.Hour)
		protected := filepath.Join(os.Getenv("OMNIPUS_HOME"), "credentials.json")
		require.NoError(t, os.WriteFile(protected, []byte("unchanged"), 0600))
		command := `printf '%s' "$X" > ` + protected
		result := tool.Execute(ctx, map[string]any{"command": command})
		require.True(t, result.IsError)
		require.Contains(t, strings.ToLower(result.ForLLM), "protected")
		contents, err := os.ReadFile(protected)
		require.NoError(t, err)
		require.Equal(t, "unchanged", string(contents))
		require.Empty(t, human.requests, "§5.2: the blind card must follow the protected-file app gate, not precede it")
		require.False(t, tool.approvalGrants.HasNetworkGrant("session-1", "agent-1"))
		p8NoFileOrCommandGrant(t, tool, command)
	})
}

func p8BlindAuditCases(t *testing.T) {
	t.Helper()
	t.Run("T-BC-10_only_involved_checks_are_audited_with_call_and_duration", func(t *testing.T) {
		tool, ctx, _ := p8BlindFixture(t, time.Hour)
		dir := t.TempDir()
		logger, err := audit.NewLogger(audit.LoggerConfig{Dir: dir, RetentionDays: 1})
		require.NoError(t, err)
		tool.SetAuditLogger(logger)
		_, refused := tool.enforceShellPermissionMode(ctx, `echo "$X"`)
		require.Nil(t, refused)
		rows := readAuditRows(t, logger, dir)
		for _, event := range []string{audit.EventShellPreflightEscalation, audit.EventShellApprovalDecision} {
			found := rowsForEventType(rows, event)
			require.Len(t, found, 2)
			kinds := []string{found[0].detail("kind"), found[1].detail("kind")}
			// §5.2 preserves the escalation taxonomy. Dispatch clarification:
			// filesystem/network stay audit kinds, not card/decision kinds.
			wantKinds := []string{"fs_preflight_blind", "network_preflight"}
			if event == audit.EventShellPreflightEscalation {
				wantKinds = []string{"filesystem", "network"}
			}
			require.ElementsMatch(t, wantKinds, kinds)
			for _, row := range found {
				require.Equal(t, "p8-call", row.detail("tool_call_id"))
				require.Equal(t, "1h0m0s", row.detail("duration"))
			}
		}
		// After the allowance, re-drive to a separate audit file: no network event.
		nextDir := t.TempDir()
		nextLog, err := audit.NewLogger(audit.LoggerConfig{Dir: nextDir, RetentionDays: 1})
		require.NoError(t, err)
		tool.SetAuditLogger(nextLog)
		_, refused = tool.enforceShellPermissionMode(ctx, `echo "$HOME"`)
		require.Nil(t, refused)
		for _, row := range readAuditRows(t, nextLog, nextDir) {
			require.NotEqual(t, "network_preflight", row.detail("kind"))
			require.NotEqual(t, "network", row.detail("kind"))
		}
	})
	t.Run("T-BC-11_no_kernel_blind_control", TestEnforceShellPermissionMode_NoKernelSandbox_BlindCommandEscalates)
	t.Run("T-BC-11_no_kernel_non_readonly_control", TestEnforceShellPermissionMode_NoSandbox_NonReadOnlyCommandsAskExactlyOnce)
}
