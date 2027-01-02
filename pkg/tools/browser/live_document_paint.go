package browser

import (
	"context"
	"fmt"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
)

// A paint opportunity is necessary before requesting a new capture. The picture
// still waits for the capture's media boundary; this action never marks it ready.
type documentPaintAction struct {
	frameID  cdp.FrameID
	loaderID cdp.LoaderID
}

func (a documentPaintAction) Do(ctx context.Context, s cdp.Session) error {
	if err := a.checkDocument(ctx, s); err != nil {
		return err
	}
	world, err := cdp.Call(ctx, s, page.CreateIsolatedWorld, page.CreateIsolatedWorldParams{
		FrameID:   a.frameID,
		WorldName: "omnipus-document-frame",
	})
	if err != nil {
		return err
	}
	awaitPromise := true
	painted, err := cdp.Call(ctx, s, runtime.Evaluate, runtime.EvaluateParams{
		Expression:   "new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))",
		ContextID:    world.ExecutionContextID,
		AwaitPromise: &awaitPromise,
	})
	if err != nil {
		return err
	}
	if painted.ExceptionDetails != nil {
		return fmt.Errorf("browser live: document paint evaluation failed: %s", painted.ExceptionDetails.Text)
	}
	return a.checkDocument(ctx, s)
}

// readFrameTree returns the frames of the page.
func readFrameTree(ctx context.Context, s cdp.Session) (*page.FrameTree, error) {
	r, err := cdp.Call(ctx, s, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return nil, err
	}
	return r.FrameTree, nil
}

func (a documentPaintAction) checkDocument(ctx context.Context, s cdp.Session) error {
	tree, err := readFrameTree(ctx, s)
	if err != nil {
		return err
	}
	if tree == nil || tree.Frame == nil || tree.Frame.ID != a.frameID || tree.Frame.LoaderID != a.loaderID {
		return ErrStaleCaptureFrame
	}
	return nil
}
