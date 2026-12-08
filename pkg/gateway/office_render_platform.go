// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/preview"
)

// Agent Office page pictures are off on Windows in this version (#2054
// Windows C): the built-in Chrome launcher cannot start there yet, because it
// hands the DevTools pipe over through cmd.ExtraFiles. On Windows the gateway
// installs windowsOfficeRenderer, so an Office preview keeps its text and
// carries the platform_unsupported reason with the sentence below. The Library
// viewers run in the person's browser and are not affected.

// officeRendererSupported reports whether agent Office page pictures can be
// drawn on the given runtime.GOOS value. Only the exact value "windows" is
// unsupported.
func officeRendererSupported(goos string) bool { return goos != "windows" }

// windowsOfficeUnavailableDetail is the plain sentence shown with the text.
const windowsOfficeUnavailableDetail = "Office page pictures are not available on Windows in this version; the text is shown"

// windowsOfficeRenderer is the Windows stand-in: it never draws pages and
// always reports that page pictures are not available.
type windowsOfficeRenderer struct{}

func (windowsOfficeRenderer) RenderOffice(context.Context, preview.OfficeRenderRequest) (*preview.OfficeRenderResult, error) {
	return nil, &preview.PlatformUnsupportedError{Detail: windowsOfficeUnavailableDetail}
}
