package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §16.3: a real hold is ended in A during the switch. Old release packets
// must neither start an event in B nor produce a reportable input error.
func TestSharedTabSwitchReleasesKeyAndButtonOnlyOnTheOriginalPage(t *testing.T) {
	f := newSharedLookFixture(t)
	old, current := tabInputPageEvents(t, f.a, f.b)
	p := spotOn(t, f.a, "start").own
	pointer := LiveInput{Kind: "mouse_down", Button: "left", X: p.X, Y: p.Y, HasXY: true}
	shift := LiveInput{Kind: "key_down", Key: "Shift", Code: "ShiftLeft", KeyCode: 16}
	input := f.w.mgr.Live()
	require.NoError(t, input.Input(f.sid, "person", inputForSeenTab(t, shift, f.aID)))
	require.NoError(t, input.Input(f.sid, "person", inputForSeenTab(t, pointer, f.aID)))
	require.Equal(t, []string{"keydown:ShiftLeft", "mousedown:0:1"}, old(), "Chrome saw both real holds in A before the switch")

	f.panelSwitch(t, f.bID, f.bURL)
	wantA := []string{"keydown:ShiftLeft", "mousedown:0:1", "keyup:ShiftLeft", "mouseup:0:0"}
	assert.ElementsMatch(t, wantA, old(), "the switch releases both original inputs in A, before any late packets")
	assert.Empty(t, current(), "bringing B forward must not send it a release")

	shift.Kind, pointer.Kind = "key_up", "mouse_up"
	for _, release := range []LiveInput{shift, pointer} {
		err := input.Input(f.sid, "person", inputForSeenTab(t, release, f.aID))
		assert.True(t, err == nil || IsBenignLiveInputError(err), "late %s must not be reported as an input failure: %v", release.Kind, err)
	}
	assert.ElementsMatch(t, wantA, old(), "the late packets must not release an already released input again")
	assert.Empty(t, current(), "neither late packet sends input to B")
}

// §16.4: an id mismatch alone must never leave a key pressed on a tab
// that is still open and has not lost its foreground since the press.
func TestSharedTabKeyReleaseWorksWithAStaleOrMissingTabID(t *testing.T) {
	for _, source := range []string{"other tab", "unknown", "legacy packet"} {
		t.Run(source, func(t *testing.T) {
			f := newSharedLookFixture(t)
			old, other := tabInputPageEvents(t, f.a, f.b)
			input := f.w.mgr.Live()
			press := LiveInput{Kind: "key_down", Key: "Shift", Code: "ShiftLeft", KeyCode: 16}
			require.NoError(t, input.Input(f.sid, "person", inputForSeenTab(t, press, f.aID)))
			require.Equal(t, []string{"keydown:ShiftLeft"}, old(), "the key is held on A while A stays in front")
			late := map[string]string{"other tab": f.bID, "unknown": "unlisted-test-tab", "legacy packet": "-"}[source]
			press.Kind = "key_up"
			require.NoError(t, input.Input(f.sid, "person", inputForSeenTab(t, press, late)), "the release must clear the held key on A, regardless of its id")
			require.Equal(t, []string{"keydown:ShiftLeft", "keyup:ShiftLeft"}, old(), "the release really reaches A")
			require.Empty(t, other(), "the other tab never receives the release")
		})
	}
}

func tabInputPageEvents(t *testing.T, a, b context.Context) (func() []string, func() []string) {
	t.Helper()
	return watchTabInputEvents(t, a), watchTabInputEvents(t, b)
}

func watchTabInputEvents(t *testing.T, tab context.Context) func() []string {
	t.Helper()
	const script = `(() => {
  const seen = window.tabInputEvents = [];
  for (const name of ['keydown', 'keyup'])
    document.addEventListener(name, e => seen.push(name + ':' + e.code), true);
  for (const name of ['mousedown', 'mouseup'])
    document.addEventListener(name, e => seen.push(name + ':' + e.button + ':' + e.buttons), true);
  document.addEventListener('mousemove', e => seen.push('move:' + e.clientX + ':' + e.clientY), true);
})()`
	require.NoError(t, runTab(tab, evaluateScript(script, nil)))
	return func() []string {
		t.Helper()
		var events []string
		require.NoError(t, runTab(tab, evaluateScript("window.tabInputEvents", &events)))
		return events
	}
}

// §16.5: the current movement must still arrive after the refused old one.
// This is the browser-return and DOM witness; the panel socket is not mocked.
func TestSharedStaleMovementDoesNotReachEitherPage(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	old, current := tabInputPageEvents(t, f.a, f.b)
	input := f.w.mgr.Live()
	stale := LiveInput{Kind: "mouse_move", X: 30, Y: 15, HasXY: true}
	err := input.Input(f.sid, "person", inputForSeenTab(t, stale, f.aID))
	assert.True(t, err == nil || IsBenignLiveInputError(err), "mouse movement for the old tab must be silent: %v", err)
	fresh := LiveInput{Kind: "mouse_move", X: 65, Y: 35, HasXY: true}
	require.NoError(t, input.Input(f.sid, "person", inputForSeenTab(t, fresh, f.bID)))
	assert.Empty(t, old(), "the old move did not reach A")
	assert.Equal(t, []string{"move:65:35"}, current(), "only the current move reaches B")
}

// Populate the existing input from a fixture member so the same source can
// also drive the baseline that predates the member. The event oracle is shared.
func inputForSeenTab(t *testing.T, in LiveInput, id string) LiveInput {
	t.Helper()
	require.NoError(t, json.Unmarshal([]byte(fmt.Sprintf(`{"TabID":%q}`, id)), &in))
	return in
}
