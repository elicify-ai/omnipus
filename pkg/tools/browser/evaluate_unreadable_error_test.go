package browser

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// Only an answer that could not be decoded gets the sentence of its own.
func TestUnreadableResult_OnlyForAnUndecodedAnswer(t *testing.T) {
	require.Equal(t, errUnreadableResult, unreadableResult(&jsonv2.SemanticError{}))
	require.Equal(t, errUnreadableResult, unreadableResult(&jsontext.SyntacticError{Err: errors.New("cut off")}))

	for name, err := range map[string]error{
		"lost connection, the reason is a broken message": fmt.Errorf("lost the connection to the browser: %w: %w",
			&jsonv2.SemanticError{}, context.Canceled),
		"stop":               context.Canceled,
		"time limit":         context.DeadlineExceeded,
		"exception":          &chromedp.ExceptionError{},
		"no value from page": chromedp.ErrJSNull,
	} {
		t.Run(name, func(t *testing.T) { require.Equal(t, err, unreadableResult(err)) })
	}
}
