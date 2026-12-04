// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"

	"github.com/dimadanilov/omnipus/pkg/preview"
)

// RED STUB (#2054 Windows C). Deliberately wrong so the new tests fail on
// behaviour, not on a build error. The developer replaces both bodies:
//   - officeRendererSupported returns false only for "windows".
//   - windowsOfficeRenderer.RenderOffice returns a *preview.BrowserMissingError
//     whose Detail says that Office page pictures are not available on Windows
//     in this version and that the text is shown.

func officeRendererSupported(goos string) bool { return true }

type windowsOfficeRenderer struct{}

func (windowsOfficeRenderer) RenderOffice(context.Context, preview.OfficeRenderRequest) (*preview.OfficeRenderResult, error) {
	return nil, nil
}
