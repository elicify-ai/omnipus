package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// The completion message a parent agent is handed when a delegated turn fails
// (one of the surfaces in notifications spec §13.8.4) carries no words of the
// provider's answer, quoted or masked, for any code. What Omnipus knows itself
// (model, provider name, host, code) stays where the code's sentence has a
// place for it.

// providerWords1604 is the text of the provider's answer in every scenario. It
// matches no classifier phrase and no key pattern, so only the answer itself can
// put it anywhere.
const providerWords1604 = "quartz lantern tide"

// handBackCase1604 is one way a turn fails with one code.
type handBackCase1604 struct {
	name    string
	code    LLMErrorCode
	err     error
	want    string // the exact hand-back; "" means any catalogue sentence of the code
	quotes  bool   // the chat line of this failure quotes the provider
	program bool   // an external program's failure: its raw output is checked apart
}

func errorBody1604(message string) string {
	return `{"error":{"message":"` + message + `"}}`
}

// answer1604 is the provider's HTTP answer as a turn error carries it.
func answer1604(status int, body string) error {
	return &providers.FailoverError{
		Status: status, Provider: "openrouter", Model: "m",
		Wrapped: &common.ProviderError{Status: status, Body: body},
	}
}

// after1604 is a failure Omnipus knows itself, with the provider's answer still
// on the error chain.
func after1604(cause error) error {
	return fmt.Errorf("%w: %w", cause, answer1604(500, errorBody1604(providerWords1604)))
}

func inStream1604(code string) error {
	return &providers.FailoverError{
		Provider: "openrouter", Model: "m",
		Wrapped: &common.StreamProviderError{Code: code, Message: providerWords1604},
	}
}

func arguments1604(t *testing.T, raw string) error {
	t.Helper()
	_, err := common.DecodeToolCallArguments([]byte(raw), "read_file")
	if err == nil {
		t.Fatalf("setup: %q decoded as tool arguments", raw)
	}
	return fmt.Errorf("answer %q: %w", providerWords1604, err)
}

// answerFailures1604 are the failures the provider's answer itself causes.
func answerFailures1604(t *testing.T) []handBackCase1604 {
	t.Helper()
	said := errorBody1604
	with := func(prefix string) string { return said(prefix + ": " + providerWords1604) }
	badModel := &providers.FailoverError{
		Reason: providers.FailoverBadModel, Status: 400, Provider: "openrouter", Model: "m",
		Wrapped: &common.ProviderError{Status: 400, Body: `{"error":{"code":"model_not_found","message":"` + providerWords1604 + `"}}`},
	}
	policy := `{"error":{"code":"content_policy_violation","message":"` + providerWords1604 + `"}}`
	return []handBackCase1604{
		{name: "media_unsupported", code: CodeMediaUnsupported, err: answer1604(400, with("unsupported image format")), quotes: true},
		{name: "media_too_large", code: CodeMediaTooLarge, err: answer1604(413, with("image is too large"))},
		{name: "request_too_large", code: CodeRequestTooLarge, err: answer1604(413, said(providerWords1604)), quotes: true},
		{name: "provider_auth_failed", code: CodeProviderAuthFailed, err: answer1604(401, said(providerWords1604)), quotes: true},
		{name: "rate_limited", code: CodeRateLimited, err: answer1604(429, said(providerWords1604)), quotes: true},
		{name: "quota_billing", code: CodeQuotaBilling, err: answer1604(402, said(providerWords1604)), quotes: true},
		{name: "content_policy", code: CodeContentPolicy, err: answer1604(403, policy), quotes: true},
		{name: "context_too_long", code: CodeContextTooLong, err: answer1604(400, with("maximum context length exceeded")), quotes: true},
		{name: "schema", code: CodeSchema, err: answer1604(400, with("schema validation failed")), quotes: true},
		{name: "model_retired", code: CodeModelRetired, err: answer1604(404, with("model has been decommissioned")), quotes: true},
		{name: "bad_model", code: CodeBadModel, err: badModel, quotes: true},
		{name: "provider_request_rejected", code: CodeProviderRequestRejected, err: answer1604(400, said(providerWords1604)), quotes: true},
		{name: "provider_error", code: CodeProviderError, err: answer1604(500, said(providerWords1604)), quotes: true},
		{name: "provider_error_in_stream", code: CodeProviderError, err: inStream1604("server_error"), quotes: true},
		{name: "unknown_answer", code: CodeUnknown, err: answer1604(200, said(providerWords1604)), quotes: true},
		{name: "provider_rejected", code: CodeProviderRejected, err: inStream1604("invalid_request_error")},
		{name: "network", code: CodeNetwork, err: inStream1604("")},
		{name: "provider_stalled", code: CodeProviderStalled, err: after1604(&common.StallError{SilentFor: 90 * time.Second})},
		{name: "provider_empty_reply", code: CodeProviderEmptyReply, err: after1604(common.ErrEmptyStream)},
		{name: "tool_args", code: CodeToolArgs, err: arguments1604(t, providerWords1604)},
		{name: "tool_call_truncated", code: CodeToolCallTruncated, err: arguments1604(t, `{"note":"`+providerWords1604)},
		{name: "unknown_text", code: CodeUnknown, err: errors.New("the model said " + providerWords1604)},
	}
}

