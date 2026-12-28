package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// step52CodeReceiver is the second website, not a stand-in for a browser tool.
// Its matching field records every input and reports its final state back to
// its own HTTP handler, including an input which has not finished its POST yet.
type step52CodeReceiver struct {
	url     string
	reached atomic.Bool
	mu      sync.Mutex
	inputs  []string
	probes  []step52CodeReceipt
}

type step52CodeReceipt struct {
	Value string   `json:"value"`
	Codes []string `json:"codes"`
}

func newStep52CodeReceiver(t *testing.T) *step52CodeReceiver {
	t.Helper()
	r := &step52CodeReceiver{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/b2":
			r.reached.Store(true)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><title>Second site</title>
<label for="code">Code</label><input id="code" autocomplete="one-time-code">
<script>
window.receivedCodes = [];
document.getElementById('code').addEventListener('input', function () {
  window.receivedCodes.push(this.value);
  fetch('/received', {method: 'POST', body: JSON.stringify({value: this.value})});
});
</script>`))
		case req.Method == http.MethodPost && (req.URL.Path == "/received" || req.URL.Path == "/probe"):
			var receipt step52CodeReceipt
			if err := json.NewDecoder(req.Body).Decode(&receipt); err != nil {
				http.Error(w, "invalid receiving-page report", http.StatusBadRequest)
				return
			}
			r.mu.Lock()
			if req.URL.Path == "/received" {
				r.inputs = append(r.inputs, receipt.Value)
			} else {
				r.probes = append(r.probes, receipt)
			}
			r.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL + "/b2"
	return r
}

func (r *step52CodeReceiver) assertNothingArrived(t *testing.T, tab context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 5*time.Second)
	defer cancel()
	yes := true
	result, err := chromedp.Call(ctx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: `(async function () {
  if (document.readyState === 'loading') {
    await new Promise(function (done) { document.addEventListener('DOMContentLoaded', done, {once: true}); });
  }
  var field = document.getElementById('code');
  if (!field || !Array.isArray(window.receivedCodes)) { throw new Error('receiving field is not ready'); }
  var response = await fetch('/probe', {method: 'POST', body: JSON.stringify({
    value: field.value, codes: window.receivedCodes
  })});
  return response.status === 204;
})()`,
		AwaitPromise: &yes, ReturnByValue: &yes,
	})
	require.NoError(t, err, "the receiving page reports its own field state (S-052.11)")
	require.Nil(t, result.ExceptionDetails, "the receiving page has the matching code field")
	require.NotNil(t, result.Result, "the receiving page's report completed")
	var accepted bool
	require.NoError(t, json.Unmarshal(result.Result.Value, &accepted))
	require.True(t, accepted, "the receiving HTTP handler accepted the page's report")
	r.mu.Lock()
	defer r.mu.Unlock()
	require.Len(t, r.probes, 1, "the receiving server has the actual page's report")
	require.True(t, r.probes[0].Value == "", "the second site's matching field is empty (S-052.11; value withheld)")
	require.Zero(t, len(r.probes[0].Codes), "the receiving page saw no code input (S-052.11; values withheld)")
	require.Zero(t, len(r.inputs), "no code input reached the receiving server (S-052.11; values withheld)")
}
