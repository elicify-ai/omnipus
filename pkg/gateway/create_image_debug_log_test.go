//go:build s1seams

package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func captureImageGatewayDebugLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "image-gateway-debug.jsonl")
	prior := logger.GetLevel()
	priorSkip := zerolog.CallerSkipFrameCount
	zerolog.CallerSkipFrameCount = priorSkip + 1
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() {
		logger.SetLevel(prior)
		zerolog.CallerSkipFrameCount = priorSkip
	})
	require.NoError(t, logger.EnableFileLogging(path))
	t.Cleanup(logger.DisableFileLogging)
	return func() string {
		t.Helper()
		captured, err := readWholeLogLines(func() ([]byte, error) { return os.ReadFile(path) },
			imageGatewayLogLineLimit, imageGatewayLogLinePause)
		require.NoError(t, err)
		return captured
	}
}

const (
	imageGatewayLogLineLimit = 5 * time.Second
	imageGatewayLogLinePause = 10 * time.Millisecond
)

// The app can still be logging while a test reads the file, and a read that
// overlaps a write can see only the start of a line. The logger ends every line
// with a newline, so read again until the text ends with one. An empty file is
// returned at once. Nothing is cut off or dropped.
func readWholeLogLines(read func() ([]byte, error), limit, pause time.Duration) (string, error) {
	deadline := time.Now().Add(limit)
	for {
		b, err := read()
		if err != nil {
			return "", err
		}
		if len(b) == 0 || b[len(b)-1] == '\n' {
			return string(b), nil
		}
		if !time.Now().Before(deadline) {
			tail := b[bytes.LastIndexByte(b, '\n')+1:]
			return "", fmt.Errorf("the last log line was still unfinished after %s: %q", limit, tail)
		}
		time.Sleep(pause)
	}
}

func imageGatewayLogFields(t *testing.T, captured, message, key, value string) []map[string]any {
	t.Helper()
	entries, err := parseImageGatewayLog(captured)
	require.True(t, err == nil, "the log sink must contain JSON lines")
	var matches []map[string]any
	for _, entry := range entries {
		if entry["message"] == message && entry[key] == value {
			matches = append(matches, entry)
		}
	}
	return matches
}

func parseImageGatewayLog(captured string) ([]map[string]any, error) {
	var entries []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(captured), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// These two lines belong to every chat message, not to the picture call.
func pictureCallLog(t *testing.T, captured string) string {
	t.Helper()
	var kept strings.Builder
	for line := range strings.SplitSeq(strings.TrimSpace(captured), "\n") {
		var entry struct {
			Caller  string `json:"caller"`
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &entry), "the log sink must contain JSON lines")
		caller := filepath.ToSlash(entry.Caller)
		if i := strings.LastIndexByte(caller, ':'); i >= 0 {
			if n, err := strconv.Atoi(caller[i+1:]); err == nil && n > 0 {
				caller = caller[:i]
			}
		}
		from := func(file string) bool { return caller == file || strings.HasSuffix(caller, "/"+file) }
		if (from("pkg/agent/loop_process_message.go") && strings.HasPrefix(entry.Message, "Processing message from ")) ||
			(from("pkg/agent/loop_run_turn.go") && entry.Message == "Full LLM request") {
			continue
		}
		kept.WriteString(line)
		kept.WriteByte('\n')
	}
	return kept.String()
}

const (
	imageLogEchoedKey    = "sk-proj-image-log-fixture-only"
	imageLogEchoedSignIn = "fixture-sign-in-token-for-picture-log"
)

func assertImageLogHasNoCredentials(t *testing.T, captured string) {
	t.Helper()
	for _, tc := range []struct{ name, value string }{
		{"provider key", imageSocketFixtureAPIKey},
		{"echoed key", imageLogEchoedKey},
		{"echoed sign-in token", imageLogEchoedSignIn},
	} {
		assert.False(t, strings.Contains(captured, tc.value), "whole gateway log contains the %s", tc.name)
	}
}

