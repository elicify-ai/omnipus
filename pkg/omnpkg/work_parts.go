package omnpkg

// work_parts.go — the work tree's person-undo part name and hash, for the
// gateway's workspace footprint (CA ruling 149 Q4, ruling 155 Q2): the
// workspace guard names and hashes every file below workspaces/<id>/work/
// exactly as the work-file and knowledge kinds name and mark them, so the
// import's own removals are own progress, not outside edits. Thin wrappers
// only; the logic is workPart and hashAt.

import "os"

// WorkPart is the undo part of the file rel (slash-separated, relative to
// workspaces/<target>/work/) of workspace target.
func WorkPart(target, rel string) string { return workPart(target, rel) }

// WorkFileHash is the part hash of the regular file rel below root (the
// work folder); ok is false for an absent or non-regular entry. It never
// follows a link.
func WorkFileHash(root *os.Root, rel string) (sum string, ok bool, err error) {
	return hashAt(root, rel)
}
