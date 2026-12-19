//go:build darwin || linux

package preview

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// AD-9 / ruling D2-D4: the real Service owns cache decisions. This external
// renderer double has no cache; it draws each requested range on every call.
func TestOfficeChromeCache_DefaultRequestUsesCache(t *testing.T) {
	// AD-1's ten-page default, immediately below/at/above its boundary.
	for _, count := range []int{9, 10, 11} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			pages := chromeCacheContractPages(count)
			r := &chromeCacheContractRenderer{pages: pages}
			svc := newChromeCacheContractService(t, r)
			req := chromeCacheContractRequest(t)
			req.Default, req.First, req.Last = true, 0, 0
			last := min(10, count) // AD-1, not the consumer's DefaultPages constant.
			for range 2 {
				got := runChromeCacheContractPreview(t, svc, req)
				assertChromeCacheContractResult(t, got, req, count, 1, last, false, pages[:last])
			}
			require.Equal(t, []chromeCacheContractCall{chromeCacheContractWantCall(req, 1, last)}, r.calls,
				"AD-9: the second Default request must not start the renderer")
		})
	}
}

func TestOfficeChromeCache_PartialRangeMissRendersWholeRequestedRange(t *testing.T) {
	pages := chromeCacheContractPages(3)
	r := &chromeCacheContractRenderer{pages: pages}
	svc := newChromeCacheContractService(t, r)
	req := chromeCacheContractRequest(t)
	req.Last = 2
	first := runChromeCacheContractPreview(t, svc, req)
	assertChromeCacheContractResult(t, first, req, 3, 1, 2, false, pages[:2])
	req.Last = 3
	for range 2 {
		got := runChromeCacheContractPreview(t, svc, req)
		assertChromeCacheContractResult(t, got, req, 3, 1, 3, false, pages)
	}
	require.Equal(t, []chromeCacheContractCall{
		chromeCacheContractWantCall(req, 1, 2), chromeCacheContractWantCall(req, 1, 3),
	}, r.calls, "a missing page causes one complete render; only the next complete range is a hit")
}

func TestOfficeChromeCache_HitPreservesPageFacts(t *testing.T) {
	for _, tc := range []struct {
		name, ext   string
		approximate bool
		notes       []string
	}{
		{"word-approximate", ".docx", true, nil},
		{"excel-sheet-notes", ".xlsx", false, []string{
			"sheet 1 (Revenue): first 4 rows and 3 columns shown; read_file has all cells",
			"sheet 2 (Costs): first 2 rows and 5 columns shown; read_file has all cells",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := chromeCacheContractPages(2)
			r := &chromeCacheContractRenderer{pages: pages, approximate: tc.approximate, notes: tc.notes}
			svc := newChromeCacheContractService(t, r)
			req := chromeCacheContractRequest(t)
			req.Ext, req.Name, req.Last = tc.ext, "facts"+tc.ext, 2
			for range 2 {
				got := runChromeCacheContractPreview(t, svc, req)
				assertChromeCacheContractResult(t, got, req, 2, 1, 2, false, pages)
				require.Equal(t, tc.notes, got.Notes, "D4/Q5: hit restores independently authored sheet lines")
				require.Equal(t, tc.approximate, got.Approximate, "D4/Q6: hit restores the approximate-pages flag")
			}
			require.Equal(t, []chromeCacheContractCall{chromeCacheContractWantCall(req, 1, 2)}, r.calls)
		})
	}
}

func TestOfficeChromeCache_ReinstallSameRendererInvalidatesPictures(t *testing.T) {
	red, blue := chromeCacheContractPages(1), []Page{{Number: 1, Width: 1, Height: 1, PNG: gatefixPixelPNG(0, 0, 255)}}
	r := &chromeCacheContractRenderer{pages: red, alter: func(out *OfficeRenderResult, call int) {
		if call == 2 {
			out.Pages = blue
		}
	}}
	svc := newChromeCacheContractService(t, r)
	req := chromeCacheContractRequest(t)
	assertChromeCacheContractResult(t, runChromeCacheContractPreview(t, svc, req), req, 1, 1, 1, false, red)
	SetOfficeRenderer(r) // D2/D3: every install, even the same pointer, changes identity.
	for range 2 {
		assertChromeCacheContractResult(t, runChromeCacheContractPreview(t, svc, req), req, 1, 1, 1, false, blue)
	}
	require.Equal(t, []chromeCacheContractCall{
		chromeCacheContractWantCall(req, 1, 1), chromeCacheContractWantCall(req, 1, 1),
	}, r.calls, "reinstall must draw again, then cache the newly drawn picture")
}

