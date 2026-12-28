package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// The engine passes on that a form was only half filled in, so the run stops
// there and the form is not sent.
func TestBrowserSteps_HalfFilledForm_StopsTheRun(t *testing.T) {
	pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<input id="asks" oninput="alert('Sure?')"><input id="quiet"><button>Send</button>`)
	}))
	t.Cleanup(pages.Close)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("half-form", "browser_steps",
			parityS022StepsJSON(
				stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.URL)),
				stepJSON("browser_type", `{"fields":[{"selector":"#asks","text":"one"},{"selector":"#quiet","text":"two"}]}`),
				stepJSON("browser_click", `{"text":"Send"}`),
			))}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, true, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps": config.ToolPolicyAllow, "browser_navigate": config.ToolPolicyAllow,
		"browser_type": config.ToolPolicyAllow, "browser_click": config.ToolPolicyAllow,
	})
	parityS022Turn(t, al, "fill the form", "half-form")

	text := toolResultText(t, provider, "half-form")
	for _, says := range []string{
		"browser_steps: 1 of 3 steps are done. The run stopped at step 2.",
		"2. browser_type: not finished\n", "1 of 2 fields were filled before that.", "3. browser_click: not run",
	} {
		require.Contains(t, text, says)
	}
}
