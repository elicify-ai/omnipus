package browser

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// §17.16: tab A becoming current again does not undo the release that
// was owed when it was left. Its next physical hold is a different press.
func TestSharedAwayAndBackReleasesOnlyTheOriginalHold(t *testing.T) {
	for _, tc := range []struct {
		name, upKind, downEvent, upEvent string
		press                            func(*testing.T, sharedLookFixture) LiveInput
	}{
		{"key", "key_up", "keydown:ShiftLeft", "keyup:ShiftLeft", func(_ *testing.T, _ sharedLookFixture) LiveInput {
			return LiveInput{Kind: "key_down", Key: "Shift", Code: "ShiftLeft", KeyCode: 16}
		}},
		{"button", "mouse_up", "mousedown:0:1", "mouseup:0:0", func(t *testing.T, f sharedLookFixture) LiveInput {
			p := spotOn(t, f.a, "start").own
			return LiveInput{Kind: "mouse_down", Button: "left", X: p.X, Y: p.Y, HasXY: true}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const viewer = "person"
			f := newSharedLookFixture(t)
			old, other := tabInputPageEvents(t, f.a, f.b)
			input := f.w.mgr.Live()
			press := inputForSeenTab(t, tc.press(t, f), f.aID)
			require.NoError(t, input.Input(f.sid, viewer, press))
			require.ElementsMatch(t, []string{tc.downEvent}, onlySharedHoldEvents(old()), "the first press reached A")

			leave, err := input.view(f.sid).enterInput(context.Background(), viewer)
			require.NoError(t, err)
			unlock := sync.OnceFunc(leave)
			defer unlock()
			f.panelSwitch(t, f.bID, f.bURL)
			f.panelSwitch(t, f.aID, f.aURL)
			require.Equal(t, []string{tc.downEvent}, onlySharedHoldEvents(old()), "cleanup cannot run while the input gate is held")
			unlock()

			wantAfterNextPress := []string{tc.downEvent, tc.upEvent, tc.downEvent}
			require.Eventually(t, func() bool { return len(onlySharedHoldEvents(old())) >= 2 }, 4*time.Second, 10*time.Millisecond, "the owed release must still reach A after the switch back")
			require.Equal(t, wantAfterNextPress[:2], onlySharedHoldEvents(old()))
			require.NoError(t, input.Input(f.sid, viewer, press))
			require.Equal(t, wantAfterNextPress, onlySharedHoldEvents(old()), "the new press is still down")

			press.Kind = tc.upKind
			require.NoError(t, input.Input(f.sid, viewer, press))
			assert.Equal(t, []string{tc.downEvent, tc.upEvent, tc.downEvent, tc.upEvent}, onlySharedHoldEvents(old()), "only the explicit release ends the new hold")
			assert.Empty(t, onlySharedHoldEvents(other()), "B got neither press nor release")
		})
	}
}

func onlySharedHoldEvents(events []string) []string {
	var holds []string
	for _, event := range events {
		if len(event) >= len("move:") && event[:len("move:")] == "move:" {
			continue
		}
		holds = append(holds, event)
	}
	return holds
}
