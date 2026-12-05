// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// programStartFailure is the start-time writer exclusion (AD-4) for every
// program the gateway starts for a preview: the PDF renderer, LibreOffice
// and the built-in Chrome that draws Office page pictures (#2054 AD-4 shape
// 1, founder Q1 A, 2026-12-05). root is the folder the program runs from,
// roots the write authorities in force (Service.writeRoots). A root an agent
// can write, or an authority whose extent is unknown, is refused with the
// document failure the person sees; program names the program in that text.
// It is the only place the preview start path decides writer overlap.
func programStartFailure(program, root string, roots []component.WriteRoot) *failure {
	if overlap := component.FirstOverlap(root, roots); overlap != nil {
		return docFailure(fmt.Sprintf("%s is in a folder an agent can write (%s); disabled until that access is removed.", program, overlap.Grant))
	}
	return nil
}

// CheckProgramStart is programStartFailure for a program started outside
// this package (the browser package's Office renderer). Call it right before
// every start of the program, a version probe included, with the write
// authorities read at that moment; start nothing when it returns an error,
// and return that error unchanged so Service.Preview reports the refusal.
func CheckProgramStart(program, root string, roots []component.WriteRoot) error {
	if f := programStartFailure(program, root, roots); f != nil {
		return f
	}
	return nil
}
