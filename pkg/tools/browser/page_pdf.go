package browser

// page_pdf.go: a page as a PDF.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	cdpio "github.com/chromedp/cdproto/io"
	"github.com/chromedp/cdproto/page"
	"github.com/ledongthuc/pdf"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// maxPDFBytes is the largest PDF that is saved. It is a variable so that a test
// can lower it.
var maxPDFBytes = 100 << 20

// pdfPartBytes is how much of a PDF the browser hands over at once.
const pdfPartBytes = 4 << 20

// paperSizes holds the width and height in inches.
var paperSizes = map[string][2]float64{
	"A4":     {210 / 25.4, 297 / 25.4},
	"Letter": {8.5, 11},
}

const defaultPaper = "A4"

func pdfFilename() string {
	return fmt.Sprintf("omnipus-page-%d.pdf", time.Now().UnixMilli())
}

// printPage returns the page as a PDF and the number of its pages. The error for
// one that is too large is a complete message.
func printPage(ctx context.Context, tool, paper string, landscape bool) (data []byte, pages int, err error) {
	size, ok := paperSizes[paper]
	if !ok {
		return nil, 0, fmt.Errorf("%s: there is no paper size %q", tool, paper)
	}
	background := true
	printed, err := ask(ctx, page.PrintToPDF, page.PrintToPDFParams{
		PaperWidth: size[0], PaperHeight: size[1], Landscape: &landscape,
		PrintBackground: &background,
		// In parts, so that one that is too large never gets into memory.
		TransferMode: page.PrintToPDFTransferModeReturnAsStream,
	})
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if _, closeErr := ask(closeCtx, cdpio.Close, cdpio.CloseParams{Handle: printed.Stream}); closeErr != nil && !isPageGone(closeErr) {
			logger.WarnCF("browser", "Chrome keeps a finished PDF until the tab closes", map[string]any{"error": closeErr.Error()})
		}
	}()
	for {
		part, readErr := ask(ctx, cdpio.Read, cdpio.ReadParams{Handle: printed.Stream, Size: pdfPartBytes})
		if readErr != nil {
			return nil, 0, readErr
		}
		if len(data)+len(part.Data) > maxPDFBytes {
			return nil, 0, fmt.Errorf("%s: the PDF would be larger than 100 MB. Nothing was saved.", tool)
		}
		data = append(data, part.Data...)
		if part.EOF {
			break
		}
	}
	pages, err = countPDFPages(data)
	return data, pages, err
}

func countPDFPages(data []byte) (pages int, err error) {
	defer func() {
		if r := recover(); r != nil { // the reader panics on a file it can't make sense of
			err = fmt.Errorf("the pages of the PDF could not be counted: %v", r)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0, fmt.Errorf("the pages of the PDF could not be counted: %w", err)
	}
	if pages = r.NumPage(); pages < 1 {
		return 0, errors.New("the PDF has no pages")
	}
	return pages, nil
}
