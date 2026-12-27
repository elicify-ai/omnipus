package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

// FR-18, FR-33–34, Error lines, T-21: the tool maps each Caller case to
// the spec's own kind, sentence and agent instruction, not the upstream text.
func TestA1CreateImageReturnsSafeExactFailuresForProviderCases(t *testing.T) {
	for _, tc := range []struct {
		fail                                images.FailureCase
		status                              int
		provider, kind, reason, instruction string
	}{
		{images.CaseProviderRemoved, 0, a1Provider, "not_set_up", a1Removed, a1BeforeMessage("not_set_up")},
		{images.CaseOwnAddress, 0, a1Provider, "not_set_up", a1OwnAddress, a1BeforeMessage("not_set_up")},
		{images.CaseSignedOut, 0, a1Provider, "sign_in_again", a1SignedOut, a1Before},
		{images.CaseSignInEnded, 0, "openai-chatgpt", "sign_in_again", "Your ChatGPT sign-in has ended, so I can't make pictures. Sign in again.", a1Before},
		{images.CaseKeyRejected, 401, a1Provider, "sign_in_again", "OpenRouter did not accept the saved key, so I can't make pictures. Enter a new key.", a1After},
		{images.CaseOutOfCredit, 402, a1Provider, "no_credit", "OpenRouter says your account is out of credit. Top it up, or choose another image model.", a1After},
		{images.CasePlanUsedUp, 429, "openai-chatgpt", "plan_used_up", "Your ChatGPT plan has no pictures left for now. Wait, or choose another image model.", a1After},
		{images.CasePlanUsedUp, 429, "minimax-coding-plan", "plan_used_up", "Your MiniMax plan has no pictures left for now. Wait, or choose another image model.", a1After},
		{images.CaseContentRules, 400, a1Provider, "refused", "OpenRouter declined this picture because of its content rules. Describe it differently and ask again.", a1After},
		{images.CaseNotReached, 0, a1Provider, "connection_dropped", a1NotReached, a1Before},
		{images.CaseDropped, 0, a1Provider, "connection_dropped", "The connection to OpenRouter dropped before the picture arrived. It may have been charged, so I didn't try again.", a1After},
		{images.CaseTimeout, 0, a1Provider, "connection_dropped", "The complete picture from OpenRouter did not arrive within 11 minutes. It may have been charged, so I didn't try again.", a1After},
		{images.CaseTooManyRequests, 429, a1Provider, "other", "OpenRouter is getting too many requests right now. Wait a moment, then ask again.", a1After},
		{images.CaseProviderError, 500, a1Provider, "other", "OpenRouter answered with an error. The picture may have been charged, so I didn't try again.", a1After},
		{images.CaseNoUsablePicture, 200, a1Provider, "other", a1NotUsable, a1After},
	} {
		t.Run(string(tc.fail)+"/"+tc.provider, func(t *testing.T) {
			a := a1NewRig(t)
			a.choice.Provider = tc.provider
			providerErr := images.NewError(tc.fail, tc.status, "upstream test diagnostic with /private/output/red-boat.png and sk-proj-SyntheticKeyForTestNeverReal")
			args := a.args()
			if tc.instruction == a1After {
				a.reply = func(context.Context) (images.Result, error) { return images.Result{}, providerErr }
			} else {
				// These are pre-request failures of Caller, including sign-in refresh.
				a.deps.Caller = func(provider string, recheck func() error) (images.Caller, error) {
					a.built++
					if provider != tc.provider {
						t.Fatalf("Caller selected %q, want %q", provider, tc.provider)
					}
					return a1CallerFunc(func(ctx context.Context, _ images.Request) (images.Result, error) {
						a.creates++
						if err := recheck(); err != nil {
							return images.Result{}, err
						}
						return images.Result{}, providerErr
					}), nil
				}
			}
			a1Failure(t, a.run(args), tc.kind, tc.reason, tc.instruction)
			if tc.instruction == a1After {
				a.request(a1WantRequest("square", "medium"))
			} else {
				a.noSend(1, 1)
			}
			a.noSavedFile()
			if len(a.records) != 0 {
				t.Fatal("a failed provider result was counted")
			}
		})
	}
}

