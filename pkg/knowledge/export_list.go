// Knowledge bases of a workspace for export (#1094 B6, B6W-05, D6-1).
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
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
// nested marker is not a second base, FR-026). Links are never followed, so a
// mounted folder is never listed (mounts are out of this landing, Q-B6-1),
// and .git folders are not searched. No depth or count limit: an export must
// see the whole tree. A folder that cannot be listed is an error, not a quiet
// "no". A workspace whose work tree was never made has none.
func ListWorkspaceKnowledgeBases(home, workspaceID string) ([]WorkspaceKnowledgeBase, error) {
	work, err := workspace.SafeWorkDir(home, workspaceID)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(work)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge: list knowledge bases of workspace %s: %w", workspaceID, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("knowledge: list knowledge bases of workspace %s: work folder is not a folder", workspaceID)
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		return nil, fmt.Errorf("knowledge: list knowledge bases of workspace %s: %w", workspaceID, err)
	}
	defer root.Close()

	var out []WorkspaceKnowledgeBase
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := readDirSorted(root, dir)
		if err != nil {
			return fmt.Errorf("knowledge: list knowledge bases of workspace %s: %s: %w", workspaceID, dir, err)
		}
		var kb WorkspaceKnowledgeBase
		for _, e := range entries {
			switch e.Name() {
			case MarkerDirName:
				kb.Omnipus = e.IsDir()
			case ObsidianMarkerDirName:
				kb.Obsidian = e.IsDir()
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
			if !e.IsDir() || e.Name() == ".git" {
				continue
			}
			if err := walk(path.Join(dir, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk("."); err != nil {
		return nil, err
	}
	return out, nil
}

// readDirSorted lists dir inside root by name. Entry types come from the
// listing itself, so a link is reported as a link and never followed.
func readDirSorted(root *os.Root, dir string) ([]os.DirEntry, error) {
	f, err := root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}
