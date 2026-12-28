package browser

import (
	"context"
	"fmt"
	"sync"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

// remoteBrowser is the chromedp allocator for a browser an operator runs
// elsewhere (cfg.CDPURL). It connects to exactly the configured websocket
// address. The allocator of the remote package would first ask a bare address
// for another one over HTTP and replace a host name by its IP address, which
// can miss the endpoint the operator named.
type remoteBrowser struct {
	url string
	wg  sync.WaitGroup
}

// newRemoteBrowserContext returns a context for chromedp.NewContext. It does
// not connect; bootstrapBrowserCtx does that within its own time budget.
func newRemoteBrowserContext(parent context.Context, url string) (context.Context, context.CancelFunc) {
	return chromedp.NewAllocatorContext(parent, &remoteBrowser{url: url})
}

// Allocate implements chromedp.Allocator.
func (r *remoteBrowser) Allocate(ctx context.Context, opts ...chromedp.BrowserOption) (*chromedp.Browser, error) {
	// The connection outlives ctx until the tabs are closed over it.
	connCtx, closeConn := context.WithCancel(context.Background())
	r.wg.Go(func() {
		<-ctx.Done()
		_ = chromedp.Cancel(ctx)
		closeConn()
	})
	dialCtx, cancelDial := context.WithTimeout(connCtx, firstAttachTimeout)
	defer cancelDial()
	conn, err := remote.DialContext(dialCtx, r.url)
	if err != nil {
		return nil, fmt.Errorf("could not dial the browser: %w", err)
	}
	return chromedp.NewBrowserTransport(connCtx, conn, opts...)
}

// Wait implements chromedp.Allocator.
func (r *remoteBrowser) Wait() { r.wg.Wait() }

// Attaches implements chromedp.Attacher: the browser runs already, so a
// context of this allocator is a tab and not the owner of a browser process.
func (r *remoteBrowser) Attaches() bool { return true }
