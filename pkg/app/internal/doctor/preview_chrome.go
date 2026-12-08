// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package doctor

import (
	"runtime"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// checkOfficePictureChrome is the "Chrome available for document pictures"
// line (#2054 stage 2, R2.10). preview_document draws .docx, .xlsx and .pptx
// pages in the built-in Chrome; without one the agent gets text only. Like
// the rest of doctor it stays offline and read-only: it looks for a Chrome on
// disk the runtime would use (exec path, package Chrome, a trusted PATH
// Chrome, an earlier managed download) and never launches or downloads one.
func checkOfficePictureChrome(cfg *config.Config) []warning {
	return checkOfficePictureChromeFor(runtime.GOOS, cfg)
}

// checkOfficePictureChromeFor is checkOfficePictureChrome for the given
// runtime.GOOS value, so tests can check the line for every operating system.
// On Windows agent Office page pictures are off in this version (#2054
// Windows C), so the line says so whether or not a Chrome is found, and gives
// no Chrome advice: a Chrome cannot help there.
func checkOfficePictureChromeFor(goos string, cfg *config.Config) []warning {
	if goos == "windows" {
		return []warning{{
			code: "WARN-PREVIEW-004",
			message: "Office page pictures are not available on Windows in this version. " +
				"Office previews (.docx, .xlsx, .pptx) give the agent text only, without page pictures. " +
				"PDF previews are not affected.",
		}}
	}
	bc, err := browser.OfficeRenderBrowserConfig(cfg)
	if err != nil {
		return []warning{{
			code: "WARN-PREVIEW-004",
			message: "Chrome for document pictures could not be checked (" + err.Error() + "). " +
				"Office previews (.docx, .xlsx, .pptx) give the agent text only when no Chrome is available.",
		}}
	}
	where, ok := browser.OfficePictureChromeOffline(bc)
	if ok {
		return nil
	}
	return []warning{{
		code: "WARN-PREVIEW-004",
		message: "No Chrome is available for document pictures: " + where + ". " +
			"Office previews (.docx, .xlsx, .pptx) give the agent text only, without page pictures, until a Chrome is present. " +
			"Omnipus downloads one on first use when this machine can reach the internet; otherwise set tools.browser.exec_path to an installed Chrome. PDF previews are not affected.",
	}}
}
