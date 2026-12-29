package browser

// answer_rules_end_test.go: a request that is held back for an imitated answer,
// when Chrome doesn't take the answer in time. It is ended, so that the page
// doesn't wait for ever.
//
// Written together with the code.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/cdp/jsonv2"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/stretchr/testify/require"
)

// lateChrome never answers the first command. It notes how much time each command
// had left when it came.
type lateChrome struct {
	methods []string
	left    []time.Duration
	first   error
}

func (c *lateChrome) Call(ctx context.Context, method string, _, _ any) error {
	deadline, _ := ctx.Deadline()
	c.methods, c.left = append(c.methods, method), append(c.left, time.Until(deadline))
	if len(c.methods) > 1 {
		return ctx.Err()
	}
	if c.first != nil {
		return c.first
	}
	<-ctx.Done()
	return ctx.Err()
}

func (c *lateChrome) Subscribe(string) (<-chan jsonv2.Value, func()) { return nil, func() {} }

func answerLate(t *testing.T, life context.Context, chrome *lateChrome) time.Duration {
	t.Helper()
	rules, _, refusal := parseAnswers("browser_navigate", map[string]any{
		"answers": []any{map[string]any{"address": "https://shop.example/prices", "body": "7"}},
	})
	require.Nil(t, refusal)
	a := &tabAnswers{
		mgr: newTestManagerWithFakeTabs(t), sid: testSessionID, tab: life, mainFrame: "main", rules: rules,
		marks: make(map[cdp.LoaderID]*answerMark),
	}
	began := time.Now()
	a.answer(life, chrome, &fetch.EventRequestPaused{
		RequestID: "held", FrameID: "main", ResourceType: network.ResourceTypeFetch,
		Request: &network.Request{URL: "https://shop.example/prices", Method: "GET"},
	})
	return time.Since(began)
}

func TestAnswerRules_FirstCommandTakesAllTheTime_TheRequestIsStillEnded(t *testing.T) {
	chrome := &lateChrome{}
	took := answerLate(t, context.Background(), chrome)
	require.Equal(t, []string{fetch.FulfillRequest.Method, fetch.FailRequest.Method}, chrome.methods)
	require.GreaterOrEqual(t, took, answerTimeout, "the first command had its whole time")
	require.Greater(t, chrome.left[1], time.Second, "ending the request has time of its own")
	require.Less(t, chrome.left[1], answerTimeout, "and it is short")
}

func TestAnswerRules_FirstCommandRefused_TheRequestIsEnded(t *testing.T) {
	chrome := &lateChrome{first: errors.New("Invalid InterceptionId")}
	answerLate(t, context.Background(), chrome)
	require.Equal(t, []string{fetch.FulfillRequest.Method, fetch.FailRequest.Method}, chrome.methods)
}

func TestAnswerRules_PageIsGone_NothingIsEnded(t *testing.T) {
	life, leave := context.WithCancel(context.Background())
	leave()
	chrome := &lateChrome{}
	answerLate(t, life, chrome)
	require.Len(t, chrome.methods, 1, "the request went with its page")
}
