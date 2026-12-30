package browser

import (
	"context"
	"testing"
	"time"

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

func TestFormFill_CommandCanceledAfterCallDeadlineReportsTimeUp(t *testing.T) {
	call, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	watch, stop := context.WithCancelCause(call)
	defer stop(nil)
	// The dialog-aware command path can report cancellation even though its
	// parent call has expired. Pin that ordering without racing Chrome's timers.
	command, cancelCommand := context.WithCancel(t.Context())
	cancelCommand()
	ff := &formFill{
		tool: "browser_type", single: true,
		fields:   []*formField{{what: "text", text: "Anna", typed: 2, sent: true, state: fieldFailed}},
		c:        tabCall{call: command},
		dialog:   dialogWatch{ctx: watch},
		stopped:  command.Err(),
		handOver: func(error) *tools.ToolResult { return nil },
	}

	got := ff.singleResult()
	require.True(t, got.IsError)
	require.Equal(t, "browser_type: the time was up after 2 of 4 characters. "+
		"They are in the field; type the rest in another call, without clear.", got.ForLLM)
}
