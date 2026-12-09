// Knowledge bases of a workspace for export (#1094 B6, B6W-05, D6-1).
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// WorkspaceKnowledgeBase is one knowledge base inside a workspace's own work
// tree. Path is slash-separated and relative to work/ ("" when the work tree
// itself is the knowledge base).
type WorkspaceKnowledgeBase struct {
	Path     string
	Omnipus  bool // has a .omnipus-vault/ folder
	Obsidian bool // has a .obsidian/ folder
}

// ListWorkspaceKnowledgeBases finds every knowledge base under
// workspaces/<id>/work, in path order, by the same rule as DetectUsing: a
// folder with a marker FOLDER (never a link or a file of that name) at its
// root. A knowledge base is one folder, so it is not searched further (a
// nested marker is not a second base, FR-026). Every folder comes from list,
// which must not follow links (in production the no-follow listing of base
// S6, B6 D6-4): this function opens nothing, a link is never entered and .git
// folders are not searched. No depth or count limit: an export must see the
// whole tree. A folder that cannot be listed is an error, not a quiet "no". A
// workspace whose work tree was never made has none.
func ListWorkspaceKnowledgeBases(workspaceID string, list workspace.ListFunc) ([]WorkspaceKnowledgeBase, error) {
	work, err := workspace.WorkRel(workspaceID)
	if err != nil {
		return nil, err
	}
	if list == nil {
		return nil, errors.New("knowledge: ListWorkspaceKnowledgeBases needs a lister")
	}
	var out []WorkspaceKnowledgeBase
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := list(path.Join(work, dir))
		if err != nil {
			if dir == "." && errors.Is(err, fs.ErrNotExist) {
				return errNoWorkTree
			}
			return fmt.Errorf("knowledge: list knowledge bases of workspace %s: %s: %w", workspaceID, dir, err)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		var kb WorkspaceKnowledgeBase
		for _, e := range entries {
			isDir := e.IsDir() && e.Type()&fs.ModeSymlink == 0
			switch e.Name() {
			case MarkerDirName:
				kb.Omnipus = isDir
			case ObsidianMarkerDirName:
				kb.Obsidian = isDir
			}
		}
		if kb.Omnipus || kb.Obsidian {
			if dir != "." {
				kb.Path = dir
			}
			out = append(out, kb)
			return nil
		}
		for _, e := range entries {
			if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 || e.Name() == ".git" {
				continue
			}
			if dir == "." && e.Name() == workspace.RuntimesDirName {
				continue // installed runtimes: never searched (CA ruling 17:30Z)
			}
			if err := walk(path.Join(dir, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk("."); err != nil {
		if errors.Is(err, errNoWorkTree) {
			return nil, nil
		}
		return nil, err
	}
	return out, nil
}

// errNoWorkTree marks a workspace whose work folder was never made.
var errNoWorkTree = errors.New("knowledge: no work tree")