// FR-18 / S-45: picture-call diagnostics include tool dispatch and execution,
// not just the provider's end receipt.
func TestA2CreateImageDescriptionNeverAppearsInGatewayDebugLog(t *testing.T) {
	const description = `A "dappled narwhal" beside misty lanterns.`
	const diagnostic = "fixture rendering diagnostic café: "
	const debugWitness = "image gateway debug sink control"
	t.Run("description filter keeps lookalikes", func(t *testing.T) {
		mkLine := func(source, message, value string) string {
			t.Helper()
			line, err := json.Marshal(map[string]string{"caller": source + ":17", "message": message, "text": value})
			require.NoError(t, err)
			return string(line) + "\n"
		}
		const inbound = "Processing message from webchat:fixture: "
		const request = "Full LLM request"
		const inboundSource = "pkg/agent/loop_process_message.go"
		const requestSource = "pkg/agent/loop_run_turn.go"
		const otherSource = "pkg/agent/loop_run_turn_tools.go"
		excluded := mkLine(inboundSource, inbound, description) + mkLine(requestSource, request, description)
		kept := mkLine(otherSource, "Tool execution started", description) +
			mkLine(otherSource, inbound, description) + mkLine(otherSource, request, description) +
			mkLine(requestSource, request+" failed", description)
		require.Equal(t, kept, pictureCallLog(t, excluded+kept), "every lookalike or picture-specific log record must remain visible")
	})
	picture := imagefixture.Picture(t, color.NRGBA{B: 120, A: 255})
	jsonFailure := func(t *testing.T, text string, refused bool) []byte {
		t.Helper()
		inner := map[string]any{"message": diagnostic + text + "; key=" + imageLogEchoedKey + "; Bearer " + imageLogEchoedSignIn}
		if refused {
			inner["metadata"] = map[string]any{"flagged_input": true}
		}
		b, err := json.Marshal(map[string]any{"error": inner})
		require.NoError(t, err)
		return b
	}
	for _, tc := range []struct {
		name       string
		status     int
		body       []byte
		wantKind   string
		structured bool
	}{
		{name: "success", status: http.StatusOK, body: imagefixture.Answer(picture, `{}`)},
		{name: "local-refusal"},
		{name: "provider-refusal", status: http.StatusForbidden, body: jsonFailure(t, description, true), wantKind: "refused", structured: true},
		{name: "provider-json-error", status: http.StatusInternalServerError, body: jsonFailure(t, description, false), wantKind: "other", structured: true},
		{name: "provider-text-escaped", status: http.StatusInternalServerError,
			body: []byte(diagnostic + strconv.Quote(description)), wantKind: "other"},
		{name: "provider-text-cut", status: http.StatusInternalServerError,
			body: []byte(diagnostic + `A "dappled narwhal" beside`), wantKind: "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readLog := captureImageGatewayDebugLog(t)
			logger.DebugCF("gateway", debugWitness, nil)
			step := imageSocketStep{id: "image-log-" + tc.name, tool: "create_image", name: "log-picture.png",
				prompt: description, description: description}
			if tc.status == 0 {
				step.name = "bad?.png"
			}
			server := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
				if tc.status == 0 {
					return imagefixture.Reply{Status: http.StatusInternalServerError, Body: []byte(`{}`)}
				}
				return imagefixture.Reply{Status: tc.status, Body: tc.body}
			})
			imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
			f := newImageSocketFixture(t, step)
			wantStatus, wantMedia := "error", ""
			if tc.status == http.StatusOK {
				wantStatus, wantMedia = "success", step.name
			}
			obs, _, outcome := f.turn(step, "", wantMedia)
			require.Equal(t, description, obs.prompt, "the person supplied the description to the actual chat")
			require.Equal(t, wantStatus, outcome.Status)
			captured := readLog()
			require.Equal(t, 1, strings.Count(captured, debugWitness), "debug log capture was active")
			written := imageGatewayLogFields(t, captured, "picture request written out", "call_id", step.id)
			ended := imageGatewayLogFields(t, captured, "picture call ended", "call_id", step.id)
			if tc.status == 0 {
				require.Empty(t, server.Requests(), "a refused filename sends no picture request")
				require.Empty(t, written)
			} else {
				requests := server.Requests()
				require.Len(t, requests, 1)
				require.Equal(t, http.MethodPost, requests[0].Method)
				require.Equal(t, description, requests[0].Fields["prompt"], "the provider still sees the unmasked description")
				require.Len(t, written, 1)
				require.Len(t, ended, 1)
				if tc.status == http.StatusOK {
					require.Equal(t, "picture received", ended[0]["outcome"])
				} else {
					require.Equal(t, tc.wantKind, ended[0]["kind"])
					require.Equal(t, float64(tc.status), ended[0]["status"])
					text, _ := ended[0]["provider_text"].(string)
					if tc.structured {
						require.True(t, strings.Contains(text, diagnostic), "the safe provider diagnostic still reaches the log")
					} else {
						counts := strings.FieldsFunc(text, func(r rune) bool { return r < '0' || r > '9' })
						assert.Equal(t, []string{strconv.Itoa(len(tc.body))}, counts, "the non-JSON receipt records the exact body size in bytes")
						assert.False(t, strings.Contains(captured, diagnostic), "the non-JSON diagnostic body is not copied into any log line")
					}
				}
			}
			b, err := json.Marshal(map[string]string{"name": step.name, "prompt": "[redacted]"})
			require.NoError(t, err)
			preview := "Tool call: create_image(" + string(b) + ")"
			assert.Len(t, imageGatewayLogFields(t, captured, preview, "tool", "create_image"), 1,
				"the dispatch log retains the argument name but shows the redaction marker")
			started := imageGatewayLogFields(t, captured, "Tool execution started", "tool", "create_image")
			if assert.Len(t, started, 1, "the execution start log remains present") {
				args, _ := started[0]["args"].(map[string]any)
				assert.True(t, args["prompt"] == "[redacted]", "the execution start log must redact the description")
			}
			assertImageLogHasNoCredentials(t, captured)
			pictureLog := pictureCallLog(t, captured)
			// These phrases survive JSON escaping and the short echo still contains
			// the first one. A full-literal-only search would miss both cases.
			for i, phrase := range []string{"dappled narwhal", "misty lanterns"} {
				if strings.Contains(pictureLog, phrase) {
					t.Errorf("gateway log contains picture description marker %d", i+1)
				}
			}
		})
	}
	t.Run("masking-failure", testImageGatewayMaskingFailure)
}

