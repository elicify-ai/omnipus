//go:build darwin || linux

package preview

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// AD-9 / ruling D1: pictures of calculated volatile values or an early budget
// stop are never stored. A false control proves this is not an always-miss test.
func TestOfficeChromeCache_DoNotCacheResultIsNeverStored(t *testing.T) {
	for _, noCache := range []bool{false, true} {
		name := "cacheable-control"
		if noCache {
			name = "do-not-cache"
		}
		t.Run(name, func(t *testing.T) {
			pages := chromeCacheContractPages(1)
			r := &chromeCacheContractRenderer{pages: pages, alter: func(out *OfficeRenderResult, _ int) {
				out.NoCache = noCache
			}}
			svc := newChromeCacheContractService(t, r)
			req := chromeCacheContractRequest(t)
			for range 2 {
				got := runChromeCacheContractPreview(t, svc, req)
				assertChromeCacheContractResult(t, got, req, 1, 1, 1, false, pages)
			}
			want := []chromeCacheContractCall{chromeCacheContractWantCall(req, 1, 1)}
			if noCache {
				want = append(want, chromeCacheContractWantCall(req, 1, 1))
				require.Empty(t, svc.cache.items, "D1: even an unreachable entry would violate never stored")
				require.Zero(t, svc.cache.used, "D1: do-not-cache results consume no cache budget")
			}
			require.Equal(t, want, r.calls, "D1: only stable results can avoid a second external render")
		})
	}
}
