package browser

// actionable_outside_actions_e2e_test.go — issue #2554, which actions are refused
// for an element outside the visible part. The rule is the Chief Architect's
// answer to the issue: only actions that need a spot on the screen are refused.
// A key, a value or a choice reaches an element wherever it is. A click, also the
// one that switches a tick box or opens a file picker, needs a spot. A box that is
// already as wanted gets no click, so it needs none. What covers an element is a
// separate rule, and stays as it was for typing.
//
// Helpers are those of actionable_outside_e2e_test.go. What arrived is read from
// the page.
//
// Gated by skipIfNoBrowser like the rest of the package's E2E suites.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// ownWidgetHint is the part of the refusal that the answer fixes word for word.
const ownWidgetHint = "If the page draws its own box or button for it, click that or its label."

// actionsFixtureHTML: every parked element is left of the window, where no
// scrolling reaches it. skip is a "skip to content" link.
const actionsFixtureHTML = `<!doctype html><html><head><style>
  body { margin: 0; height: 2600px; }
  .at { position: absolute; width: 180px; height: 30px; margin: 0; }
  .parked { left: -9999px; }
</style></head><body>
  <a class="at parked" id="skip" href="#content" style="top:20px">Skip to content</a>
  <input class="at parked" id="field" style="top:60px">
  <input class="at parked" id="date" type="date" style="top:100px">
  <input class="at parked" id="tick" type="checkbox" style="top:140px">
  <input class="at parked" id="radio" type="radio" name="r" style="top:180px">
  <select class="at parked" id="pick" style="top:220px">
    <option value="one">One</option><option value="two">Two</option>
  </select>
  <button class="at parked" id="parked-button" style="top:260px">Parked</button>
  <button class="at parked" id="parked-picker" style="top:300px" onclick="document.getElementById('file').click()">Attach elsewhere</button>
  <button class="at" id="shown-picker" style="left:20px;top:340px" onclick="document.getElementById('file').click()">Attach</button>
  <input class="at parked" id="ticked" type="checkbox" checked style="top:380px">
  <input class="at parked" id="chosen" type="radio" name="s" checked style="top:420px">
  <input id="file" type="file" style="display:none">
  <!-- Two embedded pages in view, each partly covered: the first beside its field,
       the second over its field. -->
  <iframe src="/inner?id=free-field" style="position:absolute;left:250px;top:450px;width:300px;height:80px;border:0"></iframe>
  <div style="position:absolute;left:450px;top:450px;width:100px;height:80px;background:#ccc"></div>
  <iframe src="/inner?id=covered-field" style="position:absolute;left:250px;top:560px;width:300px;height:80px;border:0"></iframe>
  <div id="lid" style="position:absolute;left:250px;top:560px;width:220px;height:60px;background:#ccc"></div>
  <main id="content" style="position:absolute;top:1500px">Content</main>
  <script>
    window.got = {};
    ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click', 'keydown', 'input', 'change']
      .forEach(function(type) {
        window.addEventListener(type, function(e) {
          var id = (e.target && e.target.id) || 'page';
          window.got[type] = (window.got[type] || 0) + 1;
          window.got[type + ':' + id] = (window.got[type + ':' + id] || 0) + 1;
        }, true);
      });
  </script>
</body></html>`

// actionsInnerHTML is an embedded page with one field, whose id the address gives.
// It counts into the outer page.
const actionsInnerHTML = `<!doctype html><html><body style="margin:0">
  <input style="position:absolute;left:10px;top:10px;width:180px;height:30px">
  <script>
    document.querySelector('input').id = new URLSearchParams(location.search).get('id');
    ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click', 'keydown', 'input', 'change']
      .forEach(function(type) {
        window.addEventListener(type, function(e) {
          var key = type + ':' + ((e.target && e.target.id) || 'page');
          parent.got[key] = (parent.got[key] || 0) + 1;
        }, true);
      });
  </script>
</body></html>`

