package agent

// Notifications spec §14.2 (per-attempt observation), test plan T-38 and
// scenario S-87: every dispatched request of a turn is observed exactly once,
// whatever retry layer issued it, nothing that failed before the call is
// observed, and every caller of the provider chat methods is named.

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// t38Turn prepares one turn with a primary and a backup candidate on the real
// fallback chain, with no waiting between attempts.
func t38Turn(t *testing.T, primary, backup *issue1478Provider) (*wu22Harness, *agentLoopRunTurn) {
	t.Helper()
	h := wu22NewHarness(t, primary)
	candidates := []providers.FallbackCandidate{{Provider: "p", Model: "m"}, {Provider: "q", Model: "m2"}}
	h.agent.Model, h.agent.Candidates = "m", candidates
	h.agent.StoreProviderPool(map[string]providers.LLMProvider{"p": primary, "q": backup})
	h.al.fallback = providers.NewFallbackChain(providers.NewCooldownTracker()).
		WithRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
	rt := h.responseStage().rq.ri.rf.rt
	rt.activeCandidates, rt.activeProvider, rt.llmModel = candidates, primary, "m"
	return h, rt
}

func t38Scripted(failures ...error) *issue1478Provider {
	return &issue1478Provider{script: func(_ context.Context, call int) (*providers.LLMResponse, error) {
		if call <= len(failures) {
			return nil, failures[call-1]
		}
		return &providers.LLMResponse{Content: "answered"}, nil
	}}
}

func TestProviderAttemptObservedOncePerDispatch(t *testing.T) {
	t.Run("every attempt of every candidate is seen once, numbered across the turn", func(t *testing.T) {
		readLog := captureLogFile(t, logger.WARN)
		rejected := make([]error, 50)
		for index := range rejected {
			rejected[index] = &common.ProviderError{Status: 401, Body: `{"error":{"message":"Invalid key"}}`}
		}
		primary := t38Scripted(rejected...)
		backup := t38Scripted(&common.ProviderError{Status: 503, Body: `{"error":{"message":"overloaded"}}`})
		_, rt := t38Turn(t, primary, backup)

		_, err := rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)

		require.NoError(t, err)
		require.Positive(t, primary.calls, "SETUP: the primary was tried")
		require.Equal(t, 2, backup.calls, "SETUP: the backup failed once, then answered")
		lines := t29Lines(t, readLog())
		require.Len(t, lines, primary.calls+1, "one line per failed dispatch: no more, no fewer")
		for index, line := range lines {
			require.Equal(t, float64(index+1), line["attempt_seq"], "numbered 1, 2, 3 across all layers")
			wantProvider, wantModel, wantCandidate := "p", "m", float64(0)
			if index == len(lines)-1 {
				wantProvider, wantModel, wantCandidate = "q", "m2", float64(1)
			}
			require.Equal(t, wantProvider, line["provider"], "line %d", index+1)
			require.Equal(t, wantModel, line["model"], "line %d", index+1)
			require.Equal(t, wantCandidate, line["candidate"], "line %d", index+1)
		}
	})

	t.Run("a refusal before the call is not an attempt", func(t *testing.T) {
		readLog := captureLogFile(t, logger.WARN)
		primary := t38Scripted(&common.ProviderError{Status: 503, Body: `{"error":{"message":"overloaded"}}`})
		h, rt := t38Turn(t, primary, t38Scripted())
		_, err := rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)
		require.NoError(t, err)
		require.Len(t, t29Lines(t, readLog()), 1, "control: the dispatched failure is seen")
		dispatched := primary.calls

		h.ts.setContextWindowError(errors.New("context window unknown for this model"))
		_, err = rt.callProviderOnce([]providers.Message{{Role: "user", Content: "hello"}}, nil)

		require.Error(t, err, "SETUP: the context-window refusal stops the request")
		require.Equal(t, dispatched, primary.calls, "SETUP: nothing was sent")
		require.Len(t, t29Lines(t, readLog()), 1, "a request refused before the call is not observed")
	})
}

// t38ChatCallers lists every function that calls a provider's Chat or
// ChatStream method, with why its calls are or are not turn attempts. The
// per-attempt observation sits on the one turn seam; calls made outside a turn
// are not observed (spec §14.2). A new caller must be added here with its
// reason, so no path is missed silently.
var t38ChatCallers = map[string]string{
	"pkg/agent/loop_run_turn_attempt.go::runProviderAttempt":           "the turn seam: observed",
	"pkg/agent/session_end_recap_request.go::callCandidatesWithTiming": "session recap: outside a turn",
	"pkg/agent/room_invitation.go::SummarizeRoomInvitation":            "room invitation summary: outside a turn",
	"pkg/voice/audio_model_transcriber.go::Transcribe":                 "voice transcription: outside a turn",
	"pkg/providers/validate.go::probeBedrockCompletion":                "provider key check: outside a turn",
	"pkg/providers/claude_provider.go::Chat":                           "adapter passing the call on",
	"pkg/providers/claude_provider.go::ChatStream":                     "adapter passing the call on",
	"pkg/providers/http_provider.go::Chat":                             "adapter passing the call on",
	"pkg/providers/http_provider.go::ChatStream":                       "adapter passing the call on",
}

func TestProviderChatCallersAreNamed(t *testing.T) {
	root := filepath.Join("..", "..")
	found := map[string]bool{}
	for _, dir := range []string{"pkg", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					continue
				}
				ast.Inspect(function.Body, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok || len(call.Args) < 5 {
						return true
					}
					selector, ok := call.Fun.(*ast.SelectorExpr)
					if ok && (selector.Sel.Name == "Chat" || selector.Sel.Name == "ChatStream") {
						found[filepath.ToSlash(relative)+"::"+function.Name.Name] = true
					}
					return true
				})
			}
			return nil
		})
		require.NoError(t, err)
	}
	require.Contains(t, found, "pkg/agent/loop_run_turn_attempt.go::runProviderAttempt",
		"instrument: the scan sees the turn's own calls")

	var unnamed, gone []string
	for caller := range found {
		if _, ok := t38ChatCallers[caller]; !ok {
			unnamed = append(unnamed, caller)
		}
	}
	for caller := range t38ChatCallers {
		if !found[caller] {
			gone = append(gone, caller)
		}
	}
	sort.Strings(unnamed)
	sort.Strings(gone)
	require.Empty(t, unnamed, "new callers of the provider chat methods: name each one and say whether it is observed")
	require.Empty(t, gone, "these entries no longer call the provider: remove them")
}