func TestOfficeChromeCache_ExtensionSeparatesIdenticalBytes(t *testing.T) {
	word, slides := chromeCacheContractPages(1), []Page{{Number: 1, Width: 1, Height: 1, PNG: gatefixPixelPNG(0, 255, 0)}}
	r := &chromeCacheContractRenderer{pages: word, alter: func(out *OfficeRenderResult, call int) {
		if call == 2 {
			out.Pages = slides
		}
	}}
	svc := newChromeCacheContractService(t, r)
	docx := chromeCacheContractRequest(t)
	pptx := docx
	pptx.Ext, pptx.Name = ".pptx", "same-bytes.pptx"
	// The unit is service/cache identity, not the upper tool's OOXML validator:
	// pass the same bytes deliberately so only format settings separate keys.
	for range 2 {
		assertChromeCacheContractResult(t, runChromeCacheContractPreview(t, svc, docx), docx, 1, 1, 1, false, word)
		assertChromeCacheContractResult(t, runChromeCacheContractPreview(t, svc, pptx), pptx, 1, 1, 1, false, slides)
	}
	require.Equal(t, []chromeCacheContractCall{
		chromeCacheContractWantCall(docx, 1, 1), chromeCacheContractWantCall(pptx, 1, 1),
	}, r.calls, "AD-9: identical bytes must not merge two format-specific pictures")
}

func TestOfficeChromeCache_InconsistentPageFactsAreServedButNeverStored(t *testing.T) {
	// Characterization of the developer's stated malformed-result choice: serve
	// it rather than refuse. D4 independently requires no unsafe cache replay.
	for _, broken := range []string{"notes-not-one-per-picture", "pages-out-of-order"} {
		t.Run(broken, func(t *testing.T) {
			pages := chromeCacheContractPages(2)
			wantPages := append([]Page(nil), pages...)
			var wantNotes []string
			if broken == "pages-out-of-order" {
				wantPages[0], wantPages[1] = wantPages[1], wantPages[0]
			} else {
				wantNotes = []string{"only one line for two pictures"}
			}
			r := &chromeCacheContractRenderer{pages: pages, alter: func(out *OfficeRenderResult, _ int) {
				out.Pages, out.Notes = wantPages, wantNotes
			}}
			svc := newChromeCacheContractService(t, r)
			req := chromeCacheContractRequest(t)
			req.Last = 2
			for range 2 {
				got := runChromeCacheContractPreview(t, svc, req)
				assertChromeCacheContractResult(t, got, req, 2, 1, 2, false, wantPages)
				require.Equal(t, wantNotes, got.Notes, "characterization: first render is served as reported")
			}
			require.Equal(t, []chromeCacheContractCall{
				chromeCacheContractWantCall(req, 1, 2), chromeCacheContractWantCall(req, 1, 2),
			}, r.calls, "D4: inconsistent facts cannot become a replayable cache entry")
			require.Empty(t, svc.cache.items, "no partial entries may remain after rejecting inconsistent facts")
		})
	}
}

func TestOfficeChromeCache_HitClampsRangeLikeRender(t *testing.T) {
	pages := chromeCacheContractPages(3)
	r := &chromeCacheContractRenderer{pages: pages}
	svc := newChromeCacheContractService(t, r)
	req := chromeCacheContractRequest(t)
	req.Last = 3
	assertChromeCacheContractResult(t, runChromeCacheContractPreview(t, svc, req), req, 3, 1, 3, false, pages)
	// Immediately below/at/above the three-page document end (AD-5).
	for _, last := range []int{2, 3, 4} {
		req.First, req.Last = 2, last
		end := min(last, 3)
		got := runChromeCacheContractPreview(t, svc, req)
		assertChromeCacheContractResult(t, got, req, 3, 2, end, last > 3, pages[1:end])
	}
	require.Equal(t, []chromeCacheContractCall{chromeCacheContractWantCall(req, 1, 3)}, r.calls,
		"AD-9: clamping an already cached range must not start Chrome")
}