// ownFailures1604 are the failures Omnipus knows the cause of.
func ownFailures1604() []handBackCase1604 {
	answer := answer1604(500, errorBody1604(providerWords1604))
	limit := &agentRequestLimitError{policyRule: "model calls per hour", retryAfterSeconds: 120}
	duplicate := &toolDedupError{name: "read_file", sources: []string{"builtin", "mcp"}, mcpInvolved: true}
	noModelList := &pdfModelListUnavailableError{Provider: "openrouter", Model: "m"}
	return []handBackCase1604{
		{name: "agent_not_configured", code: CodeAgentNotConfigured, err: after1604(ErrAgentNotWorkspaceMember)},
		{name: "workspace_unavailable", code: CodeWorkspaceUnavailable, err: after1604(ErrWorkspaceWorkDirUnavailable)},
		{name: "needs_provider", code: CodeNeedsProvider, err: after1604(ErrAgentNeedsProvider)},
		{name: "model_unassigned", code: CodeModelUnassigned, err: after1604(ErrAgentModelUnassigned)},
		{name: "context_window_unknown", code: CodeContextWindowUnknown, err: after1604(ErrContextWindowUnknown)},
		{name: "turn_canceled", code: CodeTurnCanceled, err: after1604(ErrTurnCanceled)},
		{name: "turn_timed_out", code: CodeTurnTimedOut, err: after1604(ErrTurnTimedOut)},
		{name: "judge_time_limit", code: CodeJudgeTimeLimit, err: after1604(ErrJudgeTimeLimit)},
		{name: "agent_request_limit", code: CodeAgentRequestLimit, err: after1604(limit)},
		{name: "tool_assembly_duplicate", code: CodeToolAssemblyDuplicate, err: after1604(duplicate)},
		{name: "transcript_save_failed", code: CodeTranscriptSaveFailed, err: &messageNotSavedError{role: "assistant", cause: answer, stage: notSavedNoFinalReply}},
		{name: "reply_not_saved", code: CodeReplyNotSaved, err: &messageNotSavedError{role: "user", cause: answer, stage: notSavedRootAdmission}},
		{name: "model_list_unavailable", code: CodeModelListUnavailable, err: after1604(noModelList)},
		{name: "model_route_unavailable", code: CodeModelRouteUnavailable, err: &providers.ModelRouteUnavailableError{Provider: "openrouter", Model: "m", Cause: answer}},
	}
}

// programFailures1604 are the failures of an external program that runs a
// delegated task: its output is the provider's answer.
func programFailures1604(t *testing.T) []handBackCase1604 {
	t.Helper()
	run := func(code LLMErrorCode, structuredType, raw string) handBackCase1604 {
		t.Helper()
		sanitized := SanitizeRunnerErrorWithType(raw, structuredType)
		if sanitized.Code != code || !strings.Contains(sanitized.LogText, providerWords1604) {
			t.Fatalf("setup: program output classed %q, want %q with its words kept for the log", sanitized.Code, code)
		}
		child := &turnState{agent: &AgentInstance{ID: "child", Model: "m"}}
		err := handleExternalRunError(nil, child, "run", "claude", &runner.ErrorEvent{Message: raw, Type: structuredType, Fatal: true})
		return handBackCase1604{name: string(code), code: code, err: err, program: true}
	}
	refusedPath := "The coding program's path was refused."
	return []handBackCase1604{
		run(CodeExternalCLIInvalidArgs, "", "claude exited: exit status 2\nstderr:\nunknown option: "+providerWords1604),
		run(CodeExternalCLIModelUnavailable, "provider.no-route", providerWords1604),
		run(CodeExternalCLINeedsSignin, "", "Not logged in. Please run /login. "+providerWords1604),
		run(CodeExternalCLIFailed, "", providerWords1604),
		run(CodeExternalCLITurnLimit, "", "turn cap exceeded: 11 turns (max 10) "+providerWords1604),
		run(CodeExternalCLIUpstreamRefused, "", "rate limit exceeded: "+providerWords1604),
		run(CodeExternalCLIInvalidConfig, "", runner.ErrMaxTurnsRequired.Error()+": "+providerWords1604),
		{name: "delegation_not_resumable", code: CodeDelegationNotResumable, err: newResumeUnavailableRefusal("claude", after1604(errExternalResumeUnavailable))},
		{
			name: "external_cli_not_found", code: CodeExternalCLINotFound,
			err:  newExternalCLIRefusal(CodeExternalCLINotFound, "", "claude", after1604(&curatedTurnError{text: refusedPath})),
			want: "failed: " + refusedPath,
		},
	}
}

