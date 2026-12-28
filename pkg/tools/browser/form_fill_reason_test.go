package browser

import (
	"context"
	"testing"

	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A dialog that opens before anything was typed is the reason why the field was
// not filled. The question whether to leave the page is a whole sentence of its
// own, and the result must not end with two full stops.
func TestFormFill_DialogBeforeTheFirstKey_OneFullStop(t *testing.T) {
	for _, kind := range []page.DialogType{page.DialogTypeBeforeunload, page.DialogTypeConfirm} {
		t.Run(string(kind), func(t *testing.T) {
			ctx, end := context.WithCancelCause(t.Context())
			end(&dialogOpenedError{PendingDialog{Type: string(kind), Message: "Sure?"}})
			ff := &formFill{
				tool: "browser_type", single: true, fields: []*formField{{what: "text", text: "a"}},
				dialog: dialogWatch{ctx: ctx}, stopped: context.Canceled,
				handOver: func(error) *tools.ToolResult { return nil },
			}

			got := ff.singleResult()

			require.True(t, got.IsError)
			require.Contains(t, got.ForLLM, "browser_handle_dialog")
			require.Regexp(t, `[^.]\.$`, got.ForLLM)
		})
	}
}
