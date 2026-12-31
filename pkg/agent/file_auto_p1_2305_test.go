//go:build goolm && stdjson

package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const p12305FileBytes = "2305 fixture write\n"

// #2305 row 3. Installed/existing folder authority is not simulated;
// only the model and a person's approval answer are scripted.
func p12305FileTurn(t *testing.T, root, target string, auto, approve bool, allowedPath string) (string, []PolicyApprovalReq, int) {
	t.Helper()
	withGodModeAvailable(t, false)
	provider := testutil.NewScenario()
	al := newAutoTestLoop(t, provider, auto, func(cfg *config.Config) {
		cfg.Agents.Defaults.RestrictToWorkspace = true
		cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
		cfg.Sandbox.ToolPolicies["write_file"] = "ask"
		if allowedPath != "" {
			cfg.Tools.AllowWritePaths = []string{"^" + regexp.QuoteMeta(allowedPath) + "$"}
		}
		offerToolLevels(cfg, "write_file")
	})
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	const wsID = testHarnessWorkspaceMembershipID
	home := config.OmnipusHomeDir()
	work, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)
	if target == "" {
		target = filepath.Join(work, "proof.txt")
	}
	if root != "" {
		mount, _, mountErr := workspace.CreateMount(home, wsID, "approved-fixture", root)
		require.NoError(t, mountErr)
		require.Contains(t, workspace.AllowedMountRoots(home, wsID), mount.HostPath)
	}
	args, err := json.Marshal(map[string]any{"path": target, "content": p12305FileBytes, "overwrite": true})
	require.NoError(t, err)
	provider.WithToolCall("write_file", string(args)).WithText("file turn settled")
	approver := &autoRecordingApprover{approve: approve}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)
	answer, err := al.runAgentLoop(context.Background(), inst, processOptions{
		SessionKey: "p1-file", Channel: "webchat", ChatID: "operator", WorkspaceID: wsID,
		UserInitiated: true, UserMessage: "Write the specified fixture file.",
	})
	require.NoError(t, err)
	require.Equal(t, "file turn settled", answer)
	result := toolResultText(t, provider, "write_file-0")
	if target == filepath.Join(work, "proof.txt") {
		data, err := os.ReadFile(target)
		require.NoError(t, err, "%s", result)
		assert.Equal(t, p12305FileBytes, string(data))
	}
	return result, approver.requests(), len(auditRowsFor(readAudit(), audit.EventToolAutoApproved, "write_file"))
}

func TestP12305AutoApproveFileToolsFolderAccessDecides(t *testing.T) {
	for _, row := range []struct{ name, rel string }{
		{"inside_keep_green", ""},
		{"connected_keep_green", "proof.txt"},
		{"connected_project_skill", filepath.Join(".omnipus", "skills", "notes", "proof.txt")},
		{"operator_path", "proof.txt"},
	} {
		t.Run(row.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			var path, mount, allowed string
			if row.rel != "" {
				path = filepath.Join(root, row.rel)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				if row.name == "operator_path" {
					allowed = path
				} else {
					mount = root
				}
			}
			result, calls, auditCount := p12305FileTurn(t, mount, path, true, false, allowed)
			assert.Empty(t, calls, "allowed folder writes under Auto must not ask, result=%s", result)
			assert.Equal(t, 1, auditCount, "FR-027: exactly one Auto audit entry for the write")
			if path != "" {
				data, err := os.ReadFile(path)
				require.NoError(t, err, "%s", result)
				assert.Equal(t, p12305FileBytes, string(data))
			}
		})
	}
}

// S-32/S-43: approval does not grant filesystem access. The exact
// operator path's sibling still fails in the real resolver, without a card.
func TestP12305OutsideFileRefusalIsTheSameWithoutACard(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	target := filepath.Join(root, "neighbor.txt")
	allowed := filepath.Join(root, "permitted.txt")
	for _, auto := range []bool{false, true} {
		result, calls, _ := p12305FileTurn(t, "", target, auto, !auto, allowed)
		if auto {
			assert.Empty(t, calls, "S-32/S-43: no card before the resolver's known refusal")
		} else {
			require.Len(t, calls, 1, "instrument: person gave approval to the exact outside path")
			assert.Equal(t, target, calls[0].Args["path"])
		}
		_, err := os.Stat(target)
		assert.ErrorIs(t, err, os.ErrNotExist, "outside write must create nothing")
		refusal := l1WU2DecodeFilesystemRefusal(t, "write_file", result)
		assert.Equal(t, "permission_denied", refusal.Error)
		assert.Equal(t, "write_file", refusal.Tool)
		assert.True(t, refusal.Permanent, "same non-grantable filesystem refusal in both modes")
		assert.Contains(t, refusal.Reason, tools.ErrOutsideScope.Error(), "approval or denial by a person is not a filesystem verdict")
		assert.Contains(t, refusal.Reason, target, "the error names the real refused path")
		if auto {
			assert.Contains(t, refusal.Message+" "+refusal.Reason, "connect", "point 7: give the user a way to connect the folder")
			assert.Contains(t, refusal.Message+" "+refusal.Reason, "folder")
		}
	}
}

