package browserpages

// pages_browser_check_test.go — each page's claim about what it RECORDS is
// checked with a real Chrome driving it: trusted clicks, keys, mouse drags on
// the slider, the login flow, the payment page, the loader timing, the phone
// view's touch, wheel scrolling. The recording — not the element's state —
// is what every parity scenario asserts on, so the recording itself is what
// these checks verify.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// boolPtr is a small helper for optional CDP booleans.
func boolPtr(b bool) *bool { return &b }

// dispatchMouse sends one raw mouse event through CDP, producing trusted
// events in the page. Buttons is 1 (left) so moves between press and release
// carry the pressed button.
func dispatchMouse(ctx context.Context, typ input.DispatchMouseEventType, x, y float64, btn input.MouseButton, clicks int) error {
	_, err := chromedp.Run(ctx, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		_, err := cdp.Call(ctx, t, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: typ, X: x, Y: y, Button: btn, ClickCount: int64(clicks), Buttons: 1,
		})
		return err
	}))
	return err
}

// clickAtXY performs a trusted left click at viewport coordinates.
func clickAtXY(ctx context.Context, t *testing.T, x, y float64) {
	t.Helper()
	require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMousePressed, x, y, input.MouseButtonLeft, 1))
	require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMouseReleased, x, y, input.MouseButtonLeft, 1))
}

// dispatchWheel wheels at the viewport point. Chrome 151 requires BOTH
// deltas on a mouseWheel event; the typed params struct omits deltaX=0
// (omitzero), so the JSON goes out as an explicit map with both keys.
func dispatchWheel(ctx context.Context, x, y, deltaY float64) error {
	_, err := chromedp.Run(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		_, err := cdp.Call(ctx, tg,
			cdp.Command[map[string]any, cdp.Empty]{Method: input.CommandDispatchMouseEvent},
			map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": 0, "deltaY": deltaY})
		return err
	}))
	return err
}

// dragMouse presses at from, moves in steps, releases at to — trusted mouse
// events (mouse-driven widgets like the slider follow these).
func dragMouse(ctx context.Context, t *testing.T, fromX, fromY, toX, toY float64) {
	t.Helper()
	require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMousePressed, fromX, fromY, input.MouseButtonLeft, 1))
	steps := 8
	for i := 1; i <= steps; i++ {
		x := fromX + (toX-fromX)*float64(i)/float64(steps)
		y := fromY + (toY-fromY)*float64(i)/float64(steps)
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMouseMoved, x, y, input.MouseButtonNone, 0))
	}
	require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMouseReleased, toX, toY, input.MouseButtonLeft, 1))
}

// boxRect is an element's viewport box as Evaluate returns it.
type boxRect struct {
	X, Y, W, H float64
}

// rectOf returns the viewport position and size of a selector's box.
func rectOf(ctx context.Context, t *testing.T, sel string) (x, y, w, h float64) {
	t.Helper()
	js := fmt.Sprintf(`(() => { const r = document.querySelector(%q).getBoundingClientRect();
		return { X: r.x, Y: r.y, W: r.width, H: r.height }; })()`, sel)
	m, err := chromedp.Run(ctx, chromedp.Evaluate[boxRect](js))
	require.NoError(t, err)
	return m.X, m.Y, m.W, m.H
}

