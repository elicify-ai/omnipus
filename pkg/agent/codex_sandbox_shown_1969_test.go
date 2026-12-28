//go:build !windows

// codex_sandbox_shown_1969_test.go — #1969: what a person is SHOWN when no
// Codex command could run because Codex's own sandbox cannot start.
//
// Spec: docs/internal/specs/codex-under-omnipus-sandbox-spec.md §3
// ("Finished" although nothing could run), "Text for the person".

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Spec §3, "Text for the person".
const specNoCommandRanSentence1969 = "Codex couldn't run any command, because its own sandbox can't start on this computer."

// The part of the external_cli_failed sentence that says the cause is unknown.
const unidentifiedErrorPhrase1969 = "stopped with an error I couldn't identify"

// recordedCodexDriver1969 is the real Codex driver, pointed at a script that
// plays a recorded `codex exec --json` run.
type recordedCodexDriver1969 struct {
	*runner.CodexDriver
	binary string
}

func (d recordedCodexDriver1969) Run(ctx context.Context, opts runner.RunOptions) (<-chan runner.RunEvent, error) {
	opts.CLIPath = d.binary
	return d.CodexDriver.Run(ctx, opts)
}

type shownCodexFailure1969 struct {
	liveFrames      []string // messages of the error frames the chat is sent
	assistantLines  []string // saved assistant lines of the failed run
	savedErrorTexts []string // saved error entries, as replayed into the chat
}

// runRecordedCodexFailure1969 drives one external Codex run from the real
// driver through dispatch and error handling.
func runRecordedCodexFailure1969(t *testing.T, script string) shownCodexFailure1969 {
	t.Helper()
	t.Setenv(config.EnvHome, t.TempDir())
	require.Equal(t, "workspace-write", runner.CodexSandboxMode(),
		"SETUP: spec §3 applies the rule only while Codex keeps its own sandbox")

	binary := filepath.Join(t.TempDir(), "codex")
	require.NoError(t, os.WriteFile(binary, []byte(
		"#!/bin/sh\nif [ \"$1\" = --version ]; then printf '%s\\n' 'codex-cli 0.1.0'; exit 0; fi\n"+script,
	), 0o700))
	prev := newExternalDriver
	newExternalDriver = func(_ string, consent runner.ConsentHandler) (runner.ExternalAgentRunner, error) {
		return recordedCodexDriver1969{CodexDriver: runner.NewCodexDriver(consent), binary: binary}, nil
	}
	t.Cleanup(func() { newExternalDriver = prev })

	al, ts := newExternalTestLoop(t, "codex", "")
	ts.agent.MaxIterations = extTestEffectiveLimit
	ts.opts.ChatID, ts.chatID = "chat-codex-1969", "chat-codex-1969"
	store, err := session.NewUnifiedStore(filepath.Join(t.TempDir(), "sessions"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })
	meta, err := store.NewSession(session.SessionTypeChat, "test", ts.agentID)
	require.NoError(t, err)
	ts.transcriptStore, ts.transcriptSessionID = store, meta.ID

	sub := al.SubscribeEvents(64)
	defer al.UnsubscribeEvents(sub.ID)

	res, runErr := runExternalCLISubTurn(context.Background(), al, ts, "task")
	require.Error(t, runErr, "SETUP: the recorded run must fail")
	require.NotNil(t, res)

	var shown shownCodexFailure1969
drain:
	for {
		select {
		case ev := <-sub.C:
			if p, ok := ev.Payload.(ErrorPayload); ok && ev.Kind == EventKindError && p.Stage == "external_cli" {
				shown.liveFrames = append(shown.liveFrames, p.Message)
			}
		default:
			break drain
		}
	}
	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	for _, e := range entries {
		switch {
		case e.Status == "error":
			shown.savedErrorTexts = append(shown.savedErrorTexts, e.Content)
		case e.Role == "assistant" && strings.Contains(e.Content, "[external-cli error]"):
			shown.assistantLines = append(shown.assistantLines, e.Content)
		}
	}
	return shown
}