// newActionsPage returns the page and a file that the upload tool may read.
func newActionsPage(t *testing.T) (outsidePage, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		body := actionsFixtureHTML
		if r.URL.Path == "/inner" {
			body = actionsInnerHTML
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	file := filepath.Join(home, "note.txt")
	require.NoError(t, os.WriteFile(file, []byte("note"), 0o600))
	registry := tools.NewToolRegistry()
	mgr, err := registerToolsForTest(t, registry, testBrowserCfg(t),
		security.NewSSRFChecker([]string{"127.0.0.1"}), true, home, true)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	return outsidePage{url: srv.URL, registry: registry, mgr: mgr}, file
}

func assertReceivedNothing(t *testing.T, got map[string]int) {
	t.Helper()
	for _, name := range []string{"pointerdown", "mousedown", "pointerup", "mouseup", "click", "keydown", "input", "change"} {
		assert.Zero(t, got[name], "the page must receive no %s; it counted %v", name, got)
	}
}

func assertRefusedWithHint(t *testing.T, res *tools.ToolResult) {
	t.Helper()
	assertRefusedAsOutside(t, res)
	assert.Contains(t, res.ForLLM, ownWidgetHint)
}

func isChecked(t *testing.T, p outsidePage, id string) bool {
	t.Helper()
	tab, err := p.mgr.Session(testSessionID)
	require.NoError(t, err)
	var on bool
	require.NoError(t, runTab(tab, evaluateScript(`document.getElementById("`+id+`").checked`, &on)))
	return on
}

func TestOutsideActions_EnterFollowsAParkedSkipLink(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)
	tab := page.load(t)

	res := page.call(t, "browser_press_key", map[string]any{"selector": "#skip", "key": "Enter"})

	require.False(t, res.IsError, "the key must be pressed; got: %s", res.ForLLM)
	var hash string
	require.NoError(t, runTab(tab, evaluateScript(`window.location.hash`, &hash)))
	assert.Equal(t, "#content", hash, "the page must follow the link")
}

func TestOutsideActions_KeyArrivesAtAParkedField(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)
	tab := page.load(t)

	res := page.call(t, "browser_press_key", map[string]any{"selector": "#field", "key": "a"})

	require.False(t, res.IsError, "the key must be pressed; got: %s", res.ForLLM)
	assert.Equal(t, "a", valueOf(t, tab, "field"))
	got := received(t, tab)
	assert.Positive(t, got["keydown:field"], "the field must get the key; counted %v", got)
}

func TestOutsideActions_ParkedDateFieldTakesItsValue(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)
	tab := page.load(t)

	res := page.call(t, "browser_type", map[string]any{"selector": "#date", "text": "2027-03-14"})

	require.False(t, res.IsError, "the date must be filled in; got: %s", res.ForLLM)
	assert.Equal(t, "2027-03-14", valueOf(t, tab, "date"))
}

// formCall runs a form with a list in it. The form asks whether the agent may use
// browser_select_option, so the call carries an answer that permits it.
func formCall(t *testing.T, p outsidePage, fields ...any) *tools.ToolResult {
	t.Helper()
	ctx := WithToolPermission(context.Background(),
		func(string, map[string]any) ToolPermission { return ToolPermitted })
	return mustGetTool(t, p.registry, "browser_type").Execute(ctx, map[string]any{"fields": fields})
}

// A form decides for each action: the list takes its choice, the tick box needs
// a click and is refused.
func TestOutsideActions_Form(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)
	tick := map[string]any{"selector": "#tick", "checked": true}
	choose := map[string]any{"selector": "#pick", "option": "Two"}

	t.Run("checked on a parked tick box is refused", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_type", map[string]any{"fields": []any{tick}})
		assertRefusedWithHint(t, res)
		assert.False(t, isChecked(t, page, "tick"), "the box must stay as it was")
		assertReceivedNothing(t, received(t, tab))
	})
	t.Run("option on a parked list arrives", func(t *testing.T) {
		tab := page.load(t)
		res := formCall(t, page, choose)
		require.False(t, res.IsError, "choosing must succeed; got: %s", res.ForLLM)
		assert.Equal(t, "two", valueOf(t, tab, "pick"))
	})
	t.Run("one form with both", func(t *testing.T) {
		tab := page.load(t)
		res := formCall(t, page, choose, tick)
		assertRefusedWithHint(t, res)
		assert.Equal(t, "two", valueOf(t, tab, "pick"), "the choice before the refusal stays")
		assert.False(t, isChecked(t, page, "tick"), "the box must stay as it was")
		got := received(t, tab)
		assert.Zero(t, got["click"], "nothing may be clicked; counted %v", got)
		assert.Zero(t, got["input:tick"], "the box must get no input; counted %v", got)
		assert.Zero(t, got["change:tick"], "the box must get no change; counted %v", got)
	})
}