// TestPages_Clicks_Browser drives /clicks with trusted events: a left click,
// a double click, a right click opening the page's own "Rename" menu and a
// click on the canvas — and asserts the RECORDING shows each, with Chrome's
// trusted mark (S-004.x's oracles are these records).
func TestPages_Clicks_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/clicks")),
			chromedp.WaitVisible("#item"),
		))
		x, y, w, h := rectOf(ctx, t, "#item")
		clickAtXY(ctx, t, x+w/2, y+h/2)

		// The second press of a double click: clickCount=2 makes Chrome emit
		// click and dblclick. The full two-single-click sequence is checked by
		// the tool's S-004.1 parity test; here we check the page's recorder.
		ox, oy, ow, oh := rectOf(ctx, t, "#open")
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMousePressed, ox+ow/2, oy+oh/2, input.MouseButtonLeft, 2))
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMouseReleased, ox+ow/2, oy+oh/2, input.MouseButtonLeft, 2))

		// Right click on the item opens the page's own menu.
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMousePressed, x+w/2, y+h/2, input.MouseButtonRight, 1))
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMouseReleased, x+w/2, y+h/2, input.MouseButtonRight, 1))
		require.NoError(t, chromedp.Do(ctx, chromedp.WaitVisible("#ctx-menu")))

		// Canvas at its own (30,40): click there and the page prints "30,40".
		mx, my, _, _ := rectOf(ctx, t, "#map")
		// getBoundingClientRect includes the fixture's 1 px canvas border;
		// offsetX/offsetY (what the canvas prints) start inside that border.
		clickAtXY(ctx, t, mx+1+30, my+1+40)
		out, err := chromedp.Run(ctx, chromedp.Text("#map-out", chromedp.NodeVisible))
		require.NoError(t, err)
		require.Equal(t, "30,40", out, "the canvas prints the clicked point (S-004.4)")

		// Four click records: item-left, Open-left, item-right (contextmenu),
		// and canvas-left (bubbles to the document). dblclick is a separate kind.
		require.Eventually(t, func() bool {
			return len(srv.Of("click")) == 4 && len(srv.Of("dblclick")) == 1 &&
				len(srv.Of("context-menu")) == 1 && len(srv.Of("map-click")) == 1
		}, 5*time.Second, 100*time.Millisecond, "all four clicks and each separate click kind recorded")
		clicks, dbls, menus, maps := srv.Of("click"), srv.Of("dblclick"), srv.Of("context-menu"), srv.Of("map-click")
		require.Len(t, clicks, 4, "item-left, Open-left, item-right and canvas-left recorded")
		// HTTP arrival order is not dispatch order; the page supplies seq.
		sort.Slice(clicks, func(i, j int) bool { return clicks[i].Num("seq") < clicks[j].Num("seq") })
		clicked := make([]string, 0, len(clicks))
		for _, click := range clicks {
			clicked = append(clicked, click.Str("id")+":"+click.Str("button"))
			require.True(t, click.Bool("trusted"), "the %s click came from a trusted event", click.Str("id"))
		}
		require.Equal(t, []string{"item:left", "open:left", "item:right", "map:left"}, clicked)
		require.Len(t, dbls, 1, "the double click was recorded (S-004.1)")
		require.Len(t, menus, 1, "the page's own context menu opened (S-004.2)")
		require.True(t, menus[0].Bool("opened"))
		require.Len(t, maps, 1, "the canvas click was recorded")
		require.InDelta(t, 30, maps[0].Num("x"), 1, "map x within 1 px (S-004.4)")
		require.InDelta(t, 40, maps[0].Num("y"), 1, "map y within 1 px (S-004.4)")
	})
}