func testImageGatewayMaskingFailure(t *testing.T) {
	t.Helper()
	const marker = "fixture-mask-trigger-67f2"
	const prefix, suffix = "rendertrace-alder", "rendertrace-hawthorn"
	const description = "Paint a periwinkle heron beside the reeds."
	const reason = "OpenRouter answered with an error. The picture may have been charged, so I didn't try again."
	assertNoDiagnostic := func(surface, text string) {
		t.Helper()
		for i, part := range []string{prefix, marker, suffix} {
			assert.False(t, strings.Contains(text, part), "%s contains provider diagnostic fragment %d", surface, i+1)
		}
	}
	readLog := captureImageGatewayDebugLog(t)
	const debugWitness = "image masking failure debug sink control"
	logger.DebugCF("gateway", debugWitness, nil)
	body, err := json.Marshal(map[string]any{"error": map[string]any{
		"message": prefix + " " + marker + " " + description + " " + suffix,
	}})
	require.NoError(t, err)
	peer := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusInternalServerError, Body: body}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	followUp := make(chan []byte, 1)
	step := imageSocketStep{id: "image-log-masking-failure", tool: "create_image", name: "heron.png",
		prompt: description, description: description, followUpMessages: followUp}
	f := newImageSocketFixture(t, step)
	t.Cleanup(testseam.SetMaskFailureFor(marker))
	_, _, result := f.turn(step, "", "", func(_ string, raw []byte) {
		assertNoDiagnostic("live chat", string(raw))
	})
	require.Equal(t, "error", result.Status)
	require.NotNil(t, result.Error)
	require.Equal(t, reason, *result.Error, "the user gets the ordinary provider failure reason")
	require.Equal(t, int32(2), f.model.calls.Load(), "the model requested a picture and then finished normally")
	modelRequest := string(imageHistoryAwait(t, followUp, "model request carrying the failed picture result"))
	assertNoDiagnostic("model request", modelRequest)
	assert.True(t, strings.Contains(modelRequest, reason), "the model gets the safe reason")

	entries, err := f.store.ReadTranscript(f.sid)
	require.NoError(t, err)
	saved, err := json.Marshal(entries)
	require.NoError(t, err)
	assertNoDiagnostic("saved chat", string(saved))
	assert.True(t, strings.Contains(string(saved), reason), "the ordinary reason is saved")

	requests := peer.Requests()
	require.Len(t, requests, 1, "the failed picture is not retried")
	require.Equal(t, description, requests[0].Fields["prompt"], "only the log omits the description")
	captured := readLog()
	require.Equal(t, 1, strings.Count(captured, debugWitness), "debug log capture was active")
	assertNoDiagnostic("debug log", captured)
	assertImageLogHasNoCredentials(t, captured)
	assert.False(t, strings.Contains(pictureCallLog(t, captured), description), "the picture-call log omits the quoted description")
	ended := imageGatewayLogFields(t, captured, "picture call ended", "call_id", step.id)
	require.Len(t, ended, 1, "even when masking fails the picture call has one end line")
	assert.Equal(t, imagefixture.Provider, ended[0]["connection"])
	assert.Equal(t, imagefixture.Model, ended[0]["model"])
	assert.Equal(t, float64(http.StatusInternalServerError), ended[0]["status"])
	assert.Equal(t, "other", ended[0]["kind"])
	assert.Equal(t, "provider_error", ended[0]["outcome"])
	assert.True(t, ended[0]["provider_text"] == "provider text left out: it could not be cleaned of secrets",
		"the end line uses the fixed masking-failure diagnostic")
}