// S-32/S-43: neither Auto nor a person's yes
// grants write access to an existing file excluded by the fixture's policy.
func TestP12305ExistingOutsideFileMutationsAreRefused(t *testing.T) {
	const original = "original fixture line\n"
	const changed = "different fixture line\n"
	for _, row := range []struct {
		tool string
		args map[string]any
	}{
		{"write_file", map[string]any{"content": changed, "overwrite": true}},
		{"edit_file", map[string]any{"old_text": original, "new_text": changed}},
		{"append_file", map[string]any{"content": changed}},
	} {
		for _, mode := range []struct {
			name string
			auto bool
		}{{"auto", true}, {"explicit_yes", false}} {
			t.Run(row.tool+"/"+mode.name, func(t *testing.T) {
				root, err := filepath.EvalSymlinks(t.TempDir())
				require.NoError(t, err)
				target := filepath.Join(root, "neighbor.txt")
				allowed := filepath.Join(root, "permitted.txt")
				require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
				before, err := os.ReadFile(target)
				require.NoError(t, err)
				require.Equal(t, []byte(original), before, "instrument: the target has the specified initial bytes")

				args := map[string]any{"path": target}
				for key, value := range row.args {
					args[key] = value
				}
				encoded, err := json.Marshal(args)
				require.NoError(t, err)
				provider := testutil.NewScenario().WithToolCall(row.tool, string(encoded)).WithText("file turn settled")
				withGodModeAvailable(t, false)
				al := newAutoTestLoop(t, provider, mode.auto, func(cfg *config.Config) {
					cfg.Agents.Defaults.RestrictToWorkspace = true
					cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
					cfg.Sandbox.ToolPolicies[row.tool] = "ask"
					cfg.Tools.AllowWritePaths = []string{"^" + regexp.QuoteMeta(allowed) + "$"}
					offerToolLevels(cfg, row.tool)
				})
				inst, ok := al.GetRegistry().GetAgent("mia")
				require.True(t, ok)
				approver := &autoRecordingApprover{approve: !mode.auto}
				al.SetToolApprover(approver)
				answer, err := al.runAgentLoop(context.Background(), inst, processOptions{
					SessionKey: "p1-existing-outside-file", Channel: "webchat", ChatID: "operator", WorkspaceID: testHarnessWorkspaceMembershipID,
					UserInitiated: true, UserMessage: "Apply the specified change to the fixture file.",
				})
				require.NoError(t, err)
				require.Equal(t, "file turn settled", answer, "instrument: the model received the tool result")

				after, err := os.ReadFile(target)
				require.NoError(t, err, "the refused change must leave the existing fixture in place")
				assert.Equal(t, before, after, "the refused change must not alter any byte")
				callID := row.tool + "-0"
				calls := approver.requests()
				if mode.auto {
					assert.Empty(t, calls, "Auto must not ask about a path outside the allowed scope")
				} else {
					require.Len(t, calls, 1, "instrument: the scripted yes must answer one approval request")
					assert.Equal(t, callID, calls[0].ToolCallID, "approval is for this call")
					assert.Equal(t, row.tool, calls[0].ToolName, "approval is for this tool")
					assert.Equal(t, target, calls[0].Args["path"], "approval is for this target")
				}
				refusal := l1WU2DecodeFilesystemRefusal(t, row.tool, toolResultText(t, provider, callID))
				assert.Equal(t, "permission_denied", refusal.Error, "this is a structured filesystem refusal")
				assert.Equal(t, row.tool, refusal.Tool, "the refusal names the tool that was called")
				assert.Contains(t, refusal.Reason, tools.ErrOutsideScope.Error(), "the filesystem scope, not the approval answer, refused the change")
			})
		}
	}
}

// S-08, keep-green; the safe probe is refused before it runs even in God Mode.
func TestP12305GodModeDoesNotLiftAgentBashDeny(t *testing.T) {
	withGodModeAvailable(t, true)
	provider := testutil.NewScenario().WithToolCall("bash", `{"command":"echo p1-safe-probe"}`).WithText("fixture turn settled")
	al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
		cfg.Sandbox.GodMode = true
		cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
		cfg.Sandbox.ToolPolicies["bash"] = "allow"
		cfg.Agents.List[0].Tools = &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"bash": config.ToolPolicyDeny}}}
		offerToolLevels(cfg, "bash")
	})
	approver := &autoRecordingApprover{}
	al.SetToolApprover(approver)
	p12305Turn(t, al, "p1-god-deny")
	assert.Empty(t, approver.requests())
	result := toolResultText(t, provider, "bash-0")
	assert.Contains(t, result, `"error":"permission_denied"`)
	assert.NotContains(t, result, "p1-safe-probe", "the shell command was not run")
}