// FR-18, T-21: an untyped connection construction error is
// pre-request, even if the underlying error contains unsafe details.
func TestA1CreateImageClassifiesUntypedCallerBuildFailureAsNotReached(t *testing.T) {
	a := a1NewRig(t)
	logPath := a1Log(t)
	a.buildErr = errors.New("private proxy detail: /private/output/red-boat.png")
	a1Failure(t, a.run(a.args()), "connection_dropped", a1NotReached, a1Before)
	a.noSend(1, 0)
	a.noSavedFile()
	a1OneLogLine(t, logPath, "private proxy detail")
}

// FR-17–18, T-19/T-21: Create logs typed errors itself. The tool owns
// the diagnostic for construction errors and untyped Create errors only.
func TestA1CreateImageLogsSanitizedDiagnosticWithoutInputs(t *testing.T) {
	const (
		keySuffix     = "SyntheticA1LoggingKeyNeverUsable"
		rawKey        = "sk-proj-" + keySuffix
		prompt        = "private test description for this picture"
		pictureMarker = "private bytes in the starting picture"
		diagnostic    = "test provider diagnostic with spaces"
		overLimit     = "this marker is beyond the diagnostic limit"
		providerError = "OpenRouter answered with an error. The picture may have been charged, so I didn't try again."
		dropped       = "The connection to OpenRouter dropped before the picture arrived. It may have been charged, so I didn't try again."
	)
	cause := fmt.Sprintf("%s %s %s %s", diagnostic, rawKey, strings.Repeat("more details ", 30), overLimit)
	for _, tc := range []struct {
		name                               string
		build, typed                       bool
		logs                               int
		kind, reason, instruction, outcome string
	}{
		{"typed Create", false, true, 0, "other", providerError, a1After, ""},
		{"untyped Create", false, false, 1, "connection_dropped", dropped, a1After, "dropped"},
		{"typed Caller", true, true, 1, "connection_dropped", a1NotReached, a1Before, "not_reached"},
		{"untyped Caller", true, false, 1, "connection_dropped", a1NotReached, a1Before, "not_reached"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			logPath := a1Log(t)
			body := append(a1PNG(t, 1, 1), pictureMarker...)
			input := images.Input{Data: body, MIMEType: "image/png"}
			args := a.args()
			args["prompt"] = prompt
			args["images"] = a1PutStarts(t, a.workDir(), input)
			failure := errors.New(cause)
			if tc.typed {
				if tc.build {
					failure = images.NewError(images.CaseNotReached, 0, cause)
				} else {
					failure = images.NewError(images.CaseProviderError, 502, cause)
				}
			}
			if tc.build {
				a.buildErr = failure
			} else {
				a.reply = func(context.Context) (images.Result, error) { return images.Result{}, failure }
			}
			a1Failure(t, a.run(args), tc.kind, tc.reason, tc.instruction)
			if tc.build {
				a.noSend(1, 0)
			} else {
				req := a1WantRequest("square", "medium", input)
				req.Prompt = prompt
				a.request(req)
			}
			a.noSavedFile()
			if len(a.records) != 0 {
				t.Fatal("a failed provider call was counted")
			}
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			for _, forbidden := range []string{rawKey, keySuffix, prompt, pictureMarker, base64.StdEncoding.EncodeToString(body), overLimit} {
				if strings.Contains(string(data), forbidden) {
					t.Errorf("log contains prohibited fixture marker %q", forbidden)
				}
			}
			a1CheckToolDiagnostics(t, string(data), tc.logs, tc.outcome, diagnostic)
		})
	}
}

func a1CheckToolDiagnostics(t *testing.T, data string, wantCount int, outcome, marker string) {
	t.Helper()
	count := 0
	for line := range strings.SplitSeq(data, "\n") {
		if line == "" {
			continue
		}
		var event struct {
			Component string `json:"component"`
			CallID    string `json:"call_id"`
			Outcome   string `json:"outcome"`
			Text      string `json:"provider_text"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("fixture log must contain JSON lines: %v", err)
		}
		if event.Component != "create_image" {
			continue
		}
		count++
		// FR-18 limits the provider diagnostics to 300 characters after cleaning.
		if event.CallID != a1CallID || event.Outcome != outcome || !strings.Contains(event.Text, marker) || utf8.RuneCountInString(event.Text) != 300 {
			t.Errorf("tool diagnostic: call id %q, outcome %q, marker %t, %d characters; want %q/%q, marker and 300 characters", event.CallID, event.Outcome, strings.Contains(event.Text, marker), utf8.RuneCountInString(event.Text), a1CallID, outcome)
		}
	}
	if count != wantCount {
		t.Fatalf("tool diagnostic count = %d, want %d", count, wantCount)
	}
}