func TestOutsideActions_ParkedRadioIsRefused(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)

	for _, tc := range []struct {
		name, tool string
		args       map[string]any
	}{
		{"checked in a form", "browser_type", map[string]any{
			"fields": []any{map[string]any{"selector": "#radio", "checked": true}},
		}},
		{"click", "browser_click", map[string]any{"selector": "#radio"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := page.load(t)
			res := page.call(t, tc.tool, tc.args)
			assertRefusedWithHint(t, res)
			assert.False(t, isChecked(t, page, "radio"), "the button must stay as it was")
			assertReceivedNothing(t, received(t, tab))
		})
	}
}

func TestOutsideActions_ClickRefusalSaysWhatElseToClick(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)
	tab := page.load(t)

	res := page.call(t, "browser_click", map[string]any{"selector": "#parked-button"})

	assertRefusedWithHint(t, res)
	assertReceivedNothing(t, received(t, tab))
}

// The second row shows that the same file and the same kind of button work when
// the button is in view.
func TestOutsideActions_FilePickerClick(t *testing.T) {
	skipIfNoBrowser(t)
	page, file := newActionsPage(t)

	t.Run("parked button is refused", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_upload_file", map[string]any{"selector": "#parked-picker", "path": file})
		assertRefusedWithHint(t, res)
		assertReceivedNothing(t, received(t, tab))
	})
	t.Run("button in view attaches the file", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_upload_file", map[string]any{"selector": "#shown-picker", "path": file})
		require.False(t, res.IsError, "the upload must succeed; got: %s", res.ForLLM)
		var name string
		require.NoError(t, runTab(tab, evaluateScript(`document.getElementById('file').files[0].name`, &name)))
		assert.Equal(t, "note.txt", name)
	})
}

// A box that is already as wanted gets no click: success, nothing happens in the
// page, and no wait for it to move in. The other state needs a click.
func TestOutsideActions_BoxAlreadyAsWanted(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)

	for _, tc := range []struct {
		name, id string
		want     bool // the state that is asked for
		was      bool // the state on the page
	}{
		{"ticked box asked to be ticked", "ticked", true, true},
		{"empty box asked to be empty", "tick", false, false},
		{"chosen radio button asked to be chosen", "chosen", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := page.load(t)
			start := time.Now()
			res := page.call(t, "browser_type", map[string]any{
				"fields": []any{map[string]any{"selector": "#" + tc.id, "checked": tc.want}},
			})
			took := time.Since(start)
			require.False(t, res.IsError, "nothing has to be done, so the call succeeds; got: %s", res.ForLLM)
			assert.Less(t, took, 5*time.Second, "there is nothing to wait for")
			assert.Equal(t, tc.was, isChecked(t, page, tc.id), "the box must stay as it was")
			assertReceivedNothing(t, received(t, tab))
		})
	}

	t.Run("ticked box asked to be empty is refused", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_type", map[string]any{
			"fields": []any{map[string]any{"selector": "#ticked", "checked": false}},
		})
		assertRefusedWithHint(t, res)
		assert.True(t, isChecked(t, page, "ticked"), "the box must stay ticked")
		assertReceivedNothing(t, received(t, tab))
	})
}

// Typing needs no spot, but what lies over the field still counts, also when it is
// in the page around an embedded one.
func TestOutsideActions_TypeInAPartlyCoveredFrame(t *testing.T) {
	skipIfNoBrowser(t)
	page, _ := newActionsPage(t)

	inner := func(t *testing.T, tab context.Context, id string) string {
		t.Helper()
		var v string
		require.NoError(t, runTab(tab, evaluateScript(
			`Array.from(document.querySelectorAll('iframe'))`+
				`.map(function(f) { return f.contentDocument.getElementById("`+id+`"); })`+
				`.find(Boolean).value`, &v)))
		return v
	}

	t.Run("covered beside the field: the text arrives", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_type", map[string]any{"selector": "#free-field", "text": "abc"})
		require.False(t, res.IsError, "typing must succeed; got: %s", res.ForLLM)
		assert.Equal(t, "abc", inner(t, tab, "free-field"))
		got := received(t, tab)
		assert.Positive(t, got["input:free-field"], "the field must get the input; counted %v", got)
	})
	t.Run("covered over the field: refused", func(t *testing.T) {
		tab := page.load(t)
		res := page.call(t, "browser_type", map[string]any{"selector": "#covered-field", "text": "abc"})
		assert.True(t, res.IsError, "the call must be refused; the agent was told: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "covered by")
		assert.Empty(t, inner(t, tab, "covered-field"))
		got := received(t, tab)
		assert.Zero(t, got["input:covered-field"], "the field must get no input; counted %v", got)
		assert.Zero(t, got["keydown:covered-field"], "the field must get no key; counted %v", got)
	})
}
