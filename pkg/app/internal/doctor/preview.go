// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package doctor

import (
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/app/internal"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// checkDocumentPreview reports the document preview components and limits
// (office preview spec AD-4, AD-7, §3.1 D1.4): a missing, damaged or
// agent-writable PDF renderer, and a Linux memory limit the kernel does not
// enforce. A renderer that is not installed gets the not-installed notice
// (epic #2035, spec §4 item 3). Office page pictures use the built-in browser,
// not a component, so there is no Office row (#2054 Stage 3). Read-only: it resolves
// and fingerprints the components and never runs them.
func checkDocumentPreview(cfg *config.Config) []warning {
	home := internal.GetOmnipusHome()
	var warnings []warning
	resolver, err := component.NewResolver(home)
	if err != nil {
		warnings = append(warnings, warning{
			code:    "WARN-PREVIEW-000",
			message: "Document preview components could not be checked (the Omnipus executable path is unknown: " + err.Error() + ").",
		})
	} else {
		roots := preview.ConfiguredWriteRoots(home, cfg, nil)
		if msg := rendererProblem(resolver, roots); msg != "" {
			warnings = append(warnings, warning{code: "WARN-PREVIEW-001", message: msg})
		}
	}
	if reason, _ := preview.HostMemoryLimitUnenforced(); reason != "" {
		warnings = append(warnings, warning{
			code:    "WARN-PREVIEW-003",
			message: "Document preview memory limit not enforced: " + reason + ". Preview programs still run with the limit set; the kernel does not apply it.",
		})
	}
	return warnings
}

// The PDF renderer's doctor texts. rendererInsideOwn is the register step
// named when a Linux registration lies outside Omnipus's own folder
// (office-preview spec §3.9 OF-4).
const (
	rendererName      = "PDF renderer"
	rendererEffect    = "PDF previews send the PDF or its text, without page images"
	rendererReinstall = "register an unpacked renderer release with `omnipus pdf-renderer register <folder>`"
	rendererInsideOwn = "register an unpacked renderer release"
)

// rendererNotInstalledNotice is the spec section 4 item 3 sentence (epic
// #2035) for the PDF renderer, with its installer flag and register command.
const rendererNotInstalledNotice = `PDF renderer is not installed. Re-run the Omnipus installer (without --without-pdf-renderer), or register the PDF renderer with "omnipus pdf-renderer register <folder>". Without it, agent previews have no page images; the document or its text is still available.`

// rendererProblem returns the PDF renderer's doctor warning, or "".
func rendererProblem(r *component.Resolver, roots []component.WriteRoot) string {
	kind := component.KindPDFRenderer
	comp, problem := r.Resolve(kind)
	if problem != nil {
		switch problem.Status {
		case component.StatusMissing:
			// Epic #2035, spec section 4 item 3: a missing component used to be
			// silent (AD-4, 2026-11-01). Doctor now says how to get it.
			return rendererNotInstalledNotice
		case component.StatusOutsideOwn:
			return fmt.Sprintf("%s is registered outside Omnipus's own folder (%s; on Linux only folders inside %s are used): %s. Remove the registration with `omnipus %s unregister`, or %s from a folder inside %s.",
				rendererName, problem.Root, problem.Own, rendererEffect, kind, rendererInsideOwn, problem.Own)
		}
		return fmt.Sprintf("%s damaged (%s): %s. Reinstall it or %s.", rendererName, problem.Reason, rendererEffect, rendererReinstall)
	}
	if overlap := component.FirstOverlap(comp.Root, roots); overlap != nil {
		return fmt.Sprintf("%s is in a folder an agent can write (%s): %s until that access is removed.", rendererName, overlap.Grant, rendererEffect)
	}
	return ""
}
