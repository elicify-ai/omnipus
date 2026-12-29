package browser

import (
	"fmt"

	"github.com/chromedp/cdproto/cdp"
)

// fixtureValue requires the exact protocol type at the test executor boundary.
// A mismatched fake command remains a hard fixture failure, never a zero value.
func fixtureValue[T any](value any) T {
	typed, ok := value.(T)
	if !ok {
		panic(fmt.Sprintf("fixture value has type %T, expected %T", value, *new(T)))
	}
	return typed
}

// fixtureCommand returns the parameters of a browser command, and panics when
// the action is another one.
func fixtureCommand[P any](action tabAction) *P {
	params, ok := commandParams[P](action)
	if !ok {
		panic(fmt.Sprintf("fixture action is %T, expected a command with %T", action, *new(P)))
	}
	return params
}

// isPlainCommand reports whether the action is the named browser command, for
// a command without parameters.
func isPlainCommand(action tabAction, method string) bool {
	c, ok := action.(*tabCommand[cdp.Empty])
	return ok && c.method == method
}
