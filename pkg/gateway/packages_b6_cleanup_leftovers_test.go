package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Traces to: /workspace/logs/1094/spec-b6-workspace.md lines 166 (RQ2), 235 (B6W-19), 534 (B6T-12).
// Given one artifact survives the cascade, returning success without read-back verification is forbidden.
// The existing final-directory seam recreates one exact-ID leftover AFTER stages run,
// before DeleteWorkspace must verify them. It does not implement any cleanup for production.
// CLARIFY: B6W-19 specifies human stage names, not an error-detail vocabulary;
// singular semantic roots below accept normal pluralization, not unrelated generic errors.
func TestB6DeleteWorkspaceLeftovers(t *testing.T) {
	tests := []struct {
		stage string
		words []string
	}{
		{"record", []string{"record"}},
		{"tasks", []string{"task"}},
		{"channel_bindings", []string{"binding", "channel"}},
		{"main_session_0", []string{"session", "chat", "main"}},
		{"session_transcript", []string{"transcript", "session", "chat"}},
		{"session_statistics", []string{"statistic", "stats", "session", "chat"}},
		{"uploads_0", []string{"upload", "session", "chat"}},
		{"heartbeat_jobs", []string{"heartbeat", "cron"}},
		{"mailbox_config", []string{"mailbox"}},
		{"manifest_credential", []string{"credential"}},
		{"private_mail_state", []string{"mail", "cache"}},
		{"mail_watcher_state", []string{"mail", "watch"}},
		{"browser_profile", []string{"browser", "profile"}},
		{"mount_store", []string{"mount"}},
		{"delegation_store", []string{"delegation"}},
		{"media", []string{"media"}},
		{"folder", []string{"folder", "directory"}},
	}
	for _, tc := range tests {
		t.Run(tc.stage, func(t *testing.T) {
			f := newB6DeleteFixture(t, 1)
			before := b6ControlSnapshot(t, f)
			original := b6TargetSnapshot(t, f)
			oldRemove := removeAllFn
			var leftoverPath string
			injected := false
			removeAllFn = func(path string) error {
				if err := oldRemove(path); err != nil {
					return err
				}
				if path != f.files["folder"] || injected {
					return nil
				}
				injected = true
				switch tc.stage {
				case "channel_bindings", "mailbox_config":
					cfg := f.api.agentLoop.GetConfig()
					if tc.stage == "channel_bindings" {
						cfg.Channels["telegram."+f.id] = config.ChannelInstanceConfig{Type: "telegram", WorkspaceID: f.id, Identity: &config.ChannelIdentity{Kind: "agent", ID: "mia"}}
					} else {
						if cfg.Mailboxes["mia"] == nil {
							cfg.Mailboxes["mia"] = map[string]config.MailboxConfig{}
						}
						cfg.Mailboxes["mia"][f.id] = config.MailboxConfig{WorkspaceID: f.id}
					}
					raw, err := json.Marshal(cfg)
					if err != nil {
						return err
					}
					leftoverPath = f.api.configPath()
					b6Write(t, leftoverPath, raw)
				case "manifest_credential":
					if err := f.api.credStore.Set(f.credential, "credential-survived"); err != nil {
						return err
					}
					// B6W-19, spec-b6-workspace.md line 235: exact-key retries cannot clear a locked vault;
					// an unremovable credential must be named, not repaired and reported as incomplete anyway.
					f.api.credStore.Close()
				case "heartbeat_jobs":
					job, err := f.api.cronService.Load().AddJobFull(cron.JobSpec{Name: heartbeatJobName(f.id, "mia"), AgentID: "mia", Schedule: cron.CronSchedule{Kind: "cron", Expr: "0 * * * *"}})
					if err != nil {
						return err
					}
					f.jobID = job.ID
				case "record", "tasks", "mount_store", "delegation_store":
					leftoverPath = f.files[tc.stage]
					b6Write(t, leftoverPath, []byte(original[leftoverPath]))
				case "session_transcript", "session_statistics":
					name := "stats.json"
					if tc.stage == "session_transcript" {
						name = "transcript.jsonl"
					}
					leftoverPath = filepath.Join(f.files["main_session_0"], name)
					b6Write(t, leftoverPath, []byte(original[leftoverPath]))
				case "main_session_0":
					_, err := f.api.agentLoop.GetSessionStore().GetOrCreateMainSession(f.id, "mia")
					leftoverPath = f.files["main_session_0"]
					return err
				case "folder", "media", "browser_profile", "uploads_0":
					leftoverPath = f.files[tc.stage]
					b6Write(t, filepath.Join(leftoverPath, "surviving-bytes"), []byte("must-not-be-reported-clean"))
				default:
					leftoverPath = f.files[tc.stage]
					b6Write(t, leftoverPath, []byte("surviving-bytes"))
				}
				return nil
			}
			t.Cleanup(func() { removeAllFn = oldRemove })
			_, err := (&packageWorkspaceAccess{a: f.api, actor: "alice"}).DeleteWorkspace(context.Background(), f.id, "", f.manifest, nil)
			if tc.stage == "manifest_credential" {
				// B6W-19, spec-b6-workspace.md line 235: remove only the fixture's vault-lock fault before exact-key read-back.
				require.NoError(t, f.api.credStore.UnlockWithKey(f.key))
			}
			// RQ2, spec-b6-workspace.md line 166: verify failures wrap the specific cleanup-incomplete sentinel.
			assert.ErrorIs(t, err, omnpkg.ErrWorkspaceCleanupIncomplete)
			// B6W-19, spec-b6-workspace.md line 235: the test must reach the real cascade, not accept a generic stub error.
			assert.True(t, injected, "real final stage never ran")
			if err != nil {
				nameFound := false
				for _, word := range tc.words {
					nameFound = nameFound || strings.Contains(strings.ToLower(err.Error()), word)
				}
				// B6W-19, spec-b6-workspace.md line 235: incomplete cleanup names the surviving stage, not just 'failed'.
				assert.True(t, nameFound, "error %q must name stage %s", err, tc.stage)
			}
			if injected {
				switch tc.stage {
				case "manifest_credential":
					got, readErr := f.api.credStore.Get(f.credential)
					// B6W-19, spec-b6-workspace.md line 235: the exact credential really survived, rather than a simulated error only.
					require.NoError(t, readErr)
					// B6W-19, spec-b6-workspace.md line 235: verify the specific surviving content.
					assert.Equal(t, "credential-survived", got)
				case "heartbeat_jobs":
					job, ok := f.api.cronService.Load().GetJob(f.jobID)
					// P5, spec-b6-workspace.md line 126: the leftover is addressable by the injected job ID.
					assert.True(t, ok)
					// B6W-19, spec-b6-workspace.md line 235: the leftover belongs to the target, not its control.
					assert.Equal(t, heartbeatJobName(f.id, "mia"), job.Name)
				default:
					_, statErr := os.Lstat(leftoverPath)
					// B6W-19, spec-b6-workspace.md line 235: an actual exact-ID artifact remains after the incomplete answer.
					assert.NoError(t, statErr, "surviving %s", tc.stage)
				}
			}
			b6AssertControl(t, f, before)
		})
	}
}