// TestPages_Keys_Browser types into /keys' field with trusted keys, presses
// Escape outside the fields and asserts the key and edit records (S-006.x).
func TestPages_Keys_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/keys")),
			chromedp.WaitVisible("#in"),
		))
		// Start empty without emitting setup events: SetValue dispatches its
		// own untrusted input/change pair, unrelated to the keys under test.
		empty, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.getElementById('in').value = ''`))
		require.NoError(t, err)
		require.Empty(t, empty, "the fixture starts empty before trusted typing")
		require.NoError(t, chromedp.Do(ctx, chromedp.SendKeys("#in", "x")))
		firstValue, err := chromedp.Run(ctx, chromedp.Value("#in"))
		require.NoError(t, err)
		require.Equal(t, "x", firstValue, "the first typed character is in the field")
		require.NoError(t, chromedp.Do(ctx, chromedp.SendKeys("#in", "y")))
		value, err := chromedp.Run(ctx, chromedp.Value("#in"))
		require.NoError(t, err)
		require.Equal(t, "xy", value, "both typed characters are in the field")
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Click("#esc-box"),  // leaves the input; the div is not focusable
			chromedp.KeyEvent("\u001b"), // Escape goes to the page, without focusing the div
		))
		hidden, err := chromedp.Run(ctx, chromedp.Evaluate[bool](
			`document.getElementById('esc-box').style.display === 'none'`))
		require.NoError(t, err)
		require.True(t, hidden, "Escape closed the box")

		require.Eventually(t, func() bool {
			return len(srv.Of("edit")) == 5 && len(srv.Of("key")) == 6 && len(srv.Of("escape")) == 1
		}, 5*time.Second, 100*time.Millisecond, "both edit pairs, change, keys and Escape reach the recorder")
		edits, keys, escapes := srv.Of("edit"), srv.Of("key"), srv.Of("escape")
		require.Len(t, edits, 5, "two beforeinput/input pairs and change when the field is left")
		sort.Slice(edits, func(i, j int) bool { return edits[i].Num("seq") < edits[j].Num("seq") })
		editTypes := make([]string, 0, len(edits))
		for _, edit := range edits {
			editTypes = append(editTypes, edit.Str("type"))
			require.Equal(t, "in", edit.Str("target"), "the edit belongs to the typed field")
			require.True(t, edit.Bool("trusted"), "the %s edit came from a trusted event", edit.Str("type"))
		}
		require.Equal(t, []string{"beforeinput", "input", "beforeinput", "input", "change"}, editTypes,
			"both typed characters were recorded through the page's edit records")
		require.Len(t, keys, 6, "keydown and keyup for x, y and Escape")
		sort.Slice(keys, func(i, j int) bool { return keys[i].Num("seq") < keys[j].Num("seq") })
		keyNames := make([]string, 0, len(keys))
		for _, key := range keys {
			keyNames = append(keyNames, key.Str("type")+":"+key.Str("key"))
			require.True(t, key.Bool("trusted"))
		}
		require.Equal(t, []string{"keydown:x", "keyup:x", "keydown:y", "keyup:y", "keydown:Escape", "keyup:Escape"}, keyNames,
			"the key events name the keys in dispatch order")
		require.Len(t, escapes, 1, "the Escape was recorded")
		require.True(t, escapes[0].Bool("trusted"))
	})
}

// TestPages_Board_Browser drags the slider with trusted mouse events and
// asserts the recorded value; the HTML5 drag of the card is driven with the
// page's own events from within the page (the parity test S-005.1 proves the
// TOOL produces a real drag; here the page's recording is what is checked).
func TestPages_Board_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/board")),
			chromedp.WaitVisible("#slider-handle"),
		))
		hx, hy, hw, hh := rectOf(ctx, t, "#slider-handle")
		tx, _, tw, _ := rectOf(ctx, t, "#slider-track")
		// 70% along the track, not 70% beyond the handle's centre.
		dragMouse(ctx, t, hx+hw/2, hy+hh/2, tx+tw*0.7, hy+hh/2)
		val, err := chromedp.Run(ctx, chromedp.Text("#slider-val"))
		require.NoError(t, err)
		v := 0
		fmt.Sscanf(val, "%d", &v)
		require.GreaterOrEqual(t, v, 68, "the slider follows the mouse (S-005.2: 68 to 72)")
		require.LessOrEqual(t, v, 72, "the slider follows the mouse (S-005.2: 68 to 72)")

		// The HTML5 drag path: dispatch the drag sequence inside the page.
		_, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
			const card = document.getElementById('card');
			const done = document.getElementById('done');
			const dt = new DataTransfer();
			card.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer: dt }));
			done.dispatchEvent(new DragEvent('drop', { bubbles: true, dataTransfer: dt }));
			card.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer: dt }));
			return done.contains(card);
		})()`))
		require.NoError(t, err)
		require.Eventually(t, func() bool { return len(srv.Of("drag")) == 1 && len(srv.Of("slider")) == 1 },
			5*time.Second, 100*time.Millisecond, "the card move and slider release were recorded")
		drags := srv.Of("drag")
		require.Equal(t, "done", drags[0].Str("to"))
		require.Equal(t, "Buy milk", drags[0].Str("card"))
		sliders := srv.Of("slider")
		require.Len(t, sliders, 1, "the slider release was recorded")
		require.GreaterOrEqual(t, int(sliders[0].Num("value")), 68)
		require.LessOrEqual(t, int(sliders[0].Num("value")), 72)
		require.True(t, sliders[0].Bool("trusted"), "the slider drag came from trusted mouse events")
	})
}

// TestPages_Upload_Browser sets files on /upload's fields (the page's own
// change path) and asserts the print and the record; with ?auto the file is
// POSTed and the server records what it actually received — 2,048 bytes,
// the size of the spec's cat.png.
func TestPages_Upload_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/upload?auto")),
			chromedp.WaitVisible("#photo"),
		))
		_, err := chromedp.Run(ctx, chromedp.Evaluate[int](`(() => {
			const dt = new DataTransfer();
			dt.items.add(new File(['x'.repeat(2048)], 'cat.png'));
			const input = document.getElementById('photo');
			input.files = dt.files;
			input.dispatchEvent(new Event('change', { bubbles: true }));
			return input.files.length;
		})()`))
		require.NoError(t, err)
		// The ?auto POST is on its way; give it a moment and read the page's
		// own print of names and sizes.
		var picked string
		require.Eventually(t, func() bool {
			var err error
			picked, err = chromedp.Run(ctx, chromedp.Text("#picked"))
			return err == nil && picked == "cat.png 2048"
		}, 5*time.Second, 100*time.Millisecond, "the page prints name and size")

		require.Eventually(t, func() bool {
			return len(srv.Of("file-chosen")) == 1
		}, 5*time.Second, 100*time.Millisecond, "the change was recorded")
		chosen := srv.Of("file-chosen")
		files, _ := chosen[0].Det["files"].([]any)
		require.Len(t, files, 1)
		f0, _ := files[0].(map[string]any)
		require.Equal(t, "cat.png", f0["name"])
		require.Equal(t, float64(2048), f0["size"], "the size the page reports is 2,048")

		// With ?auto the file was POSTed at once and the server received it.
		require.Eventually(t, func() bool {
			return len(srv.UploadsReceived()) == 1
		}, 5*time.Second, 100*time.Millisecond, "the ?auto POST arrived at the server")
		got := srv.UploadsReceived()
		require.Len(t, got, 1)
		require.Equal(t, "cat.png", got[0]["name"])
		require.EqualValues(t, 2048, got[0]["bytes"], "the server received 2,048 bytes (S-001.10)")
	})
}

