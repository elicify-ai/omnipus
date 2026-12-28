package browser

// page_picture.go: pictures of the whole page, of its visible part or of one
// element, and saving what the browser made in the working folder.

import (
	"context"
	"math"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	pictureOfPage    = "page"
	pictureOfView    = "view"
	pictureOfElement = "element"

	pictureQuality = 90
	// pageLoadWait is how long a picture waits for a page that still loads.
	pageLoadWait     = 3 * time.Second
	pageLoadInterval = 50 * time.Millisecond
)

// pageNow says what a tab shows.
type pageNow struct {
	State string `json:"state"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

func (p pageNow) loaded() bool { return p.State == "complete" }

// waitUntilLoaded returns as soon as the page has finished loading, or after
// pageLoadWait. A page that is loaded costs one question and no pause.
func waitUntilLoaded(ctx context.Context) (now pageNow, err error) {
	started := time.Now()
	for {
		err = runTab(ctx, evaluateScript(`({state: document.readyState, url: location.href, title: document.title})`, &now))
		// A page on its way to another address has no answer for a moment.
		if err != nil && !isPageGone(err) || err == nil && now.loaded() || time.Since(started) >= pageLoadWait {
			return now, err
		}
		select {
		case <-ctx.Done():
			return now, ctx.Err()
		case <-time.After(pageLoadInterval):
		}
	}
}

// takePicture returns a JPEG of the whole page, or with clip of that part of it.
// beyond also draws what is outside the visible part.
func takePicture(ctx context.Context, clip *page.Viewport, beyond bool) ([]byte, error) {
	quality, fromSurface := int64(pictureQuality), true
	r, err := ask(ctx, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format:                page.CaptureScreenshotFormatJpeg,
		Quality:               &quality,
		Clip:                  clip,
		FromSurface:           &fromSurface,
		CaptureBeyondViewport: &beyond,
	})
	return r.Data, err
}

// box is a rectangle in the visible part of a tab, in CSS pixels.
type box struct {
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Right  float64 `json:"right"`
	Bottom float64 `json:"bottom"`
}

func (b box) moved(x, y float64) box { return box{b.Left + x, b.Top + y, b.Right + x, b.Bottom + y} }

func (b box) within(o box) box {
	return box{max(b.Left, o.Left), max(b.Top, o.Top), min(b.Right, o.Right), min(b.Bottom, o.Bottom)}
}

func (b box) empty() bool { return b.Right-b.Left < 1 || b.Bottom-b.Top < 1 }

// pictureOf returns a JPEG of the element's whole box. tab reaches the tab that
// the element is in. whole is false when the embedded page around the element
// shows only a part of it: the browser draws no more of an embedded page than that.
func (el *foundElement) pictureOf(tab context.Context) (picture []byte, whole bool, err error) {
	if _, _, pointErr := el.restingPoint(); pointErr != nil {
		return nil, false, pointErr
	}
	var all box
	if boxErr := el.call(`function() {
  var r = this.getBoundingClientRect();
  return {left: r.left, top: r.top, right: r.right, bottom: r.bottom};
}`, &all); boxErr != nil {
		return nil, false, boxErr
	}
	shown := all
	// From the page of the element outwards to the main page.
	for p := el.page; p.parent != nil; p = p.parent {
		var inside box
		if partErr := callOn(p.parent.ctx, p.owner, `function() {
  var r = this.getBoundingClientRect(), s = getComputedStyle(this);
  var left = r.left + this.clientLeft + parseFloat(s.paddingLeft), top = r.top + this.clientTop + parseFloat(s.paddingTop);
  return {left: left, top: top,
    right: left + this.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight),
    bottom: top + this.clientHeight - parseFloat(s.paddingTop) - parseFloat(s.paddingBottom)};
}`, &inside); partErr != nil {
			return nil, false, partErr
		}
		all = all.moved(inside.Left, inside.Top)
		shown = shown.moved(inside.Left, inside.Top).within(inside)
	}
	if shown.empty() {
		return nil, false, &ErrNotActionable{
			Tool: "browser_screenshot", Display: displayLocator(el.loc), Failed: CondVisible,
			Detail: "no part of the element is in the visible part of the embedded page around it",
		}
	}
	metrics, err := ask(tab, page.GetLayoutMetrics, cdp.Empty{})
	if err != nil {
		return nil, false, err
	}
	view := metrics.CSSVisualViewport
	beyond := shown.Left < 0 || shown.Top < 0 || shown.Right > view.ClientWidth || shown.Bottom > view.ClientHeight
	left, top := math.Floor(shown.Left+view.PageX), math.Floor(shown.Top+view.PageY)
	picture, err = takePicture(tab, &page.Viewport{
		X: left, Y: top, Scale: 1,
		Width:  math.Ceil(shown.Right+view.PageX) - left,
		Height: math.Ceil(shown.Bottom+view.PageY) - top,
	}, beyond)
	return picture, shown == all, err
}

// saveInWorkFolder writes a file into the working folder of the turn, through
// the same path check as the agent's file tools. path is what read_file takes. A
// refusal is a complete result, and nothing is written then.
func saveInWorkFolder(ctx context.Context, tool string, files fileAccess, name string, data []byte) (
	path string, refusal *tools.ToolResult,
) {
	policy, err := tools.ResolveTurnFSPolicy(ctx, files.agentHome, files.restrict)
	if err != nil {
		return "", tools.PermissionDeniedResult(tool, err, tool+": failed to resolve filesystem policy: "+err.Error())
	}
	handle, err := tools.ResolvePath(ctx, policy, tool, "", tools.FSOpWrite, name)
	if err != nil {
		return "", tools.PermissionDeniedResult(tool, err, err.Error())
	}
	defer handle.Close()
	path, err = handle.RealPath()
	if err != nil {
		return "", tools.ErrorResult(tool + ": failed to resolve destination path: " + err.Error())
	}
	// A call that ran without a question may only write where it was allowed to.
	if err := tools.RecheckAutoPin(ctx, tool, policy, path, fspolicy.PathGrantAccessWrite); err != nil {
		return "", tools.PermissionDeniedResult(tool, err, err.Error())
	}
	if err := handle.WriteFile(data); err != nil {
		return "", tools.ErrorResult(tool + ": failed to save: " + err.Error())
	}
	return path, nil
}
