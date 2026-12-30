package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b6CleanupStagesNamed recognizes complete stage identities throughout the message, retaining duplicates.
// Traces to: /workspace/logs/1094/spec-b6-workspace.md lines 166, 235; independent CHECK F2.
// [INFERRED] Fixed human-name correspondence approved in worker22-r108-old-new.md, not a production wire vocabulary.
// Longer phrases precede single-token names; no generic session, chat, mailbox, mail or directory alias is accepted.
func b6CleanupStagesNamed(message string) []string {
	tokens := strings.FieldsFunc(strings.ToLower(message), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	plurals := map[string]string{
		"records": "record", "tasks": "task", "bindings": "binding", "sessions": "session",
		"transcripts": "transcript", "statistics": "statistic", "uploads": "upload", "jobs": "job",
		"configurations": "configuration", "credentials": "credential", "profiles": "profile",
		"stores": "store", "folders": "folder", "directories": "directory",
	}
	for i, token := range tokens {
		if singular, ok := plurals[token]; ok {
			tokens[i] = singular
		}
	}
	vocabulary := []struct {
		stage   string
		phrases []string
	}{
		{"private_mail_state", []string{"private mail state", "private mail cache"}},
		{"mail_watcher_state", []string{"mail watcher state"}},
		{"channel_bindings", []string{"channel binding"}},
		{"main_session_0", []string{"main session"}},
		{"session_transcript", []string{"session transcript"}},
		{"session_statistics", []string{"session statistic"}},
		{"uploads_0", []string{"session upload"}},
		{"heartbeat_jobs", []string{"heartbeat job", "cron job"}},
		{"mailbox_config", []string{"mailbox configuration"}},
		{"manifest_credential", []string{"manifest credential", "mailbox credential"}},
		{"browser_profile", []string{"browser profile"}},
		{"mount_store", []string{"mount store"}},
		{"delegation_store", []string{"delegation store"}},
		{"folder", []string{"workspace folder", "workspace directory"}},
		{"record", []string{"record"}},
		{"tasks", []string{"task"}},
		{"media", []string{"media"}},
	}
	var named []string
	for i := 0; i < len(tokens); {
		matched := false
		for _, name := range vocabulary {
			for _, phrase := range name.phrases {
				width := len(strings.Fields(phrase))
				if i+width > len(tokens) || strings.Join(tokens[i:i+width], " ") != phrase {
					continue
				}
				named = append(named, name.stage)
				i += width
				matched = true
				break
			}
			if matched {
				break
			}
		}
		if !matched {
			i++
		}
	}
	return named
}

// Traces to: /workspace/logs/1094/spec-b6-workspace.md lines 166 (RQ2), 235 (B6W-19), 534 (B6T-12).
// Given one artifact survives the cascade, returning success without read-back verification is forbidden.
// The existing final-directory seam recreates one exact-ID leftover AFTER stages run,
// before DeleteWorkspace must verify them. It does not implement any cleanup for production.
// The PM-approved R108 OLD/NEW proposal uses distinct stage identities, not generic session/mail words.
// [INFERRED] Human-name correspondence is fixed in b6CleanupStagesNamed; RQ2/B6W-19 do not define literal spellings.
func TestB6DeleteWorkspaceLeftovers(t *testing.T) {
	tests := []struct{ stage string }{
		{"record"},
		{"tasks"},
		{"channel_bindings"},
		{"main_session_0"},
		{"session_transcript"},
		{"session_statistics"},
		{"uploads_0"},
		{"heartbeat_jobs"},
		{"mailbox_config"},
		{"manifest_credential"},
		{"private_mail_state"},
		{"mail_watcher_state"},
		{"browser_profile"},
		{"mount_store"},
		{"delegation_store"},
		{"media"},
		{"folder"},
	}
	for _, tc := range tests {
		t.Run(tc.stage, func(t *testing.T) {
			f := newB6DeleteFixture(t, 1)
			b6SettleSeedChats(t, f)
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
			// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
			_, err := f.api.newPackageHost("alice", nil).Workspaces().DeleteWorkspace(context.Background(), f.id, "", f.manifest, nil)
			if tc.stage == "manifest_credential" {
				// B6W-19, spec-b6-workspace.md line 235: remove only the fixture's vault-lock fault before exact-key read-back.
				require.NoError(t, f.api.credStore.UnlockWithKey(f.key))
			}
			// RQ2, spec-b6-workspace.md line 166: verify failures wrap the specific cleanup-incomplete sentinel.
			assert.ErrorIs(t, err, omnpkg.ErrWorkspaceCleanupIncomplete)
			// B6W-19, spec-b6-workspace.md line 235: the test must reach the real cascade, not accept a generic stub error.
			assert.True(t, injected, "real final stage never ran")
			if err != nil {
				named := b6CleanupStagesNamed(err.Error())
				// /workspace/logs/1094/spec-b6-workspace.md lines 166, 235; CHECK F2:
				// name the injected leftover, not a generic word shared by several stages.
				assert.Contains(t, named, tc.stage, "error %q must name stage %s", err, tc.stage)
				for _, other := range tests {
					if other.stage == tc.stage {
						continue
					}
					// /workspace/logs/1094/spec-b6-workspace.md lines 166, 235; approved R108 proposal:
					// only this fault was injected; do not falsely name any other stage as incomplete.
					assert.NotContains(t, named, other.stage, "error %q falsely names stage %s", err, other.stage)
				}
				// /workspace/logs/1094/spec-b6-workspace.md lines 166, 235; CHECK F2:
				// reject an always-list-every-stage answer and duplicate or extra recognized stage names.
				assert.ElementsMatch(t, []string{tc.stage}, named)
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
