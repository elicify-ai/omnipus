package browser

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 5 §15.1: every named page action must refuse a switched tab. Run the
// same arguments again after an actual look so invalid inputs cannot pass as
// evidence that a valid action was kept off the wrong page.
func TestSharedPageActionsAllRefuseAnUnseenPersonSelectedTab(t *testing.T) {
	for _, tool := range []string{"browser_navigate", "browser_type", "browser_press_key", "browser_select_option", "browser_upload_file", "browser_hover", "browser_evaluate", "browser_login"} {
		t.Run(tool, func(t *testing.T) {
			f := newSharedLookFixture(t)
			home := t.TempDir()
			file := filepath.Join(home, "fixture.txt")
			require.NoError(t, os.WriteFile(file, []byte("fixture"), 0600))
			store := credentials.NewStore(filepath.Join(home, "test-store.json"))
			require.NoError(t, store.UnlockWithKey(make([]byte, 32)))
			t.Cleanup(store.Close)
			res := &j5LoginResolver{fixedResolver: newOperatorResolver(f.w.mgr), store: store, use: tools.LoginUsable, mayAsk: true}
			f.w.regAgent = tools.NewToolRegistry()
			require.NoError(t, RegisterTools(f.w.regAgent, res, true, home, true))
			for _, tab := range []context.Context{f.a, f.b} {
				require.NoError(t, runTab(tab, evaluateScript(sharedLookActionElements, nil)))
			}
			f.panelSwitch(t, f.bID, f.bURL)
			args, witness, before, after := f.sharedLookAction(t, tool, file)
			require.Equal(t, before, witness(), "the witness starts in its neutral state")
			out := f.agent(t, tool, args)
			assert.Equal(t, before, witness(), "the refused action did not land in B")
			assert.Equal(t, f.aURL, sharedTargetAddress(t, f.a), "A was not navigated by the refused action")
			requireSharedLookRefusal(t, tool, f.bURL, out)
			if !out.IsError {
				return // The old action already ran and its effect proved RED.
			}
			sharedSuccessfulResult(t, f.agent(t, "browser_get_text", map[string]any{"selector": "#clicks"}))
			sharedSuccessfulResult(t, f.agent(t, tool, args))
			assert.Equal(t, after, witness(), "the same arguments really can change the page once the agent has looked")
		})
	}
}

const sharedLookActionElements = `(() => {
  document.body.insertAdjacentHTML('beforeend', '<select id="choices"><option>One</option><option>Two</option></select><input type="file" id="attachment"><button id="hover">Hover here</button>');
  document.querySelector('#hover').onmouseenter = () => { document.querySelector('#clicks').value = 'hovered'; };
})()`

func (f sharedLookFixture) sharedLookAction(t *testing.T, tool, file string) (args map[string]any, witness func() string, before, after string) {
	t.Helper()
	value := func(js string) func() string {
		return func() string {
			var v string
			require.NoError(t, runTab(f.b, evaluateScript(js, &v)))
			return v
		}
	}
	switch tool {
	case "browser_navigate":
		goTo := a16PageServer(t).serveAt(t, "/navigation-target", sharedTypingPage)
		return map[string]any{"url": goTo}, value("location.href"), f.bURL, goTo
	case "browser_type":
		return map[string]any{"selector": "#agent", "text": "test text"}, value("document.querySelector('#agent').value"), "", "test text"
	case "browser_press_key":
		return map[string]any{"selector": "#agent", "key": "a"}, value("document.querySelector('#agent').value"), "", "a"
	case "browser_select_option":
		return map[string]any{"selector": "#choices", "label": "Two"}, value("document.querySelector('#choices').value"), "One", "Two"
	case "browser_upload_file":
		return map[string]any{"selector": "#attachment", "path": file}, value("String(document.querySelector('#attachment').files.length)"), "0", "1"
	case "browser_hover":
		return map[string]any{"selector": "#hover"}, value("document.querySelector('#clicks').value"), "0", "hovered"
	case "browser_evaluate":
		return map[string]any{"js": "document.querySelector('#clicks').value = 'evaluated'"}, value("document.querySelector('#clicks').value"), "0", "evaluated"
	case "browser_login":
		// Inspect the page directly: asking a browser tool would itself be a look.
		require.NoError(t, runTab(f.b, evaluateScript(`localStorage.setItem('test-session', 'present')`, nil)))
		return map[string]any{"action": "clear"}, value("localStorage.getItem('test-session') ?? 'cleared'"), "present", "cleared"
	default:
		t.Fatalf("no action fixture for %q", tool)
		return nil, nil, "", ""
	}
}
