// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// programFolderWriteDenial refuses a write into the packaged document
// Python's folder (P8 §3.3, T-RT-12): every packaged documents slot and its
// registered root (component.ProtectedFoldersFor, read fresh on each call
// because registration runs in another process). It runs before any grant,
// mount or operator write-allowance pattern can admit the path, so none of
// them can reopen it: agents EXECUTE this interpreter, so a writable copy
// would run agent-planted code as the trusted one. A slot location that
// cannot be worked out is undecidable and refuses (fail closed, as the shell
// pre-flight does). The LibreOffice and PDF renderer folders keep their
// existing rule — the preview service's writer exclusion disables them
// instead — so they are deliberately not listed here.
func programFolderWriteDenial(op FSOp, realAbs string) error {
	if op != FSOpWrite {
		return nil
	}
	folders := component.ProtectedFoldersFor(config.OmnipusHomeDir(), component.KindDocuments)
	if hit := component.FirstProtectedOverlap(folders, realAbs); hit != nil {
		return fmt.Errorf("%w: %s is inside the %s program folder %s, which agents can never write",
			ErrProtectedProgramFolder, realAbs, hit.Name, hit.Path)
	}
	return nil
}
