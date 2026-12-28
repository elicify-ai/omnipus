// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

import (
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/library"
)

// planNoteLinkEdits is all-or-nothing for a citing note. Once an affected
// spelling is uncertain, even the edits for its otherwise clear links are
// discarded. The rename can still move the subject and update other notes.
func planNoteLinkEdits(graph *LinkGraph, note, noteDir string, dirChanged bool, moved map[string]string, qualify map[string]bool) ([]LinkEdit, bool) {
	for _, l := range graph.uncertainLinks[note] {
		rl := graph.index.Resolve(note, l)
		if rl.State == ResolveResolved && (linkMayPointAtMove(rl, moved) || dirChanged && rl.Kind == LinkMarkdown) {
			return nil, false
		}
	}

	var edits []LinkEdit
	for _, rl := range graph.outbound[note] {
		if rl.State != ResolveResolved {
			continue
		}
		if rl.Ambiguous && linkMayPointAtMove(rl, moved) {
			return nil, false
		}
		target, moves := moved[rl.To]
		if !moves {
			// Markdown paths are relative to the containing note, unlike
			// wikilinks. Its new directory can also require a rewrite.
			if !dirChanged || rl.Kind != LinkMarkdown {
				continue
			}
			target = rl.To
		}
		newRaw, ok := rewriteLinkRaw(rl, target, noteDir, qualify[target])
		if !ok {
			return nil, false
		}
		if newRaw != rl.Raw {
			edits = append(edits, LinkEdit{Offset: rl.Offset, Old: rl.Raw, New: newRaw})
		}
	}
	return edits, true
}

func linkMayPointAtMove(l ResolvedLink, moved map[string]string) bool {
	if _, ok := moved[l.To]; ok {
		return true
	}
	for _, p := range l.Candidates {
		if _, ok := moved[p]; ok {
			return true
		}
	}
	return false
}

func renameWorkspaceCollectionPath(home string, target mutationTarget) string {
	return library.ResolveHostPath(library.ResolveScope{Home: home, WorkspaceID: target.workspaceID}, target.col.Root).Rel
}

func uncertainRenameWarning(n int) string {
	if n == 1 {
		return "1 note may still use the old name. Check the link in that note."
	}
	return fmt.Sprintf("%d notes may still use the old name. Check the links in those notes.", n)
}
