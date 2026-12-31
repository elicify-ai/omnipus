package knowledge

import (
	"context"
	"fmt"
	"strings"
)

// NotePathForOrdering identifies an existing scoped read target. The regular
// execution still resolves the scope and checks its own inputs and rate limit.
func (t *ReadTool) NotePathForOrdering(ctx context.Context, args map[string]any) (string, bool) {
	scope, _ := ResolveTurnScope(ctx, t.deps.Home)
	col, ok := scope.Select(strings.TrimSpace(stringArg(args["collection"])))
	rel := normalizeRel(stringArg(args["path"]))
	if !ok || rel == "" {
		return "", false
	}
	fsys := OSLinkFS()
	root, err := NewCollectionRoot(fsys, col.Root)
	if err != nil {
		return "", false
	}
	abs, _, err := existingReadTarget(fsys, root, rel)
	return abs, err == nil
}

// NotePathForOrdering identifies the destination of an in-place edit. It is
// only an ordering check: Execute still authorizes, audits and locks the edit.
func (t *EditTool) NotePathForOrdering(ctx context.Context, args map[string]any) (string, bool) {
	op := strings.TrimSpace(stringArg(args["op"]))
	if op != opAppendSection && op != opReplaceBody {
		return "", false
	}
	scope, workspaceID := ResolveTurnScope(ctx, t.deps.Home)
	col, ok := scope.Select(strings.TrimSpace(stringArg(args["collection"])))
	if !ok || RequireWritableCollection(string(AuthorOpEdit), t.deps.Home, workspaceID, col) != nil {
		return "", false
	}
	rel, err := cleanNoteArg(stringArg(args["path"]))
	if err != nil {
		return "", false
	}
	fsys := OSLinkFS()
	root, err := NewCollectionRoot(fsys, col.Root)
	if err != nil {
		return "", false
	}
	abs, err := authorWriteTarget(fsys, root, rel)
	if err != nil {
		return "", false
	}
	fi, err := fsys.Lstat(abs)
	return abs, err == nil && fi.Mode().IsRegular()
}

// existingReadTarget applies the read tool's no-symlink boundary and its
// extensionless lookup, without reading any note contents.
func existingReadTarget(fsys LinkFS, root CollectionRoot, notePath string) (string, string, error) {
	abs, err := retrievalPath(fsys, root, notePath)
	if err != nil {
		return "", "", err
	}
	fi, statErr := fsys.Lstat(abs)
	if statErr != nil && !IsMarkdownPath(notePath) {
		if withExt, resolveErr := retrievalPath(fsys, root, notePath+".md"); resolveErr == nil {
			if withExtInfo, withExtErr := fsys.Lstat(withExt); withExtErr == nil {
				abs, fi, statErr, notePath = withExt, withExtInfo, nil, notePath+".md"
			}
		}
	}
	switch {
	case statErr != nil:
		hint := ""
		if !IsMarkdownPath(notePath) {
			hint = " (nor at " + notePath + ".md)"
		}
		return "", "", fmt.Errorf("no note at %s%s", notePath, hint)
	case fi.IsDir():
		return "", "", fmt.Errorf("%s is a directory, not a note", notePath)
	case !fi.Mode().IsRegular():
		return "", "", fmt.Errorf("%s is not a regular file", notePath)
	}
	return abs, notePath, nil
}