type chromeCacheContractCall struct {
	name, ext   string
	data        string
	first, last int
	maxLongEdge int
}

type chromeCacheContractRenderer struct {
	pages       []Page
	notes       []string
	approximate bool
	calls       []chromeCacheContractCall
	alter       func(*OfficeRenderResult, int)
}

func (r *chromeCacheContractRenderer) RenderOffice(_ context.Context, req OfficeRenderRequest) (*OfficeRenderResult, error) {
	first, last, err := req.Select(len(r.pages))
	if err != nil {
		return nil, err
	}
	r.calls = append(r.calls, chromeCacheContractCall{req.Name, req.Ext, string(req.Data), first, last, req.MaxLongEdge})
	out := &OfficeRenderResult{PageCount: len(r.pages), Pages: append([]Page(nil), r.pages[first-1:last]...), Approximate: r.approximate}
	if len(r.notes) != 0 {
		out.Notes = append([]string(nil), r.notes[first-1:last]...)
	}
	if r.alter != nil {
		r.alter(out, len(r.calls))
	}
	return out, nil
}

func newChromeCacheContractService(t *testing.T, renderer OfficeRenderer) *Service {
	t.Helper()
	previous := currentOfficeRenderer()
	SetOfficeRenderer(renderer)
	t.Cleanup(func() { SetOfficeRenderer(previous) })
	home := t.TempDir()
	self, err := os.Executable()
	require.NoError(t, err)
	svc, err := New(Config{Home: home, Self: self, Resolver: &component.Resolver{Home: home, Executable: self}})
	require.NoError(t, err)
	return svc
}

func chromeCacheContractRequest(t *testing.T) Request {
	t.Helper()
	return Request{Name: "contract.docx", Ext: ".docx", Data: reaimChromeCacheDocx(t, "Cache contract input."), First: 1, Last: 1}
}

func runChromeCacheContractPreview(t *testing.T, svc *Service, req Request) *Result {
	t.Helper()
	adm, err := svc.Admit(context.Background(), true)
	require.NoError(t, err)
	defer adm.Release()
	got, err := svc.Preview(context.Background(), adm, req)
	require.NoError(t, err)
	require.NotNil(t, got)
	return got
}

func chromeCacheContractWantCall(req Request, first, last int) chromeCacheContractCall {
	return chromeCacheContractCall{req.Name, req.Ext, string(req.Data), first, last, 2000} // AD-2/Q4.
}

func chromeCacheContractPages(count int) []Page {
	pages := make([]Page, count)
	for i := range pages {
		pages[i] = Page{Number: i + 1, Width: 1, Height: 1, PNG: gatefixPixelPNG(uint8(100+i), 20, 30)}
	}
	return pages
}

func assertChromeCacheContractResult(t *testing.T, got *Result, req Request, count, first, last int, clamped bool, pages []Page) {
	t.Helper()
	digest := sha256.Sum256(req.Data)
	require.Equal(t, fmt.Sprintf("%x", digest)[:12], got.SourceVersion, "MediaPreview source_version")
	require.Equal(t, count, got.PageCount)
	require.Equal(t, first, got.First)
	require.Equal(t, last, got.Last)
	require.Equal(t, req.First, got.RequestedFirst)
	require.Equal(t, req.Last, got.RequestedLast)
	require.Equal(t, clamped, got.Clamped)
	require.Equal(t, pages, got.Pages, "complete independently authored pictures, not merely a nonempty result")
	require.Empty(t, got.PDF, "Chrome must not return to converted PDF")
	require.Empty(t, got.RenderReason)
	require.Empty(t, got.RenderDetail)
	require.Equal(t, "rendered", got.Validity)
	require.False(t, got.PagesUncounted)
	require.True(t, got.OfficeText)
	require.Equal(t, req.Ext, got.Ext)
}
