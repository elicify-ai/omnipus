package browser

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// tabAction is one step to perform on a tab.
//
// The live view builds a command before it knows whether, when and with which
// final values the command is sent: a held modifier key is added to a queued
// key press, and a failed release is sent again. A chromedp action is a
// function, so nothing can look into it or change it. A tabAction is a value
// that keeps its parameters readable until it runs (see tabCommand), and it
// needs only a protocol session, so a step runs without a browser as well.
type tabAction interface {
	Do(ctx context.Context, s cdp.Session) error
}

// tabActionFunc is a tabAction made from a function.
type tabActionFunc func(ctx context.Context, s cdp.Session) error

func (f tabActionFunc) Do(ctx context.Context, s cdp.Session) error { return f(ctx, s) }

// runTab performs the actions in order on the tab of ctx and stops at the
// first error.
func runTab(ctx context.Context, actions ...tabAction) error {
	return chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		for _, a := range actions {
			if err := a.Do(ctx, t); err != nil {
				return err
			}
		}
		return nil
	}))
}

// tabCommand is a tabAction that sends one protocol command and ignores its
// result. The params may change until the command runs.
type tabCommand[P any] struct {
	method string
	params P
	// wire returns the value to send for the params. nil sends the params.
	wire func(P) any
}

func (c *tabCommand[P]) Do(ctx context.Context, s cdp.Session) error {
	var params any = c.params
	if c.wire != nil {
		params = c.wire(c.params)
	}
	return s.Call(ctx, c.method, params, nil)
}

func newTabCommand[P, R any](cmd cdp.Command[P, R], params P) *tabCommand[P] {
	return &tabCommand[P]{method: cmd.Method, params: params}
}

// commandParams returns the parameters of a when a is a command with
// parameters of type P. Changes to them take effect when the command runs.
func commandParams[P any](a tabAction) (*P, bool) {
	c, ok := a.(*tabCommand[P])
	if !ok {
		return nil, false
	}
	return &c.params, true
}

// tabStep makes a tabAction from a chromedp action, which needs a real tab.
func tabStep(a chromedp.Action[chromedp.Void]) tabAction {
	return tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		t, ok := s.(*chromedp.Target)
		if !ok {
			return errors.New("browser: this step needs an attached tab")
		}
		_, err := a(ctx, t)
		return err
	})
}

// tabRead is tabStep for a chromedp action with a result, which goes to dst.
func tabRead[T any](a chromedp.Action[T], dst *T) tabAction {
	return tabStep(chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		v, err := a(ctx, t)
		if err != nil {
			return err
		}
		*dst = v
		return nil
	}))
}

// listenTab calls fn for every event of the tab of ctx until ctx ends. fn runs
// on the goroutine that reads the browser connection, so it must not block.
//
// It does nothing for a context without an attached tab. chromedp would attach
// one, which waits for the browser, and callers register while holding locks.
func listenTab(ctx context.Context, fn func(ev any)) {
	c := chromedp.FromContext(ctx)
	if c == nil || c.Target == nil {
		return
	}
	if err := chromedp.Listen(ctx, fn); err != nil {
		logger.ErrorCF("browser", "Could not watch the events of a browser tab", map[string]any{
			"target_id": string(c.Target.TargetID),
			"error":     err.Error(),
		})
	}
}

// evaluateScript runs a script in the page and decodes its result into res.
//
// A script that returns null leaves res at its zero value and is not an error:
// "no value" is a normal answer of a page. A *[]byte receives the undecoded
// JSON, or nil when the result has no JSON form. A nil res ignores the result.
func evaluateScript(expression string, res any, opts ...chromedp.EvaluateOption) tabAction {
	return tabActionFunc(func(ctx context.Context, s cdp.Session) error {
		byValue := true
		params := runtime.EvaluateParams{Expression: expression, ReturnByValue: &byValue}
		for _, o := range opts {
			o(&params)
		}
		r, err := cdp.Call(ctx, s, runtime.Evaluate, params)
		if err != nil {
			return err
		}
		if r.ExceptionDetails != nil {
			return &chromedp.ExceptionError{ExceptionDetails: r.ExceptionDetails}
		}
		return decodeScriptResult(r.Result, res)
	})
}

func decodeScriptResult(obj *runtime.RemoteObject, res any) error {
	if res == nil {
		return nil
	}
	if obj == nil {
		return errors.New("browser: the page returned no script result")
	}
	if raw, ok := res.(*[]byte); ok {
		*raw = obj.Value
		return nil
	}
	if obj.Value != nil {
		return json.Unmarshal(obj.Value, res)
	}
	// The result has no JSON form, such as undefined or a function.
	switch dst := reflect.ValueOf(res).Elem(); dst.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		dst.SetZero()
		return nil
	default:
		if obj.Type == runtime.RemoteObjectTypeUndefined {
			return chromedp.ErrJSUndefined
		}
		return chromedp.ErrJSNull
	}
}

// wheelEventParams always states both distances. The browser refuses a wheel event
// that leaves one out, and the plain parameters leave out a zero.
type wheelEventParams struct {
	input.DispatchMouseEventParams
	DeltaX float64 `json:"deltaX"`
	DeltaY float64 `json:"deltaY"`
}

// mouseCommand returns the command for a mouse event.
func mouseCommand(params input.DispatchMouseEventParams) *tabCommand[input.DispatchMouseEventParams] {
	c := newTabCommand(input.DispatchMouseEvent, params)
	if params.Type == chromedp.MouseWheel {
		c.wire = func(p input.DispatchMouseEventParams) any {
			return wheelEventParams{DispatchMouseEventParams: p, DeltaX: p.DeltaX, DeltaY: p.DeltaY}
		}
	}
	return c
}