// catalogueLine1604 reports whether line is one of code's catalogue sentences
// with every slot filled. A sentence with a slot for the provider's words does
// not count.
func catalogueLine1604(code LLMErrorCode, line string) bool {
	c := string(code)
	templates := make([]string, 0, 3+len(generated.LLMErrorMessageVariants[c])+len(generated.LLMErrorNeutralVariants[c]))
	templates = append(templates, generated.LLMErrorUserMessages[c], generated.LLMErrorProviderMessages[c], generated.LLMErrorNeutralMessages[c])
	for _, variant := range generated.LLMErrorMessageVariants[c] {
		templates = append(templates, variant)
	}
	for _, variant := range generated.LLMErrorNeutralVariants[c] {
		templates = append(templates, variant)
	}
	for _, template := range templates {
		if template == "" || strings.Contains(template, "{provider_says}") {
			continue
		}
		parts := messageSlotPattern.Split(template, -1)
		for i := range parts {
			parts[i] = regexp.QuoteMeta(parts[i])
		}
		if regexp.MustCompile("^" + strings.Join(parts, `[^{}]+`) + "$").MatchString(line) {
			return true
		}
	}
	return false
}

// savedHandBack1604 is the message saved to the parent for a hand-back.
func savedHandBack1604(t *testing.T, outcome steer.Outcome, reason string) string {
	t.Helper()
	record := &session.LifecycleRecord{SessionID: "child", AgentID: "mia", Generation: 1}
	message, err := (&AgentLoop{}).completionMessage(record, outcome, "", reason)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := message.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func assertNoProviderWords1604(t *testing.T, reason, saved string) {
	t.Helper()
	handed := strings.ToLower(reason + " " + saved)
	for _, word := range strings.Fields(providerWords1604)[:2] {
		if strings.Contains(handed, word) {
			t.Errorf("the provider's word %q reached the parent: reason=%q saved=%s", word, reason, saved)
		}
	}
}

func checkHandBack1604(t *testing.T, tc handBackCase1604) {
	t.Helper()
	if !tc.program && !strings.Contains(tc.err.Error(), providerWords1604) {
		t.Fatalf("setup: the failure does not carry the provider's words: %v", tc.err)
	}
	llm := TranslateTurnError(tc.err)
	if llm.Code != tc.code {
		t.Fatalf("setup: the failure has code %q, want %q", llm.Code, tc.code)
	}
	if tc.quotes && !strings.Contains(llm.Message, providerWords1604) {
		t.Fatalf("setup: the chat line does not quote the provider: %q", llm.Message)
	}
	outcome, state, reason := completionDisposition(turnResult{}, tc.err, "")
	line, failed := strings.CutPrefix(reason, "failed: ")
	if outcome != steer.OutcomeFailed || state != session.LifecycleFailed || !failed {
		t.Fatalf("outcome=%s state=%s reason=%q, want a failed hand-back", outcome, state, reason)
	}
	line = strings.TrimPrefix(line, "("+string(tc.code)+") ")
	switch {
	case tc.want != "" && reason != tc.want:
		t.Errorf("hand-back=%q, want %q", reason, tc.want)
	case tc.want == "" && !catalogueLine1604(tc.code, line):
		t.Errorf("hand-back %q is not a catalogue sentence of %q", reason, tc.code)
	}
	assertNoProviderWords1604(t, reason, savedHandBack1604(t, outcome, reason))
}

func TestRouting1340_ReviewHandBackHasNoProviderWordsForAnyCode(t *testing.T) {
	cases := append(answerFailures1604(t), ownFailures1604()...)
	cases = append(cases, programFailures1604(t)...)
	// No failed turn has one of these codes: each is the line of a notice, or
	// of an event beside the turn's own error.
	notFromATurn := map[LLMErrorCode]bool{
		CodeModelUnavailable:      true,
		CodeJudgeConclusionFailed: true,
		CodeDelegatedTaskLimit:    true,
		CodeGoalStateUnavailable:  true,
	}
	covered := map[LLMErrorCode]bool{}
	for _, tc := range cases {
		covered[tc.code] = true
	}
	for _, code := range generated.LLMErrorCodes {
		if covered[LLMErrorCode(code)] == notFromATurn[LLMErrorCode(code)] {
			t.Errorf("code %q: in a scenario=%t, listed as not from a turn=%t; want exactly one", code, covered[LLMErrorCode(code)], notFromATurn[LLMErrorCode(code)])
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { checkHandBack1604(t, tc) })
	}
}

// addressRequest1604 is what the provider at a full address was sent.
type addressRequest1604 struct {
	mu                          sync.Mutex
	user, password, path, query string
}

func TestRouting1340_ReviewHandBackNamesOnlyTheHost(t *testing.T) {
	seen := &addressRequest1604{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		seen.mu.Lock()
		seen.user, seen.password, seen.path, seen.query = user, password, r.URL.Path, r.URL.RawQuery
		seen.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(errorBody1604(providerWords1604)))
	}))
	t.Cleanup(srv.Close)
	hostPort := srv.Listener.Addr().String()
	_, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		t.Fatal(err)
	}
	address := "http://rowuser:rowpass-1604@" + hostPort + "/private-path-1604?token=rowparam-1604"

	cfg := &config.Config{Providers: []*config.ModelConfig{{Provider: "openrouter", Model: "m", APIBase: address}}}
	candidates := []providers.FallbackCandidate{{Provider: "openrouter", Model: "m"}}
	a := &AgentInstance{ID: "routing1340", Model: "m", Provider: &routing1340DefaultClient{}, Candidates: candidates}
	a.storeProviderPoolBuild(buildProviderPool(cfg, candidates, a.ID))
	f := newRouting1340ReviewFixture(t, cfg, a)
	f.al.SetProviderRetryWait(func(context.Context, time.Duration) error { return nil })
	f.selectProvider(t)
	if flow := f.rr.callLLMWithRetries(); flow != agentLoopRunTurnResponseNext {
		t.Fatalf("provider-call flow=%v", flow)
	}
	if f.rr.handleProviderResponse() != agentLoopRunTurnResponseReturn || f.rr.ret1 == nil {
		t.Fatalf("failed turn did not exit with its error: %v", f.rr.ret1)
	}
	// Control: the whole address was used for the request.
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if seen.user != "rowuser" || seen.password != "rowpass-1604" || !strings.Contains(seen.path, "private-path-1604") || !strings.Contains(seen.query, "rowparam-1604") {
		t.Fatalf("request: user=%q password=%q path=%q query=%q, want every part of the address", seen.user, seen.password, seen.path, seen.query)
	}
	if llm := TranslateTurnError(f.rr.ret1); llm.Code != CodeProviderError || llm.Host != "127.0.0.1" {
		t.Fatalf("failed turn: code=%q host=%q, want %q and the host alone", llm.Code, llm.Host, CodeProviderError)
	}

	outcome, state, reason := completionDisposition(turnResult{}, f.rr.ret1, "")
	const want = "failed: OpenRouter (127.0.0.1) answered with an error. Fix: retry in a moment; if it repeats, switch model."
	if outcome != steer.OutcomeFailed || state != session.LifecycleFailed || reason != want {
		t.Errorf("hand-back: outcome=%s state=%s reason=%q, want %q", outcome, state, reason, want)
	}
	saved := savedHandBack1604(t, outcome, reason)
	for _, part := range []string{"rowuser", "rowpass-1604", "private-path-1604", "rowparam-1604", ":" + port, "://"} {
		if strings.Contains(reason, part) || strings.Contains(saved, part) {
			t.Errorf("%q of the address reached the parent: reason=%q saved=%s", part, reason, saved)
		}
	}
	assertNoProviderWords1604(t, reason, saved)
}