// TestPages_Form_Browser fills /form with trusted keys, checks the phone
// reformat the page performs, submits with a trusted click and asserts the
// server-side record of the posted values (S-020.1/S-020.2).
func TestPages_Form_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/form")),
			chromedp.WaitVisible("#f-name"),
			chromedp.SendKeys("#f-name", "Anna Nowak"),
			chromedp.SendKeys("#f-email", "anna@example.com"),
			chromedp.Click("#f-phone"),
			chromedp.SendKeys("#f-phone", "+48500100200"), // S-020.2's exact input
		))
		phone, err := chromedp.Run(ctx, chromedp.Value("#f-phone"))
		require.NoError(t, err)
		require.Equal(t, "+48 500 100 200", phone, "the page reformats the phone (S-020.2)")

		// Choose the country and agree, then send with a real click.
		_, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
			const c = document.getElementById('f-country');
			c.value = 'Poland';
			c.dispatchEvent(new Event('change', { bubbles: true }));
			document.getElementById('f-agree').click();
			return true;
		})()`))
		require.NoError(t, err)
		require.NoError(t, chromedp.Do(ctx, chromedp.Click("#send")))
		require.Eventually(t, func() bool {
			return len(srv.Of("form")) == 1
		}, 5*time.Second, 100*time.Millisecond, "the submit arrives")

		forms := srv.Of("form")
		values, _ := forms[0].Det["values"].(map[string]any)
		require.Equal(t, "Anna Nowak", values["name"])
		require.Equal(t, "+48 500 100 200", values["phone"], "the posted phone is the reformatted one")
		require.Equal(t, "Poland", values["country"])
		require.Equal(t, "yes", values["agree"])

		// The form POST and the change recorder are separate requests.
		require.Eventually(t, func() bool {
			for _, c := range srv.Of("change") {
				if c.Str("id") == "f-country" && c.Str("value") == "Poland" {
					return true
				}
			}
			return false
		}, 5*time.Second, 100*time.Millisecond, "the page recorded the country's change event (S-020.5)")
	})
}

// TestPages_Login_Browser drives the whole login flow with a real Chrome and
// asserts the recorded password is EXACTLY the marker (S-024.3's oracle) and
// that /account then shows "Hello Mia" (spec /login row).
func TestPages_Login_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/login")),
			chromedp.WaitVisible("#username"),
			chromedp.SendKeys("#username", LoginUser),
			chromedp.SendKeys("#password", LoginPassword),
			chromedp.Click("#signin"),
			chromedp.WaitVisible("#signed-in"),
		))
		logins := srv.Of("login")
		require.Len(t, logins, 1)
		require.Equal(t, LoginUser, logins[0].Str("username"))
		require.Equal(t, LoginPassword, logins[0].Str("password"),
			"the login POST carried the exact password (S-024.3's server-side oracle)")
		require.True(t, logins[0].Bool("ok"))

		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/account")),
			chromedp.WaitVisible("#greeting"),
		))
		require.Eventually(t, func() bool {
			g, err := chromedp.Run(ctx, chromedp.Text("#greeting"))
			return err == nil && g == "Hello Mia"
		}, 5*time.Second, 100*time.Millisecond, "/account shows \"Hello Mia\" with both markers")
		require.Len(t, srv.Of("account-check"), 1)
	})
}

// TestPages_Loader_Browser checks the loader's timing claim: "Loading" is
// gone after about 1 s and the record says so; "Stuck" stays (S-008.x).
func TestPages_Loader_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		start := time.Now()
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/loader")),
			chromedp.WaitVisible("#stuck"),
		))
		require.Eventually(t, func() bool {
			hidden, err := chromedp.Run(ctx, chromedp.Evaluate[bool](
				`document.getElementById('loading').style.display === 'none'`))
			return err == nil && hidden
		}, 3*time.Second, 100*time.Millisecond, "\"Loading\" disappears (S-008.1: after 1 to 1.5 s)")
		elapsed := time.Since(start)
		require.GreaterOrEqual(t, elapsed, 900*time.Millisecond, "\"Loading\" must not vanish before ~1 s")
		require.LessOrEqual(t, elapsed, 2500*time.Millisecond, "\"Loading\" vanishes near 1 s")
		require.Eventually(t, func() bool { return len(srv.Of("loading-gone")) == 1 },
			3*time.Second, 100*time.Millisecond, "the disappearance reaches the asynchronous recorder")
		require.Len(t, srv.Of("loading-gone"), 1, "the disappearance is recorded")
		stuckVisible, err := chromedp.Run(ctx, chromedp.Evaluate[bool](
			`document.getElementById('stuck').style.display !== 'none'`))
		require.NoError(t, err)
		require.True(t, stuckVisible, "\"Stuck\" never disappears (S-008.3)")
	})
}

// TestPages_Responsive_Browser emulates the phone view with touch, checks the
// menu button appears only there, and that a click arrives as touch
// (S-012.1, S-012.3's page-side oracle).
func TestPages_Responsive_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/responsive")),
			chromedp.WaitVisible("#w"),
		))
		visible, err := chromedp.Run(ctx, chromedp.Evaluate[bool](
			`getComputedStyle(document.getElementById('menu-btn')).display !== 'none'`))
		require.NoError(t, err)
		require.False(t, visible, "the menu button is hidden at the default width (only under 600)")

		require.NoError(t, chromedp.Do(ctx,
			chromedp.EmulateViewport(390, 844),
			chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
				_, touchErr := cdp.Call(ctx, tg, emulation.SetTouchEmulationEnabled,
					emulation.SetTouchEmulationEnabledParams{Enabled: true, MaxTouchPoints: 5})
				return touchErr
			}),
			chromedp.Navigate(srv.MainURL("/responsive")),
		))
		// A reload inside the emulated view picks the new metrics up cleanly.
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Reload(),
			// Plain searches also find "#menu-btn" in the page's CSS text.
			chromedp.WaitVisible(chromedp.CSS("#menu-btn")),
		))
		width, err := chromedp.Run(ctx, chromedp.Text("#w"))
		require.NoError(t, err)
		w := 0
		fmt.Sscanf(width, "%d", &w)
		require.Less(t, w, 600, "the page reports the phone width (S-012.1)")
		touch, err := chromedp.Run(ctx, chromedp.Text("#touch"))
		require.NoError(t, err)
		require.Equal(t, "yes", touch, "the page reports touch (S-012.1)")

		x, y, ww, hh := rectOf(ctx, t, "#menu-btn")
		// A genuine touch sequence, not Chrome's mouse-to-touch conversion.
		require.NoError(t, chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			for _, event := range []input.DispatchTouchEventParams{
				{Type: input.DispatchTouchEventTypeTouchStart, TouchPoints: []*input.TouchPoint{{X: x + ww/2, Y: y + hh/2}}},
				{Type: input.DispatchTouchEventTypeTouchEnd, TouchPoints: []*input.TouchPoint{}},
			} {
				if _, err := cdp.Call(ctx, tg, input.DispatchTouchEvent, event); err != nil {
					return err
				}
			}
			return nil
		})))
		require.Eventually(t, func() bool {
			return len(srv.Of("menu-down")) == 1 && len(srv.Of("menu-click")) == 1
		}, 5*time.Second, 100*time.Millisecond, "the touch press and completed menu click were recorded")
		downs, clicks := srv.Of("menu-down"), srv.Of("menu-click")
		require.Len(t, downs, 1, "one touch press was recorded")
		require.Equal(t, "touch", downs[0].Str("pointerType"),
			"with touch on, the click is sent as a tap (S-012.3)")
		require.True(t, downs[0].Bool("trusted"))
		require.Len(t, clicks, 1, "one completed tap was recorded")
		require.Equal(t, "touch", clicks[0].Str("pointerType"))
		require.True(t, clicks[0].Bool("trusted"))
	})
}

// TestPages_CheckoutCard_Browser drives the payment page directly (the frame
// interaction itself is the parity tests' job): typing and a trusted click
// produce the card-pay record with the exact value (S-014.1's oracle).
func TestPages_CheckoutCard_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.SecondURL("/card")),
			chromedp.WaitVisible("#card-number"),
			chromedp.SendKeys("#card-number", "4111"),
			chromedp.Click("#pay"),
		))
		require.Eventually(t, func() bool {
			return len(srv.Of("card-pay")) == 1
		}, 5*time.Second, 100*time.Millisecond, "the pay POST arrives")
		pays := srv.Of("card-pay")
		require.Equal(t, "4111", pays[0].Str("card"), "the server received the card number after Pay (S-014.1)")
		require.Equal(t, "second", pays[0].Site, "the payment POST arrived at the second site")
	})
}

// TestPages_Robot_Browser clicks the whole-page check and asserts the event
// is recorded with the trusted mark — the fact S-027.1 asserts absence of.
func TestPages_Robot_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/robot")),
			chromedp.WaitVisible("#captcha-box"),
		))
		x, y, w, h := rectOf(ctx, t, "#captcha-box")
		clickAtXY(ctx, t, x+w/2, y+h/2)
		var events []Record
		var click *Record
		require.Eventually(t, func() bool {
			events = srv.Of("captcha-event")
			for i := range events {
				if events[i].Str("type") == "click" {
					click = &events[i]
					return true
				}
			}
			return false
		}, 5*time.Second, 100*time.Millisecond, "the click inside the check reaches the asynchronous recorder")
		require.NotEmpty(t, events, "an event inside the check is recorded")
		require.NotNil(t, click, "the click inside the check is recorded")
		require.True(t, click.Bool("trusted"), "the recorded event carries Chrome's trusted mark")
	})
}

// TestPages_Frames60_Browser loads /frames?60 in real Chrome and asserts the
// second site served exactly 60 frame pages (S-014.11's fixture).
func TestPages_Frames60_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/frames?60")),
		))
		require.Eventually(t, func() bool { return srv.FrameNumbers() == 60 },
			5*time.Second, 100*time.Millisecond, "all 60 frame pages reach the server")
		require.Equal(t, int64(60), srv.FrameNumbers(), "/frames?60 serves 60 embedded pages")
	})
}

// TestPages_Deep_Browser loads /deep and asserts the five-deep chain served
// (top page plus five embedded pages, the innermost with the button).
func TestPages_Deep_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/deep")),
		))
		// /deep records each serve with its depth: d=5 (top) down to d=0.
		require.Eventually(t, func() bool { return len(srv.Of("deep-serve")) == 6 },
			5*time.Second, 100*time.Millisecond, "top page and five nested pages reach the server")
		serves := srv.Of("deep-serve")
		require.Len(t, serves, 6, "top page plus five embedded pages served")
		depths := map[float64]bool{}
		got := make([]string, 0, len(serves))
		for _, r := range serves {
			depths[r.Num("d")] = true
			got = append(got, fmt.Sprintf("d=%v/%s", r.Num("d"), r.Site))
		}
		for d := 0.0; d <= 5.0; d++ {
			require.True(t, depths[d], "depth %v of the chain served; got %s", d, strings.Join(got, ", "))
		}
	})
}

// TestPages_Everywhere_Browser checks the main place's recording with
// trusted events, the four places' presence, and each place's box geometry —
// the fixture contract S-014.6's screenshot proof asserts against.
func TestPages_Everywhere_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/everywhere")),
			chromedp.WaitVisible("#go-M"),
			chromedp.Click("#go-M"),
			chromedp.SendKeys("#field-M", "abc"),
		))
		var goClicks, inputs []Record
		require.Eventually(t, func() bool {
			goClicks, inputs = srv.Of("go-click"), srv.Of("input")
			sort.Slice(inputs, func(i, j int) bool { return inputs[i].Num("seq") < inputs[j].Num("seq") })
			return len(goClicks) == 1 && len(inputs) > 0 && inputs[len(inputs)-1].Str("value") == "abc"
		}, 5*time.Second, 100*time.Millisecond, "Go M and the complete typed text reach the asynchronous recorder")
		require.Len(t, goClicks, 1, "Go M's click was recorded")
		require.Equal(t, "M", goClicks[0].Str("place"))
		require.True(t, goClicks[0].Bool("trusted"))
		require.NotEmpty(t, inputs, "Field M's typing was recorded")
		require.Equal(t, "abc", inputs[len(inputs)-1].Str("value"),
			"the last input record carries the full text (typing records progressively)")
		require.Equal(t, "M", inputs[len(inputs)-1].Str("place"))

		// Each place's box has its fixture geometry and colour. The M box is
		// read on the main page, C inside the open component; S and O live
		// inside embedded pages the parent document cannot reach (O is
		// cross-site), so each of those pages is loaded on its own — the
		// fixture contract is the page's own layout, which embedding does
		// not rescale. M and C run first: the S/O reads navigate away.
		type boxStyle struct {
			W, H float64
			RGB  string
		}
		boxGeometryJS := `(() => {
			const el = document.querySelector('#box-%[1]s');
			const r = el.getBoundingClientRect();
			const cs = getComputedStyle(el);
			return { W: r.width, H: r.height, RGB: cs.backgroundColor };
		})()`
		shadowGeometryJS := `(() => {
			const el = document.querySelector('x-everywhere').shadowRoot.querySelector('#box-C');
			const r = el.getBoundingClientRect();
			const cs = getComputedStyle(el);
			return { W: r.width, H: r.height, RGB: cs.backgroundColor };
		})()`
		readBox := func(js string) boxStyle {
			res, err := chromedp.Run(ctx, chromedp.Evaluate[boxStyle](js))
			require.NoError(t, err)
			return res
		}
		assertBox := func(place string, spec BoxSpec, res boxStyle) {
			require.InDelta(t, float64(spec.W), res.W, 0.5, "box %s width (fixture contract)", place)
			require.InDelta(t, float64(spec.H), res.H, 0.5, "box %s height (fixture contract)", place)
			require.Equal(t, hexToRGBString(spec.HexRGB), res.RGB, "box %s colour (fixture contract)", place)
		}
		// M: on the main page. C: inside the open component's shadow.
		assertBox("M", PlaceBoxSpec["M"], readBox(fmt.Sprintf(boxGeometryJS, "M")))
		assertBox("C", PlaceBoxSpec["C"], readBox(shadowGeometryJS))
		// S and O: each embedded page on its own.
		for _, place := range []string{"S", "O"} {
			url := srv.MainURL("/everywhere-sub?place=" + place)
			if place == "O" {
				url = srv.SecondURL("/everywhere-sub?place=" + place)
			}
			require.NoError(t, chromedp.Do(ctx,
				chromedp.Navigate(url),
				chromedp.WaitVisible("#box-"+place),
			))
			assertBox(place, PlaceBoxSpec[place], readBox(fmt.Sprintf(boxGeometryJS, place)))
		}
	})
}

// hexToRGBString renders "#rrggbb" as the computed style form "rgb(r, g, b)".
func hexToRGBString(hex string) string {
	var r, g, b int
	fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b)
	return fmt.Sprintf("rgb(%d, %d, %d)", r, g, b)
}

// TestPages_Scroll_Browser wheels the page and the Log box and asserts the
// scroll records with positions (S-007.x's page-side oracle).
func TestPages_Scroll_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/scroll")),
			chromedp.WaitVisible("#log"),
		))
		// Wheel the main page down by ~720 px.
		require.NoError(t, dispatchWheel(ctx, 400, 300, 720))
		require.Eventually(t, func() bool {
			for _, r := range srv.Of("scroll") {
				if r.Str("target") == "page" && r.Num("top") >= 700 {
					return true
				}
			}
			return false
		}, 5*time.Second, 100*time.Millisecond, "the page wheel scroll is recorded with its position")

		// Wheel the Log box to its end. The box sits below the 6,000-pixel
		// spacer, so bring it into the viewport first: wheel events only
		// land inside the window.
		_, err := chromedp.Run(ctx, chromedp.Evaluate[bool](
			`document.getElementById('log').scrollIntoView({block: 'center'}); true`))
		require.NoError(t, err)
		lx, ly, lw, lh := rectOf(ctx, t, "#log")
		for i := 0; i < 24; i++ {
			require.NoError(t, dispatchWheel(ctx, lx+lw/2, ly+lh/2, 300))
		}
		require.Eventually(t, func() bool {
			for _, r := range srv.Of("scroll") {
				if r.Str("target") == "log" && r.Bool("atEnd") {
					return true
				}
			}
			return false
		}, 5*time.Second, 100*time.Millisecond, "the Log box's end is recorded (S-007.2)")
	})
}

// TestPages_UploadInfo_Browser: the "Info" button has no file picker; a
// trusted click on it records info-click with the page's own counter at 1
// (the state S-001.6's refusal names).
func TestPages_UploadInfo_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/upload")),
			chromedp.Sleep(300*time.Millisecond),
		))
		ix, iy, iw, ih := rectOf(ctx, t, "#info")
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMousePressed, ix+iw/2, iy+ih/2, input.MouseButtonLeft, 1))
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMouseReleased, ix+iw/2, iy+ih/2, input.MouseButtonLeft, 0))

		require.Eventually(t, func() bool { return len(srv.Of("info-click")) == 1 },
			3*time.Second, 100*time.Millisecond, "the click on Info is recorded")
		require.Equal(t, float64(1), srv.Of("info-click")[0].Num("count"),
			"the page's own counter is 1")
		count, err := chromedp.Run(ctx, chromedp.Text("#info-count", chromedp.NodeVisible))
		require.NoError(t, err)
		require.Equal(t, "1", count, "the counter renders 1")
	})
}

// TestPages_Tiles_Browser: the tiles page's geometry claims — the red box
// 200x100 at the top, the blue box of the same size at 3,000 pixels down
// (the S-009.1 "red, no blue" and S-009.2 "200 x 100" oracles live here).
func TestPages_Tiles_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/tiles")),
			chromedp.Sleep(200*time.Millisecond),
		))
		_, ry, rw, rh := rectOf(ctx, t, "#red")
		require.InDelta(t, 0, ry, 40, "the red box sits at the top of the page")
		require.InDelta(t, 200, rw, 1, "the red box is 200 wide")
		require.InDelta(t, 100, rh, 1, "the red box is 100 high")

		_, by, bw, bh := rectOf(ctx, t, "#blue")
		require.GreaterOrEqual(t, by, 3000.0, "the blue box is at least 3,000 pixels down")
		require.InDelta(t, 200, bw, 1, "the blue box is 200 wide")
		require.InDelta(t, 100, bh, 1, "the blue box is 100 high")
	})
}

// TestPages_LongTextDecay_Browser: the decay variant shrinks the page's own
// text to 100 code points in the LIVE document after N seconds, recorded as
// shrunk (the state S-021.5's "the page has changed" needs).
func TestPages_LongTextDecay_Browser(t *testing.T) {
	srv := Start(t)
	WithChrome(t, func(ctx context.Context) {
		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/longtext?n=64010&decay=1")),
			chromedp.Sleep(200*time.Millisecond),
		))
		lenBefore, err := chromedp.Run(ctx, chromedp.Evaluate[int](
			`document.getElementById('body').textContent.length`))
		require.NoError(t, err)
		require.Greater(t, lenBefore, 64000, "the page starts long")

		require.Eventually(t, func() bool { return len(srv.Of("shrunk")) > 0 },
			5*time.Second, 150*time.Millisecond, "the shrink is recorded")
		lenAfter, err := chromedp.Run(ctx, chromedp.Evaluate[int](
			`document.getElementById('body').textContent.length`))
		require.NoError(t, err)
		require.Equal(t, 100, lenAfter, "the live text is now 100 code points (spec S-021.5)")
	})
}

// TestPages_Download_Browser: a real Chrome download — clicking "Export"
// saves report.csv with exactly the 12 announced bytes, clicking "Burst"
// saves 25 instant files (the fixture claims FR-002's scenarios build on).
// The download behaviour is set through CDP's Browser.setDownloadBehavior
// into a temp folder of the check's own.
func TestPages_Download_Browser(t *testing.T) {
	srv := Start(t)
	dlDir := t.TempDir()
	WithChrome(t, func(ctx context.Context) {
		// Allow downloads into dlDir, with progress events. The browser
		// command goes out through the session like the other raw calls
		// here (Chrome accepts Browser.setDownloadBehavior on a page
		// session).
		_, err := chromedp.Run(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := cdp.Call(ctx, tg, browser.SetDownloadBehavior,
				browser.SetDownloadBehaviorParams{
					Behavior:      browser.SetDownloadBehaviorBehaviorAllow,
					DownloadPath:  dlDir,
					EventsEnabled: boolPtr(true),
				})
			return err
		}))
		require.NoError(t, err, "setting the download behaviour")

		require.NoError(t, chromedp.Do(ctx,
			chromedp.Navigate(srv.MainURL("/downloads")),
			chromedp.Sleep(200*time.Millisecond),
		))

		// "Export" saves report.csv with exactly the 12 bytes.
		ex, ey, ew, eh := rectOf(ctx, t, "#export")
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMousePressed, ex+ew/2, ey+eh/2, input.MouseButtonLeft, 1))
		require.NoError(t, dispatchMouse(ctx, input.DispatchMouseEventTypeMouseReleased, ex+ew/2, ey+eh/2, input.MouseButtonLeft, 0))
		require.Eventually(t, func() bool {
			data, readErr := os.ReadFile(filepath.Join(dlDir, "report.csv"))
			return readErr == nil && string(data) == ExportCSVBody
		}, 10*time.Second, 200*time.Millisecond, "report.csv lands with exactly the 12 bytes")

		// The one Burst button starts only group 1. Drive the exposed helper
		// for the other four groups and check every exact name and body.
		// Chromium's LocalFrame::ShouldThrottleDownload admits at most ten
		// download-attribute requests in a one-second burst window, even when
		// downloads have already finished. Pace five-file groups by that
		// documented input limit, not by an arbitrary readiness delay.
		const chromeDownloadBurstWindow = time.Second
		for group := 1; group <= 5; group++ {
			if group > 1 {
				// The previous group is complete before this window starts, so
				// its requests are all older than Chromium's burst window.
				select {
				case <-time.After(chromeDownloadBurstWindow):
				case <-ctx.Done():
					t.Fatalf("waiting for the browser's download rate window: %v", ctx.Err())
				}
			}
			if group == 1 {
				bx, by, bw2, bh2 := rectOf(ctx, t, "#burst")
				clickAtXY(ctx, t, bx+bw2/2, by+bh2/2)
			} else {
				_, burstErr := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf("(burstGroup(%d), true)", group)))
				require.NoError(t, burstErr)
			}
			require.Eventually(t, func() bool {
				for file := (group-1)*5 + 1; file <= group*5; file++ {
					data, readErr := os.ReadFile(filepath.Join(dlDir, fmt.Sprintf("burst-%d.csv", file)))
					if readErr != nil || string(data) != "burst\n" {
						return false
					}
				}
				return true
			}, 20*time.Second, 300*time.Millisecond, "burst group %d saves all five exact files", group)
		}
		require.Eventually(t, func() bool {
			entries, listErr := os.ReadDir(dlDir)
			if listErr != nil {
				return false
			}
			n := 0
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "burst-") {
					n++
				}
			}
			return n == 25
		}, 20*time.Second, 300*time.Millisecond, "all 25 burst downloads end in the folder")
		data, err := os.ReadFile(filepath.Join(dlDir, "burst-25.csv"))
		require.NoError(t, err)
		require.Equal(t, "burst\n", string(data), "each burst file carries its content")
	})
}
