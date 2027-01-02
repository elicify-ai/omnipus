// browser_ws_input_test.go: tests for translate socket input events (keys, pointer, scroll) into browser commands.

package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

// --- moved from browser_ws.go tests 2026-09-15 ---

// ---------------------------------------------------------------------------
// Input mapping parity (wave-plan W2-A item 4)
// ---------------------------------------------------------------------------

func TestBrowserInputFrameToLiveInput_TableParity(t *testing.T) {
	f64 := func(v float64) *float64 { return &v }
	str := func(v string) *string { return &v }
	i := func(v int) *int { return &v }

	cases := []struct {
		name  string
		frame generated.BrowserInputFrame
		want  browser.LiveInput
	}{
		{
			name:  "mouse_move with coords",
			frame: generated.BrowserInputFrame{Kind: "mouse_move", TabId: "fixture-move", X: f64(12.5), Y: f64(30)},
			want:  browser.LiveInput{Kind: "mouse_move", TabID: "fixture-move", X: 12.5, Y: 30, HasXY: true},
		},
		{
			name:  "mouse_down with button",
			frame: generated.BrowserInputFrame{Kind: "mouse_down", TabId: "fixture-press", X: f64(1), Y: f64(2), Button: str("left")},
			want:  browser.LiveInput{Kind: "mouse_down", TabID: "fixture-press", X: 1, Y: 2, HasXY: true, Button: "left"},
		},
		{
			name:  "wheel with deltas, no coords",
			frame: generated.BrowserInputFrame{Kind: "wheel", TabId: "fixture-wheel", DeltaX: f64(-5), DeltaY: f64(10)},
			want:  browser.LiveInput{Kind: "wheel", TabID: "fixture-wheel", DeltaX: -5, DeltaY: 10, HasXY: false},
		},
		{
			name: "key_down with key/code/keycode/modifiers",
			frame: generated.BrowserInputFrame{
				Kind: "key_down", TabId: "fixture-key", Key: str("Enter"), Code: str("Enter"),
				KeyCode: i(13), Modifiers: i(2),
			},
			want: browser.LiveInput{Kind: "key_down", TabID: "fixture-key", Key: "Enter", Code: "Enter", KeyCode: 13, Modifiers: 2},
		},
		{
			name:  "text",
			frame: generated.BrowserInputFrame{Kind: "text", TabId: "fixture-text", Text: str("hello")},
			want:  browser.LiveInput{Kind: "text", TabID: "fixture-text", Text: "hello"},
		},
		{
			name:  "navigate with url, no coords",
			frame: generated.BrowserInputFrame{Kind: "navigate", TabId: "fixture-address", Url: str("https://example.com")},
			want:  browser.LiveInput{Kind: "navigate", TabID: "fixture-address", URL: "https://example.com"},
		},
		{
			name:  "coordinate omitted entirely (HasXY must stay false, not silently 0,0)",
			frame: generated.BrowserInputFrame{Kind: "mouse_up", TabId: "fixture-release"},
			want:  browser.LiveInput{Kind: "mouse_up", TabID: "fixture-release", HasXY: false},
		},
		{
			name:  "explicit 0,0 coordinates ARE HasXY=true (distinguishable from omitted)",
			frame: generated.BrowserInputFrame{Kind: "mouse_move", TabId: "fixture-origin", X: f64(0), Y: f64(0)},
			want:  browser.LiveInput{Kind: "mouse_move", TabID: "fixture-origin", X: 0, Y: 0, HasXY: true},
		},
		{
			// Root-cause doc Fault 3
			// (docs/internal/browser-viewport-input-rootcause-2026-07-31.md):
			// capture_width/capture_height carry the intrinsic pixel size of
			// the capture frame the client mapped x/y into, so
			// dispatchInput can rescale into the tab's real CSS viewport.
			name: "mouse_move with capture_width/capture_height set",
			frame: generated.BrowserInputFrame{
				Kind: "mouse_move", TabId: "fixture-capture", X: f64(100), Y: f64(79),
				CaptureWidth: f64(319), CaptureHeight: f64(158),
			},
			want: browser.LiveInput{
				Kind: "mouse_move", TabID: "fixture-capture", X: 100, Y: 79, HasXY: true,
				CaptureWidth: 319, CaptureHeight: 158,
			},
		},
		{
			// This tests conversion only: absent geometry stays absent (zero)
			// when converting a frame. It is not a valid pointer on the
			// dedicated input channel, whose admission is checked separately.
			name:  "mouse_down with capture_width/capture_height omitted",
			frame: generated.BrowserInputFrame{Kind: "mouse_down", TabId: "fixture-no-geometry", X: f64(5), Y: f64(6), Button: str("left")},
			want: browser.LiveInput{
				Kind: "mouse_down", TabID: "fixture-no-geometry", X: 5, Y: 6, HasXY: true, Button: "left",
				CaptureWidth: 0, CaptureHeight: 0,
			},
		},
		{
			// NoTabID documents "-" as the marker for input that names no tab.
			name:  "missing tab_id uses no-tab marker",
			frame: generated.BrowserInputFrame{Kind: "mouse_up"},
			want:  browser.LiveInput{Kind: "mouse_up", TabID: "-"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := browserInputFrameToLiveInput(tc.frame)
			require.Equal(t, tc.want, got)
		})
	}
}