// #2310 row 1: hiding a description from the log does not change it in the
// approval card, live event or stored call.
func TestA2CreateImageDescriptionSurvivesApprovalEventAndSessionRecord(t *testing.T) {
	const description = "Paint a violet fox in an old rowboat."
	picture := imagefixture.Picture(t, color.NRGBA{B: 122, A: 255})
	server := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
	step := imageSocketStep{id: "approve-picture-description", tool: "create_image", name: "approved.png",
		prompt: description, description: description}
	f := newImageSocketFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["create_image"] = "ask"
		cfg.Sandbox.AutoApprove = false
	}, step)
	reg := newApprovalRegistryV2(64, 120*time.Second)
	f.loop.SetToolApprover(newPolicyApproverAdapter(reg, f.handler))
	var cards, starts []string
	_, _, result := f.turn(step, "", step.name, func(kind string, raw []byte) {
		switch kind {
		case "tool_approval_required":
			var card generated.ToolApprovalRequiredFrame
			require.NoError(t, json.Unmarshal(raw, &card))
			require.Equal(t, step.id, card.ToolCallId)
			require.Equal(t, step.tool, card.ToolName)
			require.Equal(t, f.sid, card.SessionId)
			require.Contains(t, card.OfferedActions, "allow_once")
			text, _ := card.Args["prompt"].(string)
			cards = append(cards, text)
			require.Empty(t, server.Requests(), "approval precedes the provider request")
			approved, gone := reg.resolve(card.ApprovalId, ApprovalActionApprove, false)
			require.True(t, approved)
			require.False(t, gone)
		case "tool_call_start":
			var start generated.ToolCallStartFrame
			require.NoError(t, json.Unmarshal(raw, &start))
			if start.CallId == step.id {
				require.Equal(t, step.tool, start.Tool)
				text, _ := start.Params["prompt"].(string)
				starts = append(starts, text)
			}
		}
	})
	require.Equal(t, "success", result.Status)
	require.Equal(t, []string{description}, cards)
	require.Equal(t, []string{description}, starts)
	calls := server.Requests()
	require.Len(t, calls, 1, "the approved call is actually sent")
	require.Equal(t, description, calls[0].Fields["prompt"])
	entries, err := f.store.ReadTranscript(f.sid)
	require.NoError(t, err)
	var saved []string
	for _, entry := range entries {
		for _, call := range entry.ToolCalls {
			if string(call.ID) == step.id && call.Tool == step.tool && call.Status == "success" {
				text, _ := call.Parameters["prompt"].(string)
				saved = append(saved, text)
			}
		}
	}
	require.Equal(t, []string{description}, saved)
}

// #2310 row 2: ordinary tool logs keep their existing argument fields.
func TestA2NonImageToolKeepsGatewayCallLog(t *testing.T) {
	readLog := captureImageGatewayDebugLog(t)
	step := imageSocketStep{id: "ordinary-log-call", prompt: "Send the ordinary picture.", tool: "send_file", path: "ordinary-log-picture.png"}
	f := newImageSocketFixture(t, step)
	require.NoError(t, os.MkdirAll(f.work, 0o700))
	picture := imagefixture.Picture(t, color.NRGBA{G: 155, A: 255})
	require.NoError(t, os.WriteFile(filepath.Join(f.work, step.path), picture, 0o600))
	_, _, result := f.turn(step, "", step.path)
	require.Equal(t, "success", result.Status)
	captured := readLog()
	preview := `Tool call: send_file({"path":"ordinary-log-picture.png"})`
	require.Len(t, imageGatewayLogFields(t, captured, preview, "tool", "send_file"), 1)
	started := imageGatewayLogFields(t, captured, "Tool execution started", "tool", "send_file")
	require.Len(t, started, 1)
	require.Equal(t, map[string]any{"path": step.path}, started[0]["args"])
}
