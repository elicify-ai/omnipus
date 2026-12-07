package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// b8LongOpWriteRecorder deliberately accepts but does not enforce deadlines.
// This is the connection edge, not a fake longOpWriter: a deadline-enforcing
// socket could mask a missing context check (the surviving mf1b mutant).
type b8LongOpWriteRecorder struct {
	*packageDeadlineRecorder
	writes int
}

func (w *b8LongOpWriteRecorder) Write(p []byte) (int, error) {
	w.writes++
	return w.ResponseRecorder.Write(p)
}

// mf1b / CA F1 and authorB8a-plan-3-addendum-1: use the real request wrapper
// and body factory, never guess or set a field on longOpWriter. Control and
// mutation runs belong to the independent checker, not this author.
func TestB8LongOp_CancelledContextNeverWrites(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		name := "active_context_writes_exact_body"
		if cancelled {
			name = "cancelled_context_writes_nothing"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if cancelled {
				cancel() // Already cancelled before entering the production wrapper.
			}
			rec := &b8LongOpWriteRecorder{packageDeadlineRecorder: newPackageDeadlineRecorder()}
			var reached bool
			var n int
			var writeErr error
			handler := withLongOp(longOpOptions{Ceiling: longOpCeilingExport}, func(w http.ResponseWriter, r *http.Request) {
				reached = true
				body := longOpBody(w, r)
				_, productionBody := body.(*longOpWriter)
				require.True(t, productionBody, "instrument: exercising longOpWriter.Write, not a recorder returned by fallback")
				n, writeErr = body.Write([]byte("body"))
			})
			req := httptest.NewRequest(http.MethodGet, "/api/v1/packages/export/plan/b8/file", nil).WithContext(ctx)
			handler.ServeHTTP(rec, req)
			require.True(t, reached, "instrument: handler reached the body writer")
			if cancelled {
				require.Equal(t, context.Canceled, writeErr, "mf1b: cancelled context is the exact returned error")
				require.Equal(t, 0, n, "mf1b: no bytes accepted after cancellation")
				require.Equal(t, 0, rec.writes, "mf1b: do not call the underlying writer even when it ignores deadlines")
				require.Equal(t, "", rec.Body.String(), "mf1b: no response body byte escapes")
				return
			}
			require.NoError(t, writeErr)
			require.Equal(t, 4, n, "exact length of the independently chosen body literal")
			require.Equal(t, 1, rec.writes, "positive control: the same connection does accept an active write")
			require.Equal(t, "body", rec.Body.String())
		})
	}
}