// Spec §3: every command ended with the start error of Codex's own sandbox, so
// the person is told that, live and in the saved transcript.
func TestCodexSandboxStartFailureSentenceReachesChatAndTranscript1969(t *testing.T) {
	var recording strings.Builder
	recording.WriteString(`{"type":"thread.started","thread_id":"thread-fixture"}` + "\n" + `{"type":"turn.started"}` + "\n")
	for i, output := range []string{"bwrap: creating the sandbox failed", "bwrap: cannot create namespace"} {
		fmt.Fprintf(&recording, `{"type":"item.started","item":{"id":"item_%d","type":"command_execution","command":"ls","aggregated_output":"","exit_code":null,"status":"in_progress"}}`+"\n", i)
		fmt.Fprintf(&recording, `{"type":"item.completed","item":{"id":"item_%d","type":"command_execution","command":"ls","aggregated_output":%q,"exit_code":1,"status":"failed"}}`+"\n", i, output)
	}
	recording.WriteString(`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}` + "\n")
	recordingFile := filepath.Join(t.TempDir(), "recording.jsonl")
	require.NoError(t, os.WriteFile(recordingFile, []byte(recording.String()), 0o600))

	shown := runRecordedCodexFailure1969(t, "cat '"+recordingFile+"'\n")

	assert.Equal(t, []string{specNoCommandRanSentence1969}, shown.liveFrames, "text the chat is shown")
	// "[external-cli error] " is the existing marker of the saved assistant line.
	assert.Equal(t, []string{"[external-cli error] " + specNoCommandRanSentence1969}, shown.assistantLines,
		"saved assistant line")
	assert.Equal(t, []string{specNoCommandRanSentence1969}, shown.savedErrorTexts, "saved error entry")
	for _, text := range append(append(append([]string{}, shown.liveFrames...), shown.assistantLines...), shown.savedErrorTexts...) {
		assert.NotContains(t, text, unidentifiedErrorPhrase1969,
			"this cause is known: the unidentified-error text must not be shown")
	}
}

// Counter row: an unrelated Codex failure keeps the general external_cli_failed
// sentence (catalogue contract, {cli} filled with the CLI's display name).
func TestCodexUnrelatedFailureKeepsGeneralText1969(t *testing.T) {
	general := strings.ReplaceAll(generated.LLMErrorUserMessages["external_cli_failed"], "{cli}", "Codex")
	require.Contains(t, general, unidentifiedErrorPhrase1969, "SETUP: the general sentence")

	shown := runRecordedCodexFailure1969(t, "echo 'worker process aborted without a diagnostic' >&2\nexit 1\n")

	assert.Equal(t, []string{general}, shown.liveFrames, "text the chat is shown")
	assert.Equal(t, []string{"[external-cli error] " + general}, shown.assistantLines, "saved assistant line")
	assert.Equal(t, []string{general}, shown.savedErrorTexts, "saved error entry")
}

// Counter row: a Codex error that only mentions a sandbox, here a config error
// with a normal exit, is not the cause of spec §3 and keeps the general
// external_cli_failed sentence.
func TestCodexOtherErrorMentioningSandboxKeepsGeneralText1969(t *testing.T) {
	general := strings.ReplaceAll(generated.LLMErrorUserMessages["external_cli_failed"], "{cli}", "Codex")
	require.Contains(t, general, unidentifiedErrorPhrase1969, "SETUP: the general sentence")

	recordingFile := filepath.Join(t.TempDir(), "recording.jsonl")
	require.NoError(t, os.WriteFile(recordingFile, []byte(
		`{"type":"thread.started","thread_id":"thread-fixture"}`+"\n"+
			`{"type":"turn.started"}`+"\n"+
			`{"type":"turn.failed","error":{"message":"config error: the sandbox setting of this profile is not valid"}}`+"\n",
	), 0o600))

	shown := runRecordedCodexFailure1969(t, "cat '"+recordingFile+"'\nexit 0\n")

	assert.Equal(t, []string{general}, shown.liveFrames, "text the chat is shown")
	assert.Equal(t, []string{"[external-cli error] " + general}, shown.assistantLines, "saved assistant line")
	assert.Equal(t, []string{general}, shown.savedErrorTexts, "saved error entry")
}
